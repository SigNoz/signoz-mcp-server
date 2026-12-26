package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/apiclient"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
)

var (
	// ErrOAuthUnsupported means the instance does not offer OAuth sign-in: it
	// predates it, or has it turned off.
	ErrOAuthUnsupported = errors.New("the SigNoz instance does not support OAuth sign-in")
	// ErrOAuthMisconfigured means the instance advertises endpoints a browser
	// cannot use, which is what an unset external URL looks like.
	ErrOAuthMisconfigured = errors.New("the SigNoz instance advertises an unusable authorization URL")
	// ErrOAuthRejected means SigNoz refused the code or refresh token, so the
	// user has to sign in again.
	ErrOAuthRejected = errors.New("SigNoz rejected the OAuth grant")
)

const (
	oauthTimeout     = 15 * time.Second
	maxOAuthResponse = 64 << 10
)

// OAuthToken is a token pair from the instance's OAuth server.
type OAuthToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

// OAuthClient calls a SigNoz instance's OAuth server. It holds no credential:
// the grant in the request body is the credential.
type OAuthClient struct {
	signoz *SigNoz
}

func NewOAuthClient(log *slog.Logger, baseURL string, customHeaders map[string]string) *OAuthClient {
	return &OAuthClient{signoz: NewClient(log, baseURL, "", "", customHeaders)}
}

// AuthorizationEndpoint returns the URL the instance wants browsers sent to.
// The caller decides whether its host may be trusted.
func (c *OAuthClient) AuthorizationEndpoint(ctx context.Context) (*url.URL, error) {
	req, err := apiclient.NewGetOAuthServerMetadataRequest(c.signoz.apiServer())
	if err != nil {
		return nil, fmt.Errorf("create OAuth metadata request: %w", err)
	}
	status, body, err := c.do(ctx, req)
	if err != nil {
		return nil, err
	}

	switch {
	case status == http.StatusNotFound && isHTMLBody(body):
		return nil, fmt.Errorf("%w: status %d", ErrInstanceNotFound, status)
	case status == http.StatusNotFound:
		return nil, ErrOAuthUnsupported
	case status != http.StatusOK:
		return nil, newHTTPStatusError(status, nil)
	case isHTMLBody(body):
		// SigNoz serves its web app for routes it does not have.
		return nil, ErrOAuthUnsupported
	}

	var metadata struct {
		AuthorizationEndpoint string `json:"authorization_endpoint"`
	}
	if err := json.Unmarshal(body, &metadata); err != nil {
		c.warnContract(ctx, req, "metadata is not valid JSON")
		return nil, ErrOAuthMisconfigured
	}
	endpoint, err := url.Parse(metadata.AuthorizationEndpoint)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") || endpoint.Host == "" || endpoint.User != nil {
		return nil, ErrOAuthMisconfigured
	}
	return endpoint, nil
}

func (c *OAuthClient) ExchangeCode(ctx context.Context, clientID, code, codeVerifier, redirectURI string) (*OAuthToken, error) {
	return c.token(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {codeVerifier},
		"redirect_uri":  {redirectURI},
	})
}

func (c *OAuthClient) Refresh(ctx context.Context, clientID, refreshToken string) (*OAuthToken, error) {
	return c.token(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshToken},
	})
}

func (c *OAuthClient) token(ctx context.Context, form url.Values) (*OAuthToken, error) {
	const contentType = "application/x-www-form-urlencoded"
	req, err := apiclient.NewCreateOAuthTokenRequestWithBody(c.signoz.apiServer(), contentType, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create OAuth token request: %w", err)
	}
	status, body, err := c.do(ctx, req)
	if err != nil {
		return nil, err
	}

	if status != http.StatusOK {
		var oauthErr struct {
			Code        string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &oauthErr)
		c.signoz.logger.WarnContext(ctx, "SigNoz refused an OAuth token request",
			slog.Int("status", status),
			slog.String("oauth.error_code", oauthErr.Code),
			slog.String("oauth.error_description", oauthErr.Description),
			slog.String("oauth.grant_type", form.Get("grant_type")))
		switch oauthErr.Code {
		case "invalid_grant", "invalid_client", "unauthorized_client":
			return nil, fmt.Errorf("%w: %s", ErrOAuthRejected, oauthErr.Code)
		}
		return nil, newHTTPStatusError(status, nil)
	}

	var token OAuthToken
	if err := json.Unmarshal(body, &token); err != nil ||
		token.AccessToken == "" || token.RefreshToken == "" || token.ExpiresIn <= 0 {
		c.warnContract(ctx, req, "token response lacks access_token, refresh_token or expires_in")
		return nil, errors.New("unexpected OAuth token response from SigNoz")
	}
	return &token, nil
}

// warnContract never includes the body: it can hold tokens.
func (c *OAuthClient) warnContract(ctx context.Context, req *http.Request, problem string) {
	c.signoz.logger.WarnContext(ctx, "SigNoz OAuth response did not match the expected contract",
		slog.String("url.path", req.URL.Path), slog.String("problem", problem))
}

// do makes one attempt. A retried code exchange would fail: codes are single use.
func (c *OAuthClient) do(ctx context.Context, req *http.Request) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(c.signoz.ensureTenantContext(ctx), oauthTimeout)
	defer cancel()
	req = req.WithContext(ctx)
	contentType := req.Header.Get(ContentType)
	c.signoz.setRequestHeaders(ctx, req, false)
	if contentType != "" {
		req.Header.Set(ContentType, contentType)
	}

	resp, err := c.signoz.httpClient.Do(req)
	if err != nil {
		c.signoz.logger.ErrorContext(ctx, "SigNoz OAuth request failed",
			slog.String("url.path", req.URL.Path), logpkg.ErrAttr(err))
		return 0, nil, fmt.Errorf("failed to reach SigNoz: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxOAuthResponse))
	if err != nil {
		return 0, nil, fmt.Errorf("failed to read SigNoz OAuth response: %w", err)
	}
	return resp.StatusCode, body, nil
}
