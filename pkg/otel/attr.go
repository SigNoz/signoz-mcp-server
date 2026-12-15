package otel

import (
	"context"

	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"go.opentelemetry.io/otel/attribute"
)

// Client request headers, named by OTel semconv. Span attributes only: their
// values are client-chosen, so never metric dimensions.
const (
	UserAgentOriginalKey                = attribute.Key("user_agent.original")
	HTTPRequestHeaderAnthropicClientKey = attribute.Key("http.request.header.x-anthropic-client")
)

// GenAI semantic convention attribute keys — used on tool-execution spans
// to describe "which tool, what operation." We deliberately do NOT set
// gen_ai.provider.name (formerly gen_ai.system) because MCP is a tool
// protocol, not a GenAI model provider.
// See: https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/
const (
	GenAIOperationNameKey = attribute.Key("gen_ai.operation.name")
	GenAIToolNameKey      = attribute.Key("gen_ai.tool.name")
)

// MCP semantic convention attribute keys.
// Spec: https://opentelemetry.io/docs/specs/semconv/registry/attributes/mcp/
//
// MCPMethodKey and MCPProtocolVersionKey match the registry exactly. The other
// keys (search_context, tenant_url, tool.*, query.payload) are custom
// extensions this server uses for multi-tenant attribution and are not
// defined by the spec.
const (
	MCPMethodKey                 = attribute.Key("mcp.method.name")
	MCPProtocolVersionKey        = attribute.Key("mcp.protocol.version")
	MCPClientNameKey             = attribute.Key("mcp.client.name")
	MCPClientVersionKey          = attribute.Key("mcp.client.version")
	MCPClientRootsKey            = attribute.Key("mcp.client.capability.roots")
	MCPClientSamplingKey         = attribute.Key("mcp.client.capability.sampling")
	MCPClientElicitationKey      = attribute.Key("mcp.client.capability.elicitation")
	MCPResourceURIKey            = attribute.Key("mcp.resource.uri")
	MCPSearchContextKey          = attribute.Key("mcp.search_context")
	MCPTenantURLKey              = attribute.Key("mcp.tenant_url")
	MCPToolIsErrorKey            = attribute.Key("mcp.tool.is_error")
	MCPToolErrorCodeKey          = attribute.Key("mcp.tool.error.code")
	MCPQueryPayloadKey           = attribute.Key("mcp.query.payload")
	MCPDocsSearchTextKey         = attribute.Key("mcp.docs.search_text")
	MCPDocsSectionSlugKey        = attribute.Key("mcp.docs.section_slug")
	MCPDocsResultCountKey        = attribute.Key("mcp.docs.result_count")
	MCPDocsTopScoreKey           = attribute.Key("mcp.docs.top_score")
	MCPDocsQueryStringDroppedKey = attribute.Key("mcp.docs.query_string_dropped")
	MCPFeedbackMessageKey        = attribute.Key("mcp.feedback.message")
	MCPFeedbackCategoryKey       = attribute.Key("mcp.feedback.category")
	MCPFeedbackToolNameKey       = attribute.Key("mcp.feedback.tool_name")
	MCPFeedbackModelKey          = attribute.Key("mcp.feedback.model")
	MCPFeedbackClientKey         = attribute.Key("mcp.feedback.client")
	// MCPResultNoteRuleKey names the measurement-note rule a result carried;
	// its values are a fixed set owned by the tools package.
	MCPResultNoteRuleKey = attribute.Key("mcp.result_note.rule")
	// MCPToolResultBytesKey is the size, in bytes, of the JSON-serialized tool
	// result, structuredContent included. Non-standard (the registry has no
	// equivalent today); scoped under the mcp.tool.* namespace used by this
	// server's other tool-call attrs.
	MCPToolResultBytesKey = attribute.Key("mcp.tool.result.size_bytes")
	// ClientSource is normalized at ingress to a bounded categorical value and
	// is safe on metrics. The two assistant IDs are per-execution UUIDs and MUST
	// NOT be applied as metric attributes.
	MCPClientSourceKey         = attribute.Key("mcp.client_source")
	MCPAssistantThreadIDKey    = attribute.Key("mcp.assistant.thread_id")
	MCPAssistantExecutionIDKey = attribute.Key("mcp.assistant.execution_id")
	// MCPClientAppsKey is what a client declared about MCP Apps, as discovery
	// reads it: confirmed, unsupported, or unknown. Safe on metrics.
	MCPClientAppsKey = attribute.Key("mcp.client.capability.apps")
)

// TenantURLAttr returns mcp.tenant_url as an OTel attribute when the context
// carries a SigNoz URL. Returns the zero KeyValue and false when absent, so
// callers can append conditionally without emitting an empty string value.
func TenantURLAttr(ctx context.Context) (attribute.KeyValue, bool) {
	signozURL, ok := util.GetSigNozURL(ctx)
	if !ok || signozURL == "" {
		return attribute.KeyValue{}, false
	}
	return MCPTenantURLKey.String(signozURL), true
}

// AppendTenantURL appends the mcp.tenant_url attribute to attrs when the
// context carries a SigNoz URL. Returns attrs unchanged when absent.
func AppendTenantURL(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	if attr, ok := TenantURLAttr(ctx); ok {
		return append(attrs, attr)
	}
	return attrs
}

// ClientSourceAttr returns mcp.client_source as an OTel attribute when the
// context carries one.
func ClientSourceAttr(ctx context.Context) (attribute.KeyValue, bool) {
	source, ok := util.GetClientSource(ctx)
	if !ok || source == "" {
		return attribute.KeyValue{}, false
	}
	return MCPClientSourceKey.String(source), true
}

// AppendClientSource appends the ingress-normalized mcp.client_source.
func AppendClientSource(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	if attr, ok := ClientSourceAttr(ctx); ok {
		return append(attrs, attr)
	}
	return attrs
}

// AppendCallerCorrelation appends client_source plus the assistant thread/execution
// IDs when present. Use ONLY for span attributes — assistant IDs are
// per-execution UUIDs and would blow up cardinality on metric counters.
func AppendCallerCorrelation(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	attrs = AppendClientSource(ctx, attrs)
	if threadID, ok := util.GetAssistantThreadID(ctx); ok && threadID != "" {
		attrs = append(attrs, MCPAssistantThreadIDKey.String(threadID))
	}
	if executionID, ok := util.GetAssistantExecutionID(ctx); ok && executionID != "" {
		attrs = append(attrs, MCPAssistantExecutionIDKey.String(executionID))
	}
	return attrs
}
