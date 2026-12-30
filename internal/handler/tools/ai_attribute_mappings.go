package tools

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/jsonschema-go/jsonschema"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

type aiAttributeMappingsOutput struct {
	Data         []map[string]json.RawMessage `json:"data" jsonschema:"Mapping groups with their conditions and the mapper rules SigNoz returned."`
	Incomplete   bool                         `json:"incomplete"`
	FailedGroups []aiMappingGroupFailure      `json:"failedGroups,omitempty"`
	NextAction   string                       `json:"nextAction,omitempty"`
}

type aiMappingGroupFailure struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
	Code    string `json:"code"`
	Status  int    `json:"status,omitempty"`
	Message string `json:"message"`
}

type mappingGroupSummary struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Enabled   bool            `json:"enabled"`
	Condition json.RawMessage `json:"condition"`
}

type aiAttributeMappingTestOutput struct {
	GroupSource   string            `json:"groupSource"`
	TestedGroups  []string          `json:"testedGroups"`
	Spans         []json.RawMessage `json:"spans" jsonschema:"Sample spans after applying the tested groups, in input order."`
	CollectorLogs json.RawMessage   `json:"collectorLogs" jsonschema:"Diagnostics from the mapping simulation."`
}

const (
	aiMappingGroupSourceSaved    = "saved"
	aiMappingGroupSourceProvided = "provided"
)

func (h *Handler) RegisterAIAttributeMappingHandlers(s *mcp.Server) {
	h.logger.Debug("Registering AI attribute mapping handlers")

	listTool := mcp.NewTool("signoz_list_ai_attribute_mappings", "List AI attribute mappings",
		mcp.WithOutputSchema[aiAttributeMappingsOutput](),
		withReadOnlyToolAnnotations(),
		mcp.WithDescription("Use this when the user asks why AI spans show no model, tokens, or cost, or which vendor attributes SigNoz maps to gen_ai.* keys. At ingest, a mapping group runs on spans whose attribute keys contain one of its condition substrings, and each mapper fills one gen_ai.* key from the first source key present, by priority. Mappings apply only to spans ingested afterwards and are changed on the Attribute Mapping tab of AI Observability in SigNoz. To see how a sample span maps, use signoz_test_ai_attribute_mapping; for spans with a model but no cost, use signoz_get_ai_pricing. If incomplete is true, failedGroups names the groups whose mappers could not be read."),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
	)
	h.addTool(s, listTool, h.handleListAIAttributeMappings)

	testTool := mcp.NewTool("signoz_test_ai_attribute_mapping", "Test an AI attribute mapping",
		mcp.WithOutputSchema[aiAttributeMappingTestOutput](),
		withReadOnlyToolAnnotations(),
		mcp.WithDescription("Use this when the user wants to know whether SigNoz will treat a framework's spans as model, tool, or agent calls, or wants to try a mapping before adding it. It runs sample spans through the mapping groups (the saved ones by default) and returns each span as SigNoz would store it; nothing is saved. A span that gains gen_ai.request.model counts as a model call. To read the saved mappings, use signoz_list_ai_attribute_mappings."),
		mcp.WithInputSchema[types.TestAIAttributeMappingInput](describeMappingTest),
	)
	h.addTool(s, testTool, h.handleTestAIAttributeMapping)

}

func describeMappingTest(s *jsonschema.Schema) {
	span := s.Properties["spans"].Items.Properties
	span["attributes"].Description = "Keys and values on the sample span, for example {\"llm.model_name\":\"gpt-4o\"}."
	span["resource"].Description = "Resource attributes shared by spans from the same source, for example {\"service.name\":\"chat-api\"}."

	group := s.Properties["groups"].Items.Properties
	group["name"].Description = "Group name. Use the exact saved name to test its existing mappers."
	group["enabled"].Description = "Set to true to run this group on matching spans."
	group["mappers"].Description = "Rules to test. Omit to use the saved rules for this group or send [] to run none."
	condition := group["condition"]
	condition.Description = "Run the group when any span or resource attribute key contains an enabled substring."
	condition.Properties["attributes"].Description = "Substrings to match against span attribute keys. Use [] to check only resource keys."
	condition.Properties["resource"].Description = "Substrings to match against resource keys. Use [] to check only span attribute keys."
	const origin = "Keep the saved origin (system or user) when testing an existing entry. Omit for a new entry."
	for _, field := range []string{"attributes", "resource"} {
		key := condition.Properties[field].Items.Properties
		key["enabled"].Description = "Set to true to include this substring in the match."
		key["value"].Description = "Literal substring of a key, for example llm. Wildcards have no special meaning."
		key["origin"].Description = origin
	}

	mapper := group["mappers"].Items.Properties
	mapper["enabled"].Description = "Set to true to test this rule."
	mapper["name"].Description = "Destination key, for example gen_ai.request.model."
	mapper["fieldContext"].Description = "Where to write the destination key. Use attribute for the span or resource for its resource."
	mapper["config"].Description = "How to choose the value to write to the destination key."
	sources := mapper["config"].Properties["sources"]
	sources.Description = "Try enabled sources in priority order and use the first key present."
	source := sources.Items.Properties
	source["key"].Description = "Exact source key to read, for example llm.model_name."
	source["context"].Description = "Where to read the source key. Use attribute for the span or resource for its resource."
	source["enabled"].Description = "Set to true to try this source."
	source["operation"].Description = "Use copy to keep the source key or move to remove it after writing the destination."
	source["origin"].Description = origin
	source["priority"].Description = "Higher numbers take precedence. Give each source a distinct priority."
}

func (h *Handler) handleListAIAttributeMappings(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	h.logger.DebugContext(ctx, "Tool called: signoz_list_ai_attribute_mappings")

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}

	groups, errResult := h.listMappingGroups(ctx, client)
	if errResult != nil {
		return errResult, nil
	}

	out := aiAttributeMappingsOutput{Data: make([]map[string]json.RawMessage, 0, len(groups))}
	var firstErr error
	for _, raw := range groups {
		group, summary, ok := h.decodeMappingGroup(ctx, raw)
		if !ok {
			out.FailedGroups = append(out.FailedGroups, aiMappingGroupFailure{Code: CodeUpstreamError, Message: "SigNoz returned a mapping group without an id"})
			continue
		}
		body, err := client.ListAIAttributeMappers(ctx, summary.ID)
		if err != nil {
			// A partial result would hide an authentication, permission, or cancellation failure.
			if isGlobalUpstreamFailure(ctx, err) {
				h.logUpstreamFailure(ctx, "Failed to list AI attribute mappers", err, slog.String("groupId", summary.ID))
				return upstreamError(err), nil
			}
			h.logger.WarnContext(ctx, "Failed to list mappers for one AI attribute mapping group", slog.String("groupId", summary.ID), logpkg.ErrAttr(err))
			if firstErr == nil {
				firstErr = err
			}
			out.FailedGroups = append(out.FailedGroups, groupFailure(summary, err))
			group["mappers"] = json.RawMessage("null")
			out.Data = append(out.Data, group)
			continue
		}
		mappers, ok := h.decodeMappers(ctx, summary.ID, body)
		if !ok {
			out.FailedGroups = append(out.FailedGroups, aiMappingGroupFailure{GroupID: summary.ID, Name: summary.Name, Code: CodeUpstreamError, Message: "SigNoz returned this group's mappers in an unreadable shape"})
			mappers = json.RawMessage("null")
		}
		group["mappers"] = mappers
		out.Data = append(out.Data, group)
	}

	if len(groups) > 0 && len(out.FailedGroups) == len(groups) && firstErr != nil {
		return upstreamError(firstErr), nil
	}
	if len(out.FailedGroups) > 0 {
		out.Incomplete = true
		out.NextAction = "Retry signoz_list_ai_attribute_mappings; groups in failedGroups have mappers set to null in this result."
	}

	payload, err := json.Marshal(out)
	if err != nil {
		return InternalErrorResult("failed to marshal response: " + err.Error()), nil
	}
	return structuredResult(payload), nil
}

func (h *Handler) handleTestAIAttributeMapping(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, errResult := requireArgsMap(req.Params.Arguments)
	if errResult != nil {
		return errResult, nil
	}
	h.logger.DebugContext(ctx, "Tool called: signoz_test_ai_attribute_mapping")

	client, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}

	source := aiMappingGroupSourceProvided
	groups, provided := args["groups"]
	var tested []string
	if !provided || groups == nil {
		// Omitting mappers lets SigNoz load the saved set by group name alone.
		source = aiMappingGroupSourceSaved
		saved, errResult := h.listMappingGroups(ctx, client)
		if errResult != nil {
			return errResult, nil
		}
		headers := make([]map[string]any, 0, len(saved))
		for _, raw := range saved {
			var summary mappingGroupSummary
			if err := json.Unmarshal(raw, &summary); err != nil || summary.Name == "" {
				h.logger.WarnContext(ctx, "Span mapper group without a usable name; upstream contract may have changed", slog.String("group", logpkg.TruncBody(raw)))
				continue
			}
			headers = append(headers, map[string]any{"name": summary.Name, "condition": summary.Condition, "enabled": summary.Enabled})
			if summary.Enabled {
				tested = append(tested, summary.Name)
			}
		}
		groups = headers
	} else {
		tested = enabledGroupNames(groups)
	}

	// Forward the client's spans and groups verbatim, so large integers reach SigNoz unrounded.
	var raw struct {
		Spans  json.RawMessage `json:"spans"`
		Groups json.RawMessage `json:"groups"`
	}
	_ = json.Unmarshal(mcp.RawToolArguments(ctx), &raw)
	spans := args["spans"]
	if len(raw.Spans) > 0 {
		spans = raw.Spans
	}
	if source == aiMappingGroupSourceProvided && len(raw.Groups) > 0 {
		groups = raw.Groups
	}
	sent, _ := args["spans"].([]any)
	body, err := json.Marshal(map[string]any{"spans": spans, "groups": groups})
	if err != nil {
		return validationErrorf("spans", "must be JSON-serializable: %v", err), nil
	}
	respBody, err := client.TestAIAttributeMappings(ctx, body)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to test AI attribute mappings", err)
		return upstreamError(err), nil
	}

	var resp struct {
		Data *struct {
			Spans         []json.RawMessage `json:"spans"`
			CollectorLogs json.RawMessage   `json:"collectorLogs"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil || resp.Data == nil || resp.Data.Spans == nil || len(resp.Data.Spans) != len(sent) {
		h.logger.WarnContext(ctx, "Unexpected response shape from the span mapper test endpoint; upstream contract may have changed",
			slog.String("response", logpkg.TruncBody(respBody)))
		return upstreamResponseError("SigNoz did not return one mapped span per sample span; retry, and report it if it persists"), nil
	}

	out := aiAttributeMappingTestOutput{
		GroupSource:   source,
		TestedGroups:  nonNilStrings(tested),
		Spans:         resp.Data.Spans,
		CollectorLogs: rawOrNull(resp.Data.CollectorLogs),
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return InternalErrorResult("failed to marshal response: " + err.Error()), nil
	}
	return structuredResult(payload), nil
}

func (h *Handler) listMappingGroups(ctx context.Context, client signozclient.Client) ([]json.RawMessage, *mcp.CallToolResult) {
	body, err := client.ListAIAttributeMappingGroups(ctx)
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to list AI attribute mapping groups", err)
		return nil, upstreamError(err)
	}
	var resp struct {
		Data *struct {
			Items []json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		h.logger.ErrorContext(ctx, "Failed to parse AI attribute mapping groups response", logpkg.ErrAttr(err), slog.String("response", logpkg.TruncBody(body)))
		return nil, upstreamResponseError("failed to parse AI attribute mapping groups response: " + err.Error())
	}
	if resp.Data == nil || resp.Data.Items == nil {
		h.logger.WarnContext(ctx, "Unexpected response shape from the span mapper groups endpoint; upstream contract may have changed",
			slog.String("response", logpkg.TruncBody(body)))
		return nil, upstreamResponseError("SigNoz returned AI attribute mapping groups without data.items; retry, and report it if it persists")
	}
	return resp.Data.Items, nil
}

// Return the original group alongside the summary so adding mappers preserves unknown fields.
func (h *Handler) decodeMappingGroup(ctx context.Context, raw json.RawMessage) (map[string]json.RawMessage, mappingGroupSummary, bool) {
	var group map[string]json.RawMessage
	var summary mappingGroupSummary
	if err := json.Unmarshal(raw, &group); err != nil {
		h.logger.WarnContext(ctx, "Unexpected span mapper group shape; upstream contract may have changed", logpkg.ErrAttr(err))
		return nil, summary, false
	}
	if err := json.Unmarshal(raw, &summary); err != nil || summary.ID == "" {
		h.logger.WarnContext(ctx, "Span mapper group without a usable id; upstream contract may have changed", slog.String("group", logpkg.TruncBody(raw)))
		return nil, summary, false
	}
	return group, summary, true
}

func (h *Handler) decodeMappers(ctx context.Context, groupID string, body json.RawMessage) (json.RawMessage, bool) {
	var resp struct {
		Data *struct {
			Items json.RawMessage `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Data == nil || len(resp.Data.Items) == 0 {
		h.logger.WarnContext(ctx, "Unexpected response shape from the span mappers endpoint; upstream contract may have changed",
			slog.String("groupId", groupID), slog.String("response", logpkg.TruncBody(body)))
		return nil, false
	}
	return resp.Data.Items, true
}

func isGlobalUpstreamFailure(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	var statusErr *signozclient.HTTPStatusError
	if errors.As(err, &statusErr) {
		return statusErr.StatusCode == http.StatusUnauthorized || statusErr.StatusCode == http.StatusForbidden
	}
	return false
}

func groupFailure(summary mappingGroupSummary, err error) aiMappingGroupFailure {
	failure := aiMappingGroupFailure{GroupID: summary.ID, Name: summary.Name, Code: CodeUpstreamError, Message: boundedErrorDetail(err.Error())}
	var statusErr *signozclient.HTTPStatusError
	if errors.As(err, &statusErr) {
		failure.Status = statusErr.StatusCode
		failure.Code = upstreamCodeForStatus(statusErr.StatusCode, signozclient.ParseUpstreamErrorBody(statusErr.Body).Type)
	}
	return failure
}

func enabledGroupNames(groups any) []string {
	list, _ := groups.([]any)
	names := make([]string, 0, len(list))
	for _, item := range list {
		group, _ := item.(map[string]any)
		name, _ := group["name"].(string)
		if enabled, _ := group["enabled"].(bool); enabled && name != "" {
			names = append(names, name)
		}
	}
	return names
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func rawOrNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}
