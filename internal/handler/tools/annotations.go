package tools

import (
	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// Use exactly one option per tool so all three MCP hints are explicit.
// MCP reserves destructiveHint for operations that can destroy or overwrite data.

func withReadOnlyToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(true)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
	}
}

// Retrying a create can add a duplicate without overwriting existing data.
func withCreateToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(false)(t)
		mcp.WithIdempotentHintAnnotation(false)(t)
	}
}

// Repeating a full-replacement PUT leaves the resource in the same state.
func withUpdateToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(true)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
	}
}

// Each channel update sends a live notification. Creating a limit
// can discard incoming telemetry and repeating the call can add another cap.
func withDestructiveNonIdempotentToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(true)(t)
		mcp.WithIdempotentHintAnnotation(false)(t)
	}
}

// A JSON Patch can change state on every retry, for example by appending to /tags/-.
func withPatchToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(true)(t)
		mcp.WithIdempotentHintAnnotation(false)(t)
	}
}

// Repeating a DELETE can return 404 without changing state again.
func withDeleteToolAnnotations() mcp.ToolOption {
	return func(t *mcp.Tool) {
		mcp.WithReadOnlyHintAnnotation(false)(t)
		mcp.WithDestructiveHintAnnotation(true)(t)
		mcp.WithIdempotentHintAnnotation(true)(t)
	}
}
