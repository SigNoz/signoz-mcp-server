package tools

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// A system dashboard has a stable definition name. The system read deliberately omits its id.
type dashboardRef struct {
	ID         string `json:"id,omitempty"`
	SystemName string `json:"systemName,omitempty"`
}

const systemDashboardPrefix = "signoz---"

var systemDashboardName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)

func withDashboardSelector(idKey string) mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithString(idKey,
			mcp.Description("Dashboard id from signoz_list_dashboards. Omit when using systemName."),
			mcp.FromSchema(map[string]any{"minLength": 1}),
		)(t)
		mcp.WithString("systemName",
			mcp.Description("Built-in dashboard definition name. Use ai-o11y-overview for AI Observability Overview. Omit the signoz--- prefix and the "+idKey+" argument."),
			mcp.FromSchema(map[string]any{
				"pattern": systemDashboardName.String(),
				"not":     map[string]any{"pattern": "^" + systemDashboardPrefix},
			}),
		)(t)

		// Some tool clients reject a top-level oneOf. The conditional keeps the two selectors exclusive.
		schema := t.InputSchema.(map[string]any)
		idRequired := map[string]any{"required": []string{idKey}}
		schema["if"] = map[string]any{"required": []string{"systemName"}}
		schema["then"] = map[string]any{"not": idRequired}
		schema["else"] = idRequired
	}
}

func dashboardRefFromArgs(args map[string]any, idKey string) (dashboardRef, *mcp.CallToolResult) {
	_, hasID := args[idKey]
	_, hasName := args["systemName"]
	if hasID == hasName {
		return dashboardRef{}, validationErrorf(idKey, `and "systemName" are alternatives. Pass exactly one. Use %q from signoz_list_dashboards or "systemName" for a built-in dashboard.`, idKey)
	}
	if hasID {
		id, failure := requireStringArg(args, idKey)
		return dashboardRef{ID: id}, failure
	}
	name, failure := requireStringArg(args, "systemName")
	if failure != nil {
		return dashboardRef{}, failure
	}
	if strings.HasPrefix(name, systemDashboardPrefix) || !systemDashboardName.MatchString(name) {
		return dashboardRef{}, validationError("systemName", "must be a bare definition name such as ai-o11y-overview. Use lowercase letters, digits, and internal hyphens. Omit the signoz--- prefix.")
	}
	return dashboardRef{SystemName: name}, nil
}

func (ref dashboardRef) webURL(base string) (string, bool) {
	if ref.SystemName != "" {
		return util.ResourceWebURL(base, "system_dashboard", ref.SystemName)
	}
	return util.ResourceWebURL(base, "dashboard", ref.ID)
}

func (h *Handler) readDashboard(ctx context.Context, ref dashboardRef) (json.RawMessage, string, *mcp.CallToolResult) {
	client, base, clientErr := h.getResourceClient(ctx)
	if clientErr != nil {
		return nil, "", clientErr
	}
	var data json.RawMessage
	var err error
	if ref.SystemName != "" {
		data, err = client.GetSystemDashboard(ctx, ref.SystemName)
	} else {
		data, err = client.GetDashboard(ctx, ref.ID)
	}
	if err != nil {
		h.logUpstreamFailure(ctx, "Failed to get dashboard", err, slog.Any("dashboard", ref))
		return nil, "", upstreamError(err)
	}
	return data, base, nil
}
