package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

const chartScalarResponse = `{"status":"success","data":{"type":"scalar","meta":{"stepIntervals":{"A":5}},"data":{"results":[{"queryName":"A","columns":[{"name":"service.name","queryName":"A","aggregationIndex":0,"columnType":"group"},{"name":"__result_0","queryName":"A","aggregationIndex":0,"columnType":"aggregation"}],"data":[["checkout-svc",7]]}]}}}`

const chartSeriesResponse = `{"status":"success","data":{"type":"time_series","meta":{"stepIntervals":{"A":60}},"data":{"results":[{"queryName":"A","aggregations":[{"index":0,"alias":"__result_0","meta":{},"series":[{"values":[{"timestamp":1796575980000,"value":7}]}]}]}]}}}`

// chartCatalog registers the full catalog on a server whose SigNoz answers
// every query_range call with response, and records what each call sent.
func chartCatalog(t *testing.T, response string) (*mcp.Server, *[]map[string]any) {
	t.Helper()
	h, bodies := queryRangeRecorder(t, response)
	server := newMCPTestServer()
	h.RegisterAllToolHandlers(server)
	return server, bodies
}

func callTool(ctx context.Context, t *testing.T, server *mcp.Server, name string, arguments string) *mcp.CallToolResult {
	t.Helper()
	message, err := json.Marshal(map[string]any{"params": map[string]any{"name": name, "arguments": json.RawMessage(arguments)}})
	require.NoError(t, err)
	return callTestToolFromJSONRPC(ctx, t, server, message)
}

// The chart tool is the query tool plus a view: a client without MCP Apps must
// get exactly what the query tool returns, and SigNoz must get the same request.
func TestRenderChart_ReturnsWhatTheQueryToolReturns(t *testing.T) {
	const builderQuery = `{"query":{"schemaVersion":"v1","start":1796575980000,"end":1796576880000,"requestType":"time_series","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"traces","aggregations":[{"expression":"count()"}]}}]}}}`
	scalarBuilderQuery := strings.Replace(builderQuery, `"time_series"`, `"scalar"`, 1)
	tests := []struct {
		name      string
		queryTool string
		// arguments leaves requestType out wherever a time series is wanted
		// and the query tool has the parameter.
		arguments       string
		directArgs      string
		wantSignal      string
		wantRequestType string
	}{
		{"span statistics over time", "signoz_aggregate_traces", `{"aggregations":"p99(duration_nano)","groupBy":"service.name","start":1796575980000,"end":1796576880000}`,
			`{"aggregations":"p99(duration_nano)","groupBy":"service.name","start":1796575980000,"end":1796576880000,"requestType":"time_series"}`, "traces", "time_series"},
		{"log counts over time", "signoz_aggregate_logs", `{"aggregations":"count()","start":1796575980000,"end":1796576880000}`,
			`{"aggregations":"count()","start":1796575980000,"end":1796576880000,"requestType":"time_series"}`, "logs", "time_series"},
		{"a metric over time", "signoz_query_metrics", `{"metricName":"system.cpu.utilization","metricType":"gauge","start":1796575980000,"end":1796576880000}`,
			`{"metricName":"system.cpu.utilization","metricType":"gauge","start":1796575980000,"end":1796576880000,"requestType":"time_series"}`, "metrics", "time_series"},
		{"a builder query over time", "signoz_execute_builder_query", builderQuery, builderQuery, "traces", "time_series"},
		{"one span statistic per group", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":"service.name","start":1796575980000,"end":1796576880000,"requestType":"scalar"}`,
			`{"aggregations":"count()","groupBy":"service.name","start":1796575980000,"end":1796576880000,"requestType":"scalar"}`, "traces", "scalar"},
		{"one metric total", "signoz_query_metrics", `{"metricName":"system.cpu.utilization","metricType":"gauge","start":1796575980000,"end":1796576880000,"requestType":"scalar","reduceTo":"avg"}`,
			`{"metricName":"system.cpu.utilization","metricType":"gauge","start":1796575980000,"end":1796576880000,"requestType":"scalar","reduceTo":"avg"}`, "metrics", "scalar"},
		{"a scalar builder query", "signoz_execute_builder_query", scalarBuilderQuery, scalarBuilderQuery, "traces", "scalar"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			response := chartSeriesResponse
			if tc.wantRequestType == "scalar" {
				response = chartScalarResponse
			}
			server, bodies := chartCatalog(t, response)

			charted := callTool(testCtx(), t, server, renderChartToolName,
				`{"queryTool":"`+tc.queryTool+`","queryArguments":`+tc.arguments+`,"title":"Any title"}`)
			require.False(t, charted.IsError, allTextBlocks(charted))
			direct := callTool(testCtx(), t, server, tc.queryTool, tc.directArgs)
			require.False(t, direct.IsError, allTextBlocks(direct))

			require.Equal(t, allTextBlocks(direct), allTextBlocks(charted))
			require.Equal(t, direct.StructuredContent, charted.StructuredContent)
			require.JSONEq(t, response, textContent(t, charted))

			require.Len(t, *bodies, 2)
			require.Equal(t, (*bodies)[1], (*bodies)[0], "the chart call and the direct call sent SigNoz different requests")
			requestType, envelope := sentEnvelope(t, (*bodies)[0])
			require.Equal(t, tc.wantRequestType, requestType)
			require.Equal(t, tc.wantSignal, envelope["spec"].(map[string]any)["signal"])
		})
	}
}

// A request the view cannot draw (rows, or no request at all) is rejected
// before SigNoz is called, with the field and the fix named.
func TestRenderChart_RejectsWhatItCannotChart(t *testing.T) {
	tests := []struct {
		name      string
		arguments string
		wantText  string
	}{
		{"an aggregate with a request type that returns rows", `{"queryTool":"signoz_aggregate_traces","queryArguments":{"aggregations":"count()","requestType":"raw"}}`,
			`"queryArguments.requestType" must be "time_series" or "scalar"; when omitted, this tool uses "time_series"`},
		{"a raw builder query", `{"queryTool":"signoz_execute_builder_query","queryArguments":{"query":{"start":1,"end":2,"requestType":"raw"}}}`,
			`"queryArguments.query.requestType" must be "time_series" or "scalar", because this tool draws values over time or one value per group. For raw rows call signoz_execute_builder_query directly`},
		{"a builder query with no request type", `{"queryTool":"signoz_execute_builder_query","queryArguments":{"query":{"start":1,"end":2}}}`,
			`"queryArguments.query.requestType" must be "time_series" or "scalar"`},
		{"builder arguments with no query", `{"queryTool":"signoz_execute_builder_query","queryArguments":{"requestType":"time_series"}}`,
			`"queryArguments.query" must be a JSON object`},
		{"a tool that returns rows", `{"queryTool":"signoz_search_logs","queryArguments":{}}`,
			`"queryTool" must be one of: signoz_query_metrics, signoz_aggregate_traces, signoz_aggregate_logs, signoz_execute_builder_query`},
		{"no query tool", `{"queryArguments":{"aggregations":"count()"}}`, `"queryTool" must be one of:`},
		{"query arguments as text", `{"queryTool":"signoz_aggregate_logs","queryArguments":"count()"}`,
			`"queryArguments" must be a JSON object holding the arguments of signoz_aggregate_logs`},
		{"no query arguments", `{"queryTool":"signoz_aggregate_logs"}`, `"queryArguments" must be a JSON object`},
		{"a title that is not text", `{"queryTool":"signoz_aggregate_logs","queryArguments":{"aggregations":"count()"},"title":7}`, `"title" must be a string`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, bodies := chartCatalog(t, chartSeriesResponse)

			result := callTool(testCtx(), t, server, renderChartToolName, tc.arguments)

			require.True(t, result.IsError, allTextBlocks(result))
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			require.Contains(t, textContent(t, result), tc.wantText)
			require.Empty(t, *bodies, "an unchartable request reached SigNoz")
		})
	}
}

// Errors and notices of the query tool reach the caller as they would on a
// direct call: its own validation text, and its notice for a mistyped argument.
func TestRenderChart_KeepsTheQueryToolsErrorsAndNotices(t *testing.T) {
	t.Run("validation error", func(t *testing.T) {
		server, bodies := chartCatalog(t, chartSeriesResponse)

		result := callTool(testCtx(), t, server, renderChartToolName, `{"queryTool":"signoz_aggregate_traces","queryArguments":{}}`)

		require.True(t, result.IsError)
		require.Equal(t, CodeValidationFailed, resultCode(t, result))
		require.Contains(t, textContent(t, result), `"aggregations"`)
		require.Empty(t, *bodies)
	})

	t.Run("input validation notice", func(t *testing.T) {
		server, _ := chartCatalog(t, chartSeriesResponse)

		result := callTool(testCtx(), t, server, renderChartToolName,
			`{"queryTool":"signoz_aggregate_logs","queryArguments":{"aggregations":"count()","timeRange":"1h","service":{"name":"checkout"}}}`)

		require.False(t, result.IsError, allTextBlocks(result))
		require.Contains(t, allTextBlocks(result), inputValidationNoticePrefix)
		require.Contains(t, allTextBlocks(result), "service")
	})

	t.Run("upstream error", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"invalid_input","message":"unknown function boom()"}}`))
		}))
		t.Cleanup(upstream.Close)
		h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "test-api-key", "SIGNOZ-API-KEY", nil))
		server := newMCPTestServer()
		h.RegisterAllToolHandlers(server)

		result := callTool(testCtx(), t, server, renderChartToolName, `{"queryTool":"signoz_aggregate_logs","queryArguments":{"aggregations":"boom()"}}`)

		require.True(t, result.IsError)
		require.Contains(t, textContent(t, result), "unknown function boom()")
		direct := callTool(testCtx(), t, server, "signoz_aggregate_logs", `{"aggregations":"boom()","requestType":"time_series"}`)
		require.Equal(t, resultCode(t, direct), resultCode(t, result))
	})
}

// A client that declared its capabilities without MCP Apps draws nothing, so
// the model is told not to promise a chart. A client that declared nothing
// (most stateless HTTP clients) or declared the extension gets the plain result.
func TestRenderChart_SaysWhenTheClientShowsNoChart(t *testing.T) {
	tests := []struct {
		name     string
		support  mcpapps.Support
		wantNote bool
	}{
		{"capabilities without MCP Apps", mcpapps.SupportAbsent, true},
		{"no capabilities on the request", mcpapps.SupportUnknown, false},
		{"MCP Apps declared", mcpapps.SupportPresent, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := queryRangeRecorder(t, chartSeriesResponse)
			server := newMCPTestServer()
			h.RegisterAllToolHandlers(server)
			request := makeToolRequest(renderChartToolName, map[string]any{
				"queryTool":      "signoz_aggregate_logs",
				"queryArguments": map[string]any{"aggregations": "count()"},
			})

			result, err := h.handleRenderChart(mcpapps.WithSupport(testCtx(), tc.support), request,
				func(name string) mcp.ToolHandlerFunc { return h.validatedTool(server, name) })

			require.NoError(t, err)
			require.False(t, result.IsError, allTextBlocks(result))
			if tc.wantNote {
				require.Contains(t, allTextBlocks(result), chartNotShownNote)
			} else {
				require.NotContains(t, allTextBlocks(result), "MCP Apps")
			}
			// The first block stays the query result either way, for the view and for parsers.
			require.JSONEq(t, chartSeriesResponse, textContent(t, result))
		})
	}
}

// The chart view runs in the user's browser and cannot report a result it
// could not read. When a query comes back in another shape than its request
// type returns, the server logs it; the result still goes out unchanged.
func TestRenderChart_WarnsWhenSigNozReturnsAnotherShape(t *testing.T) {
	const empty = `{"status":"success","data":{"type":"time_series","data":{"results":[{"queryName":"A","aggregations":null}]}}}`
	const emptyScalar = `{"status":"success","data":{"type":"scalar","data":{"results":[{"queryName":"A","columns":null,"data":[]}]}}}`
	tests := []struct {
		name        string
		requestType string
		response    string
		wantWarn    bool
	}{
		{"a series", "time_series", chartSeriesResponse, false},
		{"a query that matched nothing", "time_series", empty, false},
		{"a scalar result for a time-series request", "time_series", chartScalarResponse, true},
		{"a result with no results array", "time_series", `{"status":"success","data":{"type":"time_series","data":{}}}`, true},
		{"rows for a scalar request", "scalar", chartScalarResponse, false},
		{"a scalar query that matched nothing", "scalar", emptyScalar, false},
		{"a series for a scalar request", "scalar", chartSeriesResponse, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := queryRangeRecorder(t, tc.response)
			var logs bytes.Buffer
			h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
			server := newMCPTestServer()
			h.RegisterAllToolHandlers(server)

			result := callTool(testCtx(), t, server, renderChartToolName,
				`{"queryTool":"signoz_execute_builder_query","queryArguments":{"query":{"schemaVersion":"v1","start":1796575980000,"end":1796576880000,"requestType":"`+tc.requestType+`","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"traces","aggregations":[{"expression":"count()"}]}}]}}}}`)

			require.False(t, result.IsError, allTextBlocks(result))
			require.JSONEq(t, tc.response, textContent(t, result))
			require.Equal(t, tc.wantWarn, strings.Contains(logs.String(), chartEnvelopeDriftMarker), logs.String())
		})
	}
}

func TestMCPAppsSupportFromClientExtensions(t *testing.T) {
	mime := []any{mcpapps.ResourceMIMEType}
	tests := []struct {
		name       string
		extensions map[string]any
		known      bool
		want       mcpapps.Support
	}{
		{"no capabilities", nil, false, mcpapps.SupportUnknown},
		{"capabilities with no extensions", nil, true, mcpapps.SupportAbsent},
		{"another extension only", map[string]any{"io.modelcontextprotocol/events": map[string]any{}}, true, mcpapps.SupportAbsent},
		{"the extension with the view MIME type", map[string]any{mcpapps.ExtensionID: map[string]any{"mimeTypes": mime}}, true, mcpapps.SupportPresent},
		{"the extension with another MIME type", map[string]any{mcpapps.ExtensionID: map[string]any{"mimeTypes": []any{"text/uri-list"}}}, true, mcpapps.SupportAbsent},
		// A host that names the extension without listing MIME types is taken
		// at its word: telling it "no chart is shown" would be the worse mistake.
		{"the extension with no settings", map[string]any{mcpapps.ExtensionID: map[string]any{}}, true, mcpapps.SupportPresent},
		{"the extension as a non-object", map[string]any{mcpapps.ExtensionID: true}, true, mcpapps.SupportPresent},
		{"the extension with an empty MIME type list", map[string]any{mcpapps.ExtensionID: map[string]any{"mimeTypes": []any{}}}, true, mcpapps.SupportAbsent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, mcpapps.SupportFrom(tc.extensions, tc.known))
		})
	}
}
