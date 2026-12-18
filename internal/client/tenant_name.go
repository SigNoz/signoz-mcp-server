package client

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

type tenantLookupKey struct{}

// TenantName is for tracing only. The deployment name is stable for the
// lifetime of the credential-scoped client, even when the hostname is an alias.
func (s *SigNoz) TenantName(ctx context.Context) string {
	s.tenantMu.Lock()
	defer s.tenantMu.Unlock()
	if s.tenantLookupDone || time.Now().Before(s.tenantRetryAt) || ctx.Err() != nil {
		return s.tenantName
	}

	s.tenantName, s.tenantLookupDone = s.fetchTenantName(ctx)
	if !s.tenantLookupDone && ctx.Err() == nil {
		s.tenantRetryAt = time.Now().Add(time.Minute)
	}
	return s.tenantName
}

func (s *SigNoz) CachedTenantName() string {
	s.tenantMu.Lock()
	defer s.tenantMu.Unlock()
	return s.tenantName
}

func (s *SigNoz) fetchTenantName(ctx context.Context) (name string, done bool) {
	req, err := apiclient.NewGetHostsRequest(s.apiServer())
	if err != nil {
		s.logger.WarnContext(ctx, "Cannot build SigNoz deployment lookup for tracing")
		return "", false
	}

	// The lookup cannot carry its own result. Skip instrumentation for this
	// one request and use the same single, size-limited read as /me.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	status, body, err := s.doValidationRequest(context.WithValue(ctx, tenantLookupKey{}, true), req)
	if err != nil || status != http.StatusOK {
		s.logger.DebugContext(ctx, "SigNoz deployment name unavailable for tracing", slog.Int("status", status))
		// Self-hosted instances can lack the route or report it as unsupported.
		return "", status == http.StatusNotFound || status == http.StatusNotImplemented
	}
	var response apiclient.GetHostsResponse
	if err := json.Unmarshal(body, &response.JSON200); err != nil || response.JSON200 == nil || response.JSON200.Status != "success" {
		s.logger.WarnContext(ctx, "Cannot read the SigNoz deployment hosts response")
		return "", false
	}
	// Omit oversized values instead of conflating deployments with a shared prefix.
	name = response.JSON200.Data.Name
	if name == "" || name != util.NormalizeCallerCorrelationValue(name) {
		s.logger.WarnContext(ctx, "SigNoz deployment hosts response has a missing or invalid data.name")
		return "", false
	}
	return name, true
}
