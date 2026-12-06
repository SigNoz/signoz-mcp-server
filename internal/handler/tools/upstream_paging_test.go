package tools

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// Lists that SigNoz pages for us must ask SigNoz for any offset the caller
// sends, even one near MaxInt, and report the total it returns with no rows.
// Bounding the page loop by offset+limit overflowed there: the loop never ran,
// no request was sent, and the tool reported total 0 for a list that has rows.
func TestUpstreamPagedListsAskSigNozForAHugeOffset(t *testing.T) {
	const hugeOffset = "9223372036854775807"
	cases := []struct {
		tool, path, body string
		call             func(*Handler, context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error)
	}{
		{
			tool: "signoz_list_alert_rules", path: "/api/v3/rules",
			body: `{"status":"success","data":{"rules":[],"total":3}}`,
			call: (*Handler).handleListAlertRules,
		},
		{
			// SigNoz narrows the pricing offset to int32, drops it, and serves
			// the first page; those rows are not the page asked for.
			tool: "signoz_get_ai_pricing", path: "/api/v1/llm_pricing_rules",
			body: `{"status":"success","data":{"items":[{"id":"rule-0"},{"id":"rule-1"},{"id":"rule-2"}],"total":3}}`,
			call: (*Handler).handleGetAIPricing,
		},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path {
					_, _ = w.Write([]byte(tc.body))
					return
				}
				_, _ = w.Write([]byte(`{"status":"success","data":{}}`))
			})

			result, err := tc.call(h, testCtx(), makeToolRequest(tc.tool, map[string]any{"offset": hugeOffset}))
			if err != nil || result.IsError {
				t.Fatalf("unexpected failure: err=%v result=%v", err, result.Content)
			}

			var offsets []string
			for _, req := range requests() {
				if req.Path == tc.path {
					query, _ := url.ParseQuery(req.Query)
					offsets = append(offsets, query.Get("offset"))
				}
			}
			if len(offsets) != 1 || offsets[0] != hugeOffset {
				t.Fatalf("offsets sent to %s = %q, want one request for offset %s", tc.path, offsets, hugeOffset)
			}
			out := successJSON(t, textContent(t, result))
			if data := out["data"].([]any); len(data) != 0 {
				t.Fatalf("data = %v, want no rows past the end of the list", data)
			}
			if total := out["pagination"].(map[string]any)["total"]; total != float64(3) {
				t.Fatalf("pagination.total = %v, want SigNoz's total 3", total)
			}
		})
	}
}
