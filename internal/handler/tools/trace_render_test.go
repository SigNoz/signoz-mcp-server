package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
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
		testTraceBase + "/summary":    traceFixture(t, "summary.json"),
		testTraceBase + "/spans":      traceFixture(t, "spans.json"),
		testTraceBase + "/highlights": traceFixture(t, "highlights.json"),
	})

	// A traceparent header is read as the trace it names, as signoz_get_trace_details reads it.
	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": "00-" + testTraceID + "-00f067aa0ba902b7-01", "searchContext": "show me this trace"})

	require.False(t, result.IsError, allTextBlocks(result))
	// The spans do not all fit, so SigNoz's highlights of the whole trace are read once, after the spans.
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/spans?limit=200", testTraceBase + "/highlights?limit=3&views=error_origins&views=unmarked_failures&views=time_spent"}, *requests)
	requireJSONEqual(t, mustJSON(t, fixtureData(t, "summary.json")), payload["summary"])
	require.Equal(t, testTraceID, payload["traceId"])
	require.EqualValues(t, 10, payload["traceSpanCount"], "the whole trace's span count")
	require.NotContains(t, payload, "total")
	// Every listed span is compact: what the waterfall draws of it, and nothing else.
	require.Equal(t, []string{"9720b2d6d4ac4b5c", "03ad10a0d89b4150", "9ddcfc2c88864c10"}, spanIDs(payload["items"]))
	requireJSONEqual(t, `{"span":{"span_id":"9720b2d6d4ac4b5c","parent_span_id":"","name":"POST /api/documents/{id}/archive","service.name":"documents-api","kind_string":"Server","time_unix":1795684155621,"duration_nano":412000000,"has_error":true,"status_code_string":"Error","status_message":"archive failed: storage lock conflict"},"treeStats":{"level":0,"childCount":1,"subtreeSpanCount":9,"ownTimeNano":10000000,"errorAncestorCount":0}}`, payload["items"].([]any)[0])
	require.Contains(t, structuredNotes(t, result), "Each span in items is compact: its ids, service.name, name, kind, start, duration, status, and treeStats, with no attributes or events; signoz_get_trace_details with traceId and its spanId returns one whole. A span whose treeStats.subtreeSpanCount is more than the spans listed under it has spans below it that are not loaded.")
	require.Equal(t, "https://signoz.example.com/trace/"+testTraceID, payload["webUrl"])
	const holds = "items holds 3 of the trace's 10 spans, in tree order from the root; the rest are not loaded."
	require.Contains(t, allTextBlocks(result), holds)
	require.Contains(t, structuredNotes(t, result), holds+" pagination.nextCall lists the spans that follow. To draw the spans below one span, call signoz_render_trace with its spanId.")
	require.Empty(t, logs.String(), "a result the view reads logged a warning")

	// highlights holds the views SigNoz recorded, each span compact as in items, with SigNoz's totals.
	highlights := payload["highlights"].(map[string]any)
	require.ElementsMatch(t, []string{"errorOrigins", "unmarkedFailures", "timeSpent"}, slices.Collect(maps.Keys(highlights)))
	requireJSONEqual(t, `{"total":1,"items":[{"span":{"span_id":"03ad10a0d89b4150","parent_span_id":"9720b2d6d4ac4b5c","name":"ArchiveService.archive","service.name":"documents-api","kind_string":"Internal","time_unix":1795684155625,"duration_nano":402000000,"has_error":true,"status_code_string":"Error","status_message":"archive failed: storage lock conflict"},"treeStats":{"level":1,"childCount":5,"subtreeSpanCount":8,"ownTimeNano":189000000,"errorAncestorCount":1}}]}`, highlights["errorOrigins"])
	unmarked := highlights["unmarkedFailures"].(map[string]any)
	require.EqualValues(t, 4, unmarked["total"])
	require.Equal(t, []string{"5f3f6fe2b48a4a5d", "30199f4817114f68"}, spanIDs(unmarked["items"]))
	require.Equal(t, "http_4xx", unmarked["items"].([]any)[0].(map[string]any)["unmarkedFailureKind"])
	require.Equal(t, []string{"03ad10a0d89b4150", "1640a75d0d5544a7"}, spanIDs(highlights["timeSpent"].(map[string]any)["items"]))
	require.Contains(t, structuredNotes(t, result), `highlights holds where to look in the whole trace, also among the spans items leaves out. errorOrigins (1 of 1): error spans with no failing direct child, where an error starts, in start order. unmarkedFailures (2 of 4): spans not marked as errors that SigNoz found failing, in start order; unmarkedFailureKind says how. timeSpent (2 of 10): groups of same-name sibling spans, most summed own time first, each shown by its longest span; treeStats.sameNameSiblings gives the group's spanCount and ownTimeNano, and a span without it is a group of one with its own treeStats.ownTimeNano. Each list keeps SigNoz's order and total, and each span is compact, as in items. For more of a list, call signoz_get_trace_details with traceId, scope "all", and its view: "error_origins", "unmarked_failures", or "time_spent". To draw the spans around a highlighted span, call signoz_render_trace with its spanId.`)

	// The next call is signoz_get_trace_details, and that tool takes it as its own next page.
	next := payload["pagination"].(map[string]any)["nextCall"].(map[string]any)
	require.Equal(t, "signoz_get_trace_details", next["tool"])
	*requests = nil
	listed := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, next["arguments"]))
	require.False(t, listed.IsError, allTextBlocks(listed))
	require.Equal(t, []string{testTraceBase + "/spans?offset=3"}, *requests)

	// More of a highlighted list, as the note names it: the details tool's list of that view.
	*requests = nil
	more := callTool(testCtx(), t, server, "signoz_get_trace_details", `{"traceId":"`+testTraceID+`","scope":"all","view":"error_origins"}`)
	require.False(t, more.IsError, allTextBlocks(more))
	require.Equal(t, []string{testTraceBase + "/spans?view=error_origins"}, *requests)
}

// A trace that fits whole says so, and says nothing follows.
func TestRenderTrace_SaysWhenItHoldsTheWholeTrace(t *testing.T) {
	whole := traceJSON(map[string]any{"total": 2, "items": []any{listItem("a1", "", 0, 1, "GET /orders"), listItem("b2", "a1", 1, 0, "SELECT orders")}})
	server, requests, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   whole,
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
	require.Contains(t, structuredNotes(t, result), "items holds all 2 spans of the trace, in tree order from the root.")
	// Every span is drawn, so no highlights are asked for.
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/spans?limit=200"}, *requests)
	require.NotContains(t, payload, "highlights")

	// So is a trace near the size limit: the room set aside for a partial trace's notes does not cost a whole one its last spans.
	var many []any
	for i := range 95 {
		many = append(many, listItem(fmt.Sprintf("s%03d", i), "s000", min(i, 1), 0, fmt.Sprintf("operation %03d", i)))
	}
	server, requests, _ = renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   traceJSON(map[string]any{"total": 95, "items": many}),
	})
	result, payload = renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	require.Len(t, payload["items"], 95)
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/spans?limit=200"}, *requests)
	require.NotContains(t, payload, "highlights")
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
	// Centered on a span, the drawing reads no highlights.
	require.Equal(t, []string{testTraceBase + "/summary?", spans + "?", spans + "/ancestors?limit=1000", spans + "/descendants?limit=200"}, *requests)
	require.NotContains(t, payload, "highlights")
	require.Equal(t, testSpanID, payload["spanId"])
	require.Equal(t, []string{"9720b2d6d4ac4b5c", "03ad10a0d89b4150"}, spanIDs(payload["ancestors"]), "parents are listed from the root down")
	requireJSONEqual(t, mustJSON(t, fixtureData(t, "span.json")), payload["span"])
	require.Equal(t, map[string]any{"hasMore": false}, payload["spanPagination"], "the span is whole")
	require.Equal(t, []string{"c3"}, spanIDs(payload["items"]))
	// The whole trace's count and the counts around the span are separate fields.
	require.EqualValues(t, 10, payload["traceSpanCount"])
	require.EqualValues(t, 2, payload["ancestorCount"])
	require.EqualValues(t, 1, payload["descendantCount"])
	require.Equal(t, map[string]any{"hasMore": false}, payload["ancestorPagination"])
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
	require.Contains(t, structuredNotes(t, result), "span holds span 97adbaac06644874, ancestors its parents from the root down, and items 1 of the 1 spans below it, in tree order. Spans beside this path are not loaded; the trace has 10 spans.")
}

// A span the trace does not have is the caller's mistake, named by field. The
// trace itself is checked first, so an unknown trace is still NOT_FOUND.
// SigNoz says so with its span-not-found code; any other 404 on a span route,
// such as a router's plain one, is SigNoz's answer as signoz_get_trace_details gives it.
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

	spans := testTraceBase + "/spans/" + testSpanID
	routerMissing := traceRoute{http.StatusNotFound, "404 page not found\n"}
	empty := traceJSON(map[string]any{"total": 0, "items": []any{}})
	for _, route := range []string{spans, spans + "/ancestors", spans + "/descendants"} {
		t.Run("a router's 404 on "+strings.TrimPrefix(route, testTraceBase), func(t *testing.T) {
			routes := map[string]traceRoute{testTraceBase + "/summary": traceFixture(t, "summary.json"), spans: traceFixture(t, "span.json"), spans + "/ancestors": empty, spans + "/descendants": empty}
			routes[route] = routerMissing
			server, _, _ := renderTraceServer(t, routes)

			drawn, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

			require.True(t, drawn.IsError, allTextBlocks(drawn))
			require.Equal(t, CodeNotFound, resultCode(t, drawn), allTextBlocks(drawn))
			require.NotContains(t, textContent(t, drawn), `"spanId"`, "a missing route is not the caller's span ID")
		})
	}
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
	require.Contains(t, allTextBlocks(result), fmt.Sprintf("ancestors holds the nearest %d of its 300 parents; ancestorPagination.nextCall lists the ones above them.", len(parents)))
	require.Contains(t, allTextBlocks(result), "span is cut to fit: 1 of its values is cut short. spanPagination.nextCall, signoz_get_trace_details with traceId and spanId, returns its JSON in parts:")
	require.NotEmpty(t, payload["items"], "the spans below the span got no room")
	require.Contains(t, payload["pagination"].(map[string]any)["nextCall"].(map[string]any)["arguments"], "spanId")
}

// A span's details give up entries to fit the result, never what the
// waterfall draws of it. The result says what it left out, and names the
// signoz_get_trace_details call that returns the span whole: in one result,
// or for a span too long for that, as its JSON in parts from the first.
func TestRenderTrace_KeepsWhatTheWaterfallDrawsOfALargeFocusedSpan(t *testing.T) {
	linked := fixtureData(t, "span.json")
	var links []any
	for i := range 128 {
		links = append(links, map[string]any{"traceId": testTraceID, "spanId": fmt.Sprintf("%016x", i), "refType": "FOLLOWS_FROM"})
	}
	linked["references"] = links
	// 124 attributes and 12 events, too long even for signoz_get_trace_details to return in one result.
	heavy := fixtureData(t, "span.json")
	attributes := heavy["attributes"].(map[string]any)
	for i := range 120 {
		attributes[fmt.Sprintf("app.payload.%03d", i)] = strings.Repeat("ünïcode payload ", 70)
	}
	var events []any
	for i := range 12 {
		events = append(events, map[string]any{"name": "exception", "timeUnixNano": 1795684155700000000 + i, "attributeMap": map[string]any{"exception.stacktrace": strings.Repeat("at storage.Lock(lock.go:42) ", 70)}})
	}
	heavy["events"] = events
	spans := testTraceBase + "/spans/" + testSpanID
	empty := traceJSON(map[string]any{"total": 0, "items": []any{}})
	for _, tc := range []struct {
		name  string
		span  map[string]any
		parts []string
	}{
		{"128 links", linked, []string{"references"}},
		{"124 long attributes and 12 events", heavy, []string{"attributes", "events"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, _ := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary": traceFixture(t, "summary.json"),
				spans:                      traceJSON(tc.span),
				spans + "/ancestors":       empty,
				spans + "/descendants":     empty,
			})

			result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
			span := payload["span"].(map[string]any)
			for _, field := range []string{"span_id", "trace_id", "parent_span_id", "name", "kind_string", "time_unix", "duration_nano", "has_error", "status_code_string", "status_message"} {
				require.Equal(t, tc.span[field], span[field], "the waterfall draws %s", field)
			}
			require.Equal(t, "documents-api", span["resource"].(map[string]any)["service.name"])
			more := payload["spanPagination"].(map[string]any)
			require.Equal(t, true, more["hasMore"])
			omitted := more["omitted"].(map[string]any)
			for _, part := range tc.parts {
				require.Positive(t, omitted[part], "%s gave up no entry", part)
				shown := span[part]
				if list, ok := shown.([]any); ok {
					require.EqualValues(t, len(tc.span[part].([]any)), len(list)+int(omitted[part].(float64)), "every %s entry is shown or counted", part)
				} else {
					require.EqualValues(t, len(tc.span[part].(map[string]any)), len(shown.(map[string]any))+int(omitted[part].(float64)), "every %s entry is shown or counted", part)
				}
			}
			require.Contains(t, allTextBlocks(result), "span is cut to fit: it leaves out ")

			// The next call returns the span whole.
			next := more["nextCall"].(map[string]any)
			require.Equal(t, "signoz_get_trace_details", next["tool"])
			requireJSONEqual(t, mustJSON(t, tc.span), readWholeSpan(t, server, next["arguments"].(map[string]any)))
		})
	}
}

// One detail too large for the room, such as an embedding vector no value cut
// can shorten, gives up its place alone: every other entry that fits stays, in
// name order, and the count and the next call still cover the one left out.
func TestRenderTrace_KeepsEveryDetailThatFitsBesideOneTooLarge(t *testing.T) {
	vector := make([]any, 2800)
	for i := range vector {
		vector[i] = json.Number(fmt.Sprintf("0.%08d", 12345678+i))
	}
	attributes := map[string]any{"ai.model.name": "text-embedding-3-small", "ai.response.embedding": vector}
	for i, name := range []string{"gen_ai.operation.name", "gen_ai.provider.name", "gen_ai.request.model", "gen_ai.response.model", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "http.request.method", "http.response.status_code", "server.address", "server.port", "url.full", "user.id", "session.id", "app.tenant", "app.region", "app.retry", "app.batch.size"} {
		attributes[name] = fmt.Sprintf("value %02d", i)
	}
	require.Len(t, attributes, 19)
	// With the vector left out there is room, so a value under the usual cut is not shortened further.
	prompt := strings.Repeat("summarize the document. ", 12)
	attributes["gen_ai.operation.name"] = prompt
	embedded := fixtureData(t, "span.json")
	embedded["attributes"] = attributes
	require.Greater(t, len(mustJSON(t, vector)), 30_000, "the vector no longer outgrows the span's room")
	spans := testTraceBase + "/spans/" + testSpanID
	empty := traceJSON(map[string]any{"total": 0, "items": []any{}})
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceJSON(embedded),
		spans + "/ancestors":       empty,
		spans + "/descendants":     empty,
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	kept := payload["span"].(map[string]any)["attributes"].(map[string]any)
	require.Len(t, kept, 18, "a single entry too large for the room hid the ones after it: %v", kept)
	require.NotContains(t, kept, "ai.response.embedding")
	require.Equal(t, "value 04", kept["gen_ai.usage.input_tokens"])
	require.Equal(t, prompt, kept["gen_ai.operation.name"])
	more := payload["spanPagination"].(map[string]any)
	require.Equal(t, map[string]any{"attributes": float64(1)}, more["omitted"])
	require.Contains(t, allTextBlocks(result), "span is cut to fit: it leaves out 1 of its 19 attributes.")
	requireJSONEqual(t, mustJSON(t, embedded), readWholeSpan(t, server, more["nextCall"].(map[string]any)["arguments"].(map[string]any)))
}

// A value of the span the call opened on is read whole through
// spanPagination.nextCall, which the span's note names; the note on cut
// values does not send the agent back to the call it just made.
func TestRenderTrace_PointsAtTheSpansOwnNextCallForItsCutValues(t *testing.T) {
	long := fixtureData(t, "span.json")
	long["attributes"].(map[string]any)["db.statement"] = strings.Repeat("SELECT 1; ", 80)
	spans := testTraceBase + "/spans/" + testSpanID
	empty := traceJSON(map[string]any{"total": 0, "items": []any{}})
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceJSON(long),
		spans + "/ancestors":       empty,
		spans + "/descendants":     empty,
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

	require.False(t, result.IsError, allTextBlocks(result))
	notes := structuredNotes(t, result)
	require.Contains(t, notes, "span is cut to fit: 1 of its values is cut short. spanPagination.nextCall, signoz_get_trace_details with traceId and spanId, returns it whole.")
	require.Contains(t, notes, "Shortened values include span.attributes.db.statement (800 characters).")
	require.NotContains(t, allTextBlocks(result), "Open a span with spanId", "the note sends the agent back to the call it made")
	require.EqualValues(t, 1, payload["truncatedFieldCount"])

	// A value of another span is still read by opening that span.
	parent := listItem("03ad10a0d89b4150", "9720b2d6d4ac4b5c", 1, 8, strings.Repeat("ArchiveService.archive ", 30))
	server, _, _ = renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceJSON(long),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 1, "items": []any{parent}}),
		spans + "/descendants":     empty,
	})
	result, _ = renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.Contains(t, structuredNotes(t, result), "Shortened values include span.attributes.db.statement (800 characters), ancestors[0].span.name (690 characters). For a value outside span, open its span with spanId to read more.")
}

// readWholeSpan calls signoz_get_trace_details with arguments for one span and
// returns the span: whole, or joined from its parts, cursor by cursor.
func readWholeSpan(t *testing.T, server *mcp.Server, arguments map[string]any) map[string]any {
	t.Helper()
	var joined strings.Builder
	for range 20 {
		result := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, arguments))
		require.False(t, result.IsError, allTextBlocks(result))
		var payload map[string]any
		require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
		window, parted := payload["window"].(map[string]any)
		if !parted {
			require.Empty(t, joined.String(), "a part was followed by a whole span")
			return payload["span"].(map[string]any)
		}
		joined.WriteString(window["text"].(string))
		cursor, _ := payload["pagination"].(map[string]any)["nextCursor"].(string)
		if cursor == "" {
			var span map[string]any
			require.NoError(t, json.Unmarshal([]byte(joined.String()), &span))
			return span
		}
		arguments = map[string]any{"traceId": arguments["traceId"], "spanId": arguments["spanId"], "cursor": cursor}
	}
	t.Fatal("the span's parts did not end")
	return nil
}

// SigNoz names the root's entry point after its span, so a long root name is
// in the summary as well as in the spans. Both are cut before the spans get
// their room, and the finished result, notes included, stays within budget.
func TestRenderTrace_CutsALongRootNameInTheSummaryAndTheSpans(t *testing.T) {
	long := strings.Repeat("POST /api/documents/{id}/archive ", 1400)
	summary := fixtureData(t, "summary.json")
	summary["rootServiceEntryPoint"] = long
	root := listItem("9720b2d6d4ac4b5c", "", 0, 9, long)
	spans := testTraceBase + "/spans/" + testSpanID
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceJSON(summary),
		testTraceBase + "/spans":   traceJSON(map[string]any{"total": 10, "items": []any{root, listItem("03ad10a0d89b4150", "9720b2d6d4ac4b5c", 1, 8, "ArchiveService.archive")}}),
		spans:                      traceFixture(t, "span.json"),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 2, "items": []any{listItem("03ad10a0d89b4150", "9720b2d6d4ac4b5c", 1, 8, "ArchiveService.archive"), root}}),
		spans + "/descendants":     traceJSON(map[string]any{"total": 0, "items": []any{}}),
	})
	marker := fmt.Sprintf("… [cut: %d characters]", len(long))

	for _, arguments := range []map[string]any{{"traceId": testTraceID}, {"traceId": testTraceID, "spanId": testSpanID}} {
		result, payload := renderTrace(t, testCtx(), server, arguments)

		require.False(t, result.IsError, allTextBlocks(result))
		require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
		require.True(t, strings.HasSuffix(payload["summary"].(map[string]any)["rootServiceEntryPoint"].(string), marker))
		var paths []string
		for _, cut := range payload["truncatedFields"].([]any) {
			paths = append(paths, cut.(map[string]any)["path"].(string))
		}
		require.Contains(t, paths, "summary.rootServiceEntryPoint")
		if _, centered := arguments["spanId"]; centered {
			require.Equal(t, "PUT storage-api /objects/{id}/lock", payload["span"].(map[string]any)["name"], "the span lost what the waterfall draws")
			require.Contains(t, paths, "ancestors[0].span.name")
		} else {
			require.Len(t, payload["items"], 2)
			require.Contains(t, paths, "items[0].span.name")
		}
	}
}

// When a span has more parents than fit, the result keeps the nearest, lists
// them from the root down, and has a continuation of its own for the parents
// above them, apart from the one for the spans below the span.
func TestRenderTrace_ContinuesTheParentsAboveTheNearestOnes(t *testing.T) {
	var chain []any
	for i := range 100 {
		name := fmt.Sprintf("hop %03d %s", i, strings.Repeat("x", 440))
		if i == 0 {
			name = strings.Repeat("y", 2000)
		}
		chain = append(chain, listItem(fmt.Sprintf("p%03d", i), fmt.Sprintf("p%03d", i+1), 99-i, 100+i, name))
	}
	spans := testTraceBase + "/spans/" + testSpanID
	server, requests, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceFixture(t, "span.json"),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 100, "items": chain}),
		spans + "/descendants":     traceJSON(map[string]any{"total": 0, "items": []any{}}),
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

	require.False(t, result.IsError, allTextBlocks(result))
	parents := spanIDs(payload["ancestors"])
	kept := len(parents)
	require.Less(t, kept, 100)
	require.Equal(t, "p000", parents[kept-1], "the nearest parent is last, from the root down")
	require.EqualValues(t, 100, payload["ancestorCount"])
	// Only the nearest parent's name is cut, and the cut names its place in the result.
	require.Contains(t, allTextBlocks(result), fmt.Sprintf("ancestors[%d].span.name (2000 characters)", kept-1))
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"], "the spans below the span are whole")

	above := payload["ancestorPagination"].(map[string]any)
	require.Equal(t, true, above["hasMore"])
	*requests = nil
	next := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, above["nextCall"].(map[string]any)["arguments"]))
	require.False(t, next.IsError, allTextBlocks(next))
	require.Equal(t, []string{fmt.Sprintf("%s/ancestors?offset=%d", spans, kept)}, *requests, "the next call starts after the parents kept")
}

// The next call for the spans below a span starts where the result stops, in
// the same tree order, so the next span it lists is the one the result left
// out, however deep it is.
func TestRenderTrace_ContinuesBelowAFocusedSpanWhereTheResultStops(t *testing.T) {
	below := []any{listItem("c1", testSpanID, 4, 399, "child")}
	for i := range 199 {
		below = append(below, listItem(fmt.Sprintf("g%03d", i), "c1", 5, 0, fmt.Sprintf("grandchild %03d %s", i, strings.Repeat("z", 440))))
	}
	spans := testTraceBase + "/spans/" + testSpanID
	routes := map[string]traceRoute{
		testTraceBase + "/summary":       traceFixture(t, "summary.json"),
		spans:                            traceFixture(t, "span.json"),
		spans + "/ancestors":             traceJSON(map[string]any{"total": 0, "items": []any{}}),
		spans + "/descendants?limit=200": traceJSON(map[string]any{"total": 400, "items": below}),
	}
	server, requests, _ := renderTraceServer(t, routes)

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

	require.False(t, result.IsError, allTextBlocks(result))
	shown := len(payload["items"].([]any))
	require.Less(t, shown, len(below))
	left := below[shown].(map[string]any)["span"].(map[string]any)["span_id"].(string)
	require.Equal(t, "g", left[:1], "the fixture's next span left out is not a grandchild")

	// SigNoz's next page, from the span the result left out.
	routes[spans+"/descendants"] = traceJSON(map[string]any{"total": 400, "items": below[shown:]})
	*requests = nil
	next := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, payload["pagination"].(map[string]any)["nextCall"].(map[string]any)["arguments"]))
	require.False(t, next.IsError, allTextBlocks(next))
	require.Equal(t, []string{fmt.Sprintf("%s/descendants?offset=%d", spans, shown)}, *requests)
	var page map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, next)), &page))
	require.Equal(t, left, spanIDs(page["items"])[0])
}

// A list whose total is not a non-negative integer is SigNoz's answer in an
// unexpected shape, as signoz_get_trace_details reports it, and an empty page
// below SigNoz's own total has no next call.
func TestRenderTrace_ReportsMalformedTotalsAndEmptyPagesAsTheDetailsToolDoes(t *testing.T) {
	spans := testTraceBase + "/spans/" + testSpanID
	fractional := traceRoute{http.StatusOK, `{"status":"success","data":{"total":0.2,"items":[` + mustJSON(t, listItem("c3", testSpanID, 3, 0, "retry lock")) + `]}}`}
	for _, tc := range []struct {
		name      string
		arguments map[string]any
		details   map[string]any
	}{
		{"from the root", map[string]any{"traceId": testTraceID}, map[string]any{"traceId": testTraceID, "scope": "all"}},
		{"around a span", map[string]any{"traceId": testTraceID, "spanId": testSpanID}, map[string]any{"traceId": testTraceID, "spanId": testSpanID, "scope": "descendants"}},
	} {
		t.Run("a fractional total "+tc.name, func(t *testing.T) {
			server, _, logs := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary": traceFixture(t, "summary.json"),
				testTraceBase + "/spans":   fractional,
				spans:                      traceFixture(t, "span.json"),
				spans + "/ancestors":       traceJSON(map[string]any{"total": 0, "items": []any{}}),
				spans + "/descendants":     fractional,
			})

			drawn, _ := renderTrace(t, testCtx(), server, tc.arguments)
			read := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, tc.details))

			require.True(t, drawn.IsError, allTextBlocks(drawn))
			require.Equal(t, resultCode(t, read), resultCode(t, drawn))
			require.Contains(t, logs.String(), "data.total must be a non-negative integer")
		})
	}

	server, _, logs := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceFixture(t, "span.json"),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 0, "items": []any{}}),
		spans + "/descendants":     traceJSON(map[string]any{"total": 4, "items": []any{}}),
	})
	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, map[string]any{"hasMore": false, "incomplete": true}, payload["pagination"])
	require.Contains(t, allTextBlocks(result), "items is empty: SigNoz reported 4 spans below it but listed none.")
	require.Contains(t, logs.String(), "Empty trace page before the reported total")

	// The same for a span's parents: no next call, and no note that names one.
	server, _, logs = renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		spans:                      traceFixture(t, "span.json"),
		spans + "/ancestors":       traceJSON(map[string]any{"total": 4, "items": []any{}}),
		spans + "/descendants":     traceJSON(map[string]any{"total": 0, "items": []any{}}),
	})
	result, payload = renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, map[string]any{"hasMore": false, "incomplete": true}, payload["ancestorPagination"])
	require.Contains(t, allTextBlocks(result), "ancestors is empty: SigNoz reported 4 parents but listed none.")
	require.NotContains(t, allTextBlocks(result), "ancestorPagination.nextCall")
	require.Contains(t, logs.String(), "Empty trace page before the reported total")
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

	// Around a span, the view also reads the span itself, and the trace's span count comes from the summary.
	uncounted := fixtureData(t, "summary.json")
	delete(uncounted, "totalSpansCount")
	unnamed := fixtureData(t, "span.json")
	delete(unnamed, "span_id")
	spans := testTraceBase + "/spans/" + testSpanID
	empty := traceJSON(map[string]any{"total": 0, "items": []any{}})
	for _, tc := range []struct {
		name     string
		summary  traceRoute
		span     traceRoute
		wantWarn bool
	}{
		{"recorded responses around a span", traceFixture(t, "summary.json"), traceFixture(t, "span.json"), false},
		{"a summary without the trace's span count", traceJSON(uncounted), traceFixture(t, "span.json"), true},
		{"a focused span without its id", traceFixture(t, "summary.json"), traceJSON(unnamed), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, logs := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": tc.summary, spans: tc.span, spans + "/ancestors": empty, spans + "/descendants": empty})

			result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID, "spanId": testSpanID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.wantWarn, strings.Contains(logs.String(), traceRenderDriftMarker), logs.String())
			if tc.name == "a summary without the trace's span count" {
				require.NotContains(t, payload, "traceSpanCount", "an absent count is not reported as zero")
				require.NotContains(t, allTextBlocks(result), "the trace has")
			}
		})
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return string(raw)
}

// The budget is measured on the finished result, notes and next calls
// included, so it holds even when they repeat an input too long for the room
// set aside for them: a trace ID in every next call, a span ID in the notes too.
func TestRenderTrace_HoldsTheBudgetOnTheFinishedResult(t *testing.T) {
	var many []any
	for i := range 200 {
		many = append(many, listItem(fmt.Sprintf("s%03d", i), "s000", min(i, 1), 0, fmt.Sprintf("operation %03d", i)))
	}
	for _, tc := range []struct {
		name            string
		traceID, spanID string
	}{
		{"from the root", strings.Repeat("ab", 2000), ""},
		{"around a span", strings.Repeat("ab", 300), strings.Repeat("cd", 300)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := "/api/v1/traces/" + tc.traceID
			span := fixtureData(t, "span.json")
			span["span_id"] = tc.spanID
			server, _, _ := renderTraceServer(t, map[string]traceRoute{
				base + "/summary":                             traceFixture(t, "summary.json"),
				base + "/spans":                               traceJSON(map[string]any{"total": 5000, "items": many}),
				base + "/spans/" + tc.spanID:                  traceJSON(span),
				base + "/spans/" + tc.spanID + "/ancestors":   traceJSON(map[string]any{"total": 300, "items": many}),
				base + "/spans/" + tc.spanID + "/descendants": traceJSON(map[string]any{"total": 5000, "items": many}),
			})
			arguments := map[string]any{"traceId": tc.traceID}
			if tc.spanID != "" {
				arguments["spanId"] = tc.spanID
			}

			result, payload := renderTrace(t, testCtx(), server, arguments)

			require.False(t, result.IsError, allTextBlocks(result))
			require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
			require.NotEmpty(t, payload["items"])
			require.Equal(t, true, payload["pagination"].(map[string]any)["hasMore"])
		})
	}
}

// highlightItem is a highlighted span as SigNoz lists it: a list item with the
// fields that say why it is highlighted.
func highlightItem(id string, level int, name string, ownTime int, extra map[string]any) map[string]any {
	item := listItem(id, "p"+id, level, 0, name)
	item["treeStats"].(map[string]any)["ownTimeNano"] = ownTime
	for key, value := range extra {
		switch key {
		case "has_error", "duration_nano":
			item["span"].(map[string]any)[key] = value
		case "sameNameSiblings":
			item["treeStats"].(map[string]any)[key] = value
		default:
			item[key] = value
		}
	}
	return item
}

// syntheticHighlights is SigNoz's highlights answer for the three views a
// waterfall reads, with names made long by pad, and with everyString each
// span's service, kind, status, and status message as well.
func syntheticHighlights(pad string, everyString bool) traceRoute {
	answer := map[string]any{
		"services": []any{map[string]any{"serviceName": "documents-api", "spanCount": 5000, "errorSpanCount": 12, "ownTimeNano": 1}},
		"errorOrigins": map[string]any{"total": 12, "items": []any{
			highlightItem("e1", 7, "charge card"+pad, 1, map[string]any{"has_error": true}),
			highlightItem("e2", 9, "reserve stock"+pad, 1, map[string]any{"has_error": true}),
			highlightItem("e3", 4, "write ledger"+pad, 1, map[string]any{"has_error": true}),
		}},
		"unmarkedFailures": map[string]any{"total": 1, "items": []any{
			highlightItem("u1", 3, "GET /inventory"+pad, 1, map[string]any{"unmarkedFailureKind": "http_5xx"}),
		}},
		"timeSpent": map[string]any{"total": 40, "items": []any{
			highlightItem("t1", 2, "SELECT rows"+pad, 0, map[string]any{"sameNameSiblings": map[string]any{"spanCount": 140, "ownTimeNano": 280000000, "errorSpanCount": 0}}),
			highlightItem("e1", 7, "charge card"+pad, 400000000, map[string]any{"has_error": true}),
			highlightItem("t3", 6, "authorize"+pad, 140000000, nil),
		}},
	}
	if everyString {
		for _, key := range []string{"errorOrigins", "unmarkedFailures", "timeSpent"} {
			for _, item := range answer[key].(map[string]any)["items"].([]any) {
				span := item.(map[string]any)["span"].(map[string]any)
				for _, field := range []string{"kind_string", "status_code_string", "status_message"} {
					span[field] = field + pad
				}
				span["resource"] = map[string]any{"service.name": "documents-api" + pad}
			}
		}
	}
	return traceJSON(answer)
}

// The highlights take their room out of the result's budget, measured on the
// finished result, and the spans give it up from the end of the tree order:
// pagination.nextCall still starts at the span after the last one drawn.
func TestRenderTrace_HighlightsTakeTheirRoomFromTheSpans(t *testing.T) {
	var many []any
	for i := range 200 {
		many = append(many, listItem(fmt.Sprintf("s%03d", i), "s000", min(i, 1), 0, fmt.Sprintf("operation %03d %s", i, strings.Repeat("x", 300))))
	}
	routes := map[string]traceRoute{
		testTraceBase + "/summary":    traceFixture(t, "summary.json"),
		testTraceBase + "/spans":      traceJSON(map[string]any{"total": 5000, "items": many}),
		testTraceBase + "/highlights": {http.StatusInternalServerError, `{"status":"error","error":{"code":"internal","message":"boom"}}`},
	}
	server, requests, _ := renderTraceServer(t, routes)
	_, without := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})
	routes[testTraceBase+"/highlights"] = syntheticHighlights(strings.Repeat(" y", 100), false)

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	shown := len(payload["items"].([]any))
	require.Less(t, shown, len(without["items"].([]any)), "the highlights took no room from the spans")
	require.Positive(t, shown)
	require.Equal(t, spanIDs(without["items"])[:shown], spanIDs(payload["items"]), "items is not the start of the tree order")
	highlights := payload["highlights"].(map[string]any)
	require.Equal(t, []string{"e1", "e2", "e3"}, spanIDs(highlights["errorOrigins"].(map[string]any)["items"]))
	requireJSONEqual(t, `{"level":2,"childCount":1,"subtreeSpanCount":0,"ownTimeNano":0,"errorAncestorCount":0,"sameNameSiblings":{"spanCount":140,"ownTimeNano":280000000,"errorSpanCount":0}}`, highlights["timeSpent"].(map[string]any)["items"].([]any)[0].(map[string]any)["treeStats"])
	require.Contains(t, allTextBlocks(result), fmt.Sprintf("items holds %d of the trace's 5000 spans", shown))
	require.Contains(t, allTextBlocks(result), "errorOrigins (3 of 12): ")

	// SigNoz's next page, from the span after the last one drawn.
	routes[fmt.Sprintf("%s/spans?offset=%d", testTraceBase, shown)] = traceJSON(map[string]any{"total": 5000, "items": many[shown:]})
	*requests = nil
	next := callTool(testCtx(), t, server, "signoz_get_trace_details", mustJSON(t, payload["pagination"].(map[string]any)["nextCall"].(map[string]any)["arguments"]))
	require.False(t, next.IsError, allTextBlocks(next))
	require.Equal(t, []string{fmt.Sprintf("%s/spans?offset=%d", testTraceBase, shown)}, *requests)
	var page map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, next)), &page))
	require.Equal(t, fmt.Sprintf("s%03d", shown), spanIDs(page["items"])[0], "the next call skipped or repeated a span")
}

// Highlights too long for their share of the room give up spans, time spent
// first and error origins last, and the result says which view is shortened.
func TestRenderTrace_ShortensHighlightsThatOutgrowTheirRoom(t *testing.T) {
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary":    traceFixture(t, "summary.json"),
		testTraceBase + "/spans":      traceFixture(t, "spans.json"),
		testTraceBase + "/highlights": syntheticHighlights(strings.Repeat(" long", 1200), true),
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	highlights := payload["highlights"].(map[string]any)
	timeSpent := highlights["timeSpent"].(map[string]any)
	require.Equal(t, true, timeSpent["shortened"])
	require.Len(t, highlights["errorOrigins"].(map[string]any)["items"], 3, "error origins gave up spans before time spent")
	require.NotContains(t, highlights["errorOrigins"], "shortened")
	require.Contains(t, structuredNotes(t, result), fmt.Sprintf("highlights.timeSpent shows %d of 40 to fit the size limit.", len(timeSpent["items"].([]any))))
	// A long name is cut as elsewhere, and named by its place in the result.
	name := highlights["errorOrigins"].(map[string]any)["items"].([]any)[0].(map[string]any)["span"].(map[string]any)["name"].(string)
	require.True(t, strings.HasSuffix(name, "… [cut: 6011 characters]"), name)
	require.Contains(t, allTextBlocks(result), "highlights.errorOrigins.items[0].span.name (6011 characters)")
}

// SigNoz's 401 and 403 on the highlights fail the call, as on every route.
// Any other failure draws the spans as without highlights, says so, and logs it.
func TestRenderTrace_DrawsWithoutHighlightsWhenSigNozCannotGiveThem(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply traceRoute
		code  string
	}{
		{"SigNoz does not know the key", traceRoute{http.StatusUnauthorized, `{"status":"error","error":{"code":"unauthenticated","message":"invalid api key"}}`}, CodeUnauthorized},
		{"SigNoz refuses the key", traceRoute{http.StatusForbidden, `{"status":"error","error":{"code":"forbidden","message":"this key cannot read traces"}}`}, CodePermissionDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, _ := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary":    traceFixture(t, "summary.json"),
				testTraceBase + "/spans":      traceFixture(t, "spans.json"),
				testTraceBase + "/highlights": tc.reply,
			})

			result, _ := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

			require.True(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.code, resultCode(t, result))
		})
	}

	for _, tc := range []struct {
		name  string
		reply traceRoute
	}{
		{"a server error", traceRoute{http.StatusInternalServerError, `{"status":"error","error":{"code":"internal","message":"clickhouse timed out"}}`}},
		{"a web page", traceRoute{http.StatusOK, "<!doctype html><html><body></body></html>"}},
		{"an answer without services", traceJSON(map[string]any{"errorOrigins": map[string]any{"total": 0, "items": []any{}}})},
		{"a view that is not a list", traceJSON(map[string]any{"services": []any{}, "errorOrigins": map[string]any{"total": 1, "items": "e1"}, "unmarkedFailures": map[string]any{"total": 0, "items": []any{}}, "timeSpent": map[string]any{"total": 0, "items": []any{}}})},
		{"a view without its total", traceJSON(map[string]any{"services": []any{}, "errorOrigins": map[string]any{"items": []any{highlightItem("e1", 7, "charge card", 1, nil)}}, "unmarkedFailures": map[string]any{"total": 0, "items": []any{}}, "timeSpent": map[string]any{"total": 0, "items": []any{}}})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, logs := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary":    traceFixture(t, "summary.json"),
				testTraceBase + "/spans":      traceFixture(t, "spans.json"),
				testTraceBase + "/highlights": tc.reply,
			})

			result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.Equal(t, []string{"9720b2d6d4ac4b5c", "03ad10a0d89b4150", "9ddcfc2c88864c10"}, spanIDs(payload["items"]))
			require.NotContains(t, payload, "highlights")
			require.Contains(t, structuredNotes(t, result), `SigNoz's trace highlights could not be read, so this result has no highlights. For where errors start or where time went among the spans items leaves out, call signoz_get_trace_details with traceId, scope "all", and view "error_origins" or "time_spent".`)
			require.Contains(t, logs.String(), traceHighlightsFailedMarker)
			require.Contains(t, logs.String(), "traceId="+testTraceID)
		})
	}
}

// A highlighted span without a field the view reads stays in the result, and
// the server logs it with the render drift marker: the view cannot report it.
func TestRenderTrace_WarnsWhenAHighlightLacksAFieldTheViewReads(t *testing.T) {
	unnamed := highlightItem("e1", 7, "charge card", 1, map[string]any{"has_error": true})
	delete(unnamed["span"].(map[string]any), "span_id")
	ungrouped := highlightItem("t1", 2, "SELECT rows", 0, nil)
	delete(ungrouped["treeStats"].(map[string]any), "ownTimeNano")
	server, _, logs := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/spans":   traceFixture(t, "spans.json"),
		testTraceBase + "/highlights": traceJSON(map[string]any{
			"services":         []any{},
			"errorOrigins":     map[string]any{"total": 1, "items": []any{unnamed}},
			"unmarkedFailures": map[string]any{"total": 0, "items": []any{}},
			"timeSpent":        map[string]any{"total": 1, "items": []any{ungrouped}},
		}),
	})

	result, payload := renderTrace(t, testCtx(), server, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Len(t, payload["highlights"].(map[string]any)["errorOrigins"].(map[string]any)["items"], 1)
	require.Contains(t, logs.String(), traceRenderDriftMarker)
	require.Contains(t, logs.String(), "unreadableHighlights=2")
	require.Contains(t, allTextBlocks(result), "unmarkedFailures (none): ")
}
