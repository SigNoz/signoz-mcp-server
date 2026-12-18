package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// aiSummary is the recorded trace summary with the ai totals SigNoz adds when
// any span carries a gen_ai key (GettableTraceSummary in trace_summary.go).
func aiSummary(t *testing.T) traceRoute {
	t.Helper()
	summary := fixtureData(t, "summary.json")
	summary["ai"] = map[string]any{"llmCallCount": 1, "toolCallCount": 0, "tokens": map[string]any{"input": 812, "output": 41, "cacheRead": 0, "cacheWrite": 0, "reasoning": 0}}
	return traceJSON(summary)
}

func renderThread(t *testing.T, server *mcp.Server, ctx any, args map[string]any) (*mcp.CallToolResult, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	base := testCtx()
	if withSupport, ok := ctx.(mcpapps.Support); ok {
		base = mcpapps.WithSupport(base, withSupport)
	}
	result := callTool(util.SetSigNozURL(base, "https://signoz.example.com"), t, server, renderThreadToolName, string(raw))
	if result.IsError {
		return result, nil
	}
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	return result, payload
}

// threadMessage is one message as SigNoz formats it: a role and its parts.
func threadMessage(role string, parts ...map[string]any) map[string]any {
	list := make([]any, len(parts))
	for i, part := range parts {
		list[i] = part
	}
	return map[string]any{"role": role, "parts": list}
}

func threadSpanIDs(spans any) []string {
	var ids []string
	for _, span := range spans.([]any) {
		ids = append(ids, span.(map[string]any)["span_id"].(string))
	}
	return ids
}

func textPart(content string) map[string]any {
	return map[string]any{"type": "text", "content": content}
}

// threadSpanOf is a thread span as SigNoz returns it, with every attribute.
func threadSpanOf(id, name string, input, output []any) map[string]any {
	return map[string]any{
		"span_id": id, "trace_id": testTraceID, "parent_span_id": "root", "name": name, "kind_string": "Client",
		"time_unix": 1795684155621, "duration_nano": 1000000, "has_error": false, "status_code_string": "Ok", "status_message": "",
		"resource":   map[string]any{"service.name": "support-agent", "service.version": "1.8.2"},
		"attributes": map[string]any{"gen_ai.request.model": "gpt-4o", "gen_ai.input.messages": "[...]"},
		"events":     []any{}, "references": []any{},
		"formattedInput": input, "formattedOutput": output, "formatterWarnings": []any{},
	}
}

// With traceId alone, the result holds SigNoz's summary with its AI totals and
// the conversation's spans in time order, each with its messages and the
// attributes the view reads. The spans after them are one
// signoz_get_trace_details call away, with a cursor that tool takes.
func TestRenderThread_DrawsTheConversationOfATrace(t *testing.T) {
	server, requests, logs := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": aiSummary(t),
		testTraceBase + "/thread":  traceFixture(t, "thread.json"),
	})

	// A traceparent header is read as the trace it names, as on the other trace tools.
	result, payload := renderThread(t, server, nil, map[string]any{"traceId": "00-" + testTraceID + "-00f067aa0ba902b7-01", "searchContext": "show me the agent conversation"})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/thread?limit=100"}, *requests)
	require.Equal(t, testTraceID, payload["traceId"])
	require.EqualValues(t, 812, payload["summary"].(map[string]any)["ai"].(map[string]any)["tokens"].(map[string]any)["input"])
	// The link opens the trace on its Thread tab, where SigNoz draws this conversation.
	require.Equal(t, "https://signoz.example.com/trace/"+testTraceID+"?tab=thread", payload["webUrl"])
	require.Empty(t, logs.String(), "a result the view reads logged a warning")

	spans := payload["spans"].([]any)
	require.Len(t, spans, 2)
	recorded := fixtureData(t, "thread.json")["spans"].([]any)[1].(map[string]any)
	// The LLM call keeps what a conversation card shows: its messages, model, and tokens, and nothing else.
	requireJSONEqual(t, `{
		"span_id":"08be8b22ee174b3b","parent_span_id":"7be8e12fce5c4dd9","name":"chat gpt-4o","kind_string":"Client","service.name":"support-agent",
		"time_unix":1795684405631,"duration_nano":1900000000,"has_error":false,"status_code_string":"Ok","status_message":"",
		"attributes":{"gen_ai.request.model":"gpt-4o","gen_ai.usage.input_tokens":812,"gen_ai.usage.output_tokens":41},
		"formattedInput":`+mustJSON(t, recorded["formattedInput"])+`,"formattedOutput":`+mustJSON(t, recorded["formattedOutput"])+`,"formatterWarnings":[]}`, spans[1])
	require.Equal(t, "support-agent", spans[0].(map[string]any)["attributes"].(map[string]any)["gen_ai.agent.name"])

	notes := structuredNotes(t, result)
	require.Contains(t, notes, `spans holds the first 2 spans of the conversation, in time order; more follow. pagination.nextCall, signoz_get_trace_details with view "thread", reads the spans after them.`)
	require.Contains(t, notes, threadSpanNote)
	require.Contains(t, allTextBlocks(result), threadSpanNote)

	// SigNoz has more spans: the next call reads them through the details tool, from SigNoz's own cursor.
	pagination := payload["pagination"].(map[string]any)
	require.Equal(t, true, pagination["hasMore"])
	next := pagination["nextCall"].(map[string]any)
	require.Equal(t, traceDetailsToolName, next["tool"])
	*requests = nil
	read := callTool(testCtx(), t, server, traceDetailsToolName, mustJSON(t, next["arguments"]))
	require.False(t, read.IsError, allTextBlocks(read))
	require.Equal(t, []string{testTraceBase + "/thread?after=" + fixtureData(t, "thread.json")["nextCursor"].(string)}, *requests)

	// Without a SigNoz address for the tenant there is no link, and the conversation still comes back.
	bare := callTool(testCtx(), t, server, renderThreadToolName, `{"traceId":"`+testTraceID+`"}`)
	require.False(t, bare.IsError, allTextBlocks(bare))
	var unlinked map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, bare)), &unlinked))
	require.NotContains(t, unlinked, "webUrl")
	require.Len(t, unlinked["spans"], 2)
}

// Every span of a result is whole: long message values are cut, not whole
// messages or spans, and a large tool payload is cut as its JSON text. The
// spans that do not fit start the next call, which SigNoz gives a cursor for.
func TestRenderThread_KeepsWholeSpansAndCutsLongValues(t *testing.T) {
	spans := make([]any, 30)
	for i := range spans {
		input := make([]any, 6)
		for j := range input {
			input[j] = threadMessage("user", textPart(strings.Repeat("m", 1050)))
		}
		rows := make([]any, 300)
		for j := range rows {
			rows[j] = map[string]any{"sku": fmt.Sprintf("sku-%03d", j)}
		}
		output := []any{
			threadMessage("assistant", map[string]any{"type": "tool_call", "id": fmt.Sprintf("call_%d", i), "name": "lookup", "arguments": map[string]any{"rows": rows}}),
		}
		spans[i] = threadSpanOf(fmt.Sprintf("s%02d", i), "chat gpt-4o", input, output)
	}
	thread := testTraceBase + "/thread"
	routes := map[string]traceRoute{
		testTraceBase + "/summary": aiSummary(t),
		thread + "?limit=100":      traceJSON(map[string]any{"spans": spans}),
		thread:                     traceJSON(map[string]any{"spans": []any{}}),
	}
	// SigNoz's cursor after a shorter page names the last span on it, and reading after it returns the spans that
	// follow (two, which fit the details tool's page whole).
	for n := 1; n < len(spans); n++ {
		routes[fmt.Sprintf("%s?limit=%d", thread, n)] = traceJSON(map[string]any{"spans": spans[:n], "nextCursor": fmt.Sprintf("after-s%02d", n-1)})
		routes[fmt.Sprintf("%s?after=after-s%02d", thread, n-1)] = traceJSON(map[string]any{"spans": spans[n:min(n+2, len(spans))]})
	}
	server, requests, _ := renderTraceServer(t, routes)

	result, payload := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit, "the whole result, notes included, as a client counts it")
	kept := payload["spans"].([]any)
	require.NotEmpty(t, kept)
	require.Less(t, len(kept), len(spans))
	// SigNoz is asked again for only the spans kept, so its cursor starts after the last of them.
	require.Equal(t, []string{testTraceBase + "/summary?", thread + "?limit=100", fmt.Sprintf("%s?limit=%d", thread, len(kept))}, *requests)
	for i, raw := range kept {
		span := raw.(map[string]any)
		require.Equal(t, fmt.Sprintf("s%02d", i), span["span_id"])
		input := span["formattedInput"].([]any)
		require.Len(t, input, 6, "a span keeps every message")
		text := input[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["content"].(string)
		require.True(t, strings.HasSuffix(text, "… [cut: 1050 characters]"), text)
		require.LessOrEqual(t, len([]rune(text)), traceValueCut)
		arguments := span["formattedOutput"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any)["arguments"]
		require.IsType(t, "", arguments, "a large tool payload is cut as its JSON text")
		require.True(t, strings.HasPrefix(arguments.(string), `{"rows":[{"sku":"sku-000"}`), arguments)
	}
	require.EqualValues(t, len(kept)*7, payload["truncatedFieldCount"])
	require.Contains(t, mustJSON(t, payload["truncatedFields"]), `"path":"spans[0].formattedInput[0].parts[0].content","totalLength":1050`)

	*requests = nil
	next := payload["pagination"].(map[string]any)["nextCall"].(map[string]any)
	read := callTool(testCtx(), t, server, traceDetailsToolName, mustJSON(t, next["arguments"]))
	require.False(t, read.IsError, allTextBlocks(read))
	require.Equal(t, []string{fmt.Sprintf("%s?after=after-s%02d", thread, len(kept)-1)}, *requests)
	var rest map[string]any
	require.NoError(t, json.Unmarshal([]byte(textContent(t, read)), &rest))
	require.Equal(t, []string{fmt.Sprintf("s%02d", len(kept)), fmt.Sprintf("s%02d", len(kept)+1)}, threadSpanIDs(rest["spans"]), "the next call starts at the first span the render left out")
}

// A conversation that fits one result keeps its messages whole: values are cut
// only as far as the spans need to fit, down to the cut of the other trace results.
func TestRenderThread_KeepsMessagesWholeWhenTheConversationFits(t *testing.T) {
	long := strings.Repeat("a long answer. ", 200)
	input := make([]any, 64)
	for i := range input {
		input[i] = threadMessage("user", textPart(strings.Repeat("q", 480)))
	}
	for _, tc := range []struct {
		name  string
		spans []any
	}{
		{"a message longer than the usual cut", []any{threadSpanOf("s00", "chat gpt-4o", []any{threadMessage("user", textPart("hello"))}, []any{threadMessage("assistant", textPart(long))})}},
		{"one span that nearly fills the result", []any{threadSpanOf("s00", "chat gpt-4o", input, []any{})}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, _ := renderTraceServer(t, map[string]traceRoute{
				testTraceBase + "/summary": aiSummary(t),
				testTraceBase + "/thread":  traceJSON(map[string]any{"spans": tc.spans}),
			})

			result, payload := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
			span := payload["spans"].([]any)[0].(map[string]any)
			want := tc.spans[0].(map[string]any)
			require.Equal(t, mustJSON(t, want["formattedInput"]), mustJSON(t, span["formattedInput"]))
			require.Equal(t, mustJSON(t, want["formattedOutput"]), mustJSON(t, span["formattedOutput"]))
			require.NotContains(t, payload, "truncatedFields")
			require.NotContains(t, payload, "omittedMessages")
		})
	}
}

// A first span too long for one result even with its values cut keeps its
// latest messages: its earliest input messages are left out and counted, so
// the result still holds a span the view can draw.
func TestRenderThread_CutsAFirstSpanTooLongForOneResult(t *testing.T) {
	input := make([]any, 900)
	for i := range input {
		input[i] = threadMessage("user", textPart(fmt.Sprintf("message %03d %s", i, strings.Repeat("x", 120))))
	}
	answer := []any{threadMessage("assistant", textPart("the answer"))}
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": aiSummary(t),
		testTraceBase + "/thread":  traceJSON(map[string]any{"spans": []any{threadSpanOf("long", "chat gpt-4o", input, answer)}}),
	})

	result, payload := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	span := payload["spans"].([]any)[0].(map[string]any)
	kept := span["formattedInput"].([]any)
	omitted := payload["omittedMessages"].(map[string]any)
	require.Equal(t, "long", omitted["spanId"])
	require.EqualValues(t, len(input)-len(kept), omitted["formattedInput"])
	require.NotContains(t, omitted, "formattedOutput")
	last := kept[len(kept)-1].(map[string]any)["parts"].([]any)[0].(map[string]any)["content"].(string)
	require.True(t, strings.HasPrefix(last, "message 899"), "the latest messages stay: %s", last)
	require.Equal(t, mustJSON(t, answer), mustJSON(t, span["formattedOutput"]))
	require.Contains(t, structuredNotes(t, result), fmt.Sprintf("The first span is too long for one result even with its values cut, so it leaves out its %d earliest input messages, as omittedMessages counts. signoz_get_trace_details with traceId and its spanId returns the span with the attributes its messages were read from.", len(input)-len(kept)))
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
}

// A trace without AI spans has no conversation: a successful result that says
// so, as signoz_get_trace_details returns an empty thread for it.
func TestRenderThread_SaysWhenATraceHasNoAISpans(t *testing.T) {
	server, requests, logs := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": traceFixture(t, "summary.json"),
		testTraceBase + "/thread":  traceJSON(map[string]any{"spans": []any{}}),
	})

	result, payload := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, []any{}, payload["spans"])
	require.Equal(t, map[string]any{"hasMore": false}, payload["pagination"])
	require.Equal(t, []string{threadEmptyNote}, structuredNotes(t, result))
	require.Equal(t, []string{testTraceBase + "/summary?", testTraceBase + "/thread?limit=100"}, *requests)
	require.Empty(t, logs.String(), "a summary without ai totals is expected when the thread is empty")
}

// SigNoz's errors reach the caller as they do on signoz_get_trace_details:
// the summary is read first, so an unknown trace is NOT_FOUND and nothing more
// is asked; a 401 or 403 on either route is the coded upstream error.
func TestRenderThread_ReportsSigNozErrorsAsTheDetailsToolDoes(t *testing.T) {
	forbidden := traceRoute{http.StatusForbidden, `{"status":"error","error":{"code":"forbidden","message":"this key cannot read traces"}}`}
	unauthorized := traceRoute{http.StatusUnauthorized, `{"status":"error","error":{"code":"unauthenticated","message":"invalid api key"}}`}
	notFound := traceFixture(t, "not_found.json")
	notFound.status = http.StatusNotFound
	for _, tc := range []struct {
		name         string
		summary      traceRoute
		thread       traceRoute
		wantCode     string
		wantRequests []string
	}{
		{"a trace SigNoz does not know", notFound, traceFixture(t, "thread.json"), "NOT_FOUND", []string{testTraceBase + "/summary?"}},
		{"SigNoz refuses the key", forbidden, traceFixture(t, "thread.json"), "PERMISSION_DENIED", []string{testTraceBase + "/summary?"}},
		{"SigNoz does not know the key", unauthorized, traceFixture(t, "thread.json"), "UNAUTHORIZED", []string{testTraceBase + "/summary?"}},
		{"SigNoz refuses the thread", aiSummary(t), forbidden, "PERMISSION_DENIED", []string{testTraceBase + "/summary?", testTraceBase + "/thread?limit=100"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests, _ := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": tc.summary, testTraceBase + "/thread": tc.thread})

			drawn, _ := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

			require.True(t, drawn.IsError, allTextBlocks(drawn))
			require.Equal(t, tc.wantCode, resultCode(t, drawn))
			require.Equal(t, tc.wantRequests, *requests)
		})
	}

	// The same codes as the details tool gives for the same answer.
	server, _, _ := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": notFound})
	drawn, _ := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})
	read := callTool(testCtx(), t, server, traceDetailsToolName, `{"traceId":"`+testTraceID+`"}`)
	require.Equal(t, resultCode(t, read), resultCode(t, drawn))
}

// A late span can change the thread between the page and the shorter page:
// no cursor is safe then, so the next call reads the thread from its start.
func TestRenderThread_ReadsAgainFromTheStartWhenTheThreadChangesWhileRead(t *testing.T) {
	spans := make([]any, 12)
	for i := range spans {
		input := make([]any, 8)
		for j := range input {
			input[j] = threadMessage("user", textPart(strings.Repeat("q", 480)))
		}
		spans[i] = threadSpanOf(fmt.Sprintf("s%02d", i), "chat gpt-4o", input, []any{})
	}
	thread := testTraceBase + "/thread"
	late := threadSpanOf("late", "chat gpt-4o", []any{}, []any{})
	server, _, _ := renderTraceServer(t, map[string]traceRoute{
		testTraceBase + "/summary": aiSummary(t),
		thread + "?limit=100":      traceJSON(map[string]any{"spans": spans}),
		thread:                     traceJSON(map[string]any{"spans": append([]any{late}, spans...), "nextCursor": "stale"}),
	})

	result, payload := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

	require.False(t, result.IsError, allTextBlocks(result))
	require.Less(t, len(payload["spans"].([]any)), len(spans))
	pagination := payload["pagination"].(map[string]any)
	require.Equal(t, true, pagination["hasMore"])
	require.Equal(t, map[string]any{"traceId": testTraceID, "view": "thread"}, pagination["nextCall"].(map[string]any)["arguments"])
	// One note, which says the call reads again, not that it reads on.
	notes := structuredNotes(t, result)
	require.Contains(t, notes, fmt.Sprintf("spans holds the first %d spans of the conversation, in time order; more follow. %s", len(payload["spans"].([]any)), threadChangedNote))
	require.NotContains(t, strings.Join(notes, "\n"), "reads the spans after them")
}

func TestRenderThread_SaysWhenTheClientShowsNoConversation(t *testing.T) {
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
				testTraceBase + "/summary": aiSummary(t),
				testTraceBase + "/thread":  traceFixture(t, "thread.json"),
			})

			result, payload := renderThread(t, server, tc.support, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			if tc.wantNote {
				require.Contains(t, allTextBlocks(result), threadNotShownNote)
				require.Contains(t, structuredNotes(t, result), threadNotShownNote, "a client that reads only structured content is not told no conversation is shown")
			} else {
				require.NotContains(t, allTextBlocks(result), "MCP Apps")
			}
			require.Len(t, payload["spans"], 2, "the spans are in the result either way")
		})
	}
}

// The view runs in the user's browser and cannot report a result it could not
// read, so the server logs one; the result still goes out.
func TestRenderThread_WarnsWhenTheViewCannotReadTheResult(t *testing.T) {
	recorded := fixtureData(t, "thread.json")
	withSpan := func(change func(span map[string]any)) traceRoute {
		data := fixtureData(t, "thread.json")
		change(data["spans"].([]any)[1].(map[string]any))
		return traceJSON(data)
	}
	noEnd := fixtureData(t, "summary.json")
	delete(noEnd, "endTimestampMillis")
	for _, tc := range []struct {
		name     string
		summary  traceRoute
		thread   traceRoute
		wantWarn bool
	}{
		{"recorded responses", aiSummary(t), traceJSON(recorded), false},
		{"a summary without the trace's end", traceJSON(noEnd), traceJSON(recorded), true},
		{"AI spans and a summary without ai totals", traceFixture(t, "summary.json"), traceJSON(recorded), true},
		{"AI totals without their token counts", traceJSON(func() map[string]any {
			summary := fixtureData(t, "summary.json")
			summary["ai"] = map[string]any{"llmCallCount": 1, "toolCallCount": 0, "tokens": map[string]any{}}
			return summary
		}()), traceJSON(recorded), true},
		{"a span without its error flag", aiSummary(t), withSpan(func(span map[string]any) { delete(span, "has_error") }), true},
		{"a span without its attributes", aiSummary(t), withSpan(func(span map[string]any) { delete(span, "attributes") }), true},
		{"a span without its input messages", aiSummary(t), withSpan(func(span map[string]any) { delete(span, "formattedInput") }), true},
		{"a message without its role", aiSummary(t), withSpan(func(span map[string]any) {
			delete(span["formattedInput"].([]any)[0].(map[string]any), "role")
		}), true},
		{"a part without its type", aiSummary(t), withSpan(func(span map[string]any) {
			delete(span["formattedOutput"].([]any)[0].(map[string]any)["parts"].([]any)[0].(map[string]any), "type")
		}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _, logs := renderTraceServer(t, map[string]traceRoute{testTraceBase + "/summary": tc.summary, testTraceBase + "/thread": tc.thread})

			result, _ := renderThread(t, server, nil, map[string]any{"traceId": testTraceID})

			require.False(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.wantWarn, strings.Contains(logs.String(), threadRenderDriftMarker), logs.String())
		})
	}
}
