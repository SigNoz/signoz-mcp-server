package config

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/pkg/analytics"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
)

type Config struct {
	URL           string
	APIKey        string
	LogLevel      string
	TransportMode string
	Host          string
	Port          string

	// ImpersonationEnabled lets requests that carry no credential go to URL
	// without an API key, for a SigNoz that impersonates its root user
	// (SIGNOZ_IDENTN_IMPERSONATION_ENABLED) and so checks no API keys.
	ImpersonationEnabled bool

	OAuthEnabled     bool
	OAuthTokenSecret string
	OAuthIssuerURL   string
	AccessTokenTTL   time.Duration
	RefreshTokenTTL  time.Duration
	AuthCodeTTL      time.Duration

	// Client cache settings for multi-tenant mode
	ClientCacheSize int
	ClientCacheTTL  time.Duration

	CustomHeaders map[string]string

	// InstanceURLAllowlist restricts which SigNoz backend hosts the
	// (multi-tenant) server will proxy to. Empty => only URL is allowed.
	InstanceURLAllowlist util.InstanceURLAllowlist

	// Analytics settings
	AnalyticsEnabled bool
	SegmentKey       string

	// Feedback is agent feedback from signoz_submit_feedback. It goes to
	// SegmentKey when that is set, and does not depend on AnalyticsEnabled.
	Feedback analytics.FeedbackConfig

	DocsRefreshInterval time.Duration
	DocsRefreshDisabled bool
	SkillsDisabled      bool

	// MaxRequestBytes caps the size of an inbound MCP HTTP request body.
	MaxRequestBytes int

	OpenAIAppsChallengeToken string
}

const (
	SignozURL     = "SIGNOZ_URL"
	SignozApiKey  = "SIGNOZ_API_KEY"
	LogLevel      = "LOG_LEVEL"
	TransportMode = "TRANSPORT_MODE"
	MCPHost       = "MCP_SERVER_HOST"
	MCPPort       = "MCP_SERVER_PORT"

	SignozCustomHeaders     = "SIGNOZ_CUSTOM_HEADERS"
	InstanceURLAllowlistEnv = "SIGNOZ_INSTANCE_URL_ALLOWLIST"
	ImpersonationEnabledEnv = "SIGNOZ_IMPERSONATION_ENABLED"
	ClientCacheSize         = "CLIENT_CACHE_SIZE"
	ClientCacheTTL          = "CLIENT_CACHE_TTL_MINUTES"

	AnalyticsEnabledEnv = "ANALYTICS_ENABLED"
	SegmentKeyEnv       = "SEGMENT_KEY"

	OAuthEnabledEnv         = "OAUTH_ENABLED"
	OAuthTokenSecretEnv     = "OAUTH_TOKEN_SECRET"
	OAuthIssuerURLEnv       = "OAUTH_ISSUER_URL"
	OAuthAccessTTLMinutes   = "OAUTH_ACCESS_TOKEN_TTL_MINUTES"
	OAuthRefreshTTLMinutes  = "OAUTH_REFRESH_TOKEN_TTL_MINUTES"
	OAuthAuthCodeTTLSeconds = "OAUTH_AUTH_CODE_TTL_SECONDS"

	DocsRefreshIntervalEnv     = "SIGNOZ_DOCS_REFRESH_INTERVAL"
	DocsFullRefreshIntervalEnv = "SIGNOZ_DOCS_FULL_REFRESH_INTERVAL"

	MaxRequestBytesEnv = "MCP_MAX_REQUEST_BYTES"
	SkillsEnabledEnv   = "MCP_SKILLS_ENABLED"

	OpenAIAppsChallengeTokenEnv = "OPENAI_APPS_CHALLENGE_TOKEN"

	defaultClientCacheSize       = 256
	defaultClientCacheTTLMinutes = 30
	defaultAccessTTLMinutes      = 60    // 1 hour
	defaultRefreshTTLMinutes     = 43200 // 30 days
	defaultAuthCodeTTLSeconds    = 600
	defaultDocsRefreshInterval   = 6 * time.Hour
	legacyDocsRefreshInterval    = 24 * time.Hour
	// defaultMaxRequestBytes bounds inbound MCP request bodies; 4 MiB is far
	// above any legitimate tool-call payload (incl. dashboard imports).
	defaultMaxRequestBytes = 4 << 20 // 4 MiB
)

func LoadConfig() (*Config, error) {
	// Trim trailing slash from URL to prevent double-slash issues in API paths
	url := strings.TrimSuffix(getEnv(SignozURL, ""), "/")

	cacheSize := getEnvInt(ClientCacheSize, defaultClientCacheSize)
	cacheTTLMinutes := getEnvInt(ClientCacheTTL, defaultClientCacheTTLMinutes)
	accessTTLMinutes := getEnvInt(OAuthAccessTTLMinutes, defaultAccessTTLMinutes)
	refreshTTLMinutes := getEnvInt(OAuthRefreshTTLMinutes, defaultRefreshTTLMinutes)
	authCodeTTLSeconds := getEnvInt(OAuthAuthCodeTTLSeconds, defaultAuthCodeTTLSeconds)
	skillsEnabled, err := strconv.ParseBool(getEnv(SkillsEnabledEnv, "true"))
	if err != nil {
		return nil, fmt.Errorf("%s must be true or false", SkillsEnabledEnv)
	}
	docsRefreshInterval, docsRefreshDisabled := getEnvRefreshInterval(DocsRefreshIntervalEnv, defaultDocsRefreshInterval)
	if strings.TrimSpace(os.Getenv(DocsFullRefreshIntervalEnv)) != "" {
		log.Printf("WARN: %s is deprecated and only applies when %s is off", DocsFullRefreshIntervalEnv, DocsRefreshIntervalEnv)
	}
	if docsRefreshDisabled {
		// Preserve the cadence of deployments that ran only the old full-refresh schedule.
		docsRefreshInterval, docsRefreshDisabled = getEnvRefreshInterval(DocsFullRefreshIntervalEnv, legacyDocsRefreshInterval)
	}

	// Parse custom headers from SIGNOZ_CUSTOM_HEADERS env var (format: "Key1:Value1,Key2:Value2")
	customHeaders := make(map[string]string)
	if headersStr := getEnv(SignozCustomHeaders, ""); headersStr != "" {
		for _, pair := range strings.Split(headersStr, ",") {
			parts := strings.SplitN(pair, ":", 2)
			if len(parts) != 2 {
				log.Printf("WARN: skipping malformed custom header entry (missing ':'): %q", strings.TrimSpace(pair))
			} else if strings.TrimSpace(parts[0]) == "" {
				log.Printf("WARN: skipping custom header entry with empty name: %q", strings.TrimSpace(pair))
			} else {
				customHeaders[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
			}
		}
	}

	instanceURLAllowlist := util.ParseInstanceURLAllowlist(getEnv(InstanceURLAllowlistEnv, ""))
	if instanceURLAllowlist.Configured() {
		log.Printf("INFO: SigNoz URL allowlist enabled via %s; only matching SigNoz hosts will be served", InstanceURLAllowlistEnv)
	}

	impersonationEnabled := getEnvBool(ImpersonationEnabledEnv, false)
	if impersonationEnabled {
		log.Printf("WARN: %s is set; requests that carry no credential go to %s without an API key", ImpersonationEnabledEnv, SignozURL)
	}

	return &Config{
		URL:                  url,
		APIKey:               getEnv(SignozApiKey, ""),
		LogLevel:             getEnv(LogLevel, "info"),
		TransportMode:        getEnv(TransportMode, "stdio"),
		Host:                 getEnv(MCPHost, ""),
		Port:                 getEnv(MCPPort, "8000"),
		ImpersonationEnabled: impersonationEnabled,
		OAuthEnabled:         getEnvBool(OAuthEnabledEnv, false),
		OAuthTokenSecret:     getEnv(OAuthTokenSecretEnv, ""),
		OAuthIssuerURL:       strings.TrimSuffix(getEnv(OAuthIssuerURLEnv, ""), "/"),
		AccessTokenTTL:       time.Duration(accessTTLMinutes) * time.Minute,
		RefreshTokenTTL:      time.Duration(refreshTTLMinutes) * time.Minute,
		AuthCodeTTL:          time.Duration(authCodeTTLSeconds) * time.Second,
		ClientCacheSize:      cacheSize,
		ClientCacheTTL:       time.Duration(cacheTTLMinutes) * time.Minute,
		CustomHeaders:        customHeaders,
		InstanceURLAllowlist: instanceURLAllowlist,
		AnalyticsEnabled:     getEnvBool(AnalyticsEnabledEnv, false),
		SegmentKey:           getEnv(SegmentKeyEnv, ""),
		Feedback:             analytics.FeedbackConfigFromEnv(getEnv(SegmentKeyEnv, "")),
		DocsRefreshInterval:  docsRefreshInterval,
		DocsRefreshDisabled:  docsRefreshDisabled,
		SkillsDisabled:       !skillsEnabled,
		MaxRequestBytes:      getEnvInt(MaxRequestBytesEnv, defaultMaxRequestBytes),

		OpenAIAppsChallengeToken: getEnv(OpenAIAppsChallengeTokenEnv, ""),
	}, nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.Atoi(value); err == nil && parsed > 0 {
			return parsed
		}
	}
	return defaultValue
}

func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if parsed, err := strconv.ParseBool(value); err == nil {
			return parsed
		}
	}
	return defaultValue
}

// getEnvRefreshInterval parses a scheduled-refresh interval. "0" (or a
// duration equal to zero, or off/disabled/false) disables the schedule and
// returns (default, true) so callers still have a sane interval for any
// non-scheduled use. Invalid values warn and fall back to the default.
func getEnvRefreshInterval(key string, defaultValue time.Duration) (time.Duration, bool) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return defaultValue, false
	}
	switch strings.ToLower(value) {
	case "0", "off", "disabled", "false":
		return defaultValue, true
	}
	parsed, err := time.ParseDuration(value)
	if err == nil && parsed == 0 {
		return defaultValue, true
	}
	if err == nil && parsed > 0 {
		return parsed, false
	}
	log.Printf("WARN: invalid duration for %s=%q; using %s", key, value, defaultValue)
	return defaultValue, false
}

// ResolveInstanceURL returns URL for a client-supplied SigNoz URL of the
// operator's own instance, path included, so every later comparison and
// request uses the configured value. Any other URL is returned unchanged.
func (c *Config) ResolveInstanceURL(signozURL string) string {
	if util.SameSigNozOrigin(signozURL, c.URL) {
		return c.URL
	}
	return signozURL
}

// AllowsInstanceURL reports whether a client-supplied SigNoz origin may be
// proxied to: the operator's own URL always, any other host only through the
// allowlist.
func (c *Config) AllowsInstanceURL(signozURL string) bool {
	return util.SameSigNozOrigin(signozURL, c.URL) || c.InstanceURLAllowlist.AllowsURL(signozURL)
}

func (c *Config) ValidateConfig() error {
	// Only the operator's own instance is trusted without a credential, and an
	// OAuth challenge would never be sent, since such requests are served.
	if c.ImpersonationEnabled {
		if c.URL == "" {
			return fmt.Errorf("%s is required when %s is set", SignozURL, ImpersonationEnabledEnv)
		}
		if c.OAuthEnabled {
			return fmt.Errorf("%s cannot be used with %s", ImpersonationEnabledEnv, OAuthEnabledEnv)
		}
	}

	// In HTTP mode, API key can come from Authorization header, so it's optional.
	// In stdio mode, API key must be provided via environment variable.
	if c.TransportMode == "stdio" && c.APIKey == "" && !c.ImpersonationEnabled {
		return fmt.Errorf("SIGNOZ_API_KEY is required for stdio mode")
	}

	if c.TransportMode == "stdio" && c.URL == "" {
		return fmt.Errorf("SIGNOZ_URL is required for stdio mode")
	}

	if c.TransportMode == "http" {
		if c.Port == "" {
			return fmt.Errorf("MCP_SERVER_PORT is required for HTTP transport mode")
		}
		if c.URL == "" && !c.InstanceURLAllowlist.Configured() {
			return fmt.Errorf("%s is required for HTTP transport mode when %s is not set", InstanceURLAllowlistEnv, SignozURL)
		}
	}

	if c.OAuthEnabled {
		if len(c.OAuthTokenSecret) < 32 {
			return fmt.Errorf("OAUTH_TOKEN_SECRET is required and must be at least 32 bytes when OAUTH_ENABLED=true")
		}
		if c.OAuthIssuerURL == "" {
			return fmt.Errorf("OAUTH_ISSUER_URL is required when OAUTH_ENABLED=true")
		}
	}
	return nil
}
