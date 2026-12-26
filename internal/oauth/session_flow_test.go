package oauth

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	mcpClientRedirect = "http://127.0.0.1:4567/callback"
	mcpClientVerifier = "s3cr3t-pkce-verifier-that-is-long-enough-for-rfc7636"
	upstreamClientID  = "mcp.signoz.example"
)

func s256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// fakeInstance is a SigNoz OAuth server that enforces what the real one does:
// single-use codes bound to the client, redirect URI and PKCE challenge.
type fakeInstance struct {
	*httptest.Server
	metadata  http.HandlerFunc
	challenge string
	expiresIn int
	// refresh maps a live refresh token to the pair it rotates into.
	refresh     map[string]string
	unavailable bool
	tokenCalls  int
}

func newFakeInstance(t *testing.T) *fakeInstance {
	f := &fakeInstance{expiresIn: 1800, refresh: map[string]string{"rt-1": "2"}}
	writeJSON := func(w http.ResponseWriter, status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		if f.metadata != nil {
			f.metadata(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"authorization_endpoint": f.URL + "/oauth/authorize"})
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		f.tokenCalls++
		if f.unavailable {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		suffix := ""
		if r.PostFormValue("client_id") == upstreamClientID {
			switch r.PostFormValue("grant_type") {
			case "authorization_code":
				if r.PostFormValue("code") == "signoz-code" && s256(r.PostFormValue("code_verifier")) == f.challenge &&
					r.PostFormValue("redirect_uri") == "https://mcp.example.com/base/mcp/oauth/callback" {
					suffix = "1"
				}
			case "refresh_token":
				suffix = f.refresh[r.PostFormValue("refresh_token")]
			}
		}
		if suffix == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"access_token": "at-" + suffix, "refresh_token": "rt-" + suffix, "token_type": "Bearer", "expires_in": f.expiresIn,
		})
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

type signInFlow struct {
	t        *testing.T
	cfg      *config.Config
	mux      *http.ServeMux
	clientID string
}

func newSignInFlow(t *testing.T) *signInFlow {
	cfg := &config.Config{
		OAuthEnabled:          true,
		OAuthTokenSecret:      "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:        "https://mcp.example.com/base",
		OAuthUpstreamClientID: upstreamClientID,
		InstanceURLAllowlist:  util.ParseInstanceURLAllowlist("127.0.0.1"),
		AccessTokenTTL:        time.Hour,
		RefreshTokenTTL:       24 * time.Hour,
		AuthCodeTTL:           10 * time.Minute,
	}
	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/authorize", handler.HandleAuthorizePage)
	mux.HandleFunc("POST /base/oauth/authorize", handler.HandleAuthorizeSubmit)
	mux.HandleFunc("GET /base/mcp/oauth/callback", handler.HandleCallback)
	mux.HandleFunc("POST /oauth/token", handler.HandleToken)
	clientID, err := EncryptClientID([]string{mcpClientRedirect}, "Test client", time.Now(), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatal(err)
	}
	return &signInFlow{t: t, cfg: cfg, mux: mux, clientID: clientID}
}

func (f *signInFlow) serve(req *http.Request) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	f.mux.ServeHTTP(rr, req)
	return rr
}

// submit opens the authorize page and submits its sign-in form for workspace.
func (f *signInFlow) submit(workspace string) *httptest.ResponseRecorder {
	f.t.Helper()
	page := f.serve(httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+url.Values{
		"response_type": {"code"}, "client_id": {f.clientID}, "redirect_uri": {mcpClientRedirect},
		"state": {"client-state"}, "code_challenge": {s256(mcpClientVerifier)}, "code_challenge_method": {"S256"},
	}.Encode(), nil))
	req := formPost(f.t, page, func(fields url.Values) bool { return fields.Get("method") == methodSignIn })
	fields := req.PostForm
	fields.Set("signoz_url", workspace)
	return f.serve(rebuildPost(req, fields))
}

// start submits the form and returns the redirect to SigNoz and its cookies.
func (f *signInFlow) start(instance *fakeInstance) (*url.URL, []*http.Cookie) {
	f.t.Helper()
	rr := f.submit(instance.URL)
	if rr.Code != http.StatusFound {
		f.t.Fatalf("sign-in status = %d, body = %s", rr.Code, rr.Body)
	}
	location, err := url.Parse(rr.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	instance.challenge = location.Query().Get("code_challenge")
	return location, rr.Result().Cookies()
}

func (f *signInFlow) callback(query url.Values, cookies []*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/base/mcp/oauth/callback?"+query.Encode(), nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return f.serve(req)
}

func (f *signInFlow) token(form url.Values) (int, tokenResponse, string) {
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := f.serve(req)
	var token tokenResponse
	var oauthErr struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &token)
	_ = json.Unmarshal(rr.Body.Bytes(), &oauthErr)
	return rr.Code, token, oauthErr.Error
}

// signIn runs the flow to the MCP client's authorization code.
func (f *signInFlow) signIn(instance *fakeInstance) string {
	f.t.Helper()
	location, cookies := f.start(instance)
	rr := f.callback(url.Values{"code": {"signoz-code"}, "state": {location.Query().Get("state")}}, cookies)
	if rr.Code != http.StatusFound {
		f.t.Fatalf("callback status = %d, body = %s", rr.Code, rr.Body)
	}
	back, err := url.Parse(rr.Header().Get("Location"))
	if err != nil {
		f.t.Fatal(err)
	}
	if !strings.HasPrefix(back.String(), mcpClientRedirect+"?") || back.Query().Get("state") != "client-state" {
		f.t.Fatalf("client redirect = %s", back)
	}
	return back.Query().Get("code")
}

func (f *signInFlow) codeForm(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {f.clientID}, "code": {code},
		"redirect_uri": {mcpClientRedirect}, "code_verifier": {mcpClientVerifier},
	}
}

func (f *signInFlow) wantCredential(accessToken, want string, instance *fakeInstance) {
	f.t.Helper()
	got, err := ResolveAccessToken(accessToken, []byte(f.cfg.OAuthTokenSecret))
	if err != nil {
		f.t.Fatal(err)
	}
	if got != (Credential{SignozURL: instance.URL, AuthHeader: "Authorization", Value: "Bearer " + want}) {
		f.t.Fatalf("credential = %+v", got)
	}
}

func TestSignInWithSigNozIssuesAndRefreshesUserTokens(t *testing.T) {
	flow, instance := newSignInFlow(t), newFakeInstance(t)

	location, _ := flow.start(instance)
	query := location.Query()
	if location.Host != strings.TrimPrefix(instance.URL, "http://") || query.Get("client_id") != upstreamClientID ||
		query.Get("redirect_uri") != "https://mcp.example.com/base/mcp/oauth/callback" || query.Get("code_challenge_method") != "S256" {
		t.Fatalf("authorization request = %s", location)
	}
	if query.Get("code_challenge") == s256(mcpClientVerifier) {
		t.Error("the SigNoz leg must use its own PKCE pair")
	}

	code := flow.signIn(instance)
	wrongPKCE := flow.codeForm(code)
	wrongPKCE.Set("code_verifier", "another-verifier-that-is-long-enough-for-rfc7636")
	if status, _, code := flow.token(wrongPKCE); status != http.StatusBadRequest || code != "invalid_grant" {
		t.Fatalf("wrong verifier = %d %s", status, code)
	}

	status, token, _ := flow.token(flow.codeForm(code))
	if status != http.StatusOK {
		t.Fatalf("token status = %d", status)
	}
	flow.wantCredential(token.AccessToken, "at-1", instance)
	// SigNoz's 30 minutes, not this server's configured hour.
	if token.ExpiresIn > 1800 || token.ExpiresIn < 1700 {
		t.Errorf("expires_in = %d, want SigNoz's shorter lifetime", token.ExpiresIn)
	}

	refresh := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token.RefreshToken}, "client_id": {"another-client"}}
	if status, _, code := flow.token(refresh); status != http.StatusBadRequest || code != "invalid_grant" {
		t.Fatalf("refresh by another client = %d %s", status, code)
	}
	refresh.Set("client_id", flow.clientID)
	status, token, _ = flow.token(refresh)
	if status != http.StatusOK {
		t.Fatalf("refresh status = %d", status)
	}
	flow.wantCredential(token.AccessToken, "at-2", instance)

	// An ended session makes the client sign in again; an outage must not.
	refresh.Set("refresh_token", token.RefreshToken)
	if status, _, code := flow.token(refresh); status != http.StatusBadRequest || code != "invalid_grant" {
		t.Errorf("ended session = %d %s, want invalid_grant", status, code)
	}
	instance.unavailable = true
	if status, _, code := flow.token(refresh); status != http.StatusBadGateway || code == "invalid_grant" {
		t.Errorf("outage = %d %s, want a retryable error", status, code)
	}
}

func TestSignInCallbackReturnsNothingToTheClientUnlessApprovedInTheSameBrowser(t *testing.T) {
	for _, tt := range []struct {
		name string
		// edit changes the callback the browser would have made.
		edit       func(*signInFlow, url.Values) (dropCookies bool)
		wantStatus int
		wantError  string // error on the client redirect
		wantBody   string
		wantCalls  int
	}{
		{
			name:       "user denied access",
			edit:       func(_ *signInFlow, q url.Values) bool { q.Del("code"); q.Set("error", "access_denied"); return false },
			wantStatus: http.StatusFound, wantError: "access_denied",
		},
		{
			name:       "another browser",
			edit:       func(*signInFlow, url.Values) bool { return true },
			wantStatus: http.StatusBadRequest, wantBody: "started in another browser",
		},
		{
			name:       "forged state",
			edit:       func(_ *signInFlow, q url.Values) bool { q.Set("state", "forged"); return false },
			wantStatus: http.StatusBadRequest, wantBody: "state is missing or invalid",
		},
		{
			name:       "code SigNoz does not accept",
			edit:       func(_ *signInFlow, q url.Values) bool { q.Set("code", "other"); return false },
			wantStatus: http.StatusBadRequest, wantBody: "accept the sign-in", wantCalls: 1,
		},
		{
			name: "allowlist tightened meanwhile",
			edit: func(f *signInFlow, _ url.Values) bool {
				f.cfg.InstanceURLAllowlist = util.ParseInstanceURLAllowlist("signoz.example.com")
				return false
			},
			wantStatus: http.StatusForbidden, wantBody: "not served by this MCP endpoint",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			flow, instance := newSignInFlow(t), newFakeInstance(t)
			location, cookies := flow.start(instance)
			query := url.Values{"code": {"signoz-code"}, "state": {location.Query().Get("state")}}
			if tt.edit(flow, query) {
				cookies = nil
			}
			rr := flow.callback(query, cookies)
			if rr.Code != tt.wantStatus || !strings.Contains(rr.Body.String(), tt.wantBody) {
				t.Fatalf("status = %d, body = %s", rr.Code, rr.Body)
			}
			if instance.tokenCalls != tt.wantCalls {
				t.Errorf("token calls = %d, want %d", instance.tokenCalls, tt.wantCalls)
			}
			back, _ := url.Parse(rr.Header().Get("Location"))
			if back.Query().Has("code") || back.Query().Get("error") != tt.wantError {
				t.Errorf("client redirect = %s", back)
			}
			if tt.wantError != "" && back.Query().Get("state") != "client-state" {
				t.Error("the client's state must come back with the error")
			}
		})
	}
}

func TestSignInOffersTheAPIKeyWhenTheInstanceCannotSignIn(t *testing.T) {
	jsonBody := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	webApp := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>SigNoz</title>"))
	}
	for _, tt := range []struct {
		name       string
		metadata   http.HandlerFunc
		wantStatus int
		wantBody   string
	}{
		{"feature off", jsonBody(http.StatusNotFound, `{"status":"error"}`), http.StatusBadRequest, "support signing in from here yet"},
		{"older SigNoz serving its web app", webApp, http.StatusBadRequest, "support signing in from here yet"},
		{"external URL unset", jsonBody(http.StatusOK, `{"authorization_endpoint":"//%3Cunset%3E/oauth/authorize"}`), http.StatusBadGateway, "external URL"},
		{"endpoint on a host that is not permitted", jsonBody(http.StatusOK, `{"authorization_endpoint":"https://evil.example/oauth/authorize"}`), http.StatusBadGateway, "external URL"},
		{"instance down", jsonBody(http.StatusServiceUnavailable, `{}`), http.StatusBadGateway, "reach that SigNoz instance"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			flow, instance := newSignInFlow(t), newFakeInstance(t)
			instance.metadata = tt.metadata
			rr := flow.submit(instance.URL)
			if rr.Code != tt.wantStatus || !strings.Contains(rr.Body.String(), tt.wantBody) {
				t.Fatalf("status = %d, want %d with %q; body = %s", rr.Code, tt.wantStatus, tt.wantBody, rr.Body)
			}
			if !strings.Contains(rr.Body.String(), `name="api_key"`) {
				t.Error("the page must still offer the API key form")
			}
		})
	}
}

// SIGNOZ_URL is often an internal address whose public URL only the instance knows.
func TestSignInFollowsTheConfiguredInstanceToItsPublicURL(t *testing.T) {
	flow, instance := newSignInFlow(t), newFakeInstance(t)
	flow.cfg.InstanceURLAllowlist = util.ParseInstanceURLAllowlist("")
	flow.cfg.URL = instance.URL
	instance.metadata = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"authorization_endpoint":"https://signoz.example.com/oauth/authorize"}`))
	}
	rr := flow.submit(instance.URL)
	if location := rr.Header().Get("Location"); !strings.HasPrefix(location, "https://signoz.example.com/oauth/authorize?") {
		t.Fatalf("status = %d, location = %q", rr.Code, location)
	}
}
