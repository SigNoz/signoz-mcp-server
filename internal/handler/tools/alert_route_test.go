package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

const routeRuleID = "019947a7-f200-7000-8000-000000000001"

func TestAlertRouteSeparatesDirectThresholdsFromRuleWideNoData(t *testing.T) {
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v2/rules/"+routeRuleID {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","alert":"checkout","disabled":true,
			"notificationSettings":{"usePolicy":false,"groupBy":["region"]},
			"condition":{"alertOnAbsent":true,"thresholds":{"kind":"basic","spec":[
				{"name":"warning","channels":["chat"]},{"name":"critical","channels":["pager","chat"]}]}}}}`, routeRuleID)
	})
	s := newMCPTestServer()
	h.RegisterAlertsHandlers(s)
	result := callRegisteredTool(t, s, "signoz_get_alert_route", `{"id":"`+routeRuleID+`","labels":{"region":"eu","threshold.name":"warning"}}`)
	data := resultStructuredMap(t, result)
	require.Equal(t, "direct", data["mode"])
	require.Equal(t, true, data["disabled"])
	require.Equal(t, []any{"ruleId", "region"}, data["groupBy"])
	tiers := data["thresholds"].([]any)
	require.Len(t, tiers, 1)
	require.Equal(t, []any{"chat"}, tiers[0].(map[string]any)["channels"])
	require.Equal(t, []any{"chat", "pager"}, data["noData"].(map[string]any)["channels"])
	require.Equal(t, "unknown", data["delivery"].(map[string]any)["status"])
	for _, req := range requests() {
		require.Equal(t, "GET", req.Method)
		require.Equal(t, "/api/v2/rules/"+routeRuleID, req.Path)
	}
}

func TestAlertRouteMatchesAllPoliciesWithoutInventingDelivery(t *testing.T) {
	policies := []map[string]any{}
	for i, p := range []struct{ name, expression string }{
		{"primary", `service.name = "api" AND severity IN ["critical","error"]`},
		{"platform", `team == "platform"`},
		{"fallback", `true`},
		{"empty", `nodata == "true" && service.name == nil`},
		{"unrelated", `service.name == "worker" && db.system == "sql"`},
		{"alias", `service.name REGEXP "^api$" OR cluster == "west"`},
		{"shadowed", `service == "api"`},
		{"last", `nodata == "true" && lastSeen != nil`},
		{"runtime", `type == "application"`},
		{"conditional", `team == "platform" OR count == "1"`},
		{"expanded", `owner == "platform-api"`},
		{"source", `ruleSource endsWith "/other"`},
		{"unsupported", `len(team) > 4`},
	} {
		policies = append(policies, map[string]any{"id": fmt.Sprintf("019947a7-f200-7000-8000-%012d", i+1), "kind": "policy", "name": p.name, "channels": []string{p.name}, "expression": p.expression})
	}
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v2/rules/" + routeRuleID:
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","alert":"latency","labels":{"team":"platform","severity":"info","owner":"platform-$service.name"},
				"notificationSettings":{"usePolicy":true},"condition":{"alertOnAbsent":true,"thresholds":{"kind":"basic",
				"spec":[{"name":"Critical","channels":["stale"]}]}}}}`, routeRuleID)
		case "GET /api/v1/route_policies":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": policies})
		default:
			http.NotFound(w, r)
		}
	})
	s := newMCPTestServer()
	h.RegisterAlertsHandlers(s)
	result := callRegisteredTool(t, s, "signoz_get_alert_route", `{"id":"`+routeRuleID+`","labels":{"service.name":"api","owner":"platform-api","lastSeen":"2026-12-01T00:00:00Z","ruleSource":"https://workspace.invalid/chart"}}`)
	data := resultStructuredMap(t, result)
	require.Equal(t, "policy", data["mode"])
	firing := data["thresholds"].([]any)[0].(map[string]any)
	require.Equal(t, []any{"primary", "platform", "fallback", "alias", "expanded"}, firing["channels"])
	require.Equal(t, "unknown", firing["status"])
	require.Equal(t, []any{"count", "type"}, firing["missingLabels"])
	require.Len(t, firing["unresolvedPolicies"], 3)
	require.Equal(t, []any{"fallback"}, firing["catchAllChannels"])
	noData := data["noData"].(map[string]any)
	require.Equal(t, []any{"platform", "fallback", "empty", "last"}, noData["channels"])
	require.Equal(t, []any{"owner"}, noData["missingLabels"])
	require.Equal(t, "unknown", data["delivery"].(map[string]any)["status"])
	for _, req := range requests() {
		require.Equal(t, "GET", req.Method)
	}
}

func TestAlertRouteDoesNotHidePolicyDenialOrAssumeAFallback(t *testing.T) {
	for _, denied := range []bool{false, true} {
		h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET /api/v2/rules/" + routeRuleID:
				_, _ = fmt.Fprintf(w, `{"status":"success","data":{"id":"%s","alert":"cpu","notificationSettings":{"usePolicy":true},
					"condition":{"thresholds":{"kind":"basic","spec":[{"name":"warning","channels":["unused"]}]}}}}`, routeRuleID)
			case "GET /api/v1/route_policies":
				if denied {
					w.WriteHeader(http.StatusForbidden)
					_, _ = fmt.Fprint(w, `{"status":"error","error":{"code":"forbidden","type":"forbidden","message":"ask the owner"}}`)
					return
				}
				_, _ = fmt.Fprint(w, `{"status":"success","data":[]}`)
			default:
				http.NotFound(w, r)
			}
		})
		s := newMCPTestServer()
		h.RegisterAlertsHandlers(s)
		result := callRegisteredTool(t, s, "signoz_get_alert_route", `{"id":"`+routeRuleID+`"}`)
		if denied {
			require.Equal(t, CodePermissionDenied, resultCode(t, result))
			require.Contains(t, textContent(t, result), "ask the owner")
			continue
		}
		data := resultStructuredMap(t, result)
		require.Equal(t, "unrouted", data["thresholds"].([]any)[0].(map[string]any)["status"])
		require.Equal(t, "disabled", data["noData"].(map[string]any)["status"])
	}
}
