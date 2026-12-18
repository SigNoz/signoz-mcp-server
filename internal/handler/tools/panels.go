package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/timeutil"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

const (
	queryPanelToolName = "signoz_query_dashboard_panel"

	// panelDefaultRange is the window when neither the call, the panel, nor the
	// dashboard gives one. It is the default of the query tools.
	panelDefaultRange = "1h"

	queryPanelDashboardIDParamDescription = "Dashboard id from signoz_list_dashboards."

	queryPanelPanelParamDescription = "The panel to run: its id (its key under spec.panels in signoz_get_dashboard) or its exact title. Time series, area chart, bar chart, number, table, top list, pie chart, and list panels of logs or traces run. When nothing matches, the error lists the dashboard's panels."

	queryPanelVariablesParamDescription = "Values for the dashboard's variables, keyed by the name the dashboard gives each variable (spec.variables[].spec.name, the $name its queries use), which is often not the attribute it filters. Pass a string, number, or boolean, or an array to select several values. In builder filters, multiple values require IN or NOT IN. Omit a variable to use its saved selection. For service.name IN $service, pass {\"service\": \"checkout\"}."

	queryPanelTimeRangeDefault = "Defaults to the panel's own saved range when it has one, then the dashboard's, then 1h."

	panelUnknownReferenceMarker = "panel filter refers to a variable with no value in the request"

	// panelRowsDriftMarker logs a list panel's result whose rows this tool cannot find.
	panelRowsDriftMarker = "list panel result has no rows array where SigNoz's raw result keeps one"

	// panelListLimit caps the panels and values an error text lists.
	panelListLimit = 40

	// panelRowPageSize is the page a list panel shows when its query saves no
	// limit: the SigNoz UI's first page size (DEFAULT_LIST_PAGE_SIZE).
	panelRowPageSize = 25
	// panelRowCap is the most rows a list panel's request asks for.
	panelRowCap = 100
	// panelRowValueCut is the most characters of one value a list row keeps.
	panelRowValueCut = traceValueCut
)

// panelDrawing is how the SigNoz UI queries one kind of panel.
type panelDrawing struct {
	requestType string
	// joinsRows asks SigNoz to merge every query's rows into one table.
	joinsRows bool
	// fillsGaps reads visualization.fillSpans into formatOptions.fillGaps.
	fillsGaps bool
	// bucketedStep gives builder queries with no step a step sized so that the
	// window holds about 80 bars.
	bucketedStep bool
	// defaultLimit is the row limit of a lone builder query that sets none.
	defaultLimit int
	// rows pages a list of logs or spans as the UI's list panel does.
	rows bool
}

// panelDrawings are the panel kinds this tool draws, with the request the UI
// sends for each (frontend DashboardContainer/Panels/kinds/*/definition.ts at
// the pinned SigNoz release). Histogram, heatmap, scatter plot, geo map, and
// text panels are left out: the chart view has no mark for them.
var panelDrawings = map[string]panelDrawing{
	"signoz/TimeSeriesPanel": {requestType: timeSeriesRequest, fillsGaps: true},
	"signoz/AreaChartPanel":  {requestType: timeSeriesRequest, fillsGaps: true},
	"signoz/BarChartPanel":   {requestType: timeSeriesRequest, fillsGaps: true, bucketedStep: true},
	"signoz/NumberPanel":     {requestType: scalarRequest},
	"signoz/PieChartPanel":   {requestType: scalarRequest},
	"signoz/TopListPanel":    {requestType: scalarRequest, defaultLimit: 10},
	"signoz/TablePanel":      {requestType: scalarRequest, joinsRows: true},
	"signoz/ListPanel":       {requestType: requestTypeRaw, rows: true},
}

const supportedPanelKinds = "time series, area chart, bar chart, number, table, top list, and pie chart panels, and list panels of logs or traces"

// panelTimePreferences are the fixed ranges a panel can be saved with. A panel
// on global_time follows the dashboard's range.
var panelTimePreferences = map[string]string{
	"last_5_min":   "5m",
	"last_15_min":  "15m",
	"last_30_min":  "30m",
	"last_1_hr":    "1h",
	"last_6_hr":    "6h",
	"last_1_day":   "1d",
	"last_3_days":  "3d",
	"last_1_week":  "1w",
	"last_1_month": "30d",
}

// panelQueryEnvelopes are the query_range envelope types of the saved query
// kinds that hold one complete query.
var panelQueryEnvelopes = map[string]string{
	"signoz/BuilderQuery":   "builder_query",
	"signoz/AIBuilderQuery": "builder_ai_query",
	"signoz/PromQLQuery":    "promql",
	"signoz/ClickHouseSQL":  "clickhouse_sql",
}

// The parts of a saved dashboard this tool reads, filled from SigNoz's
// generated dashboard types by decodeSavedDashboard. The saved query and panel
// options are kept as stored.
type savedDashboard struct {
	ID   string
	Spec struct {
		Display   struct{ Name string }
		Duration  string
		Panels    map[string]savedPanel
		Variables []savedVariable
	}
}

type savedPlugin struct {
	Kind string
	Spec json.RawMessage
}

type savedPanel struct {
	Spec struct {
		Display struct {
			Name        string
			Description string
		}
		Plugin  savedPlugin
		Queries []struct {
			Spec struct{ Plugin savedPlugin }
		}
	}
}

type savedVariable struct {
	Kind string
	Spec struct {
		Name          string
		Value         string
		DefaultValue  any
		AllowMultiple bool
		AllowAllValue bool
		Plugin        struct {
			Kind string
			Spec struct {
				Name        string
				Signal      string
				CustomValue string
			}
		}
	}
}

// panelOptions are the saved display options that change the request or the result.
type panelOptions struct {
	Visualization struct {
		TimePreference string `json:"timePreference"`
		FillSpans      bool   `json:"fillSpans"`
	} `json:"visualization"`
	// SelectFields are a list panel's columns. The UI applies them to whole records, after the query.
	SelectFields []struct {
		Name string `json:"name"`
	} `json:"selectFields"`
}

type panelResultDashboard struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	WebURL string `json:"webUrl,omitempty"`
}

type panelResultPanel struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	Kind        string          `json:"kind"`
	Options     json.RawMessage `json:"options,omitempty"`
}

// panelResult is the result of signoz_query_dashboard_panel: the panel, the
// request that ran, and SigNoz's answer to it as returned.
type panelResult struct {
	Dashboard panelResultDashboard `json:"dashboard"`
	Panel     panelResultPanel     `json:"panel"`
	Query     json.RawMessage      `json:"query"`
	Result    json.RawMessage      `json:"result"`
	// Pagination says how many rows of a list panel the result holds, and where the next ones start.
	Pagination      *panelRowPagination `json:"pagination,omitempty"`
	TruncatedFields traceCuts           `json:"truncatedFields,omitempty"`
	TruncatedCount  int                 `json:"truncatedFieldCount,omitempty"`
}

// panelRowPagination bounds a list panel's rows: what came back, what fit the
// size limit, and the offset of the first row not shown.
type panelRowPagination struct {
	HasMore      bool `json:"hasMore"`
	RowsReturned int  `json:"rowsReturned"`
	RowsShown    int  `json:"rowsShown"`
	Limit        int  `json:"limit"`
	NextOffset   int  `json:"nextOffset,omitempty"`
	// FirstRowOmittedFields counts the fields left out of a first row too long to fit the result whole.
	FirstRowOmittedFields int `json:"firstRowOmittedFields,omitempty"`
}

// RegisterPanelHandlers registers signoz_query_dashboard_panel, which runs one
// panel of a saved dashboard and links the chart view of signoz_render_chart.
func (h *Handler) RegisterPanelHandlers(s *mcp.Server) {
	h.logger.Debug("Registering panel handlers")

	queryPanelTool := mcp.NewTool(queryPanelToolName, "Query a dashboard panel",
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.ChartResourceURI)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks about a panel of a saved SigNoz dashboard: to see, show, or render it, or for the values it shows. It runs the panel's saved query over the panel's time range, with the dashboard's variables filled in, and returns the panel, the request that ran, and SigNoz's result. A client that supports MCP Apps also draws the panel for the user as its type asks: lines, areas, or bars over time, a number, a bar per row, a donut, a table, or a list panel's log or span rows. "+chartShownRule+" To list a dashboard's panels or read their definitions, call signoz_get_dashboard. For data that no panel saves, call signoz_query_metrics, signoz_aggregate_logs, or signoz_aggregate_traces."),
		mcp.WithString("dashboardId", mcp.Required(), mcp.Description(queryPanelDashboardIDParamDescription)),
		mcp.WithString("panel", mcp.Required(), mcp.Description(queryPanelPanelParamDescription)),
		mcp.WithObject("variables", openObject(), mcp.Description(queryPanelVariablesParamDescription)),
		mcp.WithString("timeRange", mcp.Description(timeRangeParamDescription(queryPanelTimeRangeDefault))),
		mcp.WithString("start", intOrStringType(), mcp.Description(startParamDescription)),
		mcp.WithString("end", intOrStringType(), mcp.Description(endParamDescription)),
	)

	h.addTool(s, queryPanelTool, h.handleQueryPanel)
}

// handleQueryPanel builds the query_range request the SigNoz UI sends for a
// saved panel, runs it as signoz_execute_builder_query would, and returns
// SigNoz's result beside the panel it belongs to.
func (h *Handler) handleQueryPanel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	dashboardID, errResult := requireStringArg(args, "dashboardId")
	if errResult != nil {
		return errResult, nil
	}
	panelName, errResult := requireStringArg(args, "panel")
	if errResult != nil {
		return errResult, nil
	}
	callerVariables, errResult := panelVariableArguments(args["variables"])
	if errResult != nil {
		return errResult, nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_query_dashboard_panel", slog.String("dashboardId", dashboardID))
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.GetDashboard(ctx, dashboardID)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to get dashboard", err, slog.String("id", dashboardID))
		return upstreamError(err), nil
	}
	dashboard, err := decodeSavedDashboard(data)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to read the dashboard SigNoz returned", slog.String("id", dashboardID), slog.Any("error", err))
		return InternalErrorResult("failed to read the dashboard SigNoz returned: " + err.Error()), nil
	}

	panelID, panel, errResult := findPanel(dashboard, panelName)
	if errResult != nil {
		return errResult, nil
	}
	drawing, drawn := panelDrawings[panel.Spec.Plugin.Kind]
	if !drawn {
		return undrawnPanelError(panel), nil
	}
	envelopes, errResult := panelEnvelopes(panel)
	if errResult != nil {
		return errResult, nil
	}
	var options panelOptions
	if len(panel.Spec.Plugin.Spec) > 0 {
		if err := json.Unmarshal(panel.Spec.Plugin.Spec, &options); err != nil {
			h.logger.WarnContext(ctx, "Could not read all saved panel options, using defaults for unreadable fields",
				slog.String("dashboardId", dashboardID), slog.String("panel", panelID), slog.Any("error", err))
		}
	}

	window, timeNotes, errResult := h.panelWindow(ctx, args, dashboard, options)
	if errResult != nil {
		return errResult, nil
	}
	startMs, endMs := window.StartMs(), window.EndMs()

	if drawing.bucketedStep {
		applyBucketedStep(envelopes, startMs, endMs)
	}
	if drawing.defaultLimit > 0 {
		applyDefaultRowLimit(envelopes, drawing.defaultLimit)
	}
	var rowPage panelRowPage
	if drawing.rows {
		if rowPage, errResult = pageListPanel(panel, envelopes); errResult != nil {
			return errResult, nil
		}
		for _, field := range options.SelectFields {
			if field.Name != "" && !slices.Contains(rowPage.columns, field.Name) {
				rowPage.columns = append(rowPage.columns, field.Name)
			}
		}
	}

	refs := panelReferences(envelopes)
	variables, errResult := resolvePanelVariables(dashboard.Spec.Variables, callerVariables, refs)
	if errResult != nil {
		return errResult, nil
	}

	request := map[string]any{
		"schemaVersion":  "v1",
		"start":          startMs,
		"end":            endMs,
		"requestType":    drawing.requestType,
		"compositeQuery": map[string]any{"queries": envelopes},
		"formatOptions": map[string]any{
			"formatTableResultForUI": drawing.joinsRows,
			"fillGaps":               drawing.fillsGaps && options.Visualization.FillSpans,
		},
	}
	if len(variables) > 0 {
		request["variables"] = variables
	}
	// The builder handler reads a request as a client sends it: plain JSON values.
	query, err := plainJSONObject(request)
	if err != nil {
		return InternalErrorResult("failed to encode the panel's request: " + err.Error()), nil
	}

	inner, err := h.handleExecuteBuilderQuery(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name:      builderQueryTool,
		Arguments: map[string]any{"query": query},
	}})
	if err != nil || inner == nil || inner.IsError {
		return inner, err
	}
	h.warnUnchartableResult(ctx, queryPanelToolName, drawing.requestType, inner)

	envelope, innerNotes := splitResultBlocks(inner)
	// The handler filled in limits and orders; the result shows the request as it ran.
	ranQuery, err := json.Marshal(query)
	if err != nil {
		return InternalErrorResult("failed to encode the panel's request: " + err.Error()), nil
	}
	notes := append([]string{windowNote(startMs, endMs)}, timeNotes...)
	notes = append(notes, rowPage.notes...)
	result := panelResult{
		Dashboard: panelResultDashboard{ID: dashboardID, Title: dashboard.Spec.Display.Name},
		Panel: panelResultPanel{
			ID:          panelID,
			Title:       panel.Spec.Display.Name,
			Description: panel.Spec.Display.Description,
			Kind:        panel.Spec.Plugin.Kind,
			Options:     nonNullJSON(panel.Spec.Plugin.Spec),
		},
		Query:  ranQuery,
		Result: json.RawMessage(envelope),
	}
	if webURL, ok := util.ResourceWebURL(base, "dashboard", dashboardID); ok {
		result.Dashboard.WebURL = webURL
	}
	trailing := h.undeclaredReferenceNotes(ctx, refs.filters, variables)
	trailing = append(trailing, innerNotes...)
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		trailing = append(trailing, chartNotShownNote)
	}
	if !drawing.rows {
		payload, err := json.Marshal(result)
		if err != nil {
			h.logger.ErrorContext(ctx, "Failed to encode the panel result", slog.Any("error", err))
			return InternalErrorResult("failed to encode the panel result: " + err.Error()), nil
		}
		return structuredResultWithNotes(ctx, h.logger, payload, append(notes, trailing...)...), nil
	}

	// The rows are fitted against the finished result, notes included: a row
	// fewer each time until it fits, and a first row too long by itself is a preview.
	var res *mcp.CallToolResult
	for most := panelRowCap; ; {
		fitted, rowNotes, readable := fitListRows(result, rowPage, most)
		payload, err := json.Marshal(fitted)
		if err != nil {
			h.logger.ErrorContext(ctx, "Failed to encode the panel result", slog.Any("error", err))
			return InternalErrorResult("failed to encode the panel result: " + err.Error()), nil
		}
		res = structuredResultWithNotes(ctx, h.logger, payload, slices.Concat(notes, rowNotes, trailing)...)
		shown := 0
		if fitted.Pagination != nil {
			shown = fitted.Pagination.RowsShown
		}
		if traceResultTextSize(res) <= traceResultLimit || shown <= 1 {
			if !readable {
				h.logger.WarnContext(ctx, panelRowsDriftMarker, slog.String("dashboardId", dashboardID), slog.String("panel", panelID))
			}
			break
		}
		most = shown - 1
	}
	h.checkTraceResultSize(ctx, res)
	return res, nil
}

// decodeSavedDashboard reads the dashboard out of SigNoz's response, with or
// without the data wrapper, through the generated dashboard types.
func decodeSavedDashboard(data []byte) (savedDashboard, error) {
	var wrapped struct {
		Data json.RawMessage `json:"data"`
	}
	body := data
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Data) > 0 && wrapped.Data[0] == '{' {
		body = wrapped.Data
	}
	var wire apitypes.DashboardtypesGettableDashboardV2
	if err := json.Unmarshal(body, &wire); err != nil {
		return savedDashboard{}, err
	}

	var dashboard savedDashboard
	dashboard.ID = wire.Id
	dashboard.Spec.Display.Name = wire.Spec.Display.Name
	dashboard.Spec.Duration = deref(wire.Spec.Duration)
	dashboard.Spec.Panels = make(map[string]savedPanel, len(wire.Spec.Panels))
	for id, source := range wire.Spec.Panels {
		var panel savedPanel
		panel.Spec.Display.Name = source.Spec.Display.Name
		panel.Spec.Display.Description = deref(source.Spec.Display.Description)
		plugin, err := readSavedPlugin(source.Spec.Plugin)
		if err != nil {
			return savedDashboard{}, fmt.Errorf("panel %q: %w", id, err)
		}
		panel.Spec.Plugin = plugin
		for _, query := range source.Spec.Queries {
			plugin, err := readSavedPlugin(query.Spec.Plugin)
			if err != nil {
				return savedDashboard{}, fmt.Errorf("panel %q: %w", id, err)
			}
			panel.Spec.Queries = append(panel.Spec.Queries, struct {
				Spec struct{ Plugin savedPlugin }
			}{Spec: struct{ Plugin savedPlugin }{Plugin: plugin}})
		}
		dashboard.Spec.Panels[id] = panel
	}
	for _, source := range wire.Spec.Variables {
		variable, err := readSavedVariable(source)
		if err != nil {
			return savedDashboard{}, err
		}
		dashboard.Spec.Variables = append(dashboard.Spec.Variables, variable)
	}
	return dashboard, nil
}

// readSavedPlugin splits a plugin into its kind and its spec as stored. The
// generated plugin types are unions that hold the stored JSON.
func readSavedPlugin(plugin json.Marshaler) (savedPlugin, error) {
	stored, err := plugin.MarshalJSON()
	if err != nil {
		return savedPlugin{}, err
	}
	var parts struct {
		Kind string          `json:"kind"`
		Spec json.RawMessage `json:"spec"`
	}
	if len(stored) == 0 || string(stored) == "null" {
		return savedPlugin{}, nil
	}
	if err := json.Unmarshal(stored, &parts); err != nil {
		return savedPlugin{}, err
	}
	return savedPlugin{Kind: parts.Kind, Spec: parts.Spec}, nil
}

func readSavedVariable(source apitypes.DashboardtypesVariable) (savedVariable, error) {
	var variable savedVariable
	kind, err := source.Discriminator()
	if err != nil {
		return variable, err
	}
	variable.Kind = kind
	if kind == "TextVariable" {
		text, err := source.AsDashboardtypesVariableEnvelopeGithubComSigNozSignozPkgTypesDashboardtypesTextVariableSpec()
		if err != nil {
			return variable, err
		}
		variable.Spec.Name = text.Spec.Name
		variable.Spec.Value = text.Spec.Value
		return variable, nil
	}
	list, err := source.AsDashboardtypesVariableEnvelopeGithubComSigNozSignozPkgTypesDashboardtypesListVariableSpec()
	if err != nil {
		return variable, err
	}
	variable.Spec.Name = list.Spec.Name
	variable.Spec.AllowMultiple = deref(list.Spec.AllowMultiple)
	variable.Spec.AllowAllValue = deref(list.Spec.AllowAllValue)
	if list.Spec.DefaultValue != nil {
		stored, err := list.Spec.DefaultValue.MarshalJSON()
		if err != nil {
			return variable, err
		}
		if err := json.Unmarshal(stored, &variable.Spec.DefaultValue); err != nil {
			return variable, err
		}
	}
	if list.Spec.Plugin == nil {
		return variable, nil
	}
	if variable.Spec.Plugin.Kind, err = list.Spec.Plugin.Discriminator(); err != nil {
		return variable, err
	}
	switch variable.Spec.Plugin.Kind {
	case "signoz/CustomVariable":
		custom, err := list.Spec.Plugin.AsDashboardtypesVariablePluginVariantGithubComSigNozSignozPkgTypesDashboardtypesCustomVariableSpec()
		if err != nil {
			return variable, err
		}
		variable.Spec.Plugin.Spec.CustomValue = custom.Spec.CustomValue
	case "signoz/DynamicVariable":
		dynamic, err := list.Spec.Plugin.AsDashboardtypesVariablePluginVariantGithubComSigNozSignozPkgTypesDashboardtypesDynamicVariableSpec()
		if err != nil {
			return variable, err
		}
		variable.Spec.Plugin.Spec.Name = dynamic.Spec.Name
		variable.Spec.Plugin.Spec.Signal = string(dynamic.Spec.Signal)
	}
	return variable, nil
}

// findPanel resolves the caller's panel to one panel of the dashboard: by id
// first, then by title, compared without case or surrounding space.
func findPanel(dashboard savedDashboard, name string) (string, savedPanel, *mcp.CallToolResult) {
	panels := dashboard.Spec.Panels
	if len(panels) == 0 {
		return "", savedPanel{}, validationError("dashboardId", "names a dashboard with no panels")
	}
	if panel, ok := panels[name]; ok {
		return name, panel, nil
	}
	ids := make([]string, 0, len(panels))
	for id := range panels {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var matches []string
	for _, id := range ids {
		if strings.EqualFold(strings.TrimSpace(panels[id].Spec.Display.Name), strings.TrimSpace(name)) {
			matches = append(matches, id)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], panels[matches[0]], nil
	case 0:
		return "", savedPanel{}, validationErrorf("panel", "%q is neither a panel id nor a panel title of this dashboard. Its panels: %s", name, describePanels(panels, ids))
	default:
		return "", savedPanel{}, validationErrorf("panel", "%q is the title of %d panels. Pass one of their ids: %s", name, len(matches), describePanels(panels, matches))
	}
}

// describePanels lists panels as id, title, and kind, for an error text.
func describePanels(panels map[string]savedPanel, ids []string) string {
	shown := ids
	if len(shown) > panelListLimit {
		shown = shown[:panelListLimit]
	}
	parts := make([]string, 0, len(shown))
	for _, id := range shown {
		panel := panels[id]
		parts = append(parts, fmt.Sprintf("%q %q (%s)", id, panel.Spec.Display.Name, strings.TrimPrefix(panel.Spec.Plugin.Kind, "signoz/")))
	}
	text := strings.Join(parts, "; ")
	if len(ids) > len(shown) {
		text += fmt.Sprintf("; and %d more, listed by signoz_get_dashboard", len(ids)-len(shown))
	}
	return text
}

func undrawnPanelError(panel savedPanel) *mcp.CallToolResult {
	kind := panel.Spec.Plugin.Kind
	if kind == "signoz/TextPanel" {
		return validationErrorf("panel", "%q is a text panel, which runs no query. Read its text with signoz_get_dashboard", panel.Spec.Display.Name)
	}
	return validationErrorf("panel", "%q is a %s, which this tool does not run. It runs %s", panel.Spec.Display.Name, kind, supportedPanelKinds)
}

// panelEnvelopes turns a panel's saved query into query_range envelopes, the
// way the UI does: a composite query already holds envelopes, and any other
// kind is one query to wrap. The saved spec is forwarded as stored.
func panelEnvelopes(panel savedPanel) ([]map[string]any, *mcp.CallToolResult) {
	if len(panel.Spec.Queries) == 0 {
		return nil, validationErrorf("panel", "%q saves no query, so there is nothing to run", panel.Spec.Display.Name)
	}
	plugin := panel.Spec.Queries[0].Spec.Plugin
	switch plugin.Kind {
	case "signoz/CompositeQuery":
		var composite struct {
			Queries []map[string]any `json:"queries"`
		}
		if err := json.Unmarshal(plugin.Spec, &composite); err != nil || len(composite.Queries) == 0 {
			return nil, validationErrorf("panel", "%q saves a composite query with no queries, so there is nothing to run", panel.Spec.Display.Name)
		}
		return composite.Queries, nil
	case "signoz/Formula", "signoz/TraceOperator":
		return nil, validationErrorf("panel", "%q saves only a %s, with none of the queries it computes from, so SigNoz cannot run it", panel.Spec.Display.Name, plugin.Kind)
	}
	envelopeType, known := panelQueryEnvelopes[plugin.Kind]
	if !known {
		return nil, validationErrorf("panel", "%q saves a query of kind %q, which this tool does not run", panel.Spec.Display.Name, plugin.Kind)
	}
	var spec map[string]any
	if err := json.Unmarshal(plugin.Spec, &spec); err != nil || spec == nil {
		return nil, validationErrorf("panel", "%q saves a %s with no content, so there is nothing to run", panel.Spec.Display.Name, plugin.Kind)
	}
	return []map[string]any{{"type": envelopeType, "spec": spec}}, nil
}

// panelWindow resolves the window to query. A range in the call wins, then
// the panel's own saved range, then the dashboard's, then panelDefaultRange.
func (h *Handler) panelWindow(ctx context.Context, args map[string]any, dashboard savedDashboard, options panelOptions) (timeutil.Window, []string, *mcp.CallToolResult) {
	var notes []string
	defaultRange := panelDefaultRange
	called := hasArgument(args, "timeRange") || hasArgument(args, "start")

	preference := options.Visualization.TimePreference
	if fixed, ok := panelTimePreferences[preference]; ok {
		defaultRange = fixed
		if called {
			notes = append(notes, fmt.Sprintf("note: this panel is saved with its own range (%s); the range of this call replaced it.", preference))
		} else {
			notes = append(notes, fmt.Sprintf("note: this panel is saved with its own range (%s), which this call used.", preference))
		}
	} else {
		if preference != "" && preference != "global_time" {
			h.logger.WarnContext(ctx, "Panel has a time preference this tool does not know; the dashboard range was used", slog.String("timePreference", preference))
		}
		if saved := strings.TrimSpace(dashboard.Spec.Duration); saved != "" {
			if _, err := timeutil.ParseDuration(saved); err == nil {
				defaultRange = saved
			} else {
				h.logger.WarnContext(ctx, "Dashboard has a saved range this tool cannot read; the default range was used", slog.String("duration", saved))
				if !called {
					notes = append(notes, fmt.Sprintf("note: the dashboard's saved range %q is not a duration this tool reads, so this call used %s.", saved, panelDefaultRange))
				}
			}
		}
	}

	window, err := timeutil.ResolveWindow(args, defaultRange, time.Now())
	if err != nil {
		return timeutil.Window{}, nil, errorWithCode(CodeValidationFailed, fmt.Sprintf("%s %s", validationErrorPrefix, err.Error()))
	}
	return window, notes, nil
}

func hasArgument(args map[string]any, key string) bool {
	switch value := args[key].(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	default:
		return true
	}
}

// bucketedStepSeconds is the step the UI gives a bar chart: 60 s up to an
// hour, 120 s up to three, 180 s up to five, and past that about 80 buckets,
// rounded up to five minutes.
func bucketedStepSeconds(startMs, endMs int64) int64 {
	minutes := float64(endMs-startMs) / 60_000
	switch {
	case minutes <= 60:
		return 60
	case minutes <= 180:
		return 120
	case minutes <= 300:
		return 180
	}
	points := math.Ceil(minutes)
	interval := math.Ceil(points / 80)
	return int64(math.Ceil(interval/5)) * 5 * 60
}

// applyBucketedStep sets the bar chart step on builder queries that save none.
// PromQL, ClickHouse SQL, and formulas keep their own.
func applyBucketedStep(envelopes []map[string]any, startMs, endMs int64) {
	for _, envelope := range envelopes {
		if envelope["type"] != "builder_query" && envelope["type"] != "builder_ai_query" {
			continue
		}
		spec, _ := envelope["spec"].(map[string]any)
		if spec == nil || !unsetJSONValue(spec["stepInterval"]) {
			continue
		}
		spec["stepInterval"] = bucketedStepSeconds(startMs, endMs)
	}
}

// applyDefaultRowLimit gives a lone builder query that saves no limit the
// panel kind's own.
func applyDefaultRowLimit(envelopes []map[string]any, limit int) {
	if len(envelopes) != 1 || envelopes[0]["type"] != "builder_query" {
		return
	}
	spec, _ := envelopes[0]["spec"].(map[string]any)
	if spec != nil && unsetJSONValue(spec["limit"]) {
		spec["limit"] = limit
	}
}

// unsetJSONValue reports a value the UI treats as not set: absent, null, 0, or "".
func unsetJSONValue(value any) bool {
	switch typed := value.(type) {
	case nil:
		return true
	case float64:
		return typed == 0
	case string:
		return typed == ""
	}
	return false
}

// panelVariableArguments validates the variables argument: an object whose
// values are scalars or non-empty arrays of scalars.
func panelVariableArguments(raw any) (map[string]any, *mcp.CallToolResult) {
	if raw == nil {
		return nil, nil
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return nil, validationError("variables", `must be a JSON object keyed by variable name, such as {"service": "checkout"}`)
	}
	for name, value := range values {
		field := "variables." + name
		switch typed := value.(type) {
		case string, float64, bool, json.Number:
		case []any:
			if len(typed) == 0 {
				return nil, validationError(field, "must name at least one value; leave the variable out to keep its saved default")
			}
			for _, item := range typed {
				switch item.(type) {
				case string, float64, bool, json.Number:
				default:
					return nil, validationError(field, "must be a string, number, or boolean, or an array of them")
				}
			}
		default:
			return nil, validationError(field, "must be a string, number, or boolean, or an array of them")
		}
	}
	return values, nil
}

// allVariableValues is how the UI saves "every value" as a variable's default.
const allVariableValues = "__ALL__"

// dynamicAllValues is what SigNoz reads as "every value" of a dynamic
// variable: it drops the filter condition that names the variable.
const dynamicAllValues = "__all__"

// SigNoz can return no data for an unresolved reference, so ask for a value
// only when this panel actually needs the variable.
func resolvePanelVariables(saved []savedVariable, caller map[string]any, refs panelVariableRefs) (map[string]any, *mcp.CallToolResult) {
	declared := make([]string, 0, len(saved))
	byName := make(map[string]savedVariable, len(saved))
	for _, variable := range saved {
		if variable.Spec.Name == "" {
			continue
		}
		declared = append(declared, variable.Spec.Name)
		byName[variable.Spec.Name] = variable
	}
	callerNames := make([]string, 0, len(caller))
	for name := range caller {
		callerNames = append(callerNames, name)
	}
	sort.Strings(callerNames)
	for _, name := range callerNames {
		if _, ok := byName[name]; !ok {
			if len(declared) == 0 {
				return nil, validationError("variables."+name, "is not a variable of this dashboard, which has none")
			}
			return nil, validationErrorf("variables."+name, "is not a variable of this dashboard. Its variables: %s", strings.Join(declared, ", "))
		}
	}

	templated := referencedVariables(strings.Join(refs.templates, "\n"), declared)
	resolved := make(map[string]any, len(declared))
	for _, name := range declared {
		variable := byName[name]
		single, filtered := refs.filters[name]
		value, given := caller[name]
		if !given {
			var missing string
			value, missing = savedVariableSelection(variable)
			if missing != "" && (filtered || templated[name]) {
				return nil, validationErrorf("variables."+name, "is required for this panel: %s", missing)
			}
		}
		if values, ok := value.([]any); ok && len(values) > 1 && single {
			return nil, validationErrorf("variables."+name, "must have one value for this panel. SigNoz uses only the first value in a scalar comparison. Pass one value or use a panel that compares $%s with IN or NOT IN", name)
		}
		if value != nil {
			resolved[name] = map[string]any{"type": panelVariableType(variable), "value": value}
		}
	}
	return resolved, nil
}

func panelVariableType(variable savedVariable) string {
	if variable.Kind == "TextVariable" {
		return "text"
	}
	switch variable.Spec.Plugin.Kind {
	case "signoz/QueryVariable":
		return "query"
	case "signoz/CustomVariable":
		return "custom"
	}
	return "dynamic"
}

// savedVariableSelection is the value a variable has before anyone picks one.
// It returns a nil value for a variable with nothing to send, and a reason
// when the UI would need the variable's options to choose.
func savedVariableSelection(variable savedVariable) (value any, missing string) {
	spec := variable.Spec
	if variable.Kind == "TextVariable" {
		if spec.Value == "" {
			return nil, ""
		}
		return spec.Value, ""
	}

	every := false
	switch saved := spec.DefaultValue.(type) {
	case string:
		if saved == allVariableValues {
			every = true
		} else if saved != "" {
			if spec.AllowMultiple {
				return []any{saved}, ""
			}
			return saved, ""
		}
	case []any:
		if len(saved) == 1 && saved[0] == allVariableValues {
			every = true
		} else if len(saved) > 0 {
			return saved, ""
		}
	}
	if !every && (!spec.AllowMultiple || !spec.AllowAllValue) {
		// The UI picks the first option here, which depends on data this tool does not fetch.
		switch spec.Plugin.Kind {
		case "signoz/CustomVariable":
			return nil, fmt.Sprintf("the dashboard saves no default for it. Its values: %s", strings.Join(customVariableValues(spec.Plugin.Spec.CustomValue), ", "))
		case "signoz/QueryVariable":
			return nil, "the dashboard saves no default for it, and its values come from a saved SQL query that this tool does not run. Pass the value to use"
		default:
			return nil, fmt.Sprintf("the dashboard saves no default for it. Find values with signoz_get_field_values (name %q, signal %q)", spec.Plugin.Spec.Name, spec.Plugin.Spec.Signal)
		}
	}

	switch spec.Plugin.Kind {
	case "signoz/CustomVariable":
		values := customVariableValues(spec.Plugin.Spec.CustomValue)
		if len(values) == 0 {
			return nil, "the dashboard saves no values for it. Pass the value to use"
		}
		every := make([]any, len(values))
		for i, value := range values {
			every[i] = value
		}
		return every, ""
	case "signoz/QueryVariable":
		return nil, "its saved selection is every value of a saved SQL query, which this tool does not run. Pass the values to use"
	default:
		return dynamicAllValues, ""
	}
}

func customVariableValues(list string) []string {
	var values []string
	for _, value := range strings.Split(list, ",") {
		if value = strings.TrimSpace(value); value != "" {
			values = append(values, value)
		}
	}
	return values
}

type panelVariableRefs struct {
	// True if any comparison with this variable takes a single value.
	filters   map[string]bool
	templates []string
}

// Only the SQL and PromQL query text uses template syntax. In a legend,
// {{host.name}} names a series label, even on a dashboard with a host variable.
func panelReferences(envelopes []map[string]any) panelVariableRefs {
	refs := panelVariableRefs{filters: make(map[string]bool)}
	for _, envelope := range envelopes {
		spec, _ := envelope["spec"].(map[string]any)
		switch envelope["type"] {
		case "promql", "clickhouse_sql":
			query, _ := spec["query"].(string)
			refs.templates = append(refs.templates, query)
		case "builder_query", "builder_ai_query":
			filter, _ := spec["filter"].(map[string]any)
			expression, _ := filter["expression"].(string)
			refs.addFilter(expression)
		}
	}
	return refs
}

var builderVariableReference = regexp.MustCompile(`^\$[a-zA-Z0-9_.-]+$`)

func (refs panelVariableRefs) addFilter(expression string) {
	for _, key := range filterKeys(tokenizeFilter(expression)) {
		rest := key.rest
		if rest[0].is("NOT") {
			rest = rest[1:]
		}
		if len(rest) < 2 || rest[0].is("EXISTS", "EXIST", "BETWEEN") {
			continue
		}
		value := rest[1].text
		list := rest[0].is("IN")
		if list {
			// SigNoz expands a list only when the variable is the sole operand.
			values, _, ok := comparedValues(rest)
			if !ok || len(values) != 1 {
				continue
			}
			value = values[0]
		}
		if builderVariableReference.MatchString(value) {
			name := value[1:]
			refs.filters[name] = refs.filters[name] || !list
		}
	}
}

// Match longer template variable names before their prefixes.
func referencedVariables(queryText string, declared []string) map[string]bool {
	if queryText == "" {
		return nil
	}
	names := slices.Clone(declared)
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	used := make(map[string]bool, len(names))
	for _, name := range names {
		quoted := regexp.QuoteMeta(name)
		pattern := regexp.MustCompile(`(?:\$|\{\{\s*\.?|\[\[\s*)` + quoted + `(?:[^A-Za-z0-9_]|$)`)
		if pattern.MatchString(queryText) {
			used[name] = true
			// Blank the matches so a shorter name is not found inside them.
			queryText = regexp.MustCompile(`(?:\$|\{\{\s*\.?|\[\[\s*)`+quoted).ReplaceAllString(queryText, " ")
		}
	}
	return used
}

// SigNoz can return no data for an undeclared variable without reporting an error.
func (h *Handler) undeclaredReferenceNotes(ctx context.Context, filters map[string]bool, variables map[string]any) []string {
	var unknown []string
	for name := range filters {
		if _, sent := variables[name]; !sent {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	h.logger.WarnContext(ctx, panelUnknownReferenceMarker, slog.Any("variables", unknown))
	return []string{fmt.Sprintf("note: the panel's filter refers to $%s, which this request gave no value for, so the filter may give unexpected results. Check the saved filter and variable names with signoz_get_dashboard.", strings.Join(unknown, ", $"))}
}

// plainJSONObject returns value as the generic JSON object a client request
// decodes to.
func plainJSONObject(value any) (map[string]any, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(encoded, &object); err != nil {
		return nil, err
	}
	return object, nil
}

// splitResultBlocks returns a result's first text block and the text of the
// blocks after it.
func splitResultBlocks(result *mcp.CallToolResult) (first string, rest []string) {
	for index, block := range result.Content {
		text, ok := mcp.AsTextContent(block)
		if !ok {
			continue
		}
		if index == 0 {
			first = text.Text
			continue
		}
		rest = append(rest, text.Text)
	}
	return first, rest
}

// nonNullJSON drops a stored null so the field is left out.
func nonNullJSON(raw json.RawMessage) json.RawMessage {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return raw
}

// panelRowPage is the page of rows a list panel's request asks for.
type panelRowPage struct {
	signal string
	limit  int
	offset int
	// columns are the panel's saved columns, by name; a row keeps only these and its identity fields.
	columns []string
	// selects is set when the panel's first query saves its own selectFields, so it returns those fields, not whole records.
	selects bool
	notes   []string
}

// pageListPanel sends a list panel's request as the SigNoz UI does
// (ListPanel/definition.ts, usePanelQuery.ts, buildQueryRangeRequest.ts): raw
// rows of one logs or traces builder query, logs in a total order that ends
// in id, and the panel's page under panelRowCap: the limit its query saves, or
// the UI's first page from offset 0.
func pageListPanel(panel savedPanel, envelopes []map[string]any) (panelRowPage, *mcp.CallToolResult) {
	page := panelRowPage{limit: panelRowPageSize}
	for i, envelope := range envelopes {
		spec, _ := envelope["spec"].(map[string]any)
		signal, _ := spec["signal"].(string)
		builder := envelope["type"] == "builder_query" && (signal == "logs" || signal == "traces") || envelope["type"] == "builder_ai_query"
		if !builder || spec == nil {
			return page, validationErrorf("panel", "%q is a list panel whose query is not a logs or traces builder query, which the SigNoz UI does not list either. This tool runs list panels of logs or traces", panel.Spec.Display.Name)
		}
		if i == 0 {
			page.signal = signal
			if page.signal == "" {
				page.signal = "traces"
			}
		}
		if signal == "logs" {
			orderListByID(spec)
		}
		saved, _, _ := looseInt(spec["limit"])
		switch {
		case saved > panelRowCap:
			page.notes = append(page.notes, fmt.Sprintf("The panel's query saves a limit of %d rows; this tool reads at most %d.", saved, panelRowCap))
			spec["limit"] = panelRowCap
		case saved > 0:
			spec["limit"] = int(saved)
		default:
			// With no saved limit the UI pages on the server, from the first page.
			spec["limit"], spec["offset"] = panelRowPageSize, 0
		}
		if i == 0 {
			page.limit, _ = spec["limit"].(int)
			offset, _, _ := looseInt(spec["offset"])
			page.offset = int(offset)
			selected, _ := spec["selectFields"].([]any)
			page.selects = len(selected) > 0
		}
	}
	return page, nil
}

// orderListByID gives a logs list a total order, as the UI's
// withListOrderTiebreaker does: timestamp desc when the query saves no order,
// then id in the first key's direction, so an offset never repeats or skips a row.
func orderListByID(spec map[string]any) {
	order, _ := spec["order"].([]any)
	for _, entry := range order {
		key, _ := entry.(map[string]any)["key"].(map[string]any)
		if key["name"] == "id" {
			return
		}
	}
	if len(order) == 0 {
		order = []any{map[string]any{"key": map[string]any{"name": "timestamp"}, "direction": "desc"}}
	}
	direction, _ := order[0].(map[string]any)["direction"].(string)
	spec["order"] = append(order, map[string]any{"key": map[string]any{"name": "id"}, "direction": direction})
}

// panelRowIdentity are the fields a row keeps beside the panel's columns: what
// names the record, and when it happened.
var panelRowIdentity = map[string][]string{"logs": {"id", "timestamp"}, "traces": {"trace_id", "span_id", "timestamp"}}

// fitListRows keeps a list panel's result within the trace details budget. A
// panel's rows hold its saved columns and their identity fields (projectListRow);
// each value is cut to panelRowValueCut characters, and the leading rows that
// fit are kept, at most most of them. A first row too long by itself is a
// preview (fitListPreview). The result says how many rows came back and gives
// one way to the next ones, nextOffset; SigNoz's cursors are dropped, because
// a cursor starts after the last row SigNoz returned, past any row left out.
func fitListRows(result panelResult, page panelRowPage, most int) (panelResult, []string, bool) {
	if _, known := countQueryRangeRows(result.Result); !known {
		return result, []string{"This list panel's result does not hold its rows where SigNoz's raw result keeps them, so this tool cannot say how many came back."}, false
	}
	envelope := decodeTraceObject(result.Result)
	data, _ := envelope["data"].(map[string]any)
	inner, _ := data["data"].(map[string]any)
	queries, _ := inner["results"].([]any)
	type list struct {
		query map[string]any
		rows  []any
	}
	var lists []list
	returned := 0
	moreCursor := false
	for _, entry := range queries {
		query, _ := entry.(map[string]any)
		rows, _ := query["rows"].([]any)
		lists = append(lists, list{query, rows})
		returned += len(rows)
		if cursor, _ := query["nextCursor"].(string); cursor != "" {
			moreCursor = true
		}
		if query != nil {
			delete(query, "nextCursor")
			query["rows"] = []any{}
		}
	}
	identity := panelRowIdentity[page.signal]
	var keep []string
	if len(page.columns) > 0 {
		keep = slices.Clone(page.columns)
		for _, name := range identity {
			if !slices.Contains(keep, name) {
				keep = append(keep, name)
			}
		}
	}
	result.Result = encodeJSON(envelope)
	// Room for the rows: the budget less the rest of the result and its pagination.
	result.Pagination = &panelRowPagination{HasMore: true, RowsReturned: returned, RowsShown: returned, Limit: page.limit, NextOffset: page.offset + returned, FirstRowOmittedFields: returned}
	// The sample of cut values is added after the rows are fitted; it takes at most a sixth of the note room.
	room := traceResultLimit - traceNoteRoom - traceNoteRoom/6 - clientLen(encodeJSON(result))
	var cut traceCuts
	shown, size, omitted, previewCut := 0, 0, 0, 0
	full := false
	for at, entry := range lists {
		var kept []any
		for i, row := range entry.rows {
			if shown >= most {
				full = true
				break
			}
			if keep != nil {
				row = projectListRow(row, keep, page.signal)
			}
			path := fmt.Sprintf("result.data.data.results[%d].rows[%d]", at, i)
			whole := encodeJSON(row)
			var rowCuts traceCuts
			cutLongValues(row, path, panelRowValueCut, &rowCuts)
			rowSize := clientLen(encodeJSON(row)) + 1
			if size+rowSize > room {
				if shown > 0 {
					full = true
					break
				}
				row, rowCuts, previewCut, omitted = fitListPreview(whole, path, room, identity)
				rowSize = clientLen(encodeJSON(row)) + 1
			}
			size += rowSize
			cut = append(cut, rowCuts...)
			kept = append(kept, row)
			shown++
		}
		// The rows kept so far are saved before the loop ends, whichever limit ended it.
		if entry.query != nil && kept != nil {
			entry.query["rows"] = kept
		}
		if full {
			break
		}
	}
	result.Result = encodeJSON(envelope)

	more := shown < returned || moreCursor || (page.limit > 0 && returned >= page.limit)
	result.Pagination = &panelRowPagination{HasMore: more, RowsReturned: returned, RowsShown: shown, Limit: page.limit, FirstRowOmittedFields: omitted}
	var notes []string
	switch {
	case returned == 0:
		notes = append(notes, "SigNoz returned no rows for this list panel in the window queried.")
	case shown < returned:
		notes = append(notes, fmt.Sprintf("SigNoz returned %d rows; the first %d fit this result's size limit.", returned, shown))
	case returned >= page.limit:
		notes = append(notes, fmt.Sprintf("SigNoz returned %d rows, the most the panel's query asks for.", returned))
	default:
		notes = append(notes, fmt.Sprintf("SigNoz returned %d rows; the panel's query asks for at most %d.", returned, page.limit))
	}
	if previewCut > 0 {
		left := ""
		if omitted > 0 {
			left = fmt.Sprintf(" and %d of its fields are left out (pagination.firstRowOmittedFields)", omitted)
		}
		notes = append(notes, fmt.Sprintf("The first row is too long to show whole: its values are cut to %d characters%s. signoz_execute_builder_query with this result's query returns it whole.", previewCut, left))
	}
	if keep != nil && shown > 0 {
		note := fmt.Sprintf("Each row holds the panel's columns (%s)%s, not the whole record.", listWords(page.columns, 8), identityWords(page.signal, page.columns))
		if !more {
			note += " signoz_execute_builder_query with this result's query " + page.readsOn(keep != nil) + "."
		}
		notes = append(notes, note)
	}
	if more {
		result.Pagination.NextOffset = page.offset + shown
		notes = append(notes, fmt.Sprintf("More rows may exist. To read them, call signoz_execute_builder_query with this result's query, its compositeQuery.queries[0].spec.offset set to pagination.nextOffset (%d). That call %s.", result.Pagination.NextOffset, page.readsOn(keep != nil)))
	}
	if len(cut) > 0 {
		result.TruncatedFields, result.TruncatedCount = cut.sample(), len(cut)
		notes = append(notes, fmt.Sprintf("Values over %d characters are cut, ending in a marker with their length: %s. signoz_execute_builder_query with this result's query returns them whole.", panelRowValueCut, cut.list()))
	}
	return result, notes, true
}

// readsOn says what signoz_execute_builder_query returns for the result's
// query, which the notes name as the way to more rows: the fields the panel's
// query selects, or whole records, which are long, with how to ask for fewer.
func (page panelRowPage) readsOn(columns bool) string {
	switch {
	case page.selects:
		return "returns only the fields its compositeQuery.queries[0].spec.selectFields names"
	case columns:
		return "returns whole records, every field of each, often over 1,000 characters a record; to read only the panel's columns, also set compositeQuery.queries[0].spec.selectFields to panel.options.selectFields"
	}
	return `returns whole records, every field of each, often over 1,000 characters a record; to read fewer fields, also set compositeQuery.queries[0].spec.selectFields to their keys, such as [{"name":"body"}]`
}

// listWords names up to most items, then says how many more there are.
func listWords(items []string, most int) string {
	if len(items) <= most {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(items[:most], ", "), len(items)-most)
}

// identityWords names the identity fields a row holds beside the panel's columns.
func identityWords(signal string, columns []string) string {
	var extra []string
	for _, name := range panelRowIdentity[signal] {
		if !slices.Contains(columns, name) {
			extra = append(extra, name)
		}
	}
	owner := "the record's "
	if signal == "traces" {
		owner = "the span's "
	}
	switch len(extra) {
	case 0:
		return ""
	case 1:
		return " and " + owner + extra[0]
	case 2:
		return " and " + owner + extra[0] + " and " + extra[1]
	}
	return " and " + owner + strings.Join(extra[:len(extra)-1], ", ") + ", and " + extra[len(extra)-1]
}

// panelLegacyTraceColumns are trace columns a panel can save under the names
// SigNoz used before it renamed them, with the name a raw row carries now.
// SigNoz's migration of saved views (141_rename_saved_view_deprecated_trace_fields)
// maps them so; dashboards were not migrated.
var panelLegacyTraceColumns = map[string]string{"serviceName": "service.name", "durationNano": "duration_nano", "httpMethod": "http_method", "responseStatusCode": "response_status_code"}

// projectListRow lays a row out as the SigNoz UI's prepareRawTable does before
// it applies the panel's columns: the children of the record's maps lifted one
// level, the maps in name order (the order SigNoz writes a record's keys in),
// beside the record's own fields and the row's timestamp. Unlike the UI, a
// field of the record wins over a map's child of the same name: a span's name
// is not its scope's, and an attribute named id does not name the record. It
// keeps the fields keep names. A span's column saved under a legacy name that
// the row lacks is read from the current name, and kept under the saved one.
func projectListRow(row any, keep []string, signal string) any {
	obj, ok := row.(map[string]any)
	if !ok {
		return row
	}
	record, _ := obj["data"].(map[string]any)
	flat := make(map[string]any, len(record)+1)
	for _, key := range slices.Sorted(maps.Keys(record)) {
		if children, ok := record[key].(map[string]any); ok {
			maps.Copy(flat, children)
		}
	}
	if stamp, ok := obj["timestamp"]; ok && stamp != nil && stamp != "" {
		flat["timestamp"] = stamp
	}
	maps.Copy(flat, record)
	data := make(map[string]any, len(keep))
	for _, name := range keep {
		value, ok := flat[name]
		if current, legacy := panelLegacyTraceColumns[name]; !ok && legacy && signal == "traces" {
			value, ok = flat[current]
		}
		if ok {
			data[name] = value
		}
	}
	projected := map[string]any{"data": data}
	if stamp, ok := obj["timestamp"]; ok {
		projected["timestamp"] = stamp
	}
	return projected
}

// fitListPreview shortens a row too long to fit room by itself, as
// fitTraceSpan shortens a span: its values are cut shorter, down to
// traceValueFloor characters, and then fields are left out, the identity
// fields last and the others by name. original is the row before any cut, so
// each cut keeps the length SigNoz returned. It returns the row, its cuts,
// the length its values are cut to, and how many fields it left out.
func fitListPreview(original []byte, path string, room int, identity []string) (any, traceCuts, int, int) {
	limit := panelRowValueCut
	for limit > traceValueFloor {
		limit = max(traceValueFloor, limit/2)
		fresh := decodeTraceObject(original)
		var cuts traceCuts
		cutLongValues(fresh, path, limit, &cuts)
		if clientLen(encodeJSON(fresh))+1 <= room {
			return fresh, cuts, limit, 0
		}
	}
	whole := decodeTraceObject(original)
	data, _ := whole["data"].(map[string]any)
	type field struct{ parent, name string }
	var fields []field
	for _, name := range identity {
		if _, ok := data[name]; ok {
			fields = append(fields, field{"", name})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(data)) {
		if slices.Contains(identity, name) {
			continue
		}
		if children, ok := data[name].(map[string]any); ok && len(children) > 0 {
			for _, child := range slices.Sorted(maps.Keys(children)) {
				fields = append(fields, field{name, child})
			}
			continue
		}
		fields = append(fields, field{"", name})
	}
	build := func(n int) (map[string]any, traceCuts) {
		fresh := decodeTraceObject(original)
		source, _ := fresh["data"].(map[string]any)
		kept := make(map[string]any, n)
		for _, f := range fields[:n] {
			if f.parent == "" {
				kept[f.name] = source[f.name]
				continue
			}
			children, _ := kept[f.parent].(map[string]any)
			if children == nil {
				children = map[string]any{}
				kept[f.parent] = children
			}
			children[f.name] = source[f.parent].(map[string]any)[f.name]
		}
		if source != nil {
			fresh["data"] = kept
		}
		var cuts traceCuts
		cutLongValues(fresh, path, traceValueFloor, &cuts)
		return fresh, cuts
	}
	n := max(sort.Search(len(fields)+1, func(k int) bool {
		candidate, _ := build(k)
		return clientLen(encodeJSON(candidate))+1 > room
	})-1, 0)
	preview, cuts := build(n)
	return preview, cuts, traceValueFloor, len(fields) - n
}
