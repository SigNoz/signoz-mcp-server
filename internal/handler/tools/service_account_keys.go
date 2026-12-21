package tools

import (
	"context"
	"slices"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func (h *Handler) handleListServiceAccounts(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	filter, failure := optionalStringArg(args, "filter")
	if failure != nil {
		return failure, nil
	}
	limit, err := intArg(args, "limit", 20)
	if err != nil || limit > 200 {
		return validationError("limit", "use an integer from 1 to 200"), nil
	}
	offset, err := intArg(args, "offset", 0)
	if err != nil || offset > 1<<31-1 {
		return validationError("offset", "pass the previous pagination.nextOffset"), nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	accounts, total, err := upstream.ListServiceAccounts(ctx, filter, offset, limit)
	if err != nil {
		return upstreamError(err), nil
	}
	return h.keyListPage(ctx, "serviceAccounts", accounts, len(accounts), offset, limit, total), nil
}

func (h *Handler) handleListServiceAccountKeys(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	account, failure := managementID(req.GetArguments(), "serviceAccountId")
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	keys, err := upstream.ListServiceAccountKeys(ctx, account)
	if err != nil {
		return upstreamError(err), nil
	}
	return managementResult(map[string]any{"serviceAccountId": account, "keys": keys}), nil
}

func accountKeyIDs(args map[string]any) (string, string, *mcp.CallToolResult) {
	account, failure := managementID(args, "serviceAccountId")
	if failure != nil {
		return "", "", failure
	}
	id, failure := managementID(args, "id")
	return account, id, failure
}

func findAccountKey(ctx context.Context, upstream client.Client, account, id string) (*client.ServiceAccountKey, *mcp.CallToolResult) {
	keys, err := upstream.ListServiceAccountKeys(ctx, account)
	if err != nil {
		return nil, upstreamError(err)
	}
	i := slices.IndexFunc(keys, func(k client.ServiceAccountKey) bool { return k.ID == id })
	if i < 0 {
		return nil, nil
	}
	return &keys[i], nil
}

func (h *Handler) handleGetServiceAccountKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	account, id, failure := accountKeyIDs(req.GetArguments())
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	key, failure := findAccountKey(ctx, upstream, account, id)
	if failure != nil {
		return failure, nil
	}
	if key == nil {
		return errorWithCode(CodeNotFound, "No such key on this service account. Check signoz_list_service_account_keys."), nil
	}
	return managementResult(key), nil
}

func serviceKeyExpiry(expires time.Time) int {
	if expires.IsZero() {
		return 0
	}
	return int(expires.Unix())
}

func (h *Handler) handleCreateServiceAccountKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "serviceAccountId", "name", "expiresAt", "approveHandoff"); failure != nil {
		return failure, nil
	}
	account, failure := managementID(args, "serviceAccountId")
	if failure != nil {
		return failure, nil
	}
	name, expires, failure := keyDetails(args, true)
	if failure != nil {
		return failure, nil
	}
	sink, failure := h.keyHandoff(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	id, err := upstream.CreateServiceAccountKey(ctx, account, name, serviceKeyExpiry(expires), sink)
	if err != nil {
		return keyCreationError(id, err, false), nil
	}
	return createdKeyResult(id), nil
}

func (h *Handler) handleUpdateServiceAccountKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "serviceAccountId", "id", "name", "expiresAt"); failure != nil {
		return failure, nil
	}
	account, id, failure := accountKeyIDs(args)
	if failure != nil {
		return failure, nil
	}
	name, expires, failure := keyDetails(args, true)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	if err := upstream.UpdateServiceAccountKey(ctx, account, id, name, serviceKeyExpiry(expires)); err != nil {
		return upstreamError(err), nil
	}
	key, failure := findAccountKey(ctx, upstream, account, id)
	if key == nil {
		if failure == nil {
			failure = upstreamResponseError("The updated key was missing from the service account.")
		}
		return managementReadbackError(failure, id, "Check signoz_list_service_account_keys."), nil
	}
	return managementResult(key), nil
}

func (h *Handler) handleRevokeServiceAccountKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "serviceAccountId", "id"); failure != nil {
		return failure, nil
	}
	account, id, failure := accountKeyIDs(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	if err := upstream.RevokeServiceAccountKey(ctx, account, id); err != nil {
		return upstreamError(err), nil
	}
	key, failure := findAccountKey(ctx, upstream, account, id)
	if key != nil {
		failure = upstreamResponseError("The service account still lists the key.")
	}
	if failure != nil {
		return managementReadbackError(failure, id, "Check signoz_list_service_account_keys."), nil
	}
	return managementResult(map[string]any{"id": id, "serviceAccountId": account, "revoked": true}), nil
}
