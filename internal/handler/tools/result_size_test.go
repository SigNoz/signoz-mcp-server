package tools

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func textBlocks(result *mcp.CallToolResult) []string {
	var out []string
	for _, content := range result.Content {
		if text, ok := mcp.AsTextContent(content); ok {
			out = append(out, text.Text)
		}
	}
	return out
}

func TestTruncateToolResultKeepsWholeCharactersAndLaterNotes(t *testing.T) {
	original := mcp.NewToolResultStructured(map[string]any{"k": "v"}, strings.Repeat("é", 400))
	original.Content = append(original.Content, mcp.NewTextContent("note: more rows may follow."))

	bounded, originalChars, truncated := truncateToolResult(original, 300, resultTruncationAdvice("any_tool", mcp.CallToolRequest{}))
	if !truncated {
		t.Fatal("a 427-character result was not truncated at 300")
	}
	if want := 400 + len("note: more rows may follow."); originalChars != want {
		t.Fatalf("originalChars = %d, want %d", originalChars, want)
	}
	blocks := textBlocks(bounded)
	if len(blocks) != 3 {
		t.Fatalf("blocks = %d, want payload, the earlier note and the truncation note", len(blocks))
	}
	total := 0
	for _, block := range blocks {
		if !utf8.ValidString(block) {
			t.Fatalf("block is not valid UTF-8 after the cut: %q", block)
		}
		total += utf8.RuneCountInString(block)
	}
	if total > 300 {
		t.Fatalf("truncated text is %d characters, want at most 300", total)
	}
	if blocks[1] != "note: more rows may follow." {
		t.Fatalf("an existing note was changed: %q", blocks[1])
	}
	// The cut payload's structured copy is dropped; what is left is the notes.
	// Block 0 stays the cut text (no re-serialization of the notes object).
	structured, _ := bounded.StructuredContent.(map[string]any)
	notes, _ := structured["notes"].([]string)
	if len(structured) != 1 || len(notes) != 1 || notes[0] != blocks[2] {
		t.Fatalf("structured content = %v, want only the truncation note %q", bounded.StructuredContent, blocks[2])
	}
	if !strings.HasPrefix(blocks[0], "éé") || strings.Contains(blocks[0], "notes") {
		t.Fatalf("block 0 is not the cut payload: %.40q", blocks[0])
	}
	if original.StructuredContent == nil || utf8.RuneCountInString(textBlocks(original)[0]) != 400 {
		t.Fatal("truncation mutated the handler's own result")
	}
}

func TestTruncateToolResultLeavesSmallAndDisabledResultsAlone(t *testing.T) {
	small := mcp.NewToolResultText(strings.Repeat("x", 300))
	if got, _, truncated := truncateToolResult(small, 300, truncationAdvice{}); truncated || got != small {
		t.Fatal("a result exactly at the cap must pass through untouched")
	}
	large := mcp.NewToolResultText(strings.Repeat("x", 301))
	if got, _, truncated := truncateToolResult(large, 0, truncationAdvice{}); truncated || got != large {
		t.Fatal("a non-positive cap disables truncation")
	}
}

func TestResultSizeDecoratorSkipsErrorsAndSchemaBoundTools(t *testing.T) {
	h := &Handler{config: &config.Config{MaxResultChars: 100}}
	big := strings.Repeat("x", 500)
	handler := func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText(big), nil
	}

	plain := h.resultSizeDecorator(mcp.NewTool("plain"), handler)
	result, err := plain(context.Background(), mcp.CallToolRequest{})
	if err != nil || utf8.RuneCountInString(textBlocks(result)[0]) >= 500 {
		t.Fatalf("a tool without an output schema was not bounded (err=%v)", err)
	}

	bound := mcp.NewTool("bound")
	bound.OutputSchema = map[string]any{"type": "object"}
	result, err = h.resultSizeDecorator(bound, handler)(context.Background(), mcp.CallToolRequest{})
	if err != nil || textBlocks(result)[0] != big {
		t.Fatalf("a tool with an output schema must keep its full result (err=%v)", err)
	}

	failing := h.resultSizeDecorator(mcp.NewTool("failing"), func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultError(big), nil
	})
	result, err = failing(context.Background(), mcp.CallToolRequest{})
	if err != nil || textBlocks(result)[0] != big {
		t.Fatalf("an error result must not be cut (err=%v)", err)
	}
}

func TestTruncateToolResultKeepsEarlierStructuredNotes(t *testing.T) {
	res := structuredResultWithNotes(context.Background(), nil,
		[]byte(`{"rows":"`+strings.Repeat("x", 500)+`"}`), "note: more spans exist")
	bounded, _, truncated := truncateToolResult(res, 200, truncationAdvice{text: "Narrow it."})
	if !truncated {
		t.Fatal("result was not truncated")
	}
	structured, _ := bounded.StructuredContent.(map[string]any)
	notes, _ := structured["notes"].([]string)
	if len(notes) != 2 || notes[0] != "note: more spans exist" || !strings.Contains(notes[1], "result truncated") {
		t.Fatalf("structured notes = %q, want the earlier note then the truncation note", notes)
	}
	blocks := textBlocks(bounded)
	if len(blocks) != 3 || blocks[1] != "note: more spans exist" || blocks[2] != notes[1] {
		t.Fatalf("text blocks = %q, want the cut payload, the earlier note and the truncation note", blocks)
	}
	if original, _ := res.StructuredContent.(map[string]any); len(original) < 2 {
		t.Fatalf("truncation changed the handler's own structured content: %v", res.StructuredContent)
	}
}

func TestTruncateToolResultCopiesEveryResultField(t *testing.T) {
	original := mcp.NewToolResultText(strings.Repeat("x", 500))
	set := reflect.ValueOf(original).Elem()
	for i := range set.NumField() {
		field := set.Type().Field(i)
		if field.Name == "Content" || field.Name == "StructuredContent" || !field.IsExported() {
			continue
		}
		switch field.Type.Kind() {
		case reflect.String:
			set.Field(i).SetString("state")
		case reflect.Map:
			value := reflect.MakeMap(field.Type)
			value.SetMapIndex(reflect.New(field.Type.Key()).Elem(), reflect.New(field.Type.Elem()).Elem())
			set.Field(i).Set(value)
		case reflect.Bool:
			set.Field(i).SetBool(true)
		default:
			t.Fatalf("CallToolResult.%s has kind %s: teach this test to set it and copy it in truncateToolResult", field.Name, field.Type.Kind())
		}
	}
	// The decorator never cuts an IsError result, but the copy must not reset
	// the field if it is ever called with one.
	bounded, _, truncated := truncateToolResult(original, 100, truncationAdvice{})
	if !truncated {
		t.Fatal("result was not truncated")
	}
	got := reflect.ValueOf(bounded).Elem()
	for i := range set.NumField() {
		name := set.Type().Field(i).Name
		if name == "Content" || name == "StructuredContent" || !set.Type().Field(i).IsExported() {
			continue
		}
		if !reflect.DeepEqual(got.Field(i).Interface(), set.Field(i).Interface()) {
			t.Errorf("the truncated copy dropped CallToolResult.%s", name)
		}
	}
}

func TestResultTruncationAdviceForTraceDetails(t *testing.T) {
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"traceId": "ab'cd"}
	advice := resultTruncationAdvice("signoz_get_trace_details", req)
	for _, want := range []string{
		`signoz_search_traces`, `filter "trace_id = 'ab\'cd'"`,
		`selectFields "name,duration_nano,span_id,parent_span_id,service.name"`,
		`start "1000000000000"`, `orderBy "duration_nano desc"`, `limit 100`,
	} {
		if !strings.Contains(advice.text, want) {
			t.Errorf("advice %q lacks %q", advice.text, want)
		}
	}
	if advice.rows != "spans" {
		t.Errorf("rows = %q, want spans", advice.rows)
	}
	if other := resultTruncationAdvice("signoz_search_traces", req); other.text != defaultTruncationAdvice || other.rows != "rows" {
		t.Errorf("another tool got the trace advice: %+v", other)
	}
}

func queryRangeText(rowCount int) string {
	rows := make([]string, rowCount)
	for i := range rows {
		rows[i] = fmt.Sprintf(`{"data":{"i":%d,"name":"span %d","attributes":{"k":["a","b"]}}}`, i, i)
	}
	return `{"status":"success","data":{"type":"raw","data":{"results":[{"queryName":"A","rows":[` +
		strings.Join(rows, ",") + `]}]}}}`
}

func TestTruncatedNoteCountsCompleteRows(t *testing.T) {
	body := queryRangeText(100)
	res := mcp.NewToolResultText(body)
	bounded, _, truncated := truncateToolResult(res, 2000, truncationAdvice{rows: "spans", text: "Narrow it."})
	if !truncated {
		t.Fatal("result was not truncated")
	}
	blocks := textBlocks(bounded)
	note := blocks[len(blocks)-1]
	if got := totalRunes(blocks); got > 2000 {
		t.Fatalf("result is %d characters, want at most 2000", got)
	}
	// Rows are not all the same width, so count them in the cut text itself.
	wantShown := strings.Count(blocks[0], `"attributes":{"k":["a","b"]}}}`)
	if wantShown == 0 || wantShown >= 100 {
		t.Fatalf("fixture shows %d complete rows, want some but not all of 100", wantShown)
	}
	want := fmt.Sprintf(" %d of 100 spans are complete in the output above. Narrow it.", wantShown)
	if !strings.Contains(note, want) {
		t.Fatalf("note = %q, want it to contain %q", note, want)
	}

	plain := mcp.NewToolResultText(strings.Repeat("x", 500))
	cut, _, _ := truncateToolResult(plain, 300, truncationAdvice{rows: "rows", text: "Narrow it."})
	if last := textBlocks(cut); strings.Contains(last[len(last)-1], "complete in the output") {
		t.Fatalf("a payload that is not a row envelope got a row count: %q", last[len(last)-1])
	}
}

func TestCompleteQueryRangeRows(t *testing.T) {
	body := queryRangeText(3)
	tests := []struct {
		name   string
		prefix string
		want   int
	}{
		{"whole body", body, 3},
		{"cut inside the third row", body[:strings.LastIndex(body, `"name"`)], 2},
		{"cut before any row", body[:strings.Index(body, `"rows":[`)+8], 0},
		{"empty", "", 0},
		{"rows of another shape are not counted", `{"data":{"rows":[{"a":1},{"a":2}]}}`, 0},
		{"nested objects are not rows", `{"data":{"data":{"results":[{"rows":[{"x":{"y":1}}],"meta":[{"z":1}]}]}}}`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := completeQueryRangeRows(tt.prefix); got != tt.want {
				t.Fatalf("completeQueryRangeRows = %d, want %d", got, tt.want)
			}
		})
	}
}

func totalRunes(blocks []string) int {
	total := 0
	for _, block := range blocks {
		total += utf8.RuneCountInString(block)
	}
	return total
}
