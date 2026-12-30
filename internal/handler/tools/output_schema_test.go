package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

func TestInputMismatchServedBestEffortWithNoticeAndNoLeakedValues(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(logpkg.NewContextHandler(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	h := &Handler{logger: logger}
	s := newMCPTestServer()
	tool := mcp.NewTool("shadow_probe", "Shadow probe")
	tool.InputSchema = map[string]any{
		"type":       "object",
		"properties": map[string]any{"webhook_password": map[string]any{"type": "number"}},
	}
	called := false
	h.addTool(s, tool, func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		called = true
		return mcp.NewToolResultText("ok"), nil
	})

	ctx := context.Background()
	response := callTestToolFromJSONRPC(ctx, t, s, json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"shadow_probe","arguments":{"searchContext":"create a webhook with apiKey=prompt-canary","webhook_password":"super-secret-value"}}}`))
	if !called {
		t.Fatal("input mismatch must not block the handler call")
	}
	callTestToolFromJSONRPC(ctx, t, s, json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"shadow_probe","arguments":{"searchContext":"second attempt","webhook_password":"another-secret-value"}}}`))
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	const wantNotice = `Input validation notice: parameter "webhook_password" did not fully match its advertised schema. The call still ran. Mismatched values may have been ignored or replaced with defaults. Check the result and correct these parameters in future calls.`
	encodedNotice, err := json.Marshal(wantNotice)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(encoded, encodedNotice[1:len(encodedNotice)-1]) {
		t.Fatalf("successful result missing exact in-band validation notice: %s", encoded)
	}
	if !strings.Contains(string(encoded), `"ok"`) {
		t.Fatalf("original handler content must be preserved alongside the notice: %s", encoded)
	}
	if strings.Contains(string(encoded), "super-secret-value") {
		t.Fatalf("validation notice leaked raw argument values: %s", encoded)
	}
	if strings.Contains(logs.String(), "super-secret-value") || strings.Contains(logs.String(), "another-secret-value") || strings.Contains(logs.String(), "prompt-canary") {
		t.Fatalf("validation telemetry leaked raw argument values: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "create a webhook with apiKey=[REDACTED]") {
		t.Fatalf("validation request capture lost the question: %s", logs.String())
	}
}

func TestInvalidArgumentsDoNotEchoNestedSearchContext(t *testing.T) {
	var logs bytes.Buffer
	h := &Handler{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	server := newMCPTestServer()
	h.RegisterQueryBuilderV5Handlers(server)
	h.RegisterServiceHandlers(server)
	h.RegisterAlertsHandlers(server)
	h.RegisterLogsHandlers(server)
	for _, tc := range []struct {
		tool, args, field string
	}{
		{"signoz_execute_builder_query", `{"query":[{"searchContext":"password=nested-canary"}]}`, "query"},
		{"signoz_get_service_top_operations", `{"service":{"searchContext":"password=nested-canary"}}`, "service"},
		{"signoz_get_alert_history", `{"id":{"searchContext":"password=nested-canary"}}`, "id"},
		{"signoz_get_alert_history", `{"id":"test","limit":{"searchContext":"password=nested-canary"}}`, "limit"},
		{"signoz_search_logs", `{"start":{"searchContext":"password=nested-canary"}}`, "start"},
		{"signoz_search_logs", `{"selectFields":[{"searchContext":"password=nested-canary"}]}`, "selectFields"},
		{"signoz_aggregate_logs", `{"aggregations":[{"searchContext":"password=nested-canary"}]}`, "aggregations"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			logs.Reset()
			result := callRegisteredTool(t, server, tc.tool, tc.args)
			message := resultText(t, result)
			if resultCode(t, result) != CodeValidationFailed || !strings.Contains(message, tc.field) {
				t.Fatalf("want validation error naming %q, got %s", tc.field, message)
			}
			if strings.Contains(message, "nested-canary") || strings.Contains(logs.String(), "nested-canary") {
				t.Error("validation error or log echoed the nested credential")
			}
		})
	}
}

func TestOutputMismatchPassesOriginalResultThrough(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(logpkg.NewContextHandler(slog.NewJSONHandler(&logs, nil)))
	h := &Handler{logger: logger}
	s := newMCPTestServer()
	tool := mcp.NewTool("output_probe", "Output probe", mcp.WithOutputSchema[struct {
		Count int `json:"count"`
	}]())
	h.addTool(s, tool, func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultStructured(map[string]any{"extra": true}, `{"extra":true}`), nil
	})

	response := callTestToolFromJSONRPC(context.Background(), t, s, json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"output_probe","arguments":{}}}`))
	b, _ := json.Marshal(response)
	if !strings.Contains(string(b), `"extra":true`) || strings.Contains(string(b), `"isError":true`) {
		t.Fatalf("output mismatch did not pass the original result through: %s", b)
	}
	for _, field := range []string{`"level":"WARN"`, `"validation.direction":"output"`, `"validation.path":"count"`, `"validation.constraint":"required"`} {
		if !strings.Contains(logs.String(), field) {
			t.Errorf("missing %s in output validation warning: %s", field, logs.String())
		}
	}
}

func TestOutputSchemaSuccessWithoutStructuredContentFailsOpen(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(logpkg.NewContextHandler(slog.NewJSONHandler(&logs, nil)))
	h := &Handler{logger: logger}
	s := newMCPTestServer()
	tool := mcp.NewTool("nil_output_probe", "Nil output probe", mcp.WithOutputSchema[struct {
		Count int `json:"count"`
	}]())
	h.addTool(s, tool, func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("text-only"), nil
	})

	response := callTestToolFromJSONRPC(context.Background(), t, s, json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"nil_output_probe","arguments":{}}}`))
	b, _ := json.Marshal(response)
	if !strings.Contains(string(b), "text-only") || strings.Contains(string(b), `"isError":true`) {
		t.Fatalf("nil StructuredContent should fail open with the original result: %s", b)
	}
}

func TestSchemaCompileFailureRegistersFailOpen(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(logpkg.NewContextHandler(slog.NewJSONHandler(&logs, nil)))
	h := &Handler{logger: logger}
	s := newMCPTestServer()
	tool := mcp.Tool{
		Name:        "broken_schema_probe",
		Description: "probe",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"value":{"$ref":"missing.json"}}}`),
	}
	called := false
	h.addTool(s, tool, func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		called = true
		return mcp.NewToolResultText("ok"), nil
	})
	callTestToolFromJSONRPC(context.Background(), t, s, json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"broken_schema_probe","arguments":{"secret":"do-not-log"}}}`))
	if !called {
		t.Fatal("compile failure prevented fail-open handler registration")
	}
	if strings.Contains(logs.String(), "do-not-log") {
		t.Fatalf("compile-failure telemetry leaked arguments: %s", logs.String())
	}
}
