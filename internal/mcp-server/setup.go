package mcp_server

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"html/template"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

//go:embed static/setup.html
var setupHTML string

//go:embed static/fonts/InterVariable-latin.woff2
var interFont []byte

//go:embed static/fonts/GeistMonoVariable-latin.woff2
var geistMonoFont []byte

//go:embed static/fonts/OFL.txt
var fontLicense string

func (m *MCPServer) withCloudSetup(next http.Handler) http.Handler {
	if !m.config.OAuthEnabled {
		return next
	}

	// Only advertise a published Cloud endpoint. Host and forwarded headers
	// must never choose the destination of a command someone will copy.
	endpoint := strings.TrimSuffix(m.config.OAuthIssuerURL, "/") + "/mcp"
	regions := signozmcp.CloudRegions()
	if !slices.ContainsFunc(regions, func(r signozmcp.CloudRegion) bool { return r.URL == endpoint }) {
		return next
	}

	var page bytes.Buffer
	view := template.Must(template.New("setup").Parse(setupHTML))
	err := view.Execute(&page, struct {
		Endpoint, Guide               string
		Regions                       []signozmcp.CloudRegion
		Inter, GeistMono, FontLicense string
	}{
		Endpoint:    endpoint,
		Guide:       signozmcp.RegistryInfo().WebsiteURL,
		Regions:     regions,
		Inter:       base64.StdEncoding.EncodeToString(interFont),
		GeistMono:   base64.StdEncoding.EncodeToString(geistMonoFont),
		FontLicense: fontLicense,
	})
	if err != nil {
		m.logger.Error("Failed to render MCP setup page", logpkg.ErrAttr(err))
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !wantsSetupPage(r.Header) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; font-src data:; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(page.Bytes())
	})
}

func wantsSetupPage(h http.Header) bool {
	for key := range h {
		if strings.HasPrefix(key, "Mcp-") || strings.HasPrefix(key, "X-Signoz-") {
			return false
		}
		switch key {
		case "Authorization", "Signoz-Api-Key", "Last-Event-Id":
			return false
		}
	}

	// OAuth discovery and SSE clients must still receive their challenge,
	// even if their HTTP library also advertises HTML or a wildcard.
	html := false
	for _, line := range h.Values("Accept") {
		for item := range strings.SplitSeq(line, ",") {
			media, params, err := mime.ParseMediaType(item)
			if err != nil || media == "text/event-stream" || media == "application/json" {
				return false
			}
			if media != "text/html" {
				continue
			}
			if raw, ok := params["q"]; ok {
				q, err := strconv.ParseFloat(raw, 64)
				if err != nil || !(q > 0 && q <= 1) {
					return false
				}
			}
			html = true
		}
	}
	return html
}
