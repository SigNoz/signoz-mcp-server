package mcp_server

import (
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
	"github.com/SigNoz/signoz-mcp-server/internal/connectui"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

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

	page, err := connectui.Setup(endpoint, regions)
	if err != nil {
		m.logger.Error("Failed to render MCP setup page", logpkg.ErrAttr(err))
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !wantsSetupPage(r.Header) {
			next.ServeHTTP(w, r)
			return
		}
		page.ServeHTTP(w, r)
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
