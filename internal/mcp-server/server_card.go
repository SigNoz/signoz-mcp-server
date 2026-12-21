package mcp_server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	signozmcp "github.com/SigNoz/signoz-mcp-server"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (m *MCPServer) registerServerCard(mux *http.ServeMux) {
	// Use the same public origin as OAuth discovery. Host, forwarded headers
	// and the tenant's SigNoz URL must never determine a cacheable endpoint.
	origin, err := util.NormalizeSigNozURL(m.config.OAuthIssuerURL)
	if err != nil || !strings.HasPrefix(origin, "https://") {
		m.logger.Warn("MCP server card disabled because OAUTH_ISSUER_URL is not an HTTPS origin")
		return
	}

	card := struct {
		Schema string `json:"$schema"`
		mcp.Implementation
		Remotes []map[string]string `json:"remotes"`
	}{
		Schema:         "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json",
		Implementation: signozmcp.RegistryInfo(),
		Remotes:        []map[string]string{{"type": "streamable-http", "url": origin + "/mcp"}},
	}
	body, err := json.Marshal(card)
	if err != nil {
		m.logger.Error("MCP server card disabled", "error", err)
		return
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	serve := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, If-None-Match")
		w.Header().Set("Access-Control-Expose-Headers", "ETag")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/mcp-server-card+json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("ETag", etag)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}
	mux.HandleFunc("GET /mcp/server-card", serve)
	mux.HandleFunc("OPTIONS /mcp/server-card", serve)
}
