package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	official "github.com/modelcontextprotocol/go-sdk/mcp"

	signozclient "github.com/SigNoz/signoz-mcp-server/internal/client"
)

type registeredTool struct{ Tool mcp.Tool }

func newMCPTestServer() *mcp.Server {
	return official.NewServer(&official.Implementation{Name: "test", Version: "0.0.0"}, nil)
}

func listTestTools(t *testing.T, server *mcp.Server) map[string]*registeredTool {
	t.Helper()
	clientTransport, serverTransport := official.NewInMemoryTransports()
	serverSession, err := server.Connect(context.Background(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverSession.Close() })
	client := official.NewClient(&official.Implementation{Name: "test", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(context.Background(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientSession.Close() })
	result, err := clientSession.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]*registeredTool, len(result.Tools))
	for _, tool := range result.Tools {
		out[tool.Name] = &registeredTool{Tool: *tool}
	}
	return out
}

func callTestToolFromJSONRPC(ctx context.Context, t *testing.T, server *mcp.Server, message json.RawMessage) *mcp.CallToolResult {
	t.Helper()
	var request struct {
		Params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"params"`
	}
	if err := json.Unmarshal(message, &request); err != nil {
		t.Fatal(err)
	}
	clientTransport, serverTransport := official.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = serverSession.Close() }()
	client := official.NewClient(&official.Implementation{Name: "test", Version: "0.0.0"}, nil)
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = clientSession.Close() }()
	result, err := clientSession.CallTool(ctx, &official.CallToolParams{Name: request.Params.Name, Arguments: request.Params.Arguments})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError && strings.HasPrefix(request.Params.Name, "signoz_") {
		checkSuccessSchema(t, clientSession, request.Params.Name, result.StructuredContent)
	}
	return result
}

// tools/list intentionally omits success-only constraints. Read the full
// validators from the same registrations that enforce them on the server.
var successSchemas = sync.OnceValue(func() map[string]*compiledToolSchema {
	h := newTestHandler(nil)
	h.RegisterAllToolHandlers(newMCPTestServer())
	schemas := make(map[string]*compiledToolSchema)
	for key, tool := range h.validatedTools {
		schemas[key.name] = tool.output
	}
	return schemas
})

func checkSuccessSchema(t *testing.T, session *official.ClientSession, name string, content any) {
	t.Helper()
	for tool, err := range session.Tools(t.Context(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name != name {
			continue
		}
		output, err := compileToolSchema(name, "output", outputSchemaJSON(*tool))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case output == nil && content != nil:
			t.Errorf("%s returned structuredContent without advertising an output schema", name)
		case output != nil && content == nil:
			t.Errorf("%s advertised an output schema but returned no structuredContent", name)
		case output != nil:
			if success := successSchemas()[name]; success == nil {
				t.Errorf("%s has no compiled success schema", name)
			} else if err := success.validator.Validate(content); err != nil {
				t.Errorf("%s returned structuredContent outside its success schema: %v", name, err)
			}
			if err := output.validator.Validate(content); err != nil {
				t.Errorf("%s returned structuredContent a validating client would reject: %v", name, err)
			}
		}
		return
	}
	t.Errorf("%s missing from tools/list", name)
}

func newTestHandler(mock signozclient.Client) *Handler {
	return &Handler{
		logger:         logpkg.New("error"),
		clientOverride: mock,
	}
}

func makeToolRequest(toolName string, args map[string]any) mcp.CallToolRequest {
	return mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      toolName,
			Arguments: args,
		},
	}
}

// With clientOverride, the context needs no API key or URL.
func testCtx() context.Context {
	return context.Background()
}

func textContent(t *testing.T, r *mcp.CallToolResult) string {
	t.Helper()
	if len(r.Content) == 0 {
		t.Fatalf("result has no content")
	}
	tc, ok := mcp.AsTextContent(r.Content[0])
	if !ok {
		t.Fatalf("first content block is not text")
	}
	return tc.Text
}
