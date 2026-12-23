package tools

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

func TestExecuteBuilderQuery_ClickHouseCatalogRecovery(t *testing.T) {
	// SigNoz's SQL validator and HTTP renderer, given the SELECT below.
	const rejection = `{"status":"error","error":{"type":"invalid-input","code":"clickhouse_sql_internal_database","message":"the ClickHouse system database is not allowed in SQL queries","errors":[],"suggestions":[]}}`
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(rejection))
	})
	server := newMCPTestServer()
	h.RegisterQueryBuilderV5Handlers(server)
	const query = `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar",
		"compositeQuery":{"queries":[{"type":"clickhouse_sql","spec":{"name":"A","query":"SELECT name FROM system.columns LIMIT 1"}}]}}`
	result := callRegisteredTool(t, server, "signoz_execute_builder_query", `{"query":`+query+`}`)

	calls := requests()
	require.Len(t, calls, 1, "MCP must not retry or replace a rejected query")
	require.JSONEq(t, query, calls[0].Body)
	require.Equal(t, CodeValidationFailed, resultCode(t, result))
	fields := resultStructuredMap(t, result)
	require.Equal(t, "clickhouse_sql_internal_database", fields["upstreamCode"])
	message := resultText(t, result)
	require.Equal(t, message, fields["message"])
	require.Contains(t, message, fields["upstreamMessage"])
	for _, want := range []string{"signoz_get_field_keys", `fieldContext="log"`, `fieldContext="body"`,
		"signoz_search_logs", "signoz://dashboard/clickhouse-schema-for-traces", "physical"} {
		require.Contains(t, message, want)
	}
}

func TestUpstreamQueryError_ClickHouseRecoveryByCode(t *testing.T) {
	for _, tc := range []struct {
		code string
		want string
	}{
		{"clickhouse_sql_not_select", "signoz_get_field_keys"},
		{"clickhouse_sql_unparseable", "query.variables"},
		{"clickhouse_sql_table_function", "UNION ALL"},
		{"clickhouse_sql_reading_function", `fieldContext="resource"`},
		{"clickhouse_sql_not_single_statement", "one SELECT"},
		{"clickhouse_sql_readonly_override", "readonly"},
		{"clickhouse_sql_parser_panic", "sanitized"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			// A quoted SQL fragment can look like a Query Builder filter failure.
			body := `{"status":"error","error":{"code":"` + tc.code + `","message":"but got '~'","suggestions":["check the expression"]}}`
			err := &signozclient.HTTPStatusError{StatusCode: http.StatusBadRequest, Body: body}
			result := upstreamQueryError(err, "")
			message := resultText(t, result)
			require.Contains(t, message, tc.want)
			require.NotContains(t, message, "REGEXP")
			require.Contains(t, message, "check the expression")
			require.Equal(t, []string{"check the expression"}, resultStructuredMap(t, result)["upstreamSuggestions"])
		})
	}
}

func TestUpstreamQueryError_ClickHouseGuidanceRequiresBuilderValidationCode(t *testing.T) {
	const body = `{"status":"error","error":{"code":"clickhouse_sql_internal_database","message":"catalog unavailable"}}`
	for _, tc := range []struct {
		name   string
		status int
		body   string
		signal string
	}{
		{"dedicated tool", http.StatusBadRequest, body, "logs"},
		{"access denied", http.StatusForbidden, body, ""},
		{"unknown code", http.StatusBadRequest, `{"status":"error","error":{"code":"clickhouse_sql_unknown","message":"clickhouse_sql_internal_database"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &signozclient.HTTPStatusError{StatusCode: tc.status, Body: tc.body}
			require.Equal(t, upstreamError(err), upstreamQueryError(err, tc.signal))
		})
	}
}

func TestExecuteBuilderQuery_DropsMisplacedSearchContext(t *testing.T) {
	const query = `{
		"schemaVersion":"v1", "start":1700000000000, "end":1700003600000, "requestType":"scalar",
		"compositeQuery":{"queries":[{"type":"builder_query", "spec":{
			"name":"A", "signal":"logs", "aggregations":[{"expression":"count()"}],
			"limit":100, "order":[{"key":{"name":"count()"}, "direction":"desc"}]
		}}]}
	}`
	var withContext map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(query), &withContext))
	withContext["searchContext"] = json.RawMessage(`"Count logs in that window"`)
	queryJSON, err := json.Marshal(withContext)
	require.NoError(t, err)

	const reply = `{"status":"success","data":{"resultType":"scalar","result":[]}}`
	h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(reply))
	})
	var logs bytes.Buffer
	h.logger = slog.New(slog.NewTextHandler(&logs, nil))
	server := newMCPTestServer()
	h.RegisterQueryBuilderV5Handlers(server)
	result := callTestToolFromJSONRPC(testCtx(), t, server, json.RawMessage(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"signoz_execute_builder_query","arguments":{"query":`+string(queryJSON)+`}}}`))

	require.False(t, result.IsError, "the misplaced metadata must not block the query")
	require.JSONEq(t, reply, textContent(t, result))
	calls := requests()
	require.Len(t, calls, 1)
	require.Equal(t, "/api/v5/query_range", calls[0].Path)
	require.JSONEq(t, query, calls[0].Body, "strip only searchContext from the upstream query")
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "validation.path=query.searchContext")
	require.NotContains(t, logs.String(), "Count logs in that window")
}

// SigNoz exhausts its memory on a raw query whose start is missing or 0
// (SigNoz/nerve-pod#439), so the guard has to stop the request before it leaves.
func TestExecuteBuilderQuery_RejectsMissingStartBeforeCallingSigNoz(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { upstreamCalls.Add(1) }))
	defer upstream.Close()
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "test-api-key", "SIGNOZ-API-KEY", nil))

	for name, arguments := range map[string]string{
		"missing start": `{"query":{"end":1700003600000,"requestType":"raw","compositeQuery":{"queries":[]}}}`,
		"zero start":    `{"query":{"start":0,"end":1700003600000,"requestType":"raw","compositeQuery":{"queries":[]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			var args map[string]any
			require.NoError(t, json.Unmarshal([]byte(arguments), &args))
			result, err := h.handleExecuteBuilderQuery(testCtx(), makeToolRequest("signoz_execute_builder_query", args))
			require.NoError(t, err)
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			require.Contains(t, textContent(t, result), `"query.start" is required`)
		})
	}
	require.Zero(t, upstreamCalls.Load(), "the guard must stop the request before it reaches SigNoz")
}

func TestExecuteBuilderQuery_RejectsTraceScopeSelectorsInGroupByAndSelectFields(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[]}}`))
	}))
	defer upstream.Close()
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "k", "SIGNOZ-API-KEY", nil))
	server := newMCPTestServer()
	h.RegisterQueryBuilderV5Handlers(server)

	for _, tc := range []struct {
		name      string
		query     string
		wantField string
	}{
		{
			name:      "trace groupBy isEntryPoint",
			query:     `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"traces","aggregations":[{"expression":"count()"}],"groupBy":[{"name":"isEntryPoint","fieldContext":"span"}]}}]}}`,
			wantField: `"query.compositeQuery.queries[0].spec.groupBy"`,
		},
		{
			name:      "trace selectFields isRoot without fieldContext",
			query:     `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"raw","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"traces","selectFields":[{"name":"isRoot"}]}}]}}`,
			wantField: `"query.compositeQuery.queries[0].spec.selectFields"`,
		},
		{
			name:      "builder_ai_query groupBy isRoot with omitted signal",
			query:     `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar","compositeQuery":{"queries":[{"type":"builder_ai_query","spec":{"name":"A","aggregations":[{"expression":"count()"}],"groupBy":[{"name":"span.isRoot"}]}}]}}`,
			wantField: `"query.compositeQuery.queries[0].spec.groupBy"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := callRegisteredTool(t, server, "signoz_execute_builder_query", `{"query":`+tc.query+`}`)
			require.True(t, result.IsError)
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			msg := resultText(t, result)
			require.Contains(t, msg, tc.wantField)
			require.Contains(t, msg, "filter-only trace scope selectors")
		})
	}
	require.Zero(t, upstreamCalls.Load(), "rejected builder queries must not reach SigNoz")

	// Non-trace signals and explicit attribute context remain allowed.
	for _, tc := range []struct {
		name  string
		query string
	}{
		{
			name:  "logs groupBy isRoot allowed",
			query: `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"logs","aggregations":[{"expression":"count()"}],"groupBy":[{"name":"isRoot"}]}}]}}`,
		},
		{
			name:  "trace attribute context isEntryPoint allowed",
			query: `{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar","compositeQuery":{"queries":[{"type":"builder_query","spec":{"name":"A","signal":"traces","aggregations":[{"expression":"count()"}],"groupBy":[{"name":"isEntryPoint","fieldContext":"attribute"}]}}]}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := callRegisteredTool(t, server, "signoz_execute_builder_query", `{"query":`+tc.query+`}`)
			require.False(t, result.IsError, "unexpected error: %s", textContent(t, result))
		})
	}
	require.Equal(t, int32(2), upstreamCalls.Load())
}
