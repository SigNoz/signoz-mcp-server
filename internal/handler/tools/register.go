package tools

import (
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// RegisterAllToolHandlers keeps production and the schema inventory tests on the same catalog.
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
	h.RegisterChartHandlers(s)
	h.RegisterPanelHandlers(s)
	h.RegisterTraceViewHandlers(s)
	h.RegisterThreadViewHandlers(s)
}
