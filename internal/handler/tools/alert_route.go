package tools

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient/apitypes"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/pkg/types"
)

type routePolicyRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type notificationRoute struct {
	Threshold          string           `json:"threshold,omitempty"`
	Status             string           `json:"status"`
	Channels           []string         `json:"channels"`
	CatchAllChannels   []string         `json:"catchAllChannels,omitempty"`
	MatchedPolicies    []routePolicyRef `json:"matchedPolicies,omitempty"`
	UnresolvedPolicies []routePolicyRef `json:"unresolvedPolicies,omitempty"`
	MissingLabels      []string         `json:"missingLabels,omitempty"`
}

type alertRouteOutput struct {
	ID         string              `json:"id"`
	Alert      string              `json:"alert"`
	Disabled   bool                `json:"disabled"`
	Mode       string              `json:"mode"`
	GroupBy    []string            `json:"groupBy"`
	Thresholds []notificationRoute `json:"thresholds"`
	NoData     notificationRoute   `json:"noData"`
	Delivery   struct {
		Status   string `json:"status"`
		Guidance string `json:"guidance"`
	} `json:"delivery"`
}

func (h *Handler) registerAlertRoute(s *mcp.Server) {
	h.addTool(s, mcp.NewTool("signoz_get_alert_route", "Check an alert's notification route",
		withReadOnlyToolAnnotations(),
		mcp.WithDescription("Check which channels a rule would notify for a group, including catch-all policies and no-data routing. Get the rule ID from signoz_list_alert_rules. This read sends no test and changes nothing. All matching policies apply. noData.status is disabled only when the rule has no no-data condition. Any other status means the condition is configured. Check disabled separately for the whole rule. If status is unknown, channels are partial. Supply missingLabels from the group or inspect unresolved policies. For delivery evidence, use signoz_search_logs only if the workspace collects provider receipts. Match the rule, group, channel and time, and quote the receipt timestamp. Report provider acceptance separately from confirmed delivery. Routing and alert history alone leave delivery unknown."),
		mcp.WithString("searchContext", mcp.Description(searchContextParamDescription)),
		mcp.WithString("id", mcp.Required(), mcp.Description("Alert rule UUID from signoz_list_alert_rules.")),
		mcp.WithObject("labels", mcp.Description(`Group labels as string pairs, for example {"service.name":"checkout","region":"eu"}. Use group labels from signoz_get_alert_history or the user. Include threshold.name to select one threshold. Omit it to check each threshold. No-data uses rule labels. Include lastSeen if known and nodata=true for observed no-data template values.`), func(schema map[string]any) { schema["additionalProperties"] = map[string]any{"type": "string"} }),
		mcp.WithOutputSchema[alertRouteOutput](),
	), h.handleGetAlertRoute)
}

func (h *Handler) handleGetAlertRoute(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := req.GetArguments()
	id, _ := args["id"].(string)
	if len(id) != 36 || types.ValidateUUID(id) != nil {
		return validationError("id", "provide the alert rule UUID from signoz_list_alert_rules"), nil
	}
	id = strings.ToLower(id)
	group := map[string]string{}
	if raw, ok := args["labels"]; ok {
		values, valid := raw.(map[string]any)
		if !valid {
			return validationError("labels", "provide an object of group label names and string values"), nil
		}
		for key, value := range values {
			v, ok := value.(string)
			if !ok || strings.TrimSpace(key) == "" {
				return validationError("labels", "use nonempty names and string values"), nil
			}
			group[key] = v
		}
	}
	if ruleID, ok := group["ruleId"]; ok && !strings.EqualFold(ruleID, id) {
		return validationError("labels", "ruleId belongs to another rule. Copy the labels for the requested rule"), nil
	}
	upstream, err := h.GetClient(ctx)
	if err != nil {
		return clientError(err), nil
	}
	body, err := upstream.GetAlertByRuleID(ctx, id)
	if err != nil {
		return upstreamError(err), nil
	}
	var response struct {
		Data apitypes.RuletypesRule `json:"data"`
	}
	err = json.Unmarshal(body, &response)
	rule := response.Data
	tiers, parseErr := rule.Condition.Thresholds.AsRuletypesThresholdBasic()
	settings := rule.NotificationSettings
	if err != nil || parseErr != nil || rule.Id != id || rule.Alert == "" || settings.UsePolicy == nil || !tiers.Kind.Valid() || tiers.Spec == nil || len(*tiers.Spec) == 0 {
		h.logger.WarnContext(ctx, "Missing alert routing settings from SigNoz")
		return upstreamResponseError("The rule lacks readable notification settings or thresholds. Check signoz_get_alert before interpreting a route."), nil
	}
	result := alertRouteOutput{ID: id, Alert: rule.Alert, Disabled: rule.Disabled != nil && *rule.Disabled, Mode: "direct", GroupBy: []string{"ruleId"}}
	if settings.GroupBy != nil {
		result.GroupBy = appendUniqueRouteValues(result.GroupBy, *settings.GroupBy)
	}
	var matchers []routeMatcher
	if *settings.UsePolicy {
		result.Mode = "policy"
		policies, err := upstream.ListNotificationPolicies(ctx)
		if err != nil {
			return upstreamError(err), nil
		}
		for _, policy := range policies {
			matchers = append(matchers, compileRouteMatcher(policy))
		}
	}
	var allChannels []string
	for _, tier := range *tiers.Spec {
		if tier.Name == "" {
			h.logger.WarnContext(ctx, "Unnamed alert threshold from SigNoz")
			return upstreamResponseError("A rule threshold has no name. Check signoz_get_alert for the rule definition."), nil
		}
		var channels []string
		if tier.Channels != nil {
			channels = *tier.Channels
			allChannels = appendUniqueRouteValues(allChannels, channels)
		}
		if name := group["threshold.name"]; name != "" && name != tier.Name {
			continue
		}
		result.Thresholds = append(result.Thresholds, resolveRoute(rule, group, tier.Name, channels, matchers))
	}
	if len(result.Thresholds) == 0 {
		return validationError("labels", "threshold.name does not match the rule. Omit it to check all thresholds"), nil
	}
	result.NoData = notificationRoute{Status: "disabled", Channels: []string{}}
	if rule.Condition.AlertOnAbsent != nil && *rule.Condition.AlertOnAbsent {
		// Missing data is one rule-wide alert without the series or threshold labels.
		result.NoData = resolveRoute(rule, group, "", allChannels, matchers)
	}
	result.Delivery.Status = "unknown"
	result.Delivery.Guidance = "Rules and policies show configured destinations only. Silences and inhibition can suppress sends. For delivery, cite timestamped provider evidence for this rule, group and channel. Acceptance alone does not confirm delivery. Without a receipt, keep delivery unknown."
	return structuredResult(encodeJSON(result)), nil
}

func resolveRoute(rule apitypes.RuletypesRule, group map[string]string, tier string, direct []string, policies []routeMatcher) notificationRoute {
	r := notificationRoute{Threshold: tier, Channels: []string{}}
	if *rule.NotificationSettings.UsePolicy {
		r.applyPolicies(policies, routeLabels(rule, group, tier), tier == "")
	} else {
		r.Channels = appendUniqueRouteValues(r.Channels, direct)
	}
	switch {
	case len(r.UnresolvedPolicies) > 0:
		r.Status = "unknown"
	case len(r.Channels) > 0:
		r.Status = "routed"
	default:
		r.Status = "unrouted"
	}
	return r
}

// SigNoz expands both Go templates and $label shorthand before dispatch.
var routeLabelTemplate = regexp.MustCompile(`\{\{|\$\w`)

func routeLabels(rule apitypes.RuletypesRule, group map[string]string, tier string) map[string]any {
	labels := map[string]any{"ruleId": rule.Id, "alertname": rule.Alert}
	reserved := []string{"__name__", "__temporality__", "ruleId", "alertname", "threshold.name", "severity", "nodata", "lastSeen", "ruleSource", "is_recovering"}
	for name, value := range group {
		if name == "ruleSource" || (tier == "" && name == "lastSeen") || (tier != "" && !slices.Contains(reserved, name)) {
			labels[name] = value
		}
	}
	if rule.Labels != nil {
		for name, value := range *rule.Labels {
			if slices.Contains(reserved, name) {
				continue
			}
			if routeLabelTemplate.MatchString(value) {
				if observed, ok := group[name]; ok && (tier != "" || group["nodata"] == "true") {
					labels[name] = observed
				} else {
					labels[name] = nil
				}
				continue
			}
			labels[name] = value
		}
	}
	if tier == "" {
		labels["nodata"] = "true"
		labels["alertname"] = "[No data] " + rule.Alert
	} else {
		labels["threshold.name"] = tier
		labels["severity"] = strings.ToLower(tier)
	}
	// In SigNoz a nested label shadows a plain label with the same prefix.
	for name := range labels {
		for i := strings.LastIndexByte(name, '.'); i > 0; i = strings.LastIndexByte(name, '.') {
			prefix := name[:i]
			members, ok := labels[prefix].(map[string]any)
			if !ok {
				members = make(map[string]any)
				labels[prefix] = members
			}
			members[name[i+1:]] = labels[name]
			name = prefix
		}
	}
	return labels
}
