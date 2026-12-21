package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/mcpapps"
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

// panelDashboardID is the id of testdata/query_panel_dashboard.json, a
// dashboard with one panel of each kind and one variable of each resolution.
const panelDashboardID = "019b1e3a-7c5d-7a10-9f6e-2b8f4c1d0a01"

const panelScalarResponse = `{"status":"success","data":{"type":"scalar","meta":{"stepIntervals":{"A":60}},"data":{"results":[{"queryName":"A","columns":[{"name":"__result_0","queryName":"A","aggregationIndex":0,"columnType":"aggregation"}],"data":[[7]]}]}}}`

// panelCatalog registers the full catalog over a SigNoz that serves the test
// dashboard and answers every query_range call with the response for its
// request type. It records each query_range request.
func panelCatalog(t *testing.T) (*Handler, *mcp.Server, *[]map[string]any) {
	t.Helper()
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	return panelCatalogWithDashboard(t, dashboard)
}

func panelCatalogWithDashboard(t *testing.T, dashboard []byte) (*Handler, *mcp.Server, *[]map[string]any) {
	t.Helper()
	return panelCatalogAnswering(t, dashboard, panelRawResponse)
}

// panelRawResponse is SigNoz's answer to a list panel's raw request: two log rows.
const panelRawResponse = `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"","rows":[` +
	`{"timestamp":"2026-12-06T16:58:00.123456789Z","data":{"id":"b","timestamp":1796576280123456789,"body":"card declined","severity_text":"ERROR","resources_string":{"service.name":"payment-svc"},"attributes_string":{}}},` +
	`{"timestamp":"2026-12-06T16:57:00Z","data":{"id":"a","timestamp":1796576220000000000,"body":"timeout","severity_text":"ERROR","resources_string":{"service.name":"cart-svc"},"attributes_string":{}}}]}]}}}`

// panelCatalogAnswering is panelCatalogWithDashboard with raw requests answered by rows.
func panelCatalogAnswering(t *testing.T, dashboard []byte, rows string) (*Handler, *mcp.Server, *[]map[string]any) {
	t.Helper()
	return panelCatalogAt(t, "/api/v2/dashboards/"+panelDashboardID, dashboard, rows)
}

func panelCatalogAt(t *testing.T, dashboardPath string, dashboard []byte, rows string) (*Handler, *mcp.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == dashboardPath:
			_, _ = w.Write(dashboard)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v5/query_range":
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var body map[string]any
			require.NoError(t, json.Unmarshal(raw, &body))
			bodies = append(bodies, body)
			if body["requestType"] == "scalar" {
				_, _ = w.Write([]byte(panelScalarResponse))
				return
			}
			if body["requestType"] == "raw" {
				_, _ = w.Write([]byte(rows))
				return
			}
			_, _ = w.Write([]byte(chartSeriesResponse))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"dashboard_not_found","message":"dashboard not found"}}`))
		}
	}))
	t.Cleanup(upstream.Close)

	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "test-api-key", "SIGNOZ-API-KEY", nil))
	server := newMCPTestServer()
	h.RegisterAllToolHandlers(server)
	return h, server, &bodies
}

func TestSystemDashboard_ReadAndQueryUseTheSameDefinitionName(t *testing.T) {
	raw, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	var fixture struct {
		Data map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(raw, &fixture))
	delete(fixture.Data, "id")
	fixture.Data["source"] = "system"
	fixture.Data["name"] = "signoz---checkout-overview"
	system, err := json.Marshal(fixture)
	require.NoError(t, err)
	_, server, bodies := panelCatalogAt(t, "/api/v2/dashboards/system/checkout-overview", system, panelRawResponse)
	ctx := util.SetSigNozURL(testCtx(), "https://signoz.example.com")

	read := callTool(ctx, t, server, "signoz_get_dashboard", `{"systemName":"checkout-overview"}`)
	require.False(t, read.IsError, allTextBlocks(read))
	var response struct {
		Data map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, read)), &response))
	require.Equal(t, "signoz---checkout-overview", response.Data["name"])
	require.Equal(t, "checkout-overview", response.Data["systemName"])
	require.Equal(t, true, response.Data["readOnly"])
	require.NotContains(t, response.Data, "id")
	require.NotContains(t, response.Data, "webUrl", "an unknown product page has no dashboard link")

	args, err := json.Marshal(map[string]any{"systemName": response.Data["systemName"], "panel": "Errors"})
	require.NoError(t, err)
	result := callTool(ctx, t, server, queryPanelToolName, string(args))
	require.False(t, result.IsError, allTextBlocks(result))
	var panel struct {
		Dashboard map[string]any
		Panel     struct{ ID string }
		Result    json.RawMessage
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &panel))
	require.Equal(t, "checkout-overview", panel.Dashboard["systemName"])
	require.NotContains(t, panel.Dashboard, "id")
	require.NotContains(t, panel.Dashboard, "webUrl")
	require.Equal(t, "error-count", panel.Panel.ID)
	require.JSONEq(t, panelScalarResponse, string(panel.Result))
	require.Equal(t, "scalar", (*bodies)[0]["requestType"])
}

// savedPanelFilter is the filter of a panel's first query in the test dashboard.
func savedPanelFilter(t *testing.T, panel string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	dashboard, err := decodeSavedDashboard(raw)
	require.NoError(t, err)
	plugin := dashboard.Spec.Panels[panel].Spec.Queries[0].Spec.Plugin
	var spec struct {
		Filter  struct{ Expression string }
		Queries []struct {
			Spec struct{ Filter struct{ Expression string } }
		}
	}
	require.NoError(t, json.Unmarshal(plugin.Spec, &spec))
	if len(spec.Queries) > 0 {
		return spec.Queries[0].Spec.Filter.Expression
	}
	return spec.Filter.Expression
}

func queryPanel(t *testing.T, server *mcp.Server, arguments string) *mcp.CallToolResult {
	t.Helper()
	return callTool(testCtx(), t, server, queryPanelToolName, arguments)
}

func panelArguments(panel string, extra string) string {
	arguments := `{"dashboardId":"` + panelDashboardID + `","panel":"` + panel + `"`
	if extra != "" {
		arguments += "," + extra
	}
	return arguments + "}"
}

// A panel is drawn from the request the SigNoz UI sends for it: the request
// type and options of its kind, its saved query inside the right envelope, and
// the dashboard's variables.
func TestQueryPanel_SendsTheRequestTheUISendsForEachPanelKind(t *testing.T) {
	const allServices = `{"type":"dynamic","value":"__all__"}`
	tests := []struct {
		panel           string
		wantRequestType string
		wantFormat      string
		// wantEnvelopes is the type of each query sent, in order.
		wantEnvelopes []string
		check         func(t *testing.T, specs []map[string]any)
	}{
		{"request-rate", "time_series", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"}, nil},
		{"p99-latency", "time_series", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query", "builder_query", "builder_query"},
			func(t *testing.T, specs []map[string]any) {
				require.Equal(t, []any{"p50", "p90", "p99"}, []any{specs[0]["legend"], specs[1]["legend"], specs[2]["legend"]})
			}},
		// A bar chart fills gaps when the panel says so, and gets a step that keeps the bars readable.
		{"requests-by-service", "time_series", `{"fillGaps":true,"formatTableResultForUI":false}`, []string{"builder_query"},
			func(t *testing.T, specs []map[string]any) { require.EqualValues(t, 60, specs[0]["stepInterval"]) }},
		{"request-share", "time_series", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"}, nil},
		{"error-count", "scalar", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"}, nil},
		// A top list with no saved limit shows ten rows.
		{"busiest-services", "scalar", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"},
			func(t *testing.T, specs []map[string]any) { require.EqualValues(t, 10, specs[0]["limit"]) }},
		{"error-split", "scalar", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"}, nil},
		// A table asks SigNoz to merge its queries into one set of rows.
		{"service-summary", "scalar", `{"fillGaps":false,"formatTableResultForUI":true}`, []string{"builder_query", "builder_query"},
			func(t *testing.T, specs []map[string]any) { require.EqualValues(t, 20, specs[0]["limit"]) }},
		// A logs list with no saved limit asks for the UI's first page, in a total order that ends in id.
		{"recent-errors", "raw", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"},
			func(t *testing.T, specs []map[string]any) {
				require.EqualValues(t, 25, specs[0]["limit"])
				require.EqualValues(t, 0, specs[0]["offset"])
				requireJSONEqual(t, `[{"key":{"name":"timestamp"},"direction":"desc"},{"key":{"name":"id"},"direction":"desc"}]`, specs[0]["order"])
			}},
		// A traces list keeps its saved limit and order.
		{"slow-spans", "raw", `{"fillGaps":false,"formatTableResultForUI":false}`, []string{"builder_query"},
			func(t *testing.T, specs []map[string]any) {
				require.EqualValues(t, 10, specs[0]["limit"])
				require.NotContains(t, specs[0], "offset")
				requireJSONEqual(t, `[{"key":{"name":"duration_nano"},"direction":"desc"}]`, specs[0]["order"])
			}},
	}
	for _, tc := range tests {
		t.Run(tc.panel, func(t *testing.T) {
			_, server, bodies := panelCatalog(t)

			result := queryPanel(t, server, panelArguments(tc.panel, `"start":1796575980000,"end":1796579580000`))

			require.False(t, result.IsError, allTextBlocks(result))
			require.Len(t, *bodies, 1)
			body := (*bodies)[0]
			require.Equal(t, tc.wantRequestType, body["requestType"])
			require.EqualValues(t, 1796575980000, body["start"])
			require.EqualValues(t, 1796579580000, body["end"])
			requireJSONEqual(t, tc.wantFormat, body["formatOptions"])
			requireJSONEqual(t, allServices, body["variables"].(map[string]any)["service"])

			queries := body["compositeQuery"].(map[string]any)["queries"].([]any)
			var types []string
			var specs []map[string]any
			for _, query := range queries {
				envelope := query.(map[string]any)
				types = append(types, envelope["type"].(string))
				specs = append(specs, envelope["spec"].(map[string]any))
			}
			require.Equal(t, tc.wantEnvelopes, types)
			// The saved query goes out as stored: its filter still names the variable for SigNoz to fill.
			require.Equal(t, savedPanelFilter(t, tc.panel), specs[0]["filter"].(map[string]any)["expression"])
			if tc.check != nil {
				tc.check(t, specs)
			}
		})
	}
}

// The result names the panel that was drawn and carries the request that ran
// beside SigNoz's answer, so a model can read the numbers and run the query
// again, and the view can name what it draws.
func TestQueryPanel_ReturnsThePanelTheRequestAndSigNozsResult(t *testing.T) {
	_, server, bodies := panelCatalog(t)

	// The dashboard link is built on the SigNoz URL of the request's tenant.
	ctx := util.SetSigNozURL(testCtx(), "https://signoz.example.com")
	result := callTool(ctx, t, server, queryPanelToolName, panelArguments("Errors", `"timeRange":"6h"`))

	require.False(t, result.IsError, allTextBlocks(result))
	var payload struct {
		Dashboard struct{ ID, Title, WebURL string }
		Panel     struct {
			ID, Title, Description, Kind string
			Options                      map[string]any
		}
		Query  map[string]any
		Result json.RawMessage
		Notes  []string
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	require.Equal(t, panelDashboardID, payload.Dashboard.ID)
	require.Equal(t, "Checkout overview", payload.Dashboard.Title)
	require.Equal(t, "https://signoz.example.com/dashboard/"+panelDashboardID, payload.Dashboard.WebURL)
	// The panel was named by its title; the result gives its id.
	require.Equal(t, "error-count", payload.Panel.ID)
	require.Equal(t, "Errors", payload.Panel.Title)
	require.Equal(t, "signoz/NumberPanel", payload.Panel.Kind)
	requireJSONEqual(t, `{"unit":"","decimalPrecision":"0"}`, payload.Panel.Options["formatting"])
	require.JSONEq(t, panelScalarResponse, string(payload.Result))
	// The request in the result is the one SigNoz received.
	require.Equal(t, (*bodies)[0], payload.Query)
	require.EqualValues(t, 6*60*60*1000, payload.Query["end"].(float64)-payload.Query["start"].(float64))

	// The notes reach a client that reads only the structured result, and one that reads only text.
	require.NotEmpty(t, payload.Notes)
	require.Contains(t, payload.Notes[0], "window queried: ")
	require.Contains(t, allTextBlocks(result), payload.Notes[0])
	structured, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.JSONEq(t, textContent(t, result), string(structured))

	// A panel's saved description comes with it.
	described := queryPanel(t, server, panelArguments("request-rate", ""))
	require.False(t, described.IsError, allTextBlocks(described))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, described)), &payload))
	require.Equal(t, "Requests per second for each service.", payload.Panel.Description)
	// Its saved line options come as saved, for the view to draw them as the dashboard does.
	requireJSONEqual(t, `{"lineInterpolation":"step_after","lineStyle":"dashed","showPoints":true,"fillMode":"gradient","spanGaps":{"fillOnlyBelow":true,"fillLessThan":"5m"}}`, payload.Panel.Options["chartAppearance"])
}

// A variable takes the caller's value, or else the selection the dashboard
// opens with: its saved default, or every value when it allows that.
func TestQueryPanel_FillsTheDashboardsVariables(t *testing.T) {
	tests := []struct {
		name      string
		panel     string
		variables string
		// want is the variables the request carries, by name.
		want map[string]string
	}{
		{"no value given", "request-rate", ``, map[string]string{
			"service":     `{"type":"dynamic","value":"__all__"}`,
			"environment": `{"type":"text","value":"production"}`,
			"region":      `{"type":"custom","value":"us"}`,
		}},
		{"one value", "request-rate", `"variables":{"service":"payment-svc"}`, map[string]string{"service": `{"type":"dynamic","value":"payment-svc"}`}},
		{"several values", "request-rate", `"variables":{"service":["payment-svc","cart-svc"]}`, map[string]string{"service": `{"type":"dynamic","value":["payment-svc","cart-svc"]}`}},
		{"a text variable", "weekly-requests", `"variables":{"environment":"staging"}`, map[string]string{"environment": `{"type":"text","value":"staging"}`}},
		{"a variable with no default, when given", "regional-requests", `"variables":{"host":"web-1","region":"eu"}`, map[string]string{
			"host":   `{"type":"dynamic","value":"web-1"}`,
			"region": `{"type":"custom","value":"eu"}`,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, server, bodies := panelCatalog(t)

			result := queryPanel(t, server, panelArguments(tc.panel, tc.variables))

			require.False(t, result.IsError, allTextBlocks(result))
			require.Len(t, *bodies, 1)
			sent := (*bodies)[0]["variables"].(map[string]any)
			for name, want := range tc.want {
				requireJSONEqual(t, want, sent[name])
			}
			// A variable no panel query needs and nothing resolves is left out, not guessed.
			if tc.panel != "regional-requests" {
				require.NotContains(t, sent, "host")
			}
		})
	}
}

// The window is the call's when it gives one, then the panel's own saved
// range, then the default. A panel's own range that was used or replaced is
// said, because it differs from what the caller may expect.
func TestQueryPanel_ResolvesTheWindow(t *testing.T) {
	const hour = 60 * 60 * 1000
	tests := []struct {
		name       string
		panel      string
		arguments  string
		wantLength int64
		wantNote   string
	}{
		{"the default", "request-rate", ``, hour, ""},
		{"the call's range", "request-rate", `"timeRange":"6h"`, 6 * hour, ""},
		{"the panel's own range", "weekly-requests", ``, 7 * 24 * hour, "this panel is saved with its own range (last_1_week), which this call used"},
		{"the call's range over the panel's", "weekly-requests", `"timeRange":"30m"`, hour / 2, "this panel is saved with its own range (last_1_week); the range of this call replaced it"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, server, bodies := panelCatalog(t)

			result := queryPanel(t, server, panelArguments(tc.panel, tc.arguments))

			require.False(t, result.IsError, allTextBlocks(result))
			body := (*bodies)[0]
			require.EqualValues(t, tc.wantLength, body["end"].(float64)-body["start"].(float64))
			if tc.wantNote == "" {
				require.NotContains(t, allTextBlocks(result), "saved with its own range")
			} else {
				require.Contains(t, allTextBlocks(result), tc.wantNote)
			}
		})
	}
}

// The dashboard's own default range applies when neither the call nor the
// panel names one, and a custom variable with no default lists its values.
func TestQueryPanel_ReadsTheDashboardsDefaultRangeAndCustomValues(t *testing.T) {
	saved, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	changed := strings.Replace(string(saved), `"duration": ""`, `"duration": "6h"`, 1)
	changed = strings.Replace(changed, `"defaultValue": "us",`, ``, 1)
	require.NotEqual(t, string(saved), changed)
	_, server, bodies := panelCatalogWithDashboard(t, []byte(changed))

	result := queryPanel(t, server, panelArguments("request-rate", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	body := (*bodies)[0]
	require.EqualValues(t, 6*60*60*1000, body["end"].(float64)-body["start"].(float64))

	result = queryPanel(t, server, panelArguments("regional-requests", `"variables":{"host":"web-1"}`))
	require.True(t, result.IsError)
	require.Contains(t, allTextBlocks(result), `"variables.region" is required for this panel: the dashboard saves no default for it. Its values: us, eu, in`)
}

// A request that cannot be drawn is rejected before any query runs, with the
// field and the way out named.
func TestQueryPanel_RejectsWhatItCannotRun(t *testing.T) {
	tests := []struct {
		name      string
		arguments string
		wantText  string
	}{
		{"an unknown panel", panelArguments("latency", ""),
			`"panel" "latency" is neither a panel id nor a panel title of this dashboard. Its panels: "busiest-services" "Busiest services" (TopListPanel); "error-count" "Errors" (NumberPanel)`},
		{"a panel kind with no mark", panelArguments("latency-heatmap", ""),
			`"panel" "Latency heatmap" is a signoz/HeatmapPanel, which this tool does not run. It runs time series, area chart, bar chart, number, table, top list, and pie chart panels, and list panels of logs or traces`},
		{"a list panel of metrics", panelArguments("metric-list", ""),
			`"panel" "Metric samples" is a list panel whose query is not a logs or traces builder query, which the SigNoz UI does not list either. This tool runs list panels of logs or traces`},
		{"a text panel", panelArguments("notes", ""), `"panel" "About this dashboard" is a text panel, which runs no query. Read its text with signoz_get_dashboard`},
		{"a variable the dashboard does not have", panelArguments("request-rate", `"variables":{"svc":"payment-svc"}`),
			`"variables.svc" is not a variable of this dashboard. Its variables: service, environment, region, host`},
		{"a variable with no values", panelArguments("request-rate", `"variables":{"service":[]}`), `"variables.service" must name at least one value`},
		{"several values for an equality filter", panelArguments("regional-requests", `"variables":{"host":["web-1","web-2"]}`),
			`"variables.host" must have one value for this panel`},
		{"a variable that is an object", panelArguments("request-rate", `"variables":{"service":{"name":"payment-svc"}}`),
			`"variables.service" must be a string, number, or boolean, or an array of them`},
		// The UI would pick the first host it finds; the tool asks instead of guessing one.
		{"a variable the panel needs and the dashboard saves no value for", panelArguments("regional-requests", ""),
			`"variables.host" is required for this panel: the dashboard saves no default for it. Find values with signoz_get_field_values (name "host.name", signal "traces")`},
		{"no panel", `{"dashboardId":"` + panelDashboardID + `"}`, `"panel"`},
		{"no dashboard", `{"panel":"Errors"}`, `"dashboardId"`},
		{"an end with no start", panelArguments("request-rate", `"end":1796579580000`), `start`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, server, bodies := panelCatalog(t)

			result := queryPanel(t, server, tc.arguments)

			require.True(t, result.IsError, allTextBlocks(result))
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			require.Contains(t, textContent(t, result), tc.wantText)
			require.Empty(t, *bodies, "a panel that cannot be drawn reached SigNoz")
		})
	}
}

// SigNoz's own errors come back with their code: a dashboard that does not
// exist, and a query SigNoz refuses.
func TestQueryPanel_KeepsSigNozsErrors(t *testing.T) {
	t.Run("an unknown dashboard", func(t *testing.T) {
		_, server, bodies := panelCatalog(t)

		result := queryPanel(t, server, `{"dashboardId":"019b1e3a-0000-7000-8000-000000000000","panel":"Errors"}`)

		require.True(t, result.IsError)
		require.Equal(t, CodeNotFound, resultCode(t, result))
		require.Empty(t, *bodies)
	})

	t.Run("a query SigNoz refuses", func(t *testing.T) {
		dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
		require.NoError(t, err)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodGet {
				_, _ = w.Write(dashboard)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":"error","error":{"code":"invalid_input","message":"unknown function boom()"}}`))
		}))
		t.Cleanup(upstream.Close)
		h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "test-api-key", "SIGNOZ-API-KEY", nil))
		server := newMCPTestServer()
		h.RegisterAllToolHandlers(server)

		result := queryPanel(t, server, panelArguments("Errors", ""))

		require.True(t, result.IsError)
		require.Equal(t, CodeValidationFailed, resultCode(t, result))
		require.Contains(t, textContent(t, result), "unknown function boom()")
	})
}

// A legend uses group labels. Only an actual query reference should require
// a value for a variable with no saved selection.
func TestQueryPanel_UsesOnlyVariablesReferencedByTheQuery(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	saved, err := decodeSavedDashboard(dashboard)
	require.NoError(t, err)
	plugin := &saved.Spec.Panels["request-rate"].Spec.Queries[0].Spec.Plugin
	plugin.Spec = bytes.Replace(plugin.Spec, []byte(`"disabled": false`), []byte(`"legend": "{{host.name}}", "disabled": false`), 1)
	plugin.Spec = bytes.Replace(plugin.Spec, []byte(`"service.name"`), []byte(`"host.name"`), 1)
	plugin.Spec = bytes.Replace(plugin.Spec, []byte(`"service.name IN $service"`), []byte(`"service.name NOT IN ($service)"`), 1)
	withLegend, err := json.Marshal(saved)
	require.NoError(t, err)
	_, server, bodies := panelCatalogWithDashboard(t, withLegend)
	result := queryPanel(t, server, panelArguments("request-rate", `"variables":{"service":["cart","checkout"]}`))
	require.False(t, result.IsError, allTextBlocks(result))
	_, query := sentEnvelope(t, (*bodies)[0])
	spec := query["spec"].(map[string]any)
	require.Equal(t, "{{host.name}}", spec["legend"])
	requireJSONEqual(t, `{"expression":"service.name NOT IN ($service)"}`, spec["filter"])
	variables := (*bodies)[0]["variables"].(map[string]any)
	require.NotContains(t, variables, "host")
	requireJSONEqual(t, `{"type":"dynamic","value":["cart","checkout"]}`, variables["service"])

	t.Run("a saved selection must fit every comparison", func(t *testing.T) {
		saved.Spec.Variables[0].Spec.DefaultValue = []any{"cart", "checkout"}
		plugin.Spec = bytes.Replace(plugin.Spec, []byte(`service.name NOT IN ($service)`),
			[]byte(`peer.service = $service AND service.name NOT IN ($service)`), 1)
		encoded, err := json.Marshal(saved)
		require.NoError(t, err)
		_, server, bodies := panelCatalogWithDashboard(t, encoded)
		result := queryPanel(t, server, panelArguments("request-rate", ""))
		require.Equal(t, CodeValidationFailed, resultCode(t, result))
		require.Contains(t, textContent(t, result), "variables.service")
		require.Empty(t, *bodies)
	})

	for kind, spec := range map[string]string{
		"signoz/PromQLQuery":   `{"name":"A","query":"up{instance=\"{{host}}\"}"}`,
		"signoz/ClickHouseSQL": `{"name":"A","query":"SELECT {{.host}} AS host"}`,
	} {
		t.Run(kind, func(t *testing.T) {
			plugin.Kind = kind
			plugin.Spec = json.RawMessage(spec)
			encoded, err := json.Marshal(saved)
			require.NoError(t, err)
			_, server, bodies := panelCatalogWithDashboard(t, encoded)
			result := queryPanel(t, server, panelArguments("request-rate", ""))
			require.True(t, result.IsError, allTextBlocks(result))
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			require.Contains(t, textContent(t, result), "variables.host")
			require.Empty(t, *bodies)
		})
	}
}

func TestQueryPanel_WarnsWhenSavedOptionsCannotBeRead(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	unreadable := bytes.Replace(dashboard, []byte(`"fillSpans": false`), []byte(`"fillSpans": "invalid"`), 1)
	h, server, bodies := panelCatalogWithDashboard(t, unreadable)
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))

	result := queryPanel(t, server, panelArguments("request-rate", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	require.Equal(t, false, (*bodies)[0]["formatOptions"].(map[string]any)["fillGaps"])
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "fillSpans")
}

// An unset variable still needs a warning when a shorter name is defined.
func TestQueryPanel_SaysWhenAFilterNamesAVariableNobodySet(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	orphaned := bytes.Replace(dashboard, []byte(`"name": "service",`), []byte(`"name": "serv",`), 1)
	h, server, _ := panelCatalogWithDashboard(t, orphaned)
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))

	result := queryPanel(t, server, panelArguments("request-rate", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	require.Contains(t, allTextBlocks(result), "the panel's filter refers to $service, which this request gave no value for")
	require.Contains(t, logs.String(), panelUnknownReferenceMarker)

	// A dashboard whose variables are all declared gets neither.
	logs.Reset()
	h, declared, _ := panelCatalog(t)
	h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	valid := queryPanel(t, declared, panelArguments("request-rate", ""))
	require.False(t, valid.IsError, allTextBlocks(valid))
	require.NotContains(t, allTextBlocks(valid), "refers to $")
	require.NotContains(t, logs.String(), panelUnknownReferenceMarker)
}

// A client that declared its capabilities without MCP Apps draws nothing, so
// the model is told not to promise a chart.
func TestQueryPanel_SaysWhenTheClientShowsNoChart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		support  mcpapps.Support
		wantNote bool
	}{
		{"capabilities without MCP Apps", mcpapps.SupportAbsent, true},
		{"no capabilities on the request", mcpapps.SupportUnknown, false},
		{"MCP Apps declared", mcpapps.SupportPresent, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := panelCatalog(t)
			request := makeToolRequest(queryPanelToolName, map[string]any{"dashboardId": panelDashboardID, "panel": "Errors"})

			result, err := h.handleQueryPanel(mcpapps.WithSupport(testCtx(), tc.support), request)

			require.NoError(t, err)
			require.False(t, result.IsError, allTextBlocks(result))
			require.Equal(t, tc.wantNote, strings.Contains(allTextBlocks(result), chartNotShownNote))
		})
	}
}

// The step of a bar chart follows the window, as it does in the SigNoz UI, so
// a week of bars is not ten thousand of them.
func TestQueryPanel_BarChartStepFollowsTheWindow(t *testing.T) {
	for _, tc := range []struct {
		timeRange string
		wantStep  int
	}{
		{"30m", 60},
		{"1h", 60},
		{"3h", 120},
		{"5h", 180},
		{"1d", 1200},
		{"1w", 7800},
	} {
		t.Run(tc.timeRange, func(t *testing.T) {
			_, server, bodies := panelCatalog(t)

			result := queryPanel(t, server, panelArguments("requests-by-service", `"timeRange":"`+tc.timeRange+`"`))

			require.False(t, result.IsError, allTextBlocks(result))
			_, envelope := sentEnvelope(t, (*bodies)[0])
			require.EqualValues(t, tc.wantStep, envelope["spec"].(map[string]any)["stepInterval"])
		})
	}
}

// recentErrorsFilter is the saved filter of the test dashboard's logs list, where a test changes its query.
const recentErrorsFilter = `"expression": "service.name IN $service AND severity_text = 'ERROR'"
                      },`

// A list panel's rows are bounded as signoz_get_trace_details bounds a list:
// long values cut with a marker, and only the rows that fit the size limit.
// The result says how many came back and gives one way to the next ones:
// signoz_execute_builder_query with the result's query from nextOffset.
// SigNoz's own cursor would start after the last row it returned, past the
// rows the result left out, so it is not passed on.
func TestQueryPanel_ListPanelRowsStayWithinTheSizeLimit(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	// A saved limit of 100 rows, more than fit.
	dashboard = bytes.Replace(dashboard, []byte(recentErrorsFilter), []byte(recentErrorsFilter+`
                      "limit": 100,`), 1)
	long := strings.Repeat("stack frame at checkout.Charge(payment.go:42) ", 50)
	var rows []string
	for i := range 100 {
		rows = append(rows, fmt.Sprintf(`{"timestamp":"2026-12-06T16:58:00Z","data":{"id":"%03d","body":%q,"severity_text":"ERROR","resources_string":{"service.name":"payment-svc"},"attributes_string":{"exception.stacktrace":%q}}}`, i, long, long))
	}
	raw := `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"eyJ0cyI6MTc5NjU3NjI4MDAwMH0","rows":[` + strings.Join(rows, ",") + `]}]}}}`
	_, server, bodies := panelCatalogAnswering(t, dashboard, raw)

	// A client without MCP Apps adds a note; the size limit holds with it.
	result := callTool(mcpapps.WithSupport(testCtx(), mcpapps.SupportAbsent), t, server, queryPanelToolName, panelArguments("recent-errors", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	var payload struct {
		Query  map[string]any
		Result struct {
			Data struct {
				Data struct {
					Results []map[string]any
				}
			}
		}
		Pagination struct {
			HasMore                                    bool
			RowsReturned, RowsShown, Limit, NextOffset int
		}
		TruncatedFieldCount int
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	shown := payload.Pagination.RowsShown
	require.Equal(t, 100, payload.Pagination.RowsReturned)
	require.Less(t, shown, 100)
	require.Positive(t, shown)
	listed := payload.Result.Data.Data.Results[0]
	require.Len(t, listed["rows"], shown)
	require.NotContains(t, listed, "nextCursor", "SigNoz's cursor skips the rows the result left out")
	require.Equal(t, shown, payload.Pagination.NextOffset)
	require.True(t, payload.Pagination.HasMore)
	body := listed["rows"].([]any)[0].(map[string]any)["data"].(map[string]any)["body"].(string)
	require.True(t, strings.HasSuffix(body, fmt.Sprintf("… [cut: %d characters]", len(long))), body)
	require.LessOrEqual(t, len([]rune(body)), 500)
	// Only the body is a column of the panel; the stack trace is not in its rows to be cut.
	require.Equal(t, shown, payload.TruncatedFieldCount)
	notes := strings.Join(structuredNotes(t, result), "\n")
	require.Contains(t, notes, fmt.Sprintf("SigNoz returned 100 rows; the first %d fit this result's size limit.", shown))
	require.Contains(t, notes, fmt.Sprintf("More rows may exist. To read them, call signoz_execute_builder_query with this result's query, its compositeQuery.queries[0].spec.offset set to pagination.nextOffset (%d). That call returns whole records, every field of each, often over 1,000 characters a record; to read only the panel's columns, also set compositeQuery.queries[0].spec.selectFields to panel.options.selectFields.", shown))
	require.NotContains(t, notes, "signoz_search_logs")
	require.Contains(t, notes, "Values over 500 characters are cut")
	require.Contains(t, notes, traceNotShownNote[:40])

	// The next rows: the result's query with the offset it names, which keeps the panel's order, window, and
	// variables, and the panel's columns as its selectFields, so SigNoz returns only those.
	rendered := (*bodies)[0]
	require.NotContains(t, rendered["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"], "selectFields", "the panel's own request asks for whole records, as the UI's does")
	var panel struct {
		Panel struct {
			Options struct {
				SelectFields []any `json:"selectFields"`
			} `json:"options"`
		} `json:"panel"`
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &panel))
	require.Len(t, panel.Panel.Options.SelectFields, 4, "the test dashboard's logs list saves four columns")
	next := payload.Query
	nextSpec := next["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	nextSpec["offset"] = payload.Pagination.NextOffset
	nextSpec["selectFields"] = panel.Panel.Options.SelectFields
	*bodies = nil
	read := callTool(testCtx(), t, server, builderQueryTool, `{"query":`+mustJSON(t, next)+`}`)
	require.False(t, read.IsError, allTextBlocks(read))
	spec := func(body map[string]any) map[string]any {
		return body["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	}
	sent := spec((*bodies)[0])
	require.EqualValues(t, shown, sent["offset"])
	require.EqualValues(t, 100, sent["limit"])
	requireJSONEqual(t, `[{"name":"timestamp","fieldContext":"log","fieldDataType":"string","signal":"logs"},{"name":"service.name","fieldContext":"resource","fieldDataType":"string","signal":"logs"},{"name":"severity_text","fieldContext":"log","fieldDataType":"string","signal":"logs"},{"name":"body","fieldContext":"log","fieldDataType":"string","signal":"logs"}]`, sent["selectFields"])
	require.Equal(t, spec(rendered)["order"], sent["order"])
	require.Equal(t, rendered["variables"], (*bodies)[0]["variables"])
	require.Equal(t, []any{rendered["start"], rendered["end"]}, []any{(*bodies)[0]["start"], (*bodies)[0]["end"]})
}

// The rows are fitted against the finished result, notes included, which a
// client reads twice (in structured content and as text). A note that repeats
// long input, here the panel's column names, costs rows, never the limit.
func TestQueryPanel_ListPanelStaysWithinTheSizeLimitWithItsNotes(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	dashboard = bytes.Replace(dashboard, []byte(recentErrorsFilter), []byte(recentErrorsFilter+`
                      "limit": 100,`), 1)
	var columns []map[string]any
	for i := range 8 {
		columns = append(columns, map[string]any{"name": fmt.Sprintf("app.%d.%s", i, strings.Repeat("k", 500)), "fieldContext": "attribute", "signal": "logs"})
	}
	columns = append(columns, map[string]any{"name": "body", "fieldContext": "log", "signal": "logs"})
	start := bytes.Index(dashboard, []byte(`"kind": "signoz/ListPanel",`))
	end := bytes.Index(dashboard[start:], []byte(`"queries"`))
	require.Positive(t, end, "the test dashboard's logs list moved")
	longColumns := slices.Concat(dashboard[:start], []byte(`"kind": "signoz/ListPanel", "spec": {"selectFields": `+mustJSON(t, columns)+`}}, `), dashboard[start+end:])
	var rows []string
	for i := range 100 {
		rows = append(rows, fmt.Sprintf(`{"timestamp":"2026-12-06T16:58:00Z","data":{"id":"%03d","body":%q}}`, i, strings.Repeat("payment declined by issuer ", 30)))
	}
	raw := `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"","rows":[` + strings.Join(rows, ",") + `]}]}}}`
	_, server, _ := panelCatalogAnswering(t, longColumns, raw)

	result := queryPanel(t, server, panelArguments("recent-errors", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit, "the notes pushed the result over the limit")
	require.Contains(t, allTextBlocks(result), "Each row holds the panel's columns (app.0.")
	require.Contains(t, allTextBlocks(result), " and the record's id and timestamp, not the whole record.")
	var payload struct {
		Result struct {
			Data struct {
				Data struct {
					Results []struct{ Rows []any }
				}
			}
		}
		Pagination struct{ RowsShown, NextOffset int }
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	require.Positive(t, payload.Pagination.RowsShown)
	require.Len(t, payload.Result.Data.Data.Results[0].Rows, payload.Pagination.RowsShown, "the rows counted as shown are in the result")
	require.Equal(t, payload.Pagination.RowsShown, payload.Pagination.NextOffset)
}

// A row holds the panel's saved columns, as the SigNoz UI shows them after it
// lifts each map of the record one level, with the fields that name the record
// and say when it happened. The request SigNoz receives is the panel's query
// as saved, without the columns, and the result keeps it to read whole records.
func TestQueryPanel_ListPanelRowsHoldThePanelsColumns(t *testing.T) {
	// One log record with 96 attributes of 620 characters, which did not fit a result whole.
	// The record's own fields win over an attribute of the same name: an attribute named id does not name the record.
	attributes := map[string]string{"service.name": "attribute-svc", "id": "invoice-123", "timestamp": "yesterday", "body": "an attribute"}
	for i := range 96 {
		attributes[fmt.Sprintf("attr.%02d", i)] = strings.Repeat("x", 620)
	}
	row := map[string]any{"timestamp": "2026-12-06T16:58:00Z", "data": map[string]any{
		"id": "0001", "timestamp": 1796576280000000000, "body": "card declined", "severity_text": "ERROR", "trace_id": "4bf92f35",
		// When two maps name one field, the later map in name order wins, as SigNoz writes a record's keys in name order.
		"resources_string": map[string]any{"service.name": "payment-svc"}, "attributes_string": attributes,
	}}
	raw := `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"","rows":[` + mustJSON(t, row) + `]}]}}}`
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	_, server, bodies := panelCatalogAnswering(t, dashboard, raw)

	result := queryPanel(t, server, panelArguments("recent-errors", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	require.LessOrEqual(t, traceResultSize(result), traceResultLimit)
	var payload struct {
		Query  map[string]any
		Result struct {
			Data struct {
				Data struct {
					Results []struct{ Rows []map[string]any }
				}
			}
		}
		Pagination map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	requireJSONEqual(t, `{"timestamp":"2026-12-06T16:58:00Z","data":{"id":"0001","timestamp":1796576280000000000,"service.name":"payment-svc","severity_text":"ERROR","body":"card declined"}}`, payload.Result.Data.Data.Results[0].Rows[0])
	requireJSONEqual(t, `{"hasMore":false,"rowsReturned":1,"rowsShown":1,"limit":25}`, payload.Pagination)
	require.NotContains(t, (*bodies)[0]["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"], "selectFields")
	require.Equal(t, (*bodies)[0], payload.Query)
	require.Contains(t, structuredNotes(t, result), "Each row holds the panel's columns (timestamp, service.name, severity_text, body) and the record's id, not the whole record. signoz_execute_builder_query with this result's query returns whole records, every field of each, often over 1,000 characters a record; to read only the panel's columns, also set compositeQuery.queries[0].spec.selectFields to panel.options.selectFields.")

	// A panel whose saved query selects its own fields: the query returns those fields, not whole records.
	selecting := bytes.Replace(dashboard, []byte(recentErrorsFilter), []byte(recentErrorsFilter+`
                      "selectFields": [{"name": "body"}, {"name": "severity_text"}],`), 1)
	require.NotEqual(t, dashboard, selecting, "the test dashboard's logs list moved")
	_, selected, sentSelect := panelCatalogAnswering(t, selecting, raw)
	result = queryPanel(t, selected, panelArguments("recent-errors", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	requireJSONEqual(t, `[{"name":"body"},{"name":"severity_text"}]`, (*sentSelect)[0]["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)["selectFields"])
	require.Contains(t, structuredNotes(t, result), "Each row holds the panel's columns (timestamp, service.name, severity_text, body) and the record's id, not the whole record. signoz_execute_builder_query with this result's query returns only the fields its compositeQuery.queries[0].spec.selectFields names.")

	// A traces list keeps its spans' trace and span ids, and a span's name is not its scope's.
	spans := `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"","rows":[{"timestamp":"2026-12-06T16:58:00Z","data":{"trace_id":"4bf92f35","span_id":"00f067aa","name":"POST /charge","duration_nano":250000000,"kind_string":"Server","http_method":"POST","resources_string":{"service.name":"payment-svc"},"response_status_code":"402","attributes_string":{"http.request.body":"{}"},"scope":{"name":"payment-lib"}}}]}]}}}`
	_, traced, _ := panelCatalogAnswering(t, dashboard, spans)
	result = queryPanel(t, traced, panelArguments("slow-spans", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	requireJSONEqual(t, `{"timestamp":"2026-12-06T16:58:00Z","data":{"trace_id":"4bf92f35","span_id":"00f067aa","timestamp":"2026-12-06T16:58:00Z","service.name":"payment-svc","name":"POST /charge","duration_nano":250000000,"response_status_code":"402"}}`, payload.Result.Data.Data.Results[0].Rows[0])
	require.Contains(t, structuredNotes(t, result), "Each row holds the panel's columns (service.name, name, duration_nano, response_status_code) and the span's trace_id, span_id, and timestamp, not the whole record. signoz_execute_builder_query with this result's query returns whole records, every field of each, often over 1,000 characters a record; to read only the panel's columns, also set compositeQuery.queries[0].spec.selectFields to panel.options.selectFields.")

	// Columns saved under the legacy trace names SigNoz renamed (its migration of saved views maps them)
	// are read from the current names, and keep the saved name, so the row has what the panel lists.
	legacy := dashboard
	for _, rename := range [][2]string{
		{`"name": "service.name",
                    "fieldContext": "resource",
                    "fieldDataType": "string",
                    "signal": "traces"`, `"name": "serviceName",
                    "fieldContext": "resource",
                    "fieldDataType": "string",
                    "signal": "traces"`},
		{`"name": "duration_nano",
                    "fieldContext": "span"`, `"name": "durationNano",
                    "fieldContext": "span"`},
		{`"name": "response_status_code",`, `"name": "responseStatusCode",`},
		{`"name": "name",
                    "fieldContext": "span",`, `"name": "httpMethod",
                    "fieldContext": "span",`},
	} {
		renamed := bytes.Replace(legacy, []byte(rename[0]), []byte(rename[1]), 1)
		require.NotEqual(t, legacy, renamed, "the test dashboard's traces list moved: %s", rename[0])
		legacy = renamed
	}
	_, old, _ := panelCatalogAnswering(t, legacy, spans)
	result = queryPanel(t, old, panelArguments("slow-spans", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	requireJSONEqual(t, `{"timestamp":"2026-12-06T16:58:00Z","data":{"trace_id":"4bf92f35","span_id":"00f067aa","timestamp":"2026-12-06T16:58:00Z","serviceName":"payment-svc","httpMethod":"POST","durationNano":250000000,"responseStatusCode":"402"}}`, payload.Result.Data.Data.Results[0].Rows[0])
	require.Contains(t, allTextBlocks(result), "Each row holds the panel's columns (serviceName, httpMethod, durationNano, responseStatusCode)")
}

// A list panel that saves no columns shows whole records. One too long to fit
// the result by itself is shown as a preview: its values cut shorter and then
// fields left out, the record's id and timestamp last, with the count in
// pagination and the call that returns it whole.
func TestQueryPanel_ListPanelShowsAFirstRowTooLongForTheResultAsAPreview(t *testing.T) {
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	start := bytes.Index(dashboard, []byte(`"kind": "signoz/ListPanel",`))
	end := bytes.Index(dashboard[start:], []byte(`"queries"`))
	require.Positive(t, end, "the test dashboard's logs list moved")
	noColumns := slices.Concat(dashboard[:start], []byte(`"kind": "signoz/ListPanel", "spec": {}}, `), dashboard[start+end:])
	for _, tc := range []struct {
		name       string
		attributes int
	}{
		{"values cut shorter", 96},
		{"fields left out", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attributes := map[string]string{}
			for i := range tc.attributes {
				attributes[fmt.Sprintf("attr.%03d", i)] = strings.Repeat("x", 620)
			}
			row := map[string]any{"timestamp": "2026-12-06T16:58:00Z", "data": map[string]any{"id": "0001", "timestamp": 1796576280000000000, "body": "card declined", "attributes_string": attributes}}
			raw := `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","nextCursor":"","rows":[` + mustJSON(t, row) + `]}]}}}`
			_, server, _ := panelCatalogAnswering(t, noColumns, raw)

			result := queryPanel(t, server, panelArguments("recent-errors", ""))

			require.False(t, result.IsError, allTextBlocks(result))
			require.LessOrEqual(t, traceResultSize(result), traceResultLimit, "the first row is held to the size limit too")
			var payload struct {
				Result struct {
					Data struct {
						Data struct {
							Results []struct{ Rows []map[string]any }
						}
					}
				}
				Pagination struct {
					RowsShown, FirstRowOmittedFields int
				}
			}
			require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
			require.Equal(t, 1, payload.Pagination.RowsShown)
			shown := payload.Result.Data.Data.Results[0].Rows[0]["data"].(map[string]any)
			require.Equal(t, "0001", shown["id"])
			require.EqualValues(t, 1796576280000000000, shown["timestamp"])
			attributesShown, _ := shown["attributes_string"].(map[string]any)
			fieldsShown := len(shown) - 1 + len(attributesShown)
			require.Equal(t, 3+tc.attributes, fieldsShown+payload.Pagination.FirstRowOmittedFields, "every field is shown or counted as left out")
			notes := strings.Join(structuredNotes(t, result), "\n")
			require.Contains(t, notes, "The first row is too long to show whole: its values are cut to ")
			require.Contains(t, notes, "signoz_execute_builder_query with this result's query returns it whole.")
			// A cut value keeps the length SigNoz returned, not that of an earlier cut.
			for name, value := range attributesShown {
				require.True(t, strings.HasSuffix(value.(string), "… [cut: 620 characters]"), "%s: %s", name, value)
			}
			require.Contains(t, notes, "attr.000 (620 characters)")
			if payload.Pagination.FirstRowOmittedFields > 0 {
				require.Contains(t, notes, fmt.Sprintf("and %d of its fields are left out (pagination.firstRowOmittedFields)", payload.Pagination.FirstRowOmittedFields))
			}
		})
	}
}

// A list that fits says how many rows came back, and that the panel's query asked for no more.
func TestQueryPanel_ListPanelSaysHowManyRowsCameBack(t *testing.T) {
	_, server, _ := panelCatalog(t)

	result := queryPanel(t, server, panelArguments("slow-spans", ""))

	require.False(t, result.IsError, allTextBlocks(result))
	var payload struct {
		Pagination map[string]any
	}
	require.NoError(t, json.Unmarshal([]byte(textContent(t, result)), &payload))
	requireJSONEqual(t, `{"hasMore":false,"rowsReturned":2,"rowsShown":2,"limit":10}`, payload.Pagination)
	require.Contains(t, structuredNotes(t, result), "SigNoz returned 2 rows; the panel's query asks for at most 10.")
	require.NotContains(t, allTextBlocks(result), "More rows may exist")

	// A saved limit past the cap is read as the cap, and said.
	dashboard, err := os.ReadFile("testdata/query_panel_dashboard.json")
	require.NoError(t, err)
	_, capped, bodies := panelCatalogWithDashboard(t, bytes.Replace(dashboard, []byte(`"limit": 10,`), []byte(`"limit": 500,`), 1))
	result = queryPanel(t, capped, panelArguments("slow-spans", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	spec := (*bodies)[0]["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)
	require.EqualValues(t, 100, spec["limit"])
	require.Contains(t, structuredNotes(t, result), "The panel's query saves a limit of 500 rows; this tool reads at most 100.")

	// A full page with no dashboard variables still names one next call, never a search tool's: a search
	// over the panel's filter starts at the newest row, whatever the panel's order and offset.
	unfiltered := bytes.Replace(bytes.Replace(dashboard, []byte(`"limit": 10,`), []byte(`"limit": 2,`), 1), []byte(`"expression": "service.name IN $service"
                      },
                      "order"`), []byte(`"expression": "duration_nano > 100"
                      },
                      "order"`), 1)
	require.NotEqual(t, dashboard, unfiltered, "the test dashboard's traces list moved")
	_, full, _ := panelCatalogWithDashboard(t, unfiltered)
	result = queryPanel(t, full, panelArguments("slow-spans", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	notes := strings.Join(structuredNotes(t, result), "\n")
	require.Contains(t, notes, "More rows may exist. To read them, call signoz_execute_builder_query with this result's query, its compositeQuery.queries[0].spec.offset set to pagination.nextOffset (2).")
	require.NotContains(t, notes, "signoz_search_")

	// A logs list that saves its own order gets id after it, in the same direction, as the UI sends it.
	ordered := bytes.Replace(dashboard, []byte(`"expression": "service.name IN $service AND severity_text = 'ERROR'"
                      },`), []byte(`"expression": "service.name IN $service AND severity_text = 'ERROR'"
                      },
                      "order": [{"key": {"name": "severity_text"}, "direction": "asc"}],`), 1)
	require.NotEqual(t, dashboard, ordered, "the test dashboard's logs list moved")
	_, sorted, sent := panelCatalogWithDashboard(t, ordered)
	result = queryPanel(t, sorted, panelArguments("recent-errors", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	order := (*sent)[0]["compositeQuery"].(map[string]any)["queries"].([]any)[0].(map[string]any)["spec"].(map[string]any)["order"]
	requireJSONEqual(t, `[{"key":{"name":"severity_text"},"direction":"asc"},{"key":{"name":"id"},"direction":"asc"}]`, order)

	// Rows SigNoz keeps under another key are not an empty list: the result says so, and the server logs it.
	h, moved, _ := panelCatalogAnswering(t, dashboard, `{"status":"success","data":{"type":"raw","meta":{},"data":{"results":[{"queryName":"A","items":[]}]}}}`)
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	result = queryPanel(t, moved, panelArguments("slow-spans", ""))
	require.False(t, result.IsError, allTextBlocks(result))
	require.NotContains(t, allTextBlocks(result), "SigNoz returned no rows")
	require.Contains(t, structuredNotes(t, result), "This list panel's result does not hold its rows where SigNoz's raw result keeps them, so this tool cannot say how many came back.")
	require.Contains(t, logs.String(), panelRowsDriftMarker)
}
