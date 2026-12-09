package tools

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// A SigNoz started with SIGNOZ_IDENTN_IMPERSONATION_ENABLED=true serves every
// request as its root user and has no API keys to check.
func TestToolHandlers_ImpersonationReachesSigNozURLWithoutAPIKey(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, sent := r.Header["Signoz-Api-Key"]; sent {
			t.Errorf("%s %s carried a SIGNOZ-API-KEY header; impersonation sends none", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/global/config":
			_, _ = w.Write([]byte(`{"data":{"external_url":""}}`))
		case "/api/v2/dashboards":
			_, _ = w.Write([]byte(`{"data":{"dashboards":[{"id":"abc-123","name":"Hosts"}],"tags":[],"total":1}}`))
		default:
			t.Errorf("unexpected API request: %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(backend.Close)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("a request without a credential reached an instance other than SIGNOZ_URL: %s", r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(other.Close)

	t.Setenv(config.TransportMode, "stdio")
	t.Setenv(config.SignozURL, backend.URL)
	t.Setenv(config.SignozApiKey, "")
	t.Setenv("SIGNOZ_IMPERSONATION_ENABLED", "true")
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateConfig(); err != nil {
		t.Fatalf("stdio config without an API key: %v", err)
	}
	h := NewHandler(logpkg.New("error"), cfg)

	// The stdio transport puts the configured key, here empty, on every request.
	ctx := util.SetAPIKey(util.SetSigNozURL(testCtx(), cfg.URL), cfg.APIKey)
	result, err := h.handleListDashboards(ctx, makeToolRequest("signoz_list_dashboards", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		t.Fatalf("handler returned error result: %s", textContent(t, result))
	}
	if body := textContent(t, result); !strings.Contains(body, `"id":"abc-123"`) {
		t.Fatalf("dashboards from SIGNOZ_URL missing from result: %s", body)
	}

	ctx = util.SetAPIKey(util.SetSigNozURL(testCtx(), other.URL), "")
	result, err = h.handleListDashboards(ctx, makeToolRequest("signoz_list_dashboards", map[string]any{}))
	if err != nil {
		t.Fatal(err)
	}
	if got := resultCode(t, result); got != CodeUnauthorized {
		t.Fatalf("credential-less request to another instance: code = %q, want %q", got, CodeUnauthorized)
	}
}
