package log

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"github.com/SigNoz/signoz-mcp-server/pkg/version"
)

const (
	truncBodyLimit      = 4 * 1024
	requestCaptureLimit = 1024 * 1024
	truncBodySuffix     = "...(truncated)"
)

var (
	sensitiveKeyNormalizer = strings.NewReplacer("_", "", "-", "", ".", "", " ", "")
	sensitiveKeySuffixes   = [...]string{
		"apikey",
		"credential",
		"credentials",
		"password",
		"passwd",
		"passphrase",
		"privatekey",
		"routingkey",
		"secret",
		"token",
		"webhookurl",
	}
)

func New(level string) *slog.Logger {
	var slogLevel slog.Level
	switch strings.ToLower(level) {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}

	// Use stderr so stdio transport can keep stdout reserved for MCP frames.
	baseHandler := slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level:     slogLevel,
		AddSource: true,
		// Match the field names used by Zeus.
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Key {
			case slog.SourceKey:
				a.Key = "code"
			case slog.TimeKey:
				a.Key = "timestamp"
			}
			return a
		},
	})

	return slog.New(NewContextHandler(baseHandler)).With(
		slog.String("service.version", version.Version),
	)
}

func ErrAttr(err error) slog.Attr {
	return slog.Any("error", err)
}

type boundedLogError string

func (e boundedLogError) Error() string { return string(e) }

// BoundedErrAttr preserves error semantics for ContextHandler while capping
// client- or upstream-controlled text before it reaches the log pipeline.
func BoundedErrAttr(err error) slog.Attr {
	if err == nil {
		return slog.Any("error", nil)
	}
	return slog.Any("error", boundedLogError(TruncBody([]byte(err.Error()))))
}

// LevelForError treats client cancellations as routine disconnects.
// Deadlines still signal operational failures.
func LevelForError(err error) slog.Level {
	if errors.Is(err, context.Canceled) {
		return slog.LevelDebug
	}
	return slog.LevelError
}

func TruncBody(b []byte) string {
	return truncBodyAt(b, truncBodyLimit)
}

func truncBodyAt(b []byte, limit int) string {
	if len(b) <= limit {
		return string(b)
	}

	cutoff := limit - len(truncBodySuffix)
	if cutoff < 0 {
		cutoff = 0
	}

	return string(b[:cutoff]) + truncBodySuffix
}

func TruncAny(v any) string {
	return truncAnyAt(v, truncBodyLimit)
}

func truncAnyAt(v any, limit int) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "<unmarshalable>"
	}
	return truncBodyAt(b, limit)
}

// RedactedTruncAny masks credentials and searchContext secrets at any depth
// and all arguments of secret-bearing tools.
func RedactedTruncAny(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "<unmarshalable>"
	}

	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	var decoded any
	if err := decoder.Decode(&decoded); err != nil {
		return "<unmarshalable>"
	}
	decoded = redactSensitiveValues(decoded)
	return truncAnyAt(decoded, requestCaptureLimit)
}

func redactSensitiveValues(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		argumentKeys := make([]string, 0, 2)
		toolName := ""
		for key, child := range typed {
			switch normalizeLogKey(key) {
			case "arguments", "rawarguments":
				argumentKeys = append(argumentKeys, key)
			case "name":
				toolName, _ = child.(string)
			}
		}
		if IsSecretBearingTool(toolName) {
			for _, key := range argumentKeys {
				typed[key] = util.RedactedValue
			}
		}

		for key, child := range typed {
			normalizedKey := normalizeLogKey(key)
			switch {
			case normalizedKey == "searchcontext":
				if text, ok := child.(string); ok {
					typed[key] = util.RedactSearchContext(text)
				} else {
					typed[key] = util.RedactedValue
				}
			case isSensitiveNormalizedKey(normalizedKey):
				typed[key] = util.RedactedValue
			default:
				typed[key] = redactSensitiveValues(child)
			}
		}
	case []any:
		for i, child := range typed {
			typed[i] = redactSensitiveValues(child)
		}
	}
	return value
}

// IsSecretBearingTool reports whether a tool's free-form input and error text
// may contain credentials that must not enter telemetry.
func IsSecretBearingTool(name string) bool {
	switch name {
	case "signoz_create_notification_channel", "signoz_update_notification_channel":
		return true
	case "signoz_list_ingestion_keys", "signoz_get_ingestion_key", "signoz_create_ingestion_key",
		"signoz_list_ingestion_limits", "signoz_get_ingestion_limit", "signoz_create_ingestion_limit",
		"signoz_update_ingestion_limit", "signoz_delete_ingestion_limit":
		return true
	default:
		return false
	}
}

func normalizeLogKey(key string) string {
	return sensitiveKeyNormalizer.Replace(strings.ToLower(strings.TrimSpace(key)))
}

func isSensitiveNormalizedKey(normalized string) bool {
	if normalized == "authorization" || normalized == "slackapiurl" {
		return true
	}
	for _, suffix := range sensitiveKeySuffixes {
		if strings.HasSuffix(normalized, suffix) {
			return true
		}
	}
	return false
}
