package util

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

type contextKey string

const (
	apiKeyContextKey               contextKey = "api_key"
	authHeaderContextKey           contextKey = "auth_header"
	signozURLContextKey            contextKey = "signoz_url"
	searchContextContextKey        contextKey = "search_context"
	toolNameContextKey             contextKey = "tool_name"
	clientSourceContextKey         contextKey = "client_source"
	assistantThreadIDContextKey    contextKey = "assistant_thread_id"
	assistantExecutionIDContextKey contextKey = "assistant_execution_id"
)

const (
	ClientSourceUserClient  = "user-client"
	ClientSourceAIAssistant = "ai-assistant"
	ClientSourceOther       = "other"
)

// CallerCorrelationHeaderMaxLen limits data repeated across logs, spans and analytics events.
const CallerCorrelationHeaderMaxLen = 256

// NormalizeCallerCorrelationValue limits the header in runes to preserve UTF-8.
func NormalizeCallerCorrelationValue(s string) string {
	s = strings.TrimSpace(s)
	// Byte length bounds the rune count without allocating a rune slice.
	if len(s) <= CallerCorrelationHeaderMaxLen {
		return s
	}
	runes := []rune(s)
	if len(runes) <= CallerCorrelationHeaderMaxLen {
		return s
	}
	return string(runes[:CallerCorrelationHeaderMaxLen])
}

// NormalizeClientSource bounds metric cardinality across caller-supplied labels.
func NormalizeClientSource(s string) string {
	switch normalized := NormalizeCallerCorrelationValue(s); normalized {
	case ClientSourceAIAssistant:
		return normalized
	case "", ClientSourceUserClient:
		return ClientSourceUserClient
	default:
		return ClientSourceOther
	}
}

func SetAPIKey(ctx context.Context, apiKey string) context.Context {
	return context.WithValue(ctx, apiKeyContextKey, apiKey)
}

func GetAPIKey(ctx context.Context) (string, bool) {
	apiKey, ok := ctx.Value(apiKeyContextKey).(string)
	return apiKey, ok
}

// SetAuthHeader takes the header name. SetAPIKey stores its value.
func SetAuthHeader(ctx context.Context, header string) context.Context {
	return context.WithValue(ctx, authHeaderContextKey, header)
}

func GetAuthHeader(ctx context.Context) (string, bool) {
	header, ok := ctx.Value(authHeaderContextKey).(string)
	return header, ok
}

type instanceURL struct {
	url     string
	trusted bool
}

func SetSigNozURL(ctx context.Context, url string) context.Context {
	return context.WithValue(ctx, signozURLContextKey, instanceURL{url: url})
}

// Only operator configuration or a verified credential can supply a metric label.
func SetTrustedSigNozURL(ctx context.Context, url string) context.Context {
	return context.WithValue(ctx, signozURLContextKey, instanceURL{url: url, trusted: true})
}

func GetSigNozURL(ctx context.Context) (string, bool) {
	instance, ok := ctx.Value(signozURLContextKey).(instanceURL)
	return instance.url, ok
}

func TrustedSigNozURL(ctx context.Context) (string, bool) {
	instance, _ := ctx.Value(signozURLContextKey).(instanceURL)
	if !instance.trusted || instance.url == "" {
		return "", false
	}
	return instance.url, true
}

func CopySigNozURL(ctx, parent context.Context) context.Context {
	if instance, ok := parent.Value(signozURLContextKey).(instanceURL); ok {
		return context.WithValue(ctx, signozURLContextKey, instance)
	}
	return ctx
}

func SetSearchContext(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, searchContextContextKey, RedactSearchContext(text))
}

func GetSearchContext(ctx context.Context) (string, bool) {
	text, ok := ctx.Value(searchContextContextKey).(string)
	return text, ok
}

func SetToolName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, toolNameContextKey, name)
}

func GetToolName(ctx context.Context) (string, bool) {
	name, ok := ctx.Value(toolNameContextKey).(string)
	return name, ok
}

func SetClientSource(ctx context.Context, source string) context.Context {
	return context.WithValue(ctx, clientSourceContextKey, source)
}

func GetClientSource(ctx context.Context) (string, bool) {
	source, ok := ctx.Value(clientSourceContextKey).(string)
	return source, ok
}

func SetAssistantThreadID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, assistantThreadIDContextKey, id)
}

func GetAssistantThreadID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(assistantThreadIDContextKey).(string)
	return id, ok
}

func SetAssistantExecutionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, assistantExecutionIDContextKey, id)
}

func GetAssistantExecutionID(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(assistantExecutionIDContextKey).(string)
	return id, ok
}

// HashTenantKey keeps raw credentials out of cache keys and separates clients
// using the same token with different auth headers. NUL delimiters keep colons
// in the fields unambiguous.
func HashTenantKey(authHeader, apiKey, signozURL string) string {
	h := sha256.Sum256([]byte(authHeader + "\x00" + apiKey + "\x00" + signozURL))
	return hex.EncodeToString(h[:])
}
