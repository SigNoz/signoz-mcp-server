package oauth

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

func serveRegistration(req *http.Request) *httptest.ResponseRecorder {
	handler := NewHandler(logpkg.New("error"), &config.Config{
		OAuthEnabled:     true,
		OAuthTokenSecret: "0123456789abcdef0123456789abcdef",
	}, nil, nil)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	handler.HandleRegisterClient(rr, req)
	return rr
}

func requireRegistrationError(t *testing.T, rr *httptest.ResponseRecorder, status int, code, detail string) {
	t.Helper()
	require.Equal(t, status, rr.Code)
	var result map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &result))
	require.Equal(t, code, result["error"])
	require.Contains(t, result["error_description"], detail)
}

func TestRegisterClientBoundsEntireBody(t *testing.T) {
	const valid = `{"client_name":"Desktop","redirect_uris":["https://example.com/cb"],"token_endpoint_auth_method":"none"}`
	const limit = 16 << 10
	full := valid + strings.Repeat(" ", limit-len(valid))
	for _, tc := range []struct {
		name    string
		body    string
		chunked bool
		status  int
	}{
		{"at limit with trailing whitespace", full, true, http.StatusCreated},
		{"declared over limit", full + " ", false, http.StatusRequestEntityTooLarge},
		{"chunked over limit", full + " ", true, http.StatusRequestEntityTooLarge},
		{"chunked malformed over limit", strings.Repeat("?", 2*limit), true, http.StatusRequestEntityTooLarge},
		{"second object", valid + " {}", false, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReader(tc.body)
			req := httptest.NewRequest(http.MethodPost, "/oauth/register", body)
			if tc.chunked {
				req.ContentLength = -1
				req.TransferEncoding = []string{"chunked"}
			}
			rr := serveRegistration(req)

			switch tc.status {
			case http.StatusCreated:
				require.Equal(t, tc.status, rr.Code)
			case http.StatusRequestEntityTooLarge:
				requireRegistrationError(t, rr, tc.status, "invalid_client_metadata", "16384")
				if tc.chunked {
					require.LessOrEqual(t, len(tc.body)-body.Len(), limit+1, "stop reading as soon as the limit is exceeded")
				} else {
					require.Equal(t, len(tc.body), body.Len(), "reject an oversized Content-Length before reading the body")
				}
			case http.StatusBadRequest:
				requireRegistrationError(t, rr, tc.status, "invalid_client_metadata", "JSON")
			}
		})
	}
}

func TestRegisterClientValidatesMetadata(t *testing.T) {
	const base = "https://example.com/"
	name := strings.Repeat("é", 128)
	uri := base + strings.Repeat("x", 1024-len(base))
	uris := make([]string, 11)
	for i := range uris {
		uris[i] = fmt.Sprintf("%s%d", base, i)
	}

	for _, tc := range []struct {
		name, clientName string
		redirects        []string
		code, detail     string
	}{
		{"IPv6 loopback", "Desktop", []string{"http://[::1]:4567/callback"}, "", ""},
		{"maximum lengths", name, []string{uri}, "", ""},
		{"maximum count", "Desktop", uris[:10], "", ""},
		{"unsupported scheme", "Desktop", []string{"javascript:alert(1)"}, "invalid_redirect_uri", "not supported"},
		{"long UTF-8 name", name + "a", uris[:1], "invalid_client_metadata", "client_name"},
		{"long name before trimming", name + " ", uris[:1], "invalid_client_metadata", "client_name"},
		{"long UTF-8 URI", "Desktop", []string{base, uri[:1023] + "é"}, "invalid_redirect_uri", "1024"},
		{"too many URIs", "Desktop", uris, "invalid_redirect_uri", "10"},
		{"combined size", "Desktop", []string{uri, base + strings.Repeat("y", 900)}, "invalid_client_metadata", "client_id"},
		{"JSON escaping expands ID", strings.Repeat("&", 256), uris[:1], "invalid_client_metadata", "client_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{"client_name": tc.clientName, "redirect_uris": tc.redirects})
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodPost, "/oauth/register", bytes.NewReader(body))
			rr := serveRegistration(req)
			if tc.code != "" {
				requireRegistrationError(t, rr, http.StatusBadRequest, tc.code, tc.detail)
				return
			}

			require.Equal(t, http.StatusCreated, rr.Code)
			var result registerClientResponse
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &result))
			require.NotEmpty(t, result.ClientID)
			require.LessOrEqual(t, len(result.ClientID), 2048)
			require.Equal(t, tc.clientName, result.ClientName)
			require.Equal(t, tc.redirects, result.RedirectURIs)
		})
	}
}
