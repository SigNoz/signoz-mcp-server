package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// renderTraceServer registers the whole catalog over a SigNoz that answers the
// trace detail routes as routes says (see traceUpstream), and records each request.
func renderTraceServer(t *testing.T, routes map[string]traceRoute) (*mcp.Server, *[]string, *bytes.Buffer) {
	t.Helper()
	h, requests := traceUpstream(t, routes)
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	server := newMCPTestServer()
	h.RegisterAllToolHandlers(server)
	return server, requests, &logs
}

// renderTrace calls the registered tool, for a tenant whose SigNoz is at
// signoz.example.com, so results carry a webUrl.
func renderTrace(t *testing.T, ctx context.Context, server *mcp.Server, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	result := callTool(util.SetSigNozURL(ctx, "https://signoz.example.com"), t, server, renderTraceToolName, string(raw))
	if result.IsError {
		return result, nil
	}
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	return result, payload
}

// fixtureData is the data object of a recorded trace route response.
func fixtureData(t *testing.T, name string) map[string]any {
	t.Helper()
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(traceFixture(t, name).body), &envelope))
	return envelope.Data
}

func spanIDs(items any) []string {
	var ids []string
	for _, item := range items.([]any) {
		ids = append(ids, item.(map[string]any)["span"].(map[string]any)["span_id"].(string))
	}
	return ids
}

// listItem is a span list item as SigNoz lists it: the span with service.name
// only, and its place in the tree.
func listItem(id, parent string, level, subtree int, name string) map[string]any {
	return map[string]any{
		"span": map[string]any{
			"span_id": id, "trace_id": testTraceID, "parent_span_id": parent, "name": name, "kind_string": "Internal",
			"time_unix": 1795684155621, "duration_nano": 1000000, "has_error": false, "status_code_string": "Unset",
			"status_message": "", "response_status_code": "", "resource": map[string]any{"service.name": "documents-api"},
			"attributes": map[string]any{}, "events": []any{}, "references": []any{},
		},
		"treeStats": map[string]any{"level": level, "childCount": 1, "subtreeSpanCount": subtree, "ownTimeNano": 0, "errorAncestorCount": 0},
	}
}

// With traceId alone, the trace is drawn from its root: SigNoz's summary and
// the first page of its span list, in tree order, with the trace's span count.
// The rest is one signoz_get_trace_details call away, with a cursor that tool takes.
func TestRenderTrace_DrawsATraceFromItsRootInTreeOrder(t *testing.T) {
	server, requests, logs := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   traceFixture(t, "spans.json"),
	})

	// A traceparent header is read as the trace it names, as signoz_get_trace_details reads it.
	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": "00-" + testTraceID + "-00f067aa0ba902b7-01", "searchContext": "show me this trace"})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/spans?limit=100"}, *requests)
	requireJSONEqual(t, mustJSON(t, fixtureData(t, "summary.json")), payload["summary"])
	requireJSONEqual(t, mustJSON(t, fixtureData(t, "spans.json")["items"]), payload["items"])
	require.EqualValues(t, 10, payload["total"])
	require.Equal(t, "https://signoz.example.com/trace/"+testTraceID, payload["webUrl"])
	const holds = "items holds 3 of the trace's 10 spans, in tree order from the root; the rest are not loaded."
	require.Contains(t, allTextBlocks(result), holds)
	require.Contains(t, structuredNotes(t, result), holds+" pagination.nextCall lists the spans that follow. To draw the spans below one span, call signoz_render_trace with its spanId.")
	require.Empty(t, logs.String(), "a result the view reads logged a warning")

	// The next call is signoz_get_trace_details, and that tool takes it as its own next page.
	next := payload["pagination"].(map[string]any)["nextCall"].(map[string]any)
	require.Equal(t, "signoz_get_trace_details", next["tool"])
	*requests = nil
	listed := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, next["arguments"]))
	require.False(t, listed.IsError, allTextBlocks(listed))
	require.Equal(t, []string{testTraceBase + "/spans?offset=3"}, *requests)
}

// A trace that fits whole says so, and says nothing follows.
func TestRenderTrace_SaysWhenItHoldsTheWholeTrace(t *testing.T) {
	whole := traceJSON(map[string]any{"total": 2, "items": []any{listItem("a1", "", 0, 1, "GET /orders"), listItem("b2", "a1", 1, 0, "SELECT orders")}})
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   whole,
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
	require.Contains(t, structuredNotes(t, result), "items holds all 2 spans of the trace, in tree order from the root.")
}

// With spanId, the waterfall opens on that span: its parents from the root
// down, the span whole with its attributes and events, and the spans below it.
func TestRenderTrace_CentersOnASpan(t *testing.T) {
	spans := testTraceBase + "/spans/" + testSpanID
	// SigNoz lists the parent first.
	ancestors := traceJSON(map[string]any{"total": 2, "items": []any{listItem("03ad10a0d89b4150", "9720b2d6d4ac4b5c", 1, 8, "ArchiveService.archive"), listItem("9720b2d6d4ac4b5c", "", 0, 9, "POST /api/documents/{id}/archive")}})
	below := traceJSON(map[string]any{"total": 1, "items": []any{listItem("c3", testSpanID, 3, 0, "retry lock")}})
	server, requests, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceFixture(t, "span.json"),
		spans + "/ancestors":       ancestors,
		spans + "/descendants":     below,
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, []string{testTraceBase + "/summary?", spans + "?", spans + "/ancestors?limit=1000", spans + "/descendants?limit=100"}, *requests)
	require.Equal(t, testSpanID, payload["spanId"])
	require.Equal(t, []string{"9720b2d6d4ac4b5c", "03ad10a0d89b4150"}, spanIDs(payload["ancestors"]), "parents are listed from the root down")
	requireJSONEqual(t, mustJSON(t, fixtureData(t, "span.json")), payload["span"])
	require.Equal(t, []string{"c3"}, spanIDs(payload["items"]))
	require.EqualValues(t, 1, payload["total"])
	require.Contains(t, structuredNotes(t, result), "span holds span 97adbaac06644874 with its attributes and events, ancestors its parents from the root down, and items 1 of the 1 spans below it, in tree order. Spans beside this path are not loaded; the trace has 10 spans.")
}

// A span the trace does not have is the caller's mistake, named by field. The
// trace itself is checked first, so an unknown trace is still NOT_FOUND.
func TestRenderTrace_RejectsASpanTheTraceDoesNotHave(t *testing.T) {
	server, requests, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary":                traceFixture(t, "summary.json"),
		testTraceBase + "/spans/0000000000000000": {http.StatusNotFound, `{"status":"error","error":{"code":"trace_span_not_found","message":"span 0000000000000000 not found in trace d9e8e861f9e84ab9b736603684800956"}}`},
	})

	result, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": "0000000000000000"})

	require.True(t, result.IsError)
	require.Equal(t, CodeValidationFailed, resultCode(t, result))
	require.Contains(t, textContent(t, result), `"spanId" "0000000000000000" is not a span of trace `+testTraceID)
	require.Len(t, *requests, 2, "the lists around a span that does not exist were read")
}

// SigNoz's errors reach the agent as they do from signoz_get_trace_details:
// the same code for an unknown trace, a refused or unknown key, and a SigNoz
// without the trace routes, so a client re-authenticates or reports it alike.
func TestRenderTrace_ReportsSigNozErrorsAsTheDetailsToolDoes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply traceRoute
	}{
		{"a trace SigNoz does not know", traceFixture(t, "not_found.json")},
		{"SigNoz refuses the key", traceRoute{http.StatusForbidden, `{"status":"error","error":{"code":"forbidden","message":"this key cannot read traces"}}`}},
		{"SigNoz does not know the key", traceRoute{http.StatusUnauthorized, `{"status":"error","error":{"code":"unauthenticated","message":"invalid api key"}}`}},
		{"a SigNoz whose router has no such route", traceRoute{http.StatusNotFound, "404 page not found\n"}},
		{"a SigNoz that serves its web app for the route", traceRoute{http.StatusOK, "<!doctype html><html><body></body></html>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "a trace SigNoz does not know" {
				tc.reply.status = http.StatusNotFound
			}
			server, requests, _ := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": tc.reply})

			drawn, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
			read := callTool(testCtx(), t, server, "signoz_get_trace_details", `{"traceId":"`+testTraceID+`"}`)

			require.True(t, drawn.IsError, allTextBlocks(drawn))
			require.True(t, read.IsError, allTextBlocks(read))
			require.Equal(t, resultCode(t, read), resultCode(t, drawn))
			require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/summary?"}, *requests, "the render call read more than the summary")
		})
	}
}

// A result stays within signoz_get_trace_details' size budget, notes included,
// and says how many spans it holds and where the rest are.
func TestRenderTrace_StaysWithinTheSizeBudget(t *testing.T) {
	long := strings.Repeat("checkout ", 60)
	var many, chain []any
	for i := range 100 {
		many = append(many, listItem(fmt.Sprintf("s%03d", i), "s000", min(i, 1), 0, long+fmt.Sprint(i)))
	}
	for i := range 300 {
		chain = append(chain, listItem(fmt.Sprintf("p%03d", i), fmt.Sprintf("p%03d", i+1), 299-i, 300+i, long))
	}
	big := fixtureData(t, "span.json")
	big["attributes"].(map[string]any)["gen_ai.input.messages"] = strings.Repeat("ünïcode \"quoted\" ", 4000)
	spans := testTraceBase + "/spans/" + testSpanID
	server, requests, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   traceJSON(map[string]any{"total": 5000, "items": many}),
		spans:                      traceJSON(big),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 300, "items": chain}),
		spans + "/descendants":     traceJSON(map[string]any{"total": 5000, "items": many}),
	})
	// A client without MCP Apps adds a note; the budget holds with it.
	ctx := mcpapps.WithSupport(testCtx(), mcpapps.SupportAbsent)

	result, payload := renderTrace(t, ctx, server, map[string]any{"traceId": testTraceID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	shown := len(payload["items"].([]any))
	require.Less(t, shown, 100)
	require.Contains(t, structuredNotes(t, result), traceNotShownNote)
	require.Contains(t, allTextBlocks(result), fmt.Sprintf("items holds %d of the trace's 5000 spans", shown))
	// The next call starts right after the last span shown.
	*requests = nil
	next := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, payload["pagination"].(map[string]any)["nextCall"].(map[string]any)["arguments"]))
	require.False(t, next.IsError, allTextBlocks(next))
	require.Equal(t, []string{fmt.Sprintf("%s/spans?offset=%d", testTraceBase, shown)}, *requests)

	result, payload = renderTrace(t, ctx, server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	parents := payload["ancestors"].([]any)
	require.Less(t, len(parents), 300)
	require.Equal(t, "p000", spanIDs(payload["ancestors"])[len(parents)-1], "the parent nearest the span was not kept")
	require.Contains(t, allTextBlocks(result), fmt.Sprintf("ancestors holds the nearest %d of its 300 parents; the ones above them are not loaded.", len(parents)))
	require.Contains(t, allTextBlocks(result), "span is shortened to fit; signoz_get_trace_details with traceId and spanId returns it whole.")
	require.NotEmpty(t, payload["items"], "the spans below the span got no room")
	require.Contains(t, payload["pagination"].(map[string]any)["nextCall"].(map[string]any)["arguments"], "spanId")
}

// As with the chart tools, a client that declared its capabilities without
// MCP Apps is told no waterfall is shown; any other client gets the plain result.
// The note is in the text blocks and in structured content, because some
// clients read only one of the two.
func TestRenderTrace_SaysWhenTheClientShowsNoWaterfall(t *testing.T) {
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
			server, _, _ := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary": traceFixture(t, "summary.json"),
				testTraceBase + "/spans":   traceFixture(t, "spans.json"),
			})

			result, payload := renderTrace(t, mcpapps.WithSupport(testCtx(), tc.support), server, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			if tc.wantNote {
				require.Contains(t, allTextBlocks(result), traceNotShownNote)
				require.Contains(t, structuredNotes(t, result), traceNotShownNote, "a client that reads only structured content is not told no waterfall is shown")
			} else {
				require.NotContains(t, allTextBlocks(result), "MCP Apps")
			}
			require.Len(t, payload["items"], 3, "the spans are in the result either way")
		})
	}
}

// SigNoz lists a span whose parent it has no record of at the top of its tree;
// the result says how to read such a span.
func TestRenderTrace_SaysWhatASpanWithAMissingParentIs(t *testing.T) {
	summary := fixtureData(t, "summary.json")
	summary["hasMissingSpans"] = true
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceJSON(summary),
		testTraceBase + "/spans":   traceFixture(t, "spans.json"),
	})

	result, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.Contains(t, structuredNotes(t, result), "Some spans name a parent SigNoz has no record of: each is listed at treeStats.level 0 with that parent_span_id.")
}

// The view runs in the user's browser and cannot report a result it could not
// read, so the server logs one; the result still goes out.
func TestRenderTrace_WarnsWhenTheViewCannotReadTheResult(t *testing.T) {
	noBounds := fixtureData(t, "summary.json")
	delete(noBounds, "endTimestampMillis")
	unplaced := listItem("a1", "", 0, 0, "GET /orders")
	delete(unplaced["treeStats"].(map[string]any), "level")
	for _, tc := range []struct {
		name     string
		summary  traceRoute
		spans    traceRoute
		wantWarn bool
	}{
		{"recorded responses", traceFixture(t, "summary.json"), traceFixture(t, "spans.json"), false},
		{"a summary without the trace's end", traceJSON(noBounds), traceFixture(t, "spans.json"), true},
		{"a span without its level", traceFixture(t, "summary.json"), traceJSON(map[string]any{"total": 1, "items": []any{unplaced}}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, logs := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": tc.summary, testTraceBase + "/spans": tc.spans})

			result, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.wantWarn, strings.Contains(logs.String(), traceRenderDriftMarker), logs.String())
		})
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}
