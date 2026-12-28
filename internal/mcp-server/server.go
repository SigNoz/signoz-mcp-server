package mcp_server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/config"
	docsindex "github.com/SigNoz/signoz-mcp-server/internal/docs"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcpcontract "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/internal/oauth"
	"github.com/SigNoz/signoz-mcp-server/internal/skills"
	"github.com/SigNoz/signoz-mcp-server/pkg/analytics"
	"github.com/SigNoz/signoz-mcp-server/pkg/instructions"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/prompts"
	"github.com/SigNoz/signoz-mcp-server/pkg/toolerrors"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/SigNoz/signoz-mcp-server/pkg/version"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	officialSDKPageSize        = 128
	cacheScopePrivate          = "private"
	unknownToolName            = "unknown"
	unknownResourceURI         = "unknown"
	maxRequestedToolNameLength = 128
)

type MCPServer struct {
	logger    *slog.Logger
	handler   *tools.Handler
	config    *config.Config
	analytics analytics.Analytics
	feedback  analytics.Analytics
	meters    *otelpkg.Meters
	// SIGTERM can race with Run publishing the HTTP server.
	httpServer  atomic.Pointer[http.Server]
	analyticsWG sync.WaitGroup
}

type sdkLogHandler struct {
	next slog.Handler
}

func (h *sdkLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	// Handle can downgrade an ERROR to DEBUG even if the next handler filters ERROR.
	return h.next.Enabled(ctx, level) || (level >= slog.LevelError && h.next.Enabled(ctx, slog.LevelDebug))
}

func (h *sdkLogHandler) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "server run cancelled" || (record.Message == "method removed in the new protocol" && sdkLogMethod(record) == "logging/setLevel") {
		record.Level = slog.LevelDebug
	}
	if !h.next.Enabled(ctx, record.Level) {
		return nil
	}
	sanitized := slog.NewRecord(record.Time, record.Level, logpkg.TruncBody([]byte(record.Message)), record.PC)
	record.Attrs(func(attr slog.Attr) bool {
		sanitized.AddAttrs(boundSDKLogAttr(attr))
		return true
	})
	return h.next.Handle(ctx, sanitized)
}

func sdkLogMethod(record slog.Record) string {
	var method string
	record.Attrs(func(attr slog.Attr) bool {
		if attr.Key == "method" {
			method = attr.Value.String()
			return false
		}
		return true
	})
	return method
}

func boundSDKLogAttr(attr slog.Attr) slog.Attr {
	attr.Value = attr.Value.Resolve()
	switch attr.Value.Kind() {
	case slog.KindString:
		return slog.String(attr.Key, logpkg.TruncBody([]byte(attr.Value.String())))
	case slog.KindAny:
		if err, ok := attr.Value.Any().(error); ok {
			return slog.String(attr.Key, logpkg.TruncBody([]byte(err.Error())))
		}
		return slog.String(attr.Key, logpkg.RedactedTruncAny(attr.Value.Any()))
	case slog.KindGroup:
		group := attr.Value.Group()
		for i := range group {
			group[i] = boundSDKLogAttr(group[i])
		}
		return slog.Group(attr.Key, attrsToAny(group)...)
	default:
		return attr
	}
}

func attrsToAny(attrs []slog.Attr) []any {
	values := make([]any, len(attrs))
	for i := range attrs {
		values[i] = attrs[i]
	}
	return values
}

func (h *sdkLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	bounded := make([]slog.Attr, len(attrs))
	for i := range attrs {
		bounded[i] = boundSDKLogAttr(attrs[i])
	}
	return &sdkLogHandler{next: h.next.WithAttrs(bounded)}
}

func (h *sdkLogHandler) WithGroup(name string) slog.Handler {
	return &sdkLogHandler{next: h.next.WithGroup(name)}
}

func attachCallerCorrelation(ctx context.Context, props map[string]any) {
	if source, ok := util.GetClientSource(ctx); ok && source != "" {
		props[analytics.AttrClientSource] = source
	}
	if threadID, ok := util.GetAssistantThreadID(ctx); ok && threadID != "" {
		props[analytics.AttrAssistantThreadID] = threadID
	}
	if executionID, ok := util.GetAssistantExecutionID(ctx); ok && executionID != "" {
		props[analytics.AttrAssistantExecutionID] = executionID
	}
}

const analyticsAsyncTimeout = 5 * time.Second

func (m *MCPServer) analyticsEnabled() bool {
	return m.analytics != nil && m.analytics.Enabled()
}

// Feedback submitted inside a tool handler needs the calling client's identity.
type requestContextKey struct{}

// Feedback uses a separate sink from usage analytics.
func (m *MCPServer) EnableFeedback(sink analytics.Analytics) {
	m.feedback = sink
	m.handler.SetFeedbackSink(m.recordFeedback)
}

// Only SigNoz can host instances under this suffix.
const signozCloudHostSuffix = ".signoz.cloud"

// Treat missing or malformed URLs as self-hosted to avoid sending tenant identity.
func feedbackDeployment(ctx context.Context) string {
	signozURL, _ := util.GetSigNozURL(ctx)
	parsed, err := url.Parse(signozURL)
	if err != nil {
		return analytics.DeploymentSelfHosted
	}
	host := parsed.Hostname()
	if !isASCIIDNSName(host) || !strings.HasSuffix(strings.ToLower(host), signozCloudHostSuffix) {
		return analytics.DeploymentSelfHosted
	}
	return analytics.DeploymentCloud
}

// isASCIIDNSName must run before lowercasing. It rejects hosts that end in the
// Cloud suffix but connect elsewhere: an IPv6 literal with a caller-chosen zone
// ([::1%25.x.signoz.cloud]), or a letter like U+0130 that lowercases to ASCII.
func isASCIIDNSName(host string) bool {
	for _, r := range host {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '.' && r != '-' {
			return false
		}
	}
	return host != ""
}

// Only Cloud feedback may carry tenant and user identity. Self-hosted
// feedback uses a hash of the org ID.
func (m *MCPServer) recordFeedback(ctx context.Context, identity *signozclient.AnalyticsIdentity, feedback tools.Feedback) {
	deployment := feedbackDeployment(ctx)
	props := map[string]any{
		analytics.AttrFeedbackMessage: feedback.Message,
		analytics.AttrServerVersion:   version.Version,
		analytics.AttrDeployment:      deployment,
	}
	if feedback.Category != "" {
		props[analytics.AttrFeedbackCategory] = feedback.Category
	}
	if feedback.ToolName != "" {
		props[analytics.AttrFeedbackToolName] = feedback.ToolName
	}
	if feedback.Model != "" {
		props[analytics.AttrFeedbackModel] = feedback.Model
	}
	// Reserve clientName for the client identified by the request.
	if feedback.Client != "" {
		props[analytics.AttrFeedbackClient] = feedback.Client
	}
	if request, ok := ctx.Value(requestContextKey{}).(mcp.Request); ok {
		attachRequestAnalytics(request, props)
	}

	if deployment != analytics.DeploymentCloud {
		if source, ok := util.GetClientSource(ctx); ok && source != "" {
			props[analytics.AttrClientSource] = source
		}
		anonymousID := analytics.AnonymousID(identity.OrgID)
		m.feedback.TrackUser(ctx, anonymousID, anonymousID, analytics.EventFeedbackSubmitted, props)
		return
	}

	if signozURL, ok := util.GetSigNozURL(ctx); ok && signozURL != "" {
		props[analytics.AttrTenantURL] = signozURL
	}
	attachCallerCorrelation(ctx, props)
	m.feedback.TrackUser(ctx, identity.OrgID, identity.UserID, analytics.EventFeedbackSubmitted, m.mergeIdentityAttrs(identity, props))
}

func cloneAttrs(src map[string]any) map[string]any {
	if len(src) == 0 {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (m *MCPServer) mergeIdentityAttrs(identity *signozclient.AnalyticsIdentity, attrs map[string]any) map[string]any {
	merged := cloneAttrs(attrs)
	if identity == nil {
		return merged
	}
	merged[analytics.AttrOrgID] = identity.OrgID
	merged[analytics.AttrPrincipal] = identity.Principal
	// Segment reserves name and email. The principal distinguishes users from service accounts.
	if identity.Name != "" {
		merged[analytics.AttrName] = identity.Name
	}
	if identity.Email != "" {
		merged[analytics.AttrEmail] = identity.Email
	}
	return merged
}

func (m *MCPServer) resolveIdentity(ctx context.Context) (*signozclient.AnalyticsIdentity, error) {
	if m.handler == nil {
		return nil, errors.New("analytics identity resolution requires a handler")
	}

	client, err := m.handler.GetClient(ctx)
	if err != nil {
		return nil, err
	}

	return client.GetAnalyticsIdentity(ctx)
}

func (m *MCPServer) trackEventAsync(ctx context.Context, event string, properties map[string]any) {
	if !m.analyticsEnabled() {
		return
	}

	properties = cloneAttrs(properties)
	m.dispatchAnalytics(ctx, func(detachedCtx context.Context) {
		identity, err := m.resolveIdentity(detachedCtx)
		if err != nil {
			m.logger.WarnContext(detachedCtx, "analytics identity resolution failed; skipping track",
				slog.String("event", event),
				logpkg.ErrAttr(err))
			return
		}

		m.analytics.TrackUser(detachedCtx, identity.OrgID, identity.UserID, event, m.mergeIdentityAttrs(identity, properties))
	})
}

// OAuth credentials arrive in a form or encrypted grant. The async
// identity lookup expects them in the request context.
func (m *MCPServer) trackOAuthEvent(ctx context.Context, event string, credential oauth.Credential, props map[string]any) {
	if credential.Value != "" {
		ctx = util.SetAPIKey(ctx, credential.Value)
		ctx = util.SetAuthHeader(ctx, credential.AuthHeader)
	}
	if credential.SignozURL != "" {
		ctx = util.SetTrustedSigNozURL(ctx, credential.SignozURL)
	}
	if m.meters != nil {
		attrs := []attribute.KeyValue{attribute.String("event", event)}
		attrs = otelpkg.AppendMetricTenantURL(ctx, attrs)
		m.meters.OAuthEvents.Add(ctx, 1, metric.WithAttributes(attrs...))
	}
	m.trackEventAsync(ctx, event, props)
}

// Identity lookup needs the caller's credentials even after the request ends.
func (m *MCPServer) detachedAnalyticsContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), analyticsAsyncTimeout)

	if apiKey, ok := util.GetAPIKey(parent); ok && apiKey != "" {
		ctx = util.SetAPIKey(ctx, apiKey)
	}
	if authHeader, ok := util.GetAuthHeader(parent); ok && authHeader != "" {
		ctx = util.SetAuthHeader(ctx, authHeader)
	}
	ctx = util.CopySigNozURL(ctx, parent)
	if searchContext, ok := util.GetSearchContext(parent); ok && searchContext != "" {
		ctx = util.SetSearchContext(ctx, searchContext)
	}
	if clientSource, ok := util.GetClientSource(parent); ok && clientSource != "" {
		ctx = util.SetClientSource(ctx, clientSource)
	}
	if threadID, ok := util.GetAssistantThreadID(parent); ok && threadID != "" {
		ctx = util.SetAssistantThreadID(ctx, threadID)
	}
	if executionID, ok := util.GetAssistantExecutionID(parent); ok && executionID != "" {
		ctx = util.SetAssistantExecutionID(ctx, executionID)
	}
	if spanCtx := trace.SpanContextFromContext(parent); spanCtx.IsValid() {
		ctx = trace.ContextWithSpanContext(ctx, spanCtx)
	}

	return ctx, cancel
}

func (m *MCPServer) dispatchAnalytics(parent context.Context, fn func(context.Context)) {
	ctx, cancel := m.detachedAnalyticsContext(parent)
	m.analyticsWG.Add(1)
	go func() {
		defer m.analyticsWG.Done()
		defer cancel()
		fn(ctx)
	}()
}

func NewMCPServer(log *slog.Logger, handler *tools.Handler, cfg *config.Config, a analytics.Analytics, meters *otelpkg.Meters) *MCPServer {
	if handler != nil {
		handler.SetMeters(meters)
	}
	return &MCPServer{
		logger:    log,
		handler:   handler,
		config:    cfg,
		analytics: a,
		meters:    meters,
	}
}

func (m *MCPServer) Run(ctx context.Context) error {
	s := m.newSDKServer()

	m.logger.InfoContext(ctx, "Starting SigNoz MCP Server",
		slog.String("server_name", "SigNozMCPServer"),
		slog.String("transport_mode", m.config.TransportMode))

	if err := ctx.Err(); err != nil {
		m.logger.InfoContext(ctx, "Shutdown signaled before startup; exiting early")
		return nil
	}

	// A placeholder lets the server listen while the index builds.
	placeholderRegistry, err := docsindex.NewPlaceholderRegistry(ctx)
	if err != nil {
		return fmt.Errorf("initialize placeholder docs registry: %w", err)
	}
	m.handler.SetDocsIndex(placeholderRegistry)

	go func() {
		var loaded bool
		snapshot, loadErr := docsindex.LoadEmbeddedCorpus()
		if loadErr != nil {
			m.logger.WarnContext(ctx, "embedded docs corpus unavailable; refresher will attempt a live build", logpkg.ErrAttr(loadErr))
		} else if swapErr := placeholderRegistry.Swap(ctx, snapshot); swapErr != nil {
			m.logger.ErrorContext(ctx, "docs index initial build failed; refresher will retry", logpkg.ErrAttr(swapErr))
		} else {
			placeholderRegistry.RecordMetrics(ctx, m.meters)
			m.logger.InfoContext(ctx, "Docs index ready", slog.Int("pages", len(snapshot.Pages)))
			loaded = true
		}
		refresher := docsindex.NewRefresher(m.logger, placeholderRegistry, docsindex.NewFetcher(docsindex.FetcherConfig{}), docsindex.RefreshConfig{
			RefreshInterval:  m.config.DocsRefreshInterval,
			DisableScheduled: m.config.DocsRefreshDisabled,
		})
		refresher.SetMeters(m.meters)
		refresher.Start(ctx)
		// An empty index can't wait for the next scheduled refresh. With a
		// usable snapshot, avoid the CPU and memory cost of a live build at startup.
		if !loaded {
			go func() {
				if err := refresher.Trigger(ctx, true); err != nil {
					m.logger.WarnContext(ctx, "initial docs live refresh failed", logpkg.ErrAttr(err))
				}
			}()
		}
	}()

	m.registerHandlers(s)

	m.logger.InfoContext(ctx, "All handlers registered successfully")

	if m.config.TransportMode == "http" {
		// Publish before checking cancellation so Shutdown cannot miss a listener
		// about to start. If Shutdown already ran, ctx.Err tells us to close it here.
		srv := m.buildHTTP(s)
		m.httpServer.Store(srv)
		if err := ctx.Err(); err != nil {
			m.logger.InfoContext(ctx, "Shutdown signaled before HTTP listener started; closing the unused server")
			_ = srv.Shutdown(context.Background())
			return nil
		}
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
	return m.runStdio(ctx, s)
}

// Production and the wire catalog tests must register the same handlers.
func (m *MCPServer) registerHandlers(s *mcp.Server) {
	m.handler.RegisterAllToolHandlers(s)
	prompts.RegisterPrompts(func(prompt mcpcontract.Prompt, handler mcpcontract.PromptHandlerFunc) {
		m.handler.RegisterPrompt(s, prompt, handler)
	})
}

func (m *MCPServer) newSDKServer() *mcp.Server {
	return m.newSDKServerWithPageSize(officialSDKPageSize)
}

// Tests need smaller pages to exercise pagination with the production catalog.
func (m *MCPServer) newSDKServerWithPageSize(pageSize int) *mcp.Server {
	info := signozmcp.RegistryInfo()
	// Clients know this server by its original MCP name, distinct from its registry ID.
	info.Name = "SigNozMCP"
	s := mcp.NewServer(&info, &mcp.ServerOptions{
		Instructions: instructions.ServerInstructions,
		Logger:       slog.New(&sdkLogHandler{next: m.logger.Handler()}),
		PageSize:     pageSize,
		Capabilities: &mcp.ServerCapabilities{
			Tools:     &mcp.ToolCapabilities{},
			Resources: &mcp.ResourceCapabilities{},
			Prompts:   &mcp.PromptCapabilities{},
			// An extension is in use only when both sides declare it.
			Extensions: map[string]any{mcpapps.ExtensionID: map[string]any{}},
		},
		SetCacheable: func(_ context.Context, req mcp.Request, cache *mcp.Cacheable) {
			switch params := req.GetParams().(type) {
			case *mcp.ListToolsParams, *mcp.DiscoverParams:
				// Tools and instructions vary by MCP Apps support. Keep ttlMs at zero
				// even for private caches, since clients can share a token.
				cache.CacheScope = cacheScopePrivate
			case *mcp.ReadResourceParams:
				// The embedded pages change URI on each revision. Live data arrives separately in tool results.
				switch params.URI {
				case mcpapps.ChartResourceURI, mcpapps.TraceResourceURI, mcpapps.ThreadResourceURI:
					cache.TTLMs = int((24 * time.Hour).Milliseconds())
				}
			}
		},
	})
	var catalog *skills.Catalog
	if !m.config.SkillsDisabled {
		var err error
		catalog, err = skills.Embedded()
		if err != nil {
			m.logger.Error("Cannot load embedded skills", logpkg.ErrAttr(err))
		} else if err := registerSkills(s, catalog); err != nil {
			panic(err) // The SDK now owns a method we register as custom.
		}
	}
	// The telemetry middleware runs first, so it observes the shaped result.
	s.AddReceivingMiddleware(m.receivingMiddleware(
		func(name string) bool { return m.handler != nil && m.handler.HasRegisteredTool(s, name) },
		func(uri string) bool {
			if catalog != nil {
				if _, ok := catalog.Read(uri); ok {
					return true
				}
			}
			return m.handler != nil && m.handler.HasRegisteredResource(s, uri)
		},
	), appsDiscoveryMiddleware)
	return s
}

// Copy discovery results because the SDK shares tool registrations across requests.
func appsDiscoveryMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
		discovery, applies := clientAppsDiscovery(request)
		result, err := next(ctx, method, request)
		if err != nil || !applies {
			return result, err
		}
		switch res := result.(type) {
		case *mcp.InitializeResult:
			if res != nil && discovery == mcpapps.DiscoveryConfirmed {
				shaped := *res
				shaped.Instructions = instructions.AppsServerInstructions
				return &shaped, nil
			}
		case *mcp.DiscoverResult:
			if res != nil && discovery == mcpapps.DiscoveryConfirmed {
				shaped := *res
				shaped.Instructions = instructions.AppsServerInstructions
				return &shaped, nil
			}
		case *mcp.ListToolsResult:
			// The SDK cursor uses the last registered tool, so it remains valid
			// even when filtering leaves the page empty.
			if res != nil && discovery == mcpapps.DiscoveryUnsupported {
				shaped := *res
				shaped.Tools = make([]*mcp.Tool, 0, len(res.Tools))
				for _, tool := range res.Tools {
					if !tools.DrawsOnly(tool.Name) {
						shaped.Tools = append(shaped.Tools, tool)
					}
				}
				return &shaped, nil
			}
		}
		return result, err
	}
}

// During initialize the SDK hasn't stored the params on the session yet.
func clientAppsDiscovery(request mcp.Request) (discovery mcpapps.Discovery, applies bool) {
	if request == nil {
		return mcpapps.DiscoveryUnknown, false
	}
	var capabilities *mcp.ClientCapabilities
	switch params := request.GetParams().(type) {
	case *mcp.InitializeParams:
		if params != nil {
			capabilities = params.Capabilities
		}
	case *mcp.DiscoverParams:
		if params != nil {
			capabilities = eraCapabilities(request, params.GetMeta())
		} else {
			capabilities = eraCapabilities(request, nil)
		}
	case *mcp.ListToolsParams:
		if params != nil {
			capabilities = eraCapabilities(request, params.GetMeta())
		} else {
			capabilities = eraCapabilities(request, nil)
		}
	default:
		return mcpapps.DiscoveryUnknown, false
	}
	if capabilities == nil {
		return mcpapps.DiscoveryFrom(nil, false), true
	}
	return mcpapps.DiscoveryFrom(capabilities.Extensions, true), true
}

const perRequestCapabilitiesVersion = "2026-07-28"

// Before 2026-07-28 only initialize declares capabilities. Trusting
// per-request _meta could hide tools the session supports.
func eraCapabilities(request mcp.Request, meta map[string]any) *mcp.ClientCapabilities {
	if version, _ := meta[mcp.MetaKeyProtocolVersion].(string); version >= perRequestCapabilitiesVersion {
		if declared, ok := request.(interface {
			ClientCapabilities() *mcp.ClientCapabilities
		}); ok {
			return declared.ClientCapabilities()
		}
		return nil
	}
	if session, ok := request.GetSession().(*mcp.ServerSession); ok && session != nil {
		if params := session.InitializeParams(); params != nil {
			return params.Capabilities
		}
	}
	return nil
}

// Cancel Run's context first so it cannot start a listener after Shutdown returns.
func (m *MCPServer) Shutdown(ctx context.Context) error {
	if m.config.TransportMode != "http" {
		return nil
	}
	srv := m.httpServer.Load()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (m *MCPServer) WaitForAnalytics(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		m.analyticsWG.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func shouldObserveMethod(method string) bool {
	return method != "tools/call" && !strings.HasPrefix(method, "notifications/")
}

func methodErrorType(err error) string {
	if err == nil {
		return ""
	}

	var rpcErr *jsonrpc.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound:
		return "unsupported"
	case errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeInvalidParams:
		return "invalid_params"
	default:
		return "internal"
	}
}

func methodErrorLogLevel(err error) slog.Level {
	var rpcErr *jsonrpc.Error
	if errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound {
		return slog.LevelDebug
	}
	return logpkg.LevelForError(err)
}

func (m *MCPServer) completeMethodObservation(ctx context.Context, method string, started time.Time, err error, metricAttrs ...attribute.KeyValue) {
	ctx = context.WithoutCancel(ctx)
	span := trace.SpanFromContext(ctx)
	spanAttrs := []attribute.KeyValue{}
	spanAttrs = otelpkg.AppendTenantURL(ctx, spanAttrs)
	spanAttrs = otelpkg.AppendCallerCorrelation(ctx, spanAttrs)

	errorType := methodErrorType(err)
	if errorType != "" {
		spanAttrs = append(spanAttrs, attribute.String("error.type", errorType))
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	span.SetAttributes(spanAttrs...)

	if m.meters != nil {
		metricAttrs = append([]attribute.KeyValue{
			attribute.String("mcp.method.name", otelpkg.NormalizeMCPMethod(method)),
		}, metricAttrs...)
		metricAttrs = otelpkg.AppendMetricTenantURL(ctx, metricAttrs)
		metricAttrs = otelpkg.AppendClientSource(ctx, metricAttrs)
		if errorType != "" {
			metricAttrs = append(metricAttrs, attribute.String("error.type", errorType))
		}

		opts := metric.WithAttributes(metricAttrs...)
		m.meters.MethodCalls.Add(ctx, 1, opts)
		m.meters.MethodDuration.Record(ctx, float64(time.Since(started))/float64(time.Millisecond), opts)
	}
}

// Bound chunked requests too, so one POST can't exhaust the pod's memory.
// An oversized Content-Length gets a 413. Exceeding the limit mid-stream
// surfaces as a JSON-RPC parse error.
func (m *MCPServer) maxBytesMiddleware(next http.Handler) http.Handler {
	limit := int64(m.config.MaxRequestBytes)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limit > 0 {
			if r.ContentLength > limit {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (m *MCPServer) receivingMiddleware(isRegisteredTool, isRegisteredResource func(string) bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (result mcp.Result, err error) {
			start := time.Now()
			observedMethod := otelpkg.NormalizeMCPMethod(method)
			ctx, span := otel.Tracer("signoz-mcp-server").Start(ctx, observedMethod, trace.WithSpanKind(trace.SpanKindServer))
			toolName := ""
			var aiQueryUsed *bool
			var appsAttrs []attribute.KeyValue
			if discovery, applies := clientAppsDiscovery(request); applies {
				appsAttrs = append(appsAttrs, otelpkg.MCPClientAppsKey.String(discovery.String()))
			}
			if method == "tools/call" {
				toolName = observedToolName(request, isRegisteredTool)
				ctx = util.SetToolName(ctx, toolName)
				ctx = signozclient.ObserveTool(ctx, tools.HTTPRequestContext(ctx), m.meters)
				if extra := request.GetExtra(); extra != nil && span.IsRecording() {
					// A trace can contain several MCP calls through the same proxy.
					parent := propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier(extra.Header))
					if remote := trace.SpanContextFromContext(parent); remote.IsValid() && remote.TraceID() == span.SpanContext().TraceID() {
						span.SetAttributes(attribute.String("mcp.http.remote_parent_span_id", remote.SpanID().String()))
					}
				}
				ctx = context.WithValue(ctx, requestContextKey{}, request)
				ctx = mcpapps.WithSupport(ctx, clientAppsSupport(request))
			}
			if req, ok := request.(*mcp.CallToolRequest); ok && req.Params != nil {
				var arguments any
				ctx, arguments = mcpcontract.CacheToolArguments(ctx, req.Params.Arguments)
				ctx = toolRequestContext(ctx, toolName, arguments)
				if m.analyticsEnabled() {
					aiQueryUsed = tools.AIQueryUsed(toolName, arguments)
				}
			}
			recoveredPanic := false
			defer func() {
				if recovered := recover(); recovered != nil {
					recoveredPanic = true
					err = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Internal error"}
					result = nil
				}
				if err != nil {
					message := "mcp error"
					attrs := []any{slog.String("mcp.method.name", observedMethod), logpkg.BoundedErrAttr(observableToolError(toolName, err))}
					// The requested name of an unknown tool is client-chosen, so it goes
					// only into this log, never into span names or metric dimensions.
					if req, ok := request.(*mcp.CallToolRequest); ok && toolName == unknownToolName && req.Params != nil {
						requested := req.Params.Name
						if len(requested) > maxRequestedToolNameLength {
							requested = requested[:maxRequestedToolNameLength]
						}
						attrs = append(attrs, slog.String("mcp.tool.requested_name", requested))
					}
					if recoveredPanic {
						message = "mcp handler panic recovered"
						attrs = append(attrs, slog.String("stack", logpkg.TruncBody(debug.Stack())))
					}
					m.logger.Log(ctx, methodErrorLogLevel(err), message, attrs...)
				}
				if method == "tools/call" {
					span.SetName("tools/call " + toolName)
					span.SetAttributes(otelpkg.GenAIOperationNameKey.String("execute_tool"), otelpkg.GenAIToolNameKey.String(toolName))
					result = m.completeToolObservation(ctx, request, result, err, start, toolName, aiQueryUsed)
					recordSessionOutcome(ctx, result, err)
				} else if shouldObserveMethod(method) {
					m.completeMethodObservation(ctx, method, start, err, appsAttrs...)
				} else if err != nil {
					span.RecordError(err)
					span.SetStatus(codes.Error, err.Error())
				}
				m.trackMethodAnalytics(ctx, method, request, result, err)
				span.End()
			}()

			spanAttrs := []attribute.KeyValue{otelpkg.MCPMethodKey.String(observedMethod)}
			if method == "resources/read" {
				// Keep resource URIs off metrics to bound cardinality.
				spanAttrs = append(spanAttrs, otelpkg.MCPResourceURIKey.String(observedResourceURI(request, isRegisteredResource)))
			}
			spanAttrs = append(spanAttrs, requestTelemetryAttrs(request)...)
			spanAttrs = append(spanAttrs, appsAttrs...)
			spanAttrs = otelpkg.AppendTenantURL(ctx, spanAttrs)
			spanAttrs = otelpkg.AppendCallerCorrelation(ctx, spanAttrs)
			if searchContext, ok := util.GetSearchContext(ctx); ok && searchContext != "" && !logpkg.IsSecretBearingTool(toolName) {
				spanAttrs = append(spanAttrs, otelpkg.MCPSearchContextKey.String(searchContext))
			}
			span.SetAttributes(spanAttrs...)
			return next(ctx, method, request)
		}
	}
}

func clientAppsSupport(request mcp.Request) mcpapps.Support {
	declared, ok := request.(interface {
		ClientCapabilities() *mcp.ClientCapabilities
	})
	if !ok {
		return mcpapps.SupportUnknown
	}
	capabilities := declared.ClientCapabilities()
	if capabilities == nil {
		return mcpapps.SupportUnknown
	}
	return mcpapps.SupportFrom(capabilities.Extensions, true)
}

func requestTelemetryAttrs(request mcp.Request) []attribute.KeyValue {
	serverRequest, ok := request.(interface {
		ProtocolVersion() string
		ClientInfo() *mcp.Implementation
		ClientCapabilities() *mcp.ClientCapabilities
	})
	if !ok {
		return nil
	}
	attrs := make([]attribute.KeyValue, 0, 6)
	protocolVersion := serverRequest.ProtocolVersion()
	if protocolVersion == "" {
		if extra := request.GetExtra(); extra != nil {
			protocolVersion = strings.TrimSpace(extra.Header.Get("Mcp-Protocol-Version"))
		}
	}
	if protocolVersion != "" {
		attrs = append(attrs, otelpkg.MCPProtocolVersionKey.String(protocolVersion))
	}
	// Clients before protocol 2026-07-28 send clientInfo only in initialize, so
	// on this stateless server the User-Agent is all that identifies their calls.
	if extra := request.GetExtra(); extra != nil {
		if userAgent := util.NormalizeCallerCorrelationValue(extra.Header.Get("User-Agent")); userAgent != "" {
			attrs = append(attrs, otelpkg.UserAgentOriginalKey.String(userAgent))
		}
		// Claude.ai and Cowork send the same clientInfo; only this header differs.
		if anthropicClient := util.NormalizeCallerCorrelationValue(extra.Header.Get("X-Anthropic-Client")); anthropicClient != "" {
			attrs = append(attrs, otelpkg.HTTPRequestHeaderAnthropicClientKey.StringSlice([]string{anthropicClient}))
		}
	}
	clientInfo := serverRequest.ClientInfo()
	// ClientInfo falls back to the session, which is empty on a stateless server.
	if params, ok := request.GetParams().(*mcp.InitializeParams); ok && clientInfo == nil && params != nil {
		clientInfo = params.ClientInfo
	}
	if clientInfo != nil {
		if clientInfo.Name != "" {
			attrs = append(attrs, otelpkg.MCPClientNameKey.String(util.NormalizeCallerCorrelationValue(clientInfo.Name)))
		}
		if clientInfo.Version != "" {
			attrs = append(attrs, otelpkg.MCPClientVersionKey.String(util.NormalizeCallerCorrelationValue(clientInfo.Version)))
		}
	}
	if capabilities := serverRequest.ClientCapabilities(); capabilities != nil {
		attrs = append(attrs,
			otelpkg.MCPClientRootsKey.Bool(capabilities.RootsV2 != nil),     //nolint:staticcheck // Legacy MCP clients may still advertise roots during the deprecation window.
			otelpkg.MCPClientSamplingKey.Bool(capabilities.Sampling != nil), //nolint:staticcheck // Legacy MCP clients may still advertise sampling during the deprecation window.
			otelpkg.MCPClientElicitationKey.Bool(capabilities.Elicitation != nil),
		)
	}
	return attrs
}

func attachRequestAnalytics(request mcp.Request, props map[string]any) {
	serverRequest, ok := request.(interface {
		ProtocolVersion() string
		ClientInfo() *mcp.Implementation
	})
	if !ok {
		return
	}
	if protocolVersion := serverRequest.ProtocolVersion(); protocolVersion != "" {
		props[analytics.AttrProtocolVersion] = protocolVersion
	}
	if clientInfo := serverRequest.ClientInfo(); clientInfo != nil {
		if clientInfo.Name != "" {
			props[analytics.AttrClientName] = util.NormalizeCallerCorrelationValue(clientInfo.Name)
		}
		if clientInfo.Version != "" {
			props[analytics.AttrClientVersion] = util.NormalizeCallerCorrelationValue(clientInfo.Version)
		}
	}
}

func observedToolName(request mcp.Request, isRegisteredTool func(string) bool) string {
	req, ok := request.(*mcp.CallToolRequest)
	if !ok || req.Params == nil || req.Params.Name == "" {
		return unknownToolName
	}
	if isRegisteredTool == nil || !isRegisteredTool(req.Params.Name) {
		return unknownToolName
	}
	return req.Params.Name
}

// Restrict span attributes to registered URIs because clients can request arbitrary ones.
func observedResourceURI(request mcp.Request, isRegisteredResource func(string) bool) string {
	req, ok := request.(*mcp.ReadResourceRequest)
	if !ok || req.Params == nil || isRegisteredResource == nil || !isRegisteredResource(req.Params.URI) {
		return unknownResourceURI
	}
	return req.Params.URI
}

func toolRequestContext(ctx context.Context, toolName string, arguments any) context.Context {
	if logpkg.IsSecretBearingTool(toolName) {
		return util.SetSearchContext(ctx, "")
	}
	if args, ok := arguments.(map[string]any); ok {
		if searchContext, _ := args["searchContext"].(string); searchContext != "" {
			return util.SetSearchContext(ctx, searchContext)
		}
	}
	return ctx
}

func (m *MCPServer) completeToolObservation(ctx context.Context, request mcp.Request, rawResult mcp.Result, err error, started time.Time, toolName string, aiQueryUsed *bool) mcp.Result {
	result, _ := rawResult.(*mcp.CallToolResult)

	var resultBytes int64
	if err == nil && result != nil {
		var marshalErr error
		resultBytes, marshalErr = mcpcontract.SerializedResultBytes(result)
		if marshalErr != nil {
			m.logger.ErrorContext(ctx, "tool result is not JSON serializable",
				slog.String("tool", toolName),
				logpkg.ErrAttr(marshalErr))
			*result = *tools.InternalErrorResult("Internal server error: tool result could not be serialized. Retry once; if it persists, report this as a server bug.")
			resultBytes, _ = mcpcontract.SerializedResultBytes(result)
		}
	}

	isErr := err != nil || (result != nil && result.IsError)
	errorType := toolOTelErrorType(err, result)
	errorCode := toolerrors.Code(result)
	outcome := "success"
	switch {
	case errorCode == toolerrors.CodeTimeout || errorType == "timeout":
		outcome = "timeout"
	case errorCode == toolerrors.CodeCanceled || errorType == "cancelled":
		outcome = "canceled"
	case isErr:
		outcome = "error"
	}
	signozclient.RecordToolOutcome(ctx, outcome)
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(otelpkg.MCPToolIsErrorKey.Bool(isErr))
	if errorType != "" {
		span.SetAttributes(attribute.String("error.type", errorType))
	}
	if errorCode != "" {
		span.SetAttributes(otelpkg.MCPToolErrorCodeKey.String(errorCode))
	}
	// Report zero so averages and histograms include empty results.
	span.SetAttributes(otelpkg.MCPToolResultBytesKey.Int64(resultBytes))
	if err != nil {
		observableErr := observableToolError(toolName, err)
		span.RecordError(observableErr)
		span.SetStatus(codes.Error, observableErr.Error())
	} else if result != nil && result.IsError {
		errMsg := observableToolResultErrorMessage(toolName, result)
		span.RecordError(fmt.Errorf("%s", errMsg))
		span.SetStatus(codes.Error, errMsg)
	}

	duration := time.Since(started)
	sizeAttr := slog.Int64("mcp.tool.result.size_bytes", resultBytes)
	switch {
	case err != nil:
		level := logpkg.LevelForError(err)
		attrs := []any{
			slog.Duration("duration", duration),
			slog.Bool("mcp.tool.is_error", isErr),
			sizeAttr,
			logpkg.BoundedErrAttr(observableToolError(toolName, err)),
		}
		if m.logger.Enabled(ctx, level) {
			attrs = append(attrs, slog.String("mcp.request", redactedRequestParams(request)))
		}
		m.logger.Log(ctx, level, "tool call failed", attrs...)
	case result != nil && result.IsError:
		attrs := []any{
			slog.Duration("duration", duration),
			slog.Bool("mcp.tool.is_error", isErr),
			sizeAttr,
			slog.String("error_message", logpkg.TruncBody([]byte(observableToolResultErrorMessage(toolName, result)))),
		}
		if m.logger.Enabled(ctx, slog.LevelWarn) {
			attrs = append(attrs, slog.String("mcp.request", redactedRequestParams(request)))
		}
		m.logger.WarnContext(ctx, "tool call returned error result", attrs...)
	default:
		m.logger.DebugContext(ctx, "tool call finished",
			slog.Duration("duration", duration),
			slog.Bool("mcp.tool.is_error", isErr),
			sizeAttr)
	}

	m.recordToolMetrics(ctx, toolName, isErr, errorType, errorCode, duration)
	m.trackToolCall(ctx, request, toolName, isErr, duration, toolAnalyticsErrorType(errorType, errorCode), aiQueryUsed)
	if result != nil {
		return result
	}
	return rawResult
}

func (m *MCPServer) trackMethodAnalytics(ctx context.Context, method string, request mcp.Request, result mcp.Result, err error) {
	if err != nil {
		return
	}
	signozURL, ok := util.GetSigNozURL(ctx)
	if !ok || signozURL == "" {
		return
	}
	props := map[string]any{analytics.AttrTenantURL: signozURL}
	attachRequestAnalytics(request, props)
	var params mcp.Params
	if request != nil {
		params = request.GetParams()
	}
	switch method {
	case "initialize":
		if initializeParams, ok := params.(*mcp.InitializeParams); ok && initializeParams != nil && initializeParams.ClientInfo != nil {
			props[analytics.AttrClientName] = initializeParams.ClientInfo.Name
			props[analytics.AttrClientVersion] = initializeParams.ClientInfo.Version
			props[analytics.AttrProtocolVersion] = initializeParams.ProtocolVersion
		}
		if initialized, ok := result.(*mcp.InitializeResult); ok && initialized.ProtocolVersion != "" {
			props[analytics.AttrProtocolVersion] = initialized.ProtocolVersion
		}
		if discovery, applies := clientAppsDiscovery(request); applies {
			props[analytics.AttrClientApps] = discovery.String()
		}
		attachCallerCorrelation(ctx, props)
		m.trackEventAsync(ctx, analytics.EventClientInitialized, props)
	case "prompts/get":
		if promptParams, ok := params.(*mcp.GetPromptParams); ok && promptParams != nil {
			props[analytics.AttrPromptName] = promptParams.Name
			attachCallerCorrelation(ctx, props)
			m.trackEventAsync(ctx, analytics.EventPromptFetched, props)
		}
	case "resources/read":
		if resourceParams, ok := params.(*mcp.ReadResourceParams); ok && resourceParams != nil {
			props[analytics.AttrResourceURI] = resourceParams.URI
			attachCallerCorrelation(ctx, props)
			m.trackEventAsync(ctx, analytics.EventResourceFetched, props)
		}
	}
}

func redactedRequestParams(request mcp.Request) string {
	if request == nil {
		return logpkg.RedactedTruncAny(nil)
	}
	return logpkg.RedactedTruncAny(request.GetParams())
}

func (m *MCPServer) recordToolMetrics(ctx context.Context, toolName string, isErr bool, errorType, errorCode string, duration time.Duration) {
	if m.meters == nil {
		return
	}
	attrKVs := []attribute.KeyValue{
		otelpkg.GenAIToolNameKey.String(toolName),
		otelpkg.MCPToolIsErrorKey.Bool(isErr),
	}
	if errorType != "" {
		attrKVs = append(attrKVs, attribute.String("error.type", errorType))
	}
	if errorCode != "" {
		attrKVs = append(attrKVs, otelpkg.MCPToolErrorCodeKey.String(errorCode))
	}
	attrKVs = otelpkg.AppendMetricTenantURL(ctx, attrKVs)
	attrKVs = otelpkg.AppendClientSource(ctx, attrKVs)
	opts := metric.WithAttributes(attrKVs...)
	m.meters.ToolCalls.Add(ctx, 1, opts)
	m.meters.ToolCallDuration.Record(ctx, float64(duration)/float64(time.Millisecond), opts)
}

func (m *MCPServer) trackToolCall(ctx context.Context, request mcp.Request, toolName string, isErr bool, duration time.Duration, errorType string, aiQueryUsed *bool) {
	signozURL, ok := util.GetSigNozURL(ctx)
	if !ok || signozURL == "" {
		return
	}
	props := map[string]any{
		analytics.AttrTenantURL:   signozURL,
		analytics.AttrToolName:    toolName,
		analytics.AttrToolIsError: isErr,
		analytics.AttrDurationMs:  duration.Milliseconds(),
	}
	if errorType != "" {
		props[analytics.AttrErrorType] = errorType
	}
	if aiQueryUsed != nil {
		props[analytics.AttrAIQueryUsed] = *aiQueryUsed
	}
	attachRequestAnalytics(request, props)
	attachCallerCorrelation(ctx, props)
	m.trackEventAsync(ctx, analytics.EventToolCalled, props)
}

func toolOTelErrorType(err error, result *mcp.CallToolResult) string {
	if err != nil {
		return methodErrorType(err)
	}
	if result != nil && result.IsError {
		return "tool_error"
	}
	return ""
}

var errSecretBearingToolTelemetry = errors.New("secret-bearing tool failed")

func observableToolError(toolName string, err error) error {
	if err != nil && logpkg.IsSecretBearingTool(toolName) {
		return errSecretBearingToolTelemetry
	}
	return err
}

func observableToolResultErrorMessage(toolName string, result *mcp.CallToolResult) string {
	if logpkg.IsSecretBearingTool(toolName) {
		return errSecretBearingToolTelemetry.Error()
	}
	return extractToolErrorMessage(result)
}

func extractToolErrorMessage(result *mcp.CallToolResult) string {
	if result == nil || len(result.Content) == 0 {
		return "tool returned error result"
	}
	if tc, ok := result.Content[0].(*mcp.TextContent); ok && tc.Text != "" {
		return tc.Text
	}
	return "tool returned error result"
}

func toolAnalyticsErrorType(errorType, errorCode string) string {
	if errorCode != "" {
		return strings.ToLower(errorCode)
	}
	return errorType
}

func (m *MCPServer) runStdio(ctx context.Context, s *mcp.Server) error {
	m.logger.InfoContext(ctx, "MCP Server running in stdio mode")
	ctx = util.SetAPIKey(ctx, m.config.APIKey)
	ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
	ctx = util.SetTrustedSigNozURL(ctx, m.config.URL)
	ctx = util.SetClientSource(ctx, util.ClientSourceUserClient)
	return runPersistentTransport(ctx, s, &mcp.StdioTransport{})
}

func runPersistentTransport(ctx context.Context, s *mcp.Server, transport mcp.Transport) error {
	if err := s.Run(ctx, transport); err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return nil
		}
		return err
	}
	return nil
}

// SigNoz treats the auth scheme as case-insensitive per RFC 7235.
func stripBearerPrefix(authValue string) string {
	const prefix = "Bearer "
	if len(authValue) >= len(prefix) && strings.EqualFold(authValue[:len(prefix)], prefix) {
		return strings.TrimSpace(authValue[len(prefix):])
	}
	return strings.TrimSpace(authValue)
}

const (
	authModeNone                = "none"
	authModeSignozAPIKeyHeader  = "signoz-api-key-header"
	authModeAuthorizationBearer = "authorization-bearer"
	authModeOAuthAccessToken    = "oauth-access-token"
	authModeOAuthUserSession    = "oauth-user-session"
	authModeConfigAPIKey        = "config-api-key"

	authFailureExpiredOAuthToken   = "expired_oauth_token"
	authFailureInvalidOAuthToken   = "invalid_oauth_token"
	authFailureRejectedSession     = "rejected_session"
	authFailureInvalidSignozURL    = "invalid_signoz_url"
	authFailureMissingCredential   = "missing_credentials"
	authFailureMissingSignozURL    = "missing_signoz_url"
	authFailureDisallowedSignozURL = "disallowed_signoz_url"
)

func (m *MCPServer) enforceInstanceURLAllowlist(ctx context.Context, w http.ResponseWriter, r *http.Request, signozURL, authMode string) bool {
	if m.config.AllowsInstanceURL(signozURL) {
		return true
	}
	m.logAuthFailure(ctx, r, http.StatusForbidden, authFailureDisallowedSignozURL, authMode,
		"Tenant SigNoz URL is not permitted by the server allowlist", slog.String("mcp.tenant_url", signozURL))
	http.Error(w, util.InstanceURLNotPermittedMessage(), http.StatusForbidden)
	return false
}

func httpSpanName(_ string, r *http.Request) string {
	method := r.Method
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
	default:
		method = "_OTHER"
	}

	// otelhttp calls this again after ServeMux selects a pattern. Use only its
	// path, since patterns can include a method (GET also matches HEAD).
	if i := strings.IndexByte(r.Pattern, '/'); i >= 0 {
		return "HTTP " + method + " " + r.Pattern[i:]
	}
	return "HTTP " + method
}

func httpRequestSpanAttrs(r *http.Request) []attribute.KeyValue {
	if r == nil {
		return nil
	}

	attrs := []attribute.KeyValue{
		attribute.String("http.request.method", r.Method),
	}
	if r.URL != nil && r.URL.Path != "" {
		attrs = append(attrs, attribute.String("url.path", r.URL.Path))
	}
	if serverAddress := util.HTTPServerAddress(r); serverAddress != "" {
		attrs = append(attrs, attribute.String("server.address", serverAddress))
	}
	if clientAddress := util.HTTPClientAddress(r); clientAddress != "" {
		attrs = append(attrs, attribute.String("client.address", clientAddress))
	}
	if userAgent := util.HTTPUserAgent(r); userAgent != "" {
		attrs = append(attrs, attribute.String("user_agent.original", userAgent))
	}
	return attrs
}

func decorateAuthSpan(ctx context.Context, r *http.Request, authMode string, attrs ...attribute.KeyValue) {
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}

	spanAttrs := httpRequestSpanAttrs(r)
	if authMode != "" {
		spanAttrs = append(spanAttrs, attribute.String("mcp.auth.mode", authMode))
	}
	spanAttrs = append(spanAttrs, attrs...)
	span.SetAttributes(spanAttrs...)
}

func (m *MCPServer) logAuthFailure(ctx context.Context, r *http.Request, status int, reason, authMode, msg string, attrs ...slog.Attr) {
	decorateAuthSpan(ctx, r, authMode,
		attribute.Int("http.response.status_code", status),
		attribute.String("mcp.auth.failure_reason", reason),
	)
	if m.meters != nil {
		metricAttrs := []attribute.KeyValue{
			attribute.String("mcp.auth.failure_reason", reason),
			attribute.String("mcp.auth.mode", authMode),
		}
		metricAttrs = otelpkg.AppendMetricTenantURL(ctx, metricAttrs)
		metricAttrs = otelpkg.AppendClientSource(ctx, metricAttrs)
		m.meters.AuthFailures.Add(ctx, 1, metric.WithAttributes(metricAttrs...))
	}

	// A client retrying a disallowed URL can flood the logs.
	if reason == authFailureDisallowedSignozURL {
		return
	}

	logAttrs := []slog.Attr{
		slog.Int("http.response.status_code", status),
		slog.String("mcp.auth.failure_reason", reason),
		slog.String("mcp.auth.mode", authMode),
	}
	logAttrs = append(logAttrs, logpkg.HTTPRequestAttrs(r)...)
	logAttrs = append(logAttrs, attrs...)
	level := slog.LevelWarn
	if reason == authFailureExpiredOAuthToken || reason == authFailureMissingCredential {
		level = slog.LevelDebug
	}
	m.logger.LogAttrs(ctx, level, msg, logAttrs...)
}

func (m *MCPServer) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Bound caller-supplied values before telemetry sees them, including on early rejections.
		clientSource := util.NormalizeClientSource(r.Header.Get("X-SigNoz-Client-Source"))
		ctx = util.SetClientSource(ctx, clientSource)
		if threadID := util.NormalizeCallerCorrelationValue(r.Header.Get("X-SigNoz-Assistant-Thread-Id")); threadID != "" {
			ctx = util.SetAssistantThreadID(ctx, threadID)
		}
		if executionID := util.NormalizeCallerCorrelationValue(r.Header.Get("X-SigNoz-Assistant-Execution-Id")); executionID != "" {
			ctx = util.SetAssistantExecutionID(ctx, executionID)
		}

		if rootSpan := trace.SpanFromContext(ctx); rootSpan.IsRecording() {
			rootSpan.SetAttributes(otelpkg.AppendCallerCorrelation(ctx, nil)...)
		}

		// A server-issued OAuth token's tenant takes precedence over this header.
		customURL := r.Header.Get("X-SigNoz-URL")

		// SigNoz identifies direct credentials by header name, so preserve the incoming header.
		signozAPIKey := r.Header.Get("SIGNOZ-API-KEY")
		authHeader := r.Header.Get("Authorization")

		var apiKey string
		var signozURL string
		var usedOAuthToken bool
		authMode := authModeNone

		if signozAPIKey != "" {
			apiKey = stripBearerPrefix(signozAPIKey)
			authMode = authModeSignozAPIKeyHeader

			ctx = util.SetAPIKey(ctx, apiKey)
			ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
		} else if authHeader != "" {
			token := stripBearerPrefix(authHeader)
			if m.config.OAuthEnabled {
				credential, err := oauth.ResolveAccessToken(token, []byte(m.config.OAuthTokenSecret))
				if credential.IsUserSession() {
					authMode = authModeOAuthUserSession
				} else {
					authMode = authModeOAuthAccessToken
				}
				switch {
				case err == nil:
					apiKey = credential.Value
					signozURL = credential.SignozURL
					usedOAuthToken = true
					ctx = util.SetAPIKey(ctx, apiKey)
					ctx = util.SetAuthHeader(ctx, credential.AuthHeader)
				case errors.Is(err, oauth.ErrExpiredToken):
					// The tenant URL in an expired server-issued token is still trusted for telemetry.
					if credential.SignozURL != "" {
						ctx = util.SetTrustedSigNozURL(ctx, credential.SignozURL)
						if attr, ok := otelpkg.TenantURLAttr(ctx); ok {
							trace.SpanFromContext(ctx).SetAttributes(attr)
						}
					}
					m.logAuthFailure(ctx, r, http.StatusUnauthorized, authFailureExpiredOAuthToken, authMode, "OAuth access token expired")
					m.setOAuthChallenge(w, `error="invalid_token", error_description="access token expired"`)
					http.Error(w, "OAuth access token expired", http.StatusUnauthorized)
					return
				default:
					// Without a target URL, forwarding a stale bearer would mask the OAuth challenge.
					if customURL == "" && m.config.URL == "" {
						m.logAuthFailure(ctx, r, http.StatusUnauthorized, authFailureInvalidOAuthToken, authModeAuthorizationBearer, "Bearer token did not match OAuth token format and no SigNoz URL is available for legacy fallback")
						m.setOAuthChallenge(w, `error="invalid_token", error_description="access token is invalid"`)
						http.Error(w, "OAuth access token is invalid", http.StatusUnauthorized)
						return
					}
					apiKey = "Bearer " + token
					authMode = authModeAuthorizationBearer
					ctx = util.SetAPIKey(ctx, apiKey)
					ctx = util.SetAuthHeader(ctx, "Authorization")
					m.logger.DebugContext(ctx, "Bearer token did not match OAuth token format, forwarding as Authorization")
				}
			} else {
				apiKey = "Bearer " + token
				authMode = authModeAuthorizationBearer
				ctx = util.SetAPIKey(ctx, apiKey)
				ctx = util.SetAuthHeader(ctx, "Authorization")
			}

		} else if m.config.APIKey != "" {
			apiKey = m.config.APIKey
			authMode = authModeConfigAPIKey
			ctx = util.SetAPIKey(ctx, apiKey)
			ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
			m.logger.DebugContext(ctx, "Using API key from environment config")
		} else {
			m.logAuthFailure(ctx, r, http.StatusUnauthorized, authFailureMissingCredential, authMode, "No API key found in headers or environment")
			if m.config.OAuthEnabled {
				m.setOAuthChallenge(w, "")
			}
			http.Error(w, "Authorization or SIGNOZ-API-KEY header required", http.StatusUnauthorized)
			return
		}

		if usedOAuthToken {
			signozURL = m.config.ResolveInstanceURL(signozURL)
			ctx = util.SetTrustedSigNozURL(ctx, signozURL)
			if attr, ok := otelpkg.TenantURLAttr(ctx); ok {
				trace.SpanFromContext(ctx).SetAttributes(attr)
			}
			if !m.enforceInstanceURLAllowlist(ctx, w, r, signozURL, authMode) {
				return
			}
			decorateAuthSpan(ctx, r, authMode)
			r = r.WithContext(ctx)
			if authMode == authModeOAuthUserSession {
				m.serveUserSession(w, r, next)
				return
			}
			next.ServeHTTP(w, r)
			return
		}

		if customURL != "" {
			trimmed := strings.TrimSuffix(customURL, "/")
			normalized, err := util.NormalizeSigNozURL(trimmed)
			if err != nil {
				m.logAuthFailure(ctx, r, http.StatusBadRequest, authFailureInvalidSignozURL, authMode, "Invalid X-SigNoz-URL header",
					slog.String("url", customURL), logpkg.ErrAttr(err))
				http.Error(w, fmt.Sprintf("Invalid X-SigNoz-URL: %v", err), http.StatusBadRequest)
				return
			}
			normalized = m.config.ResolveInstanceURL(normalized)
			ctx = util.SetSigNozURL(ctx, normalized)
			// The server-held key belongs to SIGNOZ_URL only. A caller who
			// picks another instance must bring the credential for it.
			if authMode == authModeConfigAPIKey && normalized != m.config.URL {
				m.logAuthFailure(ctx, r, http.StatusUnauthorized, authFailureMissingCredential, authMode, "X-SigNoz-URL differs from SIGNOZ_URL and the request carries no credential")
				if m.config.OAuthEnabled {
					m.setOAuthChallenge(w, "")
				}
				http.Error(w, "Authorization or SIGNOZ-API-KEY header required when X-SigNoz-URL names another instance", http.StatusUnauthorized)
				return
			}
			if !m.enforceInstanceURLAllowlist(ctx, w, r, normalized, authMode) {
				return
			}
			signozURL = normalized
		} else if m.config.URL != "" {
			signozURL = m.config.URL
			m.logger.DebugContext(ctx, "Using URL from environment config", slog.String("mcp.tenant_url", signozURL))
		} else {
			m.logAuthFailure(ctx, r, http.StatusBadRequest, authFailureMissingSignozURL, authMode, "No SigNoz URL found in X-SigNoz-URL header or environment")
			http.Error(w, "SigNoz instance URL is required", http.StatusBadRequest)
			return
		}

		if signozURL == m.config.URL {
			ctx = util.SetTrustedSigNozURL(ctx, signozURL)
		}

		if attr, ok := otelpkg.TenantURLAttr(ctx); ok {
			trace.SpanFromContext(ctx).SetAttributes(attr)
		}
		decorateAuthSpan(ctx, r, authMode)

		r = r.WithContext(ctx)
		next.ServeHTTP(w, r)
	})
}

func (m *MCPServer) buildHTTP(s *mcp.Server) *http.Server {
	m.logger.Info("MCP Server running in HTTP mode")

	addr := net.JoinHostPort(m.config.Host, m.config.Port)

	mux := http.NewServeMux()

	// Keep dependency failures from triggering Kubernetes container restarts.
	mux.HandleFunc("/livez", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "ok")
	})

	// Wait for the docs index before Kubernetes routes traffic here.
	// Keep /healthz for clients that use the SigNoz health endpoint.
	readyHandler := func(w http.ResponseWriter, r *http.Request) {
		if m.handler == nil || !m.handler.DocsIndexReady() {
			http.Error(w, "docs index not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprint(w, "ok")
	}
	mux.HandleFunc("/readyz", readyHandler)
	mux.HandleFunc("/healthz", readyHandler)

	if token := m.config.OpenAIAppsChallengeToken; token != "" {
		mux.HandleFunc("GET /.well-known/openai-apps-challenge", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = fmt.Fprint(w, token)
		})
	}

	if m.config.OAuthEnabled {
		m.registerServerCard(mux)
		oauthHandler := oauth.NewHandler(m.logger, m.config, m.trackOAuthEvent, m.meters)
		mux.HandleFunc("GET /.well-known/oauth-protected-resource", oauthHandler.HandleProtectedResourceMetadata)
		mux.HandleFunc("GET /.well-known/oauth-authorization-server", oauthHandler.HandleAuthorizationServerMetadata)
		mux.HandleFunc("POST /oauth/register", oauthHandler.HandleRegisterClient)
		mux.HandleFunc("GET /oauth/authorize", oauthHandler.HandleAuthorizePage)
		mux.HandleFunc("POST /oauth/authorize", oauthHandler.HandleAuthorizeSubmit)
		mux.HandleFunc("GET /mcp/oauth/callback", oauthHandler.HandleCallback)
		mux.HandleFunc("POST /oauth/token", oauthHandler.HandleToken)
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, m.streamableHTTPOptions())
	endpoint := m.withCloudSetup(m.authMiddleware(withSkillPreference(tools.WithHTTPReadCancellation(mcpHandler))))
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(m.maxBytesMiddleware(endpoint)))

	m.logger.Info("Listening for MCP clients",
		slog.String("addr", addr),
		slog.String("mcp_endpoint", "/mcp"))

	handler := otelhttp.NewHandler(mux, "signoz-mcp-server", otelhttp.WithSpanNameFormatter(httpSpanName))

	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Leave WriteTimeout unset because tool calls can outlast the read timeout.
		MaxHeaderBytes: 1 << 20,
	}

	return srv
}

func (m *MCPServer) streamableHTTPOptions() *mcp.StreamableHTTPOptions {
	limit := int64(m.config.MaxRequestBytes)
	if limit <= 0 {
		limit = -1
	}
	return &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		Logger:                       slog.New(&sdkLogHandler{next: m.logger.Handler()}),
		MaxRequestBodyBytes:          limit,
		PropagateRequestCancellation: true,
	}
}

func (m *MCPServer) setOAuthChallenge(w http.ResponseWriter, extra string) {
	if !m.config.OAuthEnabled {
		return
	}

	resourceMetadata := m.oauthResourceMetadataURL()
	if extra == "" {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s"`, resourceMetadata))
		return
	}

	w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer %s, resource_metadata="%s"`, extra, resourceMetadata))
}

func (m *MCPServer) oauthResourceMetadataURL() string {
	return strings.TrimSuffix(m.config.OAuthIssuerURL, "/") + "/.well-known/oauth-protected-resource"
}
