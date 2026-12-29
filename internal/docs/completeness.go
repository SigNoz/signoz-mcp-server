package docs

import (
	"regexp"
	"strings"
)

const (
	EmptySection         = "empty_section"
	SectionLeadIn        = "section_lead_in"
	ComponentPlaceholder = "component_placeholder"
)

var componentLine = regexp.MustCompile(`^Component: [A-Za-z][A-Za-z0-9_]*$`)

func (o docOutline) contentIssue(markdown string, section int) string {
	if section >= 0 {
		_, body, _ := strings.Cut(markdown, "\n")
		body = strings.TrimSpace(strings.TrimSuffix(body, "More docs: /docs/sitemap.md"))
		if body == "" {
			return EmptySection
		}
		if componentLine.MatchString(body) {
			return ComponentPlaceholder
		}
	}
	if strings.Contains(markdown, "Component: ") {
		var fence codeFence
		for line := range strings.Lines(markdown) {
			line = strings.TrimSpace(line)
			if fence.consume(line) || line == "Component: GetHelp" || line == "Component: YouTube" {
				continue
			}
			if componentLine.MatchString(line) {
				return ComponentPlaceholder
			}
		}
	}
	// Exported tabs can split an instruction from its examples at a peer heading.
	if section >= 0 && section+1 < len(o.headings) && strings.HasSuffix(markdown, ":") &&
		o.headings[section+1].Level == o.headings[section].Level {
		return SectionLeadIn
	}
	return ""
}
