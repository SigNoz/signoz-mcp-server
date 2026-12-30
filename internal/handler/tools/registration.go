package tools

import (
	"context"
	"fmt"
	"net/http"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

type registrationKind string

type registrationKey struct {
	server *mcp.Server
	kind   registrationKind
	name   string
}

const (
	registrationTool     registrationKind = "tool"
	registrationResource registrationKind = "resource"
	registrationPrompt   registrationKind = "prompt"
)

func (h *Handler) claimRegistration(s *mcp.Server, kind registrationKind, key string) {
	if s == nil {
		panic(fmt.Sprintf("register %s %q on nil MCP server", kind, key))
	}
	if key == "" {
		panic(fmt.Sprintf("register %s with empty key", kind))
	}

	h.registrationMu.Lock()
	defer h.registrationMu.Unlock()

	if h.registrations == nil {
		h.registrations = make(map[registrationKey]struct{})
	}
	registration := registrationKey{server: s, kind: kind, name: key}
	if _, exists := h.registrations[registration]; exists {
		panic(fmt.Sprintf("duplicate MCP %s registration: %q", kind, key))
	}
	h.registrations[registration] = struct{}{}
}

func (h *Handler) HasRegisteredTool(s *mcp.Server, name string) bool {
	return h.hasRegistration(s, registrationTool, name)
}

func (h *Handler) HasRegisteredResource(s *mcp.Server, uri string) bool {
	return h.hasRegistration(s, registrationResource, uri)
}

func (h *Handler) hasRegistration(s *mcp.Server, kind registrationKind, key string) bool {
	if h == nil || s == nil || key == "" {
		return false
	}
	h.registrationMu.RLock()
	defer h.registrationMu.RUnlock()
	_, ok := h.registrations[registrationKey{server: s, kind: kind, name: key}]
	return ok
}

type validatedTool struct {
	handler mcp.ToolHandlerFunc
	output  *compiledToolSchema
}

// Nested queries need the inner tool's schema validation. The outer call owns
// error codes, panic recovery, authorization hints, and the tool name in telemetry.
func (h *Handler) rememberValidatedTool(s *mcp.Server, name string, tool validatedTool) {
	h.registrationMu.Lock()
	defer h.registrationMu.Unlock()
	if h.validatedTools == nil {
		h.validatedTools = make(map[registrationKey]validatedTool)
	}
	h.validatedTools[registrationKey{server: s, kind: registrationTool, name: name}] = tool
}

func (h *Handler) validatedTool(s *mcp.Server, name string) mcp.ToolHandlerFunc {
	h.registrationMu.RLock()
	defer h.registrationMu.RUnlock()
	return h.validatedTools[registrationKey{server: s, kind: registrationTool, name: name}].handler
}

func (h *Handler) registerTool(s *mcp.Server, tool mcp.Tool, handler mcp.ToolHandlerFunc) {
	h.claimRegistration(s, registrationTool, tool.Name)
	if tool.Annotations != nil && tool.Annotations.ReadOnlyHint {
		handler = cancelReadOnDisconnect(handler)
	}
	s.AddTool(&tool, mcp.AdaptToolHandler(handler))
}

type httpRequestContextKey struct{}

// The SDK detaches legacy calls from the HTTP context. A stateless JSON
// response cannot be resumed, so keep the disconnect signal for reads.
func WithHTTPReadCancellation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), httpRequestContextKey{}, r.Context())
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func HTTPRequestContext(ctx context.Context) context.Context {
	request, _ := ctx.Value(httpRequestContextKey{}).(context.Context)
	return request
}

func cancelReadOnDisconnect(next mcp.ToolHandlerFunc) mcp.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if request := HTTPRequestContext(ctx); request != nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(request, cancel)
			defer stop()
			if request.Err() != nil {
				cancel()
			}
		}
		return next(ctx, req)
	}
}

func (h *Handler) addResource(s *mcp.Server, resource mcp.Resource, handler mcp.ResourceHandlerFunc) {
	h.claimRegistration(s, registrationResource, resource.URI)
	s.AddResource(&resource, mcp.AdaptResourceHandler(handler))
}

// RegisterPrompt panics on duplicate registration.
func (h *Handler) RegisterPrompt(s *mcp.Server, prompt mcp.Prompt, handler mcp.PromptHandlerFunc) {
	h.claimRegistration(s, registrationPrompt, prompt.Name)
	s.AddPrompt(&prompt, mcp.AdaptPromptHandler(handler))
}
