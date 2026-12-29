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
)

const (
	queryPanelToolName = "signoz_query_dashboard_panel"

	panelDefaultRange = "1h"

	queryPanelPanelParamDescription = "The panel to run: its id (its key under spec.panels in signoz_get_dashboard) or its exact title. Time series, area chart, bar chart, number, table, top list, pie chart, and list panels of logs or traces run. When nothing matches, the error lists the dashboard's panels."

	queryPanelVariablesParamDescription = "Values for the dashboard's variables, keyed by the name the dashboard gives each variable (spec.variables[].spec.name, the $name its queries use), which is often not the attribute it filters. Pass a string, number, or boolean, or an array to select several values. In builder filters, multiple values require IN or NOT IN. Omit a variable to use its saved selection. For service.name IN $service, pass {\"service\": \"checkout\"}."

	queryPanelTimeRangeDefault = "Defaults to the panel's own saved range when it has one, then the dashboard's, then 1h."

	panelUnknownReferenceMarker = "panel filter refers to a variable with no value in the request"

	panelRowsDriftMarker = "list panel result has no rows array where SigNoz's raw result keeps one"

	panelListLimit = 40

	// Match the SigNoz UI's DEFAULT_LIST_PAGE_SIZE when no limit is saved.
	panelRowPageSize = 25
	panelRowCap      = 100
	panelRowValueCut = traceValueCut
)

type panelDrawing struct {
	requestType  string
	joinsRows    bool
	fillsGaps    bool
	bucketedStep bool
	defaultLimit int
	rows         bool
}

// Match DashboardContainer/Panels/kinds/*/definition.ts in SigNoz for
// panel kinds the chart view can render.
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

var panelQueryEnvelopes = map[string]string{
	"signoz/BuilderQuery":   "builder_query",
	"signoz/AIBuilderQuery": "builder_ai_query",
	"signoz/PromQLQuery":    "promql",
	"signoz/ClickHouseSQL":  "clickhouse_sql",
}

type savedDashboard struct {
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

type panelOptions struct {
	Visualization struct {
		TimePreference string `json:"timePreference"`
		FillSpans      bool   `json:"fillSpans"`
	} `json:"visualization"`
	// The UI projects panel columns after fetching whole records.
	SelectFields []struct {
		Name string `json:"name"`
	} `json:"selectFields"`
}

type panelResultDashboard struct {
	dashboardRef
	Title  string `json:"title"`
	WebURL string `json:"webUrl,omitempty"`
}

type panelResultPanel struct {
	ID          string          `json:"id"`
	Title       string          `json:"title"`
	Description string          `json:"description,omitempty"`
	Kind        string          `json:"kind"`
	Options     json.RawMessage `json:"options,omitempty" jsonschema:"Display options specific to this panel kind."`
}

type panelResult struct {
	Dashboard       panelResultDashboard `json:"dashboard"`
	Panel           panelResultPanel     `json:"panel"`
	Query           json.RawMessage      `json:"query" jsonschema:"The query sent to SigNoz after resolving panel variables."`
	Result          json.RawMessage      `json:"result" jsonschema:"Query data in the format for this panel. Check pagination for more rows."`
	Pagination      *panelRowPagination  `json:"pagination,omitempty"`
	TruncatedFields traceCuts            `json:"truncatedFields,omitempty"`
	TruncatedCount  int                  `json:"truncatedFieldCount,omitempty"`
}

type panelRowPagination struct {
	HasMore               bool `json:"hasMore"`
	RowsReturned          int  `json:"rowsReturned"`
	RowsShown             int  `json:"rowsShown"`
	Limit                 int  `json:"limit"`
	NextOffset            int  `json:"nextOffset,omitempty"`
	FirstRowOmittedFields int  `json:"firstRowOmittedFields,omitempty"`
}

func (h *Handler) RegisterPanelHandlers(s *mcp.Server) {
	h.logger.Debug("Registering panel handlers")

	queryPanelTool := mcp.NewTool(queryPanelToolName, "Query a dashboard panel",
		mcp.WithOutputSchema[panelResult](),
		withReadOnlyToolAnnotations(),
		mcp.WithMeta(mcpapps.ToolMeta(mcpapps.ChartResourceURI, "Querying dashboard panel…", "Dashboard panel queried")),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription(
			"Show a saved dashboard panel or read its values. Pass dashboardId for a tenant dashboard or systemName for a built-in dashboard such as AI Observability Overview. This tool runs the panel's saved query over the panel's time range, with the dashboard's variables filled in, and returns the panel, the request that ran, and SigNoz's result. A client that supports MCP Apps also draws the panel for the user as its type asks: lines, areas, or bars over time, a number, a bar per row, a donut, a table, or a list panel's log or span rows. "+chartShownRule+" To list a dashboard's panels or read their definitions, call signoz_get_dashboard. For data that no panel saves, call signoz_query_metrics, signoz_aggregate_logs, or signoz_aggregate_traces."),
		withDashboardSelector("dashboardId"),
		mcp.WithString("panel", mcp.Required(), mcp.Description(queryPanelPanelParamDescription)),
		mcp.WithObject("variables", openObject(), mcp.Description(queryPanelVariablesParamDescription)),
		mcp.WithString("timeRange", mcp.Description(timeRangeParamDescription(queryPanelTimeRangeDefault))),
		mcp.WithString("start", intOrStringType(), mcp.Description(startParamDescription)),
		mcp.WithString("end", intOrStringType(), mcp.Description(endParamDescription)),
	)

	h.addTool(s, queryPanelTool, h.handleQueryPanel)
}

func (h *Handler) handleQueryPanel(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	ref, errResult := dashboardRefFromArgs(args, "dashboardId")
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

	data, base, errResult := h.readDashboard(ctx, ref)
	if errResult != nil {
		return errResult, nil
	}
	dashboard, err := decodeSavedDashboard(data)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to read the dashboard SigNoz returned", slog.Any("dashboard", ref), slog.Any("error", err))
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
				slog.Any("dashboard", ref), slog.String("panel", panelID), slog.Any("error", err))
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
	// The builder expects the same plain JSON values it gets from MCP clients.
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
	// Marshal after the builder adds its limits and ordering so callers can replay the query.
	ranQuery, err := json.Marshal(query)
	if err != nil {
		return InternalErrorResult("failed to encode the panel's request: " + err.Error()), nil
	}
	notes := append([]string{windowNote(startMs, endMs)}, timeNotes...)
	notes = append(notes, rowPage.notes...)
	result := panelResult{
		Dashboard: panelResultDashboard{dashboardRef: ref, Title: dashboard.Spec.Display.Name},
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
	if webURL, ok := ref.webURL(base); ok {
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

	// Notes count against the same size budget as the rows.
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
				h.logger.WarnContext(ctx, panelRowsDriftMarker, slog.Any("dashboard", ref), slog.String("panel", panelID))
			}
			break
		}
		most = shown - 1
	}
	h.checkTraceResultSize(ctx, res)
	return res, nil
}

func decodeSavedDashboard(data []byte) (savedDashboard, error) {
	var wrapped struct {
		Data json.RawMessage `json:"data"`
	}
	body := data
	if err := json.Unmarshal(data, &wrapped); err == nil && len(wrapped.Data) > 0 && wrapped.Data[0] == '{' {
		body = wrapped.Data
	}
	var wire struct {
		Spec apitypes.DashboardtypesDashboardSpec `json:"spec"`
	}
	if err := json.Unmarshal(body, &wire); err != nil {
		return savedDashboard{}, err
	}

	var dashboard savedDashboard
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

// Generated plugin unions retain the original JSON.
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

func findPanel(dashboard savedDashboard, name string) (string, savedPanel, *mcp.CallToolResult) {
	panels := dashboard.Spec.Panels
	if len(panels) == 0 {
		return "", savedPanel{}, validationError("panel", "cannot be selected because this dashboard has no panels")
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

// Composite queries already contain query_range envelopes.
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

// Beyond five hours the UI targets about 80 bars, rounding the interval
// up to a multiple of five minutes.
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

func applyDefaultRowLimit(envelopes []map[string]any, limit int) {
	if len(envelopes) != 1 || envelopes[0]["type"] != "builder_query" {
		return
	}
	spec, _ := envelopes[0]["spec"].(map[string]any)
	if spec != nil && unsetJSONValue(spec["limit"]) {
		spec["limit"] = limit
	}
}

// The UI treats zero as an unset limit or step.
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

const allVariableValues = "__ALL__"

// The UI saves "__ALL__". SigNoz expects "__all__" to drop the filter.
const dynamicAllValues = "__all__"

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

func nonNullJSON(raw json.RawMessage) json.RawMessage {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	return raw
}

type panelRowPage struct {
	signal  string
	limit   int
	offset  int
	columns []string
	// The query's selectFields can restrict the record before panel projection.
	selects bool
	notes   []string
}

// Match list pagination in ListPanel/definition.ts, usePanelQuery.ts and
// buildQueryRangeRequest.ts in the SigNoz UI.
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

// The UI's withListOrderTiebreaker adds id to prevent offset pagination
// from skipping or repeating rows with equal sort keys.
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

var panelRowIdentity = map[string][]string{"logs": {"id", "timestamp"}, "traces": {"trace_id", "span_id", "timestamp"}}

// SigNoz cursors resume after the last row returned, skipping rows that
// did not fit. Resume by offset from the last row shown instead.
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
	result.Pagination = &panelRowPagination{HasMore: true, RowsReturned: returned, RowsShown: returned, Limit: page.limit, NextOffset: page.offset + returned, FirstRowOmittedFields: returned}
	// Reserve a sixth of the note budget for the truncation sample added later.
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

func (page panelRowPage) readsOn(columns bool) string {
	switch {
	case page.selects:
		return "returns only the fields its compositeQuery.queries[0].spec.selectFields names"
	case columns:
		return "returns whole records, every field of each, often over 1,000 characters a record; to read only the panel's columns, also set compositeQuery.queries[0].spec.selectFields to panel.options.selectFields"
	}
	return `returns whole records, every field of each, often over 1,000 characters a record; to read fewer fields, also set compositeQuery.queries[0].spec.selectFields to their keys, such as [{"name":"body"}]`
}

func listWords(items []string, most int) string {
	if len(items) <= most {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(items[:most], ", "), len(items)-most)
}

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

// SigNoz migration 141_rename_saved_view_deprecated_trace_fields updated
// saved views but left dashboards with the old column names.
var panelLegacyTraceColumns = map[string]string{"serviceName": "service.name", "durationNano": "duration_nano", "httpMethod": "http_method", "responseStatusCode": "response_status_code"}

// Match prepareRawTable's key order, but let the record's own fields win
// collisions. A scope name must never replace the span name or an attribute
// overwrite the record ID.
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

// Start each cut from the original row to preserve reported value lengths.
// If fields must go, retain the identity fields longest.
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
