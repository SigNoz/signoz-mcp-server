package mcp_server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/SigNoz/signoz-mcp-server/internal/testutil/oteltest"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

func TestQueryTelemetryLinksGatewayAndCountsRetriedQueryOnce(t *testing.T) {
	previous := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(previous) })

	var attempts atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v5/query_range" {
			http.NotFound(w, r)
			return
		}
		if attempts.Add(1) == 1 {
			http.Error(w, "service unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"success","data":{"type":"scalar","data":{"results":[{"queryName":"A","columns":[],"data":[]}]}}}`)
	}))
	t.Cleanup(upstream.Close)
	m, reader, exporter := testServerWithTelemetry(t, logpkg.New("error"))
	m.config.URL, m.config.APIKey = upstream.URL, "test-key"
	server := m.newSDKServer()
	m.handler.RegisterLogsHandlers(server)
	body := protocolRequestJSON(t, 1, "tools/call", map[string]any{
		"name": "signoz_aggregate_logs", "arguments": map[string]any{"aggregations": "count()", "timeRange": "7d"},
	})
	const traceID = "0af7651916cd43dd8448eb211c80319c"
	const parent = "b7ad6b7169203331"
	res := protocolPOST(t, m.buildHTTP(server).Handler, body, http.Header{
		"Mcp-Protocol-Version":   {"2025-11-25"},
		"Traceparent":            {"00-" + traceID + "-" + parent + "-01"},
		"X-SigNoz-Client-Source": {"ai-assistant"},
	})
	require.Equal(t, http.StatusOK, res.status)
	require.Equal(t, int32(2), attempts.Load())
	var metrics metricdata.ResourceMetrics
	require.NoError(t, reader.Collect(t.Context(), &metrics))
	calls, ok := oteltest.FindInt64SumMetric(metrics, "mcp.query.calls")
	require.True(t, ok, "missing mcp.query.calls")
	require.Len(t, calls.DataPoints, 1)
	require.Equal(t, int64(1), calls.DataPoints[0].Value)
	require.Equal(t, attribute.NewSet(
		attribute.String("mcp.client_source", "ai-assistant"),
		attribute.String("mcp.query.language", "builder_query"),
		attribute.String("mcp.query.signal", "logs"),
		attribute.String("mcp.query.range", "7d_to_30d"),
		attribute.String("mcp.tool.outcome", "success"),
		attribute.Bool("mcp.http.disconnected", false),
	), calls.DataPoints[0].Attributes)
	upstreamCalls, ok := oteltest.FindInt64SumMetric(metrics, "mcp.upstream.attempts")
	require.True(t, ok)
	counts := map[string]int64{}
	for _, point := range upstreamCalls.DataPoints {
		reason, _ := point.Attributes.Value("mcp.retry.reason")
		counts[reason.AsString()] += point.Value
	}
	require.Equal(t, map[string]int64{"initial": 1, "503": 1}, counts)
	span := aggregateLogsSpan(t, exporter)
	require.Equal(t, traceID, span.SpanContext.TraceID().String())
	require.Subset(t, span.Attributes, []attribute.KeyValue{
		attribute.String("mcp.http.remote_parent_span_id", parent),
		attribute.Int("mcp.upstream.retry_count", 1),
	})
}

func aggregateLogsSpan(t *testing.T, exporter *tracetest.InMemoryExporter) tracetest.SpanStub {
	t.Helper()
	for _, span := range exporter.GetSpans() {
		if span.Name == "tools/call signoz_aggregate_logs" {
			return span
		}
	}
	t.Fatal("missing aggregate logs tool span")
	return tracetest.SpanStub{}
}
