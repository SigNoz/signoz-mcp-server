package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

func (h *Handler) RegisterQueryBuilderV5Handlers(s *mcp.Server) {
	h.logger.Debug("Registering query builder v5 handlers")

	executeQuery := mcp.NewTool("signoz_execute_builder_query", "Run a Query Builder query",
		withReadOnlyToolAnnotations(),
		mcp.WithDescription(
			"Use only for queries dedicated tools cannot express, such as PromQL or ClickHouse SQL (one SELECT). "+
				"Use signoz_query_metrics for metrics and formulas, signoz_search_logs/signoz_search_traces for rows, signoz_aggregate_logs/signoz_aggregate_traces for grouped/top-N stats. Discover fields with signoz_get_field_keys. "+
				traceRequestScopeGuidance+" Scalar metrics reduce per step. reduceTo avg of a percentile is not the window percentile, and reduceTo sum of a rate is not a count. "+
				"Omit limit on formula inputs. SigNoz applies it before the formula and drops other series. "+
				"See signoz://query-builder/examples for requests and signoz://traces/query-builder-guide, signoz://logs/query-builder-guide, signoz://ai/query-builder-guide, signoz://metrics-aggregation-guide, signoz://promql/instructions for syntax.",
		),
		mcp.WithInputSchema[types.ExecuteBuilderQueryInput](),
	)

	h.addTool(s, executeQuery, h.handleExecuteBuilderQuery)

	queryBuilderExamples := mcp.NewResource(
		"signoz://query-builder/examples",
		"Query Builder Request Examples",
		mcp.WithResourceDescription("Read this when composing the query argument of signoz_execute_builder_query and a complete request shape is still needed after the signal's guide. It provides one query_range request from the SigNoz OpenAPI spec per query type (builder, formula, PromQL, ClickHouse SQL) and request type (raw, scalar, time_series) across logs, traces, and metrics."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(querybuilder.Examples))),
	)
	h.addResource(s, queryBuilderExamples, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     querybuilder.Examples,
			},
		}, nil
	})

	tracesQueryBuilderGuide := mcp.NewResource(
		"signoz://traces/query-builder-guide",
		"Traces Query Builder Guide",
		mcp.WithResourceDescription("Read this before writing Query Builder v5 JSON for traces or filtering on unfamiliar trace fields. It explains filter syntax, field discovery, built-in span fields, row and aggregate queries, limits, ordering, timestamps, and examples for rows, single values, and time series."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(querybuilder.TracesQueryBuilderGuide))),
	)

	h.addResource(s, tracesQueryBuilderGuide, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     querybuilder.TracesQueryBuilderGuide,
			},
		}, nil
	})

	aiQueryBuilderGuide := mcp.NewResource(
		"signoz://ai/query-builder-guide",
		"AI Query Builder Guide",
		mcp.WithResourceDescription("Read this before AI observability queries: LLM cost, tokens, models, or tool calls, per call or per trace. It covers queryType builder_ai_query on signoz_search_traces and signoz_aggregate_traces, the trace-level fields and where they work, how cost and token totals are computed (including cache tokens), examples for both tools, and saving a builder_ai_query as an alert. Full requests are in signoz://query-builder/examples."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(querybuilder.AIQueryBuilderGuide))),
	)

	h.addResource(s, aiQueryBuilderGuide, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     querybuilder.AIQueryBuilderGuide,
			},
		}, nil
	})

	logsQueryBuilderGuide := mcp.NewResource(
		"signoz://logs/query-builder-guide",
		"Logs Query Builder Guide",
		mcp.WithResourceDescription("Read this before writing Query Builder v5 JSON for logs or filtering on unfamiliar log fields. It explains filter syntax, field discovery, body, JSON-path, and cross-field search(), row and aggregate queries, stable pagination, limits, ordering, timestamps, and examples for rows, single values, and time series. It also lists the SigNoz audit event fields and values for source=\"audit\"."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(querybuilder.LogsQueryBuilderGuide))),
	)

	h.addResource(s, logsQueryBuilderGuide, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     querybuilder.LogsQueryBuilderGuide,
			},
		}, nil
	})
}

func missingSQLName(fields map[string]any) bool {
	switch fields["upstreamCode"] {
	case "unknown_identifier":
		return fields["status"] == http.StatusBadRequest
	case "unknown_table", "unknown_database":
		return fields["status"] == http.StatusNotFound
	case "unknown":
		// Older SigNoz returns the ClickHouse driver error verbatim. SQL after the prefix can contain arbitrary text.
		message, _ := fields["upstreamMessage"].(string)
		code, _, ok := strings.Cut(message, ", message: ")
		return fields["status"] == http.StatusInternalServerError && ok &&
			(code == "code: 47" || code == "code: 60" || code == "code: 81")
	}
	return false
}

func builderQueryError(err error, query map[string]any) *mcp.CallToolResult {
	res := upstreamQueryError(err, "")
	fields, _ := res.StructuredContent.(map[string]any)
	if !missingSQLName(fields) {
		return res
	}
	// The same storage errors can come from SQL generated by SigNoz for a builder query.
	composite, _ := query["compositeQuery"].(map[string]any)
	queries, _ := composite["queries"].([]any)
	for _, raw := range queries {
		envelope, _ := raw.(map[string]any)
		if envelope["type"] == string(apitypes.Querybuildertypesv5QueryTypeClickhouseSql) {
			return withQueryGuidance(res, "Check the SQL names and aliases. The bundled ClickHouse schema can differ from this instance, especially on older self-hosted installations. "+
				"Use signoz_get_field_keys to discover logical fields. For logs or traces, try signoz_search_logs, signoz_search_traces or their aggregate tools. For metrics, try signoz_query_metrics. "+
				"Keep the same filters, time range and measurement. If no equivalent query is available, report the limitation.")
		}
	}
	return res
}

func (h *Handler) handleExecuteBuilderQuery(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	h.logger.DebugContext(ctx, "Tool called: signoz_execute_builder_query")

	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		h.logger.WarnContext(ctx, "Invalid arguments payload type", slog.String("type", fmt.Sprintf("%T", req.Params.Arguments)))
		return notAJSONObjectError(), nil
	}

	queryObj, ok := args["query"].(map[string]any)
	if !ok {
		h.logger.WarnContext(ctx, "Invalid query parameter type", slog.String("type", fmt.Sprintf("%T", args["query"])))
		return validationError("query", "must be a JSON object"), nil
	}

	if start, isNumber := queryObj["start"].(float64); queryObj["start"] == nil || isNumber && start == 0 {
		return validationError("query.start", `is required: set start and end to Unix milliseconds, for example "start": 1697385600000`), nil
	}

	if _, misplaced := queryObj["searchContext"]; misplaced {
		delete(queryObj, "searchContext")
		h.logger.WarnContext(ctx, "Ignored MCP metadata in Query Builder request",
			slog.String("validation.path", "query.searchContext"))
	}
	applied := querybuilder.ApplyBounds(queryObj)
	finalQueryJSON, err := json.Marshal(queryObj)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to marshal query object", logpkg.ErrAttr(err))
		return InternalErrorResult("failed to marshal query object: " + err.Error()), nil
	}

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	data, err := client.QueryBuilderV5(ctx, finalQueryJSON)
	if err != nil {
		h.logQueryFailure(ctx, "Failed to execute query builder v5", err)
		return builderQueryError(err, queryObj), nil
	}

	h.logger.DebugContext(ctx, "Successfully executed query builder v5")

	var notes []string
	if len(applied) > 0 {
		requestType, _ := queryObj["requestType"].(string)
		notes = append(notes, queryBoundsDecisionsNote(applied, requestType))
	}
	steps := responseStepIntervals(ctx, h.logger, "signoz_execute_builder_query", data)
	warnings := extractBackendWarningMessages(data)
	measurements := builderQueryMeasurementNotes(queryObj, steps, warnings)
	notes = append(notes, h.recordMeasurementNotes(ctx, "signoz_execute_builder_query", measurements)...)
	warnBackendWarnings(ctx, h.logger, "signoz_execute_builder_query", warnings)
	warnUnparsedWarningEnvelope(ctx, h.logger, "signoz_execute_builder_query", data, len(warnings))
	return resultWithNotes(data, notes...), nil
}

func queryBoundsDecisionsNote(applied []querybuilder.AppliedBounds, requestType string) string {
	var b strings.Builder
	b.WriteString("[Decisions applied]\n")
	for _, bounds := range applied {
		var decisions []string
		if bounds.LimitDefaulted {
			decisions = append(decisions, fmt.Sprintf("limit=%d (request-type default)", bounds.Limit))
		}
		if bounds.OrderDefaulted {
			decisions = append(decisions, fmt.Sprintf("order=%s (signal-safe default)", bounds.OrderText()))
		}
		fmt.Fprintf(&b, "  %s: %s\n", bounds.QueryName, strings.Join(decisions, ", "))
	}
	if requestType == "time_series" {
		b.WriteString("  NOTE: time_series limits select top groups using the ordering across the entire time range; a short-lived spike can fall outside the selected groups.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}
