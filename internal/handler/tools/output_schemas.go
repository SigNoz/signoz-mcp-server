package tools

import (
	"github.com/google/jsonschema-go/jsonschema"

	mcp "github.com/SigNoz/signoz-mcp-server/internal/mcpcontract"
)

// These handlers preserve upstream JSON. Describe the stable fields without
// dropping unknown ones or promising a closed set of provider-specific keys.
func rawOutputSchema(schema *jsonschema.Schema) mcp.ToolOption {
	return func(t *mcp.Tool) { t.OutputSchema = schema }
}

func resourceOutput(description string, properties map[string]*jsonschema.Schema) mcp.ToolOption {
	return rawOutputSchema(&jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"status": {Type: "string"},
			"data":   {Type: "object", Description: description, Properties: properties},
		},
	})
}

func dashboardOutput() mcp.ToolOption {
	return resourceOutput("Dashboard with its saved panel and variable definitions. Unwrapped responses carry these fields at the top level.", map[string]*jsonschema.Schema{
		"id":         {Type: "string"},
		"spec":       {Type: "object"},
		"source":     {Type: "string"},
		"systemName": {Type: "string"},
		"readOnly":   {Type: "boolean"},
		"webUrl":     {Type: "string"},
	})
}

func dashboardListOutput() mcp.ToolOption {
	return resourceOutput("Page of dashboard summaries matching the filter.", map[string]*jsonschema.Schema{
		"dashboards": {Types: []string{"array", "null"}, Items: &jsonschema.Schema{Type: "object"}},
		"total":      {Type: "integer", Description: "Number of matches across all pages."},
	})
}

func alertOutput() mcp.ToolOption {
	return resourceOutput("Saved alert rule with the query and notification settings needed for an update.", map[string]*jsonschema.Schema{
		"id":        {Type: "string"},
		"alert":     {Type: "string"},
		"condition": {Type: "object"},
		"webUrl":    {Type: "string"},
	})
}

func viewOutput() mcp.ToolOption {
	return resourceOutput("Saved view definition, including its query and display settings.", map[string]*jsonschema.Schema{
		"id":     {Type: "string"},
		"name":   {Type: "string"},
		"source": {Type: "string"},
	})
}
