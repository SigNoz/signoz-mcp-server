package paginate

import (
	"math"
	"testing"
)

// TestParseParamsClamped pins the uniform per-page clamp for the summary list
// tools, accepting number-or-string limits.
func TestParseParamsClamped(t *testing.T) {
	limit, _, clamped := ParseParamsClamped(map[string]any{"limit": "999999"})
	if limit != MaxLimit || !clamped {
		t.Fatalf("over-cap: limit=%d clamped=%v, want %d true", limit, clamped, MaxLimit)
	}

	limit, _, clamped = ParseParamsClamped(map[string]any{"limit": float64(10)})
	if limit != 10 || clamped {
		t.Fatalf("number under-cap: limit=%d clamped=%v, want 10 false", limit, clamped)
	}

	limit, offset, clamped := ParseParamsClamped(map[string]any{})
	if limit != DefaultLimit || offset != DefaultOffset || clamped {
		t.Fatalf("defaults: limit=%d offset=%d clamped=%v", limit, offset, clamped)
	}

	// An offset past int64, as a string or a JSON number, must stay past the end
	// of the list instead of falling back to page zero.
	for _, raw := range []any{"9223372036854775808", float64(1e19)} {
		if _, offset, _ := ParseParamsClamped(map[string]any{"offset": raw}); offset != math.MaxInt {
			t.Fatalf("offset %v: got %d, want MaxInt so the page is past the end", raw, offset)
		}
	}
	// Overflowing digits followed by junk are unparseable, not a saturated offset.
	if _, offset, _ := ParseParamsClamped(map[string]any{"offset": "18446744073709551616ms"}); offset != DefaultOffset {
		t.Fatalf("offset with a unit suffix: got %d, want the default %d", offset, DefaultOffset)
	}
}

// A huge offset must not overflow offset+limit into a negative nextOffset
// that claims more pages exist past the end of the list.
func TestNewMetadataHugeOffsetIsLastPage(t *testing.T) {
	const maxInt = int(^uint(0) >> 1)
	for _, offset := range []int{maxInt, maxInt - 10, 3} {
		m := NewMetadata(3, offset, DefaultLimit)
		if m.HasMore || m.NextOffset != -1 {
			t.Fatalf("offset=%d: hasMore=%v nextOffset=%d, want false -1", offset, m.HasMore, m.NextOffset)
		}
	}
	if m := NewMetadata(120, 50, 50); !m.HasMore || m.NextOffset != 100 {
		t.Fatalf("middle page: hasMore=%v nextOffset=%d, want true 100", m.HasMore, m.NextOffset)
	}
	if m := NewMetadata(100, 50, 50); m.HasMore || m.NextOffset != -1 {
		t.Fatalf("exact last page: hasMore=%v nextOffset=%d, want false -1", m.HasMore, m.NextOffset)
	}
}
