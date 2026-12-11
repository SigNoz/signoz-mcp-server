package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

func TestLoadConfig_CustomHeaders(t *testing.T) {
	tests := []struct {
		name            string
		envValue        string
		expectedHeaders map[string]string
	}{
		{
			name:            "empty env var produces empty map",
			envValue:        "",
			expectedHeaders: map[string]string{},
		},
		{
			name:     "single header pair",
			envValue: "X-Custom-Auth:my-token",
			expectedHeaders: map[string]string{
				"X-Custom-Auth": "my-token",
			},
		},
		{
			name:     "multiple header pairs",
			envValue: "CF-Access-Client-Id:abc123.access,CF-Access-Client-Secret:secret456",
			expectedHeaders: map[string]string{
				"CF-Access-Client-Id":     "abc123.access",
				"CF-Access-Client-Secret": "secret456",
			},
		},
		{
			name:     "whitespace is trimmed",
			envValue: " Key1 : Value1 , Key2 : Value2 ",
			expectedHeaders: map[string]string{
				"Key1": "Value1",
				"Key2": "Value2",
			},
		},
		{
			name:     "value containing colon is preserved",
			envValue: "Authorization:Bearer my-jwt-token:with:colons",
			expectedHeaders: map[string]string{
				"Authorization": "Bearer my-jwt-token:with:colons",
			},
		},
		{
			name:     "malformed entry without colon is skipped",
			envValue: "ValidKey:ValidValue,MalformedEntry",
			expectedHeaders: map[string]string{
				"ValidKey": "ValidValue",
			},
		},
		{
			name:     "empty header name is skipped",
			envValue: ":some-value,ValidKey:ValidValue",
			expectedHeaders: map[string]string{
				"ValidKey": "ValidValue",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("SIGNOZ_URL", "http://localhost:8080")
			t.Setenv("SIGNOZ_API_KEY", "test-key")

			if tt.envValue != "" {
				t.Setenv("SIGNOZ_CUSTOM_HEADERS", tt.envValue)
			}

			cfg, err := LoadConfig()
			require.NoError(t, err)
			assert.Equal(t, tt.expectedHeaders, cfg.CustomHeaders)
		})
	}
}

func TestResolveInstanceURL(t *testing.T) {
	cfg := &Config{URL: "https://signoz.example.com:443/signoz"}
	require.Equal(t, "https://signoz.example.com:443/signoz", cfg.ResolveInstanceURL("https://signoz.example.com"))
	require.Equal(t, "https://signoz.example.com:443/signoz", cfg.ResolveInstanceURL("https://SIGNOZ.example.com:443"))
	require.Equal(t, "https://other.example.com", cfg.ResolveInstanceURL("https://other.example.com"))
	require.Equal(t, "https://tenant.example.com", (&Config{}).ResolveInstanceURL("https://tenant.example.com"))
}

func TestValidateConfig_HTTPAllowsCredentialsFromHeaders(t *testing.T) {
	cfg := &Config{
		TransportMode:        "http",
		Port:                 "8000",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("*.us.signoz.cloud"),
	}

	require.NoError(t, cfg.ValidateConfig())
}

func TestValidateConfig_HTTPRequiresInstanceURLOrAllowlist(t *testing.T) {
	cfg := &Config{TransportMode: "http", Port: "8000"}
	require.ErrorContains(t, cfg.ValidateConfig(), "SIGNOZ_INSTANCE_URL_ALLOWLIST is required")

	cfg.URL = "https://signoz.example.com"
	require.NoError(t, cfg.ValidateConfig())
}

func TestAllowsInstanceURL(t *testing.T) {
	cfg := &Config{
		URL:                  "https://signoz.example.com",
		InstanceURLAllowlist: util.ParseInstanceURLAllowlist("*.us.signoz.cloud"),
	}
	require.True(t, cfg.AllowsInstanceURL("https://signoz.example.com"))
	require.True(t, cfg.AllowsInstanceURL("https://SIGNOZ.example.com"))
	require.True(t, cfg.AllowsInstanceURL("https://signoz.example.com:443"))
	require.True(t, cfg.AllowsInstanceURL("https://demo.us.signoz.cloud"))
	require.False(t, cfg.AllowsInstanceURL("https://10.0.0.5:9000"))
	require.False(t, (&Config{URL: "https://signoz.example.com"}).AllowsInstanceURL("http://169.254.169.254"))
}

func TestLoadConfig_HTTPHostDefaultsToAllInterfaces(t *testing.T) {
	t.Setenv(MCPHost, "")

	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.Host)
}

func TestLoadConfig_HTTPHostCanBeConfigured(t *testing.T) {
	t.Setenv(MCPHost, "127.0.0.1")

	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", cfg.Host)
}

func TestValidateConfig_StdioRequiresConfiguredCredentials(t *testing.T) {
	cfg := &Config{
		TransportMode: "stdio",
	}

	require.ErrorContains(t, cfg.ValidateConfig(), "SIGNOZ_API_KEY is required")
}

func TestValidateConfig_ImpersonationStartsWithoutAPIKey(t *testing.T) {
	t.Setenv(TransportMode, "stdio")
	t.Setenv(SignozURL, "http://localhost:8080")
	t.Setenv(SignozApiKey, "")
	t.Setenv("SIGNOZ_IMPERSONATION_ENABLED", "true")

	cfg, err := LoadConfig()
	require.NoError(t, err)
	require.NoError(t, cfg.ValidateConfig())
}

func TestValidateConfig_ImpersonationNeedsSigNozURLAndNoOAuth(t *testing.T) {
	t.Setenv("SIGNOZ_IMPERSONATION_ENABLED", "true")
	t.Setenv(SignozApiKey, "")

	t.Run("http without SIGNOZ_URL", func(t *testing.T) {
		t.Setenv(TransportMode, "http")
		t.Setenv(SignozURL, "")
		t.Setenv(InstanceURLAllowlistEnv, "*.us.signoz.cloud")

		cfg, err := LoadConfig()
		require.NoError(t, err)
		require.ErrorContains(t, cfg.ValidateConfig(), "SIGNOZ_URL is required when SIGNOZ_IMPERSONATION_ENABLED is set")
	})

	t.Run("with OAuth", func(t *testing.T) {
		t.Setenv(TransportMode, "http")
		t.Setenv(SignozURL, "http://localhost:8080")
		t.Setenv(OAuthEnabledEnv, "true")
		t.Setenv(OAuthTokenSecretEnv, strings.Repeat("s", 32))
		t.Setenv(OAuthIssuerURLEnv, "https://mcp.example.com")

		cfg, err := LoadConfig()
		require.NoError(t, err)
		require.ErrorContains(t, cfg.ValidateConfig(), "SIGNOZ_IMPERSONATION_ENABLED cannot be used with OAUTH_ENABLED")
	})
}
