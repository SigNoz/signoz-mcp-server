package tools

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	"github.com/SigNoz/signoz-mcp-server/pkg/dashboard"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/promql"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// v2 dashboard tool input schemas, extracted from the SigNoz OpenAPI spec
// (docs/api/openapi.yml) as self-contained JSON Schemas with the Perses plugin
// oneOf unions intact. They are served to MCP clients verbatim; the handlers
// are pure pass-throughs to the v2 API, which is the authoritative validator.
//
//go:embed schemas/dashboard_create.json
var createDashboardSchema []byte

//go:embed schemas/dashboard_update.json
var updateDashboardSchema []byte

//go:embed schemas/dashboard_patch.json
var patchDashboardSchema []byte

// updatableDashboardFields are the PUT body fields (from the update schema);
// GET-only fields like createdAt/orgId/webUrl must be dropped or v2 rejects them.
var updatableDashboardFields = updatableFieldsFromSchema(updateDashboardSchema)

// fetchedDashboardFields are the top-level fields of a signoz_get_dashboard
// body, read from the generated response type, plus the webUrl this server adds.
var fetchedDashboardFields = func() map[string]struct{} {
	fields := map[string]struct{}{"webUrl": {}}
	gettable := reflect.TypeFor[apitypes.DashboardtypesGettableDashboardV2]()
	for i := range gettable.NumField() {
		if name, _, _ := strings.Cut(gettable.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
			fields[name] = struct{}{}
		}
	}
	return fields
}()

// textPanelKind is the queryless static Markdown panel added in SigNoz
// v0.142.0. Its panel spec still requires a queries array, which must be an
// empty [] (never null) so the strict v2 decoder accepts it.
const textPanelKind = "signoz/TextPanel"

// rejectDashboardUUIDAlias is the shared coded denial for the removed legacy
// "uuid" input alias. Dashboard tools are canonical-id-only: schema-aware
// clients must be steered to "id" instead of silently accepting both.
func rejectDashboardUUIDAlias() *mcp.CallToolResult {
	return errorWithCode(CodeValidationFailed, `Parameter validation failed: "uuid" is no longer accepted. Pass the dashboard id as "id".`)
}

// dashboardIDFromArgs reads the canonical "id" and reports whether the removed
// legacy "uuid" alias was supplied (which is rejected before any upstream call).
func dashboardIDFromArgs(args map[string]any) (id string, legacyAlias bool) {
	if _, present := args["uuid"]; present {
		return "", true
	}
	id, _ = args["id"].(string)
	return id, false
}

// normalizeTextPanelQueries walks spec.panels and, for every signoz/TextPanel,
// replaces a missing or null queries array with []. The v2 panel spec requires
// queries on every panel, but a TextPanel carries no query; forwarding null
// (e.g. from a GET shape round-tripped through a client) would be rejected by
// the strict decoder. Query-bearing panels are untouched: the backend enforces
// their exactly-one-query rule.
func normalizeTextPanelQueries(raw map[string]any) {
	spec, ok := raw["spec"].(map[string]any)
	if !ok {
		return
	}
	panels, ok := spec["panels"].(map[string]any)
	if !ok {
		return
	}
	for _, entry := range panels {
		panel, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		normalizeTextPanelSpecQueries(panel["spec"])
	}
}

func normalizeTextPanelSpecQueries(value any) {
	panelSpec, ok := value.(map[string]any)
	if !ok {
		return
	}
	plugin, ok := panelSpec["plugin"].(map[string]any)
	if !ok {
		return
	}
	if kind, _ := plugin["kind"].(string); kind != textPanelKind {
		return
	}
	if queries, present := panelSpec["queries"]; present && queries != nil {
		return
	}
	panelSpec["queries"] = []any{}
}

// normalizeDashboardResponse preserves the upstream response shape and source,
// while making queryless TextPanels safe to feed back into update. It fails open
// for malformed or unexpected bodies.
func normalizeDashboardResponse(data []byte) []byte {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var response map[string]any
	if err := decoder.Decode(&response); err != nil {
		return data
	}
	dashboardBody := response
	if wrapped, ok := response["data"].(map[string]any); ok {
		dashboardBody = wrapped
	}
	normalizeTextPanelQueries(dashboardBody)
	normalized, err := json.Marshal(response)
	if err != nil {
		return data
	}
	return normalized
}

func normalizeTextPanelPatchValues(patch any) {
	operations, ok := patch.([]any)
	if !ok {
		return
	}
	for _, rawOperation := range operations {
		operation, ok := rawOperation.(map[string]any)
		if !ok {
			continue
		}
		path, _ := operation["path"].(string)
		value, ok := operation["value"].(map[string]any)
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(path, "/spec/panels/") && strings.Count(path, "/") == 3:
			normalizeTextPanelSpecQueries(value["spec"])
		case strings.HasPrefix(path, "/spec/panels/") && strings.HasSuffix(path, "/spec"):
			normalizeTextPanelSpecQueries(value)
		}
	}
}

func updatableFieldsFromSchema(schemaJSON []byte) map[string]struct{} {
	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schemaJSON, &s); err != nil {
		panic("dashboards: cannot parse embedded update schema: " + err.Error())
	}
	fields := make(map[string]struct{}, len(s.Properties))
	for k := range s.Properties {
		switch k {
		case "id", "searchContext": // envelope, not body
		default:
			fields[k] = struct{}{}
		}
	}
	return fields
}

// rawInputSchema replaces the default object schema with a pre-built schema.
func rawInputSchema(schema []byte) mcp.ToolOption {
	return func(t *mcp.Tool) {
		t.InputSchema = json.RawMessage(schema)
	}
}

// Template fetch configuration for signoz_import_dashboard.
// templateRepoBaseURLVar is a var (not const) so tests can point it at a
// local httptest server. Templates are fetched from the SigNoz/dashboards
// `main` branch — we deliberately do not pin a SHA, so new upstream
// templates become reachable as soon as they land.
const (
	templateRepoRef      = "main"
	templateFetchTimeout = 30 * time.Second
)

var (
	templateRepoBaseURLVar = "https://raw.githubusercontent.com/SigNoz/dashboards"
	templateHTTPClient     = &http.Client{Timeout: templateFetchTimeout}
)

func (h *Handler) RegisterDashboardHandlers(s *mcp.Server) {
	h.logger.Debug("Registering dashboard handlers")

	tool := mcp.NewTool("signoz_list_dashboards", "List dashboards",
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user wants to discover tenant dashboards, browse their summaries, or find a dashboard id. It returns names, descriptions, tags, timestamps, source and a total count. For full definitions use signoz_get_dashboard. A legacy: true row is a fallback summary because v2 decoding failed, often for v1 data. Migrate or repair it before a v2 read or edit. source is user or integration; only user dashboards can be updated, patched, or deleted. source is not a list-filter column: filter by name, description, tags, creator, timestamps, or locked state, then distinguish user vs integration client-side across pages. When looking for a specific dashboard, page by raising offset by limit until you have covered total before concluding it is absent."),
		mcp.WithString("limit", mcp.DefaultString("50"), intOrStringType(), mcp.Description("Maximum dashboard summaries per page. Default 50; values above 200 are clamped (the v2 API's server-side cap).")),
		mcp.WithString("offset", mcp.DefaultString("0"), intOrStringType(), mcp.Description("Number of dashboard summaries to skip. Default 0; raise by limit to page until you reach total.")),
		mcp.WithString("filter", mcp.Description("Optional server-side filter over dashboard metadata (name, description, tags, creator, timestamps, locked state); omit to list all. "+
			"Read signoz://dashboard/list-filter-guide for the filter DSL grammar, per-key operators, value formats, and examples. "+
			"Example: \"name CONTAINS 'overview' AND locked = true\".")),
		mcp.WithString("sort", mcp.Enum("updated_at", "created_at", "name"), mcp.Description("Sort field: 'updated_at' (default), 'created_at', or 'name'.")),
		mcp.WithString("order", mcp.Enum("asc", "desc"), mcp.Description("Sort order: 'asc' or 'desc' (default 'desc').")),
	)

	h.addTool(s, tool, h.handleListDashboards)

	getDashboardTool := mcp.NewTool("signoz_get_dashboard", "Get a dashboard",
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user wants the complete definition of one known tenant dashboard, including its layout, variables, panels, and queries. Use signoz_list_dashboards first when the id is unknown. Do not use this to browse: signoz_list_dashboards lists tenant summaries and signoz_list_dashboard_templates lists curated templates. Get-by-id can return source user, system, or integration; keep source as returned. Only source=user dashboards can be updated, patched, or deleted; system and integration writes fail with a coded upstream error."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Known dashboard id. Required; use signoz_list_dashboards to discover it. Do not send uuid.")),
	)

	h.addTool(s, getDashboardTool, h.handleGetDashboard)

	createDashboardTool := mcp.NewTool(
		"signoz_create_dashboard", "Create a dashboard",
		withCreateToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants a custom SigNoz dashboard built from a complete title, layout, variables, and panel configuration; use signoz_import_dashboard instead when a curated template fits. "+
				"Use signoz_create_view instead to save one Explorer query. Before composing the payload, read signoz://dashboard/instructions, signoz://dashboard/widgets-instructions, signoz://dashboard/widgets-examples, and signoz://dashboard/examples (complete worked dashboards), then follow the query-specific resource linked by the widget guide. "+
				"SigNoz saves a panel whose query returns no data, such as one on a key the workspace lacks, so dry-run each panel's query through signoz_execute_builder_query before saving.",
		),
		rawInputSchema(createDashboardSchema),
	)

	h.addTool(s, createDashboardTool, h.handleCreateDashboard)

	updateDashboardTool := mcp.NewTool(
		"signoz_update_dashboard", "Replace a dashboard",
		withUpdateToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants to change an existing SigNoz dashboard. This is a full replacement, not a partial patch: fetch it with signoz_get_dashboard, take the \"data\" object out of that response, merge only the requested changes into it, and preserve every other field. Send that object's fields at the top level; the {status, data} response envelope is not accepted as input. For small, targeted edits prefer signoz_patch_dashboard, which avoids re-sending the whole dashboard. "+
				"Use signoz_update_view instead for a saved Explorer query. Before composing changed panels, read signoz://dashboard/instructions, signoz://dashboard/widgets-instructions, and signoz://dashboard/widgets-examples, then follow the query-specific resource linked by the widget guide. "+
				"SigNoz saves a panel whose query returns no data, so dry-run each changed panel's query through signoz_execute_builder_query first.",
		),
		rawInputSchema(updateDashboardSchema),
	)

	h.addTool(s, updateDashboardTool, h.handleUpdateDashboard)

	patchDashboardTool := mcp.NewTool(
		"signoz_patch_dashboard", "Edit selected dashboard fields",
		withPatchToolAnnotations(),
		mcp.WithDescription(
			"Apply a partial update to a v2 dashboard using an RFC 6902 JSON Patch, without re-sending the whole dashboard. "+
				"Supply the dashboard 'id' and 'patch' (an array of {op, path, value} operations). Paths are JSON Pointers into the dashboard's postable shape, "+
				"e.g. /spec/display/name, /spec/panels/<panelId>, /spec/panels/<panelId>/spec/queries/0, /spec/variables/0, /tags/-. "+
				"Prefer this over signoz_update_dashboard for targeted changes (renaming, adding/editing one panel or query, tweaking a variable). "+
				"Apply is lenient (remove on a missing path is a no-op; add creates missing parents) but the result is still validated; locked dashboards are rejected. "+
				"Adding a panel takes two ops, the panel and a grid item at /spec/layouts/0/spec/items/-; SigNoz saves a panel with no grid item but leaves it out of the layout. "+
				"SigNoz saves a query with no data, so dry-run changed queries through signoz_execute_builder_query. signoz://dashboard/patch-instructions has worked recipes and exact paths.",
		),
		rawInputSchema(patchDashboardSchema),
	)

	h.addTool(s, patchDashboardTool, h.handlePatchDashboard)

	deleteDashboardTool := mcp.NewTool("signoz_delete_dashboard", "Delete a dashboard",
		withDeleteToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user has confirmed they want to permanently delete one user dashboard. The deletion is irreversible. Use signoz_list_dashboards to discover the id when needed. Only user dashboards can be deleted; upstream returns a coded denial for others. Use signoz_delete_view for saved Explorer views."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Dashboard id to delete. Required; use signoz_list_dashboards to discover it. Do not send uuid.")),
	)

	h.addTool(s, deleteDashboardTool, h.handleDeleteDashboard)

	importDashboardTool := mcp.NewTool(
		"signoz_import_dashboard", "Import a dashboard from a template",
		withCreateToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants a new dashboard from a curated SigNoz/dashboards template, not a custom configuration. Pass a known relative template path; if it is unknown, call signoz_list_dashboard_templates first. The server fetches the selected template and creates the dashboard (the v2 API validates it). Use signoz_create_dashboard for a custom layout or queries.",
		),
		mcp.WithString("path", mcp.Required(), mcp.Description("Relative JSON path from signoz_list_dashboard_templates, for example hostmetrics/hostmetrics.json. Do not pass a URL or absolute path.")),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
	)

	h.addTool(s, importDashboardTool, h.handleImportDashboard)

	listTemplatesTool := mcp.NewTool(
		"signoz_list_dashboard_templates", "List dashboard templates",
		withReadOnlyToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants to browse curated dashboard templates or discover a path for signoz_import_dashboard. It returns the matching bundled templates with id, title, path, description, category, and keywords, plus their total. Pass searchText with the technology the user named; omit it only to browse the full catalog. It does not list dashboards already created in the tenant; use signoz_list_dashboards for those.",
		),
		mcp.WithString("searchText", mcp.Description(`Words matched case-insensitively against each template's id, title, path, category, description, and keywords; a template must match every word. Example: "postgres" or "kubernetes pod". At most 2048 characters. If nothing matches, retry with fewer words. Omit to return the full catalog.`)),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
	)

	h.addTool(s, listTemplatesTool, h.handleListDashboardTemplates)

	// resources for create and update dashboard
	h.registerDashboardResources(s)
}

// dashboardListMaxLimit is the v2 /api/v2/dashboards server-side page cap
// (MaxListLimit). Clamping to it keeps the requested limit equal to what the
// server returns, so paging by offset does not overshoot and silently skip rows.
const dashboardListMaxLimit = 200

func (h *Handler) handleListDashboards(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	h.logger.DebugContext(ctx, "Tool called: signoz_list_dashboards")
	limit, offset, limitClamped, errResult := pageArgs(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	// v2 caps the page size tighter than the shared MaxLimit; clamp to the
	// server cap so the requested limit equals what the server returns and
	// paging by offset does not overshoot total and silently skip rows.
	if limit > dashboardListMaxLimit {
		limit = dashboardListMaxLimit
		limitClamped = true
	}
	filter, sort, order := "", "", ""
	if args, ok := req.Params.Arguments.(map[string]any); ok {
		filter = strings.TrimSpace(stringArg(args, "filter"))
		sort = strings.TrimSpace(stringArg(args, "sort"))
		order = strings.TrimSpace(stringArg(args, "order"))
	}

	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	resultJSON, err := client.ListDashboards(ctx, limit, offset, filter, sort, order)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to list dashboards", err)
		return upstreamError(err), nil
	}

	// Inject a webUrl deep link into each "dashboards" entry (keyed by "id").
	// Fails open: any parse problem or missing base URL leaves result unchanged.
	if base != "" {
		resultJSON = util.InjectListWebURL(resultJSON, base, "dashboard", "dashboards", "id")
	}

	if limitClamped {
		return structuredResultWithNotes(ctx, h.logger, resultJSON, fmt.Sprintf(
			"Requested limit exceeded the maximum of %d and was clamped. Use offset to page through the rest.",
			dashboardListMaxLimit)), nil
	}
	return structuredResult(resultJSON), nil
}

func (h *Handler) handleGetDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	id, legacyAlias := dashboardIDFromArgs(args)
	if legacyAlias {
		return rejectDashboardUUIDAlias(), nil
	}
	if id == "" {
		h.logger.WarnContext(ctx, "Empty id parameter")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Provide a dashboard id from signoz_list_dashboards. Example: {"id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890"}`), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_get_dashboard", slog.String("id", id))
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.GetDashboard(ctx, id)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to get dashboard", err, slog.String("id", id))
		return upstreamError(err), nil
	}
	data = normalizeDashboardResponse(data)
	data = h.enrichDashboardWebURL(ctx, base, data, id)
	return structuredResult(data), nil
}

// enrichDashboardWebURL injects a webUrl deep link into a single-dashboard
// passthrough body. Delegates to util.InjectWebURL, which preserves large
// int64 fields and fails open on unparseable input.
func (h *Handler) enrichDashboardWebURL(ctx context.Context, base string, data []byte, id string) []byte {
	return util.InjectWebURL(data, base, "dashboard", id)
}

// enrichCreatedDashboardWebURL injects webUrl into a create response whose id is
// only known from the body (the server generates it). It reads just the id
// (under a "data" envelope or at top level) with a
// targeted probe that does not touch the body, then delegates the actual
// injection to util.InjectWebURL (precision-preserving, fails open).
func (h *Handler) enrichCreatedDashboardWebURL(ctx context.Context, base string, data []byte) []byte {
	if base == "" {
		return data
	}
	var probe struct {
		ID   string `json:"id"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(data, &probe)
	id := probe.Data.ID
	if id == "" {
		id = probe.ID
	}
	if id == "" {
		return data
	}
	return util.InjectWebURL(data, base, "dashboard", id)
}

func (h *Handler) handleCreateDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rawConfig, ok := req.Params.Arguments.(map[string]any)

	if !ok || len(rawConfig) == 0 {
		h.logger.WarnContext(ctx, "Received empty or invalid arguments map.")
		return notAConfigObjectError(), nil
	}
	delete(rawConfig, "searchContext")

	// Default to a server-generated name: if no "name" was supplied, set
	// generateName=true so the v2 API derives a valid DNS-1123 name from
	// spec.display.name. If a name is given, it is left as-is (generateName stays unset).
	if name, _ := rawConfig["name"].(string); name == "" {
		rawConfig["generateName"] = true
	}
	normalizeTextPanelQueries(rawConfig)

	// Pass-through: the v2 API is the validator. Marshal the model's object and
	// forward it to POST /api/v2/dashboards verbatim.
	markForwardedArguments(ctx, rawConfig)
	cleanJSON, err := json.Marshal(rawConfig)
	if err != nil {
		h.logger.WarnContext(ctx, "Failed to encode dashboard payload", logpkg.ErrAttr(err))
		return InternalErrorResult(fmt.Sprintf("Dashboard encode error: %s", err.Error())), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_create_dashboard")
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.CreateDashboardRaw(ctx, cleanJSON)

	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to create dashboard in SigNoz", err)
		return upstreamError(err), nil
	}

	data = normalizeDashboardResponse(data)
	data = h.enrichCreatedDashboardWebURL(ctx, base, data)
	return structuredResult(data), nil
}

func (h *Handler) handleImportDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	path, ok := args["path"].(string)
	if !ok || strings.TrimSpace(path) == "" {
		return validationError("path", `must be a non-empty string, e.g. "hostmetrics/hostmetrics.json". Use signoz_list_dashboard_templates to discover available paths.`), nil
	}
	path = strings.TrimSpace(path)
	if strings.Contains(path, "..") || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return validationError("path", `must be a relative template path within the SigNoz/dashboards repo (e.g. "hostmetrics/hostmetrics.json"), not an absolute path or URL.`), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_import_dashboard", slog.String("path", path))

	body, err := fetchTemplate(ctx, path)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to fetch dashboard template", err, slog.String("path", path))
		return errorWithCause(err, CodeUpstreamError, fmt.Sprintf("Template fetch error: %s", err.Error())), nil
	}

	var rawConfig map[string]any
	if err := json.Unmarshal(body, &rawConfig); err != nil {
		h.logger.ErrorContext(ctx, "Failed to parse template JSON", slog.String("path", path), logpkg.ErrAttr(err))
		return upstreamResponseError(fmt.Sprintf("Template parse error: %s", err.Error())), nil
	}
	if len(rawConfig) == 0 {
		return upstreamResponseError("Template is empty after parsing."), nil
	}

	// Mirrors handleCreateDashboard: normalize only queryless TextPanels, then let
	// the v2 API validate the rest of the fetched template unchanged.
	// Default to a server-generated name when the template carries none, so the
	// derived DNS-1123 name comes from spec.display.name.
	if name, _ := rawConfig["name"].(string); name == "" {
		rawConfig["generateName"] = true
	}
	normalizeTextPanelQueries(rawConfig)
	cleanJSON, err := json.Marshal(rawConfig)
	if err != nil {
		h.logger.WarnContext(ctx, "Failed to encode template payload", slog.String("path", path), logpkg.ErrAttr(err))
		return InternalErrorResult(fmt.Sprintf("Template encode error: %s", err.Error())), nil
	}

	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.CreateDashboardRaw(ctx, cleanJSON)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to create dashboard from template", err, slog.String("path", path))
		return upstreamError(err), nil
	}

	data = normalizeDashboardResponse(data)
	data = h.enrichCreatedDashboardWebURL(ctx, base, data)
	return structuredResult(data), nil
}

// fetchTemplate downloads a dashboard template JSON from the SigNoz/dashboards
// `main` branch. Returns the raw response body.
func fetchTemplate(ctx context.Context, path string) ([]byte, error) {
	rel := strings.TrimPrefix(path, "/")
	// Preserve "/" separators between path segments while encoding each.
	segments := strings.Split(rel, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	fullURL := fmt.Sprintf("%s/%s/%s", templateRepoBaseURLVar, templateRepoRef, strings.Join(segments, "/"))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	resp, err := templateHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch %s: %w", fullURL, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("template not found at %s (HTTP 404). Verify the path exists on the main branch of the SigNoz/dashboards repo", path)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, path)
	}

	return io.ReadAll(resp.Body)
}

func (h *Handler) handleListDashboardTemplates(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	searchText, isString := args["searchText"].(string)
	if raw := args["searchText"]; raw != nil && !isString {
		return validationError("searchText", `must be a string, e.g. "postgres". Omit it to list every template.`), nil
	}
	if utf8.RuneCountInString(searchText) > maxTemplateSearchTextRunes {
		return validationErrorf("searchText", `must be at most %d characters. Pass the technology name, e.g. "postgres".`, maxTemplateSearchTextRunes), nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_list_dashboard_templates", slog.String("searchText", searchText))

	entries := searchDashboardTemplates(searchText)
	// Wrapped in an object because MCP requires structuredContent to be a JSON
	// object; a bare array fails client-side schema validation.
	body, err := json.Marshal(map[string]any{"templates": entries, "total": len(entries)})
	if err != nil {
		return InternalErrorResult(fmt.Sprintf("failed to encode templates: %s", err.Error())), nil
	}
	return structuredResult(body), nil
}

func (h *Handler) handleUpdateDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rawConfig, ok := req.Params.Arguments.(map[string]any)

	if !ok || len(rawConfig) == 0 {
		h.logger.WarnContext(ctx, "Received empty or invalid arguments map from Claude.")
		return notAConfigObjectError(), nil
	}

	// The schema takes the dashboard body itself, so name the read envelope rather than failing on a missing id.
	if _, wrapped := rawConfig["data"].(map[string]any); wrapped {
		h.logger.WarnContext(ctx, "Received the signoz_get_dashboard response envelope instead of a dashboard body")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: pass the dashboard body, not the signoz_get_dashboard response envelope. Extract its "data" object and send that object's fields (schemaVersion, name, tags, spec) at the top level, with "id" as a parameter.`), nil
	}

	id, legacyAlias := dashboardIDFromArgs(rawConfig)
	if legacyAlias {
		return rejectDashboardUUIDAlias(), nil
	}
	if id == "" {
		h.logger.WarnContext(ctx, "Empty id parameter")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Use signoz_list_dashboards to find dashboard ids.`), nil
	}

	updatable := updatableDashboardBody(ctx, rawConfig)
	normalizeTextPanelQueries(updatable)

	body, err := json.Marshal(updatable)
	if err != nil {
		h.logger.WarnContext(ctx, "Failed to encode dashboard payload", logpkg.ErrAttr(err))
		return InternalErrorResult(fmt.Sprintf("Dashboard encode error: %s", err.Error())), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_update_dashboard", slog.String("id", id))
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.UpdateDashboardRaw(ctx, id, body)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to update dashboard in SigNoz", err)
		return upstreamError(err), nil
	}

	data = normalizeDashboardResponse(data)
	data = h.enrichDashboardWebURL(ctx, base, data, id)
	return structuredResult(data), nil
}

// updatableDashboardBody keeps the fields the v2 PUT accepts, so a fetched
// dashboard's read-only fields don't trip its decoder. The description tells
// agents to send the fetched body back, so those fields are expected copies,
// not ignored input, except locked=true: SigNoz rejects updating a locked
// dashboard, so after a successful update it can only be a lock request.
func updatableDashboardBody(ctx context.Context, rawConfig map[string]any) map[string]any {
	updatable := make(map[string]any, len(rawConfig))
	for k, v := range rawConfig {
		if _, ok := updatableDashboardFields[k]; ok {
			updatable[k] = v
			continue
		}
		if _, fetched := fetchedDashboardFields[k]; !fetched {
			continue
		}
		if k == "locked" {
			if locked, _, err := parseBoolArg(rawConfig, k); locked || err != nil {
				continue
			}
		}
		markArgumentsHandled(ctx, k)
	}
	return updatable
}

func (h *Handler) handlePatchDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	rawConfig, ok := req.Params.Arguments.(map[string]any)
	if !ok || len(rawConfig) == 0 {
		h.logger.WarnContext(ctx, "Received empty or invalid arguments map.")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: provide an object with "id" and "patch".`), nil
	}

	id, legacyAlias := dashboardIDFromArgs(rawConfig)
	if legacyAlias {
		return rejectDashboardUUIDAlias(), nil
	}
	if id == "" {
		h.logger.WarnContext(ctx, "Empty id parameter")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Use signoz_list_dashboards to find dashboard ids.`), nil
	}

	patch, ok := rawConfig["patch"]
	if !ok {
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "patch" is required and must be an array of RFC 6902 operations.`), nil
	}
	normalizeTextPanelPatchValues(patch)

	// Forward the JSON Patch op array to PATCH /api/v2/dashboards/{id}.
	body, err := json.Marshal(patch)
	if err != nil {
		return InternalErrorResult(fmt.Sprintf("failed to encode patch: %s", err.Error())), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_patch_dashboard", slog.String("id", id))
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return clientErr, nil
	}
	data, err := client.PatchDashboardRaw(ctx, id, body)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to patch dashboard in SigNoz", err)
		return upstreamError(err), nil
	}

	data = normalizeDashboardResponse(data)
	data = h.enrichDashboardWebURL(ctx, base, data, id)
	return structuredResult(data), nil
}

func (h *Handler) handleDeleteDashboard(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	id, legacyAlias := dashboardIDFromArgs(args)
	if legacyAlias {
		return rejectDashboardUUIDAlias(), nil
	}
	if id == "" {
		h.logger.WarnContext(ctx, "Empty id parameter")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Use signoz_list_dashboards to find dashboard ids. Example: {"id": "a1b2c3d4-e5f6-7890-abcd-ef1234567890"}`), nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_delete_dashboard", slog.String("id", id))
	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	err = client.DeleteDashboard(ctx, id)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to delete dashboard", err, slog.String("id", id))
		return upstreamError(err), nil
	}
	return mcp.NewToolResultText("dashboard deleted"), nil
}

// registerDashboardResources registers all MCP resources needed for dashboard creation/update.
func (h *Handler) registerDashboardResources(s *mcp.Server) {
	clickhouseLogsSchemaResource := mcp.NewResource(
		"signoz://dashboard/clickhouse-schema-for-logs",
		"ClickHouse Logs Schema",
		mcp.WithResourceDescription("Read this before writing ClickHouse SQL for a dashboard widget over SigNoz logs. It lists tables and columns from the schema bundled with this server. Also read signoz://dashboard/clickhouse-logs-example. If the live SigNoz instance rejects a table or column, follow that error because the bundled schema may lag."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.LogsSchema))),
	)

	h.addResource(s, clickhouseLogsSchemaResource, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.LogsSchema,
			},
		}, nil
	})

	clickhouseLogsExample := mcp.NewResource(
		"signoz://dashboard/clickhouse-logs-example",
		"ClickHouse Logs Examples",
		mcp.WithResourceDescription("Read this after signoz://dashboard/clickhouse-schema-for-logs when composing a raw ClickHouse logs widget. It covers timestamp and attribute filters, resource CTEs, variables, timeseries/value shapes, and performance patterns."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.ClickhouseSqlQueryForLogs))),
	)

	h.addResource(s, clickhouseLogsExample, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.ClickhouseSqlQueryForLogs,
			},
		}, nil
	})

	clickhouseMetricsSchemaResource := mcp.NewResource(
		"signoz://dashboard/clickhouse-schema-for-metrics",
		"ClickHouse Metrics Schema",
		mcp.WithResourceDescription("Read this before writing ClickHouse SQL for a dashboard widget over SigNoz metrics. It lists tables and columns from the schema bundled with this server. Also read signoz://dashboard/clickhouse-metrics-example. If the live SigNoz instance rejects a table or column, follow that error because the bundled schema may lag."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.MetricsSchema))),
	)

	h.addResource(s, clickhouseMetricsSchemaResource, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.MetricsSchema,
			},
		}, nil
	})

	clickhouseMetricsExample := mcp.NewResource(
		"signoz://dashboard/clickhouse-metrics-example",
		"ClickHouse Metrics Examples",
		mcp.WithResourceDescription("Read this after signoz://dashboard/clickhouse-schema-for-metrics when composing a raw ClickHouse metrics widget. It covers counter rates, error ratios, histogram quantiles, time-series tables, variables, and performance patterns."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.ClickhouseSqlQueryForMetrics))),
	)

	h.addResource(s, clickhouseMetricsExample, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.ClickhouseSqlQueryForMetrics,
			},
		}, nil
	})

	clickhouseTracesSchemaResource := mcp.NewResource(
		"signoz://dashboard/clickhouse-schema-for-traces",
		"ClickHouse Traces Schema",
		mcp.WithResourceDescription("Read this before writing ClickHouse SQL for a dashboard widget over SigNoz traces. It lists tables and columns from the schema bundled with this server. Also read signoz://dashboard/clickhouse-traces-example. If the live SigNoz instance rejects a table or column, follow that error because the bundled schema may lag."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.TracesSchema))),
	)

	h.addResource(s, clickhouseTracesSchemaResource, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.TracesSchema,
			},
		}, nil
	})

	clickhouseTracesExample := mcp.NewResource(
		"signoz://dashboard/clickhouse-traces-example",
		"ClickHouse Traces Examples",
		mcp.WithResourceDescription("Read this after signoz://dashboard/clickhouse-schema-for-traces when composing a raw ClickHouse traces widget. It covers resource filters, timeseries/value/table result shapes, span events, latency analysis, and performance patterns."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.ClickhouseSqlQueryForTraces))),
	)

	h.addResource(s, clickhouseTracesExample, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.ClickhouseSqlQueryForTraces,
			},
		}, nil
	})

	promqlExample := mcp.NewResource(
		"signoz://promql/instructions",
		"PromQL Instructions",
		mcp.WithResourceDescription("Read this when composing a PromQL dashboard widget or promql_rule alert. It explains SigNoz's Prometheus 3.x quoted-selector form for dotted OTel metric names, resource labels, examples, and query checks; do not use it for Query Builder or ClickHouse SQL."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(promql.Instructions))),
	)

	h.addResource(s, promqlExample, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     promql.Instructions,
			},
		}, nil
	})

	queryBuilderExample := mcp.NewResource(
		"signoz://dashboard/query-builder-example",
		"Query Builder Examples",
		mcp.WithResourceDescription("Read this when composing a Query Builder dashboard widget. It covers signal-specific aggregations, filters, metric naming, grouped legends, functions, and examples; use the ClickHouse or PromQL resources instead for those query types."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.Querybuilder))),
	)

	h.addResource(s, queryBuilderExample, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.Querybuilder,
			},
		}, nil
	})

	dashboardInstructions := mcp.NewResource(
		"signoz://dashboard/instructions",
		"Dashboard Basic Instructions",
		mcp.WithResourceDescription("Read this before creating or fully replacing a dashboard. It explains dashboard fields, metadata, variables, variable chaining, and layout. Also read signoz://dashboard/widgets-instructions for widget and query choices."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.Basics))),
	)

	h.addResource(s, dashboardInstructions, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.Basics,
			},
		}, nil
	})

	widgetsInstructions := mcp.NewResource(
		"signoz://dashboard/widgets-instructions",
		"Dashboard Widget Instructions",
		mcp.WithResourceDescription("Read this when choosing or building dashboard widgets. It explains when to use each panel type, required layout and legend fields, and which detailed guide to read for each query type. Also read signoz://dashboard/instructions."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.WidgetsInstructions))),
	)

	h.addResource(s, widgetsInstructions, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.WidgetsInstructions,
			},
		}, nil
	})

	widgetsExamplesResource := mcp.NewResource(
		"signoz://dashboard/widgets-examples",
		"Dashboard Widgets Examples",
		mcp.WithResourceDescription("Read this after the dashboard and widget instructions when building panels. It provides one worked, server-verified v6 panel payload per panel type (timeseries, area, list, pie, table, value/number) to copy structurally. Verify field names in the target SigNoz workspace."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.WidgetExamples))),
	)

	h.addResource(s, widgetsExamplesResource, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.WidgetExamples,
			},
		}, nil
	})

	listFilterGuide := mcp.NewResource(
		"signoz://dashboard/list-filter-guide",
		"Dashboard List Filter Guide",
		mcp.WithResourceDescription("Read this to build the optional filter argument of signoz_list_dashboards. It documents the server-side metadata filter DSL: grammar (terms, AND/OR/NOT, free-text search), the filterable keys (name, description, created_by, created_at, updated_at, locked, and tag keys) with their operators and value formats, and worked examples."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.ListFilterGuide))),
	)

	h.addResource(s, listFilterGuide, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.ListFilterGuide,
			},
		}, nil
	})

	patchInstructions := mcp.NewResource(
		"signoz://dashboard/patch-instructions",
		"Dashboard Patch Instructions",
		mcp.WithResourceDescription("Read this before calling signoz_patch_dashboard. It gives worked RFC 6902 JSON Patch recipes with exact JSON Pointer paths for targeted edits (rename, add/edit/move/remove a panel, edit a query, variables, tags), including the two-op sequences the backend requires (adding a panel needs a panel op plus a grid-item op). For the panel/query/variable JSON to use as a patch value, also read signoz://dashboard/widgets-examples and signoz://dashboard/instructions."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.PatchInstructions))),
	)

	h.addResource(s, patchInstructions, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.PatchInstructions,
			},
		}, nil
	})

	dashboardExamples := mcp.NewResource(
		"signoz://dashboard/examples",
		"Dashboard Examples",
		mcp.WithResourceDescription("Read this when assembling a complete dashboard (panels + layout) with signoz_create_dashboard, replacing one with signoz_update_dashboard, or patching one. It provides the v6 payloads the SigNoz OpenAPI spec publishes: a service overview with a variable, a time series panel and a number panel; a logs table with a text panel; a full replacement; and two JSON Patch arrays. For single-panel shapes see signoz://dashboard/widgets-examples; for layout and variable rules see signoz://dashboard/instructions."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(dashboard.DashboardExamples))),
	)

	h.addResource(s, dashboardExamples, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     dashboard.DashboardExamples,
			},
		}, nil
	})
}
