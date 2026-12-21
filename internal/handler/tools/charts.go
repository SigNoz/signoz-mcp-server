package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

const (
	renderChartToolName = "signoz_render_chart"
	builderQueryTool    = "signoz_execute_builder_query"
	timeSeriesRequest   = "time_series"
	scalarRequest       = "scalar"

	renderChartQueryToolParamDescription = "Tool that runs the query: signoz_query_metrics for a metric, signoz_aggregate_traces for span statistics, signoz_aggregate_logs for log counts and statistics, or signoz_execute_builder_query for a formula across queries, PromQL, or ClickHouse SQL."

	renderChartQueryArgumentsParamDescription = "Arguments for the tool named in queryTool, written as for a direct call to it. requestType defaults to time_series here, which draws lines over time; set it to scalar for one total, or with groupBy one bar per group. Scalar signoz_query_metrics calls require reduceTo. For a counter total, use timeAggregation increase and reduceTo sum. For signoz_execute_builder_query set query.requestType to time_series or scalar. With groupBy, set limit to 10 or fewer, because each group is one line or bar. " +
		traceScopeGroupingGuidance + " Example for signoz_aggregate_traces: {\"aggregations\": \"p99(duration_nano)\", \"groupBy\": \"service.name\", \"filter\": \"isEntryPoint = true OR isRoot = true\", \"timeRange\": \"6h\", \"limit\": 5}."

	renderChartTitleParamDescription = "Chart heading, such as \"Checkout p99 latency\". Defaults to the metric or aggregation. Leave out the time range; the chart shows it."

	// chartNotShownNote goes on a result sent to a client that declared its
	// capabilities without MCP Apps. A client that declared nothing gets no
	// note: most HTTP clients cannot declare capabilities per request, and
	// many of them do render the chart.
	chartNotShownNote = "note: this client did not declare MCP Apps support, so it shows no chart for this result. Give the user the values; do not say a chart is displayed."

	// chartShownRule stops a host with its own chart tool (Claude Desktop) from
	// drawing the data twice: the model cannot see whether the view was drawn.
	// It is in the descriptions so that it reaches clients that declare nothing.
	chartShownRule = "Treat the chart as shown unless a note in the result says the client shows none or the user says none appeared: do not draw the same data again with another chart tool."
)

// DrawsOnly reports whether a tool only draws what a tool without a view
// returns, so hiding it costs a client that draws no views nothing.
// signoz_query_dashboard_panel is not one: no other tool runs a saved panel.
func DrawsOnly(toolName string) bool {
	return toolName == renderChartToolName || toolName == renderTraceToolName || toolName == renderThreadToolName
}

// chartQueryTools are the tools signoz_render_chart can run: the ones that
// return the SigNoz query-range envelope the chart view reads.
var chartQueryTools = []string{
	"signoz_query_metrics",
	"signoz_aggregate_traces",
	"signoz_aggregate_logs",
	builderQueryTool,
}

// RegisterChartHandlers registers signoz_render_chart and the MCP Apps view
// that draws its result. Only this tool and signoz_query_dashboard_panel link
// the view: a host mounts it on every call of a linked tool, so the tools a
// chart's query runs through stay unlinked and an agent asks for a chart here.
func (h *Handler) RegisterChartHandlers(s *mcp.Server) {
	h.logger.Debug("Registering chart handlers")

	renderChartTool := mcp.NewTool(renderChartToolName, "Show a chart",
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.ChartResourceURI)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks to see, plot, chart, or graph a metric, a log count, or a span statistic: over time, as one total, or as one value per group. It runs one time-series or scalar query through the tool named in queryTool and returns that tool's result unchanged. A client that supports MCP Apps draws that result for the user: lines for a time series, and a number, a bar per group, or a table for a scalar result. "+chartShownRule+" To answer a question or analyze data, call the query tool directly. When the user asks for a chart up front, call this in place of the query tool, because its result carries the same data."),
		mcp.WithString("queryTool", mcp.Required(), mcp.Enum(chartQueryTools...), mcp.Description(renderChartQueryToolParamDescription)),
		mcp.WithObject("queryArguments", mcp.Required(), openObject(), mcp.Description(renderChartQueryArgumentsParamDescription)),
		mcp.WithString("title", mcp.Description(renderChartTitleParamDescription)),
	)

	h.addTool(s, renderChartTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return h.handleRenderChart(ctx, req, func(name string) mcp.ToolHandlerFunc { return h.validatedTool(s, name) })
	})

	chartView := mcp.NewResource(
		mcpapps.ChartResourceURI,
		"SigNoz Chart View",
		mcp.WithResourceDescription("HTML view that an MCP Apps host draws for a signoz_render_chart or signoz_query_dashboard_panel result. A host loads it by itself; an agent has no reason to read it."),
		mcp.WithMIMEType(mcpapps.ResourceMIMEType),
		mcp.WithResourceSize(int64(len(mcpapps.ChartHTML))),
		// On the listing too, so a host can review the policy without fetching the page.
		mcp.WithResourceMeta(mcpapps.ResourceMeta()),
	)

	h.addResource(s, chartView, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: mcpapps.ResourceMIMEType,
				Text:     mcpapps.ChartHTML,
				Meta:     mcpapps.ResourceMeta(),
			},
		}, nil
	})
}

// handleRenderChart runs the query named by queryTool through that tool's own
// handler and returns its result unchanged, so a client without MCP Apps
// still gets the data and the view reads one result shape.
func (h *Handler) handleRenderChart(ctx context.Context, req mcp.CallToolRequest, queryHandler func(string) mcp.ToolHandlerFunc) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}

	queryTool, _ := args["queryTool"].(string)
	if !slices.Contains(chartQueryTools, queryTool) {
		return validationErrorf("queryTool", "must be one of: %s", strings.Join(chartQueryTools, ", ")), nil
	}
	queryArgs, ok := args["queryArguments"].(map[string]any)
	if !ok {
		return validationErrorf("queryArguments", "must be a JSON object holding the arguments of %s", queryTool), nil
	}
	if title, present := args["title"]; present && title != nil {
		if _, isString := title.(string); !isString {
			return validationError("title", "must be a string"), nil
		}
	}

	rawQueryArgs, err := rawChartQueryArguments(ctx, queryArgs)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to encode chart query arguments", slog.String("queryTool", queryTool), slog.Any("error", err))
		return InternalErrorResult("failed to encode queryArguments: " + err.Error()), nil
	}
	rawQueryArgs, requestType, errResult := chartRequestType(queryTool, queryArgs, rawQueryArgs)
	if errResult != nil {
		return errResult, nil
	}

	next := queryHandler(queryTool)
	if next == nil {
		h.logger.ErrorContext(ctx, "Chart query tool is not registered", slog.String("queryTool", queryTool))
		return InternalErrorResult(fmt.Sprintf("%s is not available on this server, so %s cannot run its query.", queryTool, renderChartToolName)), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_render_chart", slog.String("queryTool", queryTool))

	// The query tool reads its arguments from the request and, for values it
	// forwards verbatim, from the raw arguments cached in ctx; both now hold
	// queryArguments instead of this tool's own arguments.
	queryCtx, decoded := mcp.CacheToolArguments(ctx, rawQueryArgs)
	result, err := next(queryCtx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: queryTool, Arguments: decoded}})
	if err != nil || result == nil || result.IsError {
		return result, err
	}
	h.warnUnchartableResult(ctx, queryTool, requestType, result)
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		appendNotes(ctx, h.logger, result, chartNotShownNote)
	}
	return result, nil
}

// openObject declares an object whose keys this tool does not define, in the
// form the catalog's other open objects use: no properties, any additional key.
func openObject() mcp.PropertyOption {
	return func(property map[string]any) {
		delete(property, "properties")
		property["additionalProperties"] = map[string]any{}
	}
}

// chartEnvelopeDriftMarker is the static log marker for a result the chart
// view cannot draw; grep it in production logs.
const chartEnvelopeDriftMarker = "chart query result is not the envelope of its request type; the chart view shows nothing for it"

// warnUnchartableResult logs when a successful query did not come back in the
// envelope the view reads (data.type equal to the request type, with
// data.data.results[]). The result still goes to the caller unchanged. The view
// runs in the user's browser and cannot report that SigNoz changed the shape,
// so this log is the only production signal.
func (h *Handler) warnUnchartableResult(ctx context.Context, queryTool, requestType string, result *mcp.CallToolResult) {
	var envelope struct {
		Data struct {
			Type string `json:"type"`
			Data struct {
				Results []json.RawMessage `json:"results"`
			} `json:"data"`
		} `json:"data"`
	}
	block0 := ""
	if len(result.Content) > 0 {
		if text, ok := mcp.AsTextContent(result.Content[0]); ok {
			block0 = text.Text
		}
	}
	err := json.Unmarshal([]byte(block0), &envelope)
	if err == nil && envelope.Data.Type == requestType && envelope.Data.Data.Results != nil {
		return
	}
	h.logger.WarnContext(ctx, chartEnvelopeDriftMarker,
		slog.String("queryTool", queryTool),
		slog.String("requestType", requestType),
		slog.String("data.type", envelope.Data.Type),
		slog.Bool("json", err == nil))
}

// rawChartQueryArguments returns queryArguments as the client wrote it, so a
// number the query tool forwards keeps its digits. A handler called without
// the server's argument cache falls back to re-encoding the decoded value.
func rawChartQueryArguments(ctx context.Context, queryArgs map[string]any) (json.RawMessage, error) {
	var outer map[string]json.RawMessage
	if raw := mcp.RawToolArguments(ctx); len(raw) > 0 {
		if err := json.Unmarshal(raw, &outer); err == nil && len(outer["queryArguments"]) > 0 {
			return outer["queryArguments"], nil
		}
	}
	return json.Marshal(queryArgs)
}

// chartRequestType returns the request type the query will run with. It
// rejects a type the view cannot draw and fills time_series where the caller
// left the type out. The builder tool takes a whole query body, so its request
// type is checked in place and never filled in.
func chartRequestType(queryTool string, queryArgs map[string]any, raw json.RawMessage) (json.RawMessage, string, *mcp.CallToolResult) {
	if queryTool == builderQueryTool {
		query, _ := queryArgs["query"].(map[string]any)
		if query == nil {
			return nil, "", validationError("queryArguments.query", "must be a JSON object: the Query Builder request body")
		}
		requestType, _ := query["requestType"].(string)
		if requestType != timeSeriesRequest && requestType != scalarRequest {
			return nil, "", validationErrorf("queryArguments.query.requestType",
				"must be %q or %q, because this tool draws values over time or one value per group. For raw rows call %s directly", timeSeriesRequest, scalarRequest, builderQueryTool)
		}
		return raw, requestType, nil
	}

	switch requestType := queryArgs["requestType"]; requestType {
	case timeSeriesRequest, scalarRequest:
		return raw, requestType.(string), nil
	case nil, "":
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, "", validationErrorf("queryArguments", "must be a JSON object holding the arguments of %s", queryTool)
		}
		fields["requestType"] = json.RawMessage(`"` + timeSeriesRequest + `"`)
		filled, err := json.Marshal(fields)
		if err != nil {
			return nil, "", InternalErrorResult("failed to encode queryArguments: " + err.Error())
		}
		return filled, timeSeriesRequest, nil
	default:
		return nil, "", validationErrorf("queryArguments.requestType",
			"must be %q or %q; when omitted, this tool uses %q", timeSeriesRequest, scalarRequest, timeSeriesRequest)
	}
}
