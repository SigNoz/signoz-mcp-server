package querybuilder

import "strings"

// QuoteFilterLiteral follows SigNoz's FilterStringLiteral rules. Escaping backslashes
// first keeps the escape added for each apostrophe intact.
func QuoteFilterLiteral(value string) string {
	escaped := strings.ReplaceAll(value, "\\", "\\\\")
	escaped = strings.ReplaceAll(escaped, "'", "\\'")
	return "'" + escaped + "'"
}
