package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/paginate"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
	"github.com/SigNoz/signoz-mcp-server/pkg/timeutil"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

func listResult(ctx context.Context, logger *slog.Logger, payload []byte, limitClamped bool, notes ...string) *mcp.CallToolResult {
	if limitClamped {
		notes = append([]string{fmt.Sprintf(
			"note: limit clamped to %d per page to bound server memory; use \"offset\" to page through more results.",
			paginate.MaxLimit)}, notes...)
	}
	return structuredResultWithNotes(ctx, logger, payload, notes...)
}

// Some MCP clients stringify numbers. Callers need to distinguish a
// missing argument from a malformed one.
func looseInt(v any) (value int64, present bool, ok bool) {
	switch n := v.(type) {
	case nil:
		return 0, false, true
	case int:
		return int64(n), true, true
	case int64:
		return n, true, true
	case float64:
		// Converting an out-of-range float to int64 is implementation-defined.
		if n >= 0x1p63 || n < -0x1p63 || n != math.Trunc(n) {
			return 0, true, false
		}
		return int64(n), true, true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, true, false
		}
		return i, true, true
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false, true
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, true, false
		}
		return i, true, true
	default:
		return 0, true, false
	}
}

func intArg(args map[string]any, key string, defaultVal int) (int, error) {
	value, present, ok := looseInt(args[key])
	if !ok || value < 0 {
		return 0, fmt.Errorf("%s %q %s", validationErrorPrefix, key, nonNegativeIntegerReason(args[key]))
	}
	if !present || value == 0 {
		return defaultVal, nil
	}
	return int(value), nil
}

func pageArgs(args any) (limit, offset int, clamped bool, errResult *mcp.CallToolResult) {
	limit, offset, clamped, err := paginate.ParseParamsClamped(args)
	if paramErr, ok := errors.AsType[*paginate.ParamError](err); ok {
		return 0, 0, false, validationError(paramErr.Field, nonNegativeIntegerReason(paramErr.Value))
	}
	return limit, offset, clamped, nil
}

// A supplied filter of the wrong type must not turn into an unfiltered listing.
func listFilterArg(args map[string]any, hint string) (string, *mcp.CallToolResult) {
	raw, present := args["filter"]
	if !present {
		return "", nil
	}
	filter, ok := raw.(string)
	if !ok {
		return "", validationError("filter", "must be a string. "+hint)
	}
	return strings.TrimSpace(filter), nil
}

func nonNegativeIntegerReason(value any) string {
	return "must be a non-negative integer, as a number or a numeric string; got " + describeArg(value)
}

// Docs search has historically tolerated invalid limits.
func parseLimit(v any, fallback int) int {
	value, present, ok := looseInt(v)
	if !ok || !present || value <= 0 {
		return fallback
	}
	return int(value)
}

// Some clients validate arguments before calling the tool. Advertise both
// forms so they can send native values or strings.
func intOrStringType() mcp.PropertyOption {
	return func(schema map[string]any) {
		schema["type"] = []string{"integer", "string"}
	}
}

func boolOrStringType() mcp.PropertyOption {
	return func(schema map[string]any) {
		schema["type"] = []string{"boolean", "string"}
	}
}

func stringOrStringArrayType() mcp.PropertyOption {
	return func(schema map[string]any) {
		schema["type"] = []string{"array", "string"}
		schema["items"] = map[string]any{"type": "string"}
	}
}

func stringOrArrayType() mcp.PropertyOption {
	return func(schema map[string]any) {
		schema["type"] = []string{"array", "string"}
		schema["items"] = map[string]any{"type": "object"}
	}
}

// The MCP server owns this enum, so new backend request types need explicit support.
var validRequestTypes = map[string]bool{
	"scalar":      true,
	"time_series": true,
}

func readRequestType(args map[string]any) (string, error) {
	raw, present := args["requestType"]
	if !present || raw == nil {
		return "", nil
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf(
			`%s "requestType" must be a string ("scalar" or "time_series")`,
			validationErrorPrefix)
	}
	return s, nil
}

// Each signal supplies its own default for an empty requestType.
func validateRequestType(requestType string) error {
	if requestType == "" {
		return nil
	}
	if !validRequestTypes[requestType] {
		return fmt.Errorf(
			`parameter validation failed: "requestType" %q is invalid. Valid values: "scalar" (one aggregate value) or "time_series" (one value per time bucket)`,
			requestType,
		)
	}
	return nil
}

// Normalize before handlers choose a default or a dashboard's saved range.
// Leave the caller's map intact, including when a chart runs a nested query.
func normalizeWindowAliases(ctx context.Context, req *mcp.CallToolRequest) *mcp.CallToolResult {
	args, _ := req.Params.Arguments.(map[string]any)
	var normalized map[string]any
	for _, primary := range []string{"start", "end"} {
		alias := primary + "Time"
		value, exists := args[alias]
		if !exists {
			continue
		}
		if _, duplicate := args[primary]; duplicate {
			return validationErrorf(alias, "conflicts with %q. Supply only %q.", primary, primary)
		}
		if _, relative := args["timeRange"]; relative {
			return validationError(alias, `conflicts with "timeRange". Use "timeRange" alone or specify "start" and "end".`)
		}
		if !hasArgument(args, alias) {
			return validationErrorf(alias, "cannot be empty. Specify a time in %q.", primary)
		}
		if normalized == nil {
			normalized = maps.Clone(args)
			req.Params.Arguments = normalized
		}
		normalized[primary] = value
		delete(normalized, alias)
		markAliasUsed(ctx, alias, primary)
	}
	return nil
}

// Mark the legacy alias handled only when used, so a conflicting alias
// still appears in the ignored-arguments note.
func readResourceID(ctx context.Context, args map[string]any, legacyKey string) string {
	if v, ok := args["id"].(string); ok && v != "" {
		return v
	}
	if v, ok := args[legacyKey].(string); ok {
		markAliasUsed(ctx, legacyKey, "id")
		return v
	}
	return ""
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
}

// The second result distinguishes an explicit false from an omitted value.
func parseBoolArg(args map[string]any, key string) (bool, bool, error) {
	raw, exists := args[key]
	if !exists || raw == nil {
		return false, false, nil
	}
	switch v := raw.(type) {
	case bool:
		return v, true, nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return false, false, nil
		}
		switch strings.ToLower(s) {
		case "true":
			return true, true, nil
		case "false":
			return false, true, nil
		default:
			return false, false, fmt.Errorf(`invalid %q value %q: must be a boolean (true or false)`, key, v)
		}
	default:
		return false, false, fmt.Errorf(`invalid %q value: must be a boolean (true or false)`, key)
	}
}

// resolveTimestamps returns Unix milliseconds.
func resolveTimestamps(args map[string]any, defaultRange string) (int64, int64, error) {
	w, err := timeutil.ResolveWindow(args, defaultRange, time.Now())
	if err != nil {
		return 0, 0, fmt.Errorf("%s %w", validationErrorPrefix, err)
	}
	return w.StartMs(), w.EndMs(), nil
}

func windowNote(startMs, endMs int64) string {
	w := newResultWindow(startMs, endMs)
	return fmt.Sprintf("window queried: %s to %s (Unix ms %d to %d)", w.Start, w.End, w.StartMs, w.EndMs)
}

// Some clients read only structured content and miss the window note.
type resultWindow struct {
	Start   string `json:"start"`
	End     string `json:"end"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
}

func newResultWindow(startMs, endMs int64) resultWindow {
	return resultWindow{
		Start:   time.UnixMilli(startMs).UTC().Format(time.RFC3339Nano),
		End:     time.UnixMilli(endMs).UTC().Format(time.RFC3339Nano),
		StartMs: startMs,
		EndMs:   endMs,
	}
}

// Parsing just a numeric prefix would silently treat "1h" as one second.
func parseStepInterval(raw any) (*int64, string) {
	if raw == nil {
		return nil, ""
	}
	warn := func() (*int64, string) {
		return nil, fmt.Sprintf(
			"stepInterval %v could not be parsed as a positive integer number of seconds; letting the backend auto-select the bucket size",
			util.DescribeScalar(raw))
	}
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, ""
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n <= 0 {
			return warn()
		}
		return &n, ""
	case float64:
		if v != float64(int64(v)) || v <= 0 {
			return warn()
		}
		n := int64(v)
		return &n, ""
	case json.Number:
		n, err := v.Int64()
		if err != nil || n <= 0 {
			return warn()
		}
		return &n, ""
	case int:
		if v <= 0 {
			return warn()
		}
		n := int64(v)
		return &n, ""
	case int64:
		if v <= 0 {
			return warn()
		}
		return &v, ""
	default:
		return warn()
	}
}

// MaxRawResultLimit bounds memory per request on shared servers. Decoding
// and re-encoding 1,000 log rows took about 1.6 MiB in a backend sample.
const MaxRawResultLimit = querybuilder.MaxQueryLimit

func clampLimit(n int) (int, bool) {
	if n > MaxRawResultLimit {
		return MaxRawResultLimit, true
	}
	return n, false
}
