package oauth

import (
	"bytes"
	"context"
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
	"github.com/SigNoz/signoz-mcp-server/internal/testutil/oteltest"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// The page must preserve the OAuth request across retries.
func authorizationPost(t *testing.T, page *httptest.ResponseRecorder, workspace, key string) *http.Request {
	t.Helper()
	req := formPost(t, page, func(fields url.Values) bool { return fields.Has("signoz_url") && fields.Has("api_key") })
	fields := req.PostForm
	if workspace != "" {
		fields.Set("signoz_url", workspace)
	}
	fields.Set("api_key", key)
	return rebuildPost(req, fields)
}

func formPost(t *testing.T, page *httptest.ResponseRecorder, matches func(url.Values) bool) *http.Request {
	t.Helper()
	doc, err := html.Parse(bytes.NewReader(page.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	attr := func(node *html.Node, name string) string {
		for _, a := range node.Attr {
			if a.Key == name {
				return a.Val
			}
		}
		return ""
	}
	for form := range doc.Descendants() {
		if form.DataAtom != atom.Form {
			continue
		}
		if !strings.EqualFold(attr(form, "method"), "post") {
			t.Fatal("authorization must POST the key in the body")
		}
		fields := url.Values{}
		for input := range form.Descendants() {
			if input.DataAtom == atom.Input {
				fields.Add(attr(input, "name"), attr(input, "value"))
			}
		}
		if !matches(fields) {
			continue
		}
		req := httptest.NewRequest(http.MethodPost, attr(form, "action"), nil)
		for _, cookie := range page.Result().Cookies() {
			req.AddCookie(cookie)
		}
		req.PostForm = fields
		return req
	}
	t.Fatal("authorization response missing the expected form")
	return nil
}

func rebuildPost(from *http.Request, fields url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, from.URL.String(), strings.NewReader(fields.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range from.Cookies() {
		req.AddCookie(cookie)
	}
	return req
}

func TestOAuthAuthorizationFlow(t *testing.T) {
	signozServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service_accounts/me" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("SIGNOZ-API-KEY") != "snz-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":"error","message":"Unauthorized"}`))
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	defer signozServer.Close()

	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
		AccessTokenTTL:       time.Hour,
		RefreshTokenTTL:      24 * time.Hour,
		AuthCodeTTL:          10 * time.Minute,
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", handler.HandleProtectedResourceMetadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", handler.HandleAuthorizationServerMetadata)
	mux.HandleFunc("POST /oauth/register", handler.HandleRegisterClient)
	mux.HandleFunc("GET /oauth/authorize", handler.HandleAuthorizePage)
	mux.HandleFunc("POST /oauth/authorize", handler.HandleAuthorizeSubmit)
	mux.HandleFunc("POST /oauth/token", handler.HandleToken)

	registerReq := httptest.NewRequest(http.MethodPost, "/oauth/register", bytes.NewBufferString(`{"client_name":"Claude <em>Desktop</em>","redirect_uris":["http://127.0.0.1:4567/callback"]}`))
	registerReq.Header.Set("Content-Type", "application/json")
	registerRR := httptest.NewRecorder()
	mux.ServeHTTP(registerRR, registerReq)

	if registerRR.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", registerRR.Code, registerRR.Body.String())
	}

	var registered registerClientResponse
	if err := json.Unmarshal(registerRR.Body.Bytes(), &registered); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	redirectURIs, clientName, createdAt, err := DecryptClientID(registered.ClientID, []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("DecryptClientID() error = %v", err)
	}
	if clientName != registered.ClientName {
		t.Fatalf("client name = %q, want %q", clientName, registered.ClientName)
	}
	if len(redirectURIs) != 1 || redirectURIs[0] != "http://127.0.0.1:4567/callback" {
		t.Fatalf("redirect URIs = %v", redirectURIs)
	}
	if createdAt.Unix() != registered.ClientIDIssuedAt {
		t.Fatalf("client_id issued at = %d, want %d", registered.ClientIDIssuedAt, createdAt.Unix())
	}

	verifier := "s3cr3t-pkce-verifier-that-is-long-enough-for-rfc7636"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	const state = `request-1&client="desktop"+new`
	authorizeURL := "/oauth/authorize?response_type=code&client_id=" + url.QueryEscape(registered.ClientID) +
		"&redirect_uri=" + url.QueryEscape("http://127.0.0.1:4567/callback") +
		"&state=" + url.QueryEscape(state) +
		"&code_challenge=" + url.QueryEscape(challenge) +
		"&code_challenge_method=S256&scope=" + url.QueryEscape("openid profile")

	authorizeReq := httptest.NewRequest(http.MethodGet, authorizeURL, nil)
	authorizeRR := httptest.NewRecorder()
	mux.ServeHTTP(authorizeRR, authorizeReq)

	if authorizeRR.Code != http.StatusOK {
		t.Fatalf("authorize GET status = %d, body = %s", authorizeRR.Code, authorizeRR.Body.String())
	}

	if !strings.Contains(authorizeRR.Body.String(), "Claude &lt;em&gt;Desktop&lt;/em&gt;") {
		t.Error("the registered client name must be displayed as plain text")
	}
	if authorizeRR.Header().Get("Referrer-Policy") != "no-referrer" || authorizeRR.Header().Get("Cache-Control") != "no-store" {
		t.Error("a page containing OAuth state must prevent caching and referrer disclosure")
	}
	submitReq := authorizationPost(t, authorizeRR, signozServer.URL, "snz-api-key")
	if submitReq.PostFormValue("scope") != "openid profile" {
		t.Error("authorization form dropped the requested scope")
	}
	submitRR := httptest.NewRecorder()
	mux.ServeHTTP(submitRR, submitReq)

	if submitRR.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d, body = %s", submitRR.Code, submitRR.Body.String())
	}

	location := submitRR.Header().Get("Location")
	redirected, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	if redirected.Query().Get("state") != state {
		t.Fatalf("state = %q, want %q", redirected.Query().Get("state"), state)
	}
	code := redirected.Query().Get("code")
	if code == "" {
		t.Fatalf("authorization code missing from redirect location %q", location)
	}

	tokenForm := url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {registered.ClientID},
		"code":          {code},
		"redirect_uri":  {"http://127.0.0.1:4567/callback"},
		"code_verifier": {verifier},
	}

	tokenReq := httptest.NewRequest(http.MethodPost, "/oauth/token", bytes.NewBufferString(tokenForm.Encode()))
	tokenReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRR := httptest.NewRecorder()
	mux.ServeHTTP(tokenRR, tokenReq)

	if tokenRR.Code != http.StatusOK {
		t.Fatalf("token status = %d, body = %s", tokenRR.Code, tokenRR.Body.String())
	}

	var tokenResult tokenResponse
	if err := json.Unmarshal(tokenRR.Body.Bytes(), &tokenResult); err != nil {
		t.Fatalf("decode token response: %v", err)
	}

	if tokenResult.TokenType != "Bearer" || tokenResult.AccessToken == "" || tokenResult.RefreshToken == "" {
		t.Fatalf("unexpected token response: %+v", tokenResult)
	}

	apiKey, signozURL, clientID, expiresAt, err := DecryptToken(tokenResult.AccessToken, []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("DecryptToken() error = %v", err)
	}
	if apiKey != "snz-api-key" || signozURL != signozServer.URL || clientID != registered.ClientID {
		t.Fatalf("decrypted token payload mismatch: apiKey=%q signozURL=%q clientID=%q", apiKey, signozURL, clientID)
	}
	if expiresAt.Before(time.Now().UTC()) {
		t.Fatalf("access token already expired at %v", expiresAt)
	}

	refreshAPIKey, refreshSignozURL, refreshClientID, refreshExpiresAt, err := DecryptRefreshToken(tokenResult.RefreshToken, []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("DecryptRefreshToken() error = %v", err)
	}
	if refreshAPIKey != "snz-api-key" || refreshSignozURL != signozServer.URL || refreshClientID != registered.ClientID {
		t.Fatalf("decrypted refresh token payload mismatch: apiKey=%q signozURL=%q clientID=%q", refreshAPIKey, refreshSignozURL, refreshClientID)
	}
	if refreshExpiresAt.Before(time.Now().UTC()) {
		t.Fatalf("refresh token already expired at %v", refreshExpiresAt)
	}
}

func TestAuthorizeSubmitInstanceFailureGuidance(t *testing.T) {
	tests := []struct {
		name                 string
		status               int
		contentType          string
		body                 string
		issuerIsServer       bool
		signozOnIssuerOrigin bool
		wantStatus           int
		wantBody             string
		rejectBody           string
		wantProbes           int
	}{
		{
			name:           "MCP server's own address",
			status:         http.StatusNotFound,
			contentType:    "text/plain; charset=utf-8",
			body:           "404 page not found\n",
			issuerIsServer: true,
			wantStatus:     http.StatusBadRequest,
			wantBody:       "the address of this MCP server, not your SigNoz workspace",
			rejectBody:     "Check the URL and try again",
			wantProbes:     0,
		},
		{
			name:                 "SigNoz served on the MCP server's origin",
			status:               http.StatusNotFound,
			contentType:          "text/plain; charset=utf-8",
			body:                 "404 page not found\n",
			issuerIsServer:       true,
			signozOnIssuerOrigin: true,
			wantStatus:           http.StatusBadGateway,
			wantBody:             "Check the URL and try again",
			rejectBody:           "not your SigNoz workspace",
			wantProbes:           1,
		},
		{
			name:        "login page instead of credential validation",
			status:      http.StatusOK,
			contentType: "text/html; charset=utf-8",
			body:        "page-canary",
			wantStatus:  http.StatusBadGateway,
			wantBody:    "upgrade SigNoz",
			rejectBody:  "page-canary",
			wantProbes:  1,
		},
		{
			name:        "expired workspace HTML 404",
			status:      http.StatusNotFound,
			contentType: "text/html",
			body: `<!DOCTYPE html>
<html><head><title>404 : This page does not exist :/</title></head>
<body>Either the workspace has expired or the workspace does not exist.</body></html>`,
			wantStatus: http.StatusNotFound,
			wantBody:   "the workspace may have been deactivated",
			rejectBody: "Check the URL and try again",
			wantProbes: 1,
		},
		{
			name:       "JSON 404",
			status:     http.StatusNotFound,
			body:       `{"status":"error","message":"not found"}`,
			wantStatus: http.StatusBadGateway,
			wantBody:   "We couldn&#39;t reach that SigNoz instance. Check the URL and try again.",
			wantProbes: 1,
		},
		{
			name:       "transient 503",
			status:     http.StatusServiceUnavailable,
			body:       `{"status":"error","message":"upgrade in progress"}`,
			wantStatus: http.StatusBadGateway,
			wantBody:   "Check the URL and try again",
			wantProbes: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saRequests := 0
			signozServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/service_accounts/me" {
					t.Errorf("unexpected path %s", r.URL.Path)
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				saRequests++
				if tt.contentType != "" {
					w.Header().Set("Content-Type", tt.contentType)
				}
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer signozServer.Close()

			cfg := &config.Config{
				OAuthEnabled:         true,
				OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
				OAuthIssuerURL:       "https://mcp.example.com",
				InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
				AuthCodeTTL:          10 * time.Minute,
			}
			if tt.issuerIsServer {
				cfg.OAuthIssuerURL = signozServer.URL + "/mcp"
			}
			if tt.signozOnIssuerOrigin {
				cfg.URL = signozServer.URL
			}

			handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
			clientID, err := EncryptClientID([]string{"http://127.0.0.1:4567/callback"}, "Claude", time.Now().UTC(), []byte(cfg.OAuthTokenSecret))
			if err != nil {
				t.Fatalf("EncryptClientID() error = %v", err)
			}

			authorizeReq := httptest.NewRequest(
				http.MethodGet,
				"/oauth/authorize?response_type=code&client_id="+url.QueryEscape(clientID)+
					"&redirect_uri="+url.QueryEscape("http://127.0.0.1:4567/callback")+
					"&state=state-123&code_challenge=challenge&code_challenge_method=S256",
				nil,
			)
			authorizeRR := httptest.NewRecorder()
			handler.HandleAuthorizePage(authorizeRR, authorizeReq)

			submitReq := authorizationPost(t, authorizeRR, signozServer.URL, "some-api-key")
			submitRR := httptest.NewRecorder()
			handler.HandleAuthorizeSubmit(submitRR, submitReq)

			if submitRR.Code != tt.wantStatus {
				t.Fatalf("authorize POST status = %d, want %d; body = %s", submitRR.Code, tt.wantStatus, submitRR.Body.String())
			}
			if submitRR.Header().Get("Location") != "" {
				t.Fatalf("unexpected redirect location %q", submitRR.Header().Get("Location"))
			}
			if !strings.Contains(submitRR.Body.String(), tt.wantBody) {
				t.Fatalf("authorize POST body should contain %q, body = %s", tt.wantBody, submitRR.Body.String())
			}
			if tt.rejectBody != "" && strings.Contains(submitRR.Body.String(), tt.rejectBody) {
				t.Fatalf("authorize POST body should not contain %q, body = %s", tt.rejectBody, submitRR.Body.String())
			}
			if saRequests != tt.wantProbes {
				t.Fatalf("service_accounts/me calls = %d, want %d", saRequests, tt.wantProbes)
			}
		})
	}
}

func handlerWithFailureMetrics(t *testing.T, cfg *config.Config) (*Handler, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })
	meters, err := otelpkg.NewMeters(provider)
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(logpkg.New("error"), cfg, nil, meters), reader
}

func checkUnattributedOAuthFailure(t *testing.T, reader *sdkmetric.ManualReader, status int) {
	t.Helper()
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	failures, ok := oteltest.FindInt64SumMetric(metrics, "mcp.oauth.failures")
	if !ok || len(failures.DataPoints) != 1 || failures.DataPoints[0].Value != 1 {
		t.Fatal("expected one OAuth failure")
	}
	attrs := failures.DataPoints[0].Attributes
	if got, _ := attrs.Value("http.response.status_code"); got.AsInt64() != int64(status) || attrs.HasValue(otelpkg.MCPTenantURLKey) {
		t.Errorf("expected status %d without an unverified workspace label, got %v", status, attrs)
	}
}

func TestAuthorizeSubmitRejectsInvalidSigNozCredentials(t *testing.T) {
	signozServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service_accounts/me" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}

		if r.Header.Get("SIGNOZ-API-KEY") == "replacement-key" {
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":"error","message":"Unauthorized"}`))
	}))
	defer signozServer.Close()

	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
		AuthCodeTTL:          10 * time.Minute,
	}

	handler, reader := handlerWithFailureMetrics(t, cfg)
	clientID, err := EncryptClientID([]string{"http://127.0.0.1:4567/callback"}, "Claude", time.Now().UTC(), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("EncryptClientID() error = %v", err)
	}

	authorizeReq := httptest.NewRequest(
		http.MethodGet,
		"/oauth/authorize?response_type=code&client_id="+url.QueryEscape(clientID)+
			"&redirect_uri="+url.QueryEscape("http://127.0.0.1:4567/callback")+
			"&state=state-123&code_challenge=challenge&code_challenge_method=S256",
		nil,
	)
	authorizeRR := httptest.NewRecorder()
	handler.HandleAuthorizePage(authorizeRR, authorizeReq)

	submitReq := authorizationPost(t, authorizeRR, signozServer.URL, "bad-api-key")
	submitRR := httptest.NewRecorder()

	handler.HandleAuthorizeSubmit(submitRR, submitReq)

	if submitRR.Code != http.StatusUnauthorized {
		t.Fatalf("authorize POST status = %d, want %d, body = %s", submitRR.Code, http.StatusUnauthorized, submitRR.Body.String())
	}
	if !strings.Contains(submitRR.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content type = %q, want HTML", submitRR.Header().Get("Content-Type"))
	}
	if submitRR.Header().Get("Location") != "" {
		t.Fatalf("unexpected redirect location %q", submitRR.Header().Get("Location"))
	}
	if !strings.Contains(submitRR.Body.String(), "We couldn&#39;t sign in to that SigNoz instance. Check the URL and API key, then try again.") {
		t.Fatalf("authorize POST body = %s", submitRR.Body.String())
	}
	if strings.Contains(submitRR.Body.String(), "bad-api-key") {
		t.Error("the error page echoed the rejected API key")
	}
	checkUnattributedOAuthFailure(t, reader, http.StatusUnauthorized)
	retry := authorizationPost(t, submitRR, "", "replacement-key")
	if retry.PostFormValue("signoz_url") != signozServer.URL {
		t.Fatal("the error page dropped the workspace URL")
	}
	retryRR := httptest.NewRecorder()
	handler.HandleAuthorizeSubmit(retryRR, retry)
	if retryRR.Code != http.StatusFound || !strings.Contains(retryRR.Header().Get("Location"), "state=state-123") {
		t.Errorf("retry with just the replacement key did not complete the original authorization, status %d", retryRR.Code)
	}
}

func TestAuthorizeSubmitStripsSigNozURLPathQueryFragment(t *testing.T) {
	signozServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service_accounts/me" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("SIGNOZ-API-KEY") != "snz-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	defer signozServer.Close()

	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
		AuthCodeTTL:          10 * time.Minute,
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	clientID, err := EncryptClientID([]string{"http://127.0.0.1:4567/callback"}, "Claude", time.Now().UTC(), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("EncryptClientID() error = %v", err)
	}

	authorizeReq := httptest.NewRequest(
		http.MethodGet,
		"/oauth/authorize?response_type=code&client_id="+url.QueryEscape(clientID)+
			"&redirect_uri="+url.QueryEscape("http://127.0.0.1:4567/callback")+
			"&state=state-123&code_challenge=challenge&code_challenge_method=S256",
		nil,
	)
	authorizeRR := httptest.NewRecorder()
	handler.HandleAuthorizePage(authorizeRR, authorizeReq)

	submitReq := authorizationPost(t, authorizeRR, signozServer.URL+"/home?orgId=123#logs", "snz-api-key")
	submitRR := httptest.NewRecorder()
	handler.HandleAuthorizeSubmit(submitRR, submitReq)

	if submitRR.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d, want %d, body = %s", submitRR.Code, http.StatusFound, submitRR.Body.String())
	}
	redirected, err := url.Parse(submitRR.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	code := redirected.Query().Get("code")
	if code == "" {
		t.Fatalf("authorization code missing from redirect %q", submitRR.Header().Get("Location"))
	}

	_, signozURL, _, _, _, _, _, err := DecryptAuthorizationCode(code, []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("DecryptAuthorizationCode() error = %v", err)
	}
	if signozURL != signozServer.URL {
		t.Fatalf("authorization code signozURL = %q, want %q", signozURL, signozServer.URL)
	}
}

func TestRegisterClientAcceptsIPv6LoopbackRedirectURI(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", bytes.NewBufferString(`{"client_name":"Claude","redirect_uris":["http://[::1]:4567/callback"]}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	handler.HandleRegisterClient(rr, req)

	if rr.Code != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", rr.Code, rr.Body.String())
	}
}

func TestRegisterClientRejectsUnsupportedCustomRedirectScheme(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/oauth/register", bytes.NewBufferString(`{"client_name":"Claude","redirect_uris":["javascript:alert(1)"]}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()

	handler.HandleRegisterClient(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("register status = %d, want %d, body = %s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "not supported") {
		t.Fatalf("register body = %q, want unsupported scheme error", rr.Body.String())
	}
}

func TestAuthorizePageUsesIssuerPathPrefixForFormAndCSRFCookie(t *testing.T) {
	signozServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/service_accounts/me" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("SIGNOZ-API-KEY") != "snz-api-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":"error","message":"Unauthorized"}`))
			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	defer signozServer.Close()

	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com/signoz-mcp",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
		AuthCodeTTL:          10 * time.Minute,
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	clientID, err := EncryptClientID([]string{"http://127.0.0.1:4567/callback"}, "Claude", time.Now().UTC(), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("EncryptClientID() error = %v", err)
	}

	authorizeReq := httptest.NewRequest(
		http.MethodGet,
		"/oauth/authorize?response_type=code&client_id="+url.QueryEscape(clientID)+
			"&redirect_uri="+url.QueryEscape("http://127.0.0.1:4567/callback")+
			"&code_challenge=challenge&code_challenge_method=S256",
		nil,
	)
	authorizeRR := httptest.NewRecorder()
	handler.HandleAuthorizePage(authorizeRR, authorizeReq)

	if authorizeRR.Code != http.StatusOK {
		t.Fatalf("authorize GET status = %d, body = %s", authorizeRR.Code, authorizeRR.Body.String())
	}
	authorizeResult := authorizeRR.Result()
	if len(authorizeResult.Cookies()) == 0 {
		t.Fatalf("expected CSRF cookie to be set")
	}
	csrfCookie := authorizeResult.Cookies()[0]
	if csrfCookie.Path != "/signoz-mcp/oauth/authorize" {
		t.Fatalf("csrf cookie path = %q, want %q", csrfCookie.Path, "/signoz-mcp/oauth/authorize")
	}

	submitReq := authorizationPost(t, authorizeRR, signozServer.URL, "snz-api-key")
	if submitReq.URL.Path != "/signoz-mcp/oauth/authorize" {
		t.Errorf("form action lost the issuer path prefix: %q", submitReq.URL.Path)
	}
	submitRR := httptest.NewRecorder()
	handler.HandleAuthorizeSubmit(submitRR, submitReq)

	if submitRR.Code != http.StatusFound {
		t.Fatalf("authorize POST status = %d, body = %s", submitRR.Code, submitRR.Body.String())
	}
	if !strings.Contains(submitRR.Header().Get("Set-Cookie"), "Path=/signoz-mcp/oauth/authorize") {
		t.Fatalf("clearing CSRF cookie missing issuer path prefix: %s", submitRR.Header().Get("Set-Cookie"))
	}
}

func TestTokenRejectsUnsupportedGrantType(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("127.0.0.1"),
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", bytes.NewBufferString("grant_type=bogus"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	handler.HandleToken(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rr.Code, http.StatusBadRequest)
	}
	var body map[string]string
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body["error"] != "unsupported_grant_type" {
		t.Fatalf("error body = %s, want error=unsupported_grant_type", rr.Body.String())
	}
}

func TestRefreshTokenGrantRejectsDisallowedInstanceURL(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		AccessTokenTTL:       time.Hour,
		RefreshTokenTTL:      24 * time.Hour,
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("*.us.signoz.cloud"),
	}

	handler := NewHandler(logpkg.New("error"), cfg, nil, nil)

	refreshToken, err := EncryptRefreshToken("api-key", "https://selfhosted.example.com", "client-123",
		time.Now().UTC().Add(time.Hour), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("EncryptRefreshToken() error = %v", err)
	}

	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rr := httptest.NewRecorder()

	handler.HandleToken(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d, body = %s", rr.Code, http.StatusBadRequest, rr.Body.String())
	}
	if strings.Contains(rr.Body.String(), "access_token") {
		t.Fatalf("disallowed SigNoz URL must not be issued tokens, body = %s", rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "invalid_grant") {
		t.Fatalf("expected invalid_grant error, body = %s", rr.Body.String())
	}
}

func TestAuthorizeSubmitRejectsDisallowedInstanceURL(t *testing.T) {
	cfg := &config.Config{
		OAuthEnabled:         true,
		OAuthTokenSecret:     "0123456789abcdef0123456789abcdef",
		OAuthIssuerURL:       "https://mcp.example.com",
		AuthCodeTTL:          10 * time.Minute,
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("*.us.signoz.cloud"),
	}

	handler, reader := handlerWithFailureMetrics(t, cfg)
	clientID, err := EncryptClientID([]string{"http://127.0.0.1:4567/callback"}, "Claude", time.Now().UTC(), []byte(cfg.OAuthTokenSecret))
	if err != nil {
		t.Fatalf("EncryptClientID() error = %v", err)
	}

	authorizeReq := httptest.NewRequest(
		http.MethodGet,
		"/oauth/authorize?response_type=code&client_id="+url.QueryEscape(clientID)+
			"&redirect_uri="+url.QueryEscape("http://127.0.0.1:4567/callback")+
			"&state=state-123&code_challenge=challenge&code_challenge_method=S256",
		nil,
	)
	authorizeRR := httptest.NewRecorder()
	handler.HandleAuthorizePage(authorizeRR, authorizeReq)

	submitReq := authorizationPost(t, authorizeRR, "https://selfhosted.example.com", "some-api-key")
	submitRR := httptest.NewRecorder()
	handler.HandleAuthorizeSubmit(submitRR, submitReq)

	if submitRR.Code != http.StatusForbidden {
		t.Fatalf("authorize POST status = %d, want %d, body = %s", submitRR.Code, http.StatusForbidden, submitRR.Body.String())
	}
	checkUnattributedOAuthFailure(t, reader, http.StatusForbidden)
}
