package mcp_server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	"github.com/SigNoz/signoz-mcp-server/pkg/dashboard"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// externalLoad matches markup that would fetch a script or stylesheet.
var externalLoad = regexp.MustCompile(`(?i)<script[^>]+\bsrc=|<link[^>]+\bhref=`)

// An MCP Apps host learns that a tool has a view from the tool's _meta, then
// fetches the view with resources/read. Every link has to resolve to a page the
// host will accept, and the server has to declare the extension for a host to
// look at all.
func TestMCPApps_EveryToolViewIsAPageTheHostCanLoad(t *testing.T) {
	s := buildTestServer(t)
	ctx := context.Background()
	c, err := newIntegrationClient(t, s)
	if err != nil {
		t.Fatal(err)
	}

	if _, declared := c.client.InitializeResult().Capabilities.Extensions[mcpapps.ExtensionID]; !declared {
		t.Errorf("initialize capabilities.extensions lacks %q", mcpapps.ExtensionID)
	}

	listed, err := c.ListResources(ctx, &mcp.ListResourcesParams{})
	if err != nil {
		t.Fatal(err)
	}
	resources := make(map[string]*mcp.Resource, len(listed.Resources))
	for _, resource := range listed.Resources {
		resources[resource.URI] = resource
	}

	toolsResult, err := c.ListTools(ctx, &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	views := 0
	for _, tool := range toolsResult.Tools {
		ui, _ := tool.Meta["ui"].(map[string]any)
		uri, _ := ui["resourceUri"].(string)
		if uri == "" {
			if _, legacy := tool.Meta["ui/resourceUri"]; legacy {
				t.Errorf("%s sets the legacy ui/resourceUri key without _meta.ui.resourceUri", tool.Name)
			}
			continue
		}
		views++
		t.Run(tool.Name, func(t *testing.T) {
			if !strings.HasPrefix(uri, "ui://") {
				t.Fatalf("_meta.ui.resourceUri = %q, want a ui:// URI", uri)
			}
			// Hosts built before the stable specification read the flat key.
			if legacy, _ := tool.Meta["ui/resourceUri"].(string); legacy != uri {
				t.Errorf("_meta[\"ui/resourceUri\"] = %q, want %q", legacy, uri)
			}
			if !tool.Annotations.ReadOnlyHint {
				t.Errorf("a tool with a view runs on every render; %s is not read-only", tool.Name)
			}
			if resource := resources[uri]; resource == nil {
				t.Errorf("%s is not in resources/list", uri)
			} else if resource.MIMEType != mcpapps.ResourceMIMEType {
				t.Errorf("listed MIME type = %q, want %q", resource.MIMEType, mcpapps.ResourceMIMEType)
			}

			read, err := c.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
			if err != nil {
				t.Fatalf("resources/read %s: %v", uri, err)
			}
			if len(read.Contents) != 1 {
				t.Fatalf("resources/read returned %d contents, want 1", len(read.Contents))
			}
			content := read.Contents[0]
			if content.MIMEType != mcpapps.ResourceMIMEType {
				t.Errorf("read MIME type = %q, want %q", content.MIMEType, mcpapps.ResourceMIMEType)
			}
			if !strings.HasPrefix(strings.ToLower(content.Text), "<!doctype html>") {
				t.Errorf("view does not start with an HTML5 doctype: %.60q", content.Text)
			}

			// The view declares no origins, so the host blocks every network
			// load. A page that needed one would render blank.
			policy, _ := content.Meta["ui"].(map[string]any)
			csp, _ := policy["csp"].(map[string]any)
			if csp == nil {
				t.Fatalf("read contents carry no _meta.ui.csp: %#v", content.Meta)
			}
			for _, key := range []string{"connectDomains", "resourceDomains"} {
				if origins, _ := csp[key].([]any); len(origins) != 0 {
					t.Errorf("_meta.ui.csp.%s = %v, want none", key, origins)
				}
			}
			if found := externalLoad.FindString(content.Text); found != "" {
				t.Errorf("view loads an external file (%q) but declares no origin for it", found)
			}
		})
	}
	if views == 0 {
		t.Fatal("no listed tool links a view; MCP Apps hosts would render nothing")
	}
}

// seriesHTTPHandler is the production stateless HTTP handler over a SigNoz
// that answers every query_range call with one series.
func seriesHTTPHandler(t *testing.T) http.Handler {
	t.Helper()
	m, s := seriesServer(t)
	return m.buildHTTP(s).Handler
}

// seriesServer is the production server over a SigNoz that answers every
// query_range call with one series.
func seriesServer(t *testing.T) (*MCPServer, *mcp.Server) {
	t.Helper()
	initClickhouseSchemaOnce.Do(dashboard.InitClickhouseSchema)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v5/query_range" {
			http.Error(w, `{"error":"unexpected upstream request"}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"type":"time_series","meta":{"stepIntervals":{"A":60}},"data":{"results":[{"queryName":"A","aggregations":[{"index":0,"alias":"__result_0","meta":{},"series":[{"values":[{"timestamp":1796575980000,"value":7}]}]}]}]}}}`))
	}))
	t.Cleanup(upstream.Close)

	logger := logpkg.New("error")
	cfg := &config.Config{TransportMode: "http", Host: "127.0.0.1", Port: "0", URL: upstream.URL, APIKey: "dummy-key", ClientCacheSize: 8, ClientCacheTTL: time.Minute, MaxRequestBytes: 4 << 20}
	m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, nil, nil)
	s := m.newSDKServer()
	m.registerHandlers(s)
	return m, s
}

// A client with a session, such as Claude Desktop over stdio, declares its
// capabilities once in initialize. A host that draws views must not be told
// that it shows no chart, and a client that draws none must be.
func TestMCPApps_ChartNoteFollowsWhatASessionDeclared(t *testing.T) {
	tests := []struct {
		name       string
		extensions map[string]any
		wantNote   bool
	}{
		{"a host that declares MCP Apps", map[string]any{mcpapps.ExtensionID: map[string]any{"mimeTypes": []string{mcpapps.ResourceMIMEType}}}, false},
		{"a client that declares no extension", nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, s := seriesServer(t)
			// The stdio transport seeds the tenant the same way before it serves.
			ctx := util.SetSigNozURL(util.SetAPIKey(context.Background(), m.config.APIKey), m.config.URL)
			serverTransport, clientTransport := mcp.NewInMemoryTransports()
			serverSession, err := s.Connect(ctx, serverTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = serverSession.Close() })
			client := mcp.NewClient(&mcp.Implementation{Name: "apps-host", Version: "1"},
				&mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{Extensions: tc.extensions}})
			session, err := client.Connect(ctx, clientTransport, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = session.Close() })

			result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "signoz_render_chart", Arguments: map[string]any{
				"queryTool":      "signoz_aggregate_logs",
				"queryArguments": map[string]any{"aggregations": "count()", "timeRange": "15m"},
			}})
			if err != nil {
				t.Fatal(err)
			}
			var text strings.Builder
			for _, block := range result.Content {
				if content, ok := block.(*mcp.TextContent); ok {
					text.WriteString(content.Text)
				}
			}
			if result.IsError {
				t.Fatalf("tools/call returned a tool error: %s", text.String())
			}
			if noted := strings.Contains(text.String(), "did not declare MCP Apps support"); noted != tc.wantNote {
				t.Errorf("no-chart note present = %v, want %v\n%s", noted, tc.wantNote, text.String())
			}
		})
	}
}

// Over stateless HTTP the server sees a client's capabilities only on protocol
// versions that send them with each request. A client on an older version
// declared them in an initialize this request cannot see, and it may well draw
// the chart, so it must not be told that it shows none.
func TestMCPApps_ChartNoteFollowsWhatTheRequestDeclares(t *testing.T) {
	handler := seriesHTTPHandler(t)
	call := map[string]any{
		"name": "signoz_render_chart",
		"arguments": map[string]any{
			"queryTool":      "signoz_aggregate_logs",
			"queryArguments": map[string]any{"aggregations": "count()", "timeRange": "15m"},
		},
	}
	modernMeta := func(capabilities map[string]any) map[string]any {
		return map[string]any{
			"io.modelcontextprotocol/protocolVersion":    modernProtocolVersion,
			"io.modelcontextprotocol/clientCapabilities": capabilities,
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "apps-test", "version": "1"},
		}
	}
	appsDeclared := map[string]any{"extensions": map[string]any{
		mcpapps.ExtensionID: map[string]any{"mimeTypes": []string{mcpapps.ResourceMIMEType}},
	}}

	tests := []struct {
		name     string
		body     string
		headers  http.Header
		wantNote bool
	}{
		{"a request on a version that sends no capabilities",
			protocolRequestJSON(t, 1, "tools/call", call), http.Header{"Mcp-Protocol-Version": {"2025-11-25"}}, false},
		{"capabilities that declare MCP Apps",
			protocolRequestJSON(t, 2, "tools/call", modernParams(modernMeta(appsDeclared), call)), modernHeaders("tools/call", "signoz_render_chart"), false},
		{"capabilities without MCP Apps",
			protocolRequestJSON(t, 3, "tools/call", modernParams(modernMeta(map[string]any{}), call)), modernHeaders("tools/call", "signoz_render_chart"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := protocolPOST(t, handler, tc.body, tc.headers)
			result, _ := response.wire["result"].(map[string]any)
			if response.status != http.StatusOK || result == nil {
				t.Fatalf("tools/call failed: status=%d body=%s", response.status, response.body)
			}
			if isError, _ := result["isError"].(bool); isError {
				t.Fatalf("tools/call returned a tool error: %s", response.body)
			}
			blocks, _ := result["content"].([]any)
			if len(blocks) == 0 {
				t.Fatalf("result has no content: %s", response.body)
			}
			first, _ := blocks[0].(map[string]any)["text"].(string)
			if !strings.HasPrefix(first, `{"status":"success","data":{"type":"time_series"`) {
				t.Errorf("first block is not the query result: %.80s", first)
			}
			noted := strings.Contains(string(response.body), "did not declare MCP Apps support")
			if noted != tc.wantNote {
				t.Errorf("no-chart note present = %v, want %v\nbody: %s", noted, tc.wantNote, response.body)
			}
		})
	}
}
