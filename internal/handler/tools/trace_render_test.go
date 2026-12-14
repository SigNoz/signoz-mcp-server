package tools

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

const (
	renderedTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	waterfallPath   = "/api/v4/traces/" + renderedTraceID + "/waterfall"
	traceWebURL     = "https://signoz.example.com/trace/" + renderedTraceID

	// What the SigNoz trace page sends when it opens a trace with no span in its URL.
	firstLoadRequest = `{"selectedSpanId":"","uncollapsedSpans":[]}`
)

// answer is one canned upstream response.
type answer struct {
	status      int
	contentType string
	body        string
}

func jsonAnswer(body string) answer {
	return answer{http.StatusOK, "application/json", body}
}

// routerMissing is SigNoz's router's answer for a path it has no route for.
var routerMissing = answer{http.StatusNotFound, "text/plain; charset=utf-8", "404 page not found\n"}

// traceSigNoz records what signoz_render_trace asks SigNoz.
type traceSigNoz struct {
	mu sync.Mutex
	// waterfalls holds the body of each waterfall request, in order.
	waterfalls []string
}

func (s *traceSigNoz) waterfallRequests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.waterfalls...)
}

// newTraceSigNoz serves the waterfall route with each of waterfall in turn (the
// last one repeats), and a global config
// whose browser URL gives results a webUrl.
func newTraceSigNoz(t *testing.T, logger *slog.Logger, waterfall ...answer) (*mcp.Server, *traceSigNoz) {
	t.Helper()
	return newTraceSigNozLinked(t, logger, true, waterfall...)
}

// newTraceSigNozLinked is newTraceSigNoz with or without a browser URL in the global config.
func newTraceSigNozLinked(t *testing.T, logger *slog.Logger, linked bool, waterfall ...answer) (*mcp.Server, *traceSigNoz) {
	t.Helper()
	signoz := &traceSigNoz{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		reply := routerMissing
		switch {
		case r.URL.Path == "/api/v1/global/config" && linked:
			reply = jsonAnswer(`{"status":"success","data":{"external_url":"https://signoz.example.com"}}`)
		case r.URL.Path == waterfallPath && r.Method == http.MethodPost:
			signoz.mu.Lock()
			signoz.waterfalls = append(signoz.waterfalls, string(raw))
			reply = waterfall[min(len(signoz.waterfalls), len(waterfall))-1]
			signoz.mu.Unlock()
		}
		w.Header().Set("Content-Type", reply.contentType)
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(upstream.Close)
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "test-api-key", "SIGNOZ-API-KEY", nil))
	if logger != nil {
		h.logger = logger
	}
	server := newMCPTestServer()
	h.RegisterAllToolHandlers(server)
	return server, signoz
}

// span is a waterfall span as SigNoz returns it, from the generated type.
func span(id, parent, service, name string, level, subtree int, hasChildren bool, startMillis, durationNanos int) apitypes.SpantypesWaterfallSpan {
	return apitypes.SpantypesWaterfallSpan{
		SpanId:           id,
		ParentSpanId:     parent,
		TraceId:          renderedTraceID,
		Name:             name,
		Resource:         map[string]string{"service.name": service},
		KindString:       "Server",
		Level:            level,
		SubTreeNodeCount: subtree,
		HasChildren:      hasChildren,
		TimeUnix:         startMillis,
		DurationNano:     durationNanos,
		Attributes:       map[string]any{},
		Events:           []apitypes.SpantypesEvent{},
		References:       []apitypes.SpantypesOtelSpanRef{},
	}
}

// waterfallBody is a waterfall response with SigNoz's success envelope.
func waterfallBody(t *testing.T, trace apitypes.SpantypesGettableWaterfallTrace) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"status": "success", "data": trace})
	require.NoError(t, err)
	return string(body)
}

// A whole trace: SigNoz's span limit is above its two spans, so it returns all of them.
func wholeTrace(t *testing.T) string {
	return waterfallBody(t, apitypes.SpantypesGettableWaterfallTrace{
		StartTimestampMillis: ptr(1797242400000),
		EndTimestampMillis:   ptr(1797242400090),
		RootServiceName:      ptr("orders-svc"),
		TotalSpansCount:      ptr(2),
		TotalErrorSpansCount: ptr(0),
		HasMissingSpans:      ptr(false),
		HasMore:              ptr(false),
		Spans: &[]apitypes.SpantypesWaterfallSpan{
			span("a1", "", "orders-svc", "GET /orders", 0, 2, true, 1797242400000, 90000000),
			span("b2", "a1", "orders-svc", "SELECT orders", 1, 1, false, 1797242400050, 12000000),
		},
	})
}

// block0 is the first block of a result as JSON, without the notes appendNotes
// copies into it (each test checks its notes by themselves).
func block0(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	var got map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &got))
	delete(got, "notes")
	return got
}

// requireResultIs checks that block 0 is SigNoz's body with the trace's webUrl added.
func requireResultIs(t *testing.T, upstream string, result *mcp.CallToolResult) {
	t.Helper()
	got := block0(t, result)
	data, ok := got["data"].(map[string]any)
	require.True(t, ok, "the result has no data object: %s", textContent(t, result))
	require.Equal(t, traceWebURL, data["webUrl"], "the result does not link the trace in SigNoz")
	delete(data, "webUrl")
	requireJSONEqual(t, upstream, got)
}

// A trace under SigNoz's span limit comes back whole from one request, the one
// the SigNoz trace page sends: no span selected and none opened.
func TestRenderTrace_ReadsAWholeTraceAsTheSigNozTracePageDoes(t *testing.T) {
	trace := wholeTrace(t)
	server, signoz := newTraceSigNoz(t, nil, jsonAnswer(trace))

	result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","searchContext":"show me this trace"}`)

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, []string{firstLoadRequest}, signoz.waterfallRequests())
	requireResultIs(t, trace, result)
	require.NotContains(t, allTextBlocks(result), "note:", "a whole trace needs no note")
	require.Empty(t, structuredNotes(t, result))
}

// SigNoz lists a parent it has no record of as a placeholder span named
// "Missing Span"; the result says so, so a model does not report it as an operation.
func TestRenderTrace_SaysWhatAMissingSpanIs(t *testing.T) {
	placeholder := span("gone", "", "", "Missing Span", 0, 2, true, 1797242400010, 30000000)
	placeholder.Resource = map[string]string{}
	placeholder.KindString = ""
	trace := waterfallBody(t, apitypes.SpantypesGettableWaterfallTrace{
		TotalSpansCount: ptr(2),
		HasMissingSpans: ptr(true),
		HasMore:         ptr(false),
		Spans: &[]apitypes.SpantypesWaterfallSpan{
			span("a1", "", "orders-svc", "GET /orders", 0, 1, false, 1797242400000, 90000000),
			placeholder,
			span("b2", "gone", "orders-svc", "SELECT orders", 1, 1, false, 1797242400010, 30000000),
		},
	})
	server, _ := newTraceSigNoz(t, nil, jsonAnswer(trace))

	result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

	require.False(t, result.IsError, allTextBlocks(result))
	requireResultIs(t, trace, result)
	require.Equal(t, traceMissingSpansNote, resultNotes(t, result))
	require.Equal(t, []string{traceMissingSpansNote}, structuredNotes(t, result))
}

// Over SigNoz's span limit, the request the trace page opens with returns only
// the top-level spans, closed. The tool then asks as the page does when a
// reader opens the root, and says the result is a window, with SigNoz's counts.
func TestRenderTrace_OpensTheRootOfALargeTrace(t *testing.T) {
	roots := waterfallBody(t, apitypes.SpantypesGettableWaterfallTrace{
		TotalSpansCount: ptr(50000),
		HasMore:         ptr(true),
		Spans: &[]apitypes.SpantypesWaterfallSpan{
			span("a1", "", "orders-svc", "GET /orders", 0, 50000, true, 1797242400000, 90000000),
		},
	})
	// SigNoz's stand-in for a parent it has no record of is not one of the trace's spans.
	standIn := span("gone", "", "", "Missing Span", 0, 2, true, 1797242400070, 5000000)
	standIn.Resource = map[string]string{}
	standIn.KindString = ""
	window := waterfallBody(t, apitypes.SpantypesGettableWaterfallTrace{
		TotalSpansCount:  ptr(50000),
		HasMore:          ptr(true),
		HasMissingSpans:  ptr(true),
		UncollapsedSpans: &[]string{"a1", "gone"},
		Spans: &[]apitypes.SpantypesWaterfallSpan{
			span("a1", "", "orders-svc", "GET /orders", 0, 49998, true, 1797242400000, 90000000),
			span("b2", "a1", "orders-svc", "SELECT orders", 1, 1, false, 1797242400050, 12000000),
			span("c3", "a1", "billing-svc", "POST /charge", 1, 49996, true, 1797242400060, 20000000),
			standIn,
			span("d4", "gone", "orders-svc", "publish", 1, 1, false, 1797242400070, 5000000),
		},
	})

	t.Run("a window of top-level spans only", func(t *testing.T) {
		server, signoz := newTraceSigNoz(t, nil, jsonAnswer(roots), jsonAnswer(window))

		result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

		require.False(t, result.IsError, allTextBlocks(result))
		require.Equal(t, []string{firstLoadRequest, `{"selectedSpanId":"a1","uncollapsedSpans":["a1"]}`}, signoz.waterfallRequests())
		requireResultIs(t, window, result)
		const want = "note: this result is a window of a larger trace: SigNoz returned 4 of its 50000 spans, from the root down in tree order. A span with has_children true and no spans listed under it has its children left out. totalSpansCount and totalErrorSpansCount count the whole trace. " +
			"To read spans the window leaves out, call signoz_search_traces with filter trace_id = '4bf92f3577b34da6a3ce929d0e0e4736' and start and end set to startTimestampMillis and endTimestampMillis. webUrl opens the whole trace in SigNoz."
		require.Contains(t, allTextBlocks(result), want)
		require.Contains(t, structuredNotes(t, result), want, "a client that reads only structured content is not told the result is a window")
	})

	// A span as SigNoz writes it for an LLM call: decoded gen_ai messages, a scope, mixed
	// attributes, and a field the tool does not read in a type the spec does not give it.
	// None of it may stop the tool reading the tree.
	t.Run("top-level spans with fields the tool does not read", func(t *testing.T) {
		const llmRoots = `{"status":"success","data":{"totalSpansCount":50000,"hasMore":true,"uncollapsedSpans":null,"spans":[` +
			`{"span_id":"a1","parent_span_id":"","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","name":"chat gpt-5","kind_string":"Client","level":0,"has_children":true,"sub_tree_node_count":50000,` +
			`"time_unix":1797242400000,"duration_nano":90000000,"has_error":false,"flags":"0x1","resource":{"service.name":"agent-svc"},"scope":{"name":"openai","version":"2.1.0","attributes":{"sampled":true}},` +
			`"attributes":{"gen_ai.usage.input_tokens":9007199254740993,"gen_ai.request.model":"gpt-5","retry":{"count":2}},"events":[],"references":[],` +
			`"formattedInput":[{"role":"user","parts":[{"type":"text","content":"refund order 42"}]}],` +
			`"formattedOutput":[{"role":"assistant","parts":[{"type":"tool_call","id":"call_1","name":"refund","arguments":{"order":42}}],"finish_reason":"tool_calls"}],"formatterWarnings":["unknown part"]}]}}`
		server, signoz := newTraceSigNoz(t, nil, jsonAnswer(llmRoots), jsonAnswer(window))

		result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

		require.False(t, result.IsError, allTextBlocks(result))
		require.Equal(t, []string{firstLoadRequest, `{"selectedSpanId":"a1","uncollapsedSpans":["a1"]}`}, signoz.waterfallRequests())
		requireResultIs(t, window, result)
	})

	// With no browser URL there is no webUrl, and the note does not name one.
	t.Run("a window with no browser link", func(t *testing.T) {
		server, _ := newTraceSigNozLinked(t, nil, false, jsonAnswer(window))

		result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

		require.False(t, result.IsError, allTextBlocks(result))
		requireJSONEqual(t, window, block0(t, result))
		require.Contains(t, resultNotes(t, result), "startTimestampMillis and endTimestampMillis.")
		require.NotContains(t, resultNotes(t, result), "webUrl")
	})

	t.Run("a window that already shows a span's children", func(t *testing.T) {
		server, signoz := newTraceSigNoz(t, nil, jsonAnswer(window))

		result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

		require.False(t, result.IsError, allTextBlocks(result))
		require.Equal(t, []string{firstLoadRequest}, signoz.waterfallRequests(), "a window with an opened span was read again")
		requireResultIs(t, window, result)
		require.Contains(t, allTextBlocks(result), "SigNoz returned 4 of its 50000 spans")
	})
}

// A call that names no trace is rejected before SigNoz is asked. SigNoz's own
// errors on the waterfall route keep their codes: an unknown trace is NOT_FOUND, and a refused key is
// UNAUTHORIZED or PERMISSION_DENIED, so a client re-authenticates or reports it.
func TestRenderTrace_RejectsAMissingTraceIDAndKeepsSigNozErrors(t *testing.T) {
	t.Run("no trace ID", func(t *testing.T) {
		server, signoz := newTraceSigNoz(t, nil, jsonAnswer(wholeTrace(t)))

		result := callTool(testCtx(), t, server, renderTraceToolName, `{"searchContext":"show me the trace"}`)

		require.True(t, result.IsError)
		require.Equal(t, CodeValidationFailed, resultCode(t, result))
		require.Contains(t, textContent(t, result), "traceId")
		require.Empty(t, signoz.waterfallRequests(), "a call with no trace ID reached SigNoz")
	})

	for _, tc := range []struct {
		name     string
		reply    answer
		wantCode string
		wantText string
	}{
		{"a trace SigNoz does not know", answer{http.StatusNotFound, "application/json", `{"status":"error","error":{"code":"not_found","message":"trace not found"}}`}, CodeNotFound, "trace not found"},
		{"SigNoz refuses the API key", answer{http.StatusForbidden, "application/json", `{"status":"error","error":{"code":"forbidden","message":"this key cannot read traces"}}`}, CodePermissionDenied, "this key cannot read traces"},
		{"SigNoz does not know the API key", answer{http.StatusUnauthorized, "application/json", `{"status":"error","error":{"code":"unauthenticated","message":"invalid api key"}}`}, CodeUnauthorized, "invalid api key"},
		{"a proxy in front of SigNoz refuses the request", answer{http.StatusForbidden, "text/html", "<html><body>Forbidden</body></html>"}, CodePermissionDenied, "permission denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, signoz := newTraceSigNoz(t, nil, tc.reply)

			result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

			require.True(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.wantCode, resultCode(t, result))
			require.Contains(t, textContent(t, result), tc.wantText)
			require.Len(t, signoz.waterfallRequests(), 1)
		})
	}
}

// As with the chart tools, a client that declared its capabilities without
// MCP Apps is told no waterfall is shown; any other client gets the plain result.
// The note is in the text blocks and in structured content, because some
// clients read only one of the two.
func TestRenderTrace_SaysWhenTheClientShowsNoWaterfall(t *testing.T) {
	{
		for _, tc := range []struct {
			name     string
			support  mcpapps.Support
			wantNote bool
		}{
			{"capabilities without MCP Apps", mcpapps.SupportAbsent, true},
			{"no capabilities on the request", mcpapps.SupportUnknown, false},
			{"MCP Apps declared", mcpapps.SupportPresent, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				server, _ := newTraceSigNoz(t, nil, jsonAnswer(wholeTrace(t)))

				// The registered tool, as the server's middleware hands it what the client declared.
				result := callTool(mcpapps.WithSupport(testCtx(), tc.support), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

				require.False(t, result.IsError, allTextBlocks(result))
				if tc.wantNote {
					require.Contains(t, allTextBlocks(result), traceNotShownNote)
					require.Contains(t, structuredNotes(t, result), traceNotShownNote, "a client that reads only structured content is not told no waterfall is shown")
				} else {
					require.NotContains(t, allTextBlocks(result), "MCP Apps")
					require.NotContains(t, structuredNotes(t, result), traceNotShownNote)
				}
				// The spans stay in the first block either way, for the view and for parsers.
				var got struct {
					Data map[string]json.RawMessage `json:"data"`
				}
				require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &got))
				require.NotEmpty(t, got.Data)
			})
		}
	}
}

// The waterfall runs in the user's browser and cannot report a result it
// could not read, so the server logs one; the result still goes out unchanged.
func TestRenderTrace_WarnsWhenSigNozReturnsAnotherShape(t *testing.T) {
	type shape struct {
		name     string
		response string
		wantWarn bool
	}
	t.Run("waterfall", func(t *testing.T) {
		for _, tc := range []shape{
			{"a whole trace", wholeTrace(t), false},
			{"spans under another key", `{"status":"success","data":{"totalSpansCount":2,"hasMore":false,"items":[]}}`, true},
			{"no spans", `{"status":"success","data":{"totalSpansCount":2,"hasMore":false,"spans":null}}`, true},
			{"a span without its id", `{"status":"success","data":{"totalSpansCount":1,"hasMore":false,"spans":[{"name":"GET /orders","level":0,"references":[]}]}}`, true},
			{"no total", `{"status":"success","data":{"hasMore":false,"spans":[{"span_id":"a1","level":0,"references":[]}]}}`, true},
			{"no data", `{"status":"success"}`, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var logs bytes.Buffer
				server, _ := newTraceSigNoz(t, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})), jsonAnswer(tc.response))

				result := callTool(testCtx(), t, server, renderTraceToolName, `{"traceId":"4bf92f3577b34da6a3ce929d0e0e4736"}`)

				require.False(t, result.IsError, allTextBlocks(result))
				// The link goes in data, or at the top when there is no data object.
				got := block0(t, result)
				delete(got, "webUrl")
				if data, ok := got["data"].(map[string]any); ok {
					delete(data, "webUrl")
				}
				requireJSONEqual(t, tc.response, got)
				require.Equal(t, tc.wantWarn, strings.Contains(logs.String(), traceWaterfallDriftMarker), logs.String())
			})
		}
	})
}
