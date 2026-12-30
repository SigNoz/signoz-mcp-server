package tools

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/pkg/querybuilder"
)

func registeredTestTools(t *testing.T) map[string]*registeredTool {
	t.Helper()
	h := newTestHandler(nil)
	s := newMCPTestServer()
	h.RegisterAllToolHandlers(s)
	return listTestTools(t, s)
}

func TestGuardrail_RegisteredToolSchemas(t *testing.T) {
	registered := registeredTestTools(t)
	if len(registered) == 0 {
		t.Fatal("no tools registered")
	}

	codedErrors := map[string]any{
		"validation": validationResult("A query is required.").StructuredContent,
		"upstream": upstreamError(&signozclient.HTTPStatusError{
			StatusCode: http.StatusForbidden,
			Body:       `{"status":"error","error":{"code":"forbidden","message":"Access denied","errors":[{"message":"Missing permission"}]}}`,
		}).StructuredContent,
	}
	for name, entry := range registered {
		inputRaw := inputSchemaJSON(entry.Tool)
		if len(inputRaw) == 0 {
			t.Errorf("tool %s advertises no input schema", name)
			continue
		}
		compiled, err := compileToolSchema(name, "input", inputRaw)
		if err != nil {
			t.Errorf("compile %s input schema: %v", name, err)
		} else if compiled == nil {
			t.Errorf("compile %s input schema returned nil", name)
		} else if len(compiled.properties) > 0 && compiled.diagnostic == nil {
			t.Errorf("compile %s input diagnostic schema returned nil", name)
		}
		var schema any
		if err := json.Unmarshal(inputRaw, &schema); err != nil {
			t.Errorf("decode %s input schema: %v", name, err)
		} else if !canonicalChannelSchema(name) {
			assertOpenObjects(t, name, schema, "inputSchema")
		}

		outputRaw := outputSchemaJSON(entry.Tool)
		if len(outputRaw) == 0 {
			continue
		}
		output, err := compileToolSchema(name, "output", outputRaw)
		if err != nil || output == nil {
			t.Errorf("compile %s output schema: %v", name, err)
			continue
		}
		for kind, payload := range codedErrors {
			if err := output.validator.Validate(payload); err != nil {
				t.Errorf("%s output schema hides the %s error from validating clients: %v", name, kind, err)
			}
		}
		var published map[string]any
		if err := json.Unmarshal(outputRaw, &published); err != nil {
			t.Fatalf("decode %s output schema: %v", name, err)
		}
		if _, ok := published["required"]; ok {
			t.Errorf("%s output schema must leave top-level fields optional", name)
		}
		assertOpenObjects(t, name, published, "outputSchema")
	}
}

func assertOpenObjects(t *testing.T, toolName string, value any, path string) {
	t.Helper()
	switch typed := value.(type) {
	case map[string]any:
		if closed, ok := typed["additionalProperties"].(bool); ok && !closed {
			t.Errorf("%s advertises a closed object at %s", toolName, path)
		}
		for key, child := range typed {
			assertOpenObjects(t, toolName, child, fmt.Sprintf("%s/%s", path, key))
		}
	case []any:
		for i, child := range typed {
			assertOpenObjects(t, toolName, child, fmt.Sprintf("%s/%d", path, i))
		}
	}
}

func TestAdvertisedUpdateSchemasAcceptRealWriteBackPayloads(t *testing.T) {
	registered := registeredTestTools(t)
	validate := func(toolName string, arguments map[string]any) {
		t.Helper()
		entry := registered[toolName]
		if entry == nil {
			t.Fatalf("tool %s is not registered", toolName)
		}
		compiled, err := compileToolSchema(toolName, "input", inputSchemaJSON(entry.Tool))
		if err != nil {
			t.Fatalf("compile %s advertised input schema: %v", toolName, err)
		}
		if err := validateSchemaValue(compiled.validator, arguments, true); err != nil {
			t.Fatalf("%s advertised schema rejected real write-back payload: %v", toolName, err)
		}
	}

	for _, auditFields := range []map[string]any{
		{"createdAt": "yesterday", "updatedAt": "today", "createdBy": "user", "updatedBy": "user"},
		{"createAt": "yesterday", "updateAt": "today", "createBy": "user", "updateBy": "user"},
	} {
		alert := validAlertWriteBackFixture()
		alert["id"] = validRuleUUIDv7
		for key, value := range auditFields {
			alert[key] = value
		}
		validate("signoz_update_alert", alert)
	}

	// A fetched v6 dashboard includes the ID and audit fields that the write schema omits.
	validate("signoz_update_dashboard", map[string]any{
		"id":            "dashboard-1",
		"schemaVersion": "v6",
		"name":          "latency",
		"tags":          []any{},
		"spec": map[string]any{
			"display":   map[string]any{"name": "Latency"},
			"variables": []any{},
			"panels":    map[string]any{},
			"layouts":   []any{},
		},
		"createdAt":          "2026-01-01T00:00:00Z",
		"unknownServerField": true,
	})
}

const validRuleUUIDv7 = "0196634d-5d66-75c4-b778-e317f49dab7a"

func validAlertWriteBackFixture() map[string]any {
	return map[string]any{
		"alert":         "Updated Alert",
		"alertType":     "METRIC_BASED_ALERT",
		"ruleType":      "threshold_rule",
		"schemaVersion": "v2alpha1",
		"evaluation": map[string]any{
			"kind": "rolling",
			"spec": map[string]any{"evalWindow": "5m", "frequency": "1m"},
		},
		"notificationSettings": map[string]any{"usePolicy": false},
		"condition": map[string]any{
			"selectedQueryName": "A",
			"compositeQuery": map[string]any{
				"queryType": "builder",
				"panelType": "graph",
				"queries": []any{map[string]any{
					"type": "builder_query",
					"spec": map[string]any{
						"name":   "A",
						"signal": "metrics",
						"limit":  querybuilder.DefaultAggregateQueryLimit,
						"order": []any{map[string]any{
							"key":       map[string]any{"name": "__result"},
							"direction": "desc",
						}},
						"aggregations": []any{map[string]any{"expression": "count()"}},
						"filter":       map[string]any{"expression": ""},
					},
				}},
			},
			"thresholds": map[string]any{
				"kind": "basic",
				"spec": []any{map[string]any{
					"name":      "critical",
					"target":    float64(200),
					"op":        "1",
					"matchType": "1",
					"channels":  []any{"slack-alerts"},
				}},
			},
		},
	}
}
