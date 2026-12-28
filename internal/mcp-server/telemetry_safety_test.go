package mcp_server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/handler/tools"
	mcpcontract "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	"github.com/SigNoz/signoz-mcp-server/internal/oauth"
	"github.com/SigNoz/signoz-mcp-server/internal/testutil/oteltest"
	"github.com/SigNoz/signoz-mcp-server/pkg/analytics/noopanalytics"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

func testServerWithTelemetry(t *testing.T, logger *slog.Logger) (*MCPServer, *sdkmetric.ManualReader, *tracetest.InMemoryExporter) {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = meterProvider.Shutdown(context.Background()) })
	meters, err := otelpkg.NewMeters(meterProvider)
	if err != nil {
		t.Fatal(err)
	}

	exporter := tracetest.NewInMemoryExporter()
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(tracerProvider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		_ = tracerProvider.Shutdown(context.Background())
	})

	cfg := &config.Config{ClientCacheSize: 1, ClientCacheTTL: time.Minute}
	return NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, noopanalytics.New(), meters), reader, exporter
}

func assertToolResultBytes(t *testing.T, result *mcp.CallToolResult) {
	t.Helper()

	server, _, exporter := testServerWithTelemetry(t, logpkg.New("error"))
	got, err := callReceiving(t, server, context.Background(), "tools/call", toolRequest("probe", `{}`), result, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != result {
		t.Fatal("receiving middleware changed the result")
	}

	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("span count = %d, want 1", len(spans))
	}
	size, ok := spanAttrValue(spans[0].Attributes, otelpkg.MCPToolResultBytesKey)
	if !ok {
		t.Fatalf("span missing %s", otelpkg.MCPToolResultBytesKey)
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := size.AsInt64(), int64(len(encoded)); got != want {
		t.Fatalf("%s = %d, want exact serialized size %d for %s", otelpkg.MCPToolResultBytesKey, got, want, encoded)
	}
}

func TestGuardrail_ToolCallSpanHasSerializedResultBytes(t *testing.T) {
	body := strings.Repeat("x", 512)
	assertToolResultBytes(t, &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: body}},
		StructuredContent: map[string]any{"body": body},
	})
}

func TestGuardrail_EmptyToolResultIncludesSerializedEnvelopeBytes(t *testing.T) {
	assertToolResultBytes(t, &mcp.CallToolResult{})
}

func TestReceivingMiddlewareKeepsClientMetadataOutOfMetricLabels(t *testing.T) {
	server, reader, _ := testServerWithTelemetry(t, logpkg.New("error"))
	clientName := strings.Repeat("c", util.CallerCorrelationHeaderMaxLen+32)
	const userAgent = "user-agent-canary/1.0"
	request := &mcp.ListToolsRequest{Extra: &mcp.RequestExtra{Header: http.Header{"User-Agent": {userAgent}, "X-Anthropic-Client": {"anthropic-client-canary"}}}, Params: &mcp.ListToolsParams{Meta: mcp.Meta{
		mcp.MetaKeyProtocolVersion: modernProtocolVersion,
		mcp.MetaKeyClientInfo: map[string]any{
			"name": clientName, "version": "2.3.4",
		},
		mcp.MetaKeyClientCapabilities: map[string]any{
			"sampling":    map[string]any{},
			"elicitation": map[string]any{},
		},
	}}}
	if _, err := callReceiving(t, server, context.Background(), "tools/list", request, &mcp.ListToolsResult{}, nil); err != nil {
		t.Fatal(err)
	}

	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &metrics); err != nil {
		t.Fatal(err)
	}
	methodCalls, found := oteltest.FindInt64SumMetric(metrics, "mcp.method.calls")
	if !found || len(methodCalls.DataPoints) != 1 {
		t.Fatalf("method calls = %#v, found=%t", methodCalls.DataPoints, found)
	}
	encoded := methodCalls.DataPoints[0].Attributes.Encoded(attribute.DefaultEncoder())
	for _, forbidden := range []string{clientName, "2.3.4", modernProtocolVersion, "sampling", "elicitation", userAgent, "anthropic-client-canary"} {
		if strings.Contains(encoded, forbidden) {
			t.Fatalf("metric attributes contain span-only client metadata %q: %s", forbidden, encoded)
		}
	}
}

func TestRequestSpansIdentifyClientsThatSendClientInfoOnlyInInitialize(t *testing.T) {
	const userAgent = "codex-mcp-client/0.48.0 (Mac OS 26.1.0; arm64)"
	tests := []struct {
		name      string
		method    string
		request   mcp.Request
		result    mcp.Result
		wantAttrs map[attribute.Key]attribute.Value
	}{
		{
			name:   "tool call without clientInfo",
			method: "tools/call",
			request: func() mcp.Request {
				request := toolRequest("probe", `{}`)
				request.Extra = &mcp.RequestExtra{Header: http.Header{"User-Agent": {userAgent}}}
				return request
			}(),
			result:    &mcp.CallToolResult{},
			wantAttrs: map[attribute.Key]attribute.Value{otelpkg.UserAgentOriginalKey: attribute.StringValue(userAgent)},
		},
		{
			name:   "tool call from a client that shares its clientInfo",
			method: "tools/call",
			request: func() mcp.Request {
				request := toolRequest("probe", `{}`)
				request.Extra = &mcp.RequestExtra{Header: http.Header{"User-Agent": {"node"}, "X-Anthropic-Client": {"cowork"}}}
				return request
			}(),
			result:    &mcp.CallToolResult{},
			wantAttrs: map[attribute.Key]attribute.Value{otelpkg.HTTPRequestHeaderAnthropicClientKey: attribute.StringSliceValue([]string{"cowork"})},
		},
		{
			name:   "initialize",
			method: "initialize",
			request: &mcp.ServerRequest[*mcp.InitializeParams]{Params: &mcp.InitializeParams{
				ClientInfo:      &mcp.Implementation{Name: "codex-mcp-client", Version: "0.48.0"},
				ProtocolVersion: "2025-06-18",
			}},
			result: &mcp.InitializeResult{},
			wantAttrs: map[attribute.Key]attribute.Value{
				otelpkg.MCPClientNameKey:    attribute.StringValue("codex-mcp-client"),
				otelpkg.MCPClientVersionKey: attribute.StringValue("0.48.0"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, _, exporter := testServerWithTelemetry(t, logpkg.New("error"))
			if _, err := callReceiving(t, server, context.Background(), tt.method, tt.request, tt.result, nil); err != nil {
				t.Fatal(err)
			}
			spans := exporter.GetSpans()
			if len(spans) != 1 {
				t.Fatalf("span count = %d, want 1", len(spans))
			}
			for key, want := range tt.wantAttrs {
				if got, ok := spanAttrValue(spans[0].Attributes, key); !ok || got != want {
					t.Fatalf("span %s = %s %s (present=%t), want %s %s", key, got.Type(), got, ok, want.Type(), want)
				}
			}
		})
	}
}

func TestToolAndAsyncTelemetryKeepOnlyRedactedSearchContext(t *testing.T) {
	var logs lockedBuffer
	server, _, exporter := testServerWithTelemetry(t, newBufferedLogger(&logs, slog.LevelDebug))
	server.analytics = &spyAnalytics{enabled: true}
	// Missing credentials make the detached identity lookup log locally.
	ctx := util.SetSigNozURL(t.Context(), "https://tenant.example.com")
	request := toolRequest("probe", `{"searchContext":"Check token=prompt-canary before deploying"}`)
	if _, err := callReceiving(t, server, ctx, "tools/call", request, &mcp.CallToolResult{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := server.WaitForAnalytics(t.Context()); err != nil {
		t.Fatal(err)
	}

	const want = "Check token=[REDACTED] before deploying"
	for _, message := range []string{"tool call finished", "analytics identity resolution failed; skipping track"} {
		record, _ := logRecordByMessage(t, &logs, message)
		if got := record["mcp.search_context"]; got != want {
			t.Errorf("%s logged context %q, want %q", message, got, want)
		}
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want the tool span", len(spans))
	}
	if got, ok := spanAttrValue(spans[0].Attributes, otelpkg.MCPSearchContextKey); !ok || got.AsString() != want {
		t.Errorf("tool span context = %q, want %q", got.AsString(), want)
	}
	if strings.Contains(logs.String(), "prompt-canary") || strings.Contains(fmt.Sprintf("%#v", spans), "prompt-canary") {
		t.Error("telemetry leaked an original searchContext value")
	}
}

func TestReceivingMiddlewareErrorLogsAreRedactedAndBounded(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		err      error
	}{
		{
			name:     "handler error",
			toolName: "probe",
			err:      errors.New(strings.Repeat("upstream failure ", 400)),
		},
		{
			name:     "unknown tool",
			toolName: strings.Repeat("untrusted-name-", 400),
			err:      &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: strings.Repeat("unknown tool ", 400)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := newBufferedLogger(&logs, slog.LevelDebug)
			cfg := &config.Config{ClientCacheSize: 1, ClientCacheTTL: time.Minute}
			server := NewMCPServer(logger, tools.NewHandler(logger, cfg), cfg, noopanalytics.New(), nil)
			arguments, err := json.Marshal(map[string]any{
				"apiKey": "secret-canary",
				"filter": strings.Repeat("x", 1024*1024+128),
			})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = callReceiving(t, server, context.Background(), "tools/call", toolRequest(tt.toolName, string(arguments)), nil, tt.err)

			methodLog, _ := logRecordByMessage(t, &logs, "mcp error")
			errorText, ok := methodLog["error"].(string)
			if !ok || len(errorText) > 4*1024 || !strings.HasSuffix(errorText, "...(truncated)") {
				t.Fatalf("bounded method error = %T len=%d", methodLog["error"], len(errorText))
			}
			terminal, _ := logRecordByMessage(t, &logs, "tool call failed")
			requestText, ok := terminal["mcp.request"].(string)
			if !ok || len(requestText) > 1024*1024 || !strings.HasSuffix(requestText, "...(truncated)") {
				t.Fatalf("bounded request = %T len=%d", terminal["mcp.request"], len(requestText))
			}
			if strings.Contains(logs.String(), "secret-canary") || !strings.Contains(requestText, "[REDACTED]") {
				t.Fatal("tool failure log did not redact the credential-shaped argument")
			}
		})
	}
}

func TestHTTPSpanNamesUseRegisteredRoutes(t *testing.T) {
	server, _, exporter := testServerWithTelemetry(t, logpkg.New("error"))
	server.config.OpenAIAppsChallengeToken = "challenge"
	handler := server.buildHTTP(server.newSDKServer()).Handler

	for _, tc := range []struct {
		method, target string
		status         int
		wantName       string
	}{
		{"POST", "/mcp", http.StatusUnauthorized, "HTTP POST /mcp"},
		{"HEAD", "/.well-known/openai-apps-challenge", http.StatusOK, "HTTP HEAD /.well-known/openai-apps-challenge"},
		{"GET", "/missing/42", http.StatusNotFound, "HTTP GET"},
		{"GET", "//missing/43", http.StatusTemporaryRedirect, "HTTP GET"},
		{"GET", "//livez", http.StatusTemporaryRedirect, "HTTP GET /livez"},
		{"CUSTOM", "/livez", http.StatusOK, "HTTP _OTHER /livez"},
	} {
		exporter.Reset()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(tc.method, tc.target, nil))
		if w.Code != tc.status {
			t.Fatalf("%s %s returned %d, want %d", tc.method, tc.target, w.Code, tc.status)
		}
		var got string
		for _, span := range exporter.GetSpans() {
			if !span.Parent.IsValid() {
				got = span.Name
			}
		}
		if got != tc.wantName {
			t.Errorf("%s %s span name = %q, want %q", tc.method, tc.target, got, tc.wantName)
		}
	}
}

func TestProductionHTTPFailureLogsOmitArgumentAndHeaderSecrets(t *testing.T) {
	for _, tt := range []struct {
		name       string
		handler    mcpcontract.ToolHandlerFunc
		wantStatus int
	}{
		{
			name: "coded result",
			handler: func(context.Context, mcpcontract.CallToolRequest) (*mcpcontract.CallToolResult, error) {
				result := mcpcontract.NewToolResultError("denied")
				result.StructuredContent = map[string]any{"code": tools.CodePermissionDenied}
				return result, nil
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "Go error",
			handler: func(context.Context, mcpcontract.CallToolRequest) (*mcpcontract.CallToolResult, error) {
				return nil, errors.New("handler failed")
			},
			wantStatus: http.StatusOK,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs lockedBuffer
			logger := newBufferedLogger(&logs, slog.LevelDebug)
			cfg := &config.Config{
				URL:             "https://tenant.example.com",
				APIKey:          "test-key",
				ClientCacheSize: 1,
				ClientCacheTTL:  time.Minute,
				MaxRequestBytes: 1 << 20,
			}
			handler := tools.NewHandler(logger, cfg)
			server := NewMCPServer(logger, handler, cfg, noopanalytics.New(), nil)
			sdkServer := server.newSDKServer()
			handler.AddTool(sdkServer, mcpcontract.NewTool("http_failure_probe", "Http failure probe"), tt.handler)

			body := protocolRequestJSON(t, 302, "tools/call", map[string]any{
				"name": "http_failure_probe",
				"arguments": map[string]any{
					"apiKey":        "argument-secret-canary",
					"filter":        "service.name = checkout",
					"searchContext": "check password=prompt-canary now",
					"query":         map[string]any{"searchContext": "check token=nested-canary"},
				},
			})
			response := protocolPOST(t, server.buildHTTP(sdkServer).Handler, body, http.Header{
				"Cookie":               {"session=header-secret-canary"},
				"Mcp-Protocol-Version": {"2025-11-25"},
			})
			if response.status != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", response.status, tt.wantStatus, response.body)
			}

			for _, secret := range []string{"argument-secret-canary", "header-secret-canary", "prompt-canary", "nested-canary"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatalf("failure logs leaked %q", secret)
				}
			}
			if !strings.Contains(logs.String(), "check token=[REDACTED]") {
				t.Error("failure request capture lost the nested question")
			}
		})
	}
}

func TestAnalyticsIsOptInAndAsync(t *testing.T) {
	t.Run("disabled skips identity lookup", func(t *testing.T) {
		var requests atomic.Int32
		identity := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
		defer identity.Close()
		cfg := &config.Config{URL: identity.URL, ClientCacheSize: 1, ClientCacheTTL: time.Minute}
		spy := &spyAnalytics{enabled: false}
		server := NewMCPServer(logpkg.New("error"), tools.NewHandler(logpkg.New("error"), cfg), cfg, spy, nil)
		ctx := util.SetSigNozURL(context.Background(), identity.URL)
		_, _ = callReceiving(t, server, ctx, "tools/call", toolRequest("probe", `{}`), &mcp.CallToolResult{}, nil)
		if requests.Load() != 0 {
			t.Fatalf("identity requests = %d, want 0", requests.Load())
		}
	})

	t.Run("identity lookup does not block tool completion", func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			close(started)
			<-release
			_, _ = w.Write([]byte(`{"status":"success","data":{"id":"sa-1","orgId":"org-1"}}`))
		}))
		defer identity.Close()
		cfg := &config.Config{URL: identity.URL, ClientCacheSize: 1, ClientCacheTTL: time.Minute}
		spy := &spyAnalytics{enabled: true}
		server := NewMCPServer(logpkg.New("error"), tools.NewHandler(logpkg.New("error"), cfg), cfg, spy, nil)
		ctx := util.SetAPIKey(context.Background(), "key")
		ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
		ctx = util.SetSigNozURL(ctx, identity.URL)

		done := make(chan error, 1)
		go func() {
			_, err := callReceiving(t, server, ctx, "tools/call", toolRequest("probe", `{}`), &mcp.CallToolResult{}, nil)
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-started:
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				close(release)
				t.Fatal("tool completion waited for analytics identity lookup")
			}
		case <-time.After(time.Second):
			close(release)
			t.Fatal("analytics identity lookup did not start")
		}
		close(release)
		if err := server.WaitForAnalytics(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestAIQueryAnalytics(t *testing.T) {
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"id":"sa-1","orgId":"org-1"}}`))
	}))
	defer identity.Close()
	cfg := &config.Config{URL: identity.URL, ClientCacheSize: 1, ClientCacheTTL: time.Minute}
	logger := logpkg.New("error")
	handler := tools.NewHandler(logger, cfg)
	ctx := util.SetAPIKey(t.Context(), "key")
	ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
	ctx = util.SetSigNozURL(ctx, identity.URL)

	for _, tc := range []struct {
		name, tool, args string
		failed           bool
		want             any // nil means the property must be absent.
	}{
		{"explicit AI even on failure", "signoz_aggregate_traces", `{"queryType":"builder_ai_query","aggregations":"avg(trace.input_tokens)"}`, true, true},
		{"AI query after SQL", "signoz_execute_builder_query", `{"query":{"compositeQuery":{"queries":[{"type":"clickhouse_sql","spec":{"query":"SELECT 1"}},{"type":"builder_ai_query","spec":{}}]}}}`, false, true},
		{"field in a regular envelope", "signoz_execute_builder_query", `{"query":{"compositeQuery":{"queries":[{"type":"builder_query","spec":{"selectFields":[{"name":"gen_ai.request.model"}]}}]}}}`, false, true},
		{"trace operator projection", "signoz_execute_builder_query", `{"query":{"compositeQuery":{"queries":[{"type":"builder_trace_operator","spec":{"selectFields":[{"name":"gen_ai.request.model"}]}}]}}}`, false, true},
		{"rank spans by tokens", "signoz_search_traces", `{"orderBy":"gen_ai.usage.input_tokens desc"}`, false, true},
		{"rank builder rows by cost", "signoz_execute_builder_query", `{"query":{"requestType":"raw","compositeQuery":{"queries":[{"type":"builder_query","spec":{"order":[{"key":{"name":"signoz.gen_ai.usage.tokens.cost"},"direction":"desc"}]}}]}}}`, false, true},
		{"filter key", "signoz_search_traces", `{"filter":"attribute.gen_ai.request.model = 'model-canary'"}`, false, true},
		{"array filter", "signoz_search_traces", `{"filter":"has(gen_ai.response.finish_reasons, 'stop')"}`, false, true},
		{"cost aggregation", "signoz_aggregate_traces", `{"aggregations":["count()","sum(signoz.gen_ai.usage.tokens.cost)"]}`, false, true},
		{"aggregation predicate value", "signoz_aggregate_traces", `{"aggregations":"countIf(name IN (chat, gen_ai.tool.name))"}`, false, false},
		{"trace field", "signoz_search_traces", `{"filter":"trace.total_tokens > 0"}`, false, true},
		{"chart grouping", "signoz_render_chart", `{"queryTool":"signoz_aggregate_traces","queryArguments":{"aggregations":"count()","groupBy":"service.name, gen_ai.tool.name"}}`, false, true},
		{"encoded field list", "signoz_search_logs", `{"selectFields":"[\"body\",\"gen_ai.provider.name\"]"}`, false, true},
		{"metric formula input", "signoz_query_metrics", `{"metricName":"http.requests","formula":"A / B","formulaQueries":[{"name":"B","metricName":"gen_ai.client.token.usage"}]}`, false, true},
		{"thread view", "signoz_get_trace_details", `{"traceId":"abc","view":["thread"]}`, false, true},
		{"thread renderer", "signoz_render_thread", `{"traceId":"abc"}`, false, true},
		{"AI field discovery", "signoz_get_field_keys", `{"searchContext":"question-canary","signal":"traces","queryType":"builder_ai_query"}`, false, nil},
		{"ordinary trace with AI defaults", "signoz_get_trace_details", `{"traceId":"abc","orderBy":"gen_ai.tool.name"}`, false, false},
		{"values and lookalikes", "signoz_search_traces", `{"searchContext":"gen_ai.tool.name question-canary","filter":"name = 'gen_ai.request.model' AND custom.gen_ai.key EXISTS AND trace.total_tokens_extra > 0"}`, false, false},
		{"ignored arguments", "signoz_search_logs", `{"queryType":"builder_ai_query","searchText":"gen_ai.tool.name","groupBy":"gen_ai.tool.name"}`, false, false},
		{"mixed with opaque query", "signoz_execute_builder_query", `{"query":{"compositeQuery":{"queries":[{"type":"clickhouse_sql","spec":{"query":"SELECT 'gen_ai.tool.name'"}},{"type":"builder_query","spec":{"signal":"logs"}}]}}}`, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spy := &spyAnalytics{enabled: true}
			server := NewMCPServer(logger, handler, cfg, spy, nil)
			next := mcpcontract.AdaptToolHandler(func(_ context.Context, req mcpcontract.CallToolRequest) (*mcp.CallToolResult, error) {
				// Trace details can add default fields to the same map the observer decoded.
				if tc.tool == "signoz_get_trace_details" {
					req.Params.Arguments.(map[string]any)["selectFields"] = []any{"gen_ai.request.model"}
				}
				return &mcp.CallToolResult{IsError: tc.failed}, nil
			})
			call := server.receivingMiddleware(func(name string) bool { return name == tc.tool }, nil)(func(ctx context.Context, _ string, req mcp.Request) (mcp.Result, error) {
				return next(ctx, req.(*mcp.CallToolRequest))
			})
			_, err := call(ctx, "tools/call", toolRequest(tc.tool, tc.args))
			if err != nil {
				t.Fatal(err)
			}
			if err := server.WaitForAnalytics(t.Context()); err != nil {
				t.Fatal(err)
			}
			_, tracked := spy.snapshot()
			if len(tracked) != 1 || tracked[0].event != "MCP Tool: Called" {
				t.Fatalf("want one MCP Tool: Called event, got %v", eventNames(tracked))
			}
			event := tracked[0]
			props := event.attrs
			if got, present := props["aiQueryUsed"]; present != (tc.want != nil) || got != tc.want {
				t.Errorf("aiQueryUsed = %v (present %t), want %v (present %t)", got, present, tc.want, tc.want != nil)
			}
			if props["toolName"] != tc.tool || props["toolIsError"] != tc.failed {
				t.Errorf("lost tool outcome: %#v", props)
			}
			if props["orgId"] != "org-1" || props["principal"] != "service_account" || event.userID != "sa-1" {
				t.Errorf("lost account attribution: %#v", event)
			}
			if encoded, err := json.Marshal(props); err != nil || bytes.Contains(encoded, []byte("canary")) {
				t.Errorf("analytics event carried caller text: %s (err=%v)", encoded, err)
			}
		})
	}
}

func TestTelemetryMetricsExcludeHighCardinalityCorrelation(t *testing.T) {
	server, reader, _ := testServerWithTelemetry(t, logpkg.New("error"))
	ctx := util.SetSigNozURL(context.Background(), "https://tenant.example.com")
	ctx = util.SetClientSource(ctx, "ai-assistant")
	ctx = util.SetAssistantThreadID(ctx, "thread-uuid")
	ctx = util.SetAssistantExecutionID(ctx, "execution-uuid")
	_, err := callReceiving(t, server, ctx, "tools/call", toolRequest("probe", `{"searchContext":"customer question"}`), &mcp.CallToolResult{}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &metrics); err != nil {
		t.Fatal(err)
	}
	toolCalls, found := oteltest.FindInt64SumMetric(metrics, "mcp.tool.calls")
	if !found || len(toolCalls.DataPoints) != 1 {
		t.Fatalf("tool calls = %#v, found=%t", toolCalls.DataPoints, found)
	}
	toolDuration, found := oteltest.FindFloat64HistogramMetric(metrics, "mcp.tool.call.duration")
	if !found || len(toolDuration.DataPoints) != 1 {
		t.Fatalf("tool duration = %#v, found=%t", toolDuration.DataPoints, found)
	}
	for name, attrs := range map[string]attribute.Set{
		"mcp.tool.calls":         toolCalls.DataPoints[0].Attributes,
		"mcp.tool.call.duration": toolDuration.DataPoints[0].Attributes,
	} {
		if got, _ := attrs.Value(otelpkg.MCPClientSourceKey); got.AsString() != "ai-assistant" {
			t.Fatalf("%s client source = %v", name, got)
		}
		for _, key := range []attribute.Key{otelpkg.MCPTenantURLKey, otelpkg.MCPAssistantThreadIDKey, otelpkg.MCPAssistantExecutionIDKey, otelpkg.MCPSearchContextKey} {
			if _, ok := attrs.Value(key); ok {
				t.Fatalf("%s contains high-cardinality attribute %s", name, key)
			}
		}
	}
}

func TestWorkspaceMetricLabelsRequireTrustedOrigins(t *testing.T) {
	const configured = "https://configured.example.com"
	const authorized = "https://authorized.example.com"
	server, reader, _ := testServerWithTelemetry(t, logpkg.New("error"))
	server.config.URL = configured
	server.config.InstanceURLAllowlist = util.ParseInstanceURLAllowlist("*.example.com")
	server.config.OAuthEnabled = true
	server.config.OAuthTokenSecret = "0123456789abcdef0123456789abcdef"
	token, err := oauth.EncryptToken("key", authorized, "client", time.Now().Add(time.Hour), []byte(server.config.OAuthTokenSecret))
	if err != nil {
		t.Fatal(err)
	}
	handler := server.buildHTTP(server.newSDKServer()).Handler
	body := protocolRequestJSON(t, 1, "tools/list", map[string]any{})
	for _, tc := range []struct {
		url, bearer string
		status      int
	}{
		{"https://a.invalid", "key", http.StatusForbidden},
		{"https://b.invalid", "key", http.StatusForbidden},
		{"https://a.example.com", "key", http.StatusOK},
		{"https://b.example.com", "key", http.StatusOK},
		{"", "key", http.StatusOK},
		{"https://ignored.example.com", token, http.StatusOK},
	} {
		res := protocolPOST(t, handler, body, http.Header{
			"Mcp-Protocol-Version": {"2025-11-25"},
			"Authorization":        {"Bearer " + tc.bearer},
			"X-SigNoz-URL":         {tc.url},
		})
		if res.status != tc.status {
			t.Fatalf("%s status = %d, want %d", tc.url, res.status, tc.status)
		}
	}
	var metrics metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &metrics); err != nil {
		t.Fatal(err)
	}
	failures, ok := oteltest.FindInt64SumMetric(metrics, "mcp.auth.failures")
	if !ok || len(failures.DataPoints) != 1 || failures.DataPoints[0].Value != 2 {
		t.Fatal("rejected origins should increment the same auth failure series twice")
	}
	attrs := failures.DataPoints[0].Attributes
	if reason, _ := attrs.Value("mcp.auth.failure_reason"); reason.AsString() != "disallowed_signoz_url" || attrs.HasValue(otelpkg.MCPTenantURLKey) {
		t.Fatalf("auth failures should keep the reason and omit the submitted URL, got %v", attrs)
	}
	calls, _ := oteltest.FindInt64SumMetric(metrics, "mcp.method.calls")
	byTenant := map[string]int64{}
	for _, point := range calls.DataPoints {
		tenant, _ := point.Attributes.Value(otelpkg.MCPTenantURLKey)
		byTenant[tenant.AsString()] += point.Value
	}
	if want := map[string]int64{"": 2, configured: 1, authorized: 1}; !maps.Equal(byTenant, want) {
		t.Fatalf("method calls by tenant = %v, want %v", byTenant, want)
	}
}

func TestSecretBearingToolTelemetryExcludesCredentials(t *testing.T) {
	const secret = "https://hooks.example.test/credential-url-canary"
	for _, toolName := range []string{
		"signoz_create_notification_channel", "signoz_update_notification_channel", "signoz_list_ingestion_limits",
		"signoz_list_ingestion_keys", "signoz_get_ingestion_key", "signoz_create_ingestion_key",
	} {
		t.Run(toolName, func(t *testing.T) {
			identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"status":"success","data":{"id":"sa-1","orgId":"org-1"}}`))
			}))
			defer identity.Close()

			var logs bytes.Buffer
			logger := newBufferedLogger(&logs, slog.LevelDebug)
			server, _, exporter := testServerWithTelemetry(t, logger)
			spy := &spyAnalytics{enabled: true}
			server.analytics = spy

			ctx := util.SetAPIKey(context.Background(), "test-key")
			ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
			ctx = util.SetSigNozURL(ctx, identity.URL)
			ctx = util.SetSearchContext(ctx, secret)
			result := &mcp.CallToolResult{
				IsError:           true,
				Content:           []mcp.Content{&mcp.TextContent{Text: "upstream rejected " + secret}},
				StructuredContent: map[string]any{"code": tools.CodeValidationFailed, "status": http.StatusBadRequest},
			}
			if strings.HasSuffix(toolName, "_ingestion_key") || toolName == "signoz_list_ingestion_keys" {
				result = &mcp.CallToolResult{
					Content:           []mcp.Content{&mcp.TextContent{Text: `{"value":"` + secret + `"}`}},
					StructuredContent: map[string]any{"value": secret},
				}
			}
			request := toolRequest(toolName, `{"searchContext":"`+secret+`","searchText":"`+secret+`","keyId":"`+secret+`","config":{"kind":"webhook","spec":{"url":"`+secret+`"}}}`)
			got, err := server.receivingMiddleware(func(name string) bool { return name == toolName }, nil)(func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return result, nil
			})(ctx, "tools/call", request)
			if err != nil || got != result {
				t.Fatalf("tool observation changed result: got=%v err=%v", got, err)
			}
			if err := server.WaitForAnalytics(context.Background()); err != nil {
				t.Fatal(err)
			}

			if strings.Contains(logs.String(), secret) {
				t.Fatalf("logs leaked secret-bearing tool text: %s", logs.String())
			}

			spans := exporter.GetSpans()
			if len(spans) != 1 {
				t.Fatalf("span count = %d, want 1", len(spans))
			}
			if _, present := spanAttrValue(spans[0].Attributes, otelpkg.MCPSearchContextKey); present {
				t.Fatal("secret-bearing tool span retained mcp.search_context")
			}
			if strings.Contains(fmt.Sprintf("%#v", spans[0]), secret) {
				t.Fatal("span events or status leaked credential-bearing content")
			}

			_, tracked := spy.snapshot()
			if len(tracked) != 1 {
				t.Fatalf("analytics calls = %#v", tracked)
			}
			if encoded, marshalErr := json.Marshal(tracked[0].attrs); marshalErr != nil || bytes.Contains(encoded, []byte(secret)) {
				t.Fatalf("analytics leaked secret-bearing text: %s (err=%v)", encoded, marshalErr)
			}
		})
	}
}

func TestDiscoveryTelemetryRecordsTheDeclaredAppsState(t *testing.T) {
	appsHost := map[string]any{"extensions": map[string]any{"io.modelcontextprotocol/ui": map[string]any{"mimeTypes": []any{"text/html;profile=mcp-app"}}}}
	tests := []struct {
		name    string
		method  string
		request mcp.Request
		result  mcp.Result
		want    string // "" means the attribute must be absent
	}{
		{"initialize without the extension", "initialize",
			&mcp.ServerRequest[*mcp.InitializeParams]{Params: &mcp.InitializeParams{ProtocolVersion: "2025-11-25", Capabilities: &mcp.ClientCapabilities{}}},
			&mcp.InitializeResult{}, "unsupported"},
		{"server/discover from a host that draws views", "server/discover",
			&mcp.ServerRequest[*mcp.DiscoverParams]{Params: &mcp.DiscoverParams{Meta: mcp.Meta{
				mcp.MetaKeyProtocolVersion: modernProtocolVersion, mcp.MetaKeyClientCapabilities: appsHost,
			}}},
			&mcp.DiscoverResult{}, "confirmed"},
		{"tools/list that carries no capabilities", "tools/list",
			&mcp.ListToolsRequest{Params: &mcp.ListToolsParams{}}, &mcp.ListToolsResult{}, "unknown"},
		{"tools/call", "tools/call", toolRequest("probe", `{}`), &mcp.CallToolResult{}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, reader, exporter := testServerWithTelemetry(t, logpkg.New("error"))
			if _, err := callReceiving(t, server, context.Background(), tt.method, tt.request, tt.result, nil); err != nil {
				t.Fatal(err)
			}
			spans := exporter.GetSpans()
			if len(spans) != 1 {
				t.Fatalf("span count = %d, want 1", len(spans))
			}
			got, ok := spanAttrValue(spans[0].Attributes, otelpkg.MCPClientAppsKey)
			if tt.want == "" {
				if ok {
					t.Fatalf("%s span carries %s = %s; only initialize, server/discover, and tools/list do", tt.method, otelpkg.MCPClientAppsKey, got.AsString())
				}
				return
			}
			if !ok || got.AsString() != tt.want {
				t.Fatalf("%s span %s = %q (present=%t), want %q", tt.method, otelpkg.MCPClientAppsKey, got.AsString(), ok, tt.want)
			}
			var metrics metricdata.ResourceMetrics
			if err := reader.Collect(context.Background(), &metrics); err != nil {
				t.Fatal(err)
			}
			methodCalls, found := oteltest.FindInt64SumMetric(metrics, "mcp.method.calls")
			if !found || len(methodCalls.DataPoints) != 1 {
				t.Fatalf("method calls = %#v, found=%t", methodCalls.DataPoints, found)
			}
			if value, _ := methodCalls.DataPoints[0].Attributes.Value(otelpkg.MCPClientAppsKey); value.AsString() != tt.want {
				t.Fatalf("mcp.method.calls %s = %q, want %q", otelpkg.MCPClientAppsKey, value.AsString(), tt.want)
			}
		})
	}

	t.Run("initialize analytics event", func(t *testing.T) {
		identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"status":"success","data":{"id":"sa-1","orgId":"org-1"}}`))
		}))
		defer identity.Close()
		cfg := &config.Config{URL: identity.URL, ClientCacheSize: 1, ClientCacheTTL: time.Minute}
		spy := &spyAnalytics{enabled: true}
		server := NewMCPServer(logpkg.New("error"), tools.NewHandler(logpkg.New("error"), cfg), cfg, spy, nil)
		ctx := util.SetAPIKey(context.Background(), "key")
		ctx = util.SetAuthHeader(ctx, "SIGNOZ-API-KEY")
		ctx = util.SetSigNozURL(ctx, identity.URL)
		request := &mcp.ServerRequest[*mcp.InitializeParams]{Params: &mcp.InitializeParams{
			ProtocolVersion: "2025-11-25",
			ClientInfo:      &mcp.Implementation{Name: "apps-host", Version: "1"},
			Capabilities:    &mcp.ClientCapabilities{Extensions: appsHost["extensions"].(map[string]any)},
		}}
		if _, err := callReceiving(t, server, ctx, "initialize", request, &mcp.InitializeResult{ProtocolVersion: "2025-11-25"}, nil); err != nil {
			t.Fatal(err)
		}
		if err := server.WaitForAnalytics(context.Background()); err != nil {
			t.Fatal(err)
		}
		_, tracked := spy.snapshot()
		if len(tracked) != 1 {
			t.Fatalf("analytics calls = %d, want 1", len(tracked))
		}
		if got := tracked[0].attrs["clientApps"]; got != "confirmed" {
			t.Fatalf("initialize event clientApps = %#v, want %q; attrs: %#v", got, "confirmed", tracked[0].attrs)
		}
	})
}
