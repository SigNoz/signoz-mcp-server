package tools

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

type ingestionKeysOutput struct {
	Keys       []client.IngestionKey `json:"keys"`
	Pagination ingestionKeyPage      `json:"pagination"`
}

type ingestionKeyPage struct {
	HasMore    bool   `json:"hasMore"`
	Limit      int    `json:"limit"`
	NextCursor string `json:"nextCursor,omitempty" jsonschema:"Pass as cursor with the same searchText and limit for the next page."`
	Total      int    `json:"total"`
}

func (h *Handler) RegisterIngestionKeyHandlers(s *mcp.Server) {
	search := mcp.WithString("searchContext", mcp.Description(searchContextParamDescription))
	h.addTool(s, mcp.NewTool("signoz_list_ingestion_keys", "List ingestion keys",
		mcp.WithOutputSchema[ingestionKeysOutput](),
		withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("Find telemetry ingestion keys by name or list a page. Each result includes the credential value, public ID, tags and expiry. Use signoz_get_ingestion_key for one known ID. For throttling on a known key, use signoz_list_ingestion_limits directly."),
		mcp.WithString("searchText", mcp.Description("Search ingestion key names. Omit to list all keys.")),
		mcp.WithString("limit", intOrStringType(), mcp.Description("Keys per page, from 1 to 100. Defaults to 10.")),
		mcp.WithString("cursor", mcp.Description("Pass pagination.nextCursor unchanged with the same searchText and limit.")),
	), h.handleListIngestionKeys)
	h.addTool(s, mcp.NewTool("signoz_get_ingestion_key", "Get an ingestion key",
		mcp.WithOutputSchema[client.IngestionKey](),
		withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("Get one telemetry ingestion key by public ID, including its credential value, name, tags and expiry. To find a key by name use signoz_list_ingestion_keys. For usage and caps use signoz_list_ingestion_limits."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Public UUID from signoz_list_ingestion_keys. Never supply the key value.")),
	), h.handleGetIngestionKey)
	h.addTool(s, mcp.NewTool("signoz_create_ingestion_key", "Create an ingestion key",
		mcp.WithOutputSchema[client.CreatedIngestionKey](),
		withCreateToolAnnotations(), search,
		mcp.WithDescription(`Create a new key for sending telemetry only when the user requests it. Returns the public ID and credential value. For an existing key use signoz_list_ingestion_keys. If creation is uncertain, check that list before another write. Example
{"name":"checkout-otlp","expiresAt":"2032-01-01T00:00:00Z"}`),
		mcp.WithString("name", mcp.Required(), mcp.Description("Name for the new ingestion key.")),
		mcp.WithString("expiresAt", mcp.Required(), mcp.Description("Future RFC 3339 timestamp with a time zone, or never for no expiry.")),
		mcp.WithArray("tags", mcp.WithStringItems(), mcp.Description("Tags for this ingestion key.")),
	), h.handleCreateIngestionKey)
}

// Bind continuation to its search without repeating the query in the cursor.
// Dropping a filter on page two would return unrelated credentials.
func ingestionCursor(page, limit int, search string) string {
	digest := sha256.Sum256([]byte(search))
	return fmt.Sprintf("%d:%d:%x", page, limit, digest[:8])
}

func (h *Handler) handleListIngestionKeys(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args, failure := requireArgsMap(req.Params.Arguments)
	if failure != nil {
		return failure, nil
	}
	if failure := managementFields(args, "searchText", "limit", "cursor"); failure != nil {
		return failure, nil
	}
	search, failure := optionalStringArg(args, "searchText")
	if failure != nil {
		return failure, nil
	}
	if _, supplied := args["searchText"]; supplied && strings.TrimSpace(search) == "" {
		return validationError("searchText", "supply a key name or omit the field to list all keys"), nil
	}
	limit := 10
	if raw, supplied := args["limit"]; supplied {
		n, present, valid := looseInt(raw)
		if !present || !valid || n < 1 || n > 100 {
			return validationError("limit", "use an integer from 1 to 100"), nil
		}
		limit = int(n)
	}
	page := 1
	cursor, failure := optionalStringArg(args, "cursor")
	if failure != nil {
		return failure, nil
	}
	if _, supplied := args["cursor"]; supplied {
		raw, _, _ := strings.Cut(cursor, ":")
		n, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || n < 2 || cursor != ingestionCursor(int(n), limit, search) {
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
	more := int64(page)*int64(limit) < int64(total)
	pagination := ingestionKeyPage{Limit: limit, Total: total, HasMore: more}
	if more {
		pagination.NextCursor = ingestionCursor(page+1, limit, search)
	}
	return managementResult(ingestionKeysOutput{Keys: keys, Pagination: pagination}), nil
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

func (h *Handler) handleCreateIngestionKey(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	if failure := managementFields(args, "name", "expiresAt", "tags"); failure != nil {
		return failure, nil
	}
	name, failure := requireStringArg(args, "name")
	if failure != nil {
		return failure, nil
	}
	if strings.TrimSpace(name) == "" {
		return validationError("name", "supply a key name"), nil
	}
	raw, failure := requireStringArg(args, "expiresAt")
	if failure != nil {
		return failure, nil
	}
	var expires time.Time
	if raw != "never" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || !parsed.After(time.Now()) {
			return validationError("expiresAt", "use a future RFC 3339 timestamp with a time zone, or never"), nil
		}
		expires = parsed.UTC()
	}
	tags, failure := managementTags(args)
	if failure != nil {
		return failure, nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	key, err := upstream.CreateIngestionKey(ctx, client.IngestionKeyInput{Name: name, ExpiresAt: &expires, Tags: tags})
	const recovery = "Do not repeat the write. Check signoz_list_ingestion_keys for the requested name."
	switch {
	case errors.Is(err, client.ErrCreateUnconfirmed):
		return errorWithCause(err, CodeUpstreamError, "Key creation could not be confirmed. "+recovery), nil
	case errors.Is(err, client.ErrWriteResponse):
		if key.Id != "" {
			message := fmt.Sprintf("SigNoz created the ingestion key but did not return its value. Do not repeat the write. Call signoz_get_ingestion_key with id %q.", key.Id)
			return errorWithStructuredContent(CodeUpstreamError, message, map[string]any{"mutationCommitted": true, "id": key.Id}), nil
		}
		return errorWithStructuredContent(CodeUpstreamError, "SigNoz accepted the new key but its ID is unavailable. "+recovery, map[string]any{"mutationCommitted": true}), nil
	case err != nil:
		return gatewayError(err), nil
	}
	return managementResult(key), nil
}
