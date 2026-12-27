package mcp_server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/pkg/analytics/noopanalytics"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestPublicOAuthRegistrationSharesOneBudgetPerServer(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:     true,
		OAuthIssuerURL:   "https://mcp.example.com",
		OAuthTokenSecret: "0123456789abcdef0123456789abcdef",
		MaxRequestBytes:  16,
	}
	m := NewMCPServer(logpkg.New("error"), nil, cfg, noopanalytics.New(), nil)
	handler := m.buildHTTP(m.newSDKServer()).Handler
	synctest.Test(t, func(t *testing.T) {
		const valid = `{"client_name":"Desktop","redirect_uris":["http://127.0.0.1:4567/cb"]}`
		register := func(body string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(http.MethodPost, "/oauth/register", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			return rr
		}
		require.Equal(t, http.StatusBadRequest, register("{}").Code)
		for range 29 {
			require.Equal(t, http.StatusCreated, register(valid).Code)
		}

		body := strings.NewReader(valid)
		req := httptest.NewRequest(http.MethodPost, "/oauth/register", body)
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "192.0.2.50:4321"
		req.Header.Set("X-Forwarded-For", "192.0.2.99")
		req.Header.Set("X-Real-IP", "192.0.2.99")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		require.Equal(t, http.StatusTooManyRequests, rr.Code)
		require.Equal(t, len(valid), body.Len(), "throttle before reading the body")
		require.Equal(t, "1", rr.Header().Get("Retry-After"))
		var result map[string]string
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &result))
		require.Equal(t, "temporarily_unavailable", result["error"])

		discovery := httptest.NewRecorder()
		handler.ServeHTTP(discovery, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-authorization-server", nil))
		require.Equal(t, http.StatusOK, discovery.Code)
		require.Contains(t, discovery.Body.String(), cfg.OAuthIssuerURL+"/oauth/register")
		time.Sleep(time.Second)
		for range 5 {
			require.Equal(t, http.StatusCreated, register(valid).Code)
		}
		require.Equal(t, http.StatusTooManyRequests, register(valid).Code)
	})
}

func TestProductionHTTPDeclaredBodyLimitPrecedesAuthentication(t *testing.T) {
	logger := logpkg.New("error")
	cfg := &config.Config{
		URL:             "https://tenant.example.com",
		ClientCacheSize: 1,
		ClientCacheTTL:  time.Minute,
		MaxRequestBytes: 16,
	}
	m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, noopanalytics.New(), nil)
	handler := m.buildHTTP(m.newSDKServer()).Handler

	oversized := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(strings.Repeat("x", 17)))
	oversizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(oversizedResponse, oversized)
	if oversizedResponse.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status = %d, want 413", oversizedResponse.Code)
	}

	unauthenticated := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
	unauthenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthenticatedResponse, unauthenticated)
	if unauthenticatedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("under-limit unauthenticated status = %d, want 401", unauthenticatedResponse.Code)
	}
}

func TestProductionHTTPStatelessMethods(t *testing.T) {
	oracle := newWireOracle(t)
	t.Cleanup(oracle.close)

	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/mcp", nil)
			req.Header.Set("Mcp-Session-Id", "client-supplied-session")
			rr := httptest.NewRecorder()
			oracle.handler.ServeHTTP(rr, req)

			if rr.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 405; body=%s", rr.Code, rr.Body.String())
			}
			if got := rr.Header().Get("Allow"); got != http.MethodPost {
				t.Fatalf("Allow = %q, want POST", got)
			}
			if got := rr.Header().Get("Mcp-Session-Id"); got != "" {
				t.Fatalf("Mcp-Session-Id = %q, want absent", got)
			}
		})
	}
}

func TestProductionHTTPCrossOriginProtection(t *testing.T) {
	oracle := newWireOracle(t)
	t.Cleanup(oracle.close)
	body := protocolRequestJSON(t, 61, "tools/list", map[string]any{})

	tests := []struct {
		name       string
		origin     string
		fetchSite  string
		wantStatus int
	}{
		{name: "non-browser request", wantStatus: http.StatusOK},
		{name: "same origin", origin: "http://example.com", wantStatus: http.StatusOK},
		{name: "same-origin fetch metadata", origin: "http://example.com", fetchSite: "same-origin", wantStatus: http.StatusOK},
		{name: "cross origin", origin: "https://attacker.example", wantStatus: http.StatusForbidden},
		{name: "cross-site fetch metadata", origin: "http://example.com", fetchSite: "cross-site", wantStatus: http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := http.Header{"Mcp-Protocol-Version": {"2025-11-25"}}
			if tt.origin != "" {
				headers.Set("Origin", tt.origin)
			}
			if tt.fetchSite != "" {
				headers.Set("Sec-Fetch-Site", tt.fetchSite)
			}
			response := protocolPOST(t, oracle.handler, body, headers)
			if response.status != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", response.status, tt.wantStatus, response.body)
			}
		})
	}
}

func TestProductionHTTPCloudSetup(t *testing.T) {
	const issuer = "https://mcp.us2.signoz.cloud"
	logger := logpkg.New("error")
	handlerFor := func(issuerURL string, oauth bool) http.Handler {
		cfg := &config.Config{
			URL: "https://tenant.example.com", ClientCacheSize: 1, ClientCacheTTL: time.Minute,
			OAuthEnabled: oauth, OAuthIssuerURL: issuerURL,
		}
		m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, noopanalytics.New(), nil)
		return m.buildHTTP(m.newSDKServer()).Handler
	}
	handler := handlerFor(issuer, true)

	t.Run("browser gets setup for configured region", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "https://other.example.com/mcp?region=other.example.com", nil)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("X-Forwarded-Host", "other.example.com")
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || !strings.HasPrefix(rr.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("browser got %d %q, want HTML setup", rr.Code, rr.Header().Get("Content-Type"))
		}
		if !strings.Contains(rr.Body.String(), "codex mcp add signoz --url https://mcp.us2.signoz.cloud/mcp") ||
			strings.Contains(rr.Body.String(), "other.example.com") || strings.Contains(rr.Body.String(), "tenant.example.com") {
			t.Error("setup must use the public OAuth issuer, never request or tenant data")
		}
		if rr.Header().Get("Cache-Control") != "no-store" || rr.Header().Get("WWW-Authenticate") != "" {
			t.Errorf("setup must be uncacheable and carry no credential challenge, got %v", rr.Header())
		}
	})

	t.Run("regional link selects its own endpoint", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
		req.Header.Add("Accept", "*/*")
		req.Header.Add("Accept", "Text/HTML;q=0.8")
		rr := httptest.NewRecorder()
		handlerFor("https://mcp.eu.signoz.cloud", true).ServeHTTP(rr, req)
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "--transport http signoz https://mcp.eu.signoz.cloud/mcp") {
			t.Errorf("EU setup must give the EU endpoint to Claude Code, got status %d", rr.Code)
		}
	})

	for _, tc := range []struct {
		name, method, accept, header string
	}{
		{"no preference", "GET", "", ""},
		{"wildcard", "GET", "*/*", ""},
		{"HTML refused", "GET", "text/html;q=0, */*", ""},
		{"invalid preference", "GET", "text/html;q=bad", ""},
		{"SSE client", "GET", "text/html, text/event-stream", ""},
		{"JSON client", "GET", "application/json, text/html", ""},
		{"protocol request", "GET", "text/html", "Mcp-Protocol-Version"},
		{"session request", "GET", "text/html", "Mcp-Session-Id"},
		{"instance header", "GET", "text/html", "X-SigNoz-URL"},
		{"HEAD", "HEAD", "text/html", ""},
		{"POST", "POST", "text/html", ""},
		{"DELETE", "DELETE", "text/html", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "/mcp", nil)
			req.Header.Set("Accept", tc.accept)
			if tc.header != "" {
				req.Header.Set(tc.header, "client-supplied")
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized || rr.Header().Get("WWW-Authenticate") != `Bearer resource_metadata="https://mcp.us2.signoz.cloud/.well-known/oauth-protected-resource"` {
				t.Fatalf("expected OAuth challenge, got %d %v", rr.Code, rr.Header())
			}
		})
	}

	for _, header := range []string{"Authorization", "SIGNOZ-API-KEY"} {
		t.Run(header, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/mcp", nil)
			req.Header.Set("Accept", "text/html")
			req.Header.Set(header, "Bearer test-key")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusMethodNotAllowed || rr.Header().Get("Allow") != "POST" {
				t.Fatalf("credentialed GET must reach the SDK, got %d %v", rr.Code, rr.Header())
			}
		})
	}

	t.Run("outside hosted OAuth", func(t *testing.T) {
		for _, h := range []http.Handler{handlerFor("https://mcp.example.com", true), handlerFor(issuer, false)} {
			req := httptest.NewRequest(http.MethodGet, issuer+"/mcp", nil)
			req.Header.Set("Accept", "text/html")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != http.StatusUnauthorized {
				t.Errorf("host header must not enable cloud setup, got %d", rr.Code)
			}
		}
	})
}
