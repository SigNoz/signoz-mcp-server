package tools

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// A list that SigNoz pages must return no rows for an offset past its end,
// even one past int32 or near MaxInt, and keep the total SigNoz reports.
// Bounding a page loop by offset+limit overflowed near MaxInt, so the loop never
// asked SigNoz and reported total 0. SigNoz stores pricing rules, dashboards, and
// channels with Bun, which narrows the offset to int32: 4294967296 wraps to 0,
// MaxInt to -1, and Bun then serves the first page.
func TestUpstreamPagedListsReturnNoRowsPastTheEnd(t *testing.T) {
	const total = 3
	// Alert rules are paged in memory, so any offset is honored.
	inMemoryStart := func(offset int64) int { return int(min(offset, total)) }
	bunStart := func(offset int64) int { return min(max(int(int32(offset)), 0), total) }
	channel := `{"id":"` + testNotificationChannelID + `","name":"c","displayName":"C","kind":"webhook","createdAt":"2026-09-18T00:00:00Z","updatedAt":"2026-09-18T00:00:00Z"}`

	cases := []struct {
		tool, path string
		call       func(*Handler, context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
		start      func(offset int64) int
		item, body string // body formats the page's items and SigNoz's total
		rows       func(out map[string]any) any
		total      func(out map[string]any) any // nil: SigNoz reports 0 on an empty dashboard page
	}{
		{
			tool: "signoz_list_alert_rules", path: "/api/v3/rules", call: (*Handler).handleListAlertRules, start: inMemoryStart,
			item:  `{"id":"rule","alert":"r","alertType":"METRIC_BASED_ALERT","ruleType":"threshold_rule","state":"inactive"}`,
			body:  `{"status":"success","data":{"rules":[%s],"total":%d}}`,
			rows:  func(out map[string]any) any { return out["data"] },
			total: func(out map[string]any) any { return out["pagination"].(map[string]any)["total"] },
		},
		{
			tool: "signoz_get_ai_pricing", path: "/api/v1/llm_pricing_rules", call: (*Handler).handleGetAIPricing, start: bunStart,
			item:  `{"id":"rule"}`,
			body:  `{"status":"success","data":{"items":[%s],"total":%d}}`,
			rows:  func(out map[string]any) any { return out["data"] },
			total: func(out map[string]any) any { return out["pagination"].(map[string]any)["total"] },
		},
		{
			tool: "signoz_list_dashboards", path: "/api/v2/dashboards", call: (*Handler).handleListDashboards, start: bunStart,
			item: `{"id":"dash","name":"d"}`,
			body: `{"status":"success","data":{"dashboards":[%s],"total":%d}}`,
			rows: func(out map[string]any) any { return out["data"].(map[string]any)["dashboards"] },
		},
		{
			tool: "signoz_list_notification_channels", path: "/api/v2/notification_channels", call: (*Handler).handleListNotificationChannels, start: bunStart,
			item:  channel,
			body:  `{"status":"success","data":{"channels":[%s],"total":%d}}`,
			rows:  func(out map[string]any) any { return out["channels"] },
			total: func(out map[string]any) any { return out["total"] },
		},
	}
	for _, tc := range cases {
		// Pricing validates a space-padded offset, so pagination must parse it too.
		for _, offset := range []string{"4294967296", " 4294967296 ", "9223372036854775807"} {
			t.Run(tc.tool+"/"+offset, func(t *testing.T) {
				h, _ := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != tc.path {
						_, _ = w.Write([]byte(`{"status":"success","data":{}}`))
						return
					}
					sent, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
					limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
					if limit <= 0 {
						limit = total // SigNoz applies a positive default limit
					}
					start := tc.start(sent)
					items := make([]string, 0, total)
					for range min(start+limit, total) - start {
						items = append(items, tc.item)
					}
					_, _ = fmt.Fprintf(w, tc.body, strings.Join(items, ","), total)
				})

				result, err := tc.call(h, testCtx(), makeToolRequest(tc.tool, map[string]any{"offset": offset}))
				if err != nil {
					t.Fatalf("handler error: %v", err)
				}
				if result.IsError {
					t.Fatalf("want an empty page, got an error: %s", resultText(t, result))
				}
				out := successJSON(t, textContent(t, result))
				if rows := tc.rows(out).([]any); len(rows) != 0 {
					t.Fatalf("returned %d rows, want none past the end of a %d-row list", len(rows), total)
				}
				if tc.total != nil {
					if got := tc.total(out); got != float64(total) {
						t.Fatalf("total = %v, want SigNoz's total %d", got, total)
					}
				}
			})
		}
	}
}

// A list tool must reject a limit or offset that is not a non-negative integer
// before calling SigNoz, naming the field. The list tools' parser used to fall
// back to the default for "abc" or -1 and truncate 1.5 to 1, which returns a
// page the caller did not ask for with nothing saying so.
func TestListToolsRejectInvalidPageArgumentsBeforeCallingSigNoz(t *testing.T) {
	handlers := map[string]func(*Handler, context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error){
		"signoz_list_views":                 (*Handler).handleListViews,
		"signoz_list_dashboards":            (*Handler).handleListDashboards,
		"signoz_list_services":              (*Handler).handleListServices,
		"signoz_get_service_map":            (*Handler).handleGetServiceMap,
		"signoz_list_alerts":                (*Handler).handleListAlerts,
		"signoz_list_alert_rules":           (*Handler).handleListAlertRules,
		"signoz_get_ai_pricing":             (*Handler).handleGetAIPricing,
		"signoz_list_notification_channels": (*Handler).handleListNotificationChannels,
		"signoz_search_logs":                (*Handler).handleSearchLogs,
	}
	for tool, handle := range handlers {
		for _, arg := range []struct {
			field string
			value any
		}{{"offset", 1.5}, {"offset", "abc"}, {"offset", -1}, {"limit", 2.5}} {
			field := arg.field
			t.Run(fmt.Sprintf("%s/%s=%v", tool, field, arg.value), func(t *testing.T) {
				h, requests := newAIToolsHandler(t, func(http.ResponseWriter, *http.Request) {})
				result, err := handle(h, testCtx(), makeToolRequest(tool, map[string]any{field: arg.value}))
				if err != nil {
					t.Fatalf("unexpected Go error: %v", err)
				}
				if got := resultCode(t, result); got != CodeValidationFailed || !strings.Contains(resultText(t, result), field) {
					t.Fatalf("code = %q text = %q, want a %s validation error", got, resultText(t, result), field)
				}
				if len(requests()) != 0 {
					t.Fatalf("an invalid %s reached SigNoz", field)
				}
			})
		}
	}
}
