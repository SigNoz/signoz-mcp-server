package tools

import (
	"fmt"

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

// HasRegisteredTool reports whether name was claimed through the checked
// registration path for this server. The runtime observer uses this state to
// keep unknown, attacker-controlled names out of telemetry dimensions.
func (h *Handler) HasRegisteredTool(s *mcp.Server, name string) bool {
	return h.hasRegistration(s, registrationTool, name)
}

// HasRegisteredResource reports whether uri was registered as a resource for
// this server, so a URI the client made up stays out of span attributes.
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

// rememberValidatedTool keeps a tool's handler as it stands behind schema
// validation and before error coding and panic recovery. A tool that runs
// another tool's query calls this handler, so the arguments get that tool's
// validation notices while the outer call still owns the error code, the
// authorization hint, and the tool name in telemetry.
func (h *Handler) rememberValidatedTool(s *mcp.Server, name string, handler mcp.ToolHandlerFunc) {
	h.registrationMu.Lock()
	defer h.registrationMu.Unlock()
	if h.validatedTools == nil {
		h.validatedTools = make(map[registrationKey]mcp.ToolHandlerFunc)
	}
	h.validatedTools[registrationKey{server: s, kind: registrationTool, name: name}] = handler
}

func (h *Handler) validatedTool(s *mcp.Server, name string) mcp.ToolHandlerFunc {
	h.registrationMu.RLock()
	defer h.registrationMu.RUnlock()
	return h.validatedTools[registrationKey{server: s, kind: registrationTool, name: name}]
}

func (h *Handler) registerTool(s *mcp.Server, tool mcp.Tool, handler mcp.ToolHandlerFunc) {
	h.claimRegistration(s, registrationTool, tool.Name)
	s.AddTool(&tool, mcp.AdaptToolHandler(handler))
}

func (h *Handler) addResource(s *mcp.Server, resource mcp.Resource, handler mcp.ResourceHandlerFunc) {
	h.claimRegistration(s, registrationResource, resource.URI)
	s.AddResource(&resource, mcp.AdaptResourceHandler(handler))
}

// RegisterPrompt exposes checked prompt registration to server composition
// package without letting prompt definitions bypass duplicate detection.
func (h *Handler) RegisterPrompt(s *mcp.Server, prompt mcp.Prompt, handler mcp.PromptHandlerFunc) {
	h.claimRegistration(s, registrationPrompt, prompt.Name)
	s.AddPrompt(&prompt, mcp.AdaptPromptHandler(handler))
}
