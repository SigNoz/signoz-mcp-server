package tools

import (
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// RegisterAllToolHandlers registers every tool handler group on s. It is the
// single source of truth for tool registration: production
// (internal/mcp-server) and the schema/annotation inventory tests all
// register through it, so a new handler group cannot reach the server
// without also passing the pinned-inventory tests.
func (h *Handler) RegisterAllToolHandlers(s *mcp.Server) {
	h.RegisterOrgOverviewHandlers(s)
	h.RegisterMetricsHandlers(s)
	h.RegisterTopMetricsHandlers(s)
	h.RegisterMetricUsageHandlers(s)
	h.RegisterIngestionKeyHandlers(s)
	h.RegisterIngestionLimitHandlers(s)
	h.RegisterFieldsHandlers(s)
	h.RegisterAlertsHandlers(s)
	h.RegisterDowntimeScheduleHandlers(s)
	h.RegisterDashboardHandlers(s)
	h.RegisterServiceHandlers(s)
	h.RegisterQueryBuilderV5Handlers(s)
	h.RegisterLogsHandlers(s)
	h.RegisterViewHandlers(s)
	h.RegisterDocsHandlers(s)
	h.RegisterTracesHandlers(s)
	h.RegisterNotificationChannelHandlers(s)
	h.RegisterNotificationPolicyHandlers(s)
	h.RegisterMetricCardinalityHandlers(s)
	h.RegisterAIPricingHandlers(s)
	h.RegisterAIAttributeMappingHandlers(s)
	h.RegisterFeedbackHandlers(s)
	// Last: it runs queries through the tools registered above.
	h.RegisterChartHandlers(s)
	h.RegisterPanelHandlers(s)
	h.RegisterTraceViewHandlers(s)
	h.RegisterThreadViewHandlers(s)
}
