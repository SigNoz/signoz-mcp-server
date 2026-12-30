package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/paginate"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
	"github.com/SigNoz/signoz-mcp-server/pkg/views"
)

func (h *Handler) RegisterViewHandlers(s *mcp.Server) {
	h.logger.Debug("Registering view handlers")

	listTool := mcp.NewTool("signoz_list_views", "List saved views",
		mcp.WithOutputSchema[paginate.Response](),
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user wants to discover saved views or find a view UUID for the Logs, Traces, Metrics, Audit, or Cost Meter explorer pages. A view stores one query spec; it is not a multi-widget dashboard. Apply name filters before pagination, and follow pagination.nextOffset while pagination.hasMore is true before concluding a view is absent. Use signoz_get_view for one full definition."),
		mcp.WithString("source", mcp.Description(`Explorer whose views to list, for example "traces", "logs", "metrics", "audit", or "meter" (Cost Meter). SigNoz validates the value. Omit to list views from every Explorer.`)),
		mcp.WithString("name", mcp.Description("Partial, server-side match on the saved-view name. Omit to include every name.")),
		mcp.WithString("limit", mcp.DefaultString("50"), intOrStringType(), mcp.Description("Maximum number of views to return per page. Default: 50, max: 1000 (higher values are clamped).")),
		mcp.WithString("offset", mcp.DefaultString("0"), intOrStringType(), mcp.Description("Number of results to skip before returning results. Use 'pagination.nextOffset' from the previous page. Default: 0.")),
	)
	h.addTool(s, listTool, h.handleListViews)

	getTool := mcp.NewTool("signoz_get_view", "Get a saved view",
		viewOutput(),
		withReadOnlyToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user wants the complete definition of one known saved view. Use signoz_list_views first when its UUID is unknown. The returned data object is the required base for signoz_update_view because updates fully replace a view. Do not use this for multi-widget dashboards; use signoz_get_dashboard."),
		// Requiring id in the schema would reject clients that still send viewId.
		mcp.WithString("id", mcp.Description("Saved view UUID. Use signoz_list_views to discover IDs. Required.")),
	)
	h.addTool(s, getTool, h.handleGetView)

	createTool := mcp.NewTool("signoz_create_view", "Create a saved view",
		withCreateToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants to save one reusable query spec for Logs, Traces, Metrics, Audit, or Cost Meter; use signoz_create_dashboard for a multi-widget dashboard. Match each builder_query signal to the view source. For audit use signal logs and builder source audit. For Cost Meter use signal metrics and builder source meter. SigNoz accepts mismatches. signoz://view/instructions and signoz://view/examples have the spec fields and complete payloads. Do not send server-populated IDs or timestamps.",
		),
		mcp.WithInputSchema[types.CreateViewInput](),
	)
	h.addTool(s, createTool, h.handleCreateView)

	updateTool := mcp.NewTool("signoz_update_view", "Replace a saved view",
		withUpdateToolAnnotations(),
		mcp.WithDescription(
			"Use this when the user wants to change an existing saved view. This is a full replacement: call signoz_get_view first, modify its data object, preserve every unrequested field, and pass that full object as view. Upstream keeps name immutable on update; the display name lives in spec.displayName. Read signoz://view/instructions and signoz://view/examples when changing source or spec. Match each builder_query signal to the view source. For audit use signal logs and builder source audit. For Cost Meter use signal metrics and builder source meter. SigNoz accepts mismatches. Keep the UUID only in id; omit server-populated IDs and timestamps from view.",
		),
		mcp.WithInputSchema[types.UpdateViewInput](),
	)
	h.addTool(s, updateTool, h.handleUpdateView)

	deleteTool := mcp.NewTool("signoz_delete_view", "Delete a saved view",
		withDeleteToolAnnotations(),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithDescription("Use this when the user has confirmed they want to permanently delete one saved view. The deletion is irreversible. Use signoz_list_views to discover the UUID when needed; do not use this for dashboards; delete those with signoz_delete_dashboard."),
		mcp.WithString("id", mcp.Description("UUID of the saved view to delete. Required; use signoz_list_views to discover it.")),
	)
	h.addTool(s, deleteTool, h.handleDeleteView)

	viewInstructions := mcp.NewResource(
		"signoz://view/instructions",
		"Saved View Instructions",
		mcp.WithResourceDescription("Read this before creating or updating a saved view. It explains view fields, source, the typed spec (schemaVersion v2), audit and Cost Meter views, and how to read a view before replacing it. It does not describe dashboards."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(views.Instructions))),
	)
	h.addResource(s, viewInstructions, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     views.Instructions,
			},
		}, nil
	})

	viewExamples := mcp.NewResource(
		"signoz://view/examples",
		"Saved View Examples",
		mcp.WithResourceDescription("Read this after signoz://view/instructions when composing a saved view. It provides complete typed spec payloads for traces, logs, metrics, audit, and Cost Meter sources."),
		mcp.WithMIMEType("text/markdown"),
		mcp.WithResourceSize(int64(len(views.Examples))),
	)
	h.addResource(s, viewExamples, func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      req.Params.URI,
				MIMEType: "text/markdown",
				Text:     views.Examples,
			},
		}, nil
	})
}

// SigNoz may reject these read-only fields on write.
var serverPopulatedViewFields = []string{
	"id", "createdAt", "createdBy", "updatedAt", "updatedBy",
}

func stripNonBodyFields(m map[string]any) {
	delete(m, "searchContext")
	delete(m, "viewId")
	for _, k := range serverPopulatedViewFields {
		delete(m, k)
	}
}

func marshalViewBody(ctx context.Context, args map[string]any) ([]byte, error) {
	stripNonBodyFields(args)
	markForwardedArguments(ctx, args)
	return json.Marshal(args)
}

// Callers sometimes pass the entire signoz_get_view response back on write.
// A view can have its own data field, so check for name and source before unwrapping.
func unwrapViewEnvelope(args map[string]any) bool {
	data, ok := args["data"].(map[string]any)
	if !ok {
		return false
	}
	if _, hasName := args["name"]; hasName {
		return false
	}
	if _, hasSource := args["source"]; hasSource {
		return false
	}
	preserved := map[string]any{}
	if v, ok := args["searchContext"]; ok {
		preserved["searchContext"] = v
	}
	if v, ok := args["viewId"]; ok {
		preserved["viewId"] = v
	}
	for k := range args {
		delete(args, k)
	}
	for k, v := range data {
		args[k] = v
	}
	for k, v := range preserved {
		args[k] = v
	}
	return true
}

func (h *Handler) handleListViews(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	source, _ := args["source"].(string)
	name, _ := args["name"].(string)
	limit, offset, limitClamped, errResult := pageArgs(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}

	h.logger.DebugContext(ctx, "Tool called: signoz_list_views",
		slog.String("source", source),
		slog.String("name", name),
	)

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	result, err := client.ListViews(ctx, source, name)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to list views", err)
		return upstreamError(err), nil
	}

	var parsed map[string]any
	if err := json.Unmarshal(result, &parsed); err != nil {
		h.logger.ErrorContext(ctx, "Failed to parse views response", logpkg.ErrAttr(err))
		return upstreamResponseError("failed to parse response: " + err.Error()), nil
	}
	// An empty list can arrive with data missing, null, or an empty object or scalar.
	var data []any
	if raw, present := parsed["data"]; present && raw != nil {
		if arr, ok := raw.([]any); ok {
			data = arr
		} else {
			h.logger.DebugContext(ctx, "views response data was not an array; treating as empty",
				slog.String("data", logpkg.TruncAny(raw)))
		}
	}
	total := len(data)
	pagedData := paginate.Array(data, offset, limit)
	resultJSON, err := paginate.Wrap(pagedData, total, offset, limit)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to wrap views with pagination", logpkg.ErrAttr(err))
		return InternalErrorResult("failed to marshal response: " + err.Error()), nil
	}
	return listResult(ctx, h.logger, resultJSON, limitClamped), nil
}

func (h *Handler) handleGetView(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	viewID := readResourceID(ctx, args, "viewId")
	if viewID == "" {
		h.logger.WarnContext(ctx, "get_view missing id")
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Provide a valid saved view UUID. Use signoz_list_views to see available views.`), nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_get_view", slog.String("id", viewID))

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	data, err := client.GetView(ctx, viewID)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to get view", err, slog.String("viewId", viewID))
		return upstreamError(err), nil
	}
	return structuredResult(data), nil
}

func (h *Handler) handleCreateView(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok || len(args) == 0 {
		return notAConfigObjectError(), nil
	}
	if unwrapViewEnvelope(args) {
		markArgumentsHandled(ctx, "status", "data")
	}

	// SigNoz validates the view body on both create and update.
	name, _ := args["name"].(string)
	source, _ := args["source"].(string)
	args["schemaVersion"] = "v2"
	body, err := marshalViewBody(ctx, args)
	if err != nil {
		h.logger.ErrorContext(ctx, "Failed to marshal view body", logpkg.ErrAttr(err))
		return InternalErrorResult("failed to build request body: " + err.Error()), nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_create_view", slog.String("name", name), slog.String("source", source))

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	data, err := client.CreateView(ctx, body)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to create view", err)
		return upstreamError(err), nil
	}
	return mcp.NewToolResultText(string(data)), nil
}

func (h *Handler) handleUpdateView(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok || len(args) == 0 {
		return notAConfigObjectError(), nil
	}

	viewID := readResourceID(ctx, args, "viewId")
	if viewID == "" {
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Use signoz_list_views to find the UUID.`), nil
	}

	view, ok := args["view"].(map[string]any)
	if !ok {
		for _, legacy := range []string{"source", "spec", "name", "schemaVersion", "generateName"} {
			if _, present := args[legacy]; present {
				return errorWithCode(CodeValidationFailed, fmt.Sprintf(`Parameter validation failed: %q is no longer accepted at the top level; pass the saved view under "view", for example {"id": "<uuid>", "view": {"source": "logs", "spec": {...}}}. Call signoz_get_view first and use the "data" object it returns.`, legacy)), nil
			}
		}
		view = map[string]any{}
	}
	unwrapViewEnvelope(view)
	if len(view) == 0 {
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "view" is required. Pass the SavedView body under "view". Call signoz_get_view first and use the "data" field it returns.`), nil
	}

	source, _ := view["source"].(string)
	view["schemaVersion"] = "v2"

	// SigNoz rejects the immutable name on update. The editable label is spec.displayName.
	delete(view, "name")

	stripNonBodyFields(view)
	body, err := json.Marshal(view)
	if err != nil {
		return InternalErrorResult("failed to build request body: " + err.Error()), nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_update_view", slog.String("viewId", viewID), slog.String("source", source))

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	data, err := client.UpdateView(ctx, viewID, body)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to update view", err, slog.String("viewId", viewID))
		return upstreamError(err), nil
	}
	// A successful v2 update can return 204 No Content.
	if len(data) == 0 {
		data = json.RawMessage(`{"status":"success","data":null}`)
	}
	return mcp.NewToolResultText(string(data)), nil
}

func (h *Handler) handleDeleteView(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, ok := req.Params.Arguments.(map[string]any)
	if !ok {
		return notAJSONObjectError(), nil
	}
	viewID := readResourceID(ctx, args, "viewId")
	if viewID == "" {
		return errorWithCode(CodeValidationFailed, `Parameter validation failed: "id" is required. Use signoz_list_views to find the UUID.`), nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_delete_view", slog.String("id", viewID))

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	data, err := client.DeleteView(ctx, viewID)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to delete view", err, slog.String("viewId", viewID))
		return upstreamError(err), nil
	}
	// A successful v2 delete can return 204 No Content.
	if len(data) == 0 {
		data = json.RawMessage(`{"status":"success"}`)
	}
	return mcp.NewToolResultText(string(data)), nil
}
