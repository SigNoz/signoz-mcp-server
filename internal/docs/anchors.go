package docs

import (
	"strconv"
	"strings"
	"unicode"
)

// The website starts duplicate suffixes at 1 and MCP starts at 2. A literal
// heading such as "Setup 2" may already own the next numbered ID.
type headingIDs map[string]int

func (seen headingIDs) next(base string, firstSuffix int) string {
	id := base
	for seen[id] != 0 {
		id = base + "-" + strconv.Itoa(seen[base])
		seen[base]++
	}
	seen[id] = firstSuffix
	return id
}

func (o docOutline) resolve(body, heading, fragment string) (index int, alternative string) {
	if heading == "" {
		return o.websiteIndex(body, fragment), ""
	}
	target := NormalizeHeadingID(heading)
	for i, h := range o.headings {
		if h.ID == heading || h.ID == target {
			if j := o.websiteIndex(body, strings.TrimPrefix(heading, "#")); j >= 0 && j != i {
				return i, o.headings[j].ID
			}
			return i, ""
		}
	}
	return o.websiteIndex(body, heading), ""
}

func (o docOutline) websiteIndex(body, fragment string) int {
	seen := headingIDs{}
	for i, h := range o.headings {
		// The exporter sometimes inserts an empty tab label immediately
		// before a real heading with the same name, as in the AWS guides.
		if h.Level == 3 && i+1 < len(o.headings) && o.headings[i+1].Text == h.Text && o.headings[i+1].Level <= h.Level {
			_, content, _ := strings.Cut(body[o.offsets[i]:o.offsets[i+1]], "\n")
			if strings.TrimSpace(content) == "" {
				continue
			}
		}
		if seen.next(websiteSlug(h.Text), 1) == fragment {
			return i
		}
	}
	return -1
}

// The site's rehype-slug drops punctuation such as the slash in Pub/Sub
// and preserves underscores and consecutive spaces as distinct characters.
func websiteSlug(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.M, unicode.Nl, unicode.Pc):
			return unicode.ToLower(r)
		default:
			return -1
		}
	}, text)
}
