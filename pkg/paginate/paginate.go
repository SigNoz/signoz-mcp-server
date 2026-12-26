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
	// Summary tools buffer results in memory on a shared pod, so cap each page.
	MaxLimit = 1000
)

type Metadata struct {
	Total      int  `json:"total"`
	Offset     int  `json:"offset"`
	Limit      int  `json:"limit"`
	HasMore    bool `json:"hasMore"`
	NextOffset int  `json:"nextOffset"`
}

type Response struct {
	Data       []any    `json:"data"`
	Pagination Metadata `json:"pagination"`
}

type ParamError struct {
	Field string
	Value any
}

func (e *ParamError) Error() string {
	return fmt.Sprintf("%q must be a non-negative integer, got %v", e.Field, e.Value)
}

// ParseParamsClamped reads limit and offset as numbers or strings, clamping the
// limit to MaxLimit and reporting the clamp. A value that is not a non-negative
// integer is a *ParamError, never the default; a limit of 0 keeps the default.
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

// parseLooseInt mirrors the tools-package looseInt, copied to avoid an import
// cycle, except that out-of-range integers saturate so a huge offset lands past
// the end. A fraction is not ok: truncating 1.5 would pick a page silently.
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

// NewMetadata sets NextOffset to -1 on the last page.
func NewMetadata(total, offset, limit int) Metadata {
	// A large offset can overflow offset+limit and falsely report another page.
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

func Wrap(data []any, total, offset, limit int) ([]byte, error) {
	return json.Marshal(Response{Data: data, Pagination: NewMetadata(total, offset, limit)})
}
