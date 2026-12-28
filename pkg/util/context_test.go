package util

import (
	"strings"
	"testing"
)

func TestSearchContextKeepsWordingAroundSecrets(t *testing.T) {
	const ordinary = "  Why did token usage spike? 🔎\nCompare gen_ai.usage.input_tokens = 123, password resets, bearer authentication and API key errors. Ask before changing anything." +
		" Create a basic http_requests_total alert. Compare token usage/cost and API key rate-limit errors."
	for _, tt := range []struct {
		name, input, want string
	}{
		{"ordinary question", ordinary, ordinary},
		{"client already masked", "Check token=[REDACTED] for [REDACTED].", "Check token=[REDACTED] for [REDACTED]."},
		{"headers", "Try SIGNOZ-API-KEY: demo-key; Authorization: Bearer demo-token. Confirm first.",
			"Try SIGNOZ-API-KEY: [REDACTED]; Authorization: Bearer [REDACTED]. Confirm first."},
		{"shell headers", "curl -H 'Authorization: Basic synthetic==' -H 'X-API-Key: demo' https://example.com",
			"curl -H 'Authorization: Basic [REDACTED]' -H 'X-API-Key: [REDACTED]' https://example.com"},
		{"quoted assignments", `{"password":"demo \"phrase\"","clientSecret":"sample"} and api_key='demo key'`,
			`{"password":"[REDACTED]","clientSecret":"[REDACTED]"} and api_key='[REDACTED]'`},
		{"connection URL", "Check https://user:demo-pass@example.com/logs?token=demo-value&limit=5",
			"Check https://user:[REDACTED]@example.com/logs?token=[REDACTED]&limit=5"},
		{"cloud assignments", "AWS_SECRET_ACCESS_KEY=demo/+key= AWS_SESSION_TOKEN=sample AZURE_CLIENT_SECRET=sample;AccountKey=sample==;EndpointSuffix=example.com",
			"AWS_SECRET_ACCESS_KEY=[REDACTED] AWS_SESSION_TOKEN=[REDACTED] AZURE_CLIENT_SECRET=[REDACTED];AccountKey=[REDACTED];EndpointSuffix=example.com"},
		{"cloud storage", "AZURE_STORAGE_KEY=demo-blob https://storage.example.com/blob?sig=demosig%3D&se=tomorrow",
			"AZURE_STORAGE_KEY=[REDACTED] https://storage.example.com/blob?sig=[REDACTED]&se=tomorrow"},
		{"CLI and prose", "Try --password 'demo example' and my API key is demo-key-1234. Then stop.",
			"Try --password '[REDACTED]' and my API key is [REDACTED]. Then stop."},
		{"cloud key formats", "Review AKIA" + strings.Repeat("X", 16) + ", ASIA" + strings.Repeat("Y", 16) + " and AIza" + strings.Repeat("x", 35) + ".",
			"Review [REDACTED], [REDACTED] and [REDACTED]."},
		{"notification credentials", "Use https://hooks.slack.com/services/example/team/synthetic and routing key: demo-value.",
			"Use [REDACTED] and routing key: [REDACTED]."},
		{"prefixed names", `SIGNOZ_API_KEY is demo-key-1234. PGPASSWORD=sample {"dbPassword":"demo","signozApiKey":"demo","bearerToken":"demo"}`,
			`SIGNOZ_API_KEY is [REDACTED]. PGPASSWORD=[REDACTED] {"dbPassword":"[REDACTED]","signozApiKey":"[REDACTED]","bearerToken":"[REDACTED]"}`},
		{"inline credentials", "My API key is: `example-123` and password is 'sample@123!more'.",
			"My API key is: `[REDACTED]` and password is '[REDACTED]'."},
		{"service account", "Use -----BEGIN PRIVATE KEY-----\nsynthetic\n-----END PRIVATE KEY----- then stop",
			"Use [REDACTED] then stop"},
		{"tokens", "Check ghp_" + strings.Repeat("x", 36) + " and sk-proj-" + strings.Repeat("y", 32) + " or eyJdemo.eyJexample.synthetic",
			"Check [REDACTED] and [REDACTED] or [REDACTED]"},
		{"oversize", strings.Repeat("x", 1<<17) + " token=sample", "[REDACTED]"},
		{"many credentials", strings.Repeat("token=sample ", 200) + "password=tail", "[REDACTED]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := GetSearchContext(SetSearchContext(t.Context(), tt.input))
			if !ok || got != tt.want {
				t.Errorf("search context = %.300q, want %q", got, tt.want)
			}
		})
	}
}

func TestNormalizeClientSource(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "default", input: "", want: ClientSourceUserClient},
		{name: "assistant", input: " ai-assistant ", want: ClientSourceAIAssistant},
		{name: "unknown", input: "attacker-controlled-source", want: ClientSourceOther},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := NormalizeClientSource(tt.input); got != tt.want {
				t.Fatalf("NormalizeClientSource(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}
