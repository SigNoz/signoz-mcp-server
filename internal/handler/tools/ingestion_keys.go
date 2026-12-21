package tools

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func ingestionCursor(page, limit int) string {
	return fmt.Sprintf("%d:%d", page, limit)
}

func (h *Handler) handleListIngestionKeys(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	search, failure := optionalStringArg(args, "searchText")
	if failure != nil {
		return failure, nil
	}
	limit, err := intArg(args, "limit", 10)
	if err != nil || limit > 100 {
		return validationError("limit", "use an integer from 1 to 100"), nil
	}
	page := 1
	cursor, failure := optionalStringArg(args, "cursor")
	if failure != nil {
		return failure, nil
	}
	if cursor != "" {
		raw, _, _ := strings.Cut(cursor, ":")
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || n < 2 || cursor != ingestionCursor(int(n), limit) {
			return validationError("cursor", "pass pagination.nextCursor with the same limit and searchText"), nil
		}
		page = int(n)
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	keys, total, err := upstream.ListIngestionKeys(ctx, search, page, limit)
	if err != nil {
		return gatewayError(err), nil
	}
	return h.keyListPage(ctx, "keys", keys, len(keys), (page-1)*limit, limit, total), nil
}

func (h *Handler) handleGetIngestionKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	id, failure := managementID(req.GetArguments(), "id")
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	key, err := upstream.GetIngestionKey(ctx, id)
	if err != nil {
		return gatewayError(err), nil
	}
	return managementResult(key), nil
}

func ingestionKeyInput(args map[string]any) (client.IngestionKeyInput, *mcp.CallToolResult) {
	name, expires, failure := keyDetails(args, false)
	if failure != nil {
		return client.IngestionKeyInput{}, failure
	}
	tags, failure := managementTags(args)
	if failure != nil {
		return client.IngestionKeyInput{}, failure
	}
	return client.IngestionKeyInput{Name: name, ExpiresAt: &expires, Tags: tags}, nil
}

func (h *Handler) handleCreateIngestionKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "name", "expiresAt", "tags", "approveHandoff"); failure != nil {
		return failure, nil
	}
	input, failure := ingestionKeyInput(args)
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
	id, err := upstream.CreateIngestionKey(ctx, input, sink)
	if err != nil {
		return keyCreationError(id, err, true), nil
	}
	return createdKeyResult(id), nil
}

func (h *Handler) handleUpdateIngestionKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "id", "name", "expiresAt", "tags"); failure != nil {
		return failure, nil
	}
	id, failure := managementID(args, "id")
	if failure != nil {
		return failure, nil
	}
	input, failure := ingestionKeyInput(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	if input.Tags == nil {
		current, err := upstream.GetIngestionKey(ctx, id)
		if err != nil {
			return gatewayError(err), nil
		}
		input.Tags = current.Tags
	}
	if err := upstream.UpdateIngestionKey(ctx, id, input); err != nil {
		return gatewayError(err), nil
	}
	key, err := upstream.GetIngestionKey(ctx, id)
	if err != nil {
		return managementReadbackError(gatewayError(err), id, "Check signoz_list_ingestion_keys."), nil
	}
	return managementResult(key), nil
}

func (h *Handler) handleDeleteIngestionKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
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
	if err := upstream.DeleteIngestionKey(ctx, id); err != nil {
		return gatewayError(err), nil
	}
	_, err = upstream.GetIngestionKey(ctx, id)
	if isMissingKey(err) {
		return managementResult(map[string]any{"id": id, "deleted": true}), nil
	}
	if err == nil {
		err = errors.New("the ingestion key still exists")
	}
	return managementReadbackError(gatewayError(err), id, "Check signoz_list_ingestion_keys."), nil
}
