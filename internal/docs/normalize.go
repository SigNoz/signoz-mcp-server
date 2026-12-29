package docs

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

var nonSlugChars = regexp.MustCompile(`[^a-z0-9\-]+`)

func CanonicalDocURL(raw string) (string, bool) {
	canonical, _, ok := parseDocURL(raw)
	return canonical, ok
}

func parseDocURL(raw string) (canonical, fragment string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", false
	}
	if strings.HasPrefix(raw, "/docs/") {
		raw = "https://signoz.io" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "signoz.io") {
		return "", "", false
	}
	cleanPath := path.Clean(u.Path)
	if cleanPath == "." || cleanPath == "/" {
		cleanPath = "/"
	}
	if !strings.HasPrefix(cleanPath, "/docs/") {
		return "", "", false
	}
	if !strings.HasSuffix(cleanPath, "/") && path.Ext(cleanPath) == "" {
		cleanPath += "/"
	}
	u.Path = cleanPath
	u.RawQuery = ""
	fragment = u.Fragment
	u.Fragment = ""
	return u.String(), fragment, true
}

func IsDocURL(raw string) bool {
	_, ok := CanonicalDocURL(raw)
	return ok
}

func alternateDocURL(canonical string) string {
	if base, ok := strings.CutSuffix(canonical, ".md"); ok {
		return base + "/"
	}
	if base, ok := strings.CutSuffix(canonical, "/"); ok {
		return base + ".md"
	}
	return ""
}

func SlugifyHeading(text string) string {
	text = strings.TrimSpace(strings.TrimLeft(text, "#"))
	text = strings.ToLower(text)
	var b strings.Builder
	lastDash := false
	for _, r := range text {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case unicode.IsSpace(r) || r == '-' || r == '_' || r == '/':
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	s = nonSlugChars.ReplaceAllString(s, "")
	return s
}

func ExtractHeadings(markdown string) []Heading {
	return scanHeadings(markdown, false).headings
}

// Search gives extra weight to # comments in configuration examples.
// These labels are never used for navigation.
func HeadingSearchJSON(markdown string) string {
	return mustJSON(scanHeadings(markdown, true).headings)
}

type docOutline struct {
	headings []Heading
	offsets  []int
}

func scanHeadings(markdown string, includeCodeComments bool) docOutline {
	seen := headingIDs{}
	outline := docOutline{headings: []Heading{}}
	var fence codeFence
	offset := 0
	for line := range strings.Lines(markdown) {
		start := offset
		offset += len(line)
		trimmed := strings.TrimSpace(line)
		if !includeCodeComments && fence.consume(trimmed) {
			continue
		}
		level := len(trimmed) - len(strings.TrimLeft(trimmed, "#"))
		if level == 0 || level > 6 || len(trimmed) <= level || trimmed[level] != ' ' {
			continue
		}
		text := strings.TrimSpace(trimmed[level:])
		base := SlugifyHeading(text)
		if base == "" {
			continue
		}
		id := seen.next(base, 2)
		outline.headings = append(outline.headings, Heading{ID: id, Text: text, Level: level})
		outline.offsets = append(outline.offsets, start)
	}
	return outline
}

// The docs exporter can wrap multiline code in a table cell, with a pipe after the closing fence.
var fenceStart = regexp.MustCompile("^(?:(?:[-+*]|[0-9]{1,9}[.)])\\s+|\\|(?:.*\\|)?\\s*)?(`{3,}|~{3,})(.*)$")

type codeFence struct {
	marker  string
	inTable bool
}

func (f *codeFence) consume(line string) bool {
	if f.marker != "" {
		if strings.HasPrefix(line, f.marker) {
			rest := strings.TrimSpace(strings.TrimLeft(line, f.marker[:1]))
			if rest == "" || (f.inTable && strings.HasPrefix(rest, "|")) {
				*f = codeFence{}
			}
		}
		return true
	}
	match := fenceStart.FindStringSubmatch(line)
	if match == nil || (match[1][0] == '`' && strings.Contains(match[2], "`")) {
		return false
	}
	f.marker = match[1]
	f.inTable = strings.HasPrefix(line, "|")
	return true
}

func NormalizeHeadingID(input string) string {
	input = strings.TrimSpace(input)
	input = strings.TrimPrefix(input, "#")
	input = strings.TrimSpace(strings.TrimLeft(input, "#"))
	return SlugifyHeading(input)
}

func FirstHeadingTitle(markdown, fallback string) string {
	for _, h := range ExtractHeadings(markdown) {
		if h.Level == 1 {
			return h.Text
		}
	}
	if fallback != "" {
		return fallback
	}
	return "Untitled"
}
