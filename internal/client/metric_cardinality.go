package client

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
)

// GetMetricCardinality returns each attribute's value count and samples,
// highest cardinality first, for the caller to classify. SigNoz requires
// metricName in the query string, where names can contain slashes.
func (s *SigNoz) GetMetricCardinality(ctx context.Context, name string, start, end int64) (json.RawMessage, error) {
	params := &apiclient.GetMetricAttributesParams{MetricName: name, Start: ptr(int(start)), End: ptr(int(end))}
	s.logger.DebugContext(s.ensureTenantContext(ctx), "Fetching metric cardinality", slog.String("metric", name))

	body, err := s.callAPI(ctx, DefaultQueryTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetMetricAttributes(ctx, params)
	})
	if err != nil {
		return nil, fmt.Errorf("cardinality lookup for %q: %w", name, err)
	}

	var probe struct {
		Data *struct {
			Attributes []json.RawMessage `json:"attributes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &probe); err != nil || probe.Data == nil || probe.Data.Attributes == nil {
		s.logger.WarnContext(ctx, "Unexpected response shape from metric attributes endpoint — upstream contract may have changed",
			slog.String("metric", name))
	}

	return json.RawMessage(body), nil
}
