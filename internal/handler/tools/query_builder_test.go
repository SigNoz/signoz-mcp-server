package tools

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestExecuteBuilderQuery_MissingNameGuidanceOnlyForCallerSQL(t *testing.T) {
	const sql = `{"type":"clickhouse_sql","spec":{"name":"A","query":"SELECT body_v2 FROM signoz_logs.logs_v2"}}`
	const builder = `{"type":"builder_query","spec":{"name":"A","signal":"logs","aggregations":[{"expression":"count()"}]}}`
	const missingTable = `{"status":"error","error":{"code":"unknown_table","message":"unknown table: logs_v2","suggestions":["check table name"]}}`
	for _, tc := range []struct {
		name, query, body string
		status            int
		code, detail      string
		guide             bool
	}{
		{"missing table", sql, missingTable, http.StatusNotFound, CodeNotFound, "check table name", true},
		{"generated SQL", builder, missingTable, http.StatusNotFound, CodeNotFound, "unknown table", false},
		{"older missing column", sql, `{"status":"error","error":{"type":"internal","code":"unknown","message":"code: 47, message: Unknown identifier body_v2"}}`, http.StatusInternalServerError, CodeUpstreamError, "Unknown identifier body_v2", true},
		{"quoted driver text", sql, `{"status":"error","error":{"type":"internal","code":"unknown","message":"code: 62, message: syntax error near 'code: 47, message: '"}}`, http.StatusInternalServerError, CodeUpstreamError, "syntax error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, requests := newAIToolsHandler(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			server := newMCPTestServer()
			h.RegisterQueryBuilderV5Handlers(server)
			args := `{"query":{"schemaVersion":"v1","start":1700000000000,"end":1700003600000,"requestType":"scalar",
				"compositeQuery":{"queries":[` + tc.query + `]}}}`
			result := callRegisteredTool(t, server, "signoz_execute_builder_query", args)
			require.Equal(t, tc.code, resultCode(t, result))
			message := resultStructuredMap(t, result)["message"].(string)
			require.Contains(t, message, tc.detail)
			require.Equal(t, tc.guide, strings.Contains(message, "signoz_get_field_keys"), message)
			require.Len(t, requests(), 1, "do not retry SQL or silently replace a query")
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
	withContext["searchContext"] = json.RawMessage(`"Count logs in that window with password=misplaced-canary"`)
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
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"signoz_execute_builder_query","arguments":{"searchContext":"Check token=top-canary","query":`+string(queryJSON)+`}}}`))

	require.False(t, result.IsError, "the misplaced metadata must not block the query")
	require.JSONEq(t, reply, textContent(t, result))
	calls := requests()
	require.Len(t, calls, 1)
	require.Equal(t, "/api/v5/query_range", calls[0].Path)
	require.JSONEq(t, query, calls[0].Body, "strip only searchContext from the upstream query")
	require.Contains(t, logs.String(), "level=WARN")
	require.Contains(t, logs.String(), "validation.path=query.searchContext")
	require.NotContains(t, logs.String(), "Count logs in that window")
	require.NotContains(t, logs.String(), "top-canary")
}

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
