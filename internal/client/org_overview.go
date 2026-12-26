package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
)

// GetOrgOverview returns raw stats so sourceStats includes new upstream fields.
func (s *SigNoz) GetOrgOverview(ctx context.Context) (json.RawMessage, error) {
	s.logger.DebugContext(s.ensureTenantContext(ctx), "Fetching deployment overview")

	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetStats(ctx)
	})
	if err != nil {
		return nil, fmt.Errorf("organization overview: %w", err)
	}

	return body, nil
}

func (s *SigNoz) GetFeatures(ctx context.Context) (json.RawMessage, error) {
	s.logger.DebugContext(s.ensureTenantContext(ctx), "Fetching feature flags")

	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetFeatures(ctx)
	})
	if err != nil {
		return nil, fmt.Errorf("feature flags: %w", err)
	}

	return body, nil
}
