package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

const limitUnits = "size is bytes for logs and traces. count is data points for metrics. day and second are separate windows. Missing usage is unknown."

type ingestionLimitsOutput struct {
	KeyID  string                  `json:"keyId"`
	Limits []client.IngestionLimit `json:"limits"`
	Units  string                  `json:"units"`
}

type ingestionLimitOutput struct {
	Limit client.IngestionLimit `json:"limit"`
	Units string                `json:"units"`
}

func (h *Handler) RegisterIngestionLimitHandlers(s *mcp.Server) {
	search := mcp.WithString("searchContext", mcp.Description(searchContextParamDescription))
	key := mcp.WithString("keyId", mcp.Required(), mcp.Description("Public UUID from signoz_list_ingestion_keys or Settings > Ingestion. Never supply a key value."))
	id := mcp.WithString("id", mcp.Required(), mcp.Description("Limit UUID from signoz_list_ingestion_limits."))
	tags := mcp.WithArray("tags", mcp.WithStringItems(), mcp.Description("Tags for this limit. Use [] to clear them."))
	h.addTool(s, mcp.NewTool("signoz_list_ingestion_limits", "List ingestion limits",
		mcp.WithOutputSchema[ingestionLimitsOutput](),
		withReadOnlyToolAnnotations(), search, key,
		mcp.WithDescription("Check ingestion throttling for one key. List its per-signal limits, configured thresholds in config and reported usage in metric. "+limitUnits+" Requires a deployment with an ingestion gateway."),
	), h.handleListIngestionLimits)
	h.addTool(s, mcp.NewTool("signoz_get_ingestion_limit", "Get an ingestion limit",
		mcp.WithOutputSchema[ingestionLimitOutput](),
		withReadOnlyToolAnnotations(), search, id,
		mcp.WithDescription("Inspect one ingestion limit by ID from signoz_list_ingestion_limits. Compare config with the usage reported in metric for the same window. "+limitUnits),
	), h.handleGetIngestionLimit)
	h.addTool(s, mcp.NewTool("signoz_create_ingestion_limit", "Create an ingestion limit",
		mcp.WithOutputSchema[ingestionLimitOutput](),
		withDestructiveNonIdempotentToolAnnotations(), search, key, tags, ingestionLimitConfigField(false),
		mcp.WithString("signal", mcp.Required(), mcp.Enum("logs", "traces", "metrics"), mcp.Description("Signal to limit for this key.")),
		mcp.WithDescription("Set a new limit for one signal on an ingestion key and read it back. This can cause the gateway to drop telemetry. For a limit already in signoz_list_ingestion_limits, use signoz_update_ingestion_limit."),
	), h.handleCreateIngestionLimit)
	h.addTool(s, mcp.NewTool("signoz_update_ingestion_limit", "Update an ingestion limit",
		mcp.WithOutputSchema[ingestionLimitOutput](),
		withUpdateToolAnnotations(), search, id, tags, ingestionLimitConfigField(true),
		mcp.WithDescription("Change ingestion thresholds and read them back. Start from signoz_get_ingestion_limit. Preserve omitted windows and tags. A lower limit can drop telemetry. To remove both windows, use signoz_delete_ingestion_limit."),
	), h.handleUpdateIngestionLimit)
	h.addTool(s, mcp.NewTool("signoz_delete_ingestion_limit", "Delete an ingestion limit",
		mcp.WithOutputSchema[deletionResult](),
		withDeleteToolAnnotations(), search, id,
		mcp.WithDescription("Permanently remove a confirmed ingestion limit by ID from signoz_list_ingestion_limits and verify removal. The key stays active and ingestion costs may increase."),
	), h.handleDeleteIngestionLimit)
}

// The MCP argument decoder represents JSON numbers as float64. Reject a
// threshold that could have silently rounded to a different value.
const maxExactLimit = 1<<53 - 1

func ingestionLimitConfigField(update bool) mcp.ToolOption {
	description := `Set day, second or both. For logs or traces use size in bytes, for example {"day":{"size":1073741824}}. For metrics use count in data points, for example {"second":{"count":1000}}. Use non-negative integers.`
	amount := func(unit string) map[string]any {
		return map[string]any{"type": "integer", "minimum": 0, "maximum": maxExactLimit, "description": unit}
	}
	window := func(label string) map[string]any {
		schema := map[string]any{
			"type": "object", "minProperties": 1, "maxProperties": 1,
			"properties": map[string]any{
				"size":  amount("Maximum bytes of logs or traces in this window."),
				"count": amount("Maximum metric data points in this window."),
			},
		}
		if update {
			schema = map[string]any{"anyOf": []any{schema, map[string]any{"type": "null"}}}
			label += " Send null to remove this window."
		}
		schema["description"] = label
		return schema
	}
	return mcp.WithObject("config", mcp.Required(), mcp.Description(description),
		mcp.Properties(map[string]any{"day": window("Daily ingestion limit."), "second": window("Per-second ingestion limit.")}))
}

func (h *Handler) handleListIngestionLimits(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	key, failure := managementID(req.GetArguments(), "keyId")
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	limits, err := upstream.ListIngestionLimits(ctx, key)
	if err != nil {
		return gatewayError(err), nil
	}
	return managementResult(ingestionLimitsOutput{KeyID: key, Limits: limits, Units: limitUnits}), nil
}

func (h *Handler) handleGetIngestionLimit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, failure := managementID(req.GetArguments(), "id")
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	limit, err := upstream.GetIngestionLimit(ctx, id)
	if err != nil {
		return gatewayError(err), nil
	}
	return ingestionLimitResult(limit), nil
}

func ingestionLimitResult(limit client.IngestionLimit) *mcp.CallToolResult {
	return managementResult(ingestionLimitOutput{Limit: limit, Units: limitUnits})
}

func parseIngestionLimit(args map[string]any, signal string, current *apitypes.GatewaytypesLimitConfig) (apitypes.GatewaytypesLimitConfig, *mcp.CallToolResult) {
	var config apitypes.GatewaytypesLimitConfig
	if current != nil {
		config = *current
	}
	unit := "size"
	switch signal {
	case "metrics":
		unit = "count"
	case "traces", "logs":
	default:
		return config, validationError("signal", "choose logs, traces or metrics")
	}
	raw, ok := args["config"].(map[string]any)
	if !ok || len(raw) == 0 {
		return config, validationError("config", "set day, second or both")
	}
	for name, value := range raw {
		var slot **apitypes.GatewaytypesLimitValue
		switch name {
		case "day":
			slot = &config.Day
		case "second":
			slot = &config.Second
		default:
			return config, validationError("config", "use only day and second windows")
		}
		if value == nil && current != nil {
			*slot = nil
			continue
		}
		window, ok := value.(map[string]any)
		n, present, valid := looseInt(window[unit])
		_, isString := window[unit].(string)
		if !ok || len(window) != 1 || !valid || !present || isString || n < 0 || n > maxExactLimit {
			return config, validationError("config."+name, fmt.Sprintf("provide only %s as a non-negative integer up to %d for %s", unit, maxExactLimit, signal))
		}
		amount := int(n)
		// API-created windows can carry both units. Keep the other one.
		if *slot == nil {
			*slot = &apitypes.GatewaytypesLimitValue{}
		}
		if unit == "size" {
			(*slot).Size = &amount
		} else {
			(*slot).Count = &amount
		}
	}
	if config.Day == nil && config.Second == nil {
		return config, validationError("config", "keep at least one window or use signoz_delete_ingestion_limit to remove the limit")
	}
	return config, nil
}

const limitRecovery = "Check signoz_list_ingestion_limits for this key."

func (h *Handler) handleCreateIngestionLimit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "keyId", "signal", "config", "tags"); failure != nil {
		return failure, nil
	}
	key, failure := managementID(args, "keyId")
	if failure != nil {
		return failure, nil
	}
	signal, _ := args["signal"].(string)
	config, failure := parseIngestionLimit(args, signal, nil)
	if failure != nil {
		return failure, nil
	}
	tags, failure := managementTags(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	id, err := upstream.CreateIngestionLimit(ctx, client.CreateIngestionLimitInput{KeyId: key, Signal: &signal, Config: &config, Tags: tags})
	if errors.Is(err, client.ErrCreateUnconfirmed) {
		return errorWithCause(err, CodeUpstreamError, "Limit creation could not be confirmed. Do not repeat the write. "+limitRecovery), nil
	}
	if errors.Is(err, client.ErrWriteResponse) {
		return errorWithStructuredContent(CodeUpstreamError, "SigNoz accepted the new limit but its ID is unavailable. Do not repeat the write. "+limitRecovery, map[string]any{"mutationCommitted": true}), nil
	}
	if err != nil {
		return gatewayError(err), nil
	}
	return h.readBackLimit(ctx, upstream, id, key, signal, config), nil
}

func (h *Handler) handleUpdateIngestionLimit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "id", "config", "tags"); failure != nil {
		return failure, nil
	}
	id, failure := managementID(args, "id")
	if failure != nil {
		return failure, nil
	}
	tags, failure := managementTags(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	current, err := upstream.GetIngestionLimit(ctx, id)
	if err != nil {
		return gatewayError(err), nil
	}
	config, failure := parseIngestionLimit(args, *current.Signal, current.Config)
	if failure != nil {
		return failure, nil
	}
	if tags == nil {
		tags = current.Tags
	}
	if err := upstream.UpdateIngestionLimit(ctx, id, client.UpdateIngestionLimitInput{Config: config, Tags: tags}); err != nil {
		return gatewayError(err), nil
	}
	return h.readBackLimit(ctx, upstream, id, *current.KeyId, *current.Signal, config), nil
}

func (h *Handler) readBackLimit(ctx context.Context, upstream client.Client, id, key, signal string, config apitypes.GatewaytypesLimitConfig) *mcp.CallToolResult {
	limit, err := upstream.GetIngestionLimit(ctx, id)
	if err != nil {
		return managementReadbackError(gatewayError(err), id, limitRecovery)
	}
	if *limit.KeyId != key || *limit.Signal != signal || !reflect.DeepEqual(*limit.Config, config) {
		h.logger.WarnContext(ctx, "Ingestion limit readback has a different key, signal or configuration")
		return managementReadbackError(upstreamResponseError("SigNoz returned a different key, signal or configuration."), id, limitRecovery)
	}
	return ingestionLimitResult(limit)
}

func (h *Handler) handleDeleteIngestionLimit(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "id"); failure != nil {
		return failure, nil
	}
	id, failure := managementID(args, "id")
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	if err := upstream.DeleteIngestionLimit(ctx, id); err != nil {
		return gatewayError(err), nil
	}
	_, err = upstream.GetIngestionLimit(ctx, id)
	var status *client.HTTPStatusError
	if errors.As(err, &status) && status.StatusCode == http.StatusNotFound {
		return managementResult(deletionResult{ID: id, Deleted: true}), nil
	}
	if err == nil {
		err = errors.New("the ingestion limit still exists")
	}
	return managementReadbackError(gatewayError(err), id, limitRecovery), nil
}
