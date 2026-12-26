package tools

import "time"

func ptr[T any](v T) *T { return &v }

func deref[T any](v *T) T {
	if v == nil {
		var zero T
		return zero
	}
	return *v
}

func derefMap[M ~map[string]string](v *M) map[string]string {
	if v == nil {
		return map[string]string{}
	}
	return *v
}

// Match SigNoz's timestamp format, including fractional seconds.
func timeString(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}
