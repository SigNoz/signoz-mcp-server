package mcp_server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/internal/oauth"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/stretchr/testify/require"
)

const (
	rejectedSessionChallenge = `Bearer error="invalid_token", error_description="SigNoz rejected the session", resource_metadata="https://mcp.example.com/.well-known/oauth-protected-resource"`
	sessionTestSecret        = "0123456789abcdef0123456789abcdef"
	sessionTestScheduleID    = "019947a7-f200-7000-8000-000000000001"
)

// sessionInstance is a SigNoz that accepts one access and one refresh token at
// a time. An empty value means the session is over.
type sessionInstance struct {
	*httptest.Server
	handler http.Handler
	access  atomic.Value
	refresh atomic.Value
	status  atomic.Int32 // answer to a credential it does not accept
	writes  atomic.Int32
	// endOnWrite ends the session once a write has been accepted.
	endOnWrite atomic.Bool
}

func newSessionInstance(t *testing.T) *sessionInstance {
	t.Helper()
	s := &sessionInstance{}
	s.access.Store("at-1")
	s.refresh.Store("rt-1")
	s.status.Store(http.StatusUnauthorized)
	reply := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
	pair := func(w http.ResponseWriter, n string) {
		s.access.Store("at-" + n)
		s.refresh.Store("rt-" + n)
		reply(w, http.StatusOK, `{"access_token":"at-`+n+`","refresh_token":"rt-`+n+`","token_type":"Bearer","expires_in":1800}`)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, `{"authorization_endpoint":"`+s.URL+`/oauth/authorize"}`)
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.PostFormValue("grant_type") == "authorization_code":
			pair(w, "1")
		case s.refresh.Load() != "" && r.PostFormValue("refresh_token") == s.refresh.Load():
			pair(w, "2")
		default:
			reply(w, http.StatusBadRequest, `{"error":"invalid_grant"}`)
		}
	})
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		if live := s.access.Load().(string); live == "" || r.Header.Get("Authorization") != "Bearer "+live {
			reply(w, int(s.status.Load()), `{"status":"error","error":{"type":"unauthenticated","code":"unauthenticated","message":"unauthenticated"}}`)
			return
		}
		if r.Method == http.MethodPost {
			s.writes.Add(1)
			if s.endOnWrite.Load() {
				s.access.Store("")
			}
			reply(w, http.StatusCreated, `{"status":"success","data":{"id":"`+sessionTestScheduleID+`"}}`)
			return
		}
		reply(w, http.StatusOK, `{"status":"success","data":{"dashboards":[],"tags":[],"total":0}}`)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)

	logger := logpkg.New("error")
	cfg := &config.Config{
		TransportMode: "http", URL: s.URL, ClientCacheSize: 8, ClientCacheTTL: time.Minute, MaxRequestBytes: 4 << 20,
		OAuthEnabled: true, OAuthTokenSecret: sessionTestSecret, OAuthIssuerURL: "https://mcp.example.com", OAuthUpstreamClientID: "mcp",
		AccessTokenTTL: time.Hour, RefreshTokenTTL: time.Hour, AuthCodeTTL: time.Minute,
	}
	h := tools.NewHandler(logger, cfg)
	registry := newWireDocsRegistry(t)
	t.Cleanup(func() { registry.Close(t.Context()) })
	h.SetDocsIndex(registry)
	m := NewMCPServer(logger, h, cfg, nil, nil)
	server := m.newSDKServer()
	m.registerHandlers(server)
	s.handler = m.buildHTTP(server).Handler
	return s
}

func (s *sessionInstance) sessionToken(t *testing.T) string {
	t.Helper()
	token, err := oauth.EncryptSessionAccessToken(oauth.SignozSession{SignozURL: s.URL, AccessToken: "at-1"},
		"client-1", time.Now().Add(time.Hour), []byte(sessionTestSecret))
	require.NoError(t, err)
	return token
}

func (s *sessionInstance) call(t *testing.T, token, tool string, arguments map[string]any) protocolHTTPResponse {
	t.Helper()
	return protocolPOST(t, s.handler, protocolRequestJSON(t, 1, "tools/call", map[string]any{"name": tool, "arguments": arguments}),
		http.Header{"Mcp-Protocol-Version": {"2025-11-25"}, "Authorization": {"Bearer " + token}})
}

func requireSessionChallenge(t *testing.T, response protocolHTTPResponse) {
	t.Helper()
	require.Equal(t, http.StatusUnauthorized, response.status, "body: %s", response.body)
	require.Equal(t, rejectedSessionChallenge, response.header.Get("WWW-Authenticate"))
	require.Equal(t, "SigNoz rejected the session\n", string(response.body))
}

// requireToolErrorInOK returns the structured error of a tool result that kept its HTTP 200.
func requireToolErrorInOK(t *testing.T, response protocolHTTPResponse) map[string]any {
	t.Helper()
	require.Equal(t, http.StatusOK, response.status, "body: %s", response.body)
	require.Empty(t, response.header.Get("WWW-Authenticate"))
	result, _ := response.wire["result"].(map[string]any)
	require.Equal(t, true, result["isError"], "body: %s", response.body)
	fields, _ := result["structuredContent"].(map[string]any)
	return fields
}

func TestRejectedSessionIsChallengedInBothProtocolEras(t *testing.T) {
	s := newSessionInstance(t)
	token := s.sessionToken(t)
	s.access.Store("")

	requireSessionChallenge(t, s.call(t, token, "signoz_list_dashboards", map[string]any{}))

	headers := modernHeaders("tools/call", "signoz_list_dashboards")
	headers.Set("Authorization", "Bearer "+token)
	requireSessionChallenge(t, protocolPOST(t, s.handler, protocolRequestJSON(t, 2, "tools/call",
		modernParams(nil, map[string]any{"name": "signoz_list_dashboards", "arguments": map[string]any{}})), headers))
}

func TestRejectedSessionRecoversThroughRefresh(t *testing.T) {
	s := newSessionInstance(t)
	token, refresh := s.signIn(t)
	list := func(token string) protocolHTTPResponse {
		return s.call(t, token, "signoz_list_dashboards", map[string]any{})
	}
	requireWorking := func(response protocolHTTPResponse) {
		t.Helper()
		require.Equal(t, http.StatusOK, response.status, "body: %s", response.body)
		result, _ := response.wire["result"].(map[string]any)
		require.NotNil(t, result)
		require.NotEqual(t, true, result["isError"], "body: %s", response.body)
	}
	requireWorking(list(token))

	s.access.Store("") // SigNoz wants the token rotated; the refresh token still works.
	requireSessionChallenge(t, list(token))
	status, tokens := s.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
	require.Equal(t, http.StatusOK, status, "%v", tokens)
	requireWorking(list(tokens["access_token"].(string)))

	s.access.Store("") // Revoked: both tokens are gone.
	s.refresh.Store("")
	requireSessionChallenge(t, list(tokens["access_token"].(string)))
	status, failure := s.token(t, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens["refresh_token"].(string)}})
	require.Equal(t, http.StatusBadRequest, status)
	require.Equal(t, "invalid_grant", failure["error"])
}

func TestCommittedWriteIsNotChallenged(t *testing.T) {
	s := newSessionInstance(t)
	s.endOnWrite.Store(true)
	create := func() protocolHTTPResponse {
		return s.call(t, s.sessionToken(t), "signoz_create_downtime_schedule", map[string]any{
			"name": "deploy", "alertIds": []any{}, "scope": "service.name == 'checkout'",
			"schedule": map[string]any{"timezone": "UTC", "startTime": "2030-01-07T02:00:00Z", "endTime": "2030-01-07T03:00:00Z"},
		})
	}
	fields := requireToolErrorInOK(t, create())
	require.Equal(t, tools.CodeUnauthorized, fields["code"])
	require.Equal(t, true, fields["mutationCommitted"])
	require.Equal(t, sessionTestScheduleID, fields["id"])

	// A write SigNoz refused outright is safe to repeat.
	requireSessionChallenge(t, create())
	require.EqualValues(t, 1, s.writes.Load())
}

func TestBatchIsChallengedOnlyWhenEveryCallWasRejected(t *testing.T) {
	s := newSessionInstance(t)
	s.access.Store("")
	post := func(second string, arguments map[string]any) *httptest.ResponseRecorder {
		body := "[" + protocolRequestJSON(t, 1, "tools/call", map[string]any{"name": "signoz_list_dashboards", "arguments": map[string]any{}}) + "," +
			protocolRequestJSON(t, 2, "tools/call", map[string]any{"name": second, "arguments": arguments}) + "]"
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Mcp-Protocol-Version", "2025-03-26")
		req.Header.Set("Authorization", "Bearer "+s.sessionToken(t))
		rr := httptest.NewRecorder()
		s.handler.ServeHTTP(rr, req)
		return rr
	}

	mixed := post("signoz_search_docs", map[string]any{"searchText": "docker"})
	require.Equal(t, http.StatusOK, mixed.Code, "body: %s", mixed.Body)
	var responses []map[string]any
	require.NoError(t, json.Unmarshal(mixed.Body.Bytes(), &responses))
	require.Len(t, responses, 2)

	rejected := post("signoz_list_dashboards", map[string]any{})
	require.Equal(t, http.StatusUnauthorized, rejected.Code, "body: %s", rejected.Body)
	require.Equal(t, rejectedSessionChallenge, rejected.Header().Get("WWW-Authenticate"))
}

func TestFailuresARefreshCannotFixAreNotChallenged(t *testing.T) {
	s := newSessionInstance(t)
	s.access.Store("")
	wrappedKey, err := oauth.EncryptToken("rejected-key", s.URL, "client-1", time.Now().Add(time.Hour), []byte(sessionTestSecret))
	require.NoError(t, err)
	list := map[string]any{"name": "signoz_list_dashboards", "arguments": map[string]any{}}

	for _, tt := range []struct {
		name     string
		header   http.Header
		status   int32
		wantCode string
	}{
		{"API key in an OAuth token", http.Header{"Authorization": {"Bearer " + wrappedKey}}, http.StatusUnauthorized, tools.CodeUnauthorized},
		{"direct API key", http.Header{"Signoz-Api-Key": {"rejected-key"}}, http.StatusUnauthorized, tools.CodeUnauthorized},
		{"user without permission", http.Header{"Authorization": {"Bearer " + s.sessionToken(t)}}, http.StatusForbidden, tools.CodePermissionDenied},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s.status.Store(tt.status)
			tt.header.Set("Mcp-Protocol-Version", "2025-11-25")
			fields := requireToolErrorInOK(t, protocolPOST(t, s.handler, protocolRequestJSON(t, 1, "tools/call", list), tt.header))
			require.Equal(t, tt.wantCode, fields["code"])
		})
	}
}

// signIn runs the browser flow and returns the MCP client's tokens.
func (s *sessionInstance) signIn(t *testing.T) (access, refresh string) {
	t.Helper()
	const redirect, verifier = "http://127.0.0.1:4567/callback", "s3cr3t-pkce-verifier-that-is-long-enough-for-rfc7636"
	challenge := sha256.Sum256([]byte(verifier))
	clientID, err := oauth.EncryptClientID([]string{redirect}, "Test client", time.Now(), []byte(sessionTestSecret))
	require.NoError(t, err)
	form := url.Values{
		"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirect}, "state": {"client-state"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	page := s.browse(httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+form.Encode(), nil), nil)
	csrf := regexp.MustCompile(`name="csrf_token" value="([^"]+)"`).FindStringSubmatch(page.Body.String())
	require.NotNil(t, csrf, "status %d", page.Code)
	form.Set("csrf_token", csrf[1])
	form.Set("method", "signoz")
	form.Set("signoz_url", s.URL)
	submitted := s.browse(formRequest("/oauth/authorize", form), page)
	require.Equal(t, http.StatusFound, submitted.Code, "body: %s", submitted.Body)
	toInstance, err := url.Parse(submitted.Header().Get("Location"))
	require.NoError(t, err)

	back := s.browse(httptest.NewRequest(http.MethodGet, "/mcp/oauth/callback?"+url.Values{
		"code": {"signoz-code"}, "state": {toInstance.Query().Get("state")},
	}.Encode(), nil), submitted)
	require.Equal(t, http.StatusFound, back.Code, "body: %s", back.Body)
	toClient, err := url.Parse(back.Header().Get("Location"))
	require.NoError(t, err)

	status, tokens := s.token(t, url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {toClient.Query().Get("code")},
		"redirect_uri": {redirect}, "code_verifier": {verifier},
	})
	require.Equal(t, http.StatusOK, status, "%v", tokens)
	return tokens["access_token"].(string), tokens["refresh_token"].(string)
}

// browse sends req with the cookies the previous page set.
func (s *sessionInstance) browse(req *http.Request, previous *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	if previous != nil {
		for _, cookie := range previous.Result().Cookies() {
			req.AddCookie(cookie)
		}
	}
	rr := httptest.NewRecorder()
	s.handler.ServeHTTP(rr, req)
	return rr
}

func (s *sessionInstance) token(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	rr := s.browse(formRequest("/oauth/token", form), nil)
	var body map[string]any
	require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &body))
	return rr.Code, body
}

func formRequest(path string, form url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}
