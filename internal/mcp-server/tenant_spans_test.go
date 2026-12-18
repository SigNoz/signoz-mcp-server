package mcp_server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/internal/oauth"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"go.opentelemetry.io/otel/trace"
)

func TestToolSpansIdentifyDeploymentBeforeValidation(t *testing.T) {
	// Recorded from the pinned SigNoz GetHosts handler with synthetic deployment and license providers.
	hosts, err := os.ReadFile("testdata/deployment-hosts.json")
	if err != nil {
		t.Fatal(err)
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		key := r.Header.Get("SIGNOZ-API-KEY")
		switch r.URL.Path {
		case "/api/v2/zeus/hosts":
			if key == "other-key" {
				_, _ = w.Write([]byte(`{"status":"success","data":{"hosts":[{"name":"alias"}]}}`))
				return
			}
			_, _ = w.Write(hosts)
		case "/api/v1/global/config":
			_, _ = w.Write([]byte(`{"data":{"external_url":""}}`))
		case "/api/v2/services":
			if key == "limited-key" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"serviceName":"cart"}]}`))
		default:
			t.Errorf("unexpected upstream path %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	server, _, exporter := testServerWithTelemetry(t, logpkg.New("error"))
	server.config.URL = backend.URL
	sdk := server.newSDKServer()
	server.handler.RegisterServiceHandlers(sdk)
	handler := server.buildHTTP(sdk).Handler
	const tool = "signoz_list_services"

	for _, tc := range []struct {
		name, key          string
		args               map[string]any
		wantCode, wantName string
	}{
		{"local rejection on a cold cache", "service-key", map[string]any{"timeRange": "invalid"}, tools.CodeValidationFailed, "quiet-otter"},
		{"successful upstream call", "service-key", map[string]any{}, "", "quiet-otter"},
		{"upstream permission denied", "limited-key", map[string]any{}, tools.CodePermissionDenied, "quiet-otter"},
		{"missing name on another credential", "other-key", map[string]any{}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exporter.Reset()
			headers := modernHeaders("tools/call", tool)
			headers.Set("SIGNOZ-API-KEY", tc.key)
			body := protocolRequestJSON(t, 1, "tools/call", modernParams(nil, map[string]any{"name": tool, "arguments": tc.args}))
			response := protocolPOST(t, handler, body, headers)
			result, _ := response.wire["result"].(map[string]any)
			structured, _ := result["structuredContent"].(map[string]any)
			if tc.wantCode != "" {
				if result["isError"] != true || structured["code"] != tc.wantCode {
					t.Fatalf("want %s, got %s", tc.wantCode, response.body)
				}
			} else if result["isError"] == true || !bytes.Contains(response.body, []byte(`"serviceName":"cart"`)) {
				t.Fatalf("service unavailable: %s", response.body)
			}
			var root, call, child bool
			for _, span := range exporter.GetSpans() {
				name, ok := spanAttrValue(span.Attributes, "signoz.tenant.name")
				if ok != (tc.wantName != "") || name.AsString() != tc.wantName {
					t.Errorf("%s deployment = %q, want %q", span.Name, name.AsString(), tc.wantName)
				}
				switch span.Name {
				case "HTTP POST /mcp":
					root = true
				case "tools/call " + tool:
					call = true
					if url, _ := spanAttrValue(span.Attributes, otelpkg.MCPTenantURLKey); url.AsString() != backend.URL {
						t.Errorf("tool span lost mcp.tenant_url = %q", backend.URL)
					}
				}
				child = child || span.SpanKind == trace.SpanKindClient
			}
			if !root || !call || child != (tc.wantCode != tools.CodeValidationFailed) {
				t.Errorf("missing or unexpected spans: HTTP=%t tool=%t upstream=%t", root, call, child)
			}
		})
	}
}

func TestExpiredOAuthSpanUsesOnlyPreviouslyResolvedDeployment(t *testing.T) {
	var expired atomic.Bool
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if expired.Load() {
			t.Error("replayed an expired credential")
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"name":"warm-tenant"}}`))
	}))
	defer backend.Close()
	server, _, exporter := testServerWithTelemetry(t, logpkg.New("error"))
	server.config.URL = backend.URL
	server.config.OAuthEnabled = true
	server.config.OAuthTokenSecret = "0123456789abcdef0123456789abcdef"
	server.config.OAuthIssuerURL = "https://mcp.example.com"
	handler := server.buildHTTP(server.newSDKServer()).Handler
	request := func(key string, expiry time.Time) int {
		t.Helper()
		token, err := oauth.EncryptToken(key, backend.URL, "client", expiry, []byte(server.config.OAuthTokenSecret))
		if err != nil {
			t.Fatal(err)
		}
		headers := modernHeaders("tools/list", "")
		headers.Set("Authorization", "Bearer "+token)
		return protocolPOST(t, handler, protocolRequestJSON(t, 1, "tools/list", modernParams(nil, nil)), headers).status
	}
	if status := request("active-key", time.Now().Add(time.Hour)); status != http.StatusOK {
		t.Fatalf("initial request status = %d", status)
	}
	expired.Store(true)
	for _, key := range []string{"active-key", "unknown-key"} {
		exporter.Reset()
		if status := request(key, time.Now().Add(-time.Hour)); status != http.StatusUnauthorized {
			t.Fatalf("expired token status = %d", status)
		}
		spans := exporter.GetSpans()
		if len(spans) == 0 {
			t.Fatal("missing expired request span")
		}
		for _, span := range spans {
			name, ok := spanAttrValue(span.Attributes, "signoz.tenant.name")
			if ok != (key == "active-key") || (ok && name.AsString() != "warm-tenant") {
				t.Fatalf("expired token with key %q has unexpected deployment %q", key, name.AsString())
			}
		}
	}
}
