package util

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

const MCPDocsURL = "https://signoz.io/docs/ai/signoz-mcp-server/"

// InstanceURLAllowlist denies all hosts when empty. The caller handles the
// operator's own SIGNOZ_URL separately.
type InstanceURLAllowlist struct {
	exact    map[string]struct{}
	suffixes []string
}

// ParseInstanceURLAllowlist accepts comma-separated hosts and wildcard patterns.
// Matching ignores case, scheme, port and path. A leading "*." matches one or
// more subdomain labels and excludes the bare domain.
func ParseInstanceURLAllowlist(raw string) InstanceURLAllowlist {
	al := InstanceURLAllowlist{exact: make(map[string]struct{})}
	for _, entry := range strings.Split(raw, ",") {
		pattern := stripToHostPattern(strings.ToLower(strings.TrimSpace(entry)))
		if pattern == "" {
			continue
		}
		if suffix, ok := strings.CutPrefix(pattern, "*."); ok {
			if suffix != "" {
				al.suffixes = append(al.suffixes, "."+suffix)
			}
			continue
		}
		al.exact[pattern] = struct{}{}
	}
	return al
}

func (a InstanceURLAllowlist) Configured() bool {
	return len(a.exact) > 0 || len(a.suffixes) > 0
}

func (a InstanceURLAllowlist) AllowsHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	// A "%" (IPv6 zone) is not part of the host that gets dialed.
	if host == "" || strings.Contains(host, "%") {
		return false
	}
	if _, ok := a.exact[host]; ok {
		return true
	}
	for _, suffix := range a.suffixes {
		if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// AllowsURL checks only the host of a normalized origin.
func (a InstanceURLAllowlist) AllowsURL(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return a.AllowsHost(parsed.Hostname())
}

// Match url.Hostname(), which omits ports and IPv6 brackets.
func stripToHostPattern(pattern string) string {
	if i := strings.Index(pattern, "://"); i >= 0 {
		pattern = pattern[i+3:]
	}
	if i := strings.IndexAny(pattern, "/?#"); i >= 0 {
		pattern = pattern[:i]
	}
	if host, _, err := net.SplitHostPort(pattern); err == nil {
		return host
	}
	if strings.HasPrefix(pattern, "[") && strings.HasSuffix(pattern, "]") {
		return pattern[1 : len(pattern)-1]
	}
	return pattern
}

func InstanceURLNotPermittedMessage() string {
	return fmt.Sprintf("This SigNoz instance is not served by this MCP endpoint. SigNoz Cloud users must use their "+
		"region's MCP URL (https://mcp.<region>.signoz.cloud/mcp); self-hosted users should run the SigNoz MCP "+
		"server themselves. Docs: %s", MCPDocsURL)
}
