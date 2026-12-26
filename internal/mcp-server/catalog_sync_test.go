package mcp_server

import (
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SigNoz spec defines these body fields, so MCP parameter rules don't apply.
var generatedInputTools = []string{"signoz_create_dashboard", "signoz_update_dashboard"}

// The README documents these resource bodies as a whole.
var bodyCarryingTools = []string{"signoz_create_alert", "signoz_update_alert", "signoz_create_dashboard", "signoz_update_dashboard"}

// Accepting strings for these booleans would change the published wire schema.
var booleanOnlyFields = []string{
	"signoz_create_alert.disabled", "signoz_update_alert.disabled",
	"signoz_create_notification_channel.generateName", "signoz_create_view.generateName",
}

func listCatalogTools(t *testing.T) []*mcp.Tool {
	t.Helper()
	c, err := newIntegrationClient(t, buildTestServer(t))
	if err != nil {
		t.Fatalf("failed to create in-process client: %v", err)
	}
	var tools []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for {
		res, err := c.ListTools(context.Background(), params)
		if err != nil {
			t.Fatalf("ListTools failed: %v", err)
		}
		tools = append(tools, res.Tools...)
		if res.NextCursor == "" {
			return tools
		}
		params.Cursor = res.NextCursor
	}
}

// Some clients send every scalar as a string. SCH-1 in docs/mcp-best-practices.md
// lists the limits of this schema check.
func TestIntegration_TopLevelScalarParametersAdvertiseStringForms(t *testing.T) {
	for _, tool := range listCatalogTools(t) {
		if slices.Contains(generatedInputTools, tool.Name) {
			continue
		}
		for name, raw := range schemaProperties(t, tool.Name, inputSchema(t, tool)) {
			prop, _ := raw.(map[string]any)
			types := admittedTypes(prop)
			if types["string"] || slices.Contains(booleanOnlyFields, tool.Name+"."+name) {
				continue
			}
			switch {
			case types["integer"] || types["number"]:
				t.Errorf("%s.%s admits %v but not its string form; register it with intOrStringType() (or an intOrString field in a typed struct) and read it with looseInt", tool.Name, name, prop["type"])
			case types["boolean"]:
				t.Errorf("%s.%s admits a boolean but not its string form; register it with boolOrStringType() (or a boolOrString field in a typed struct) and read it with parseBoolArg", tool.Name, name)
			}
		}
	}
}

func admittedTypes(schema map[string]any) map[string]bool {
	types := map[string]bool{}
	switch typed := schema["type"].(type) {
	case string:
		types[typed] = true
	case []any:
		for _, v := range typed {
			if s, ok := v.(string); ok {
				types[s] = true
			}
		}
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		branches, _ := schema[key].([]any)
		for _, branch := range branches {
			if b, ok := branch.(map[string]any); ok {
				for k := range admittedTypes(b) {
					types[k] = true
				}
			}
		}
	}
	return types
}

var (
	readmeToolHeadingRE = regexp.MustCompile("(?m)^#### `(signoz_\\w+)`\\s*$")
	readmeToolRowRE     = regexp.MustCompile("(?m)^\\| `(signoz_\\w+)` \\|")
	readmeParamItemRE   = regexp.MustCompile("(?m)^  - ((?:`[A-Za-z_]\\w*`(?:, | ?/ ?)?)+) \\(")
	readmeCodeNameRE    = regexp.MustCompile("`([A-Za-z_]\\w*)`")
)

// Description accuracy still needs review (CMP-3 in docs/mcp-best-practices.md).
func TestIntegration_ReadmeDocumentsEveryToolAndParameter(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readme := string(raw)
	if !strings.Contains(readme, "`searchContext`") {
		t.Error("README.md no longer documents the `searchContext` parameter every tool takes")
	}
	sections := map[string]string{}
	locs := readmeToolHeadingRE.FindAllStringSubmatchIndex(readme, -1)
	for i, loc := range locs {
		end := len(readme)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		body := readme[loc[1]:end]
		if next := regexp.MustCompile(`(?m)^#{1,3} `).FindStringIndex(body); next != nil {
			body = body[:next[0]]
		}
		sections[readme[loc[2]:loc[3]]] = body
	}
	rows := map[string]bool{}
	for _, m := range readmeToolRowRE.FindAllStringSubmatch(readme, -1) {
		rows[m[1]] = true
	}

	registered := map[string]bool{}
	for _, tool := range listCatalogTools(t) {
		registered[tool.Name] = true
		section, ok := sections[tool.Name]
		if !ok {
			t.Errorf("README.md has no \"#### `%s`\" section; add one under Available Tools with its parameters", tool.Name)
			continue
		}
		if !rows[tool.Name] {
			t.Errorf("README.md Available Tools table has no row for `%s`", tool.Name)
		}
		if slices.Contains(bodyCarryingTools, tool.Name) {
			continue
		}
		props := schemaProperties(t, tool.Name, inputSchema(t, tool))
		for name := range props {
			if name != "searchContext" && !regexp.MustCompile("`"+regexp.QuoteMeta(name)+"[`:= ]").MatchString(section) {
				t.Errorf("README.md section for `%s` does not document parameter `%s`; add it to the Parameters list", tool.Name, name)
			}
		}
		for _, item := range readmeParamItemRE.FindAllStringSubmatch(section, -1) {
			for _, name := range readmeCodeNameRE.FindAllStringSubmatch(item[1], -1) {
				if _, ok := props[name[1]]; !ok {
					t.Errorf("README.md section for `%s` lists parameter `%s`, which the tool does not take; remove it or document the replacement", tool.Name, name[1])
				}
			}
		}
	}
	for name := range sections {
		if !registered[name] {
			t.Errorf("README.md has a section for `%s`, which the server does not register; remove it", name)
		}
	}
	for name := range rows {
		if !registered[name] {
			t.Errorf("README.md Available Tools table has a row for `%s`, which the server does not register; remove it", name)
		}
	}
}
