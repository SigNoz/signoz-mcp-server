// Package connectui renders the hosted setup guide and OAuth authorization form.
package connectui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
)

//go:embed assets/*
var assets embed.FS

// Only the setup guide includes this static script. No request data is executable.
//
//go:embed copy.js
var copyScript template.JS

var pages = template.Must(template.New("connect").Funcs(template.FuncMap{
	"guide": func() string { return signozmcp.RegistryInfo().WebsiteURL },
}).ParseFS(assets, "assets/*"))

const policy = "default-src 'none'; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; frame-ancestors 'none'"

func setHeaders(w http.ResponseWriter, csp string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

// Setup builds the page once, for a published endpoint from the registry.
func Setup(endpoint string, regions []signozmcp.CloudRegion) (http.Handler, error) {
	var page bytes.Buffer
	err := pages.ExecuteTemplate(&page, "setup.html", struct {
		Endpoint, VSCodeConfig, GrokConfig string
		Regions                            []signozmcp.CloudRegion
		CopyScript                         template.JS
	}{
		Endpoint:     endpoint,
		Regions:      regions,
		VSCodeConfig: fmt.Sprintf(`{"name":"signoz","type":"http","url":%q}`, endpoint),
		GrokConfig:   base64.StdEncoding.EncodeToString(fmt.Appendf(nil, `{"url":%q}`, endpoint)),
		CopyScript:   copyScript,
	})
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256([]byte(copyScript))
	csp := policy + "; form-action 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept")
		setHeaders(w, csp)
		_, _ = w.Write(page.Bytes())
	}), nil
}

// Authorize serves a script-free form. A form-action 'self' restriction can
// block the redirect from a successful POST back to the registered client.
func Authorize(w http.ResponseWriter, status int, data any) error {
	setHeaders(w, policy)
	w.WriteHeader(status)
	return pages.ExecuteTemplate(w, "authorize.html", data)
}
