package timeutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	UnitMillis = "ms"
	UnitNanos  = "ns"
)

// The exclusive cutoffs leave room for Unix timestamps up to the year 5138
// before we interpret a number as the next finer unit.
const (
	secondsUpperBound = int64(1e11)
	millisUpperBound  = int64(1e14)
	microsUpperBound  = int64(1e17)

	maxInt64 = int64(^uint64(0) >> 1)
)

var (
	// The 2001 floor catches durations passed as numeric epochs.
	// RFC 3339 dates can still name earlier instants.
	minNumericEpoch = time.Unix(1e9, 0).UTC()
	unixEpoch       = time.Unix(0, 0).UTC()
)

// Fourteen days in milliseconds looks like a Unix timestamp in 2008, above the
// 2001 floor. Accept seconds only for recent timestamps to catch this mistake.
const maxSecondsEpochAge = 366 * 24 * time.Hour

// Allow clock skew while catching wrong years and durations passed as epochs.
const maxFutureSkew = 24 * time.Hour

type Window struct {
	Start, End time.Time
}

func (w Window) StartMs() int64 { return w.Start.UnixMilli() }

func (w Window) EndMs() int64 { return w.End.UnixMilli() }

func (w Window) StartNs() int64 { return w.Start.UnixNano() }

func (w Window) EndNs() int64 { return w.End.UnixNano() }

// ResolveWindow uses timeRange (or defaultRange) unless start is explicit.
// End defaults to now and requires start for any other value. Both bounds accept
// RFC 3339, now, now-<duration> and Unix epochs in seconds through nanoseconds.
func ResolveWindow(args map[string]any, defaultRange string, now time.Time) (Window, error) {
	_, hasStartTime := args["startTime"]
	_, hasEndTime := args["endTime"]
	if hasStartTime || hasEndTime {
		return Window{}, errors.New(`query windows do not accept "startTime" or "endTime". Use "start" and "end" for fixed bounds or "timeRange" for a duration ending now, such as "30m"`)
	}
	start, hasStart, err := parseBound("start", args["start"], now)
	if err != nil {
		return Window{}, err
	}
	end, hasEnd, err := parseBound("end", args["end"], now)
	if err != nil {
		return Window{}, err
	}
	if !hasEnd {
		end = now
	}
	if !hasStart {
		length, label, err := windowLength(args["timeRange"], defaultRange)
		if err != nil {
			return Window{}, err
		}
		start = end.Add(-length)
		if hasEnd && !end.Equal(now) {
			return Window{}, endWithoutStart(Window{Start: start, End: end}, label, now)
		}
	}
	return checkWindow(Window{Start: start, End: end}, now)
}

// Report invalid bounds before suggesting a start based on them.
func endWithoutStart(w Window, length string, now time.Time) error {
	if _, err := checkWindow(w, now); err != nil {
		return err
	}
	return fmt.Errorf(`invalid window: "end" %s needs "start". For the %s before it, send start %q and end %q; for a window ending now, omit end and use timeRange`,
		formatTime(w.End), length, formatTime(w.Start), formatTime(w.End))
}

func checkWindow(w Window, now time.Time) (Window, error) {
	limit := now.Add(maxFutureSkew)
	if w.End.After(limit) {
		return Window{}, fmt.Errorf(`invalid "end" %s: it is more than 24h after the current time, %s. Check the year, or omit end to end the window now`,
			formatTime(w.End), formatTime(now))
	}
	if w.Start.After(limit) {
		return Window{}, fmt.Errorf(`invalid "start" %s: it is more than 24h after the current time, %s. Check the year`,
			formatTime(w.Start), formatTime(now))
	}
	if w.Start.Before(unixEpoch) {
		return Window{}, fmt.Errorf(`invalid window: it starts at %s, before 1970-01-01T00:00:00Z. Shorten timeRange or move start later`,
			formatTime(w.Start))
	}
	if w.Start.Equal(w.End) {
		return Window{}, fmt.Errorf(`invalid window: "start" and "end" are both %s, so it is empty`, formatTime(w.Start))
	}
	if w.Start.After(w.End) {
		// A window ending now has no end to swap; a start ahead of the clock is
		// most often a local time written with the wrong offset.
		if w.End.Equal(now) {
			return Window{}, fmt.Errorf(`invalid "start" %s: it is after the current time, %s. Check its time zone offset, or give an earlier start`,
				formatTime(w.Start), formatTime(now))
		}
		return Window{}, fmt.Errorf(`invalid window: "start" %s is after "end" %s. Swap them, or omit end to end the window now`,
			formatTime(w.Start), formatTime(w.End))
	}
	return w, nil
}

func parseBound(key string, v any, now time.Time) (t time.Time, present bool, err error) {
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return time.Time{}, false, nil
		}
		t, err := parseBoundString(key, s, now)
		return t, true, err
	}
	n, present, ok := parseEpochArg(v)
	if !present {
		return time.Time{}, false, nil
	}
	if !ok {
		return time.Time{}, true, fmt.Errorf("invalid %q %v: %s", key, v, boundForms(now))
	}
	t, err = epochTime(key, n, strconv.FormatInt(n, 10), now)
	return t, true, err
}

// Use the current year so agents copying the example get a recent window.
func boundForms(now time.Time) string {
	return fmt.Sprintf(`use an RFC 3339 date-time with Z or an offset (%q), "now", "now-<duration>" ("now-2h"), or Unix epoch milliseconds`,
		now.UTC().Truncate(time.Hour).Format(time.RFC3339))
}

func parseBoundString(key, s string, now time.Time) (time.Time, error) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return epochTime(key, n, s, now)
	}
	if s == "now" {
		return now, nil
	}
	if rest, ok := strings.CutPrefix(s, "now-"); ok {
		d, err := ParseDuration(rest)
		if err != nil {
			return time.Time{}, fmt.Errorf(`invalid %q %q: after "now-" give a duration such as "30m", "2h" or "7d"`, key, s)
		}
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if _, err := time.Parse("2006-01-02T15:04:05", strings.SplitN(s, ".", 2)[0]); err == nil {
		return time.Time{}, fmt.Errorf(`invalid %q %q: add Z for UTC or an offset such as +05:30`, key, s)
	}
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		if _, err := ParseDuration(rest); err == nil {
			return time.Time{}, fmt.Errorf(`invalid %q %q: write a relative time as "now%s"`, key, s, s)
		}
	}
	return time.Time{}, fmt.Errorf("invalid %q %q: %s", key, s, boundForms(now))
}

func epochTime(key string, n int64, raw string, now time.Time) (time.Time, error) {
	t := time.Unix(0, normalizeEpochToUnit(n, UnitNanos)).UTC()
	hint := fmt.Sprintf(`For a relative window use timeRange ("1h") or "now-1h"; for an absolute time use Unix epoch milliseconds or RFC 3339 (%q)`,
		now.UTC().Truncate(time.Hour).Format(time.RFC3339))
	switch {
	case n < secondsUpperBound && t.Before(now.Add(-maxSecondsEpochAge)):
		return time.Time{}, fmt.Errorf("invalid %q %s: read as Unix seconds it is %s, more than a year ago, so it looks like a duration. %s",
			key, raw, formatTime(t), hint)
	case t.Before(minNumericEpoch):
		return time.Time{}, fmt.Errorf("invalid %q %s: as a Unix epoch it is %s, so it looks like a duration. %s",
			key, raw, formatTime(t), hint)
	}
	return t, nil
}

func windowLength(v any, defaultRange string) (time.Duration, string, error) {
	s, isString := v.(string)
	if v != nil && !isString {
		return 0, "", fmt.Errorf(`invalid "timeRange" %v: give a duration string such as "24h". For explicit bounds use start and end, for example start "now-24h" and end "now"`, v)
	}
	s = strings.TrimSpace(s)
	if s == "" {
		s = defaultRange
	}
	label := strings.TrimPrefix(s, "now-")
	d, err := ParseDuration(label)
	if err == nil {
		return d, label, nil
	}
	if a, b, ok := strings.Cut(s, "-"); ok {
		if da, errA := ParseDuration(a); errA == nil {
			if db, errB := ParseDuration(b); errB == nil {
				if da < db {
					a, b = b, a // the longer duration is the older bound, start
				}
				return 0, "", fmt.Errorf(`invalid "timeRange" %q: give one duration. For a window that ends in the past use start "now-%s" and end "now-%s"`, s, a, b)
			}
		}
	}
	return 0, "", fmt.Errorf(`invalid "timeRange" %q: %v`, s, err)
}

var durationUnits = []struct {
	name string
	d    time.Duration
}{
	{"ns", time.Nanosecond},
	{"us", time.Microsecond},
	{"µs", time.Microsecond},
	{"ms", time.Millisecond},
	{"s", time.Second},
	{"m", time.Minute},
	{"h", time.Hour},
	{"d", 24 * time.Hour},
	{"w", 7 * 24 * time.Hour},
}

var errDuration = errors.New(`give one or more <number><unit> terms with unit s, m, h, d or w, such as "30m", "6h", "7d", "2w" or "1h30m"`)

// ParseDuration accepts positive compound durations, including days (24h) and weeks (7d).
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return 0, errDuration
		}
		return d, nil
	}
	if s == "" {
		return 0, errDuration
	}
	var total float64
	for s != "" {
		i := 0
		for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
			i++
		}
		if i == 0 {
			return 0, errDuration
		}
		n, err := strconv.ParseFloat(s[:i], 64)
		if err != nil {
			return 0, errDuration
		}
		s = s[i:]
		matched := false
		for _, u := range durationUnits {
			if rest, ok := strings.CutPrefix(s, u.name); ok {
				total += n * float64(u.d)
				s = rest
				matched = true
				break
			}
		}
		if !matched {
			return 0, errDuration
		}
	}
	if total <= 0 || total > math.MaxInt64 {
		return 0, errDuration
	}
	return time.Duration(total), nil
}

func formatTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// Convert directly to the target unit. An intermediate nanosecond count can
// overflow int64 even when the result fits in milliseconds.
func normalizeEpochToUnit(raw int64, unit string) int64 {
	if raw <= 0 {
		return raw
	}

	var sourceUnitNanos int64
	switch {
	case raw < secondsUpperBound:
		sourceUnitNanos = int64(time.Second)
	case raw < millisUpperBound:
		sourceUnitNanos = int64(time.Millisecond)
	case raw < microsUpperBound:
		sourceUnitNanos = int64(time.Microsecond)
	default:
		sourceUnitNanos = 1
	}

	switch unit {
	case UnitNanos:
		if raw <= maxInt64/sourceUnitNanos {
			return raw * sourceUnitNanos
		}
		return maxInt64
	default:
		const nsPerMs = int64(time.Millisecond)
		if sourceUnitNanos >= nsPerMs {
			factor := sourceUnitNanos / nsPerMs
			if raw <= maxInt64/factor {
				return raw * factor
			}
			return maxInt64
		}
		return raw / (nsPerMs / sourceUnitNanos)
	}
}

// Only an absent epoch may fall back to the default. Malformed values must surface as errors.
func parseEpochArg(v any) (value int64, present bool, ok bool) {
	switch value := v.(type) {
	case nil:
		return 0, false, false
	case json.Number:
		n, err := value.Int64()
		if err != nil {
			return 0, true, false
		}
		return n, true, true
	case int:
		return int64(value), true, true
	case int8:
		return int64(value), true, true
	case int16:
		return int64(value), true, true
	case int32:
		return int64(value), true, true
	case int64:
		return value, true, true
	case uint:
		return int64(value), true, true
	case uint8:
		return int64(value), true, true
	case uint16:
		return int64(value), true, true
	case uint32:
		return int64(value), true, true
	case uint64:
		return int64(value), true, true
	case float64:
		// JSON numbers decoded as float64 can lose integer precision at 2^53.
		const maxExactFloat = float64(1<<53 - 1)
		if value < 0 || value > maxExactFloat || float64(int64(value)) != value {
			return 0, true, false
		}
		return int64(value), true, true
	default:
		return 0, true, false
	}
}
