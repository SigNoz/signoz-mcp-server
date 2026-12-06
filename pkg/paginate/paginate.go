package paginate

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	DefaultLimit  = 50
	DefaultOffset = 0
	// MaxLimit bounds the per-page size for the summary list tools (services,
	// dashboards, alerts, alert rules, views, notification channels). These
	// responses are built fully in memory before paging, so an unbounded limit
	// is a memory vector on the shared multi-tenant pod. Callers needing more
	// rows paginate via offset.
	MaxLimit = 1000
)

// Metadata contains paged info for any listed responses
// helps LLMs to understand status of pagination
type Metadata struct {
	Total      int  `json:"total"`
	Offset     int  `json:"offset"`
	Limit      int  `json:"limit"`
	HasMore    bool `json:"hasMore"`
	NextOffset int  `json:"nextOffset"`
}

// Response wraps a list data with paged metadata
type Response struct {
	Data       []any    `json:"data"`
	Pagination Metadata `json:"pagination"`
}

// ParamError reports a limit or offset that is not a non-negative integer.
type ParamError struct {
	Field string
	Value any
}

func (e *ParamError) Error() string {
	return fmt.Sprintf("%q must be a non-negative integer, got %v", e.Field, e.Value)
}

// ParseParamsClamped extracts limit and offset from request arguments,
// clamping the limit to MaxLimit and reporting whether it clamped so handlers
// can surface a note. Accepts limit/offset as a number or a string. A value
// that is not a non-negative integer is a *ParamError, never the default; a
// limit of 0 keeps the default.
func ParseParamsClamped(args any) (limit, offset int, clamped bool, err error) {
	limit = DefaultLimit
	offset = DefaultOffset

	m, ok := args.(map[string]any)
	if !ok {
		return limit, offset, false, nil
	}

	v, present, ok := parseLooseInt(m["limit"])
	if !ok || v < 0 {
		return 0, 0, false, &ParamError{Field: "limit", Value: m["limit"]}
	}
	if present && v > 0 {
		if v > MaxLimit {
			limit = MaxLimit
			clamped = true
		} else {
			limit = int(v)
		}
	}
	v, present, ok = parseLooseInt(m["offset"])
	if !ok || v < 0 {
		return 0, 0, false, &ParamError{Field: "offset", Value: m["offset"]}
	}
	if present {
		offset = int(v)
	}
	return limit, offset, clamped, nil
}

// parseLooseInt accepts an int/float/json.Number/string limit-or-offset value.
// Mirrors the tools-package looseInt; duplicated here to keep paginate free of
// an import cycle on the handler package. Out-of-range values saturate, so a
// huge offset still lands past the end instead of failing back to page zero.
// A fractional number is not ok: truncating 1.5 would pick a page silently.
func parseLooseInt(v any) (value int64, present bool, ok bool) {
	switch n := v.(type) {
	case nil:
		return 0, false, true
	case int:
		return int64(n), true, true
	case int64:
		return n, true, true
	case float64:
		// Converting an out-of-range float is implementation-defined: amd64
		// yields MinInt64, which ParseParamsClamped would drop as negative.
		if n >= 0x1p63 {
			return math.MaxInt64, true, true
		}
		if n < -0x1p63 {
			return math.MinInt64, true, true
		}
		if n != math.Trunc(n) {
			return 0, true, false
		}
		return int64(n), true, true
	case json.Number:
		i, err := n.Int64()
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return 0, true, false
		}
		return i, true, true
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false, true
		}
		// ParseInt saturates on ErrRange, but also reports it when overflowing
		// digits precede junk ("18446744073709551616ms"), so saturate only digits.
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil && (!errors.Is(err, strconv.ErrRange) || strings.TrimLeft(strings.TrimLeft(s, "+-"), "0123456789") != "") {
			return 0, true, false
		}
		return i, true, true
	default:
		return 0, true, false
	}
}

// Array returns the paged subset for list data.
func Array(arr []any, offset, limit int) []any {
	if limit <= 0 || offset >= len(arr) {
		return []any{}
	}

	end := offset + limit
	if end > len(arr) {
		end = len(arr)
	}
	return arr[offset:end]
}

// NewMetadata describes the page at offset and limit of total results.
// NextOffset is -1 on the last page.
func NewMetadata(total, offset, limit int) Metadata {
	// Compare against the remaining rows instead of computing offset+limit
	// first: a huge offset (e.g. "9223372036854775807") would overflow into a
	// negative nextOffset and report hasMore=true past the last page.
	nextOffset := -1
	if offset >= 0 && limit > 0 && offset < total && limit < total-offset {
		nextOffset = offset + limit
	}
	return Metadata{
		Total:      total,
		Offset:     offset,
		Limit:      limit,
		HasMore:    nextOffset != -1,
		NextOffset: nextOffset,
	}
}

// Wrap wraps paginated data and metadata into json.
func Wrap(data []any, total, offset, limit int) ([]byte, error) {
	return json.Marshal(Response{Data: data, Pagination: NewMetadata(total, offset, limit)})
}
