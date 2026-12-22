package client

import (
	"context"
	"encoding/json"
	"net/url"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

// Client defines the interface for interacting with the SigNoz API.
// Handler code depends on this interface, enabling mock-based unit testing.
type Client interface {
	GetExternalURL(ctx context.Context) (string, error)
	GetIngestionURL(ctx context.Context) (*url.URL, error)
	GetAnalyticsIdentity(ctx context.Context) (*AnalyticsIdentity, error)
	GetOrgOverview(ctx context.Context) (json.RawMessage, error)
	ListIngestionKeys(ctx context.Context, search string, page, limit int) ([]IngestionKey, int, error)
	GetIngestionKey(ctx context.Context, id string) (IngestionKey, error)
	CreateIngestionKey(ctx context.Context, input IngestionKeyInput) (CreatedIngestionKey, error)
	ListIngestionLimits(ctx context.Context, keyID string) ([]IngestionLimit, error)
	GetIngestionLimit(ctx context.Context, id string) (IngestionLimit, error)
	CreateIngestionLimit(ctx context.Context, input CreateIngestionLimitInput) (string, error)
	UpdateIngestionLimit(ctx context.Context, id string, input UpdateIngestionLimitInput) error
	DeleteIngestionLimit(ctx context.Context, id string) error
	GetFeatures(ctx context.Context) (json.RawMessage, error)
	ListMetrics(ctx context.Context, start, end int64, limit int, searchText, source string) (json.RawMessage, error)
	GetMetricMetadata(ctx context.Context, metricName string) (json.RawMessage, error)
	GetTopMetrics(ctx context.Context, start, end int64, limit int) (json.RawMessage, error)
	ListAlerts(ctx context.Context, params types.ListAlertsParams) (json.RawMessage, error)
	ListAlertRules(ctx context.Context, params *apiclient.ListRulesV3Params) (json.RawMessage, error)
	GetAlertByRuleID(ctx context.Context, ruleID string) (json.RawMessage, error)
	GetAlertHistory(ctx context.Context, ruleID string, params *apiclient.GetRuleHistoryTimelineParams) (json.RawMessage, error)
	ListDowntimeSchedules(ctx context.Context, params *apiclient.ListDowntimeSchedulesParams) ([]DowntimeSchedule, error)
	GetDowntimeSchedule(ctx context.Context, id string) (DowntimeSchedule, error)
	CreateDowntimeSchedule(ctx context.Context, input DowntimeInput) (string, error)
	UpdateDowntimeSchedule(ctx context.Context, id string, input DowntimeInput) error
	DeleteDowntimeSchedule(ctx context.Context, id string) error
	ListDashboards(ctx context.Context, limit, offset int, filter, sort, order string) (json.RawMessage, error)
	GetDashboard(ctx context.Context, id string) (json.RawMessage, error)
	GetSystemDashboard(ctx context.Context, name string) (json.RawMessage, error)
	CreateDashboardRaw(ctx context.Context, dashboardJSON []byte) (json.RawMessage, error)
	UpdateDashboardRaw(ctx context.Context, id string, dashboardJSON []byte) (json.RawMessage, error)
	PatchDashboardRaw(ctx context.Context, id string, patchJSON []byte) (json.RawMessage, error)
	DeleteDashboard(ctx context.Context, id string) error
	ListServices(ctx context.Context, start, end string) (json.RawMessage, error)
	GetServiceTopOperations(ctx context.Context, start, end, service string, tags json.RawMessage, limit int) (json.RawMessage, error)
	GetServiceMap(ctx context.Context, start, end string, tags json.RawMessage) (json.RawMessage, error)
	QueryBuilderV5(ctx context.Context, body []byte) (json.RawMessage, error)
	ListViews(ctx context.Context, source, name string) (json.RawMessage, error)
	GetView(ctx context.Context, viewID string) (json.RawMessage, error)
	CreateView(ctx context.Context, body []byte) (json.RawMessage, error)
	UpdateView(ctx context.Context, viewID string, body []byte) (json.RawMessage, error)
	DeleteView(ctx context.Context, viewID string) (json.RawMessage, error)
	GetFieldKeys(ctx context.Context, signal, metricName, searchText, fieldContext, fieldDataType, source string, limit int) (json.RawMessage, error)
	GetFieldValues(ctx context.Context, signal, name, metricName, searchText, fieldContext, source string, limit int) (json.RawMessage, error)
	GetAIFieldKeys(ctx context.Context, searchText, fieldContext, fieldDataType string, limit int) (json.RawMessage, error)
	GetTraceSummary(ctx context.Context, traceID string) (json.RawMessage, error)
	GetTraceHighlights(ctx context.Context, traceID string, views []string, limit int) (json.RawMessage, error)
	GetTraceSpan(ctx context.Context, traceID, spanID string) (json.RawMessage, error)
	ListTraceSpans(ctx context.Context, traceID, spanID, scope, view, query string, selectFields []string, offset, limit int) (json.RawMessage, error)
	GetTraceThread(ctx context.Context, traceID string, limit int, after string) (json.RawMessage, error)
	CreateAlertRule(ctx context.Context, alertJSON []byte) (json.RawMessage, error)
	UpdateAlertRule(ctx context.Context, ruleID string, alertJSON []byte) error
	DeleteAlertRule(ctx context.Context, ruleID string) error
	CheckMetricUsage(ctx context.Context, names []string) (map[string]MetricUsage, error)
	ListNotificationPolicies(ctx context.Context) ([]NotificationPolicy, error)
	GetNotificationPolicy(ctx context.Context, id string) (NotificationPolicy, error)
	CreateNotificationPolicy(ctx context.Context, input NotificationPolicyInput) (string, error)
	UpdateNotificationPolicy(ctx context.Context, id string, input NotificationPolicyInput) error
	DeleteNotificationPolicy(ctx context.Context, id string) error
	ListNotificationChannelsV2(ctx context.Context, params types.NotificationChannelListParams) (types.NotificationChannelList, error)
	GetNotificationChannel(ctx context.Context, id string) (json.RawMessage, error)
	CreateNotificationChannel(ctx context.Context, receiverJSON []byte) (json.RawMessage, error)
	UpdateNotificationChannel(ctx context.Context, id string, receiverJSON []byte) error
	DeleteNotificationChannel(ctx context.Context, id string) error
	TestNotificationChannel(ctx context.Context, receiverJSON []byte) error
	GetMetricCardinality(ctx context.Context, name string, start, end int64) (json.RawMessage, error)
	ListAIPricingRules(ctx context.Context, offset, limit int, search string) (json.RawMessage, error)
	ListUnpricedAIModels(ctx context.Context) (json.RawMessage, error)
	ListAIAttributeMappingGroups(ctx context.Context) (json.RawMessage, error)
	ListAIAttributeMappers(ctx context.Context, groupID string) (json.RawMessage, error)
	TestAIAttributeMappings(ctx context.Context, body []byte) (json.RawMessage, error)
}
