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

// The cursor stays on the current upstream span until its JSON is complete.
// Re-fetching is stateless, so guard against joining pieces from different versions.
func (h *Handler) traceWindow(ctx context.Context, position traceCursor, data []byte, webURL, nextThread string, notes []string) *mcp.CallToolResult {
	digest := traceDigest(data)
	if (position.Digest != "" && position.Digest != digest) || position.Offset >= len(data) || !utf8.RuneStart(data[position.Offset]) {
		return validationError("cursor", "the result changed or the position is invalid. Restart without cursor")
	}
	// Bound the working set even for multi-megabyte values. The last rune of
	// this prefix can be partial only beyond the maximum candidate length.
	remaining := data[position.Offset:]
	prefix := []rune(string(remaining[:min(len(remaining), traceResultLimit*utf8.UTFMax)]))
	n := min(len(prefix), traceResultLimit)
	fits := func(end int) bool {
		return clientLen(encodeJSON(string(prefix[:end]))) <= traceResultLimit-traceNoteRoom
	}
	if !fits(n) {
		n = sort.Search(n, func(i int) bool { return !fits(i + 1) })
	}
	part := string(prefix[:n])
	position.Offset += len(part)
	more := position.Offset < len(data)
	window := map[string]any{"text": part, "totalLength": utf8.RuneCount(data), "hasMore": more}
	pagination := map[string]any{"hasMore": more || nextThread != ""}
	if more {
		position.Digest = digest
		cursor := encodeTraceCursor(position)
		pagination["nextCursor"] = cursor
		notes = append(notes, fmt.Sprintf("Append window.text in order before parsing the JSON. Repeat the same call with cursor %q for the next part.", cursor))
	} else if nextThread != "" {
		cursor := encodeTraceCursor(traceCursor{Kind: position.Kind, Thread: nextThread})
		pagination["nextCursor"] = cursor
		notes = append(notes, fmt.Sprintf("This completes the current span JSON. Repeat the call with cursor %q for the next spans.", cursor))
	} else {
		notes = append(notes, "This completes the JSON. Join the window.text parts in order before parsing it.")
	}
	return h.traceResult(ctx, map[string]any{"window": window, "pagination": pagination}, webURL, notes)
}
