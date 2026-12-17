package mcp_server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestServerCardDiscovery(t *testing.T) {
	cfg := &config.Config{OAuthEnabled: true, OAuthIssuerURL: "https://mcp.example.org/", URL: "https://private.example.org"}
	server := NewMCPServer(logpkg.New("error"), nil, cfg, nil, nil)
	handler := server.buildHTTP(server.newSDKServer()).Handler
	request := func(method, path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://untrusted.example"+path, nil)
		r.Header.Set("Origin", "https://client.example")
		r.Header.Set("X-Forwarded-Host", "untrusted.example")
		r.Header.Set("X-SigNoz-URL", "https://tenant.example")
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}

	const path = "/mcp/server-card"
	w := request(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "application/mcp-server-card+json", w.Header().Get("Content-Type"))
	require.Equal(t, "*", w.Header().Get("Access-Control-Allow-Origin"))
	var card struct {
		Remotes []map[string]string `json:"remotes"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &card))
	require.Equal(t, []map[string]string{{"type": "streamable-http", "url": "https://mcp.example.org/mcp"}}, card.Remotes)
	require.NotContains(t, w.Body.String(), "private.example.org")

	etag := w.Header().Get("ETag")
	require.NotEmpty(t, etag)
	require.Equal(t, http.StatusNotModified, request(http.MethodGet, path, etag).Code)
	preflight := request(http.MethodOptions, path, "")
	require.Equal(t, http.StatusNoContent, preflight.Code)
	require.Contains(t, preflight.Header().Get("Access-Control-Allow-Headers"), "If-None-Match")
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/mcp", "").Code)
}

func TestServerCardRequiresPublicOrigin(t *testing.T) {
	for _, issuer := range []string{"", "http://mcp.example.org", "https://user:password@mcp.example.org", "https://mcp.example.org?token=secret"} {
		cfg := &config.Config{OAuthEnabled: true, OAuthIssuerURL: issuer}
		server := NewMCPServer(logpkg.New("error"), nil, cfg, nil, nil)
		w := httptest.NewRecorder()
		server.buildHTTP(server.newSDKServer()).Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/mcp/server-card", nil))
		require.Equal(t, http.StatusNotFound, w.Code)
	}
}
