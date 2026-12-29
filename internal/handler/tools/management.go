package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

type deletionResult struct {
	Deleted bool   `json:"deleted"`
	ID      string `json:"id"`
}

func managementID(args map[string]any, name string) (string, *mcp.CallToolResult) {
	id, _ := args[name].(string)
	if !client.ValidManagementID(id) {
		return "", validationError(name, "provide the record UUID. Never supply a secret value")
	}
	return strings.ToLower(id), nil
}

func managementResult(value any) *mcp.CallToolResult {
	body, err := json.Marshal(value)
	if err != nil {
		return InternalErrorResult("could not encode the management result")
	}
	return structuredResult(body)
}

func gatewayError(err error) *mcp.CallToolResult {
	var status *client.HTTPStatusError
	if errors.As(err, &status) && status.StatusCode == http.StatusUnavailableForLegalReasons {
		return errorWithStructuredContent(CodeLicenseUnavailable, "The ingestion gateway requires an active SigNoz license. Ask the deployment operator to check the license.", map[string]any{"status": status.StatusCode})
	}
	if errors.As(err, &status) && status.StatusCode == http.StatusNotImplemented {
		return errorWithStructuredContent(CodeUnsupported, "This SigNoz deployment does not support the ingestion gateway. Ask the deployment operator how ingestion is managed.", map[string]any{"status": http.StatusNotImplemented})
	}
	if errors.Is(err, client.ErrNonJSONResponse) {
		return errorWithCode(CodeUnsupported, "The ingestion gateway API is unavailable. "+client.ErrNonJSONResponse.Error())
	}
	return upstreamError(err)
}

func managementReadbackError(result *mcp.CallToolResult, id, guidance string) *mcp.CallToolResult {
	fields := result.StructuredContent.(map[string]any)
	fields["mutationCommitted"] = true
	if id != "" {
		fields["id"] = id
	}
	appendNotes(context.Background(), nil, result, "SigNoz accepted the change but verification failed. Do not repeat the write. "+guidance)
	return result
}

// A notice after the fact cannot undo an unintended write or narrow an
// accidentally unfiltered list of credentials.
func managementFields(args map[string]any, allowed ...string) *mcp.CallToolResult {
	for name := range args {
		if name != "searchContext" && !slices.Contains(allowed, name) {
			return validationErrorf(name, "remove this field. Use only %s and searchContext", strings.Join(allowed, ", "))
		}
	}
	return nil
}

func managementTags(args map[string]any) (*[]string, *mcp.CallToolResult) {
	raw, exists := args["tags"]
	if !exists {
		return nil, nil
	}
	values, ok := raw.([]any)
	if !ok {
		return nil, validationError("tags", "use an array of strings")
	}
	tags := make([]string, len(values))
	for i, value := range values {
		tag, ok := value.(string)
		if !ok {
			return nil, validationError("tags", "use an array of strings")
		}
		tags[i] = tag
	}
	return &tags, nil
}
