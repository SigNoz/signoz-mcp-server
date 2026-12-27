package otel

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/SigNoz/signoz-mcp-server/internal/testutil/oteltest"
)

func TestHTTPClientMetricsOmitWorkspaceDestinations(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	provider := newMeterProvider(resource.Empty(), reader)
	defer func() { _ = provider.Shutdown(context.Background()) }()
	tracer := sdktrace.NewTracerProvider()
	defer func() { _ = tracer.Shutdown(context.Background()) }()
	client := http.Client{Transport: otelhttp.NewTransport(nil, otelhttp.WithMeterProvider(provider), otelhttp.WithTracerProvider(tracer))}

	for range 2 {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		t.Cleanup(upstream.Close)
		resp, err := client.Get(upstream.URL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	duration, ok := oteltest.FindFloat64HistogramMetric(metrics, "http.client.request.duration")
	if !ok || len(duration.DataPoints) != 1 || duration.DataPoints[0].Count != 2 {
		t.Fatal("two rejected destinations should share one HTTP client duration series")
	}
	point := duration.DataPoints[0]
	if point.Attributes.HasValue("server.address") || point.Attributes.HasValue("server.port") {
		t.Errorf("HTTP client metric includes the workspace destination: %v", point.Attributes)
	}
	for _, sample := range point.Exemplars {
		for _, attr := range sample.FilteredAttributes {
			if attr.Key == "server.address" || attr.Key == "server.port" {
				t.Errorf("HTTP client exemplar includes %s", attr.Key)
			}
		}
	}
}
