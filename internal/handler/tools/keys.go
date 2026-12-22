package tools

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

func (h *Handler) RegisterKeyHandlers(s *mcp.Server) {
	search := mcp.WithString("searchContext", mcp.Description(searchContextParamDescription))
	id := mcp.WithString("id", mcp.Required(), mcp.Description("Public key UUID from the key list. Never supply a secret value."))
	account := mcp.WithString("serviceAccountId", mcp.Required(), mcp.Description("Service account UUID from signoz_list_service_accounts."))
	expiry := mcp.WithString("expiresAt", mcp.Required(), mcp.Description("Future RFC 3339 timestamp with a time zone, or never for no expiry. Use whole seconds for service account keys."))
	approve := mcp.WithBoolean("approveHandoff", boolOrStringType(), mcp.Required(), mcp.Description("Set true only after the user approves key creation and delivery to the operator's configured secret store."))
	keyName := mcp.WithString("name", mcp.Required(), mcp.Description("Name of this ingestion key."))
	apiName := mcp.WithString("name", mcp.Required(), mcp.Description("Start with a lowercase letter. Use lowercase letters, digits and hyphens, up to 80 characters."))
	tags := mcp.WithArray("tags", mcp.WithStringItems(), mcp.Description("Tags on this key. Use [] to clear them."))
	h.addTool(s, mcp.NewTool("signoz_list_ingestion_keys", "List ingestion keys", withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("Find telemetry ingestion keys by name and inspect their IDs, tags and expiry without reading secret values into chat. Follow pagination.nextCursor with the same search and limit. For API access, use signoz_list_service_account_keys."),
		mcp.WithString("searchText", mcp.Description("Search the names of ingestion keys.")),
		mcp.WithString("limit", intOrStringType(), mcp.Description("Keys per page, from 1 to 100. Defaults to 10.")),
		mcp.WithString("cursor", mcp.Description("Pass pagination.nextCursor unchanged to continue.")),
	), h.handleListIngestionKeys)
	h.addTool(s, mcp.NewTool("signoz_get_ingestion_key", "Get ingestion key metadata", withReadOnlyToolAnnotations(), search, id,
		mcp.WithDescription("Get the name, tags and expiry of an ingestion key by ID from signoz_list_ingestion_keys. For an exporter, reuse the workload's approved secret reference. No key value is returned."),
	), h.handleGetIngestionKey)
	h.addTool(s, mcp.NewTool("signoz_create_ingestion_key", "Create an ingestion key", withCreateToolAnnotations(), search, keyName, expiry, tags, approve,
		mcp.WithDescription(`Create a key for telemetry ingestion after the user approves the handoff. First check signoz_list_ingestion_keys for a reusable key. The server sends the new credential directly to its configured secret store and returns only metadata. If handoff is unavailable, use Settings > Ingestion. Never ask for a key value. Example after approval
{"name":"checkout-otlp","expiresAt":"2032-01-01T00:00:00Z","approveHandoff":true}`),
	), h.handleCreateIngestionKey)
	h.addTool(s, mcp.NewTool("signoz_update_ingestion_key", "Update an ingestion key", withUpdateToolAnnotations(), search, id, keyName, expiry, tags,
		mcp.WithDescription(`Change an ingestion key's name, tags or expiry. Start with signoz_get_ingestion_key and preserve the current name and expiry unless the user asks to change them. Omitted tags stay unchanged. Moving expiry earlier can stop ingestion. Example rename with the existing expiry
{"id":"019947a7-f200-7000-8000-000000000002","name":"checkout-prod","expiresAt":"2032-01-01T00:00:00Z"}`),
	), h.handleUpdateIngestionKey)
	h.addTool(s, mcp.NewTool("signoz_delete_ingestion_key", "Delete an ingestion key", withDeleteToolAnnotations(), search, id,
		mcp.WithDescription("Permanently delete the exact ingestion key the user confirmed from signoz_list_ingestion_keys. Workloads still using the key will lose access. Migrate them first."),
	), h.handleDeleteIngestionKey)
	h.addTool(s, mcp.NewTool("signoz_list_service_accounts", "List service accounts", withReadOnlyToolAnnotations(), search,
		mcp.WithDescription("Find a service account's ID, name and status before managing its API keys. Pass the ID to signoz_list_service_account_keys. Follow pagination.nextOffset for more accounts."),
		mcp.WithString("filter", mcp.Description("Filter by name, email, status, created_at or updated_at. Example: name CONTAINS 'checkout'.")),
		mcp.WithString("limit", intOrStringType(), mcp.Description("Accounts per page, from 1 to 200. Defaults to 20.")),
		mcp.WithString("offset", intOrStringType(), mcp.Description("Accounts to skip. Defaults to 0. Use pagination.nextOffset to continue.")),
	), h.handleListServiceAccounts)
	h.addTool(s, mcp.NewTool("signoz_list_service_account_keys", "List service account keys", withReadOnlyToolAnnotations(), search, account,
		mcp.WithDescription("List API keys for one service account with IDs, names, expiry and last use when recorded. Use signoz_list_service_accounts to resolve the account. For telemetry exporters, use signoz_list_ingestion_keys. No credentials are returned."),
	), h.handleListServiceAccountKeys)
	h.addTool(s, mcp.NewTool("signoz_get_service_account_key", "Get service account key metadata", withReadOnlyToolAnnotations(), search, account, id,
		mcp.WithDescription("Get metadata for one API key from signoz_list_service_account_keys. This reads the account's key inventory and returns only the requested key's metadata."),
	), h.handleGetServiceAccountKey)
	h.addTool(s, mcp.NewTool("signoz_create_service_account_key", "Create a service account key", withCreateToolAnnotations(), search, account, apiName, expiry, approve,
		mcp.WithDescription(`Create an API key for an existing service account after the user approves the handoff. The key inherits that account's access. The server sends the one-time credential directly to its configured secret store. If handoff is unavailable, use Settings > Service Accounts. Never request a key value in chat. Example after approval
{"serviceAccountId":"019947a7-f200-7000-8000-000000000001","name":"deploy-bot","expiresAt":"2032-01-01T00:00:00Z","approveHandoff":true}`),
	), h.handleCreateServiceAccountKey)
	h.addTool(s, mcp.NewTool("signoz_update_service_account_key", "Update a service account key", withUpdateToolAnnotations(), search, account, id, apiName, expiry,
		mcp.WithDescription(`Rename a service account API key or change its expiry. Start with signoz_get_service_account_key and preserve unchanged values. An earlier expiry can interrupt clients using the key. Example rename with the existing expiry
{"serviceAccountId":"019947a7-f200-7000-8000-000000000001","id":"019947a7-f200-7000-8000-000000000002","name":"deploy-prod","expiresAt":"2032-01-01T00:00:00Z"}`),
	), h.handleUpdateServiceAccountKey)
	h.addTool(s, mcp.NewTool("signoz_revoke_service_account_key", "Revoke a service account key", withDeleteToolAnnotations(), search, account, id,
		mcp.WithDescription("Permanently revoke the exact API key the user confirmed from signoz_list_service_account_keys. Clients using it lose access immediately. Other keys and the service account remain unchanged."),
	), h.handleRevokeServiceAccountKey)
}

func keyDetails(args map[string]any, service bool) (string, time.Time, *mcp.CallToolResult) {
	name, failure := requireStringArg(args, "name")
	if failure != nil {
		return "", time.Time{}, failure
	}
	if strings.TrimSpace(name) == "" {
		return "", time.Time{}, validationError("name", "supply a key name")
	}
	raw, failure := requireStringArg(args, "expiresAt")
	if failure != nil {
		return "", time.Time{}, failure
	}
	if raw == "never" {
		return name, time.Time{}, nil
	}
	expires, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || !expires.After(time.Now()) || service && expires.Nanosecond() != 0 {
		return "", time.Time{}, validationError("expiresAt", "use a future RFC 3339 timestamp with a time zone and whole seconds, or never")
	}
	return name, expires.UTC(), nil
}

func (h *Handler) keyHandoff(args map[string]any) (client.KeyHandoff, *mcp.CallToolResult) {
	approved, _, err := parseBoolArg(args, "approveHandoff")
	if err != nil || !approved {
		return client.KeyHandoff{}, validationError("approveHandoff", "get the user's approval to create the key and deliver it to the configured secret store before setting true")
	}
	if h.config == nil || h.config.KeyHandoffCommand == "" {
		return client.KeyHandoff{}, keyCreationError("", client.ErrHandoffUnavailable, false)
	}
	return client.KeyHandoff{Instance: h.config.URL, Command: h.config.KeyHandoffCommand}, nil
}

func keyCreationError(id string, err error, ingestion bool) *mcp.CallToolResult {
	switch {
	case errors.Is(err, client.ErrHandoffUnavailable):
		return errorWithCode(CodeUnsupported, "No key was created. Ask the operator to configure SIGNOZ_KEY_HANDOFF_COMMAND for this SigNoz instance or create the key in SigNoz Settings and save it in an approved secret store. Never paste the key into chat.")
	case errors.Is(err, client.ErrCreateUnconfirmed):
		result := errorWithCause(err, CodeUpstreamError, "Key creation could not be confirmed. Do not create another key. Check the key list and the secret store first.")
		result.StructuredContent.(map[string]any)["handoff"] = "unconfirmed"
		return result
	case errors.Is(err, client.ErrHandoffFailed), errors.Is(err, client.ErrWriteResponse):
		fields := map[string]any{"mutationCommitted": true, "handoff": "unconfirmed"}
		if id != "" {
			fields["id"] = id
		}
		return errorWithStructuredContent(CodeUpstreamError, "SigNoz created a key but the secret handoff was not confirmed. Do not create another key. Check the secret store and key list, then revoke the unused key with the user's approval.", fields)
	case ingestion:
		return gatewayError(err)
	default:
		return upstreamError(err)
	}
}

func createdKeyResult(id string) *mcp.CallToolResult {
	return managementResult(map[string]any{"id": id, "handoff": "confirmed"})
}

func keyPageSize(args map[string]any, fallback, maximum int) (int, *mcp.CallToolResult) {
	raw, supplied := args["limit"]
	if !supplied {
		return fallback, nil
	}
	n, present, valid := looseInt(raw)
	if !valid || !present || n < 1 || n > int64(maximum) {
		return 0, validationError("limit", fmt.Sprintf("use an integer from 1 to %d", maximum))
	}
	return int(n), nil
}

func (h *Handler) keyListPage(ctx context.Context, field string, records any, count, offset, limit, total int) *mcp.CallToolResult {
	if count > limit || count > 0 && offset > total-count || count == 0 && offset < total {
		h.logger.WarnContext(ctx, "Inconsistent key management pagination")
		return upstreamResponseError("SigNoz returned an inconsistent page. Restart the list from the first page.")
	}
	pagination := map[string]any{"limit": limit, "total": total, "hasMore": offset+count < total}
	if field == "keys" {
		if offset+count < total {
			if count != limit {
				h.logger.WarnContext(ctx, "Short ingestion key page before final page")
				return upstreamResponseError("SigNoz returned an incomplete ingestion key page. Restart with a smaller limit.")
			}
			pagination["nextCursor"] = ingestionCursor(offset/limit+2, limit)
		}
	} else {
		pagination["offset"] = offset
		if offset+count < total {
			pagination["nextOffset"] = offset + count
		}
	}
	return managementResult(map[string]any{field: records, "pagination": pagination})
}

func isMissingKey(err error) bool {
	var status *client.HTTPStatusError
	return errors.As(err, &status) && status.StatusCode == http.StatusNotFound
}
