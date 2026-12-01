package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

// resultSizeDecorator bounds the text of a successful tool result to
// config.MaxResultChars. MCP clients reject or file away a result above their
// own limit (some save anything over 50,000 characters to a file), so
// an agent that asked for 100 traces would otherwise never see them.
//
// Tools that declare an output schema are left alone: their structured
// content has to stay complete to validate against that schema.
func (h *Handler) resultSizeDecorator(tool mcp.Tool, next mcp.ToolHandlerFunc) mcp.ToolHandlerFunc {
	if tool.OutputSchema != nil {
		return next
	}
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		result, err := next(ctx, req)
		if err != nil || result == nil || result.IsError || h.config == nil {
			return result, err
		}
		bounded, originalChars, truncated := truncateToolResult(result, h.config.MaxResultChars, resultTruncationAdvice(tool.Name, req))
		if truncated && h.logger != nil {
			h.logger.WarnContext(ctx, "tool result truncated to the configured size cap",
				slog.String("gen_ai.tool.name", tool.Name),
				slog.Int("result.chars", originalChars),
				slog.Int("result.max_chars", h.config.MaxResultChars))
		}
		return bounded, nil
	}
}

// truncationAdvice is what a cut result tells the agent to do next. rows names
// the unit of the payload's rows in the note.
type truncationAdvice struct {
	rows string
	text string
}

const defaultTruncationAdvice = `Call again with a smaller "limit" or a narrower time range, filter or field selection.`

// traceDetailsToolName is the tool whose advice differs: it takes only a trace
// ID, so there is no limit or filter to narrow, and its page is newest-first,
// which leaves the slow spans of a large trace in the cut part.
const traceDetailsToolName = "signoz_get_trace_details"

// resultTruncationAdvice returns the advice for the tool whose result is cut.
// signoz_get_trace_details points to signoz_search_traces, which can order a
// trace's spans by duration and bound them with a limit. The call carries a
// start of 1000000000000 (the earliest 13-digit millisecond timestamp, the
// same floor get_trace_details uses), because search_traces otherwise looks
// only at the last hour and returns nothing for an older trace.
func resultTruncationAdvice(toolName string, req mcp.CallToolRequest) truncationAdvice {
	if toolName == traceDetailsToolName {
		args, _ := req.Params.Arguments.(map[string]any)
		traceID, _ := args["traceId"].(string)
		return truncationAdvice{
			rows: "spans",
			text: fmt.Sprintf(
				"This tool has no limit or filter. To get the slowest spans of this trace in a bounded result, "+
					`call signoz_search_traces with filter "trace_id = %s", `+
					`selectFields "name,duration_nano,span_id,parent_span_id,service.name", `+
					`start "1000000000000", orderBy "duration_nano desc" and limit 100.`,
				querybuilder.QuoteFilterLiteral(traceID)),
		}
	}
	return truncationAdvice{rows: "rows", text: defaultTruncationAdvice}
}

// truncateToolResult returns result unchanged when its text blocks total at
// most maxChars characters. Otherwise it returns a copy whose first text block
// is cut to fit, with a note appended through appendNotes that says what was
// cut. A structured result keeps a small StructuredContent that carries only
// the notes, because its full structured payload would repeat the cut text.
// originalChars is the text size before truncation.
func truncateToolResult(result *mcp.CallToolResult, maxChars int, advice truncationAdvice) (bounded *mcp.CallToolResult, originalChars int, truncated bool) {
	if maxChars <= 0 {
		return result, 0, false
	}
	total := 0
	firstIndex := -1
	for i, content := range result.Content {
		text, ok := mcp.AsTextContent(content)
		if !ok {
			continue
		}
		if firstIndex < 0 {
			firstIndex = i
		}
		total += utf8.RuneCountInString(text.Text)
	}
	if firstIndex < 0 || total <= maxChars {
		return result, total, false
	}

	first, _ := mcp.AsTextContent(result.Content[firstIndex])
	others := total - utf8.RuneCountInString(first.Text)
	// The note reports how many rows are complete in the cut, which depends on
	// the cut. Size it for the largest possible count (every row) so the final
	// note is never longer and the result stays within the cap.
	rowTotal, rowsKnown := countQueryRangeRows([]byte(first.Text))
	sizing := rowTotal
	if !rowsKnown {
		sizing = -1
	}
	keep := max(maxChars-others-utf8.RuneCountInString(resultTruncatedNote(total, maxChars, advice, sizing, rowTotal)), 0)
	cutText := firstRunes(first.Text, keep)
	shown := -1
	if rowsKnown {
		shown = completeQueryRangeRows(cutText)
	}
	note := resultTruncatedNote(total, maxChars, advice, shown, rowTotal)

	cut := *first
	cut.Text = cutText
	// A new result rather than writes to .Content: only appendNotes may add
	// blocks. List every exported CallToolResult field here; the test
	// TestTruncateToolResultCopiesEveryResultField fails when the SDK adds one.
	// The SDK's unexported fields mark an input-required result, which no tool
	// here returns.
	out := &mcp.CallToolResult{
		Meta:          result.Meta,
		Content:       slices.Clone(result.Content),
		IsError:       result.IsError,
		InputRequests: result.InputRequests,
		RequestState:  result.RequestState,
	}
	out.Content[firstIndex] = &cut
	appendNotes(context.Background(), nil, out, note)
	if result.StructuredContent != nil {
		// Set after appendNotes so block 0 stays the cut text. A client that
		// reads only StructuredContent gets the notes, including this one.
		out.StructuredContent = map[string]any{resultNotesKey: append(priorStructuredNotes(result), note)}
	}
	return out, total, true
}

// priorStructuredNotes returns the notes appendNotes listed in the result's
// StructuredContent. A payload's own "notes" field is not one of them.
func priorStructuredNotes(result *mcp.CallToolResult) []string {
	structured, _ := result.StructuredContent.(map[string]any)
	notes, _ := structured[resultNotesKey].([]string)
	return append([]string(nil), notes...)
}

// resultTruncatedNote says what was cut and what to do next. When the payload
// is a query_range body (shown >= 0) it also says how many of its rows are
// complete in the output; shown < 0 means the rows could not be counted.
func resultTruncatedNote(total, maxChars int, advice truncationAdvice, shown, rowTotal int) string {
	var count string
	if shown >= 0 {
		count = fmt.Sprintf(" %d of %d %s are complete in the output above.", shown, rowTotal, advice.rows)
	}
	return fmt.Sprintf(
		"note: result truncated at %d of %d characters (%s); the output above is cut off and incomplete.%s %s",
		maxChars, total, config.MaxResultCharsEnv, count, advice.text)
}

// completeQueryRangeRows counts the rows of a query_range body (the
// data.data.results[].rows[] envelope countQueryRangeRows walks) that are
// complete in prefix, a body cut at an arbitrary character. It stops at the
// first token the cut makes unreadable.
func completeQueryRangeRows(prefix string) int {
	type frame struct {
		isObject  bool
		expectKey bool
		key       string // the key this frame is the value of; "" inside an array
		name      string
	}
	dec := json.NewDecoder(strings.NewReader(prefix))
	var stack []frame
	rows := 0
	for {
		token, err := dec.Token()
		if err != nil {
			return rows
		}
		delim, isDelim := token.(json.Delim)
		switch {
		case isDelim && (delim == '{' || delim == '['):
			name := ""
			if n := len(stack); n > 0 && stack[n-1].isObject {
				name = stack[n-1].key
			}
			stack = append(stack, frame{isObject: delim == '{', expectKey: delim == '{', name: name})
		case isDelim:
			closed := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if n := len(stack); n > 0 && stack[n-1].isObject {
				stack[n-1].expectKey = true
			}
			// A closed object inside results[].rows[]: root > data > data >
			// results > result > rows > row.
			if closed.isObject && len(stack) == 6 &&
				stack[1].name == "data" && stack[2].name == "data" &&
				stack[3].name == "results" && stack[5].name == "rows" {
				rows++
			}
		default:
			if n := len(stack); n > 0 && stack[n-1].isObject {
				if stack[n-1].expectKey {
					stack[n-1].key, _ = token.(string)
					stack[n-1].expectKey = false
				} else {
					stack[n-1].expectKey = true
				}
			}
		}
	}
}

func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
