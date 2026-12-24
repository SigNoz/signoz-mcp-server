package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	// traceResultLimit is counted on the text as a client counts it: JSON-escaped.
	traceResultLimit = 40_000
	// Notes appear twice in a result: in its structured content and as text blocks.
	traceNoteRoom           = 4_000
	traceValueCut           = 500
	traceValueFloor         = 100
	traceOverviewBesideSpan = 5
	traceThreadView         = "thread"
	traceScopeAll           = "all"
)

var (
	traceScopeRoutes = map[string]string{traceScopeAll: "", "descendants": "descendants", "children": "children", "ancestors": "ancestors"}
	// traceShortenFirst lists the overview's views, as SigNoz keys them, in the
	// order they give up spans when the overview is too long. A view not named
	// here gives up spans before any of them; errorOrigins is last.
	traceShortenFirst = []string{"links", "aiUsage", "timeSpent", "unmarkedFailures", "errorOrigins"}
	traceparentHeader = regexp.MustCompile(`^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$`)
	camelBoundary     = regexp.MustCompile(`([a-z])([A-Z])`)
)

type traceDetailsCall struct {
	traceID         string
	spanID          string
	scope           string
	views           []string
	filter          string
	selectFields    []string
	limit           int
	cursor          string
	includeOverview bool
}

func (h *Handler) handleGetTraceDetails(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	call, errResult := parseTraceDetailsCall(args)
	if errResult != nil {
		return errResult, nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_get_trace_details", slog.String("traceId", call.traceID), slog.String("spanId", call.spanID))
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	webURL, _ := util.ResourceWebURL(base, "trace", call.traceID)

	switch {
	case slices.Contains(call.views, traceThreadView):
		return h.traceThread(ctx, client, call, webURL), nil
	case call.spanID != "" && call.scope == "" && len(call.views) == 0 && call.filter == "":
		return h.traceSingleSpan(ctx, client, call, webURL), nil
	case call.scope != "" || call.filter != "" || call.spanID != "":
		return h.traceSpanList(ctx, client, call, webURL), nil
	default:
		return h.traceOverview(ctx, client, call, webURL), nil
	}
}

// parseTraceDetailsCall checks only what this tool decides: which inputs pick
// which result. SigNoz validates view names and page sizes.
func parseTraceDetailsCall(args map[string]any) (*traceDetailsCall, *mcp.CallToolResult) {
	rawTraceID, errResult := requireStringArg(args, "traceId")
	if errResult != nil {
		return nil, errResult
	}
	if _, sent := args["includeSpans"]; sent {
		return nil, validationError("includeSpans", `is no longer supported: traceId alone returns the trace overview, and scope "all" lists its spans`)
	}
	call := &traceDetailsCall{traceID: cleanTraceID(rawTraceID)}
	if call.traceID == "" {
		return nil, validationError("traceId", "cannot be empty after removing spaces and dashes")
	}

	for key, target := range map[string]*string{"spanId": &call.spanID, "scope": &call.scope, "cursor": &call.cursor} {
		value, errResult := optionalStringArg(args, key)
		if errResult != nil {
			return nil, errResult
		}
		*target = strings.TrimSpace(value)
	}
	if _, known := traceScopeRoutes[call.scope]; call.scope != "" && !known {
		return nil, validationErrorf("scope", "must be one of all, descendants, children, or ancestors; got %q", call.scope)
	}
	if call.scope == traceScopeAll && call.spanID != "" {
		return nil, validationError("scope", `"all" lists the whole trace; for the spans below spanId use "descendants"`)
	}
	if call.scope != "" && call.scope != traceScopeAll && call.spanID == "" {
		return nil, validationErrorf("scope", "%q needs a spanId", call.scope)
	}

	var err error
	if call.filter, err = readTraceFilterExpr(args); err != nil {
		return nil, errorWithCode(CodeValidationFailed, err.Error())
	}
	if call.views, err = parseStringList("view", args["view"], "view", "error_origins", "time_spent"); err != nil {
		return nil, errorWithCode(CodeValidationFailed, validationErrorPrefix+" "+err.Error())
	}
	if call.selectFields, err = parseStringList("selectFields", args["selectFields"], "field", "http.route", "db.statement"); err != nil {
		return nil, errorWithCode(CodeValidationFailed, validationErrorPrefix+" "+err.Error())
	}
	if call.includeOverview, _, err = parseBoolArg(args, "includeOverview"); err != nil {
		return nil, errorWithCode(CodeValidationFailed, validationErrorPrefix+" "+err.Error())
	}
	limit, sent, ok := looseInt(args["limit"])
	if !ok || (sent && limit < 1) {
		return nil, validationError("limit", "must be a positive integer")
	}
	call.limit = int(limit)

	thread := slices.Contains(call.views, traceThreadView)
	if thread && (len(call.views) > 1 || call.spanID != "" || call.scope != "" || call.filter != "" || len(call.selectFields) > 0) {
		return nil, validationError("view", `"thread" takes only traceId, limit and cursor`)
	}
	listed := !thread && (call.scope != "" || call.filter != "" || call.spanID != "")
	if listed && len(call.views) > 1 {
		return nil, validationErrorf("view", "takes at most one view in a list, got %d. Call once per view or send traceId with the views alone for the overview", len(call.views))
	}
	return call, nil
}

func cleanTraceID(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if header := traceparentHeader.FindStringSubmatch(value); header != nil {
		return header[1]
	}
	return strings.ReplaceAll(value, "-", "")
}

func (h *Handler) traceOverview(ctx context.Context, client signozclient.Client, call *traceDetailsCall, webURL string) *mcp.CallToolResult {
	position, errResult := decodeTraceCursor(call.cursor, traceCallKind(call.traceID, "overview", call.views, call.limit))
	if errResult != nil {
		return errResult
	}
	overview, errResult := h.fetchTraceOverview(ctx, client, call.traceID, call.views, call.limit)
	if errResult != nil {
		return errResult
	}
	notes := unusedTraceInputs(call, false)
	if summary, ok := overview["summary"].(map[string]any); ok && summary["ai"] != nil {
		notes = append(notes, `This trace has AI spans: view "thread" returns the conversation.`)
	}
	original := encodeJSON(overview)
	if call.cursor == "" {
		shortened := shortenTraceOverview(overview, overview)
		if clientLen(encodeJSON(overview)) <= traceResultLimit-traceNoteRoom {
			return h.traceResult(ctx, overview, webURL, append(shortened, notes...))
		}
		// The window includes the original items, including any removed by shortening.
		overview = decodeTraceObject(original)
	}
	notes = append(notes, traceOverviewMoreNotes(overview, traceOverviewViews(overview))...)
	return h.traceWindow(ctx, position, original, webURL, "", notes)
}

func (h *Handler) fetchTraceOverview(ctx context.Context, client signozclient.Client, traceID string, views []string, limit int) (map[string]any, *mcp.CallToolResult) {
	summary, errResult := h.fetchTrace(ctx, traceID, "summary", nil, func() (json.RawMessage, error) {
		return client.GetTraceSummary(ctx, traceID)
	})
	if errResult != nil {
		return nil, errResult
	}
	overview, errResult := h.fetchTrace(ctx, traceID, "highlights", map[string]string{"services": "array"}, func() (json.RawMessage, error) {
		return client.GetTraceHighlights(ctx, traceID, views, limit)
	})
	if errResult != nil {
		return nil, errResult
	}
	overview["summary"] = summary
	return overview, nil
}

func traceOverviewViews(overview map[string]any) []string {
	var views []string
	for key, value := range overview {
		if list, ok := value.(map[string]any); ok {
			if _, isList := list["items"].([]any); isList {
				views = append(views, key)
			}
		}
	}
	slices.SortFunc(views, func(a, b string) int {
		if order := slices.Index(traceShortenFirst, a) - slices.Index(traceShortenFirst, b); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	return views
}

func traceOverviewMoreNotes(overview map[string]any, views []string) []string {
	var notes []string
	for _, key := range views {
		list := overview[key].(map[string]any)
		total, _, _ := looseInt(list["total"])
		if total > int64(len(list["items"].([]any))) {
			view := strings.ToLower(camelBoundary.ReplaceAllString(key, "${1}_${2}"))
			notes = append(notes, fmt.Sprintf(`More of %s: scope "all" with view %q.`, key, view))
		}
	}
	return notes
}

func shortenTraceOverview(overview, whole map[string]any) []string {
	views := traceOverviewViews(overview)
	var notes []string
	itemCuts := make(map[string][]traceCuts)
	for _, key := range views {
		list := overview[key].(map[string]any)
		for i, item := range list["items"].([]any) {
			var cuts traceCuts
			cutLongValues(item, fmt.Sprintf("%s.items[%d]", key, i), traceValueCut, &cuts)
			itemCuts[key] = append(itemCuts[key], cuts)
		}
	}
	var cuts traceCuts
	size := clientLen(encodeJSON(whole))
	for _, key := range views {
		list := overview[key].(map[string]any)
		items := list["items"].([]any)
		sent := len(items)
		for len(items) > 0 && size > traceResultLimit-traceNoteRoom {
			size -= clientLen(encodeJSON(items[len(items)-1])) - 2
			items = items[:len(items)-1]
			list["items"] = items
		}
		for _, kept := range itemCuts[key][:len(items)] {
			cuts = append(cuts, kept...)
		}
		if len(items) < sent {
			list["shortened"] = true
			total, _, _ := looseInt(list["total"])
			notes = append(notes, fmt.Sprintf("%s shows %d of %d to fit the size limit.", key, len(items), total))
		}
	}
	notes = append(notes, traceOverviewMoreNotes(overview, views)...)
	cuts.record(overview)
	return append(notes, cuts.note())
}

func (h *Handler) traceSingleSpan(ctx context.Context, client signozclient.Client, call *traceDetailsCall, webURL string) *mcp.CallToolResult {
	position, errResult := decodeTraceCursor(call.cursor, traceCallKind(call.traceID, "span", call.spanID, call.selectFields))
	if errResult != nil {
		return errResult
	}
	span, errResult := h.fetchTrace(ctx, call.traceID, "span", nil, func() (json.RawMessage, error) {
		return client.GetTraceSpan(ctx, call.traceID, call.spanID)
	})
	if errResult != nil {
		return errResult
	}
	var notes []string
	if call.limit > 0 {
		notes = append(notes, "limit does not change a single span or its attached overview.")
	}
	if len(call.selectFields) > 0 {
		attrs, _ := span["attributes"].(map[string]any)
		selected := make(map[string]any)
		for _, name := range call.selectFields {
			if value, ok := attrs[name]; ok {
				selected[name] = value
			}
		}
		if len(selected) == 0 {
			return validationError("selectFields", "none of these names match span attributes. Resource attributes such as service.name are in resource. Omit selectFields to see the full span")
		}
		if len(selected) < len(call.selectFields) {
			notes = append(notes, "Only matching attributes are shown. Omit selectFields to see the span.")
		}
		span["attributes"] = selected
	}

	payload := map[string]any{"span": span}
	preview := encodeJSON(span)
	if call.cursor != "" {
		if call.includeOverview {
			notes = append(notes, "includeOverview applies only to the first response. Send traceId alone for the overview.")
		}
		return h.traceWindow(ctx, position, preview, webURL, "", notes)
	}
	if clientLen(preview) > traceResultLimit-traceNoteRoom {
		cuts, fitNotes := fitTraceSpan(span, "", preview, traceResultLimit-traceNoteRoom, (traceResultLimit-traceNoteRoom)/2)
		notes = append(notes, fitNotes...)
		position.Digest = traceDigest(preview)
		cursor := encodeTraceCursor(position)
		payload["pagination"] = map[string]any{"hasMore": true, "nextCursor": cursor}
		if len(cuts) > 0 {
			cuts.record(payload)
			notes = append(notes, "The span contains previews of "+cuts.list()+".")
		}
		notes = append(notes, fmt.Sprintf("This span is a preview. Repeat the same call with cursor %q to read the requested span JSON from the beginning, including events, links and resource attributes.", cursor))
	}
	if call.includeOverview {
		overview, errResult := h.fetchTraceOverview(ctx, client, call.traceID, nil, traceOverviewBesideSpan)
		if errResult != nil {
			return errResult
		}
		payload["traceOverview"] = overview
		extra := shortenTraceOverview(overview, payload)
		if clientLen(encodeJSON(payload)) > traceResultLimit-traceNoteRoom || traceNotesSize(extra)+traceNotesSize(notes) > traceNoteRoom-512 {
			delete(payload, "traceOverview")
			payload["overviewOmitted"] = true
			notes = append(notes, "The overview did not fit beside the span. Send traceId alone to get it.")
		} else {
			notes = append(notes, extra...)
		}
	}
	return h.traceResult(ctx, payload, webURL, notes)
}

// fitTraceSpan keeps a span within limit. Values are cut before whole fields
// are dropped, because a cut value still shows what the field holds.
func fitTraceSpan(span map[string]any, path string, original []byte, limit, valueLimit int) (traceCuts, []string) {
	var notes []string
	var cut traceCuts
	for ; ; valueLimit = max(traceValueFloor, valueLimit/2) {
		fresh := decodeTraceObject(original)
		cut = nil
		cutLongValues(fresh, path, valueLimit, &cut)
		clear(span)
		maps.Copy(span, fresh)
		if clientLen(encodeJSON(span)) <= limit {
			return cut, nil
		}
		if valueLimit <= traceValueFloor {
			break
		}
	}
	if events, ok := span["events"].([]any); ok && len(events) > 0 {
		kept := keepFittingPrefix(span, len(events), limit, func(n int) { span["events"] = events[:n] })
		notes = append(notes, fmt.Sprintf("%s shows the first %d of %d to fit the size limit.", tracePath(path, "events"), kept, len(events)))
	}
	if attributes, ok := span["attributes"].(map[string]any); ok && len(attributes) > 0 && clientLen(encodeJSON(span)) > limit {
		names := slices.Sorted(maps.Keys(attributes))
		kept := keepFittingPrefix(span, len(names), limit, func(n int) {
			subset := make(map[string]any, n)
			for _, name := range names[:n] {
				subset[name] = attributes[name]
			}
			span["attributes"] = subset
		})
		notes = append(notes, fmt.Sprintf("%s shows the first %d of %d by name to fit the size limit.", tracePath(path, "attributes"), kept, len(names)))
	}
	if clientLen(encodeJSON(span)) > limit {
		id := span["span_id"]
		clear(span)
		span["span_id"] = id
		notes = []string{"Only the span ID fits here."}
		cut = nil
	} else if len(cut) > 0 {
		// Recompute cuts on the retained original values. Dots and brackets in
		// attribute names make it ambiguous to filter by the displayed paths.
		retained := decodeTraceObject(original)
		if events, ok := span["events"].([]any); ok {
			retained["events"] = retained["events"].([]any)[:len(events)]
		}
		if attrs, ok := span["attributes"].(map[string]any); ok {
			maps.DeleteFunc(retained["attributes"].(map[string]any), func(key string, _ any) bool {
				_, kept := attrs[key]
				return !kept
			})
		}
		cut = nil
		cutLongValues(retained, path, valueLimit, &cut)
	}
	return cut, notes
}

// keepFittingPrefix applies the longest prefix, of at most n entries, with
// which span fits within limit, and returns its length.
func keepFittingPrefix(span map[string]any, n, limit int, apply func(int)) int {
	kept := max(sort.Search(n+1, func(k int) bool {
		apply(k)
		return clientLen(encodeJSON(span)) > limit
	})-1, 0)
	apply(kept)
	return kept
}

func tracePath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func decodeTraceObject(data []byte) map[string]any {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var object map[string]any
	_ = decoder.Decode(&object)
	return object
}

// traceListPlan is the list a call reads: its scope, its view, and the kind its
// cursors carry, so a cursor made for one list is refused by another.
func traceListPlan(call *traceDetailsCall) (scope, view, kind string) {
	scope = call.scope
	if scope == "" {
		scope = traceScopeAll
		if call.spanID != "" {
			scope = "descendants"
		}
	}
	if len(call.views) > 0 {
		view = call.views[0]
	}
	return scope, view, traceCallKind(call.traceID, call.spanID, scope, view, call.filter, call.selectFields)
}

// fitTraceItems keeps the leading items of a span list that fit within room,
// each with its long values cut. A first item too long by itself has its span
// fitted instead, and notes say what it lost.
func fitTraceItems(items []any, field string, room int) (shown []any, cut traceCuts, notes []string, firstShortened bool) {
	shown = make([]any, 0, len(items))
	size := 0
	for i, item := range items {
		var itemCuts traceCuts
		path := fmt.Sprintf("%s[%d]", field, i)
		obj, _ := item.(map[string]any)
		span, _ := obj["span"].(map[string]any)
		if i == 0 && span != nil && clientLen(encodeJSON(item)) >= room {
			original := encodeJSON(span)
			overhead := clientLen(encodeJSON(item)) - clientLen(original) + 1
			itemCuts, notes = fitTraceSpan(span, path+".span", original, room-overhead, traceValueCut)
			if len(notes) > 0 {
				firstShortened = true
				if len(itemCuts) == 0 {
					notes = append(notes, "Open the span with spanId to read more.")
				}
			}
		} else {
			cutLongValues(item, path, traceValueCut, &itemCuts)
		}
		size += clientLen(encodeJSON(item)) + 1
		if len(shown) > 0 && size > room {
			break
		}
		cut = append(cut, itemCuts...)
		shown = append(shown, item)
	}
	return shown, cut, notes, firstShortened
}

func (h *Handler) traceSpanList(ctx context.Context, client signozclient.Client, call *traceDetailsCall, webURL string) *mcp.CallToolResult {
	scope, view, kind := traceListPlan(call)
	position, errResult := decodeTraceCursor(call.cursor, kind)
	if errResult != nil {
		return errResult
	}
	data, errResult := h.fetchTrace(ctx, call.traceID, "spans", map[string]string{"items": "array", "total": "number"}, func() (json.RawMessage, error) {
		return client.ListTraceSpans(ctx, call.traceID, call.spanID, traceScopeRoutes[scope], view, call.filter, call.selectFields, position.Offset, call.limit)
	})
	if errResult != nil {
		return errResult
	}

	total, errResult := h.traceListTotal(ctx, call.traceID, data)
	if errResult != nil {
		return errResult
	}
	items, _ := data["items"].([]any)
	delete(data, "items")
	room := traceResultLimit - traceNoteRoom - clientLen(encodeJSON(data))
	shown, cut, notes, firstShortened := fitTraceItems(items, "items", room)
	if firstShortened {
		data["firstSpanShortened"] = true
	}
	data["items"] = shown

	last := position.Offset + len(shown)
	pagination := map[string]any{"hasMore": len(shown) > 0 && int64(last) < total}
	switch {
	case len(shown) == 0:
		if int64(last) < total {
			pagination["incomplete"] = true
			h.warnEmptyTracePage(ctx, last, total)
			notes = append(notes, "SigNoz reported more spans but returned an empty page. Retry without cursor.")
		}
		notes = append(notes, fmt.Sprintf("No spans on this page; %d match in all.", total))
	case int64(last) < total:
		next := encodeTraceCursor(traceCursor{Kind: kind, Offset: last})
		pagination["nextCursor"] = next
		ended := ""
		if len(shown) < len(items) {
			ended = " The page ended early at the size limit."
		}
		notes = append(notes, fmt.Sprintf("Items %d to %d of %d.%s More exist: call again with cursor %q and the same traceId, spanId, scope, view, filter, and selectFields.",
			position.Offset+1, last, total, ended, next))
	default:
		notes = append(notes, fmt.Sprintf("Items %d to %d of %d. This is the last page.", position.Offset+1, last, total))
	}
	data["pagination"] = pagination
	notes = append(notes, unusedTraceInputs(call, true)...)
	if len(shown) > 0 && len(call.selectFields) == 0 {
		notes = append(notes, "Empty attributes and events can mean they were not selected. Use selectFields for list attributes or spanId for one span and its events.")
	}
	if len(cut) > 0 {
		cut.record(data)
		notes = append(notes, cut.note())
	}
	if warnings, ok := data["warnings"].([]any); ok {
		if clientLen(encodeJSON(warnings)) <= 512 {
			for _, warning := range warnings {
				if message, ok := warning.(string); ok {
					notes = append(notes, message)
				}
			}
		} else {
			notes = append(notes, "Check warnings for the fields SigNoz could not find.")
		}
	}
	return h.traceResult(ctx, data, webURL, notes)
}

// traceListTotal reads the total of a span list, which pages and notes count
// from: a non-negative integer, or the list is SigNoz's answer in an unexpected shape.
func (h *Handler) traceListTotal(ctx context.Context, traceID string, data map[string]any) (int64, *mcp.CallToolResult) {
	total, _, valid := looseInt(data["total"])
	if !valid || total < 0 {
		return 0, h.traceShapeError(ctx, traceID, "spans", "data.total must be a non-negative integer")
	}
	return total, nil
}

// warnEmptyTracePage logs a span list page SigNoz returned empty below its own total.
func (h *Handler) warnEmptyTracePage(ctx context.Context, offset int, total int64) {
	h.logger.WarnContext(ctx, "Empty trace page before the reported total", slog.Int("offset", offset), slog.Int64("total", total))
}

func (h *Handler) traceThread(ctx context.Context, client signozclient.Client, call *traceDetailsCall, webURL string) *mcp.CallToolResult {
	kind := traceCallKind(call.traceID, traceThreadView)
	position, errResult := decodeTraceCursor(call.cursor, kind)
	if errResult != nil {
		return errResult
	}
	fetch := func(limit int) (map[string]any, *mcp.CallToolResult) {
		return h.fetchTrace(ctx, call.traceID, "thread", map[string]string{"spans": "array"}, func() (json.RawMessage, error) {
			return client.GetTraceThread(ctx, call.traceID, limit, position.Thread)
		})
	}
	limit := call.limit
	if position.Digest != "" {
		limit = 1
	}
	data, errResult := fetch(limit)
	if errResult != nil {
		return errResult
	}
	spans, _ := data["spans"].([]any)
	fit := make([]any, 0, len(spans))
	size := 0
	var window []byte
	for _, span := range spans {
		span = trimTraceThreadSpan(span)
		raw := encodeJSON(span)
		size += clientLen(raw)
		if size > traceResultLimit-traceNoteRoom || position.Digest != "" {
			if len(fit) == 0 {
				window = raw
				fit = append(fit, span)
			}
			break
		}
		fit = append(fit, span)
		size++ // comma between spans
	}

	notes := unusedTraceInputs(call, true)
	if position.Digest != "" && len(fit) == 0 {
		return validationError("cursor", "the thread span is no longer available. Restart without cursor")
	}
	next, _ := data["nextCursor"].(string)
	if len(fit) < len(spans) {
		shorter, same, errResult := h.shortThreadCursor(ctx, call.traceID, fit, fetch)
		if errResult != nil {
			return errResult
		}
		if !same {
			return validationError("cursor", "the thread changed while reading this page. Restart without cursor")
		}
		next = shorter
		notes = append(notes, "The page ended early at the size limit.")
	}
	const spanNote = "Open a span with spanId for attributes, resource attributes, links and events."
	if window != nil {
		notes = append(notes, spanNote)
		return h.traceWindow(ctx, position, window, webURL, next, notes)
	}
	pagination := map[string]any{"hasMore": next != ""}
	if next != "" {
		cursor := encodeTraceCursor(traceCursor{Kind: kind, Thread: next})
		pagination["nextCursor"] = cursor
		notes = append(notes, fmt.Sprintf(`For the next spans, send traceId, view "thread" and cursor %q.`, cursor))
	} else {
		notes = append(notes, "No more spans follow this thread page.")
	}
	notes = append(notes, fmt.Sprintf("%d spans of the conversation in time order, with their messages. %s", len(fit), spanNote))
	return h.traceResult(ctx, map[string]any{"spans": fit, "pagination": pagination}, webURL, notes)
}

// shortThreadCursor asks SigNoz again for only the spans kept of a thread
// page. SigNoz builds the cursor, so this is how the next page starts at the
// first span left out. same is false when the shorter page does not start with
// the kept spans: a late span changed the thread between the two requests, and
// no cursor is safe to give.
func (h *Handler) shortThreadCursor(ctx context.Context, traceID string, kept []any, fetch func(limit int) (map[string]any, *mcp.CallToolResult)) (next string, same bool, errResult *mcp.CallToolResult) {
	shorter, errResult := fetch(len(kept))
	if errResult != nil {
		return "", false, errResult
	}
	refetched, _ := shorter["spans"].([]any)
	if !slices.EqualFunc(kept, refetched, sameThreadSpan) {
		return "", false, nil
	}
	next, _ = shorter["nextCursor"].(string)
	if next == "" {
		return "", true, h.traceShapeError(ctx, traceID, "thread", "shortened page has no nextCursor")
	}
	return next, true, nil
}

func sameThreadSpan(a, b any) bool {
	left, _ := a.(map[string]any)
	right, _ := b.(map[string]any)
	id, _ := left["span_id"].(string)
	return id != "" && id == right["span_id"]
}

// Fields SigNoz adds to a thread span later pass through.
func trimTraceThreadSpan(raw any) any {
	span, ok := raw.(map[string]any)
	if !ok {
		return raw
	}
	if resource, ok := span["resource"].(map[string]any); ok {
		span["service.name"] = resource["service.name"]
	}
	for _, key := range []string{"attributes", "resource", "events", "references"} {
		delete(span, key)
	}
	return span
}

// fetchTrace decodes the data object of a trace route. A response whose keys
// the handler reads are missing or of another JSON type is reported, not read as empty.
func (h *Handler) fetchTrace(ctx context.Context, traceID, route string, required map[string]string, call func() (json.RawMessage, error)) (map[string]any, *mcp.CallToolResult) {
	body, err := call()
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to get trace details", err, slog.String("traceId", traceID), slog.String("route", route))
		if errors.Is(err, signozclient.ErrNonJSONResponse) {
			err = fmt.Errorf("could not fetch trace %s. %w", route, err)
		}
		return nil, upstreamError(err)
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	decodeErr := decoder.Decode(&envelope)
	for key, kind := range required {
		if got := jsonKind(envelope.Data[key]); got != kind {
			decodeErr = fmt.Errorf("data.%s is %s, not %s", key, got, kind)
		}
	}
	if route == "thread" {
		if v, present := envelope.Data["nextCursor"]; present && jsonKind(v) != "string" {
			decodeErr = fmt.Errorf("data.nextCursor is %s, expected string", jsonKind(v))
		}
	}
	if decodeErr != nil || envelope.Data == nil {
		problem := "data is missing"
		if decodeErr != nil {
			problem = decodeErr.Error()
		}
		return nil, h.traceShapeError(ctx, traceID, route, problem)
	}
	return envelope.Data, nil
}

func (h *Handler) traceShapeError(ctx context.Context, traceID, route, problem string) *mcp.CallToolResult {
	h.logger.WarnContext(ctx, "Unexpected response shape from a trace details route", slog.String("traceId", traceID), slog.String("route", route), slog.String("problem", problem))
	return upstreamResponseError(fmt.Sprintf("SigNoz returned the trace %s in an unexpected shape. Retry and report it if it persists", route))
}

func traceNotesSize(notes []string) int {
	size := clientLen(encodeJSON(notes))
	for _, note := range notes {
		size += clientLen([]byte(note))
	}
	return size
}

func (h *Handler) traceResult(ctx context.Context, payload map[string]any, webURL string, notes []string) *mcp.CallToolResult {
	if webURL != "" {
		payload["webUrl"] = webURL
	}
	res := structuredResultWithNotes(ctx, h.logger, encodeJSON(payload), notes...)
	h.checkTraceResultSize(ctx, res)
	return res
}

// traceResultTextSize is the size of a result's text blocks as a client counts them.
func traceResultTextSize(res *mcp.CallToolResult) int {
	size := 0
	for _, block := range res.Content {
		if text, ok := mcp.AsTextContent(block); ok {
			size += clientLen([]byte(text.Text))
		}
	}
	return size
}

// checkTraceResultSize logs and notes a result over traceResultLimit, as a client counts it.
func (h *Handler) checkTraceResultSize(ctx context.Context, res *mcp.CallToolResult) {
	size := traceResultTextSize(res)
	if size > traceResultLimit {
		h.logger.WarnContext(ctx, "Trace details result is over the size limit", slog.Int("size", size), slog.Int("limit", traceResultLimit))
		appendNotes(ctx, h.logger, res, "This result exceeds the size target. Your client may shorten it.")
	}
}

func jsonKind(value any) string {
	switch value.(type) {
	case []any:
		return "array"
	case map[string]any:
		return "object"
	case json.Number:
		return "number"
	case string:
		return "string"
	case bool:
		return "boolean"
	case nil:
		return "null"
	}
	return "unknown"
}

// unusedTraceInputs names the inputs a result did not use, so none is ignored silently.
func unusedTraceInputs(call *traceDetailsCall, list bool) []string {
	var notes []string
	if call.includeOverview {
		notes = append(notes, "includeOverview applies only to traceId with spanId alone; it was not used.")
	}
	if !list && len(call.selectFields) > 0 {
		notes = append(notes, "Use selectFields with a list or a single span. It was ignored for this overview.")
	}
	return notes
}

type traceCut struct {
	Path        string `json:"path"`
	TotalLength int    `json:"totalLength"`
}

type traceCuts []traceCut

func (cut traceCuts) record(payload map[string]any) {
	if len(cut) > 0 {
		payload["truncatedFields"] = cut.sample()
		payload["truncatedFieldCount"] = len(cut)
	}
}

func (cut traceCuts) note() string {
	if len(cut) == 0 {
		return ""
	}
	return "Shortened values include " + cut.list() + ". Open a span with spanId to read more."
}

func (cut traceCuts) sample() traceCuts {
	// Leave half of the reserve for pagination and warnings. Each path
	// appears in metadata, structured notes and the trailing note.
	size := 0
	for i, c := range cut {
		size += clientLen(encodeJSON(c))
		if i == 8 || size > traceNoteRoom/6 {
			return cut[:i]
		}
	}
	return cut
}

func (cut traceCuts) list() string {
	var names []string
	sample := cut.sample()
	if len(sample) == 0 {
		return fmt.Sprintf("%d values with long field names", len(cut))
	}
	for _, c := range sample {
		names = append(names, fmt.Sprintf("%s (%d characters)", c.Path, c.TotalLength))
	}
	if len(cut) > len(sample) {
		names = append(names, fmt.Sprintf("and %d more", len(cut)-len(sample)))
	}
	return strings.Join(names, ", ")
}

func cutLongValues(value any, path string, limit int, cut *traceCuts) any {
	switch typed := value.(type) {
	case string:
		if len(typed) <= limit {
			return typed
		}
		length := utf8.RuneCountInString(typed)
		if length <= limit {
			return typed
		}
		*cut = append(*cut, traceCut{path, length})
		// Count the marker within the preview so shortening cannot enlarge a value.
		marker := fmt.Sprintf("… [cut: %d characters]", length)
		end := traceByteOffset(typed, limit-len(marker))
		return typed[:end] + marker
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(typed)) {
			item := typed[key]
			child := key
			if path != "" {
				child = path + "." + key
			}
			typed[key] = cutLongValues(item, child, limit, cut)
		}
	case []any:
		for i, item := range typed {
			typed[i] = cutLongValues(item, fmt.Sprintf("%s[%d]", path, i), limit, cut)
		}
	}
	return value
}

type traceCursor struct {
	Kind   string `json:"k"`
	Offset int    `json:"o,omitempty"`
	Thread string `json:"t,omitempty"`
	Digest string `json:"d,omitempty"`
}

func traceCallKind(parts ...any) string {
	return traceDigest(encodeJSON(parts))
}

func traceDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:6])
}

func encodeTraceCursor(cursor traceCursor) string {
	return base64.RawURLEncoding.EncodeToString(encodeJSON(cursor))
}

func decodeTraceCursor(encoded, kind string) (traceCursor, *mcp.CallToolResult) {
	if encoded == "" {
		return traceCursor{Kind: kind}, nil
	}
	var cursor traceCursor
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(raw, &cursor) != nil {
		return traceCursor{}, validationError("cursor", "is not valid: pass the cursor of the previous result unchanged")
	}
	if cursor.Kind != kind || cursor.Offset < 0 {
		return traceCursor{}, validationError("cursor", "belongs to a different call: send it with the same traceId, spanId, scope, view, filter, and selectFields as the call that returned it")
	}
	return cursor, nil
}

func encodeJSON(value any) []byte {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return []byte("null")
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte("\n"))
}

// clientLen is the length a client counts for a text block: the text as a JSON string.
func clientLen(text []byte) int {
	quoted, err := json.Marshal(string(text))
	if err != nil {
		return len(text)
	}
	return len(quoted)
}
