package mcp_server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	"github.com/SigNoz/signoz-mcp-server/pkg/instructions"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Keep this tool listed for all clients. It's the only way to run a saved panel.
const savedPanelToolName = "signoz_query_dashboard_panel"

var (
	viewToolNames     = []string{"signoz_render_chart", savedPanelToolName, "signoz_render_trace", "signoz_render_thread"}
	drawOnlyToolNames = []string{"signoz_render_chart", "signoz_render_trace", "signoz_render_thread"}
)

const viewRoutingHint = "- Draw a chart: signoz_render_chart."

func appsExtension(settings any) map[string]any {
	return map[string]any{"extensions": map[string]any{mcpapps.ExtensionID: settings}}
}

// A nil map omits capabilities. The SDK accepts that in 2025-11-25
// initialize but rejects it before dispatch under protocol 2026-07-28.
type appsDeclaration struct {
	name         string
	capabilities map[string]any
	want         mcpapps.Discovery
}

var appsDeclarations = []appsDeclaration{
	{"no capabilities object", nil, mcpapps.DiscoveryUnknown},
	{"capabilities without the extension", map[string]any{}, mcpapps.DiscoveryUnsupported},
	{"mimeTypes holding the view type", appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}}), mcpapps.DiscoveryConfirmed},
	{"mimeTypes without the view type", appsExtension(map[string]any{"mimeTypes": []any{"text/html"}}), mcpapps.DiscoveryUnsupported},
	{"an empty mimeTypes list", appsExtension(map[string]any{"mimeTypes": []any{}}), mcpapps.DiscoveryUnsupported},
	{"the extension without mimeTypes", appsExtension(map[string]any{}), mcpapps.DiscoveryUnknown},
	{"mimeTypes as a string", appsExtension(map[string]any{"mimeTypes": mcpapps.ResourceMIMEType}), mcpapps.DiscoveryUnknown},
	{"mimeTypes holding only a non-string", appsExtension(map[string]any{"mimeTypes": []any{7}}), mcpapps.DiscoveryUnknown},
	{"mimeTypes holding the view type and a non-string", appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType, 7}}), mcpapps.DiscoveryUnknown},
	{"extension settings that are not an object", appsExtension(true), mcpapps.DiscoveryUnknown},
	{"mimeTypes null", appsExtension(map[string]any{"mimeTypes": nil}), mcpapps.DiscoveryUnknown},
	{"mimeTypes an object", appsExtension(map[string]any{"mimeTypes": map[string]any{"0": mcpapps.ResourceMIMEType}}), mcpapps.DiscoveryUnknown},
	// MCP Apps hosts compare the view MIME type as an exact string.
	{"the view type in upper case", appsExtension(map[string]any{"mimeTypes": []any{"TEXT/HTML;PROFILE=MCP-APP"}}), mcpapps.DiscoveryUnsupported},
	{"the view type with a space", appsExtension(map[string]any{"mimeTypes": []any{"text/html; profile=mcp-app"}}), mcpapps.DiscoveryUnsupported},
	{"the view type after another type", appsExtension(map[string]any{"mimeTypes": []any{"text/html", mcpapps.ResourceMIMEType}}), mcpapps.DiscoveryConfirmed},
	{"the view type twice", appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType, mcpapps.ResourceMIMEType}}), mcpapps.DiscoveryConfirmed},
	{"the extension under experimental", map[string]any{"experimental": map[string]any{mcpapps.ExtensionID: map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}}}}, mcpapps.DiscoveryUnsupported},
	{"another extension only", map[string]any{"extensions": map[string]any{"io.modelcontextprotocol/other": map[string]any{}}}, mcpapps.DiscoveryUnsupported},
}

type discoveryClient interface {
	instructions(t *testing.T) string
	listTools(t *testing.T) []map[string]any
	callChart(t *testing.T) map[string]any
}

const legacyProtocolVersion = "2025-11-25"

func modernMeta(capabilities map[string]any) map[string]any {
	return map[string]any{
		"io.modelcontextprotocol/protocolVersion":    modernProtocolVersion,
		"io.modelcontextprotocol/clientCapabilities": capabilities,
		"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "apps-discovery-test", "version": "1"},
	}
}

func initializeParams(capabilities map[string]any) map[string]any {
	params := map[string]any{
		"protocolVersion": legacyProtocolVersion,
		"clientInfo":      map[string]any{"name": "apps-discovery-test", "version": "1"},
	}
	if capabilities != nil {
		params["capabilities"] = capabilities
	}
	return params
}

var renderChartCall = map[string]any{
	"name": "signoz_render_chart",
	"arguments": map[string]any{
		"queryTool":      "signoz_aggregate_logs",
		"queryArguments": map[string]any{"aggregations": "count()", "timeRange": "15m"},
	},
}

func withCursor(params map[string]any, cursor string) map[string]any {
	if cursor != "" {
		params["cursor"] = cursor
	}
	return params
}

func followCursor(t *testing.T, page func(cursor string) map[string]any) []map[string]any {
	t.Helper()
	var pages []map[string]any
	cursor := ""
	for range 100 {
		result := page(cursor)
		pages = append(pages, result)
		next, _ := result["nextCursor"].(string)
		if next == "" {
			return pages
		}
		cursor = next
	}
	t.Fatalf("tools/list returned a nextCursor on 100 pages in a row")
	return nil
}

func rpcResult(t *testing.T, what string, response map[string]any) map[string]any {
	t.Helper()
	result, ok := response["result"].(map[string]any)
	if !ok {
		t.Fatalf("%s returned no result: %#v", what, response)
	}
	return result
}

type stdioDiscoveryClient struct {
	session *rawIOProtocolSession
	modern  bool
	caps    map[string]any
	nextID  int
}

func newStdioDiscoveryClient(t *testing.T, m *MCPServer, s *mcp.Server, modern bool, capabilities map[string]any) *stdioDiscoveryClient {
	t.Helper()
	ctx := util.SetSigNozURL(util.SetAPIKey(context.Background(), m.config.APIKey), m.config.URL)
	return &stdioDiscoveryClient{session: newRawIOProtocolSessionContext(t, ctx, s), modern: modern, caps: capabilities, nextID: 1}
}

func (c *stdioDiscoveryClient) call(t *testing.T, method string, params map[string]any) map[string]any {
	t.Helper()
	c.nextID++
	if c.modern {
		meta := modernMeta(c.caps)
		params["_meta"] = meta
	}
	return rpcResult(t, method, c.session.send(protocolRequestJSON(t, c.nextID, method, params), true))
}

func (c *stdioDiscoveryClient) instructions(t *testing.T) string {
	t.Helper()
	if c.modern {
		text, _ := c.call(t, "server/discover", map[string]any{})["instructions"].(string)
		return text
	}
	text, _ := c.call(t, "initialize", initializeParams(c.caps))["instructions"].(string)
	c.session.send(`{"jsonrpc":"2.0","method":"notifications/initialized","params":{}}`, false)
	return text
}

func (c *stdioDiscoveryClient) listTools(t *testing.T) []map[string]any {
	t.Helper()
	return followCursor(t, func(cursor string) map[string]any {
		return c.call(t, "tools/list", withCursor(map[string]any{}, cursor))
	})
}

func (c *stdioDiscoveryClient) callChart(t *testing.T) map[string]any {
	t.Helper()
	return c.call(t, "tools/call", copyFields(renderChartCall))
}

type httpDiscoveryClient struct {
	handler http.Handler
	modern  bool
	caps    map[string]any
	nextID  int
}

func (c *httpDiscoveryClient) post(t *testing.T, method, name string, params map[string]any) map[string]any {
	t.Helper()
	c.nextID++
	headers := http.Header{"Mcp-Protocol-Version": {legacyProtocolVersion}}
	if c.modern {
		params["_meta"] = modernMeta(c.caps)
		headers = modernHeaders(method, name)
	} else if method == "initialize" {
		headers = nil
	}
	response := protocolPOST(t, c.handler, protocolRequestJSON(t, c.nextID, method, params), headers)
	if response.status != http.StatusOK {
		t.Fatalf("%s status = %d; body=%s", method, response.status, response.body)
	}
	return rpcResult(t, method, response.wire)
}

func (c *httpDiscoveryClient) instructions(t *testing.T) string {
	t.Helper()
	if c.modern {
		text, _ := c.post(t, "server/discover", "", map[string]any{})["instructions"].(string)
		return text
	}
	text, _ := c.post(t, "initialize", "", initializeParams(c.caps))["instructions"].(string)
	return text
}

func (c *httpDiscoveryClient) listTools(t *testing.T) []map[string]any {
	t.Helper()
	return followCursor(t, func(cursor string) map[string]any {
		return c.post(t, "tools/list", "", withCursor(map[string]any{}, cursor))
	})
}

func (c *httpDiscoveryClient) callChart(t *testing.T) map[string]any {
	t.Helper()
	return c.post(t, "tools/call", "signoz_render_chart", copyFields(renderChartCall))
}

// Keep each call's _meta out of the shared request.
func copyFields(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields)+1)
	for key, value := range fields {
		out[key] = value
	}
	return out
}

func listedTools(t *testing.T, pages []map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, page := range pages {
		listed, ok := page["tools"].([]any)
		if !ok {
			t.Fatalf("tools/list result.tools = %#v, want an array", page["tools"])
		}
		for _, item := range listed {
			tool, _ := item.(map[string]any)
			name, _ := tool["name"].(string)
			if _, duplicate := out[name]; duplicate {
				t.Fatalf("tools/list returned %s twice across its pages", name)
			}
			encoded, err := json.Marshal(tool)
			if err != nil {
				t.Fatal(err)
			}
			out[name] = string(encoded)
		}
	}
	return out
}

func sortedKeys(set map[string]string) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func toolsFor(all []string, state mcpapps.Discovery) []string {
	if state != mcpapps.DiscoveryUnsupported {
		return all
	}
	return slices.DeleteFunc(slices.Clone(all), func(name string) bool { return slices.Contains(drawOnlyToolNames, name) })
}

func assertInstructionsFor(t *testing.T, state mcpapps.Discovery, got string) {
	t.Helper()
	if state != mcpapps.DiscoveryConfirmed {
		if got != instructions.ServerInstructions {
			t.Errorf("instructions for a %s client differ from instructions.ServerInstructions (%d bytes, want %d); only a confirmed client gets the routing line", state, len(got), len(instructions.ServerInstructions))
		}
		return
	}
	if !strings.Contains(got, viewRoutingHint+"\n") {
		t.Errorf("instructions for a confirmed client lack the routing line %q", viewRoutingHint)
	}
	if without := strings.Replace(got, viewRoutingHint+"\n", "", 1); without != instructions.ServerInstructions {
		t.Errorf("instructions for a confirmed client differ from the base text by more than the routing line (%d bytes, want %d)", len(without), len(instructions.ServerInstructions))
	}
}

func assertChartCallSucceeds(t *testing.T, result map[string]any) {
	t.Helper()
	if isError, _ := result["isError"].(bool); isError {
		t.Fatalf("tools/call signoz_render_chart returned a tool error: %#v", result)
	}
	blocks, _ := result["content"].([]any)
	if len(blocks) == 0 {
		t.Fatalf("tools/call signoz_render_chart returned no content: %#v", result)
	}
	first, _ := blocks[0].(map[string]any)["text"].(string)
	if !strings.HasPrefix(first, `{"status":"success","data":{"type":"time_series"`) {
		t.Errorf("tools/call signoz_render_chart first block is not the query result: %.80s", first)
	}
}

// Hiding a tool from discovery must leave direct calls working.
func TestAppsDiscovery_FollowsWhatTheClientDeclared(t *testing.T) {
	m, s := seriesServer(t)
	handler := m.buildHTTP(s).Handler
	allTools := manifestToolNames(t)
	baseline := listedTools(t, (&httpDiscoveryClient{handler: handler}).listTools(t))
	if got := sortedKeys(baseline); !slices.Equal(got, allTools) {
		t.Fatalf("unfiltered tools/list = %v, want every manifest tool %v", got, allTools)
	}
	if !strings.Contains(baseline[savedPanelToolName], `"resourceUri":"`+mcpapps.ChartResourceURI+`"`) {
		t.Fatalf("%s does not link the chart view: %s", savedPanelToolName, baseline[savedPanelToolName])
	}

	transports := []struct {
		name                 string
		toolsSeeCapabilities bool
		modern               bool
		client               func(capabilities map[string]any) discoveryClient
	}{
		{"stdio 2025-11-25", true, false, func(c map[string]any) discoveryClient { return newStdioDiscoveryClient(t, m, s, false, c) }},
		{"stdio 2026-07-28", true, true, func(c map[string]any) discoveryClient { return newStdioDiscoveryClient(t, m, s, true, c) }},
		// A stateless tools/list before 2026-07-28 cannot see what initialize declared.
		{"stateless HTTP 2025-11-25", false, false, func(c map[string]any) discoveryClient {
			return &httpDiscoveryClient{handler: handler, caps: c}
		}},
		{"stateless HTTP 2026-07-28", true, true, func(c map[string]any) discoveryClient {
			return &httpDiscoveryClient{handler: handler, modern: true, caps: c}
		}},
	}
	for _, transport := range transports {
		for _, declaration := range appsDeclarations {
			if declaration.capabilities == nil && transport.modern {
				continue
			}
			t.Run(transport.name+"/"+declaration.name, func(t *testing.T) {
				client := transport.client(declaration.capabilities)
				assertInstructionsFor(t, declaration.want, client.instructions(t))

				listState := declaration.want
				if !transport.toolsSeeCapabilities {
					listState = mcpapps.DiscoveryUnknown
				}
				listed := listedTools(t, client.listTools(t))
				if got, want := sortedKeys(listed), toolsFor(allTools, listState); !slices.Equal(got, want) {
					t.Errorf("tools/list for a %s client = %d tools, want %d\n got: %v\nwant: %v", listState, len(got), len(want), got, want)
				}
				for name, tool := range listed {
					if tool != baseline[name] {
						t.Errorf("tools/list changed %s for a %s client\n got: %s\nwant: %s", name, listState, tool, baseline[name])
					}
				}

				assertChartCallSucceeds(t, client.callChart(t))
			})
		}
	}
}

func TestAppsDiscovery_RoutingLineOnlyReachesClientsThatListTheTools(t *testing.T) {
	m, s := seriesServer(t)
	handler := m.buildHTTP(s).Handler
	type declared struct {
		name         string
		capabilities map[string]any
	}
	var declarations []declared
	for _, declaration := range appsDeclarations {
		if declaration.capabilities != nil {
			declarations = append(declarations, declared{declaration.name, declaration.capabilities})
		}
	}
	hinted := 0
	for _, declaration := range declarations {
		capabilities := declaration.capabilities
		t.Run(declaration.name, func(t *testing.T) {
			for name, client := range map[string]discoveryClient{
				"stdio 2025-11-25":          newStdioDiscoveryClient(t, m, s, false, capabilities),
				"stateless HTTP 2026-07-28": &httpDiscoveryClient{handler: handler, modern: true, caps: capabilities},
			} {
				text := client.instructions(t)
				if strings.Contains(text, viewRoutingHint) {
					hinted++
				}
				listed := listedTools(t, client.listTools(t))
				for _, tool := range viewToolNames {
					if strings.Contains(text, tool) {
						if _, ok := listed[tool]; !ok {
							t.Errorf("%s: the instructions name %s, which tools/list leaves out", name, tool)
						}
					}
				}
			}
		})
	}
	if hinted == 0 {
		t.Fatal("no declaration reached the routing line, so nothing above checked the invariant")
	}
}

// Before 2026-07-28 only the session's initialize can declare capabilities.
func TestAppsDiscovery_ReadsCapabilitiesWhereTheRequestsEraPutsThem(t *testing.T) {
	m, s := seriesServer(t)
	confirmed := appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}})
	listWith := func(capabilities map[string]any) map[string]any {
		return map[string]any{"_meta": map[string]any{"io.modelcontextprotocol/clientCapabilities": capabilities}}
	}
	renderTools := func(page map[string]any) int {
		listed := listedTools(t, []map[string]any{page})
		count := 0
		for _, tool := range drawOnlyToolNames {
			if _, ok := listed[tool]; ok {
				count++
			}
		}
		return count
	}

	supported := newStdioDiscoveryClient(t, m, s, false, confirmed)
	supported.instructions(t)
	if got := renderTools(supported.call(t, "tools/list", listWith(map[string]any{}))); got != len(drawOnlyToolNames) {
		t.Errorf("a session that negotiated support lists %d drawing tools after a request with empty _meta capabilities, want %d", got, len(drawOnlyToolNames))
	}

	unsupported := newStdioDiscoveryClient(t, m, s, false, map[string]any{})
	unsupported.instructions(t)
	if got := renderTools(unsupported.call(t, "tools/list", listWith(confirmed))); got != 0 {
		t.Errorf("a session that negotiated no support lists %d drawing tools after a request with _meta capabilities, want 0", got)
	}

	stateless := &httpDiscoveryClient{handler: m.buildHTTP(s).Handler}
	if got := renderTools(stateless.post(t, "tools/list", "", listWith(map[string]any{}))); got != len(drawOnlyToolNames) {
		t.Errorf("a stateless 2025-11-25 request with empty _meta capabilities lists %d drawing tools, want %d: it has no session to read", got, len(drawOnlyToolNames))
	}
}

func TestAppsDiscovery_AModernRequestIsReadOnItsOwnDeclaration(t *testing.T) {
	m, s := seriesServer(t)
	handler := m.buildHTTP(s).Handler
	confirmed := &httpDiscoveryClient{handler: handler, modern: true, caps: appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}})}
	without := &httpDiscoveryClient{handler: handler, modern: true, caps: map[string]any{}}
	listsDrawing := func(client *httpDiscoveryClient) bool {
		_, ok := listedTools(t, client.listTools(t))[drawOnlyToolNames[0]]
		return ok
	}

	if !strings.Contains(confirmed.instructions(t), viewRoutingHint) {
		t.Fatal("a confirmed server/discover did not get the routing line")
	}
	for step, tc := range []struct {
		client *httpDiscoveryClient
		want   bool
	}{{confirmed, true}, {without, false}, {confirmed, true}, {without, false}} {
		if got := listsDrawing(tc.client); got != tc.want {
			t.Errorf("request %d: drawing tools listed = %t, want %t", step+1, got, tc.want)
		}
	}
}

func TestAppsDiscovery_InterleavedClientsEachGetTheirOwn(t *testing.T) {
	m, s := seriesServer(t)
	handler := m.buildHTTP(s).Handler
	allTools := manifestToolNames(t)
	confirmed := appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}})
	unsupported := map[string]any{}

	t.Run("two stdio sessions", func(t *testing.T) {
		host := newStdioDiscoveryClient(t, m, s, false, confirmed)
		plain := newStdioDiscoveryClient(t, m, s, false, unsupported)
		assertInstructionsFor(t, mcpapps.DiscoveryConfirmed, host.instructions(t))
		assertInstructionsFor(t, mcpapps.DiscoveryUnsupported, plain.instructions(t))
		for round := range 5 {
			for _, client := range []struct {
				name   string
				client *stdioDiscoveryClient
				state  mcpapps.Discovery
			}{{"host", host, mcpapps.DiscoveryConfirmed}, {"plain", plain, mcpapps.DiscoveryUnsupported}} {
				got := sortedKeys(listedTools(t, client.client.listTools(t)))
				if want := toolsFor(allTools, client.state); !slices.Equal(got, want) {
					t.Fatalf("round %d: %s session listed %d tools, want %d", round, client.name, len(got), len(want))
				}
			}
		}
	})

	t.Run("concurrent stateless HTTP", func(t *testing.T) {
		type outcome struct {
			state        mcpapps.Discovery
			instructions string
			tools        []string
			err          error
		}
		post := func(id int, method string, capabilities map[string]any) (map[string]any, error) {
			body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": map[string]any{"_meta": modernMeta(capabilities)}})
			if err != nil {
				return nil, err
			}
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			for key, values := range modernHeaders(method, "") {
				req.Header[key] = values
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			var response map[string]any
			if err := json.Unmarshal(rr.Body.Bytes(), &response); err != nil {
				return nil, fmt.Errorf("%s status %d: %w: %s", method, rr.Code, err, rr.Body.String())
			}
			result, ok := response["result"].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s returned no result: %s", method, rr.Body.String())
			}
			return result, nil
		}
		const perClient = 20
		outcomes := make(chan outcome, 2*perClient)
		var wg sync.WaitGroup
		for i := range 2 * perClient {
			state, capabilities := mcpapps.DiscoveryConfirmed, confirmed
			if i%2 == 1 {
				state, capabilities = mcpapps.DiscoveryUnsupported, unsupported
			}
			wg.Go(func() {
				discovered, err := post(2*i, "server/discover", capabilities)
				if err != nil {
					outcomes <- outcome{err: err}
					return
				}
				listed, err := post(2*i+1, "tools/list", capabilities)
				if err != nil {
					outcomes <- outcome{err: err}
					return
				}
				var names []string
				items, _ := listed["tools"].([]any)
				for _, item := range items {
					name, _ := item.(map[string]any)["name"].(string)
					names = append(names, name)
				}
				slices.Sort(names)
				text, _ := discovered["instructions"].(string)
				outcomes <- outcome{state: state, instructions: text, tools: names}
			})
		}
		wg.Wait()
		close(outcomes)
		for got := range outcomes {
			if got.err != nil {
				t.Fatal(got.err)
			}
			assertInstructionsFor(t, got.state, got.instructions)
			if want := toolsFor(allTools, got.state); !slices.Equal(got.tools, want) {
				t.Errorf("a %s client listed %d tools, want %d", got.state, len(got.tools), len(want))
			}
		}
	})

	t.Run("the registered catalog is unchanged afterwards", func(t *testing.T) {
		got := sortedKeys(listedTools(t, (&httpDiscoveryClient{handler: handler}).listTools(t)))
		if !slices.Equal(got, allTools) {
			t.Fatalf("tools/list after the shaped requests = %v, want %v", got, allTools)
		}
	})
}

func pagedHTTPHandler(t *testing.T, pageSize int) http.Handler {
	t.Helper()
	logger := logpkg.New("error")
	cfg := &config.Config{TransportMode: "http", Host: "127.0.0.1", Port: "0", URL: "https://example.invalid", APIKey: "dummy-key", ClientCacheSize: 8, ClientCacheTTL: time.Minute, MaxRequestBytes: 4 << 20}
	m := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, nil, nil)
	s := m.newSDKServerWithPageSize(pageSize)
	m.registerHandlers(s)
	return m.buildHTTP(s).Handler
}

func TestAppsDiscovery_HiddenToolsKeepTheCursorChainWhole(t *testing.T) {
	allTools := manifestToolNames(t)
	for _, pageSize := range []int{1, 2, 3, 5, officialSDKPageSize} {
		handler := pagedHTTPHandler(t, pageSize)
		for _, declaration := range []appsDeclaration{
			{"confirmed", appsExtension(map[string]any{"mimeTypes": []any{mcpapps.ResourceMIMEType}}), mcpapps.DiscoveryConfirmed},
			{"unsupported", map[string]any{}, mcpapps.DiscoveryUnsupported},
		} {
			t.Run(fmt.Sprintf("page size %d/%s", pageSize, declaration.name), func(t *testing.T) {
				client := &httpDiscoveryClient{handler: handler, modern: true, caps: declaration.capabilities}
				pages := client.listTools(t)
				emptyPageWithCursor := false
				for index, page := range pages {
					if page["cacheScope"] != "private" {
						t.Errorf("page %d cacheScope = %#v, want private on every page", index, page["cacheScope"])
					}
					items, _ := page["tools"].([]any)
					if next, _ := page["nextCursor"].(string); len(items) == 0 && next != "" {
						emptyPageWithCursor = true
					}
				}
				if got, want := sortedKeys(listedTools(t, pages)), toolsFor(allTools, declaration.want); !slices.Equal(got, want) {
					t.Errorf("tools across %d pages = %v\nwant %v", len(pages), got, want)
				}
				// A page size of one forces an empty page when a drawing tool is hidden.
				if pageSize == 1 && declaration.want == mcpapps.DiscoveryUnsupported && !emptyPageWithCursor {
					t.Error("no page came back empty with a nextCursor; the case this run exists for did not occur")
				}
			})
		}
	}
}

func TestAppsDiscovery_ShapedResultsAreNotPubliclyCacheable(t *testing.T) {
	handler := pagedHTTPHandler(t, officialSDKPageSize)
	for _, declaration := range appsDeclarations {
		if declaration.capabilities == nil {
			continue
		}
		t.Run(declaration.name, func(t *testing.T) {
			client := &httpDiscoveryClient{handler: handler, modern: true, caps: declaration.capabilities}
			for _, method := range []string{"server/discover", "tools/list"} {
				result := client.post(t, method, "", map[string]any{})
				if result["cacheScope"] != "private" || result["ttlMs"] != float64(0) {
					t.Errorf("%s cache = ttlMs %#v cacheScope %#v, want ttlMs 0 and cacheScope private", method, result["ttlMs"], result["cacheScope"])
				}
			}
			for _, method := range []string{"resources/list", "prompts/list"} {
				if scope := client.post(t, method, "", map[string]any{})["cacheScope"]; scope != "public" {
					t.Errorf("%s cacheScope = %#v, want public: its result is the same for every client", method, scope)
				}
			}
		})
	}
}
