package util

import "testing"

func TestResourceWebURL(t *testing.T) {
	cases := []struct {
		name         string
		base         string
		resourceType string
		id           string
		want         string
		wantOK       bool
	}{
		{"dashboard", "https://signoz.example.com", "dashboard", "019a2e3d-uuid", "https://signoz.example.com/dashboard/019a2e3d-uuid", true},
		{"dashboard base path", "https://observe.example.com/signoz", "dashboard", "x", "https://observe.example.com/signoz/dashboard/x", true},
		{"AI overview", "https://observe.example.com/signoz/", "system_dashboard", "ai-o11y-overview", "https://observe.example.com/signoz/ai-observability/overview", true},
		{"alert base path", "https://observe.example.com/signoz", "alert", "rule-123", "https://observe.example.com/signoz/alerts/overview?ruleId=rule-123", true},
		{"trailing slash base", "https://signoz.example.com/", "dashboard", "x", "https://signoz.example.com/dashboard/x", true},
		{"alert", "https://signoz.example.com", "alert", "rule-123", "https://signoz.example.com/alerts/overview?ruleId=rule-123", true},
		{"service with space", "https://signoz.example.com", "service", "cart service", "https://signoz.example.com/services/cart%20service", true},
		{"service with slash", "https://signoz.example.com", "service", "a/b", "https://signoz.example.com/services/a%2Fb", true},
		{"trace", "https://signoz.example.com", "trace", "e4dfc429fd5655656d46a0e9db386296", "https://signoz.example.com/trace/e4dfc429fd5655656d46a0e9db386296", true},
		// The trace page opens on its Thread tab when the tab query parameter names it.
		{"thread", "https://observe.example.com/signoz/", "thread", "e4dfc429fd5655656d46a0e9db386296", "https://observe.example.com/signoz/trace/e4dfc429fd5655656d46a0e9db386296?tab=thread", true},
		{"empty base omits", "", "dashboard", "x", "", false},
		{"empty id omits", "https://signoz.example.com", "dashboard", "", "", false},
		{"unknown type omits", "https://signoz.example.com", "log", "x", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ResourceWebURL(tc.base, tc.resourceType, tc.id)
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tc.wantOK)
			}
			if got != tc.want {
				t.Fatalf("url = %q, want %q", got, tc.want)
			}
		})
	}
}
