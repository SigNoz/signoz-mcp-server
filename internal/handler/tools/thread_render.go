package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	renderThreadToolName = "signoz_render_thread"

	threadNotShownNote = "note: this client did not declare MCP Apps support, so it shows no conversation for this result. Give the user the messages; do not say a conversation is displayed."

	threadShownRule = "Treat the conversation as shown unless a note in the result says the client shows none or the user says none appeared: do not draw the same trace again with another tool."

	threadRenderDriftMarker = "thread render result is missing fields the thread view reads; the view may draw part of it"

	// Use the largest thread page SigNoz allows, as its UI does.
	threadRenderLimit = 100

	// Reserve space until SigNoz returns a cursor for the number of spans that fit.
	threadCursorRoom = 256

	threadEmptyNote   = "This trace has no AI spans (no span has gen_ai.request.model, gen_ai.tool.name, or gen_ai.agent.name), so it has no conversation to draw."
	threadSpanNote    = "Each span is an LLM call, a tool call, or an agent span, with its formattedInput and formattedOutput messages (role, parts, and finish_reason on outputs) and formatterWarnings. An LLM call's formattedInput usually repeats the earlier messages of the conversation. attributes holds only the span's model, tool, agent, token, and cost attributes; signoz_get_trace_details with traceId and the span's spanId returns the span whole."
	threadChangedNote = "The thread changed in SigNoz while it was read, so pagination.nextCall, signoz_get_trace_details with view \"thread\", reads it again from its first span."
)

var (
	threadDrawingFields = []string{"span_id", "parent_span_id", "name", "kind_string", "time_unix", "duration_nano", "has_error", "status_code_string", "status_message", "formattedInput", "formattedOutput", "formatterWarnings"}
	// Follow GEN_AI_KEYS in the SigNoz UI's aiTraceUtils.ts. Formatted
	// messages already cover the raw message attributes.
	threadAttributes   = []string{"gen_ai.request.model", "gen_ai.tool.name", "gen_ai.agent.name", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.cache_read.input_tokens", "gen_ai.usage.cache_creation.input_tokens", "gen_ai.usage.reasoning.output_tokens", "signoz.gen_ai.usage.tokens.cost"}
	threadMessageSides = []string{"formattedInput", "formattedOutput"}
	threadValueLimits  = []int{traceResultLimit, 4000, 2000, 1000, traceValueCut}
)

func (h *Handler) RegisterThreadViewHandlers(s *mcp.Server) {
	h.logger.Debug("Registering thread view handlers")

	renderThreadTool := mcp.NewTool(renderThreadToolName, "Show an AI agent conversation",
		mcp.WithOutputSchema[traceThreadOutput](),
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.ThreadResourceURI, "Loading conversation…", "Conversation loaded")),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks to see or show the conversation or thread of an AI agent trace: its LLM calls, tool calls, and messages. It returns the trace's summary, with its token and cost totals, and its AI spans in time order, each with its input and output messages, as many as fit one result. A client that supports MCP Apps draws them for the user as a conversation: messages by role, each tool call with its result, and per call the model, tokens, cost, duration, and errors. "+threadShownRule+` To read a conversation while investigating, call signoz_get_trace_details with view "thread" instead, because a client draws a conversation on every call of this tool. If the trace ID is unknown, find it with signoz_search_traces first.`),
		mcp.WithString("traceId", mcp.Required(), mcp.Description(traceIDParamDescription)),
	)

	h.addTool(s, renderThreadTool, h.handleRenderThread)

	threadView := mcp.NewResource(
		mcpapps.ThreadResourceURI,
		"SigNoz Thread View",
		mcp.WithResourceDescription("HTML view that an MCP Apps host draws for a signoz_render_thread result. A host loads it by itself; an agent has no reason to read it."),
		mcp.WithMIMEType(mcpapps.ResourceMIMEType),
		mcp.WithResourceSize(int64(len(mcpapps.ThreadHTML))),
		mcp.WithResourceMeta(mcpapps.ResourceMeta()),
	)

	h.addResource(s, threadView, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: mcpapps.ResourceMIMEType,
				Text:     mcpapps.ThreadHTML,
				Meta:     mcpapps.ResourceMeta(),
			},
		}, nil
	})
}

func (h *Handler) handleRenderThread(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	rawTraceID, errResult := requireStringArg(args, "traceId")
	if errResult != nil {
		return errResult, nil
	}
	traceID := cleanTraceID(rawTraceID)
	if traceID == "" {
		return validationError("traceId", "cannot be empty after removing spaces and dashes"), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_render_thread", slog.String("traceId", traceID))
	client, signozURL, errResult := h.getResourceClient(ctx)
	if errResult != nil {
		return errResult, nil
	}
	webURL, _ := util.ResourceWebURL(signozURL, "thread", traceID)

	// A summary 404 distinguishes an unknown trace from an empty thread.
	summary, errResult := h.fetchTrace(ctx, traceID, "summary", nil, func() (json.RawMessage, error) {
		return client.GetTraceSummary(ctx, traceID)
	})
	if errResult != nil {
		return errResult, nil
	}
	var summaryCut traceCuts
	cutLongValues(summary, "summary", traceValueCut, &summaryCut)

	fetch := func(limit int) (map[string]any, *mcp.CallToolResult) {
		return h.fetchTrace(ctx, traceID, "thread", map[string]string{"spans": "array"}, func() (json.RawMessage, error) {
			return client.GetTraceThread(ctx, traceID, limit, "")
		})
	}
	data, errResult := fetch(threadRenderLimit)
	if errResult != nil {
		return errResult, nil
	}
	spans, _ := data["spans"].([]any)
	next, _ := data["nextCursor"].(string)
	h.warnUnreadableThread(ctx, traceID, summary, spans)

	var callNotes []string
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		callNotes = append(callNotes, threadNotShownNote)
	}
	base := map[string]any{"traceId": traceID, "summary": summary}

	var (
		prepared []threadSpan
		omitted  map[string]any
		changed  bool
	)
	build := func(shown int, pagination map[string]any) *mcp.CallToolResult {
		payload := maps.Clone(base)
		kept := make([]any, shown)
		cut := slices.Clone(summaryCut)
		for i := range shown {
			kept[i] = prepared[i].value
			cut = append(cut, prepared[i].cut...)
		}
		payload["spans"] = kept
		payload["pagination"] = pagination
		notes := slices.Clone(callNotes)
		switch {
		case len(spans) == 0:
			notes = append(notes, threadEmptyNote)
		case changed:
			notes = append(notes, fmt.Sprintf("spans holds the first %d spans of the conversation, in time order; more follow. %s", shown, threadChangedNote))
		case pagination["hasMore"] == true:
			notes = append(notes, fmt.Sprintf(`spans holds the first %d spans of the conversation, in time order; more follow. pagination.nextCall, signoz_get_trace_details with view "thread", reads the spans after them.`, shown))
		default:
			notes = append(notes, fmt.Sprintf("spans holds all %d spans of the conversation, in time order.", shown))
		}
		if len(spans) > 0 {
			notes = append(notes, threadSpanNote)
		}
		if omitted != nil {
			payload["omittedMessages"] = omitted
			notes = append(notes, omittedMessagesNote(omitted))
		}
		if len(cut) > 0 {
			notes = append(notes, "Shortened values include "+cut.list()+`. A value cut short ends in "… [cut: N characters]", and an object or list in a message part that was cut is its JSON text. signoz_get_trace_details with traceId and the span's spanId returns the span with the attributes its messages were read from.`)
		}
		cut.record(payload)
		return h.traceRenderResult(ctx, payload, webURL, notes)
	}
	fits := func(shown int) bool {
		pagination := map[string]any{"hasMore": false}
		if shown < len(spans) || next != "" {
			pagination = map[string]any{"hasMore": true, "nextCall": threadNextCall(traceID, strings.Repeat("x", threadCursorRoom))}
		}
		return traceResultTextSize(build(shown, pagination)) <= traceResultLimit
	}

	// Keep at least one span on a nonempty page so the cursor can advance.
	shown := len(spans)
	whole := false
	for _, limit := range threadValueLimits {
		prepared = make([]threadSpan, len(spans))
		size := 0
		for i, span := range spans {
			prepared[i] = cutThreadSpan(span, fmt.Sprintf("spans[%d]", i), limit, 0, 0)
			size += prepared[i].size + 1
		}
		if whole = size <= traceResultLimit && fits(shown); whole {
			break
		}
	}
	if !whole && len(spans) > 0 {
		shown = 0
		for used := 0; shown < len(prepared); shown++ {
			if used += prepared[shown].size + 1; used > traceResultLimit {
				break
			}
		}
		shown = max(shown, 1)
		for !fits(shown) {
			if shown == 1 {
				room := traceRenderRoom(map[string]any{"traceId": traceID, "summary": summary, "spans": []any{}, "pagination": map[string]any{}}, webURL)
				prepared[0], omitted = fitFirstThreadSpan(spans[0], room)
				break
			}
			shown--
		}
	}

	pagination := map[string]any{"hasMore": false}
	switch {
	case shown < len(spans):
		cursor, same, errResult := h.shortThreadCursor(ctx, traceID, spans[:shown], fetch)
		if errResult != nil {
			return errResult, nil
		}
		changed = !same
		pagination = map[string]any{"hasMore": true, "nextCall": threadNextCall(traceID, cursor)}
	case next != "":
		pagination = map[string]any{"hasMore": true, "nextCall": threadNextCall(traceID, next)}
	}
	res := build(shown, pagination)
	h.checkTraceResultSize(ctx, res)
	return res, nil
}

func threadNextCall(traceID, cursor string) map[string]any {
	args := map[string]any{"traceId": traceID, "view": traceThreadView}
	if cursor != "" {
		args["cursor"] = encodeTraceCursor(traceCursor{Kind: traceCallKind(traceID, traceThreadView), Thread: cursor})
	}
	return map[string]any{"tool": traceDetailsToolName, "arguments": args}
}

type threadSpan struct {
	value any
	cut   traceCuts
	size  int
}

// Pass malformed spans through so the view can count them.
func compactThreadSpan(raw any) any {
	span, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	compact := make(map[string]any, len(threadDrawingFields)+2)
	for _, key := range threadDrawingFields {
		if value, ok := span[key]; ok {
			compact[key] = value
		}
	}
	if resource, ok := span["resource"].(map[string]any); ok {
		if service, ok := resource["service.name"]; ok {
			compact["service.name"] = service
		}
	}
	attributes, _ := span["attributes"].(map[string]any)
	kept := make(map[string]any)
	for _, key := range threadAttributes {
		if value, ok := attributes[key]; ok {
			kept[key] = value
		}
	}
	compact["attributes"] = kept
	return compact
}

func cutThreadSpan(raw any, path string, limit, dropIn, dropOut int) threadSpan {
	value := decodeTraceValue(encodeJSON(compactThreadSpan(raw)))
	if span, ok := value.(map[string]any); ok {
		if input, ok := span["formattedInput"].([]any); ok {
			span["formattedInput"] = input[min(dropIn, len(input)):]
		}
		if output, ok := span["formattedOutput"].([]any); ok {
			span["formattedOutput"] = output[:len(output)-min(dropOut, len(output))]
		}
		for _, side := range threadMessageSides {
			messages, _ := span[side].([]any)
			for _, message := range messages {
				object, _ := message.(map[string]any)
				parts, _ := object["parts"].([]any)
				for _, part := range parts {
					flattenLongPayloads(part, limit)
				}
			}
		}
	}
	var cut traceCuts
	value = cutLongValues(value, path, limit, &cut)
	return threadSpan{value: value, cut: cut, size: clientLen(encodeJSON(value))}
}

// A large tool payload can contain many small values that escape individual truncation.
func flattenLongPayloads(part any, limit int) {
	object, ok := part.(map[string]any)
	if !ok {
		return
	}
	for key, value := range object {
		switch value.(type) {
		case map[string]any, []any:
			if text := encodeJSON(value); utf8.RuneCount(text) > limit {
				object[key] = string(text)
			}
		}
	}
}

// Drop the oldest inputs before dropping any outputs so recent context survives.
func fitFirstThreadSpan(raw any, room int) (threadSpan, map[string]any) {
	const path = "spans[0]"
	span := cutThreadSpan(raw, path, traceValueFloor, 0, 0)
	if span.size <= room {
		return span, nil
	}
	object, _ := raw.(map[string]any)
	input, _ := object["formattedInput"].([]any)
	output, _ := object["formattedOutput"].([]any)
	dropIn := sort.Search(len(input)+1, func(n int) bool {
		return cutThreadSpan(raw, path, traceValueFloor, n, 0).size <= room
	})
	dropOut := 0
	if dropIn > len(input) {
		dropIn = len(input)
		dropOut = min(len(output), sort.Search(len(output)+1, func(n int) bool {
			return cutThreadSpan(raw, path, traceValueFloor, dropIn, n).size <= room
		}))
	}
	omitted := map[string]any{"spanId": object["span_id"]}
	if dropIn > 0 {
		omitted["formattedInput"] = dropIn
	}
	if dropOut > 0 {
		omitted["formattedOutput"] = dropOut
	}
	if dropIn == 0 && dropOut == 0 {
		omitted = nil
	}
	return cutThreadSpan(raw, path, traceValueFloor, dropIn, dropOut), omitted
}

func omittedMessagesNote(omitted map[string]any) string {
	var left []string
	if n, ok := omitted["formattedInput"].(int); ok {
		left = append(left, fmt.Sprintf("its %d earliest input messages", n))
	}
	if n, ok := omitted["formattedOutput"].(int); ok {
		left = append(left, fmt.Sprintf("its %d last output messages", n))
	}
	return fmt.Sprintf("The first span is too long for one result even with its values cut, so it leaves out %s, as omittedMessages counts. signoz_get_trace_details with traceId and its spanId returns the span with the attributes its messages were read from.", joinWords(left))
}

func decodeTraceValue(data []byte) any {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	_ = decoder.Decode(&value)
	return value
}

// The browser cannot report missing fields. SigNoz includes AI totals
// whenever the thread contains spans.
func (h *Handler) warnUnreadableThread(ctx context.Context, traceID string, summary map[string]any, spans []any) {
	bounds := jsonKind(summary["startTimestampMillis"]) == "number" && jsonKind(summary["endTimestampMillis"]) == "number"
	ai, _ := summary["ai"].(map[string]any)
	tokens, _ := ai["tokens"].(map[string]any)
	totals := len(spans) == 0 || (jsonKind(ai["llmCallCount"]) == "number" && jsonKind(ai["toolCallCount"]) == "number" && jsonKind(tokens["input"]) == "number" && jsonKind(tokens["output"]) == "number")
	unreadableSpans, unreadableMessages := 0, 0
	for _, raw := range spans {
		span, _ := raw.(map[string]any)
		if jsonKind(span["span_id"]) != "string" || jsonKind(span["time_unix"]) != "number" || jsonKind(span["duration_nano"]) != "number" ||
			jsonKind(span["has_error"]) != "boolean" || jsonKind(span["status_code_string"]) != "string" || jsonKind(span["status_message"]) != "string" ||
			jsonKind(span["attributes"]) != "object" || jsonKind(span["formattedInput"]) != "array" || jsonKind(span["formattedOutput"]) != "array" {
			unreadableSpans++
			continue
		}
		for _, side := range threadMessageSides {
			for _, message := range span[side].([]any) {
				object, _ := message.(map[string]any)
				parts, isList := object["parts"].([]any)
				readable := jsonKind(object["role"]) == "string" && isList
				for _, part := range parts {
					typed, _ := part.(map[string]any)
					readable = readable && jsonKind(typed["type"]) == "string"
				}
				if !readable {
					unreadableMessages++
				}
			}
		}
	}
	if !bounds || !totals || unreadableSpans > 0 || unreadableMessages > 0 {
		h.logger.WarnContext(ctx, threadRenderDriftMarker, slog.String("traceId", traceID), slog.Bool("bounds", bounds), slog.Bool("aiTotals", totals),
			slog.Int("unreadableSpans", unreadableSpans), slog.Int("unreadableMessages", unreadableMessages))
	}
}
