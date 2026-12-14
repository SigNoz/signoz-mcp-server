package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	renderTraceToolName  = "signoz_render_trace"
	traceDetailsToolName = "signoz_get_trace_details"

	// traceNotShownNote is chartNotShownNote for the waterfall: it goes only on
	// a result for a client that declared capabilities without MCP Apps.
	traceNotShownNote = "note: this client did not declare MCP Apps support, so it shows no trace waterfall for this result. Give the user the spans; do not say a waterfall is displayed."

	// traceShownRule is chartShownRule for the waterfall, in the description
	// for the same reason: the model cannot see whether the host drew it.
	traceShownRule = "Treat the waterfall as shown unless a note in the result says the client shows none or the user says none appeared: do not draw the same trace again with another tool."

	renderTraceSpanIDParamDescription = "A span ID of the trace to center the waterfall on, such as a failing or slow span from signoz_get_trace_details or a log line. The waterfall opens on that span, with its parents up to the root and the spans below it. Omit it to draw the trace from its root."

	// traceRenderDriftMarker is the static log marker for a trace result the
	// waterfall view cannot read; grep it in production logs.
	traceRenderDriftMarker = "trace render result is missing fields the trace view reads; the view may draw part of it"

	// traceRenderListLimit is the page asked of a span list. The size budget
	// decides how many of them the result keeps, which is fewer for most traces.
	traceRenderListLimit = 100
	// traceRenderAncestorLimit asks for a span's whole chain of parents: SigNoz's largest page.
	traceRenderAncestorLimit = 1000
	// traceRenderPaginationRoom is kept for pagination.nextCall, added after the spans are fitted.
	traceRenderPaginationRoom = 512
)

// RegisterTraceViewHandlers registers signoz_render_trace and the MCP Apps
// view that draws its result as a waterfall. Like the chart tools, it is the
// only tool linked to its view: a host mounts the view on every call of a
// linked tool, so signoz_get_trace_details stays unlinked.
func (h *Handler) RegisterTraceViewHandlers(s *mcp.Server) {
	h.logger.Debug("Registering trace view handlers")

	renderTraceTool := mcp.NewTool(renderTraceToolName,
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.TraceResourceURI)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks to see, show, or visualize one trace, such as its waterfall or span timeline, or the part of it around one span. It returns the trace's summary and its spans in tree order from the root, as many as fit one result; with spanId, that span's parents, the span with its attributes and events, and the spans below it. A client that supports MCP Apps draws them for the user as a waterfall: one bar per span in the parent-child tree, placed by start time and duration, with errors marked. "+traceShownRule+" To read a trace's spans while investigating, call signoz_get_trace_details instead, because a client draws a waterfall on every call of this tool. If the trace ID is unknown, find it with signoz_search_traces first."),
		mcp.WithString("traceId", mcp.Required(), mcp.Description(traceIDParamDescription)),
		mcp.WithString("spanId", mcp.Description(renderTraceSpanIDParamDescription)),
	)

	h.addTool(s, renderTraceTool, h.handleRenderTrace)

	traceView := mcp.NewResource(
		mcpapps.TraceResourceURI,
		"SigNoz Trace View",
		mcp.WithResourceDescription("HTML view that an MCP Apps host draws for a signoz_render_trace result. A host loads it by itself; an agent has no reason to read it."),
		mcp.WithMIMEType(mcpapps.ResourceMIMEType),
		mcp.WithResourceSize(int64(len(mcpapps.TraceHTML))),
		mcp.WithResourceMeta(mcpapps.ResourceMeta()),
	)

	h.addResource(s, traceView, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: mcpapps.ResourceMIMEType,
				Text:     mcpapps.TraceHTML,
				Meta:     mcpapps.ResourceMeta(),
			},
		}, nil
	})
}

// handleRenderTrace reads one trace through the trace detail routes that
// signoz_get_trace_details reads, within its size budget: the summary, then
// the spans from the root in tree order, or with spanId the span, its parents,
// and the spans below it.
func (h *Handler) handleRenderTrace(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
	spanID, errResult := optionalStringArg(args, "spanId")
	if errResult != nil {
		return errResult, nil
	}
	spanID = strings.TrimSpace(spanID)

	h.logger.DebugContext(ctx, "Tool called: signoz_render_trace", slog.String("traceId", traceID), slog.String("spanId", spanID))
	client, base, errResult := h.getResourceClient(ctx)
	if errResult != nil {
		return errResult, nil
	}
	webURL, _ := util.ResourceWebURL(base, "trace", traceID)

	// The summary first: as on signoz_get_trace_details, its 404 is an unknown trace.
	summary, errResult := h.fetchTrace(ctx, traceID, "summary", nil, func() (json.RawMessage, error) {
		return client.GetTraceSummary(ctx, traceID)
	})
	if errResult != nil {
		return errResult, nil
	}
	var notes []string
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		notes = append(notes, traceNotShownNote)
	}
	if spanID == "" {
		return h.renderTraceFromRoot(ctx, client, traceID, summary, webURL, notes), nil
	}
	return h.renderTraceAroundSpan(ctx, client, traceID, spanID, summary, webURL, notes), nil
}

func (h *Handler) renderTraceFromRoot(ctx context.Context, client signozclient.Client, traceID string, summary map[string]any, webURL string, notes []string) *mcp.CallToolResult {
	list, errResult := h.fetchTrace(ctx, traceID, "spans", map[string]string{"items": "array", "total": "number"}, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, traceID, "", "", "", "", nil, 0, traceRenderListLimit)
	})
	if errResult != nil {
		return errResult
	}
	total, _, _ := looseInt(list["total"])
	payload := map[string]any{"summary": summary, "total": total}
	items, _ := list["items"].([]any)
	shown, cut, fitNotes, _ := fitTraceItems(items, "items", traceRenderRoom(payload, webURL))
	payload["items"] = shown

	more := int64(len(shown)) < total
	payload["pagination"] = traceRenderPagination(more, map[string]any{"traceId": traceID, "scope": traceScopeAll}, len(shown))
	if more {
		notes = append(notes, fmt.Sprintf("items holds %d of the trace's %d spans, in tree order from the root; the rest are not loaded. pagination.nextCall lists the spans that follow. To draw the spans below one span, call signoz_render_trace with its spanId.", len(shown), total))
	} else {
		notes = append(notes, fmt.Sprintf("items holds all %d spans of the trace, in tree order from the root.", total))
	}
	notes = append(notes, traceRenderCommonNotes(summary, cut, fitNotes)...)
	h.warnUnreadableRender(ctx, traceID, summary, shown)
	return h.traceResult(ctx, payload, webURL, notes)
}

func (h *Handler) renderTraceAroundSpan(ctx context.Context, client signozclient.Client, traceID, spanID string, summary map[string]any, webURL string, notes []string) *mcp.CallToolResult {
	// After the summary the trace exists, so a 404 on a span route is the span.
	fetch := func(route string, required map[string]string, call func() (json.RawMessage, error)) (map[string]any, *mcp.CallToolResult) {
		var failed error
		data, errResult := h.fetchTrace(ctx, traceID, route, required, func() (json.RawMessage, error) {
			body, err := call()
			failed = err
			return body, err
		})
		var status *signozclient.HTTPStatusError
		if errResult != nil && errors.As(failed, &status) && status.StatusCode == http.StatusNotFound {
			return nil, validationErrorf("spanId", "%q is not a span of trace %s. Find its span IDs with signoz_get_trace_details, or omit spanId to draw the trace from its root", spanID, traceID)
		}
		return data, errResult
	}
	span, errResult := fetch("span", nil, func() (json.RawMessage, error) {
		return client.GetTraceSpan(ctx, traceID, spanID)
	})
	if errResult != nil {
		return errResult
	}
	listed := map[string]string{"items": "array", "total": "number"}
	ancestors, errResult := fetch("spans", listed, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, traceID, spanID, "ancestors", "", "", nil, 0, traceRenderAncestorLimit)
	})
	if errResult != nil {
		return errResult
	}
	below, errResult := fetch("spans", listed, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, traceID, spanID, "descendants", "", "", nil, 0, traceRenderListLimit)
	})
	if errResult != nil {
		return errResult
	}

	ancestorTotal, _, _ := looseInt(ancestors["total"])
	total, _, _ := looseInt(below["total"])
	payload := map[string]any{"summary": summary, "spanId": spanID, "total": total}
	room := traceRenderRoom(payload, webURL)

	// The span takes up to a third of the room, its parents up to half of the
	// rest, and the spans below it whatever is left.
	var cut traceCuts
	var fitNotes []string
	original := encodeJSON(span)
	if clientLen(original) > room/3 {
		cut, fitNotes = fitTraceSpan(span, "span", original, room/3, traceValueCut)
		fitNotes = append(fitNotes, "span is shortened to fit; signoz_get_trace_details with traceId and spanId returns it whole.")
	}
	payload["span"] = span
	room -= clientLen(encodeJSON(span))

	// SigNoz lists the parent first. The nearest parents are kept when the chain
	// is too long, and the result lists them from the top down.
	parentItems, _ := ancestors["items"].([]any)
	parents, parentCut, parentNotes, _ := fitTraceItems(parentItems, "ancestors", room/2)
	slices.Reverse(parents)
	payload["ancestors"] = parents
	room -= clientLen(encodeJSON(parents))

	items, _ := below["items"].([]any)
	shown, itemCut, itemNotes, _ := fitTraceItems(items, "items", room)
	payload["items"] = shown
	cut = append(append(cut, parentCut...), itemCut...)
	fitNotes = append(append(fitNotes, parentNotes...), itemNotes...)

	more := int64(len(shown)) < total
	payload["pagination"] = traceRenderPagination(more, map[string]any{"traceId": traceID, "spanId": spanID, "scope": "descendants"}, len(shown))
	holds := fmt.Sprintf("items %d of the %d spans below it, in tree order", len(shown), total)
	if total == 0 {
		holds = "items is empty: no span is below it"
	}
	words := fmt.Sprintf("span holds span %s with its attributes and events, ancestors its parents from the root down, and %s. Spans beside this path are not loaded; the trace has %v spans.", spanID, holds, summary["totalSpansCount"])
	if int64(len(parents)) < ancestorTotal {
		words += fmt.Sprintf(" ancestors holds the nearest %d of its %d parents; the ones above them are not loaded.", len(parents), ancestorTotal)
	}
	if more {
		words += " pagination.nextCall lists the spans below it that are not loaded."
	}
	notes = append(notes, words)
	notes = append(notes, traceRenderCommonNotes(summary, cut, fitNotes)...)
	h.warnUnreadableRender(ctx, traceID, summary, append(slices.Clone(parents), shown...))
	return h.traceResult(ctx, payload, webURL, notes)
}

// traceRenderRoom is what is left of the size budget for spans after the rest
// of the payload and its link. traceNoteRoom holds the notes.
func traceRenderRoom(payload map[string]any, webURL string) int {
	return traceResultLimit - traceNoteRoom - traceRenderPaginationRoom - clientLen(encodeJSON(payload)) - clientLen([]byte(webURL))
}

// traceRenderPagination says whether a list goes on, and the
// signoz_get_trace_details call that reads the rest: arguments parsed by that
// tool's parser and a cursor made by its list plan, so the tool accepts it.
func traceRenderPagination(more bool, next map[string]any, offset int) map[string]any {
	pagination := map[string]any{"hasMore": more}
	if !more {
		return pagination
	}
	call, errResult := parseTraceDetailsCall(next)
	if errResult != nil {
		return pagination
	}
	_, _, kind := traceListPlan(call)
	next["cursor"] = encodeTraceCursor(traceCursor{Kind: kind, Offset: offset})
	pagination["nextCall"] = map[string]any{"tool": traceDetailsToolName, "arguments": next}
	return pagination
}

// traceRenderCommonNotes are the notes of either kind of result: what a
// listed span leaves out, a parent SigNoz has no record of, and cut values.
func traceRenderCommonNotes(summary map[string]any, cut traceCuts, fitNotes []string) []string {
	notes := []string{"A listed span has service.name and no other attributes or events; signoz_get_trace_details with traceId and spanId returns them. A span whose treeStats.subtreeSpanCount is more than the spans listed under it has spans below it that are not loaded."}
	if summary["hasMissingSpans"] == true {
		notes = append(notes, "Some spans name a parent SigNoz has no record of: each is listed at treeStats.level 0 with that parent_span_id.")
	}
	notes = append(notes, fitNotes...)
	if len(cut) > 0 {
		notes = append(notes, cut.note())
	}
	return notes
}

// warnUnreadableRender logs when a result lacks fields the view reads: the
// view runs in the user's browser and cannot report it.
func (h *Handler) warnUnreadableRender(ctx context.Context, traceID string, summary map[string]any, items []any) {
	bounds := jsonKind(summary["startTimestampMillis"]) == "number" && jsonKind(summary["endTimestampMillis"]) == "number"
	unreadable := 0
	for _, item := range items {
		obj, _ := item.(map[string]any)
		span, _ := obj["span"].(map[string]any)
		stats, _ := obj["treeStats"].(map[string]any)
		if jsonKind(span["span_id"]) != "string" || jsonKind(stats["level"]) != "number" || jsonKind(stats["subtreeSpanCount"]) != "number" {
			unreadable++
		}
	}
	if !bounds || unreadable > 0 {
		h.logger.WarnContext(ctx, traceRenderDriftMarker, slog.String("traceId", traceID), slog.Bool("bounds", bounds), slog.Int("unreadableSpans", unreadable))
	}
}
