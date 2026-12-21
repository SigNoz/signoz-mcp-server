package signozmcp

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CloudRegion is a hosted HTTP endpoint published in the MCP Registry.
type CloudRegion struct {
	Name string
	URL  string
}

func CloudRegions() []CloudRegion {
	var entry struct {
		Remotes []struct{ Type, URL string }
	}
	if err := json.Unmarshal(registryEntry, &entry); err != nil {
		panic(fmt.Errorf("decode embedded server.json: %w", err))
	}
	var regions []CloudRegion
	for _, remote := range entry.Remotes {
		host, ok := strings.CutPrefix(remote.URL, "https://mcp.")
		if !ok || remote.Type != "streamable-http" {
			continue
		}
		if name, ok := strings.CutSuffix(host, ".signoz.cloud/mcp"); ok {
			regions = append(regions, CloudRegion{Name: strings.ToUpper(name), URL: remote.URL})
		}
	}
	return regions
}
