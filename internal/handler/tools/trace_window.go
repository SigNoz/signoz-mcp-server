package tools

import (
	"context"
	"fmt"
	"sort"
	"unicode/utf8"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func traceByteOffset(text string, characters int) int {
	end := 0
	for range characters {
		_, width := utf8.DecodeRuneInString(text[end:])
		end += width
	}
	return end
}

// A page cursor advances by span. Offsets stay inside one value on the current
// page, including formatted messages the raw span endpoint cannot return.
func (h *Handler) traceWindow(ctx context.Context, call *traceDetailsCall, value any, webURL string, pagination map[string]any, notes []string) *mcp.CallToolResult {
	text, isText := value.(string)
	if !isText {
		text = string(encodeJSON(value))
	}
	length := utf8.RuneCountInString(text)
	if call.offset > length {
		return validationErrorf("offset", "must be between 0 and %d for this value", length)
	}
	text = text[traceByteOffset(text, call.offset):]
	n := min(length-call.offset, traceResultLimit)
	if call.limit > 0 {
		n = min(n, call.limit)
	}
	// Only materialize the requested prefix, even for a multi-megabyte value.
	remaining := []rune(text[:traceByteOffset(text, n)])
	// Both the result and the text block containing it escape JSON. Budget
	// after escaping, but expose offsets in Unicode code points.
	fits := func(end int) bool {
		return clientLen(encodeJSON(string(remaining[:end]))) <= traceResultLimit-traceNoteRoom
	}
	if !fits(n) {
		n = sort.Search(n, func(i int) bool { return !fits(i + 1) })
	}
	end := call.offset + n
	window := map[string]any{"offset": call.offset, "totalLength": length, "text": string(remaining[:n]), "hasMore": end < length, "format": "json"}
	if isText {
		window["format"] = "text"
	}
	payload := map[string]any{"window": window}
	if pagination != nil {
		payload["pagination"] = pagination
		notes = append(notes, "This window reads the first formatted span on this page. Finish it before using pagination.nextCursor to advance to the next span.")
	}
	if end < length {
		window["nextOffset"] = end
		notes = append(notes, fmt.Sprintf("Read %d of %d characters starting at offset %d. Repeat the same call with offset %d to continue. Keep the current cursor, if any.", n, length, call.offset, end))
	} else {
		notes = append(notes, "This window reaches the end of the value.")
	}
	return h.traceResult(ctx, payload, webURL, notes)
}
