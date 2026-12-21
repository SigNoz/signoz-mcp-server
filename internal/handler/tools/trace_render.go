package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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

	// traceSpanNotFoundCode is SigNoz's error code for a span its trace does not have.
	traceSpanNotFoundCode = "trace_span_not_found"

	// traceRenderListLimit is the page asked of a span list. The size budget
	// decides how many of them the result keeps.
	traceRenderListLimit = 200
	// traceRenderAncestorLimit asks for a span's whole chain of parents: SigNoz's largest page.
	traceRenderAncestorLimit = 1000
	// traceRenderPaginationRoom is kept for the pagination objects and their next calls, added after the spans are fitted.
	traceRenderPaginationRoom = 1_024
)

var (
	// traceDrawingFields are the span fields the waterfall draws and its
	// inspector reads. A compact span keeps these and service.name and nothing
	// else; the focused span keeps them whatever else it gives up.
	traceDrawingFields = []string{"span_id", "parent_span_id", "name", "kind_string", "time_unix", "duration_nano", "has_error", "status_code_string", "status_message"}
	// traceDetailParts are the parts of the focused span that give up entries
	// to fit, in the order they are filled back.
	traceDetailParts = []string{"attributes", "events", "resource", "references"}
	traceListShape   = map[string]string{"items": "array", "total": "number"}
)

// RegisterTraceViewHandlers registers signoz_render_trace and the MCP Apps
// view that draws its result as a waterfall. Like the chart tools, it is the
// only tool linked to its view: a host mounts the view on every call of a
// linked tool, so signoz_get_trace_details stays unlinked.
func (h *Handler) RegisterTraceViewHandlers(s *mcp.Server) {
	h.logger.Debug("Registering trace view handlers")

	renderTraceTool := mcp.NewTool(renderTraceToolName, "Show a trace waterfall",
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
	call := traceRender{traceID: traceID, spanID: spanID, webURL: webURL, summary: summary}
	// A summary string is cut before the spans get their room: SigNoz names the root's entry point after its span.
	cutLongValues(summary, "summary", traceValueCut, &call.summaryCut)
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		call.notes = append(call.notes, traceNotShownNote)
	}
	if spanID == "" {
		return h.renderTraceFromRoot(ctx, client, call), nil
	}
	return h.renderTraceAroundSpan(ctx, client, call), nil
}

// traceRender is one signoz_render_trace call once its summary is read.
type traceRender struct {
	traceID, spanID, webURL string
	summary                 map[string]any
	summaryCut              traceCuts
	// notes come first in every result of the call.
	notes []string
}

func (h *Handler) renderTraceFromRoot(ctx context.Context, client signozclient.Client, call traceRender) *mcp.CallToolResult {
	list, errResult := h.fetchTrace(ctx, call.traceID, "spans", traceListShape, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, call.traceID, "", "", "", "", nil, 0, traceRenderListLimit)
	})
	if errResult != nil {
		return errResult
	}
	total, errResult := h.traceListTotal(ctx, call.traceID, list)
	if errResult != nil {
		return errResult
	}
	items, _ := list["items"].([]any)
	h.warnUnreadableRender(ctx, call.traceID, call.summary, items)
	if len(items) == 0 && total > 0 {
		h.warnEmptyTracePage(ctx, 0, total)
	}
	base := map[string]any{"traceId": call.traceID, "summary": call.summary, "traceSpanCount": total}
	// highlights is set when the spans did not all fit and SigNoz's highlights were read;
	// highlightsFailed when they were asked for and could not be read.
	var highlights *renderHighlights
	highlightsFailed := false
	build := func(shown int) *mcp.CallToolResult {
		payload := maps.Clone(base)
		kept, cut := compactItems(items[:shown], "items", false)
		payload["items"] = kept
		payload["pagination"] = traceRenderPagination(len(items), shown, total, map[string]any{"traceId": call.traceID, "scope": traceScopeAll})
		notes := slices.Clone(call.notes)
		switch {
		case len(items) == 0 && total > 0:
			notes = append(notes, fmt.Sprintf("SigNoz reported %d spans for this trace but listed none. Draw it again to retry.", total))
		case int64(shown) < total:
			notes = append(notes, fmt.Sprintf("items holds %d of the trace's %d spans, in tree order from the root; the rest are not loaded. pagination.nextCall lists the spans that follow. To draw the spans below one span, call signoz_render_trace with its spanId.", shown, total))
		default:
			notes = append(notes, fmt.Sprintf("items holds all %d spans of the trace, in tree order from the root.", total))
		}
		cut = append(slices.Clone(call.summaryCut), cut...)
		if highlights != nil {
			object, highlightCut, shortened := highlights.payload()
			payload["highlights"] = object
			notes = append(notes, highlights.note())
			notes = append(notes, shortened...)
			cut = append(cut, highlightCut...)
		}
		if highlightsFailed {
			notes = append(notes, traceHighlightsFailedNote)
		}
		notes = append(notes, traceRenderCommonNotes(call.summary, "items", cut)...)
		cut.record(payload)
		return h.traceRenderResult(ctx, payload, call.webURL, notes)
	}
	// The spans fill the room the rest leaves; the finished result is then
	// measured and gives up spans, then highlights, until it fits. Spans are
	// always given up from the end, so items stays the start of the tree order.
	fit := func() (*mcp.CallToolResult, int) {
		room := traceRenderRoom(base, call.webURL)
		if highlights != nil {
			room -= highlights.size()
		}
		shown := fitCompactCount(items, room)
		res := build(shown)
		for traceResultTextSize(res) > traceResultLimit {
			switch {
			case shown > 0:
				shown--
			case highlights != nil && highlights.shrink():
			default:
				return res, shown
			}
			res = build(shown)
		}
		return res, shown
	}
	res, shown := fit()
	// The count above leaves the notes more room than a whole trace's take. When SigNoz
	// listed every span, the whole trace is measured as it is before any span is left out.
	if shown < len(items) && int64(len(items)) == total {
		if whole := build(len(items)); traceResultTextSize(whole) <= traceResultLimit {
			res, shown = whole, len(items)
		}
	}
	// A drawing that leaves spans out shows where errors start and time went in the whole trace.
	if int64(shown) < total && len(items) > 0 {
		read, errResult := h.fetchRenderHighlights(ctx, client, call.traceID)
		if errResult != nil {
			return errResult
		}
		if read == nil {
			highlightsFailed = true
		} else {
			highlights = read
			// Highlights take at most half the room the spans would have.
			for half := traceRenderRoom(base, call.webURL) / 2; highlights.size() > half; {
				if !highlights.shrink() {
					break
				}
			}
		}
		res, _ = fit()
	}
	h.checkTraceResultSize(ctx, res)
	return res
}

const (
	// traceHighlightsLimit is the spans asked of each highlights view.
	traceHighlightsLimit = 3

	// traceHighlightsFailedMarker is the static log marker for highlights that
	// could not be read, so the waterfall went out without them.
	traceHighlightsFailedMarker = "trace highlights could not be read; the waterfall is drawn without them"

	traceHighlightsFailedNote = `SigNoz's trace highlights could not be read, so this result has no highlights. For where errors start or where time went among the spans items leaves out, call signoz_get_trace_details with traceId, scope "all", and view "error_origins" or "time_spent".`
)

// traceHighlightViews are the highlights a partial waterfall shows: the view
// as the highlights route takes it, the key SigNoz answers under, and what the
// view holds, in words.
var traceHighlightViews = []struct{ view, key, meaning string }{
	{"error_origins", "errorOrigins", "error spans with no failing direct child, where an error starts, in start order"},
	{"unmarked_failures", "unmarkedFailures", "spans not marked as errors that SigNoz found failing, in start order; unmarkedFailureKind says how"},
	{"time_spent", "timeSpent", "groups of same-name sibling spans, most summed own time first, each shown by its longest span; treeStats.sameNameSiblings gives the group's spanCount and ownTimeNano, and a span without it is a group of one with its own treeStats.ownTimeNano"},
}

// renderHighlights are SigNoz's highlights of a trace as a render result keeps
// them: the first spans of each view, of SigNoz's total, and how many of them
// fit the result.
type renderHighlights struct {
	items  map[string][]any
	totals map[string]int64
	kept   map[string]int
}

// fetchRenderHighlights reads SigNoz's highlights of a trace through the
// route signoz_get_trace_details reads for its overview. SigNoz's 401 and 403
// fail the call, as on every route. Any other failure, an answer of another
// shape included, returns nil highlights and logs a WARN: the drawing goes out
// without them.
func (h *Handler) fetchRenderHighlights(ctx context.Context, client signozclient.Client, traceID string) (*renderHighlights, *mcp.CallToolResult) {
	views := make([]string, 0, len(traceHighlightViews))
	for _, v := range traceHighlightViews {
		views = append(views, v.view)
	}
	var failed error
	data, errResult := h.fetchTrace(ctx, traceID, "highlights", map[string]string{"services": "array"}, func() (json.RawMessage, error) {
		body, err := client.GetTraceHighlights(ctx, traceID, views, traceHighlightsLimit)
		failed = err
		return body, err
	})
	var status *signozclient.HTTPStatusError
	statusCode := 0
	if errors.As(failed, &status) {
		statusCode = status.StatusCode
		if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden {
			return nil, errResult
		}
	}
	read := &renderHighlights{items: map[string][]any{}, totals: map[string]int64{}, kept: map[string]int{}}
	problem := ""
	switch {
	case failed != nil:
		problem = "request failed"
	case errResult != nil:
		problem = "unexpected shape"
	default:
		for _, v := range traceHighlightViews {
			list, _ := data[v.key].(map[string]any)
			items, isList := list["items"].([]any)
			total, present, valid := looseInt(list["total"])
			if !isList || !present || !valid || total < 0 {
				problem = "unexpected shape of " + v.key
				break
			}
			read.items[v.key], read.totals[v.key], read.kept[v.key] = items, total, len(items)
		}
	}
	if problem != "" {
		h.logger.WarnContext(ctx, traceHighlightsFailedMarker, slog.String("traceId", traceID), slog.Int("status", statusCode), slog.String("problem", problem))
		return nil, nil
	}
	h.warnUnreadableHighlights(ctx, traceID, read)
	return read, nil
}

// payload is the result's highlights field: each view's kept spans, compact
// as the listed spans are, with SigNoz's total, and shortened when spans were
// given up to fit; with the cut values and a note for each shortened view.
func (highlights *renderHighlights) payload() (map[string]any, traceCuts, []string) {
	object := make(map[string]any, len(traceHighlightViews))
	var cut traceCuts
	var notes []string
	for _, v := range traceHighlightViews {
		items, kept := highlights.items[v.key], highlights.kept[v.key]
		compact, listCut := compactItems(items[:kept], "highlights."+v.key+".items", false)
		list := map[string]any{"items": compact, "total": highlights.totals[v.key]}
		if kept < len(items) {
			list["shortened"] = true
			notes = append(notes, fmt.Sprintf("highlights.%s shows %d of %d to fit the size limit.", v.key, kept, highlights.totals[v.key]))
		}
		object[v.key] = list
		cut = append(cut, listCut...)
	}
	return object, cut, notes
}

// size is the room the highlights field takes in a result, as a client counts it.
func (highlights *renderHighlights) size() int {
	object, _, _ := highlights.payload()
	return clientLen(encodeJSON(map[string]any{"highlights": object})) - clientLen([]byte("{}"))
}

// shrink gives up the last kept span of the first view in traceShortenFirst's
// order that has one, and reports whether it gave one up.
func (highlights *renderHighlights) shrink() bool {
	for _, key := range traceShortenFirst {
		if highlights.kept[key] > 0 {
			highlights.kept[key]--
			return true
		}
	}
	return false
}

// note says what highlights holds, of how many, and where more of each view is.
func (highlights *renderHighlights) note() string {
	parts := make([]string, 0, len(traceHighlightViews))
	for _, v := range traceHighlightViews {
		count := fmt.Sprintf("%d of %d", highlights.kept[v.key], highlights.totals[v.key])
		if highlights.totals[v.key] == 0 {
			count = "none"
		}
		parts = append(parts, fmt.Sprintf("%s (%s): %s", v.key, count, v.meaning))
	}
	return "highlights holds where to look in the whole trace, also among the spans items leaves out. " + strings.Join(parts, ". ") +
		`. Each list keeps SigNoz's order and total, and each span is compact, as in items. For more of a list, call signoz_get_trace_details with traceId, scope "all", and its view: "error_origins", "unmarked_failures", or "time_spent". To draw the spans around a highlighted span, call signoz_render_trace with its spanId.`
}

// warnUnreadableHighlights logs highlighted spans that lack a field the view
// reads, with the drift marker of every render result: the view runs in the
// user's browser and cannot report them. Such a span stays in the result.
func (h *Handler) warnUnreadableHighlights(ctx context.Context, traceID string, highlights *renderHighlights) {
	unreadable := 0
	for _, v := range traceHighlightViews {
		for _, item := range highlights.items[v.key] {
			obj, _ := item.(map[string]any)
			span, _ := obj["span"].(map[string]any)
			stats, _ := obj["treeStats"].(map[string]any)
			readable := jsonKind(span["span_id"]) == "string" && jsonKind(span["time_unix"]) == "number" && jsonKind(span["duration_nano"]) == "number"
			switch v.key {
			case "unmarkedFailures":
				readable = readable && jsonKind(obj["unmarkedFailureKind"]) == "string"
			case "timeSpent":
				group, grouped := stats["sameNameSiblings"].(map[string]any)
				readable = readable && (grouped && jsonKind(group["spanCount"]) == "number" && jsonKind(group["ownTimeNano"]) == "number" || !grouped && jsonKind(stats["ownTimeNano"]) == "number")
			}
			if !readable {
				unreadable++
			}
		}
	}
	if unreadable > 0 {
		h.logger.WarnContext(ctx, traceRenderDriftMarker, slog.String("traceId", traceID), slog.Int("unreadableHighlights", unreadable))
	}
}

func (h *Handler) renderTraceAroundSpan(ctx context.Context, client signozclient.Client, call traceRender) *mcp.CallToolResult {
	// After the summary the trace exists, so SigNoz's span-not-found on a span route is the span.
	// Any other 404, such as a router's plain one, is an upstream error as on signoz_get_trace_details.
	fetch := func(route string, required map[string]string, read func() (json.RawMessage, error)) (map[string]any, *mcp.CallToolResult) {
		var failed error
		data, errResult := h.fetchTrace(ctx, call.traceID, route, required, func() (json.RawMessage, error) {
			body, err := read()
			failed = err
			return body, err
		})
		var status *signozclient.HTTPStatusError
		if errResult != nil && errors.As(failed, &status) && status.StatusCode == http.StatusNotFound && signozclient.ParseUpstreamErrorBody(status.Body).Code == traceSpanNotFoundCode {
			return nil, validationErrorf("spanId", "%q is not a span of trace %s. Find its span IDs with signoz_get_trace_details, or omit spanId to draw the trace from its root", call.spanID, call.traceID)
		}
		return data, errResult
	}
	span, errResult := fetch("span", nil, func() (json.RawMessage, error) {
		return client.GetTraceSpan(ctx, call.traceID, call.spanID)
	})
	if errResult != nil {
		return errResult
	}
	ancestors, errResult := fetch("spans", traceListShape, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, call.traceID, call.spanID, "ancestors", "", "", nil, 0, traceRenderAncestorLimit)
	})
	if errResult != nil {
		return errResult
	}
	below, errResult := fetch("spans", traceListShape, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, call.traceID, call.spanID, "descendants", "", "", nil, 0, traceRenderListLimit)
	})
	if errResult != nil {
		return errResult
	}
	ancestorCount, errResult := h.traceListTotal(ctx, call.traceID, ancestors)
	if errResult != nil {
		return errResult
	}
	descendantCount, errResult := h.traceListTotal(ctx, call.traceID, below)
	if errResult != nil {
		return errResult
	}
	parentItems, _ := ancestors["items"].([]any)
	items, _ := below["items"].([]any)
	h.warnUnreadableRender(ctx, call.traceID, call.summary, slices.Concat(parentItems, items))
	for _, list := range []struct {
		listed int
		total  int64
	}{{len(parentItems), ancestorCount}, {len(items), descendantCount}} {
		if list.listed == 0 && list.total > 0 {
			h.warnEmptyTracePage(ctx, 0, list.total)
		}
	}

	base := map[string]any{"traceId": call.traceID, "summary": call.summary, "spanId": call.spanID, "ancestorCount": ancestorCount, "descendantCount": descendantCount}
	// The trace's span count is the summary's, and is left out when the summary gives none.
	beside := "Spans beside this path are not loaded."
	count, present, valid := looseInt(call.summary["totalSpansCount"])
	counted := present && valid && count >= 0
	if counted {
		base["traceSpanCount"] = count
		beside = fmt.Sprintf("Spans beside this path are not loaded; the trace has %d spans.", count)
	}
	if named := jsonKind(span["span_id"]) == "string"; !counted || !named {
		h.logger.WarnContext(ctx, traceRenderDriftMarker, slog.String("traceId", call.traceID), slog.Bool("spanCount", counted), slog.Bool("focusedSpan", named))
	}
	original := encodeJSON(span)

	build := func(parents, shown int, focused focusedSpan) *mcp.CallToolResult {
		payload := maps.Clone(base)
		payload["span"] = focused.span
		payload["spanPagination"] = focusedSpanPagination(call.traceID, call.spanID, original, focused)
		// SigNoz lists the parent first; the nearest are kept and listed from the root down.
		kept, parentCut := compactItems(parentItems[:parents], "ancestors", true)
		payload["ancestors"] = kept
		payload["ancestorPagination"] = traceRenderPagination(len(parentItems), parents, ancestorCount, map[string]any{"traceId": call.traceID, "spanId": call.spanID, "scope": "ancestors"})
		listed, itemCut := compactItems(items[:shown], "items", false)
		payload["items"] = listed
		payload["pagination"] = traceRenderPagination(len(items), shown, descendantCount, map[string]any{"traceId": call.traceID, "spanId": call.spanID, "scope": "descendants"})

		holds := fmt.Sprintf("items %d of the %d spans below it, in tree order", shown, descendantCount)
		switch {
		case len(items) == 0 && descendantCount > 0:
			holds = fmt.Sprintf("items is empty: SigNoz reported %d spans below it but listed none", descendantCount)
		case descendantCount == 0:
			holds = "items is empty: no span is below it"
		}
		words := fmt.Sprintf("span holds span %s, ancestors its parents from the root down, and %s. %s", call.spanID, holds, beside)
		switch {
		case len(parentItems) == 0 && ancestorCount > 0:
			words += fmt.Sprintf(" ancestors is empty: SigNoz reported %d parents but listed none.", ancestorCount)
		case int64(parents) < ancestorCount:
			words += fmt.Sprintf(" ancestors holds the nearest %d of its %d parents; ancestorPagination.nextCall lists the ones above them.", parents, ancestorCount)
		}
		if int64(shown) < descendantCount && len(items) > 0 {
			words += " pagination.nextCall lists the spans below it that are not loaded."
		}
		notes := append(slices.Clone(call.notes), words)
		if note := focused.note(original); note != "" {
			notes = append(notes, note)
		}
		cut := slices.Concat(call.summaryCut, focused.cut, parentCut, itemCut)
		notes = append(notes, traceRenderCommonNotes(call.summary, "ancestors and items", cut)...)
		cut.record(payload)
		return h.traceRenderResult(ctx, payload, call.webURL, notes)
	}

	// The span takes up to a third of the room, its parents up to half of the
	// rest, and the spans below it whatever is left. The finished result is
	// then measured, and gives up spans below, then parents, then the span's
	// details until it fits.
	room := traceRenderRoom(base, call.webURL)
	spanRoom := room / 3
	focused := fitFocusedSpan(original, spanRoom)
	room -= clientLen(encodeJSON(focused.span))
	parents := fitCompactCount(parentItems, room/2)
	room -= clientLen(encodeJSON(compactOnly(parentItems[:parents])))
	shown := fitCompactCount(items, room)
	res := build(parents, shown, focused)
	for traceResultTextSize(res) > traceResultLimit {
		switch {
		case shown > 0:
			shown--
		case parents > 0:
			parents--
		case spanRoom > 0:
			spanRoom /= 2
			if spanRoom < traceNoteRoom {
				spanRoom = 0
			}
			focused = fitFocusedSpan(original, spanRoom)
		default:
			h.checkTraceResultSize(ctx, res)
			return res
		}
		res = build(parents, shown, focused)
	}
	h.checkTraceResultSize(ctx, res)
	return res
}

// traceRenderRoom is what is left of the size budget for spans after the rest
// of the payload and its link. traceNoteRoom holds the notes.
func traceRenderRoom(payload map[string]any, webURL string) int {
	return traceResultLimit - traceNoteRoom - traceRenderPaginationRoom - clientLen(encodeJSON(payload)) - clientLen([]byte(webURL))
}

// traceRenderResult is traceResult before its size is checked, which the caller does on the result it keeps.
func (h *Handler) traceRenderResult(ctx context.Context, payload map[string]any, webURL string, notes []string) *mcp.CallToolResult {
	if webURL != "" {
		payload["webUrl"] = webURL
	}
	return structuredResultWithNotes(ctx, h.logger, encodeJSON(payload), notes...)
}

// traceRenderPagination says whether a list goes on after the spans shown,
// and names the signoz_get_trace_details call that reads the rest: arguments
// parsed by that tool's parser and a cursor made by its list plan, so the tool
// accepts it. A page SigNoz returned empty below its own total has no next
// call; it is marked incomplete, as signoz_get_trace_details marks one, and
// the caller logs it once.
func traceRenderPagination(listed, shown int, total int64, next map[string]any) map[string]any {
	if listed == 0 && total > 0 {
		return map[string]any{"hasMore": false, "incomplete": true}
	}
	more := int64(shown) < total
	pagination := map[string]any{"hasMore": more}
	if !more {
		return pagination
	}
	call, errResult := parseTraceDetailsCall(next)
	if errResult != nil {
		return pagination
	}
	_, _, kind := traceListPlan(call)
	next["cursor"] = encodeTraceCursor(traceCursor{Kind: kind, Offset: shown})
	pagination["nextCall"] = map[string]any{"tool": traceDetailsToolName, "arguments": next}
	return pagination
}

// compactItem is a span list item cut down to what the waterfall draws: the
// span's drawing fields and its service.name, its treeStats, and a failure
// SigNoz found that the span does not mark. An item of another shape passes
// as it is, for the view to count.
func compactItem(item any) any {
	obj, ok := item.(map[string]any)
	span, isSpan := obj["span"].(map[string]any)
	if !ok || !isSpan {
		return item
	}
	compact := make(map[string]any, len(traceDrawingFields)+1)
	for _, key := range traceDrawingFields {
		if value, ok := span[key]; ok {
			compact[key] = value
		}
	}
	if resource, ok := span["resource"].(map[string]any); ok {
		if service, ok := resource["service.name"]; ok {
			compact["service.name"] = service
		}
	}
	out := map[string]any{"span": compact}
	for _, key := range []string{"treeStats", "unmarkedFailureKind"} {
		if value, ok := obj[key]; ok {
			out[key] = value
		}
	}
	return out
}

// compactOnly is compactItems without the record of cut values.
func compactOnly(items []any) []any {
	out, _ := compactItems(items, "", false)
	return out
}

// compactItems makes the compact items of a span list, long values cut.
// Reversed lists them last first, so the cut values' paths name the place
// each item has in the result.
func compactItems(items []any, field string, reversed bool) ([]any, traceCuts) {
	out := make([]any, len(items))
	var cut traceCuts
	for at := range items {
		from := at
		if reversed {
			from = len(items) - 1 - at
		}
		out[at] = cutLongValues(compactItem(items[from]), fmt.Sprintf("%s[%d]", field, at), traceValueCut, &cut)
	}
	return out, cut
}

// fitCompactCount is how many leading items fit room as compact items.
func fitCompactCount(items []any, room int) int {
	size := 0
	for i, item := range items {
		var discard traceCuts
		size += clientLen(encodeJSON(cutLongValues(compactItem(item), "", traceValueCut, &discard))) + 1
		if size > room {
			return i
		}
	}
	return len(items)
}

// focusedSpan is the span named by spanId as the result holds it.
type focusedSpan struct {
	span map[string]any
	cut  traceCuts
	// omitted counts the entries each part of the span gave up to fit.
	omitted map[string]int
}

// fitFocusedSpan keeps the span named by spanId within room. Its drawing
// fields stay whatever happens, their long values cut. As fitTraceSpan does,
// values are cut shorter before entries are left out; then the span's
// attributes, events, resource attributes, and references are filled back in
// that order, after its other fields when they fit. Each part keeps every
// entry that fits, in order (a map's entries by name), and skips one that
// does not, so one huge value cannot hide the small entries after it.
func fitFocusedSpan(original []byte, room int) focusedSpan {
	for limit := traceValueCut; ; limit = max(traceValueFloor, limit/2) {
		fresh := decodeTraceObject(original)
		var cut traceCuts
		cutFocusedValues(fresh, limit, &cut)
		if clientLen(encodeJSON(fresh)) <= room {
			return focusedSpan{span: fresh, cut: cut}
		}
		if limit == traceValueFloor {
			break
		}
	}
	whole := decodeTraceObject(original)
	sizes := make(map[string]int, len(traceDetailParts))
	for _, part := range traceDetailParts {
		sizes[part] = len(detailEntries(whole, part))
	}
	var others []string
	for key := range whole {
		if !slices.Contains(traceDrawingFields, key) && !slices.Contains(traceDetailParts, key) && key != "trace_id" {
			others = append(others, key)
		}
	}
	slices.Sort(others)
	kept := make(map[string][]int, len(traceDetailParts))
	keepOthers := true
	build := func(limit int) (map[string]any, traceCuts) {
		fresh := decodeTraceObject(original)
		for _, part := range traceDetailParts {
			keepDetailEntries(fresh, part, kept[part])
		}
		if !keepOthers {
			for _, key := range others {
				delete(fresh, key)
			}
		}
		var cut traceCuts
		cutFocusedValues(fresh, limit, &cut)
		return fresh, cut
	}
	size := func() int {
		span, _ := build(traceValueFloor)
		return clientLen(encodeJSON(span))
	}
	if size() > room {
		keepOthers = false
	}
	// An entry adds its own length to the span, and a comma after the first:
	// added up, so the span is encoded once per part, not once per entry.
	cutWhole := decodeTraceObject(original)
	var discard traceCuts
	cutFocusedValues(cutWhole, traceValueFloor, &discard)
	for _, part := range traceDetailParts {
		used := size()
		names := detailEntries(cutWhole, part)
		for at := range sizes[part] {
			add := detailEntrySize(cutWhole, part, names[at], at)
			if len(kept[part]) > 0 {
				add++
			}
			if used+add <= room {
				kept[part] = append(kept[part], at)
				used += add
			}
		}
	}
	// The sum is exact for JSON as encodeJSON writes it; this guards the result if that ever changes.
	for _, part := range slices.Backward(traceDetailParts) {
		for len(kept[part]) > 0 && size() > room {
			kept[part] = kept[part][:len(kept[part])-1]
		}
	}
	// The entries were chosen at the shortest cut. Once an entry too large is
	// left out, the rest may fit with longer values: the longest cut that fits is kept.
	span, cut := build(traceValueFloor)
	for limit := traceValueCut; limit > traceValueFloor; limit /= 2 {
		if longer, longerCut := build(limit); clientLen(encodeJSON(longer)) <= room {
			span, cut = longer, longerCut
			break
		}
	}
	omitted := map[string]int{}
	for _, part := range traceDetailParts {
		if left := sizes[part] - len(kept[part]); left > 0 {
			omitted[part] = left
		}
	}
	if !keepOthers && len(others) > 0 {
		omitted["fields"] = len(others)
	}
	return focusedSpan{span: span, cut: cut, omitted: omitted}
}

// cutFocusedValues cuts the focused span's long values: its drawing fields to
// traceValueCut characters, the rest to limit.
func cutFocusedValues(span map[string]any, limit int, cut *traceCuts) {
	for _, key := range slices.Sorted(maps.Keys(span)) {
		most := limit
		if slices.Contains(traceDrawingFields, key) || key == "trace_id" {
			most = traceValueCut
		}
		span[key] = cutLongValues(span[key], tracePath("span", key), most, cut)
	}
}

// detailEntries are the names of a map part, sorted, or the places of a list
// part. The resource's service.name is a drawing field, not an entry.
func detailEntries(span map[string]any, part string) []string {
	switch value := span[part].(type) {
	case map[string]any:
		names := slices.Sorted(maps.Keys(value))
		if part == "resource" {
			names = slices.DeleteFunc(names, func(name string) bool { return name == "service.name" })
		}
		return names
	case []any:
		return make([]string, len(value))
	}
	return nil
}

// keepDetailEntries keeps the entries of a part of the span at the given
// places of detailEntries, in order.
func keepDetailEntries(span map[string]any, part string, places []int) {
	switch value := span[part].(type) {
	case map[string]any:
		names := detailEntries(span, part)
		kept := make(map[string]any, len(places)+1)
		for _, at := range places {
			kept[names[at]] = value[names[at]]
		}
		if service, ok := value["service.name"]; ok && part == "resource" {
			kept["service.name"] = service
		}
		span[part] = kept
	case []any:
		kept := make([]any, 0, len(places))
		for _, at := range places {
			kept = append(kept, value[at])
		}
		span[part] = kept
	}
}

// detailEntrySize is the length one entry of a part adds to the span's JSON
// as a client counts it, without the comma before it: the entry at a place of
// detailEntries, under the name it has there.
func detailEntrySize(span map[string]any, part, name string, at int) int {
	switch value := span[part].(type) {
	case map[string]any:
		return clientLen(encodeJSON(map[string]any{name: value[name]})) - clientLen([]byte("{}"))
	case []any:
		return clientLen(encodeJSON([]any{value[at]})) - clientLen([]byte("[]"))
	}
	return 0
}

// focusedSpanPagination says whether the focused span is whole and names the
// signoz_get_trace_details call that returns it whole. That tool returns a
// span too long for one result as JSON in parts; the call then carries the
// cursor that tool's own preview gives, which starts at the first part.
func focusedSpanPagination(traceID, spanID string, original []byte, focused focusedSpan) map[string]any {
	more := len(focused.cut) > 0 || len(focused.omitted) > 0
	pagination := map[string]any{"hasMore": more}
	if !more {
		return pagination
	}
	if len(focused.omitted) > 0 {
		pagination["omitted"] = focused.omitted
	}
	if len(focused.cut) > 0 {
		pagination["cutValues"] = len(focused.cut)
	}
	args := map[string]any{"traceId": traceID, "spanId": spanID}
	if clientLen(original) > traceResultLimit-traceNoteRoom {
		if call, errResult := parseTraceDetailsCall(args); errResult == nil {
			args["cursor"] = encodeTraceCursor(traceCursor{Kind: traceCallKind(call.traceID, "span", call.spanID, call.selectFields), Digest: traceDigest(original)})
		}
	}
	pagination["nextCall"] = map[string]any{"tool": traceDetailsToolName, "arguments": args}
	return pagination
}

// traceDetailWords name a part of the span in a note.
var traceDetailWords = map[string]string{"attributes": "attributes", "events": "events", "resource": "resource attributes", "references": "links", "fields": "other fields"}

// note says what the focused span gave up to fit and how to read it whole, or "" when it is whole.
func (focused focusedSpan) note(original []byte) string {
	if len(focused.cut) == 0 && len(focused.omitted) == 0 {
		return ""
	}
	whole := decodeTraceObject(original)
	var lost []string
	for _, part := range append(slices.Clone(traceDetailParts), "fields") {
		left := focused.omitted[part]
		if left == 0 {
			continue
		}
		total := left
		if part != "fields" {
			total = len(detailEntries(whole, part))
		}
		lost = append(lost, fmt.Sprintf("%d of its %d %s", left, total, traceDetailWords[part]))
	}
	var said []string
	if len(lost) > 0 {
		said = append(said, "it leaves out "+joinWords(lost))
	}
	if n := len(focused.cut); n == 1 {
		said = append(said, "1 of its values is cut short")
	} else if n > 1 {
		said = append(said, fmt.Sprintf("%d of its values are cut short", n))
	}
	how := "returns it whole"
	if clientLen(original) > traceResultLimit-traceNoteRoom {
		how = "returns its JSON in parts: send each result's pagination.nextCursor as cursor for the next part, and join window.text in order"
	}
	return fmt.Sprintf("span is cut to fit: %s. spanPagination.nextCall, signoz_get_trace_details with traceId and spanId, %s.", strings.Join(said, ", and "), how)
}

// joinWords joins words as a sentence lists them: "a", "a and b", "a, b, and c".
func joinWords(words []string) string {
	switch len(words) {
	case 0:
		return ""
	case 1:
		return words[0]
	case 2:
		return words[0] + " and " + words[1]
	}
	return strings.Join(words[:len(words)-1], ", ") + ", and " + words[len(words)-1]
}

// traceRenderCommonNotes are the notes of either kind of result: what a
// compact span holds, a parent SigNoz has no record of, and cut values.
func traceRenderCommonNotes(summary map[string]any, lists string, cut traceCuts) []string {
	notes := []string{fmt.Sprintf("Each span in %s is compact: its ids, service.name, name, kind, start, duration, status, and treeStats, with no attributes or events; signoz_get_trace_details with traceId and its spanId returns one whole. A span whose treeStats.subtreeSpanCount is more than the spans listed under it has spans below it that are not loaded.", lists)}
	if summary["hasMissingSpans"] == true {
		notes = append(notes, "Some spans name a parent SigNoz has no record of: each is listed at treeStats.level 0 with that parent_span_id.")
	}
	if len(cut) > 0 {
		notes = append(notes, traceRenderCutNote(cut))
	}
	return notes
}

// traceRenderCutNote is traceCuts.note for a render result. A value of the
// focused span (a path under span) is read whole through
// spanPagination.nextCall, which the span's own note names, so the note does
// not tell the agent to open that span with spanId: that is the call it made.
func traceRenderCutNote(cut traceCuts) string {
	focused := 0
	for _, c := range cut {
		if strings.HasPrefix(c.Path, "span.") {
			focused++
		}
	}
	switch focused {
	case 0:
		return cut.note()
	case len(cut):
		return "Shortened values include " + cut.list() + "."
	}
	return "Shortened values include " + cut.list() + ". For a value outside span, open its span with spanId to read more."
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
