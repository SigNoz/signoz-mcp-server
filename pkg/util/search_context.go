package util

import (
	"fmt"
	"regexp"
	"strings"
)

const (
	RedactedValue         = "[REDACTED]"
	maxSearchContextBytes = 64 << 10
	maxCredentialMatches  = 128

	credentialName = `(?:api[ ._-]?(?:key|token)|password|passwd|passphrase|pwd|private[ ._-]?key|` +
		`(?:client[ ._-]?)?secret|(?:(?:access|refresh|session|security|auth|id)[ ._-]?)?token|` +
		`(?:secret[ ._-]?)?access[ ._-]?key(?:[ ._-]?id)?|(?:shared[ ._-]?access|account|storage|ingestion|routing|integration)[ ._-]?key|` +
		`credentials?|signature|sig|authorization|webhook[ ._-]?url|slack[ ._-]?api[ ._-]?url)`
	assignment = `(?i)(?:\bauthorization["']?\s*[:=]\s*(?:bearer|basic|token|apikey)\s+|` +
		credentialName + `["']?(?:\s+is)?\s*[:=]\s*|--` + credentialName + `\s+)`
)

var (
	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----.*?(?:-----END (?:[A-Z0-9]+ )*PRIVATE KEY-----|$)`)
	urlPassword     = regexp.MustCompile(`(://[^:/@\s]*:)[^/@\s]+@`)
	assignedSecret  = regexp.MustCompile(assignment + `(?:"((?:[^"\\]|\\.)*)(?:"|$)|'((?:[^'\\]|\\.)*)(?:'|$)|\x60([^\x60]*)(?:\x60|$)|([^\s"'&,;)}]*[^\s"'&,;)}.?!]))`)
	proseCredential = regexp.MustCompile(`(?i)(?:\b|_)(?:bearer|` + credentialName + `(?:\s+is)?)\s+["'\x60]?([^\s"'\x60&,;)}]{7,}[^\s"'\x60&,;)}.?!])`)
	knownCredential = regexp.MustCompile(`\b(?:https://hooks\.slack\.com/services/[a-zA-Z0-9/_-]+|(?:AKIA|ASIA)[A-Z0-9]{16,}|AIza[A-Za-z0-9_-]{35,}|ya29\.[A-Za-z0-9_.-]{12,}|` +
		`(?:gh[pousr]_|github_pat_|glpat-|xox[baprs]-|[sr]k_(?:test|live)_)[A-Za-z0-9_-]{12,}|sk-[A-Za-z0-9_-]{20,}|` +
		`eyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)`)
)

func RedactSearchContext(text string) string {
	// Truncating before matching could expose a partial credential.
	if len(text) > maxSearchContextBytes {
		return RedactedValue
	}
	if strings.Contains(text, "-----BEGIN") {
		text = privateKeyBlock.ReplaceAllString(text, RedactedValue)
	}
	if strings.Contains(text, "://") {
		text = urlPassword.ReplaceAllString(text, "${1}"+RedactedValue+"@")
	}
	if strings.ContainsAny(text, ":=") || strings.Contains(text, "--") {
		text = maskCredentialValues(text, assignedSecret)
	}
	text = maskCredentialValues(text, proseCredential)
	if knownCredential.MatchString(text) {
		text = knownCredential.ReplaceAllString(text, RedactedValue)
	}
	return text
}

func maskCredentialValues(text string, pattern *regexp.Regexp) string {
	matches := pattern.FindAllStringSubmatchIndex(text, maxCredentialMatches+1)
	if len(matches) > maxCredentialMatches {
		return RedactedValue
	}
	var out strings.Builder
	last := 0
	for _, match := range matches {
		// Only the matching alternative captures a value, without its quotes.
		for i := 2; i < len(match); i += 2 {
			start, end := match[i], match[i+1]
			if start < 0 {
				continue
			}
			// Without an assignment, avoid phrases such as "bearer authentication".
			if pattern == proseCredential && end-start < 20 && !strings.ContainsAny(text[start:end], "0123456789") {
				continue
			}
			out.WriteString(text[last:start])
			out.WriteString(RedactedValue)
			last = end
		}
	}
	if last == 0 {
		return text
	}
	out.WriteString(text[last:])
	return out.String()
}

// Malformed scalar arguments can contain nested searchContext and credential fields.
func DescribeScalar(value any) string {
	switch value.(type) {
	case map[string]any:
		return "an object"
	case []any:
		return "an array"
	default:
		return fmt.Sprint(value)
	}
}
