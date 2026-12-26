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
	feedbackSink  FeedbackSink
	// Rate-limit validation warnings per tool, direction, path, and constraint. Counters stay exact.
	validationLogs sync.Map

	// The SDK silently replaces duplicate names. Route all registrations through
	// the checked helpers in registration.go.
	registrationMu sync.RWMutex
	registrations  map[registrationKey]struct{}
	// Nested tool calls must still validate their arguments. Guarded by registrationMu.
	validatedTools map[registrationKey]mcp.ToolHandlerFunc

	// Tests bypass the tenant cache with a mock client.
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

// Both transports put the tenant's API key and SigNoz URL in the context before dispatch.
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

	// Custom headers may contain proxy credentials intended only for SIGNOZ_URL.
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
