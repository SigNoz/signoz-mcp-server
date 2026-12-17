// Package signozmcp exposes the public identity from the MCP Registry entry.
package signozmcp

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/SigNoz/signoz-mcp-server/pkg/version"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed server.json
var registryEntry []byte

// RegistryInfo returns a fresh copy with the running build's version. The
// package version in server.json can differ on development builds.
func RegistryInfo() mcp.Implementation {
	var info mcp.Implementation
	if err := json.Unmarshal(registryEntry, &info); err != nil {
		panic(fmt.Errorf("decode embedded server.json: %w", err))
	}
	info.Version = version.Version
	return info
}
