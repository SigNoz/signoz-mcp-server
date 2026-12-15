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

// generatedInputTools take an input schema generated from the SigNoz spec
// (internal/handler/tools/schemas, make gen-spec); their body fields are
// SigNoz's, so neither test below holds them to hand-written parameter rules.
var generatedInputTools = []string{"signoz_create_dashboard", "signoz_update_dashboard"}

// bodyCarryingTools take a SigNoz resource body as top-level parameters; the
// README documents the body, not each of its fields.
var bodyCarryingTools = []string{"signoz_create_alert", "signoz_update_alert", "signoz_create_dashboard", "signoz_update_dashboard"}

// booleanOnlyFields shipped as boolean-only body fields before the string-form
// check read type unions; their advertised schemas reject "true". Widening one
// changes the client-visible schema and the wire catalog: do it in its own PR,
// with the handler, then drop the entry.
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

// Some clients send every scalar argument as a string, so a top-level integer,
// number, or boolean parameter must advertise the string form too. This reads
// only "type", type lists, and anyOf/oneOf branches: $ref, allOf, and a pattern
// or enum that rejects the string escape it, and it says nothing about whether
// the handler accepts the string (looseInt, parseBoolArg, intOrString fields).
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

// admittedTypes collects the JSON types a property schema admits from "type"
// (a string or a list) and from its anyOf and oneOf branches.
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

// README.md is the public reference for the tool catalog. Every registered tool
// needs a "| `name` |" table row and a "#### `name`" section that mentions each
// top-level parameter in inline code (bodyCarryingTools excepted; searchContext
// once anywhere), and no section, row, or "  - `param` (" item (names joined by
// "/" or ", " included) may name what the server does not register. Other
// Markdown forms go unread, and whether the prose matches behavior is review's job.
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
