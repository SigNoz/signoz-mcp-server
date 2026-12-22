package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
)

const (
	externalURLCacheTTL = 15 * time.Minute
	externalURLRetryTTL = time.Minute
	globalConfigTimeout = 3 * time.Second
)

func (s *SigNoz) globalConfig(ctx context.Context) (json.RawMessage, error) {
	return s.callAPI(ctx, globalConfigTimeout, func(ctx context.Context, api *apiclient.Client) (*http.Response, error) {
		return api.GetGlobalConfig(ctx)
	})
}

// Exporters need the current setting. A cached browser URL or an API origin
// is never a fallback for ingestion.
func (s *SigNoz) GetIngestionURL(ctx context.Context) (*url.URL, error) {
	body, err := s.globalConfig(ctx)
	if err != nil {
		return nil, err
	}
	var config struct {
		Status string `json:"status"`
		Data   struct {
			IngestionURL *string `json:"ingestion_url"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &config) != nil || config.Status != "success" || config.Data.IngestionURL == nil {
		return nil, errors.New("missing or invalid data.ingestion_url")
	}
	u, err := parseGlobalURL(*config.Data.IngestionURL)
	if err != nil || u == nil {
		return nil, err
	}
	// Unlike browser links, ingestion paths may carry a tenant secret.
	if (u.Path != "" && u.Path != "/") || u.RawPath != "" || strings.Contains(u.Host, "%") || strings.HasSuffix(u.Host, ":") {
		return nil, errors.New("ingestion URL is not a safe origin")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil, errors.New("invalid ingestion port")
		}
	}
	u.Host = strings.ToLower(u.Host)
	u.Path = ""
	return u, nil
}

// GetExternalURL discovers browser links without changing the API destination.
// Cache empty results too so an unconfigured instance does not add a request to
// every tool call. Auth failures remain errors and are never cached as fallbacks.
func (s *SigNoz) GetExternalURL(ctx context.Context) (string, error) {
	s.webURLMu.Lock()
	defer s.webURLMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if time.Now().Before(s.webURLExpiresAt) {
		return s.cachedWebURL, nil
	}

	data, err := s.globalConfig(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var statusErr *HTTPStatusError
		status := 0
		if errors.As(err, &statusErr) {
			status = statusErr.StatusCode
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				return "", err
			}
		}
		s.logger.WarnContext(ctx, "SigNoz global configuration unavailable; using API URL for resource links", slog.Int("status", status))
		s.cachedWebURL = ""
		s.webURLExpiresAt = time.Now().Add(externalURLRetryTTL)
		return "", nil
	}

	// A required generated string cannot distinguish missing/null from unset.
	var config struct {
		Data *struct {
			ExternalURL *string `json:"external_url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &config); err != nil || config.Data == nil || config.Data.ExternalURL == nil {
		s.logger.WarnContext(ctx, "SigNoz global configuration is missing a readable data.external_url; using API URL for resource links")
		s.cachedWebURL = ""
		s.webURLExpiresAt = time.Now().Add(externalURLRetryTTL)
		return "", nil
	}

	externalURL, err := parseGlobalURL(*config.Data.ExternalURL)
	if err != nil {
		// Never include the configured value or a net/url parse error: malformed
		// upstream configuration can contain accidentally embedded credentials.
		s.logger.WarnContext(ctx, "SigNoz global external_url is invalid; using API URL for resource links", slog.String("reason", err.Error()))
		s.cachedWebURL = ""
		s.webURLExpiresAt = time.Now().Add(externalURLRetryTTL)
		return "", nil
	}
	s.cachedWebURL = ""
	if externalURL != nil {
		s.cachedWebURL = strings.TrimRight(externalURL.String(), "/")
	}
	s.webURLExpiresAt = time.Now().Add(externalURLCacheTTL)
	return s.cachedWebURL, nil
}

func parseGlobalURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "<unset>" || raw == "//<unset>" || raw == "//%3Cunset%3E" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("malformed URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return nil, fmt.Errorf("expected an absolute HTTP(S) URL")
	}
	if u.User != nil || strings.ContainsAny(raw, "?#") {
		return nil, fmt.Errorf("credentials, queries and fragments are not supported")
	}
	if addr, err := netip.ParseAddr(u.Hostname()); err == nil && addr.IsUnspecified() {
		return nil, fmt.Errorf("unspecified bind addresses are not browser destinations")
	}
	return u, nil
}
