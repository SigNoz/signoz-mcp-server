package mcp_server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestOpenAIAppsChallenge(t *testing.T) {
	t.Setenv(config.OAuthEnabledEnv, "true")

	for _, tc := range []struct {
		name   string
		token  string
		status int
	}{
		{name: "returns the configured token without authentication", token: "test-openai-challenge", status: http.StatusOK},
		{name: "route is unavailable without a token", status: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENAI_APPS_CHALLENGE_TOKEN", tc.token)
			cfg, err := config.LoadConfig()
			require.NoError(t, err)
			server := NewMCPServer(logpkg.New("error"), nil, cfg, nil, nil)

			request := httptest.NewRequest(http.MethodGet, "/.well-known/openai-apps-challenge", nil)
			response := httptest.NewRecorder()
			server.buildHTTP(server.newSDKServer()).Handler.ServeHTTP(response, request)

			require.Equal(t, tc.status, response.Code)
			if tc.token != "" {
				require.Equal(t, "text/plain; charset=utf-8", response.Header().Get("Content-Type"))
				require.Equal(t, tc.token, response.Body.String())
			}
		})
	}
}
