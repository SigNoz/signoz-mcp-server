// Package guardrails contains the centrally reviewed policy enforced by the
// repository's package-local TestGuardrail_* tests.
package guardrails

// MaxServerInstructionsBytes matches the 4,096 characters Claude Code and Noz
// keep of server instructions; MaxServerPreambleBytes is the self-contained
// opening Codex's guidance asks for, which carries the tool routing.
const (
	MaxServerInstructionsBytes   = 4096
	MaxServerPreambleBytes       = 512
	MaxToolDescriptionBytes      = 1024
	MaxParameterDescriptionBytes = 1024
	RequestTypeTargetBytes       = 512
	MaxTopLevelProperties        = 15
	MaxToolNameBytes             = 48
	MaxCombinedToolNameBytes     = 60
	MaxInputSchemaNestingDepth   = 13
)

// MaxToolResultChars is the ceiling for the default MCP_MAX_RESULT_CHARS cap on
// the text of one tool result. Some MCP clients save a longer result to a file
// instead of showing it (a 50,000-character rule), so an agent never reads
// the rows. Real search_traces (124,829 characters at limit=100), search_logs
// (61,132 at limit=100) and get_trace_details (1,175,207 for one trace)
// results crossed it before the cap (#452).
const MaxToolResultChars = 50000

// Docs index memory budgets, enforced by TestGuardrail_DocsIndexBuildPeakHeap
// against the embedded corpus. A single-batch build of ~750 pages peaks near
// 325 MiB and is what OOM-killed 512Mi containers (#305); the chunked build
// measures 135 to 150 MiB. The peak budget sits between the two so a
// regression to one batch fails while CI jitter does not.
const (
	DocsIndexBuildPeakHeapBudgetBytes = 224 << 20
	DocsIndexResidentBudgetBytes      = 64 << 20
	MaxDocsIndexBatchSize             = 128
)

// ClientVisibleTextPackages build the text MCP clients read (tool, resource, prompt, and
// instruction text, notes, and errors); TestGuardrail_ClientVisibleTextStyle lints them.
var ClientVisibleTextPackages = []string{
	"internal/handler/tools",
	"internal/mcp-server",
	"pkg/alert",
	"pkg/dashboard",
	"pkg/instructions",
	"pkg/metricsrules",
	"pkg/notificationchannel",
	"pkg/prompts",
	"pkg/promql",
	"pkg/querybuilder",
	"pkg/toolerrors",
	"pkg/views",
}

// BannedClientPhrases are the words and empty phrases banned from
// client-visible text.
var BannedClientPhrases = []string{
	"delve", "foster", "leverage", "utilize", "facilitate", "empower", "streamline", "robust",
	"seamless", "cutting-edge", "paradigm shift", "game changer", "transformative", "elevate",
	"embark", "supercharge", "harness", "ever-evolving", "meticulous", "intricate", "paramount",
	"realm", "tapestry", "beacon", "multifaceted",
	"it's worth noting", "it's important to note", "at the end of the day", "when it comes to",
	"at its core", "in today's world", "the reality is", "going forward",
}

// GrandfatheredClientTextEmDashes are em dashes that shipped before the lint.
// Each entry matches part of one line; remove an entry when its text changes.
var GrandfatheredClientTextEmDashes = []string{
	`) — all matching results returned (hasMore=false).`,
	`rows — all matching results returned (hasMore=false).`,
	`) — more results likely exist (hasMore=true).`,
	`rows — more results exist (hasMore=true).`,
	`) — more results exist (hasMore=true).`,
	`cap) — all ranked metrics returned for this window (hasMore=false).`,
	`Dashboard list filter — the "filter" argument of signoz_list_dashboards`,
	`http.response.status_code number — HTTP status code attribute`,
}

// HandWrittenUpstreamRoutes are the SigNoz routes called outside the generated
// client because the pinned spec lacks them. Each needed maintainer approval.
var HandWrittenUpstreamRoutes = []string{
	"/api/v1/dependency_graph",
	"/api/v2/service/top_operations",
	"/api/v2/services",
}

// OfficialServerAliases are published in first-party setup examples or sent
// during initialize. Some clients combine alias + separator + tool name.
var OfficialServerAliases = []string{"signoz", "signoz-mcp-server", "SigNozMCP"}

// GrandfatheredWideSchemaProperties pins the exact property inventory of the
// only schemas allowed above MaxTopLevelProperties. Adding or changing an
// entry requires explicit guardrail review.
var GrandfatheredWideSchemaProperties = map[string][]string{
	// source takes aggregate to 16 on purpose: a separate audit aggregate tool
	// would repeat every other parameter.
	"signoz_aggregate_logs": {
		"aggregations",
		"end",
		"filter",
		"functions",
		"groupBy",
		"having",
		"limit",
		"orderBy",
		"requestType",
		"searchContext",
		"service",
		"severity",
		"source",
		"start",
		"stepInterval",
		"timeRange",
	},
	// queryType takes aggregate to 18 on purpose: a separate AI aggregate tool
	// would repeat every other parameter.
	"signoz_aggregate_traces": {
		"aggregations",
		"end",
		"error",
		"filter",
		"functions",
		"groupBy",
		"having",
		"limit",
		"maxDuration",
		"minDuration",
		"operation",
		"orderBy",
		"queryType",
		"requestType",
		"searchContext",
		"service",
		"start",
		"stepInterval",
		"timeRange",
	},
	"signoz_create_alert": {
		"alert",
		"alertType",
		"annotations",
		"condition",
		"description",
		"disabled",
		"evaluation",
		"labels",
		"notificationSettings",
		"ruleType",
		"schemaVersion",
		"searchContext",
	},
	"signoz_query_metrics": {
		"end",
		"filter",
		"formula",
		"formulaQueries",
		"functions",
		"groupBy",
		"having",
		"isMonotonic",
		"limit",
		"metricName",
		"metricType",
		"orderBy",
		"reduceTo",
		"requestType",
		"searchContext",
		"source",
		"spaceAggregation",
		"start",
		"stepInterval",
		"temporality",
		"timeAggregation",
		"timeRange",
	},
	// orderBy, queryType, and requestType take search to 16 on purpose: a
	// separate trace-list or AI search tool would repeat the filter, time, and
	// paging parameters.
	"signoz_search_traces": {
		"end",
		"error",
		"filter",
		"limit",
		"maxDuration",
		"minDuration",
		"offset",
		"operation",
		"orderBy",
		"queryType",
		"requestType",
		"searchContext",
		"selectFields",
		"service",
		"start",
		"timeRange",
	},
	"signoz_update_alert": {
		"alert",
		"alertType",
		"annotations",
		"condition",
		"description",
		"disabled",
		"evaluation",
		"id",
		"labels",
		"notificationSettings",
		"ruleId",
		"ruleType",
		"schemaVersion",
		"searchContext",
	},
}

// ParameterVocabulary is every top-level parameter name a read-only tool may
// declare, with what the name means (SCH-7). A parameter reuses the name that
// already carries its meaning; add a name only for a new meaning. An entry
// marked Grandfathered is a released name that breaks the rule and is not a
// precedent. Adding or changing an entry requires explicit guardrail review.
var ParameterVocabulary = map[string]string{
	// Every tool.
	"searchContext": "the user's original request, verbatim (SCH-5)",

	// Paging and order.
	"limit":   "the most rows, groups, or entries to return",
	"offset":  "how many results to skip before the page starts",
	"cursor":  "the continuation value a previous result returned",
	"sort":    "the field a list is sorted by",
	"order":   "the sort direction, asc or desc, beside sort",
	"orderBy": "result order as '<key> <direction>' on query tools",

	// Time window.
	"start":     "the start of a fixed time window",
	"end":       "the end of a fixed time window",
	"timeRange": "a window ending now, as a duration such as 30m",

	// Matching.
	"filter":      "a filter expression of keys, operators, and values",
	"searchText":  "plain text or a substring to match, with no operators",
	"searchScope": "which fields searchText matches",
	"query":       "the complete query_range request on signoz_execute_builder_query. Grandfathered on signoz_list_notification_channels as a display-name match, which is searchText elsewhere",
	"name":        "the exact name of the field whose values signoz_get_field_values returns. Grandfathered on signoz_list_views as a partial match, which is searchText elsewhere",

	// The record or page a tool reads.
	"id":           "the ID of the one record the tool reads",
	"traceId":      "the ID of the trace to open",
	"metricName":   "the name of one metric",
	"metricNames":  "the names of several metrics",
	"url":          "a SigNoz docs page URL or path",
	"heading":      "a heading within a docs page",
	"section_slug": "a top-level docs section to search within. Grandfathered casing: parameter names are camelCase",

	// A value matched against one well-known field.
	"service":     "a service name to match",
	"severity":    "a log severity to match",
	"operation":   "a span name to match",
	"error":       "whether to match error spans",
	"minDuration": "the shortest span duration to match",
	"maxDuration": "the longest span duration to match",
	"cluster":     "a k8s.cluster.name value to match",
	"namespace":   "a k8s.namespace.name value to match",
	"environment": "a deployment.environment value to match",
	"kind":        "a notification channel provider to match",
	"receiver":    "an Alertmanager receiver name pattern to match",
	"state":       "one alert state to match",
	"states":      "the alert states to match",
	"active":      "whether to include firing alerts",
	"silenced":    "whether to include silenced alerts",
	"inhibited":   "whether to include inhibited alerts",
	"direction":   "which of a service's edges to keep: upstream, downstream, or both",
	"tags":        "a JSON-encoded tag filter on signoz_get_service_top_operations",

	// What to query and the shape of the result.
	"signal":        "the telemetry signal: metrics, traces, or logs",
	"source":        "the data source within a signal or Explorer, such as audit or meter",
	"queryType":     "builder_query, or builder_ai_query for AI traces",
	"requestType":   "the result shape, such as raw, scalar, or time_series",
	"view":          "which of a tool's lists to return",
	"selectFields":  "the fields to return on each row",
	"aggregations":  "the aggregation expressions to compute",
	"groupBy":       "the fields to group results by",
	"having":        "a condition on aggregated values, applied after grouping",
	"functions":     "post-query transforms applied to each series",
	"stepInterval":  "the time bucket width in seconds",
	"fieldContext":  "the one field context to list: resource, attribute, and so on",
	"fieldDataType": "the one field data type to list",

	// Metric queries.
	"formula":          "an expression over named metric queries",
	"formulaQueries":   "the extra named metric queries a formula references",
	"metricType":       "the metric type, such as gauge or sum",
	"temporality":      "the metric temporality: cumulative, delta, or unspecified",
	"isMonotonic":      "whether a sum metric only increases",
	"timeAggregation":  "how one series is aggregated within a time bucket",
	"spaceAggregation": "how series are aggregated together",
	"reduceTo":         "how a series is reduced to one value for a scalar result",

	// AI attribute mapping test.
	"groups": "the mapping groups to test in place of the saved ones",
	"spans":  "the sample spans a mapping test runs against",

	// Trace details.
	"spanId":          "the span within a trace to open or use as the starting point for a list",
	"scope":           "which spans in the trace tree to list relative to the selected span, or all spans",
	"includeOverview": "whether to include the trace overview alongside a single span",

	// Charts and saved panels.
	"queryTool":      "the query tool whose call signoz_render_chart runs and draws",
	"queryArguments": "the arguments of that query tool's call",
	"title":          "the title shown above a chart",
	"dashboardId":    "the ID of the dashboard that holds the panel to draw",
	"panel":          "the panel within a dashboard to run: its id or exact title",
	"variables":      "values for a dashboard's variables, by variable name",
}
