package mcp_server

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/SigNoz/signoz-mcp-server/guardrails"
)

// Agents reuse parameter names across tools. A per-tool wire snapshot won't catch synonyms.
func TestGuardrail_ReadToolParametersUseTheVocabulary(t *testing.T) {
	_, listedTools := initializedWireCatalog(t)
	vocabulary := guardrails.ParameterVocabulary

	declaredBy := make(map[string][]string)
	for _, tool := range listedTools {
		// Write tools inherit field names from the resource (SCH-6).
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			continue
		}
		for name := range schemaProperties(t, tool.Name, inputSchema(t, tool)) {
			declaredBy[name] = append(declaredBy[name], tool.Name)
		}
	}

	declared := make([]string, 0, len(declaredBy))
	for name := range declaredBy {
		declared = append(declared, name)
	}
	sort.Strings(declared)

	byUse := append([]string(nil), declared...)
	sort.SliceStable(byUse, func(i, j int) bool { return len(declaredBy[byUse[i]]) > len(declaredBy[byUse[j]]) })
	var shared []string
	for _, name := range byUse {
		if tools := declaredBy[name]; len(tools) > 1 && vocabulary[name] != "" {
			shared = append(shared, fmt.Sprintf("  %s (%d tools): %s", name, len(tools), vocabulary[name]))
		}
	}

	for _, name := range declared {
		if _, listed := vocabulary[name]; listed {
			continue
		}
		tools := declaredBy[name]
		sort.Strings(tools)
		t.Errorf("%s declares parameter %q, which guardrails.ParameterVocabulary does not list. "+
			"If a listed name already carries this meaning, use that name. "+
			"If the meaning is new, add %q with its meaning to guardrails/policy.go.\n"+
			"Names two or more read-only tools share:\n%s",
			strings.Join(tools, ", "), name, name, strings.Join(shared, "\n"))
	}

	listed := make([]string, 0, len(vocabulary))
	for name := range vocabulary {
		listed = append(listed, name)
	}
	sort.Strings(listed)
	for _, name := range listed {
		if strings.TrimSpace(vocabulary[name]) == "" {
			t.Errorf("guardrails.ParameterVocabulary lists %q without a meaning; say in one line what the name means", name)
		}
		if len(declaredBy[name]) == 0 {
			t.Errorf("guardrails.ParameterVocabulary lists %q, which no read-only tool declares; "+
				"remove it so a later tool cannot take the name for another meaning unreviewed", name)
		}
	}
}
