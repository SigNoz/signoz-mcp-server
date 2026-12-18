package tools

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	expirable "github.com/hashicorp/golang-lru/v2/expirable"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/config"
	docsindex "github.com/SigNoz/signoz-mcp-server/internal/docs"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

type Handler struct {
	logger        *slog.Logger
	clientCache   *expirable.LRU[string, *signozclient.SigNoz]
	config        *config.Config
	customHeaders map[string]string
	meters        *otelpkg.Meters
	docsIndex     *docsindex.IndexRegistry
	// feedbackSink is nil when this server sends no analytics.
	feedbackSink FeedbackSink
	// validationLogs rate-limits representative validation request WARNs per
	// bounded tool/direction/path/constraint tuple; counters remain exact.
	validationLogs sync.Map

	// registrations tracks the names advertised through each composed SDK
	// server. The official SDK stores registrations in maps and replaces a
	// prior entry, so every production registration must pass through the
	// checked helpers in registration.go.
	registrationMu sync.RWMutex
	registrations  map[registrationKey]struct{}
	// validatedTools holds each registered tool's handler behind its schema
	// validation, for a tool that runs another tool's query. Guarded by
	// registrationMu.
	validatedTools map[registrationKey]mcp.ToolHandlerFunc

	// clientOverride, when non-nil, is returned by GetClient instead of
	// looking up the cache. This exists solely to support unit testing
	// with mock clients.
	clientOverride signozclient.Client
}

func (h *Handler) SetMeters(meters *otelpkg.Meters) {
	h.meters = meters
}

func (h *Handler) SetDocsIndex(registry *docsindex.IndexRegistry) {
	h.docsIndex = registry
}

func (h *Handler) DocsIndexReady() bool {
	return h != nil && h.docsIndex != nil && h.docsIndex.Ready()
}

// CachedOAuthTenantName never creates a client or makes a request with a
// credential recovered from an expired grant.
func (h *Handler) CachedOAuthTenantName(apiKey, signozURL string) string {
	key := util.HashTenantKey(signozclient.SignozApiKey, apiKey, h.config.ResolveInstanceURL(signozURL))
	if client, ok := h.clientCache.Peek(key); ok {
		return client.CachedTenantName()
	}
	return ""
}

func NewHandler(log *slog.Logger, cfg *config.Config) *Handler {
	return &Handler{
		logger:        log,
		clientCache:   expirable.NewLRU[string, *signozclient.SigNoz](cfg.ClientCacheSize, nil, cfg.ClientCacheTTL),
		config:        cfg,
		customHeaders: cfg.CustomHeaders,
	}
}

func (h *Handler) getResourceClient(ctx context.Context) (signozclient.Client, string, *mcp.CallToolResult) {
	client, err := h.GetClient(ctx)
	if err != nil {
		return nil, "", clientError(err)
	}
	base, err := client.GetExternalURL(ctx)
	if err != nil {
		return nil, "", upstreamError(err)
	}
	if base == "" {
		base, _ = util.GetSigNozURL(ctx)
	}
	return client, base, nil
}

// GetClient returns a cached SigNoz client for the tenant identified by
// the apiKey and signozURL stored in the request context.
// Both stdio and HTTP transports guarantee these values are present
// in the context before any tool handler is called.
func (h *Handler) GetClient(ctx context.Context) (signozclient.Client, error) {
	if h.clientOverride != nil {
		return h.clientOverride, nil
	}

	apiKey, _ := util.GetAPIKey(ctx)
	signozURL, _ := util.GetSigNozURL(ctx)
	authHeader, _ := util.GetAuthHeader(ctx)

	if apiKey == "" || signozURL == "" {
		return nil, fmt.Errorf("missing tenant credentials in context (apiKey or signozURL)")
	}

	if authHeader == "" {
		authHeader = "SIGNOZ-API-KEY"
	}

	// Producers that bypass the auth middleware, such as the OAuth analytics
	// path, still carry the origin form of the operator's instance.
	signozURL = h.config.ResolveInstanceURL(signozURL)
	cacheKey := util.HashTenantKey(authHeader, apiKey, signozURL)

	if cachedClient, ok := h.clientCache.Get(cacheKey); ok {
		return cachedClient, nil
	}

	// Only attach custom headers when the tenant URL matches the configured
	// SIGNOZ_URL to prevent leaking proxy-auth credentials (e.g. Cloudflare
	// Access tokens) to arbitrary third-party hosts.
	var headers map[string]string
	if signozURL == h.config.URL {
		headers = h.customHeaders
	}

	h.logger.DebugContext(ctx, "Creating new SigNoz client for tenant")
	newClient := signozclient.NewClient(h.logger, signozURL, apiKey, authHeader, headers)
	newClient.SetMeters(h.meters)
	h.clientCache.Add(cacheKey, newClient)
	return newClient, nil
}
