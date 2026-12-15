package guardrails

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	// A guide may separate a fixed-width column ("has_error  bool  — whether ...",
	// "isRoot = true  — root spans") or a heading ("## 3. metric_promql — PromQL rule",
	// "== FIELD NAMES — THREE CATEGORIES ==") with an em dash.
	emDashColumnRE  = regexp.MustCompile(`^\s*(\S+ {2,}\S+ +|\S+ +\S+ {2,}|\S+ = \S+ {2,}|\S+ {2,})— `)
	emDashHeadingRE = regexp.MustCompile(`^(#{1,6} |(={2,}|-{3}) .+ (={2,}|-{3})$)`)
	bannedPhraseRE  = regexp.MustCompile(`(?i)\b(` + strings.Join(quoteAll(BannedClientPhrases), "|") + `)\b`)
	signozVersionRE = regexp.MustCompile(`(?i)\bSigNoz( [a-z]+){0,2} v?\d+\.\d+|\bv0\.1\d{2}\b`)
)

func quoteAll(words []string) []string {
	out := make([]string, len(words))
	for i, w := range words {
		out[i] = regexp.QuoteMeta(w)
	}
	return out
}

// TestGuardrail_ClientVisibleTextStyle bans em dashes in prose, banned phrases,
// and SigNoz version numbers from every hand-written string literal in the
// packages that build tool, resource, prompt, instruction, note, and error
// text, and from manifest.json descriptions. The README tool reference may not
// name SigNoz versions either. Literals split across + or lines escape it.
func TestGuardrail_ClientVisibleTextStyle(t *testing.T) {
	var findings []string
	for _, dir := range ClientVisibleTextPackages {
		for _, s := range stringLiterals(t, filepath.Join("..", dir)) {
			findings = append(findings, lintClientLine(s.pos, s.text)...)
		}
	}
	for _, s := range manifestDescriptions(t) {
		findings = append(findings, lintClientLine(s.pos, s.text)...)
	}
	findings = append(findings, readmeToolVersionFindings(t)...)
	sort.Strings(findings)
	for _, f := range findings {
		t.Error(f)
	}
	if len(findings) > 0 {
		t.Log("Fix the string. Use a colon, semicolon, period, or parentheses instead of an em dash, and say the plain word instead of a banned one. " +
			"Do not name SigNoz versions: each release targets the latest SigNoz.")
	}
}

type literal struct{ pos, text string }

func lintClientLine(pos, text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		// Only the column separator itself is exempt; any other dash on the line is prose.
		prose := line
		if m := emDashColumnRE.FindString(line); m != "" {
			prose = strings.TrimSuffix(m, "— ") + line[len(m):]
		}
		if strings.Contains(withoutGrandfathered(prose), "—") && !emDashHeadingRE.MatchString(trimmed) {
			out = append(out, pos+": em dash in client-visible text: "+strconv.Quote(trimmed))
		}
		if m := bannedPhraseRE.FindString(line); m != "" {
			out = append(out, pos+": banned word or empty phrase "+strconv.Quote(m)+": "+strconv.Quote(trimmed))
		}
		if m := signozVersionRE.FindString(line); m != "" {
			out = append(out, pos+": names a SigNoz version "+strconv.Quote(m)+": "+strconv.Quote(trimmed))
		}
	}
	return out
}

// withoutGrandfathered removes each grandfathered fragment once, so a new em
// dash elsewhere on the same line still fails.
func withoutGrandfathered(line string) string {
	for _, g := range GrandfatheredClientTextEmDashes {
		line = strings.Replace(line, g, "", 1)
	}
	return line
}

// readmeToolVersionFindings applies the version rule to README.md's Available
// Tools section, the public copy of the tool descriptions.
func readmeToolVersionFindings(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readme := string(raw)
	start := strings.Index(readme, "\n## Available Tools\n")
	if start < 0 {
		t.Fatal(`README.md has no "## Available Tools" section; update readmeToolVersionFindings`)
	}
	section := readme[start+1:]
	if end := strings.Index(section[1:], "\n## "); end >= 0 {
		section = section[:end+1]
	}
	var out []string
	for i, line := range strings.Split(section, "\n") {
		if m := signozVersionRE.FindString(line); m != "" {
			lineNo := strings.Count(readme[:start+1], "\n") + i + 1
			out = append(out, "README.md:"+strconv.Itoa(lineNo)+": names a SigNoz version "+strconv.Quote(m)+": "+strconv.Quote(strings.TrimSpace(line)))
		}
	}
	return out
}

func stringLiterals(t *testing.T, dir string) []literal {
	t.Helper()
	fset := token.NewFileSet()
	var out []literal
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if ast.IsGenerated(f) {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			bl, ok := n.(*ast.BasicLit)
			if !ok || bl.Kind != token.STRING {
				return true
			}
			if s, err := strconv.Unquote(bl.Value); err == nil {
				out = append(out, literal{pos: fset.Position(bl.Pos()).String(), text: s})
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s: %v", dir, err)
	}
	if len(out) == 0 {
		t.Fatalf("scan %s: no string literals; is ClientVisibleTextPackages stale?", dir)
	}
	return out
}

func manifestDescriptions(t *testing.T) []literal {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}
	var out []literal
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch typed := v.(type) {
		case map[string]any:
			for k, child := range typed {
				if s, ok := child.(string); ok && (k == "description" || k == "long_description") {
					out = append(out, literal{pos: "manifest.json:" + path + "/" + k, text: s})
					continue
				}
				walk(path+"/"+k, child)
			}
		case []any:
			for i, child := range typed {
				walk(path+"/"+strconv.Itoa(i), child)
			}
		}
	}
	walk("", doc)
	return out
}
