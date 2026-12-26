// Render Storybook and browser fixtures through the same templates and OAuth handlers as
// the server. No listener, running SigNoz instance or credentials are needed.
package main

import (
	"crypto/rand"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"time"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/connectui"
	"github.com/SigNoz/signoz-mcp-server/internal/oauth"
)

const out = ".storybook/generated/"

func main() {
	must(os.MkdirAll(out, 0755))
	regions := signozmcp.CloudRegions()
	for _, region := range regions {
		page, err := connectui.Setup(region.URL, regions)
		must(err)
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, region.URL, nil))
		write(region.Name, rec, http.StatusOK)
	}

	const issuer = "https://mcp.us2.signoz.cloud"
	secret := make([]byte, 32)
	_, err := rand.Read(secret)
	must(err)
	cfg := &config.Config{OAuthIssuerURL: issuer, OAuthTokenSecret: string(secret), AuthCodeTTL: time.Minute}
	handler := oauth.NewHandler(slog.New(slog.DiscardHandler), cfg, nil, nil)
	signInCfg := *cfg
	signInCfg.OAuthUpstreamClientID = "mcp.example.com"
	signInHandler := oauth.NewHandler(slog.New(slog.DiscardHandler), &signInCfg, nil, nil)
	for _, client := range []struct{ kind, name, callback string }{
		{"terminal", "Claude Code", "http://localhost:51861/callback"},
		{"web", "ChatGPT", "https://chatgpt.com/connector/oauth/callback"},
		{"desktop", "Claude Desktop", "claude://mcp/oauth/callback"},
	} {
		id, err := oauth.EncryptClientID([]string{client.callback}, client.name, time.Now(), secret)
		must(err)
		form := url.Values{"client_id": {id}, "redirect_uri": {client.callback}, "code_challenge": {"example"}, "code_challenge_method": {"S256"}}
		for suffix, handler := range map[string]*oauth.Handler{"": handler, "-signin": signInHandler} {
			renderAuthorize(handler, client.kind+suffix, issuer, form)
		}
	}
}

func renderAuthorize(handler *oauth.Handler, name, issuer string, request url.Values) {
	rec := httptest.NewRecorder()
	handler.HandleAuthorizePage(rec, httptest.NewRequest(http.MethodGet, "/oauth/authorize?"+request.Encode(), nil))
	write(name, rec, http.StatusOK)

	// The issuer is rejected locally before any credential lookup.
	form := maps.Clone(request)
	cookie := rec.Result().Cookies()[0]
	form.Set("csrf_token", cookie.Value)
	form.Set("signoz_url", issuer+"/mcp")
	form.Set("api_key", "example")
	req := httptest.NewRequest(http.MethodPost, "/oauth/authorize", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	handler.HandleAuthorizeSubmit(rec, req)
	write(name+"-error", rec, http.StatusBadRequest)
}

func write(name string, rec *httptest.ResponseRecorder, status int) {
	if rec.Code != status || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		panic("unexpected response for " + name)
	}
	must(os.WriteFile(out+name+".html", rec.Body.Bytes(), 0600))
	// Only browser tests apply the HTTP policy. Storybook has to frame the page.
	must(os.WriteFile(out+name+".csp", []byte(rec.Header().Get("Content-Security-Policy")), 0600))
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
