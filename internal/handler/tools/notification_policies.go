package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

type notificationPoliciesOutput struct {
	Policies []client.NotificationPolicy `json:"policies"`
}

func (h *Handler) RegisterNotificationPolicyHandlers(server *mcp.Server) {
	search := mcp.WithString("searchContext", mcp.Description(searchContextParamDescription))
	id := mcp.WithString("id", mcp.Required(), mcp.Description("Policy UUID from signoz_list_notification_policies."))
	h.addTool(server, mcp.NewTool("signoz_list_notification_policies", "List notification policies",
		mcp.WithOutputSchema[notificationPoliciesOutput](),
		withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("List all alert notification policies in SigNoz order, including IDs, label expressions and channel display names. Alerts using policy routing go to every matching policy. Use signoz_get_alert for a rule's direct channels and signoz_list_notification_channels for the available destinations. These settings cannot prove delivery."),
	), h.handleListNotificationPolicies)
	h.addTool(server, mcp.NewTool("signoz_get_notification_policy", "Get a notification policy",
		mcp.WithOutputSchema[client.NotificationPolicy](),
		withReadOnlyToolAnnotations(), search, id,
		mcp.WithDescription("Read one notification policy by ID from signoz_list_notification_policies. Use its name, expression, channels, description and tags to prepare a change. Use signoz_get_alert for routing set on a rule."),
	), h.handleGetNotificationPolicy)
	h.addTool(server, mcp.NewTool("signoz_create_notification_policy", "Create a notification policy",
		mcp.WithOutputSchema[client.NotificationPolicy](),
		withCreateToolAnnotations(), search, notificationPolicyFields(),
		mcp.WithDescription("Create an alert notification policy and read it back. Choose exact display names from signoz_list_notification_channels. Every matching policy routes alerts that use policies, so a true expression sends all such alerts to its channels. Use signoz_update_notification_policy to change an existing policy."),
	), h.handleCreateNotificationPolicy)
	h.addTool(server, mcp.NewTool("signoz_update_notification_policy", "Update a notification policy",
		mcp.WithOutputSchema[client.NotificationPolicy](),
		withUpdateToolAnnotations(), search, id, notificationPolicyFields(),
		mcp.WithDescription("Change one existing notification policy and read it back. Start from signoz_get_notification_policy, keep the expression and channel order unless asked to change them, and send the full name, expression and channels. Omitted description and tags stay unchanged. Use exact display names from signoz_list_notification_channels."),
	), h.handleUpdateNotificationPolicy)
	h.addTool(server, mcp.NewTool("signoz_delete_notification_policy", "Delete a notification policy",
		mcp.WithOutputSchema[deletionResult](),
		withDeleteToolAnnotations(), search, id,
		mcp.WithDescription("Permanently delete a notification policy after the user confirms the exact policy from signoz_list_notification_policies. Verify removal. Alerts may lose their only matching route. The channels remain in place."),
	), h.handleDeleteNotificationPolicy)
}

func notificationPolicyFields() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithString("name", mcp.Required(), mcp.Description("Policy name."))(t)
		mcp.WithString("expression", mcp.Required(), mcp.Description(`SigNoz label expression, for example service.name == "checkout" && severity == "critical".`))(t)
		mcp.WithArray("channels", mcp.Required(), mcp.WithStringItems(), mcp.Description("One or more channel display names, in order."))(t)
		mcp.WithString("description", mcp.Description("Policy description. Send an empty string to clear it."))(t)
		mcp.WithArray("tags", mcp.WithStringItems(), mcp.Description("Policy tags in order. Send [] to clear them."))(t)
	}
}

func (h *Handler) handleListNotificationPolicies(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	policies, err := upstream.ListNotificationPolicies(ctx)
	if err != nil {
		return upstreamError(err), nil
	}
	return structuredResult(encodeJSON(notificationPoliciesOutput{Policies: policies})), nil
}

func (h *Handler) handleGetNotificationPolicy(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args notificationIDArgs
	if err := decodeNotificationArgs(req.Params.Arguments, &args); err != nil {
		return notificationValidationError(err), nil
	}
	_, policy, failure := h.currentPolicy(ctx, args.ID)
	if failure != nil {
		return failure, nil
	}
	return structuredResult(encodeJSON(policy)), nil
}

func (h *Handler) currentPolicy(ctx context.Context, id string) (client.Client, client.NotificationPolicy, *mcp.CallToolResult) {
	policyID, err := uuid.Parse(id)
	if err != nil {
		return nil, client.NotificationPolicy{}, validationError("id", "use a policy UUID from signoz_list_notification_policies")
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return nil, client.NotificationPolicy{}, clientError(err)
	}
	policy, err := upstream.GetNotificationPolicy(ctx, policyID.String())
	if err != nil {
		return nil, client.NotificationPolicy{}, upstreamError(err)
	}
	return upstream, policy, nil
}

type policyWriteArgs struct {
	client.NotificationPolicyInput
	ID            string          `json:"id"`
	SearchContext json.RawMessage `json:"searchContext"`
}

func parsePolicyWrite(req mcp.CallToolRequest, update bool) (policyWriteArgs, *mcp.CallToolResult) {
	var args policyWriteArgs
	if err := decodeNotificationArgs(req.Params.Arguments, &args); err != nil {
		return args, notificationValidationError(err)
	}
	if !update && args.ID != "" {
		return args, validationError("id", "use signoz_update_notification_policy to change an existing policy")
	}
	if args.Kind != nil {
		return args, validationError("kind", "remove this field. SigNoz sets the policy kind")
	}
	if strings.TrimSpace(args.Name) == "" {
		return args, validationError("name", "provide a policy name")
	}
	if strings.TrimSpace(args.Expression) == "" {
		return args, validationError("expression", "provide a SigNoz label expression")
	}
	if args.Channels == nil || len(*args.Channels) == 0 {
		return args, validationError("channels", "provide at least one display name from signoz_list_notification_channels")
	}
	for _, name := range *args.Channels {
		if strings.TrimSpace(name) == "" {
			return args, validationError("channels", "replace empty names with display names from signoz_list_notification_channels")
		}
	}
	return args, nil
}

func (h *Handler) handleCreateNotificationPolicy(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, failure := parsePolicyWrite(req, false)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	id, err := upstream.CreateNotificationPolicy(ctx, args.NotificationPolicyInput)
	if errors.Is(err, client.ErrWriteResponse) {
		return errorWithStructuredContent(CodeUpstreamError, "SigNoz accepted the new policy but its ID is unavailable. Do not repeat the write. Check signoz_list_notification_policies first.", map[string]any{"mutationCommitted": true}), nil
	}
	if errors.Is(err, client.ErrCreateUnconfirmed) {
		return errorWithCause(err, CodeUpstreamError, "Policy creation could not be confirmed. Do not repeat the write. Check signoz_list_notification_policies first."), nil
	}
	if err != nil {
		return upstreamError(err), nil
	}
	return readBackPolicy(ctx, upstream, id)
}

func (h *Handler) handleUpdateNotificationPolicy(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, failure := parsePolicyWrite(req, true)
	if failure != nil {
		return failure, nil
	}
	upstream, current, failure := h.currentPolicy(ctx, args.ID)
	if failure != nil {
		return failure, nil
	}
	if args.Description == nil {
		args.Description = current.Description
	}
	if args.Tags == nil {
		args.Tags = current.Tags
	}
	if err := upstream.UpdateNotificationPolicy(ctx, current.Id, args.NotificationPolicyInput); err != nil {
		return upstreamError(err), nil
	}
	return readBackPolicy(ctx, upstream, current.Id)
}

func readBackPolicy(ctx context.Context, upstream client.Client, id string) (*mcp.CallToolResult, error) {
	policy, err := upstream.GetNotificationPolicy(ctx, id)
	if err != nil {
		return policyReadbackError(id, err), nil
	}
	return structuredResult(encodeJSON(policy)), nil
}

func (h *Handler) handleDeleteNotificationPolicy(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var args notificationIDArgs
	if err := decodeNotificationArgs(req.Params.Arguments, &args); err != nil {
		return notificationValidationError(err), nil
	}
	upstream, current, failure := h.currentPolicy(ctx, args.ID)
	if failure != nil {
		return failure, nil
	}
	if err := upstream.DeleteNotificationPolicy(ctx, current.Id); err != nil {
		return upstreamError(err), nil
	}
	policies, err := upstream.ListNotificationPolicies(ctx)
	if err != nil {
		return policyReadbackError(current.Id, err), nil
	}
	for _, p := range policies {
		if p.Id == current.Id {
			return policyReadbackError(current.Id, errors.New("the policy is still listed")), nil
		}
	}
	return structuredResult(encodeJSON(deletionResult{ID: current.Id, Deleted: true})), nil
}

func policyReadbackError(id string, err error) *mcp.CallToolResult {
	result := upstreamError(err)
	fields := result.StructuredContent.(map[string]any)
	fields["mutationCommitted"] = true
	if id != "" {
		fields["id"] = id
	}
	appendNotes(context.Background(), nil, result, "SigNoz accepted the policy change but verification failed. Do not repeat the write. Check signoz_list_notification_policies first.")
	return result
}
