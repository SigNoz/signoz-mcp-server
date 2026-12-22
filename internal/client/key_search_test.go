package client

import (
	"bytes"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func TestIngestionKeySearchDoesNotRecordTheTermInClientDiagnostics(t *testing.T) {
	const term = "pasted-credential-canary"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("name") != term {
			t.Error("search did not reach the gateway intact")
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprintf(w, `{"status":"error","error":{"code":"forbidden","message":"denied for %s"}}`, term)
	}))
	defer srv.Close()
	var logs bytes.Buffer
	client := NewClient(newBufferedLogger(&logs, slog.LevelDebug), srv.URL, "test", "SIGNOZ-API-KEY", nil)
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer func() { require.NoError(t, provider.Shutdown(t.Context())) }()
	ctx, span := provider.Tracer("test").Start(t.Context(), "key lookup")
	_, _, err := client.ListIngestionKeys(ctx, term, 1, 10)
	span.End()
	var failure *HTTPStatusError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, http.StatusForbidden, failure.StatusCode)
	require.NotContains(t, err.Error(), term)
	require.NotContains(t, logs.String(), term)
	require.NotContains(t, fmt.Sprintf("%#v", exporter.GetSpans()), term)
}
