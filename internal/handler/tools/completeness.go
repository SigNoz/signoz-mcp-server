package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
)

func countQueryRangeRows(payload []byte) (int, bool) {
	var envelope struct {
		Data struct {
			Data struct {
				Results queryResultRows `json:"results"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return 0, false
	}
	results := envelope.Data.Data.Results
	return results.rows, results.known
}

// A missing or malformed collection must never imply hasMore=false.
func countDataArrayRows(payload []byte, key string) (int, bool) {
	var resp struct {
		Data map[string]arrayLength `json:"data"`
	}
	if err := json.Unmarshal(payload, &resp); err != nil {
		return 0, false
	}
	array := resp.Data[key]
	return array.elements, array.known
}

// Responses reach 64 MiB. Counting in place avoids copying rows into
// a json.RawMessage at every level.

// In QB v5, null data.data.results means zero rows. A missing or malformed
// rows field in any result invalidates the whole count.
type queryResultRows struct {
	rows  int
	known bool
}

func (q *queryResultRows) UnmarshalJSON(data []byte) error {
	*q = queryResultRows{}
	var results []struct {
		Rows arrayLength `json:"rows"`
	}
	if json.Unmarshal(data, &results) != nil {
		return nil
	}
	rows := 0
	for _, result := range results {
		if !result.Rows.known {
			return nil
		}
		rows += result.Rows.elements
	}
	*q = queryResultRows{rows: rows, known: true}
	return nil
}

// The zero value means unknown. An explicit null is a known empty array.
type arrayLength struct {
	elements int
	known    bool
}

func (a *arrayLength) UnmarshalJSON(data []byte) error {
	*a = arrayLength{}
	var elements []skippedJSON
	if json.Unmarshal(data, &elements) != nil {
		return nil
	}
	*a = arrayLength{elements: len(elements), known: true}
	return nil
}

type skippedJSON struct{}

func (*skippedJSON) UnmarshalJSON([]byte) error { return nil }

// SigNoz uses null for empty collections. Missing or malformed values leave the count unknown.
func decodeArrayOrNull(raw json.RawMessage) ([]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, false
	}
	return arr, true
}

// Without an upstream hasMore flag, a full page only suggests more rows exist.
func completenessNote(returnedRows, limit, offset int, rowsKnown bool) string {
	if !rowsKnown {
		return fmt.Sprintf(
			"note: limit %d applied; this tool cannot count returned rows, so more results may exist. Paginate with \"offset\" (or narrow the query) to be sure.",
			limit)
	}
	hasMore := limit > 0 && returnedRows >= limit
	nextOffset := offset + returnedRows
	if hasMore {
		return fmt.Sprintf(
			"note: returned %d rows (limit %d) — more results likely exist (hasMore=true). Fetch the next page with offset=%d.",
			returnedRows, limit, nextOffset)
	}
	return fmt.Sprintf(
		"note: returned %d rows (limit %d) — all matching results returned (hasMore=false).",
		returnedRows, limit)
}

// An offset on a limit-only tool would repeat the same page. Suggest narrower filters instead.
func limitOnlyCompletenessNote(returnedRows, limit int, rowsKnown bool, narrowHint string) string {
	if !rowsKnown {
		return fmt.Sprintf(
			"note: limit %d applied; this tool cannot count returned rows, so more results may exist. Narrow the result set (%s) to be sure.",
			limit, narrowHint)
	}
	if limit > 0 && returnedRows >= limit {
		return fmt.Sprintf(
			"note: returned %d rows (limit %d) — more results likely exist (hasMore=true). This tool has no offset paging; narrow the result set (%s) to surface the rest.",
			returnedRows, limit, narrowHint)
	}
	return fmt.Sprintf(
		"note: returned %d rows (limit %d) — all matching results returned (hasMore=false).",
		returnedRows, limit)
}

func isTrivialBody(payload []byte) bool {
	switch string(bytes.TrimSpace(payload)) {
	case "", "{}", "[]", "null":
		return true
	default:
		return false
	}
}

// An uncountable nonempty response may signal a renamed field.
func warnRowCountUnknown(ctx context.Context, logger *slog.Logger, toolName string, payload []byte, rowsKnown bool) {
	if rowsKnown || isTrivialBody(payload) {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.WarnContext(ctx,
		"row count unknown on non-empty body",
		slog.String("tool", toolName),
	)
}
