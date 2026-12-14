package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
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
	renderPanelToolName = "signoz_render_panel"

	// panelDefaultRange is the window when neither the call, the panel, nor the
	// dashboard gives one. It is the default of the query tools.
	panelDefaultRange = "1h"

	renderPanelDashboardIDParamDescription = "Dashboard id from signoz_list_dashboards."

	renderPanelPanelParamDescription = "The panel to draw: its id (its key under spec.panels in signoz_get_dashboard) or its exact title. Time series, area chart, bar chart, number, table, top list, pie chart, and list panels of logs or traces are drawn. When nothing matches, the error lists the dashboard's panels."

	renderPanelVariablesParamDescription = "Values for the dashboard's variables, keyed by the name the dashboard gives each variable (spec.variables[].spec.name, the $name its queries use), which is often not the attribute it filters. Pass a string, number, or boolean, or an array to select several values. In builder filters, multiple values require IN or NOT IN. Omit a variable to use its saved selection. For service.name IN $service, pass {\"service\": \"checkout\"}."

	renderPanelTimeRangeDefault = "Defaults to the panel's own saved range when it has one, then the dashboard's, then 1h."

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

const drawnPanelKinds = "time series, area chart, bar chart, number, table, top list, and pie chart panels, and list panels of logs or traces"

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

// panelOptions are the saved display options that change the request.
type panelOptions struct {
	Visualization struct {
		TimePreference string `json:"timePreference"`
		FillSpans      bool   `json:"fillSpans"`
	} `json:"visualization"`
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

// panelResult is the result of signoz_render_panel: what was drawn, the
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
}

// RegisterPanelHandlers registers signoz_render_panel, which draws one panel
// of a saved dashboard with the chart view of signoz_render_chart.
func (h *Handler) RegisterPanelHandlers(s *mcp.Server) {
	h.logger.Debug("Registering panel handlers")

	renderPanelTool := mcp.NewTool(renderPanelToolName,
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.ChartResourceURI)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Use this only when the user asks to see, show, or render a panel of a saved SigNoz dashboard. It runs the panel's saved query over the panel's time range, with the dashboard's variables filled in, and returns the panel, the request that ran, and SigNoz's result. A client that supports MCP Apps draws it for the user as the panel's type asks: lines, areas, or bars over time, a number, a bar per row, a donut, a table, or a list panel's log or span rows. "+chartShownRule+" To list a dashboard's panels or read their definitions, call signoz_get_dashboard. To chart a query that no panel saves, call signoz_render_chart."),
		mcp.WithString("dashboardId", mcp.Required(), mcp.Description(renderPanelDashboardIDParamDescription)),
		mcp.WithString("panel", mcp.Required(), mcp.Description(renderPanelPanelParamDescription)),
		mcp.WithObject("variables", openObject(), mcp.Description(renderPanelVariablesParamDescription)),
		mcp.WithString("timeRange", mcp.Description(timeRangeParamDescription(renderPanelTimeRangeDefault))),
		mcp.WithString("start", intOrStringType(), mcp.Description(startParamDescription)),
		mcp.WithString("end", intOrStringType(), mcp.Description(endParamDescription)),
	)

	h.addTool(s, renderPanelTool, h.handleRenderPanel)
}

// handleRenderPanel builds the query_range request the SigNoz UI sends for a
// saved panel, runs it as signoz_execute_builder_query would, and returns
// SigNoz's result beside the panel it belongs to.
func (h *Handler) handleRenderPanel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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

	h.logger.DebugContext(ctx, "Tool called: signoz_render_panel", slog.String("dashboardId", dashboardID))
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
	}

	refs := panelReferences(envelopes)
	variables, errResult := resolvePanelVariables(dashboard.Spec.Variables, callerVariables, refs)
	if errResult != nil {
		return errResult, nil
	}
	rowPage.variables = len(variables) > 0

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
	h.warnUnchartableResult(ctx, renderPanelToolName, drawing.requestType, inner)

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
	if drawing.rows {
		var rowNotes []string
		var readable bool
		result, rowNotes, readable = fitListRows(result, rowPage)
		if !readable {
			h.logger.WarnContext(ctx, panelRowsDriftMarker, slog.String("dashboardId", dashboardID), slog.String("panel", panelID))
		}
		notes = append(notes, rowNotes...)
	}
	payload, err := json.Marshal(result)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to encode the panel result", slog.Any("error", err))
		return InternalErrorResult("failed to encode the panel result: " + err.Error()), nil
	}

	notes = append(notes, h.undeclaredReferenceNotes(ctx, refs.filters, variables)...)
	notes = append(notes, innerNotes...)
	if mcpapps.SupportOf(ctx) == mcpapps.SupportAbsent {
		notes = append(notes, chartNotShownNote)
	}
	res := structuredResultWithNotes(ctx, h.logger, payload, notes...)
	if drawing.rows {
		h.checkTraceResultSize(ctx, res)
	}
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
	return validationErrorf("panel", "%q is a %s, which this tool does not draw. It draws %s", panel.Spec.Display.Name, kind, drawnPanelKinds)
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
	// variables is set when the request carries dashboard variables, which the search tools cannot.
	variables bool
	notes     []string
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
			return page, validationErrorf("panel", "%q is a list panel whose query is not a logs or traces builder query, which the SigNoz UI does not list either. This tool draws list panels of logs or traces", panel.Spec.Display.Name)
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

// fitListRows keeps a list panel's result within the trace details budget:
// each value cut to panelRowValueCut characters, then the leading rows that fit.
// The result says how many rows came back and where the next ones start.
func fitListRows(result panelResult, page panelRowPage) (panelResult, []string, bool) {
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
			query["rows"] = []any{}
		}
	}
	result.Result = encodeJSON(envelope)
	// Room for the rows: the budget less the rest of the result and its pagination.
	result.Pagination = &panelRowPagination{HasMore: true, RowsReturned: returned, RowsShown: returned, Limit: page.limit, NextOffset: page.offset + returned}
	// The sample of cut values is added after the rows are fitted; it takes at most a sixth of the note room.
	room := traceResultLimit - traceNoteRoom - traceNoteRoom/6 - clientLen(encodeJSON(result))
	var cut traceCuts
	shown := 0
	size := 0
	for at, entry := range lists {
		var kept []any
		for i, row := range entry.rows {
			var rowCuts traceCuts
			cutLongValues(row, fmt.Sprintf("result.data.data.results[%d].rows[%d]", at, i), panelRowValueCut, &rowCuts)
			size += clientLen(encodeJSON(row)) + 1
			if shown > 0 && size > room {
				break
			}
			cut = append(cut, rowCuts...)
			kept = append(kept, row)
			shown++
		}
		if entry.query != nil && kept != nil {
			entry.query["rows"] = kept
		}
	}
	result.Result = encodeJSON(envelope)

	more := shown < returned || moreCursor || (page.limit > 0 && returned >= page.limit)
	result.Pagination = &panelRowPagination{HasMore: more, RowsReturned: returned, RowsShown: shown, Limit: page.limit}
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
	if more {
		result.Pagination.NextOffset = page.offset + shown
		search := "signoz_search_traces"
		if page.signal == "logs" {
			search = "signoz_search_logs"
		}
		// The search tools take no variables, and SigNoz answers a filter that names one with no rows.
		other := fmt.Sprintf(", or %s with the panel's filter over the same window", search)
		if page.variables {
			other = ", which carries the dashboard's variables"
		}
		notes = append(notes, fmt.Sprintf("More rows may exist. To read them, call signoz_execute_builder_query with this result's query and the query's offset set to %d%s; dashboard.webUrl opens the dashboard in SigNoz.", result.Pagination.NextOffset, other))
	}
	if len(cut) > 0 {
		result.TruncatedFields, result.TruncatedCount = cut.sample(), len(cut)
		notes = append(notes, fmt.Sprintf("Values over %d characters are cut, ending in a marker with their length: %s. signoz_execute_builder_query with this result's query returns them whole.", panelRowValueCut, cut.list()))
	}
	return result, notes, true
}
