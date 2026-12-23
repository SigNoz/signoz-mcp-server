package tools

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

// Both trace tools build the same filter from filter plus shortcuts; SigNoz
// binds AND tighter than OR, so an unparenthesized OR filter escapes them.
func TestTraceShortcutsComposeWithFilter(t *testing.T) {
	parsers := map[string]func(map[string]any) (string, error){
		"search": func(args map[string]any) (string, error) {
			req, err := parseSearchTracesArgs(args)
			if err != nil {
				return "", err
			}
			return req.FilterExpression, nil
		},
		"aggregate": func(args map[string]any) (string, error) {
			req, err := parseAggregateTracesArgs(mergeArgs(map[string]any{"aggregations": "count()"}, args))
			if err != nil {
				return "", err
			}
			return req.FilterExpression, nil
		},
	}
	tests := []struct {
		name string
		args map[string]any
		want string
	}{
		{
			name: "OR filter is grouped before shortcuts",
			args: map[string]any{"filter": "service.name = 'a' OR has_error = true", "service": "checkout", "error": false},
			want: "(service.name = 'a' OR has_error = true) AND resource.service.name = 'checkout' AND has_error = false",
		},
		{
			name: "standalone filter is byte-for-byte unchanged",
			args: map[string]any{"filter": " service.name = 'a' OR has_error = true "},
			want: " service.name = 'a' OR has_error = true ",
		},
		{
			name: "shortcut values are quoted literals",
			args: map[string]any{"service": `pay\ments`, "operation": "SELECT * FROM users WHERE name = 'x'"},
			want: `resource.service.name = 'pay\\ments' AND name = 'SELECT * FROM users WHERE name = \'x\''`,
		},
	}
	for parserName, parse := range parsers {
		for _, tt := range tests {
			t.Run(parserName+"/"+tt.name, func(t *testing.T) {
				got, err := parse(tt.args)
				require.NoError(t, err)
				require.Equal(t, tt.want, got)
			})
		}
	}
}

func TestTraceDurationRejectsNonScalar(t *testing.T) {
	_, err := parseSearchTracesArgs(map[string]any{"minDuration": map[string]any{"ms": 500}})
	require.EqualError(t, err, `parameter validation failed: "minDuration" must be a duration such as "500ms" or a number of nanoseconds`)
}

// SigNoz treats isRoot and isEntryPoint as filter-only scope selectors and
// returns HTTP 500 when they appear in groupBy or selectFields.
func TestTraceToolsRejectScopeSelectorsInGroupByAndSelectFields(t *testing.T) {
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamCalls.Add(1)
		_, _ = w.Write([]byte(`{"status":"success","data":{"type":"scalar","data":{"results":[]}}}`))
	}))
	defer upstream.Close()
	h := newTestHandler(signozclient.NewClient(logpkg.New("error"), upstream.URL, "k", "SIGNOZ-API-KEY", nil))
	server := newMCPTestServer()
	h.RegisterTracesHandlers(server)

	for _, tc := range []struct {
		name      string
		tool      string
		arguments string
		wantField string
	}{
		{"aggregate bare isEntryPoint", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":"service.name, isEntryPoint"}`, `"groupBy"`},
		{"aggregate array isRoot", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":["service.name","isRoot"]}`, `"groupBy"`},
		{"aggregate span prefixed", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":"span.isEntryPoint"}`, `"groupBy"`},
		{"aggregate spanfield prefixed", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":"spanfield.ISROOT"}`, `"groupBy"`},
		{"search selectFields isEntryPoint", "signoz_search_traces", `{"selectFields":["service.name","isEntryPoint"]}`, `"selectFields"`},
		{"search selectFields span.isRoot", "signoz_search_traces", `{"selectFields":"name, span.isRoot"}`, `"selectFields"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := callRegisteredTool(t, server, tc.tool, tc.arguments)
			require.True(t, result.IsError)
			require.Equal(t, CodeValidationFailed, resultCode(t, result))
			msg := resultText(t, result)
			require.Contains(t, msg, tc.wantField)
			require.Contains(t, msg, "filter-only trace scope selectors")
			require.Contains(t, msg, `"isRoot = true"`)
			require.Contains(t, msg, `"isEntryPoint = true"`)
		})
	}
	require.Zero(t, upstreamCalls.Load(), "rejected calls must not reach SigNoz")

	// Explicit attribute or resource contexts are workspace attributes, not span scope selectors.
	for _, tc := range []struct {
		name      string
		tool      string
		arguments string
	}{
		{"aggregate attribute.isEntryPoint allowed", "signoz_aggregate_traces", `{"aggregations":"count()","groupBy":"attribute.isEntryPoint"}`},
		{"search resource.isRoot allowed", "signoz_search_traces", `{"selectFields":["name","resource.isRoot"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := upstreamCalls.Load()
			result := callRegisteredTool(t, server, tc.tool, tc.arguments)
			require.False(t, result.IsError, "explicit non-span context should pass: %s", textContent(t, result))
			require.Greater(t, upstreamCalls.Load(), before, "allowed query should reach SigNoz")
		})
	}
}
