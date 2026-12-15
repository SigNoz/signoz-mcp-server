package guardrails

import "testing"

// The client-text lint's own contract: what it flags and what it lets through.
func TestClientTextLintFlagsProseAndAllowsTablesAndHeadings(t *testing.T) {
	tests := []struct {
		line string
		flag bool
	}{
		{"Returns spans — newest first.", true},
		{"Try this.  Now — retry.", true},
		{"#hashtag — not a heading", true},
		{"-- comment — not a banner", true},
		{"Use the plain word: leverage it.", true},
		{"It's worth noting that limits apply.", true},
		{"Works on SigNoz v0.150 and later.", true},
		{"Needs SigNoz release v1.0.0.", true},
		{"Added in v0.144.", true},
		{"has_error            bool      — whether the span has an error", false},
		{"has_error  bool  — whether the span failed — useful for filters", true},
		{"isRoot  — — root spans", true},
		{"isRoot = true         — root spans, the first span of each trace", false},
		{"response_status_code string    — HTTP response status", false},
		{"db.system          string — database system", false},
		{"## 3. metric_promql — PromQL rule", false},
		{"== FIELD NAMES — THREE CATEGORIES ==", false},
		{"--- Example 2: Aggregation query — error count ---", false},
		{"Returns spans; newest first.", false},
		{"Use the latest SigNoz release.", false},
		{GrandfatheredClientTextEmDashes[0], false},
		{GrandfatheredClientTextEmDashes[0] + " New — dash.", true},
	}
	for _, tt := range tests {
		got := len(lintClientLine("x", tt.line)) > 0
		if got != tt.flag {
			t.Errorf("lintClientLine(%q) flagged=%v, want %v", tt.line, got, tt.flag)
		}
	}
}
