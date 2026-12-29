package otel

import (
	"context"

	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"go.opentelemetry.io/otel/attribute"
)

// Keep client-controlled headers off metrics to bound cardinality.
const (
	UserAgentOriginalKey                = attribute.Key("user_agent.original")
	HTTPRequestHeaderAnthropicClientKey = attribute.Key("http.request.header.x-anthropic-client")
)

// MCP defines a tool protocol, so it cannot supply gen_ai.provider.name.
// https://opentelemetry.io/docs/specs/semconv/registry/attributes/gen-ai/
const (
	GenAIOperationNameKey = attribute.Key("gen_ai.operation.name")
	GenAIToolNameKey      = attribute.Key("gen_ai.tool.name")
)

// The registry defines the method and protocol version. Keys such as mcp.tenant_url
// and mcp.query.payload are SigNoz extensions.
// https://opentelemetry.io/docs/specs/semconv/registry/attributes/mcp/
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
	MCPDocsSectionKey            = attribute.Key("mcp.docs.section")
	MCPDocsTruncationReasonKey   = attribute.Key("mcp.docs.truncation_reason")
	MCPDocsContentIssueKey       = attribute.Key("mcp.docs.content_issue")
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
	// The tools package bounds the set of measurement-note rules.
	MCPResultNoteRuleKey = attribute.Key("mcp.result_note.rule")
	// Count the full JSON result, including structuredContent.
	MCPToolResultBytesKey = attribute.Key("mcp.tool.result.size_bytes")

	MCPClientSourceKey         = attribute.Key("mcp.client_source")
	MCPAssistantThreadIDKey    = attribute.Key("mcp.assistant.thread_id")
	MCPAssistantExecutionIDKey = attribute.Key("mcp.assistant.execution_id")
	// Discovery limits this metric dimension to confirmed, unsupported or unknown.
	MCPClientAppsKey = attribute.Key("mcp.client.capability.apps")
)

func TenantURLAttr(ctx context.Context) (attribute.KeyValue, bool) {
	signozURL, ok := util.GetSigNozURL(ctx)
	if !ok || signozURL == "" {
		return attribute.KeyValue{}, false
	}
	return MCPTenantURLKey.String(signozURL), true
}

func AppendTenantURL(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	if attr, ok := TenantURLAttr(ctx); ok {
		return append(attrs, attr)
	}
	return attrs
}

func AppendMetricTenantURL(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	if url, ok := util.TrustedSigNozURL(ctx); ok {
		return append(attrs, MCPTenantURLKey.String(url))
	}
	return attrs
}

func ClientSourceAttr(ctx context.Context) (attribute.KeyValue, bool) {
	source, ok := util.GetClientSource(ctx)
	if !ok || source == "" {
		return attribute.KeyValue{}, false
	}
	return MCPClientSourceKey.String(source), true
}

func AppendClientSource(ctx context.Context, attrs []attribute.KeyValue) []attribute.KeyValue {
	if attr, ok := ClientSourceAttr(ctx); ok {
		return append(attrs, attr)
	}
	return attrs
}

// AppendCallerCorrelation is for spans only. Assistant IDs have unbounded cardinality.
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
