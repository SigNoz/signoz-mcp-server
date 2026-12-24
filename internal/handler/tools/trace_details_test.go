package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

// The trace and span the fixtures under testdata/trace_details were recorded
// from: a SigNoz built from the trace route changes, on a seeded trace whose
// archive request fails on a 409 from storage.
const (
	testTraceID   = "d9e8e861f9e84ab9b736603684800956"
	testSpanID    = "97adbaac06644874"
	testTraceBase = "/api/v1/traces/" + testTraceID
)

type traceRoute struct {
	status int
	body   string
}

func traceFixture(t *testing.T, name string) traceRoute {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "trace_details", name))
	require.NoError(t, err)
	return traceRoute{http.StatusOK, string(body)}
}

func traceJSON(data any) traceRoute {
	body, _ := json.Marshal(map[string]any{"status": "success", "data": data})
	return traceRoute{http.StatusOK, string(body)}
}

// traceUpstream serves one response per route and records each trace request
// as path?query. A route keyed by path?query wins over one keyed by path.
func traceUpstream(t *testing.T, routes map[string]traceRoute) (*Handler, *[]string) {
	t.Helper()
	var requests []string
	notFound := traceFixture(t, "not_found.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Every tool first asks SigNoz for its external URL, for the webUrl link.
		if !strings.HasPrefix(r.URL.Path, "/api/v1/traces/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		request := r.URL.Path + "?" + r.URL.Query().Encode()
		requests = append(requests, request)
		route, ok := routes[request]
		if !ok {
			route, ok = routes[r.URL.Path]
		}
		if !ok {
			route = traceRoute{http.StatusNotFound, notFound.body}
		}
		w.WriteHeader(route.status)
		_, _ = w.Write([]byte(route.body))
	}))
	t.Cleanup(server.Close)
	return newTestHandler(signozclient.NewClient(logpkg.New("error"), server.URL, "k", "SIGNOZ-API-KEY", nil)), &requests
}

type traceToolResult struct {
	payload map[string]any
	notes   string
	text    string
}

func callTraceDetails(t *testing.T, h *Handler, args map[string]any) (*mcp.CallToolResult, traceToolResult) {
	t.Helper()
	res, err := h.handleGetTraceDetails(testCtx(), makeToolRequest("signoz_get_trace_details", args))
	require.NoError(t, err)
	out := traceToolResult{text: textContent(t, res)}
	if res.IsError {
		return res, out
	}
	require.NoError(t, json.Unmarshal([]byte(out.text), &out.payload))
	var notes []string
	for _, block := range res.Content[1:] {
		note, ok := mcp.AsTextContent(block)
		require.True(t, ok)
		notes = append(notes, note.Text)
	}
	out.notes = strings.Join(notes, "\n")
	return res, out
}

func traceErrorCode(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.True(t, res.IsError, "expected an error result")
	structured, _ := res.StructuredContent.(map[string]any)
	code, _ := structured["code"].(string)
	return code
}

// traceResultSize is the size of every block of a result as a client counts it.
func traceResultSize(res *mcp.CallToolResult) int {
	total := 0
	for _, block := range res.Content {
		text, _ := mcp.AsTextContent(block)
		total += clientLen([]byte(text.Text))
	}
	return total
}

func traceCursorIn(t *testing.T, out traceToolResult) string {
	t.Helper()
	pagination, _ := out.payload["pagination"].(map[string]any)
	cursor, _ := pagination["nextCursor"].(string)
	require.NotEmpty(t, cursor, "a page with more after it gives a cursor")
	assert.Contains(t, out.notes, cursor, "the note carries the same cursor for clients that read text")
	return cursor
}

func TestGetTraceDetails_TraceIDAloneReturnsTheOverview(t *testing.T) {
	h, requests := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/summary":    traceFixture(t, "summary.json"),
		testTraceBase + "/highlights": traceFixture(t, "highlights.json"),
	})

	// A dashed UUID is the same trace.
	_, out := callTraceDetails(t, h, map[string]any{"traceId": "d9e8e861-f9e8-4ab9-b736-603684800956", "view": []any{"error_origins", "time_spent"}, "limit": "2"})

	assert.ElementsMatch(t, []string{testTraceBase + "/summary?", testTraceBase + "/highlights?limit=2&views=error_origins&views=time_spent"}, *requests)
	assert.Equal(t, "POST /api/documents/{id}/archive", out.payload["summary"].(map[string]any)["rootServiceEntryPoint"])
	assert.Len(t, out.payload["errorOrigins"].(map[string]any)["items"], 1, "SigNoz's views pass through under its own keys")
	assert.Contains(t, out.notes, `More of timeSpent: scope "all" with view "time_spent".`, "a view with more spans names the call that lists them")
	assert.NotContains(t, out.notes, "More of errorOrigins", "a view shown whole has nothing more to fetch")
}

func TestGetTraceDetails_SpanIDAloneReturnsTheSpan(t *testing.T) {
	h, requests := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/spans/" + testSpanID: traceFixture(t, "span.json"),
		testTraceBase + "/summary":             traceFixture(t, "summary.json"),
		testTraceBase + "/highlights":          traceFixture(t, "highlights.json"),
	})

	_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
	assert.Equal(t, []string{testTraceBase + "/spans/" + testSpanID + "?"}, *requests, "the span alone does not fetch the trace around it")
	span := out.payload["span"].(map[string]any)
	assert.Equal(t, "PUT storage-api /objects/{id}/lock", span["name"])
	assert.Contains(t, span["attributes"].(map[string]any)["http.response.body"], "retention policy rp-90d")

	_, out = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID, "includeOverview": "true"})
	assert.Contains(t, *requests, testTraceBase+"/highlights?limit=5")
	overview := out.payload["traceOverview"].(map[string]any)
	assert.EqualValues(t, 10, overview["summary"].(map[string]any)["totalSpansCount"])
	assert.NotEmpty(t, overview["unmarkedFailures"].(map[string]any)["items"])
	assert.Contains(t, out.payload, "span")

	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID, "selectFields": "service.name"})
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
	assert.Contains(t, out.text, "resource")
	assert.Contains(t, out.text, "Omit selectFields")
}

func TestGetTraceDetails_SingleSpanKeepsValuesWholeAndListsCutThem(t *testing.T) {
	stack := strings.Repeat("at com.acme.Stage.process(Stage.java:1)\n", 100) + "Caused by: Deadlock found"
	span := map[string]any{
		"span_id": testSpanID, "name": "LedgerWriter.flush",
		"events": []any{map[string]any{"name": "exception", "attributeMap": map[string]any{"exception.stacktrace": stack}}},
	}
	prompt := strings.Repeat("p", 100_000)
	h, _ := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/spans/" + testSpanID: traceJSON(span),
		testTraceBase + "/spans/llm":           traceJSON(map[string]any{"span_id": "llm", "attributes": map[string]any{"gen_ai.input.messages": prompt, "gen_ai.request.model": "gpt-4o"}}),
		testTraceBase + "/spans":               traceJSON(map[string]any{"total": 1, "items": []any{map[string]any{"span": span}}}),
	})

	_, whole := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID, "limit": 3})
	assert.Contains(t, whole.text, "Caused by: Deadlock found", "a single span that fits keeps its values whole")
	assert.Contains(t, whole.notes, "limit")

	_, list := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all"})
	assert.NotContains(t, list.text, "Caused by: Deadlock found")
	assert.Contains(t, list.notes, "items[0].span.events[0].attributeMap.exception.stacktrace")
	assert.Contains(t, list.notes, "Open a span with spanId")

	_, long := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": "llm"})
	assert.Equal(t, "gpt-4o", long.payload["span"].(map[string]any)["attributes"].(map[string]any)["gen_ai.request.model"], "short values stay whole")
	assert.Contains(t, long.notes, "attributes.gen_ai.input.messages (100000 characters)", "a span too long for one result says which value was cut")
	assert.LessOrEqual(t, clientLen([]byte(long.text)), traceResultLimit)
	assert.EqualValues(t, len(prompt), long.payload["truncatedFields"].([]any)[0].(map[string]any)["totalLength"])
	_, selected := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": "llm", "selectFields": "gen_ai.request.model"})
	assert.Equal(t, map[string]any{"gen_ai.request.model": "gpt-4o"}, selected.payload["span"].(map[string]any)["attributes"])
}

func TestGetTraceDetails_SpanTooLongForOneResultStaysWithinIt(t *testing.T) {
	events := make([]any, 1000)
	for i := range events {
		events[i] = map[string]any{"name": "retry", "attributeMap": map[string]any{"detail": strings.Repeat("y", 200)}}
	}
	// Values under the 500-character list cut, but too many of them to fit.
	medium := map[string]any{}
	for i := range 200 {
		medium[fmt.Sprintf("payload.%03d", i)] = strings.Repeat("m", 400)
	}
	// Values too short to cut.
	short := map[string]any{}
	for i := range 5000 {
		short[fmt.Sprintf("tag.%04d", i)] = "on"
	}

	for _, tc := range []struct {
		name string
		span map[string]any
		note string
	}{
		{"many events", map[string]any{"events": events}, "events shows the first"},
		{"many medium values", map[string]any{"attributes": medium}, "attributes.payload."},
		{"many short attributes", map[string]any{"attributes": short}, "attributes shows the first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.span["span_id"], tc.span["name"] = testSpanID, "Worker.run"
			body := traceJSON(tc.span)
			h, _ := traceUpstream(t, map[string]traceRoute{
				testTraceBase + "/spans/" + testSpanID: body,
				testTraceBase + "/spans":               traceJSON(map[string]any{"total": 1, "items": []any{map[string]any{"span": tc.span}}}),
			})

			res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
			assert.Contains(t, out.notes, tc.note)
			assert.LessOrEqual(t, traceResultSize(res), traceResultLimit, "the whole result, notes included")

			// A list page always shows its first span, so that span is fitted too.
			res, out = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all"})
			assert.Len(t, out.payload["items"], 1)
			assert.LessOrEqual(t, traceResultSize(res), traceResultLimit, "the whole list page, notes included")
		})
	}
}

func TestGetTraceDetails_ListsPickTheRouteByScope(t *testing.T) {
	spans := testTraceBase + "/spans"
	list := traceFixture(t, "spans.json")
	h, requests := traceUpstream(t, map[string]traceRoute{
		spans: list,
		spans + "/" + testSpanID + "/descendants": list,
		spans + "/" + testSpanID + "/children":    list,
		spans + "/" + testSpanID + "/ancestors":   list,
	})

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"scope": "all"}, spans + "?"},
		{map[string]any{"filter": "search('worldpay') AND has_error = true"}, spans + "?query=search%28%27worldpay%27%29+AND+has_error+%3D+true"},
		{map[string]any{"spanId": testSpanID, "view": "error_origins"}, spans + "/" + testSpanID + "/descendants?view=error_origins"},
		{map[string]any{"spanId": testSpanID, "scope": "descendants"}, spans + "/" + testSpanID + "/descendants?"},
		{map[string]any{"spanId": testSpanID, "scope": "children", "selectFields": []any{"http.route"}}, spans + "/" + testSpanID + "/children?selectFields=http.route"},
		{map[string]any{"spanId": testSpanID, "scope": "ancestors", "limit": 5}, spans + "/" + testSpanID + "/ancestors?limit=5"},
	} {
		*requests = nil
		tc.args["traceId"] = testTraceID
		_, out := callTraceDetails(t, h, tc.args)
		assert.Equal(t, []string{tc.want}, *requests)
		assert.Len(t, out.payload["items"], 3)
	}
}

func TestGetTraceDetails_CursorContinuesTheSameCall(t *testing.T) {
	h, requests := traceUpstream(t, map[string]traceRoute{testTraceBase + "/spans": traceFixture(t, "spans.json")})

	_, first := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "filter": "has_error = true"})
	assert.Contains(t, first.notes, "Items 1 to 3 of 10.")
	assert.Equal(t, true, first.payload["pagination"].(map[string]any)["hasMore"])
	cursor := traceCursorIn(t, first)

	*requests = nil
	_, _ = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "filter": "has_error = true", "cursor": cursor})
	assert.Equal(t, []string{testTraceBase + "/spans?offset=3&query=has_error+%3D+true"}, *requests)

	res, _ := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "filter": "has_error = false", "cursor": cursor})
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res), "a cursor of another call is rejected, not read as an offset")
}

func TestGetTraceDetails_LastPageSaysSo(t *testing.T) {
	h, _ := traceUpstream(t, map[string]traceRoute{testTraceBase + "/spans": traceJSON(map[string]any{"total": 2, "items": []any{map[string]any{"span": map[string]any{"span_id": "a"}}, map[string]any{"span": map[string]any{"span_id": "b"}}}})})

	_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all"})

	pagination := out.payload["pagination"].(map[string]any)
	assert.Equal(t, false, pagination["hasMore"])
	assert.NotContains(t, pagination, "nextCursor")
	assert.Contains(t, out.notes, "Items 1 to 2 of 2. This is the last page.")
}

func TestGetTraceDetails_ListPageEndsAtTheSizeLimit(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"span": map[string]any{"span_id": fmt.Sprintf("%016d", i), "name": "process_payout", "attributes": map[string]any{"note": strings.Repeat("x", 400)}}}
	}
	h, requests := traceUpstream(t, map[string]traceRoute{testTraceBase + "/spans": traceJSON(map[string]any{"total": 5008, "items": items})})

	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all", "limit": 200})

	shown := len(out.payload["items"].([]any))
	assert.Less(t, shown, 200)
	assert.Greater(t, shown, 10)
	assert.Contains(t, out.notes, fmt.Sprintf("Items 1 to %d of 5008. The page ended early at the size limit.", shown))

	// The next page starts after the last span shown, not after the last span SigNoz sent.
	*requests = nil
	_, _ = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all", "limit": 200, "cursor": traceCursorIn(t, out)})
	assert.Equal(t, []string{fmt.Sprintf("%s/spans?limit=200&offset=%d", testTraceBase, shown)}, *requests)
	assert.LessOrEqual(t, traceResultSize(res), traceResultLimit, "the whole result, notes included, as a client counts it")
}

func TestGetTraceDetails_ThreadKeepsMessagesAndDropsAttributes(t *testing.T) {
	h, requests := traceUpstream(t, map[string]traceRoute{testTraceBase + "/thread": traceFixture(t, "thread.json")})

	_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread"})

	chat := out.payload["spans"].([]any)[1].(map[string]any)
	assert.Equal(t, "support-agent", chat["service.name"])
	assert.NotContains(t, chat, "attributes")
	assert.NotContains(t, chat, "events")
	assert.NotEmpty(t, chat["formattedInput"])
	assert.NotContains(t, out.text, "gen_ai.input.messages", "the raw message attributes repeat the formatted ones")

	// The thread pages by SigNoz's own cursor, carried inside ours.
	var recorded struct {
		Data struct {
			NextCursor string `json:"nextCursor"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal([]byte(traceFixture(t, "thread.json").body), &recorded))
	*requests = nil
	_, _ = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread", "cursor": traceCursorIn(t, out), "limit": 10})
	assert.Equal(t, []string{testTraceBase + "/thread?after=" + recorded.Data.NextCursor + "&limit=10"}, *requests)
}

func TestGetTraceDetails_ThreadPageEndsAtTheSizeLimit(t *testing.T) {
	spans := make([]any, 20)
	for i := range spans {
		messages := make([]any, 10)
		for j := range messages {
			messages[j] = map[string]any{"role": "user", "parts": []any{map[string]any{"type": "text", "content": strings.Repeat("m", 1050)}}}
		}
		spans[i] = map[string]any{"span_id": fmt.Sprintf("s%02d", i), "name": "chat gpt-4o", "formattedInput": messages}
	}
	thread := testTraceBase + "/thread"
	h, requests := traceUpstream(t, map[string]traceRoute{
		thread + "?":        traceJSON(map[string]any{"spans": spans, "nextCursor": "after-s19"}),
		thread + "?limit=3": traceJSON(map[string]any{"spans": spans[:3], "nextCursor": "after-s02"}),
	})

	_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread"})

	require.Len(t, out.payload["spans"], 3)
	assert.Contains(t, out.text, strings.Repeat("m", 1050), "a message stays whole even when a page ends early")
	assert.Equal(t, []string{thread + "?", thread + "?limit=3"}, *requests, "SigNoz is asked again for only the spans that fit")
	assert.Contains(t, out.notes, "The page ended early at the size limit.")

	// The cursor carries the shorter page's nextCursor, so no span is skipped.
	*requests = nil
	_, _ = callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread", "cursor": traceCursorIn(t, out)})
	assert.Equal(t, []string{thread + "?after=after-s02"}, *requests)
}

func TestGetTraceDetails_RejectsInputsThatDoNotCombine(t *testing.T) {
	h, requests := traceUpstream(t, nil)
	for _, tc := range []struct {
		name string
		args map[string]any
		want string
	}{
		{"two views in a list", map[string]any{"scope": "all", "view": []any{"error_origins", "links"}}, "at most one view"},
		{"thread with a span", map[string]any{"view": "thread", "spanId": testSpanID}, `"thread" takes only`},
		{"scope without a span", map[string]any{"scope": "children"}, "needs a spanId"},
		{"unknown scope", map[string]any{"scope": "subtree"}, "must be one of all, descendants, children, or ancestors"},
		{"all with a span", map[string]any{"scope": "all", "spanId": testSpanID}, `use "descendants"`},
		{"descendants without a span", map[string]any{"scope": "descendants"}, "needs a spanId"},
		{"page size that is not a number", map[string]any{"scope": "all", "limit": "many"}, "must be a positive integer"},
		{"page size below one", map[string]any{"scope": "all", "limit": -5}, "must be a positive integer"},
		{"wrapped filter", map[string]any{"filter": `{"expression":"has_error = true"}`}, "expression text"},
		{"unreadable cursor", map[string]any{"scope": "all", "cursor": "not-a-cursor"}, "is not valid"},
		{"retired includeSpans", map[string]any{"includeSpans": false}, `scope "all" lists its spans`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.args["traceId"] = testTraceID
			res, out := callTraceDetails(t, h, tc.args)
			assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
			assert.Contains(t, out.text, tc.want)
		})
	}
	res, _ := callTraceDetails(t, h, map[string]any{"traceId": "   "})
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
	assert.Empty(t, *requests, "an invalid call never reaches the trace routes")
}

func TestGetTraceDetails_SigNozErrorsReachTheAgent(t *testing.T) {
	invalid := traceFixture(t, "invalid_view.json")
	invalid.status = http.StatusBadRequest
	changed := "/api/v1/traces/" + strings.Repeat("0", 32)
	retyped := "/api/v1/traces/" + strings.Repeat("1", 32)
	// SigNoz/signoz#12621 captured this abbreviated response for an unknown API route.
	const webApp = `<!doctype html><html lang="en"><head>…<title>Open source Observability platform | SigNoz</title>…`
	h, requests := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/summary":    traceFixture(t, "summary.json"),
		testTraceBase + "/highlights": {http.StatusOK, webApp},
		testTraceBase + "/spans":      invalid,
		changed + "/spans":            traceJSON(map[string]any{"total": 3}),
		retyped + "/spans":            traceJSON(map[string]any{"total": 3, "items": map[string]any{}}),
	})

	// SigNoz, not this tool, knows the views.
	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all", "view": "slowest"})
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
	assert.Contains(t, out.text, "expected one of error_origins, unmarked_failures, time_spent, ai_usage, links")

	// A traceparent header is cut down to its trace ID.
	*requests = nil
	res, out = callTraceDetails(t, h, map[string]any{"traceId": "00-" + strings.Repeat("a", 32) + "-00f067aa0ba902b7-00"})
	assert.Equal(t, []string{"/api/v1/traces/" + strings.Repeat("a", 32) + "/summary?"}, *requests)
	assert.Equal(t, CodeNotFound, traceErrorCode(t, res))
	assert.Contains(t, out.text, "trace not found")
	assert.NotContains(t, out.text, "upgrade SigNoz")

	// Older deployments can have the summary route but serve the web app for highlights.
	res, out = callTraceDetails(t, h, map[string]any{"traceId": testTraceID})
	assert.Equal(t, CodeUpstreamError, traceErrorCode(t, res))
	assert.Equal(t, out.text, resultStructuredMap(t, res)["message"])
	assert.Contains(t, out.text, "highlights")
	assert.Contains(t, out.text, "endpoint")
	assert.Contains(t, out.text, "upgrade SigNoz")
	assert.Contains(t, out.text, "older")
	assert.Contains(t, out.text, "signoz-mcp-server")
	assert.Contains(t, out.text, "proxy")
	assert.NotContains(t, out.text, "Open source Observability platform")
	assert.NotContains(t, out.text, testTraceID)

	// A list without its items, or with items of another type, is a changed contract, not an empty trace.
	for _, traceID := range []string{strings.Repeat("0", 32), strings.Repeat("1", 32)} {
		res, _ = callTraceDetails(t, h, map[string]any{"traceId": traceID, "scope": "all"})
		assert.Equal(t, CodeUpstreamError, traceErrorCode(t, res), traceID)
	}
}

func readTraceWindows(t *testing.T, h *Handler, args map[string]any) (map[string]any, traceToolResult) {
	t.Helper()
	var joined strings.Builder
	for {
		res, out := callTraceDetails(t, h, args)
		require.False(t, res.IsError, out.text)
		require.LessOrEqual(t, traceResultSize(res), traceResultLimit)
		win, ok := out.payload["window"].(map[string]any)
		require.True(t, ok)
		part := win["text"].(string)
		require.NotEmpty(t, part)
		joined.WriteString(part)
		length := len([]rune(joined.String()))
		if win["hasMore"] == false {
			require.EqualValues(t, length, win["totalLength"])
			var recovered map[string]any
			require.NoError(t, json.Unmarshal([]byte(joined.String()), &recovered))
			return recovered, out
		}
		require.Greater(t, win["totalLength"].(float64), float64(length))
		cursor := traceCursorIn(t, out)
		require.NotEqual(t, args["cursor"], cursor)
		args["cursor"] = cursor
	}
}

func TestGetTraceDetails_SpanCursorPreservesSelectionUnicodeAndEscapes(t *testing.T) {
	value := strings.Repeat("🌏漢\n\t\"\\<&>e\u0301", 3000) + strings.Repeat("z", 267000) + "END"
	path := testTraceBase + "/spans/" + testSpanID
	h, _ := traceUpstream(t, map[string]traceRoute{
		path: traceJSON(map[string]any{"attributes": map[string]any{"gen_ai.input.messages": value, "other": "excluded"}}),
	})
	args := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "selectFields": []any{"gen_ai.input.messages"}}
	_, preview := callTraceDetails(t, h, args)
	args["cursor"] = traceCursorIn(t, preview)
	recovered, last := readTraceWindows(t, h, args)
	assert.Equal(t, map[string]any{"gen_ai.input.messages": value}, recovered["attributes"])
	assert.Equal(t, map[string]any{"hasMore": false}, last.payload["pagination"])

	changed, _ := traceUpstream(t, map[string]traceRoute{
		path: traceJSON(map[string]any{"attributes": map[string]any{"gen_ai.input.messages": value + "changed"}}),
	})
	res, _ := callTraceDetails(t, changed, args)
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
	delete(args, "selectFields")
	res, _ = callTraceDetails(t, h, args)
	assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
}

func TestGetTraceDetails_WholeSpanWindowRecoversEventsLinksAndResource(t *testing.T) {
	span := map[string]any{"span_id": testSpanID, "events": []any{map[string]any{"message": strings.Repeat("q", 45000)}},
		"resource": map[string]any{strings.Repeat("x", 42000): "service"}, "references": []any{map[string]any{"spanId": "another"}}}
	h, _ := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/spans/" + testSpanID: traceJSON(span),
		testTraceBase + "/summary":             traceFixture(t, "summary.json"),
		testTraceBase + "/highlights":          traceFixture(t, "highlights.json"),
	})
	args := map[string]any{"traceId": testTraceID, "spanId": testSpanID, "includeOverview": true}
	res, preview := callTraceDetails(t, h, args)
	require.LessOrEqual(t, traceResultSize(res), traceResultLimit)
	require.Contains(t, preview.payload, "traceOverview")
	args["cursor"] = traceCursorIn(t, preview)
	recovered, last := readTraceWindows(t, h, args)
	assert.Equal(t, span, recovered)
	assert.Contains(t, last.notes, "includeOverview")
	assert.Contains(t, last.notes, "traceId alone")
}

func TestGetTraceDetails_OverviewGivesWayToSpan(t *testing.T) {
	value := strings.Repeat("a", 34000)
	h, _ := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/spans/" + testSpanID: traceJSON(map[string]any{"attributes": map[string]any{"big": value}}),
		testTraceBase + "/summary":             traceJSON(map[string]any{"ai": map[string]any{"llmCallCount": 1}}),
		testTraceBase + "/highlights": traceJSON(map[string]any{
			"services":  []any{map[string]any{"name": strings.Repeat("s", 45000)}},
			"timeSpent": map[string]any{"total": 10, "items": []any{map[string]any{"name": strings.Repeat("x", 600)}}},
			"links":     map[string]any{"total": 1, "items": []any{map[string]any{"name": "link"}}},
		}),
	})
	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID, "includeOverview": true})
	assert.LessOrEqual(t, traceResultSize(res), traceResultLimit)
	assert.NotContains(t, out.payload, "traceOverview")
	assert.Contains(t, out.notes, "traceId alone")
	assert.Contains(t, out.text, value)
	full, last := readTraceWindows(t, h, map[string]any{"traceId": testTraceID})
	assert.Contains(t, last.notes, `view "thread"`)
	assert.Contains(t, last.notes, `scope "all" with view "time_spent"`)
	assert.NotContains(t, last.notes, "More of links")
	assert.NotContains(t, last.notes, "shows")
	assert.NotContains(t, last.notes, "Shortened values")
	assert.Equal(t, strings.Repeat("s", 45000), full["services"].([]any)[0].(map[string]any)["name"])
}

func TestGetTraceDetails_OversizedCursorKeepsTheThreadPage(t *testing.T) {
	spans := []any{map[string]any{"span_id": "first"}}
	h, _ := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/thread": traceJSON(map[string]any{"spans": spans, "nextCursor": strings.Repeat("x", 16000)}),
	})
	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread"})
	require.False(t, res.IsError)
	assert.Equal(t, spans, out.payload["spans"])
	traceCursorIn(t, out)
	assert.Contains(t, out.notes, "exceeds the size target")
}

func TestGetTraceDetails_PaginationCannotSilentlyLoseSpans(t *testing.T) {
	thread := testTraceBase + "/thread"
	spans := []any{map[string]any{"span_id": "a", "formattedInput": []any{strings.Repeat("あ", 20000)}}, map[string]any{"span_id": "b"}}
	h, _ := traceUpstream(t, map[string]traceRoute{
		thread + "?":             traceJSON(map[string]any{"spans": spans}),
		thread + "?limit=1":      traceJSON(map[string]any{"spans": spans[:1]}),
		thread + "?limit=2":      traceJSON(map[string]any{"spans": spans[:1], "nextCursor": 123}),
		testTraceBase + "/spans": traceJSON(map[string]any{"items": []any{}, "total": 2.5}),
	})
	for _, args := range []map[string]any{{"view": "thread"}, {"view": "thread", "limit": 2}, {"scope": "all"}} {
		args["traceId"] = testTraceID
		res, _ := callTraceDetails(t, h, args)
		assert.Equal(t, CodeUpstreamError, traceErrorCode(t, res))
	}
}

func TestGetTraceDetails_ThreadRejectsACursorForDifferentSpans(t *testing.T) {
	thread := testTraceBase + "/thread"
	first := map[string]any{"span_id": "first"}
	second := map[string]any{"span_id": "second"}
	late := map[string]any{"span_id": "late"}
	large := map[string]any{"span_id": "large", "formattedOutput": strings.Repeat("x", 40000)}
	for name, shorter := range map[string][]any{
		"late parent":  {late, first},
		"reordered":    {second, first},
		"missing span": {first},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := traceUpstream(t, map[string]traceRoute{
				thread + "?":        traceJSON(map[string]any{"spans": []any{first, second, large}}),
				thread + "?limit=2": traceJSON(map[string]any{"spans": shorter, "nextCursor": "stale"}),
			})
			res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "view": "thread"})
			assert.Equal(t, CodeValidationFailed, traceErrorCode(t, res))
			assert.Contains(t, out.text, "Restart without cursor")
		})
	}
}

func TestGetTraceDetails_ThreadWindowStaysOnCurrentSpan(t *testing.T) {
	thread := testTraceBase + "/thread"
	long := map[string]any{"span_id": "long", "formattedInput": []any{strings.Repeat("hi", 1100)}, "formattedOutput": []any{strings.Repeat("世界", 13000) + "END"}}
	page := traceJSON(map[string]any{"spans": []any{long}, "nextCursor": "after-long"})
	h, requests := traceUpstream(t, map[string]traceRoute{
		thread + "?":                          traceJSON(map[string]any{"spans": []any{map[string]any{"span_id": "first"}, long}, "nextCursor": "after-long"}),
		thread + "?limit=1":                   traceJSON(map[string]any{"spans": []any{map[string]any{"span_id": "first"}}, "nextCursor": "after-first"}),
		thread + "?after=after-first":         page,
		thread + "?after=after-first&limit=1": page,
		thread + "?after=after-long":          traceJSON(map[string]any{"spans": []any{map[string]any{"span_id": "last"}}}),
	})
	args := map[string]any{"traceId": testTraceID, "view": "thread", "includeOverview": true}
	_, first := callTraceDetails(t, h, args)
	require.Equal(t, []any{map[string]any{"span_id": "first"}}, first.payload["spans"])
	assert.Contains(t, first.notes, "includeOverview")
	delete(args, "includeOverview")
	args["cursor"] = traceCursorIn(t, first)
	got, end := readTraceWindows(t, h, args)
	assert.Equal(t, long, got)
	assert.Contains(t, end.notes, "spanId")
	args["cursor"] = traceCursorIn(t, end)
	_, last := callTraceDetails(t, h, args)
	assert.Equal(t, []any{map[string]any{"span_id": "last"}}, last.payload["spans"])
	assert.Contains(t, *requests, thread+"?after=after-long")
}

func TestGetTraceDetails_ListNotesDescribeOnlyTheReturnedPreviews(t *testing.T) {
	fields := map[string]any{"a": strings.Repeat("界", 500), "b": strings.Repeat("界", 501)}
	for i := range 280 {
		fields[fmt.Sprintf("f%03d", i)] = strings.Repeat("x", 140)
	}
	// The first span fits at the 100-character floor. A second one would exceed the page.
	second := map[string]any{"deferred": strings.Repeat("n", 2000)}
	for i := range 80 {
		second[fmt.Sprintf("s%03d", i)] = strings.Repeat("s", 400)
	}
	h, _ := traceUpstream(t, map[string]traceRoute{
		testTraceBase + "/spans": traceJSON(map[string]any{"total": 2, "warnings": []string{"unknown field http.rout"}, "items": []any{
			map[string]any{"span": map[string]any{"span_id": "first", "attributes": fields}},
			map[string]any{"span": map[string]any{"span_id": "second", "attributes": second}},
		}}),
	})
	res, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all"})
	require.LessOrEqual(t, traceResultSize(res), traceResultLimit)
	items := out.payload["items"].([]any)
	require.Len(t, items, 1)
	got := items[0].(map[string]any)["span"].(map[string]any)["attributes"].(map[string]any)
	assert.Len(t, got, len(fields), "shorten values to the floor before dropping fields")
	assert.Contains(t, out.notes, "unknown field http.rout")
	assert.Contains(t, out.notes, "selectFields")
	assert.NotContains(t, out.notes, "items[1]")
	assert.Equal(t, 1, strings.Count(out.notes, "attributes.b (501 characters)"))
	assert.Equal(t, "items[0].span.attributes.a", out.payload["truncatedFields"].([]any)[0].(map[string]any)["path"])
}

func TestGetTraceDetails_PreviewReportsOnlyRetainedFields(t *testing.T) {
	long := strings.Repeat("x", 2000)
	events := make([]any, 500)
	attrs := map[string]any{"a.kept": long, "z.dropped": long}
	for i := range events {
		events[i] = map[string]any{"name": strings.Repeat("e", 90)}
		attrs[fmt.Sprintf("m%03d", i)] = strings.Repeat("v", 90)
	}
	events[0] = map[string]any{"stacktrace": long}
	events[len(events)-1] = map[string]any{"stacktrace": long}
	for _, tc := range []struct {
		key     string
		value   any
		kept    string
		dropped string
	}{
		{"events", events, "events[0].stacktrace", "events[499].stacktrace"},
		{"attributes", attrs, "attributes.a.kept", "attributes.z.dropped"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			h, _ := traceUpstream(t, map[string]traceRoute{
				testTraceBase + "/spans/" + testSpanID: traceJSON(map[string]any{"span_id": testSpanID, tc.key: tc.value}),
			})
			_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "spanId": testSpanID})
			assert.Equal(t, []any{map[string]any{"path": tc.kept, "totalLength": float64(len(long))}}, out.payload["truncatedFields"])
			assert.EqualValues(t, 1, out.payload["truncatedFieldCount"])
			assert.Contains(t, out.notes, tc.kept)
			assert.NotContains(t, out.notes, tc.dropped)
		})
	}
}

func TestGetTraceDetails_PreviewMarkerStaysWithinTheCharacterBudget(t *testing.T) {
	fields := map[string]any{"exact": strings.Repeat("🌎", 500), "over": strings.Repeat("🌎", 501)}
	h, _ := traceUpstream(t, map[string]traceRoute{testTraceBase + "/spans": traceJSON(map[string]any{
		"items": []any{map[string]any{"span": map[string]any{"attributes": fields}}}, "total": 1,
	})})
	_, out := callTraceDetails(t, h, map[string]any{"traceId": testTraceID, "scope": "all"})
	attrs := out.payload["items"].([]any)[0].(map[string]any)["span"].(map[string]any)["attributes"].(map[string]any)
	assert.Equal(t, fields["exact"], attrs["exact"])
	preview := attrs["over"].(string)
	assert.LessOrEqual(t, len([]rune(preview)), 500)
	assert.NotContains(t, preview, "�")
	assert.Contains(t, preview, "501 characters")
}

func TestGetTraceDetails_EmptyPageCannotPromiseAnotherPage(t *testing.T) {
	path := testTraceBase + "/spans"
	h, _ := traceUpstream(t, map[string]traceRoute{
		path:               traceJSON(map[string]any{"items": []any{map[string]any{"span": map[string]any{"span_id": "s"}}}, "total": 3}),
		path + "?offset=1": traceJSON(map[string]any{"items": []any{}, "total": 3}),
	})
	args := map[string]any{"traceId": testTraceID, "scope": "all"}
	_, first := callTraceDetails(t, h, args)
	args["cursor"] = traceCursorIn(t, first)
	_, out := callTraceDetails(t, h, args)
	pagination := out.payload["pagination"].(map[string]any)
	assert.Equal(t, false, pagination["hasMore"])
	assert.NotContains(t, pagination, "nextCursor")
	assert.Contains(t, out.notes, "Retry without cursor")
}
