package oauth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/internal/config"
	"github.com/SigNoz/signoz-mcp-server/internal/connectui"
	"github.com/SigNoz/signoz-mcp-server/pkg/analytics"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	otelpkg "github.com/SigNoz/signoz-mcp-server/pkg/otel"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"golang.org/x/time/rate"
)

const csrfCookieName = "signoz_mcp_oauth_csrf"

const (
	maxRegistrationBytes = 16 << 10
	maxClientNameBytes   = 256
	maxRedirectURIs      = 10
	maxRedirectURIBytes  = 1024
	maxClientIDBytes     = 2048
	registrationsPerSec  = 5
	registrationBurst    = 30
)

// AnalyticsEmitter uses the validated tenant credential to resolve the event's orgId.
// A nil emitter disables OAuth analytics.
type AnalyticsEmitter func(ctx context.Context, event string, credential Credential, props map[string]any)

type Handler struct {
	logger              *slog.Logger
	config              *config.Config
	tokenSecret         []byte
	emitEvent           AnalyticsEmitter
	meters              *otelpkg.Meters
	registrationLimiter *rate.Limiter
}

type registerClientRequest struct {
	ClientName   string   `json:"client_name"`
	RedirectURIs []string `json:"redirect_uris"`
}

type registerClientResponse struct {
	ClientID                string   `json:"client_id"`
	ClientIDIssuedAt        int64    `json:"client_id_issued_at"`
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
}

// Share mcp.auth.failure_reason with mcp-server so one alert covers both paths.
const authFailureDisallowedSignozURL = "disallowed_signoz_url"

// Separate expired workspaces from connectivity incidents in mcp.auth.failure_reason.
const (
	authFailureInstanceNotFound    = "instance_not_found"
	authFailureInstanceUnreachable = "instance_unreachable"
	authFailureUnexpectedHTML      = "unexpected_html"
	authFailureMCPServerURL        = "mcp_server_url"
)

type authorizeTemplateData struct {
	ClientID            string
	ClientName          string
	RedirectURI         string
	AuthorizePath       string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Scope               string
	CSRFToken           string
	SignozURL           string

	SignInEnabled bool
	APIKeyChosen  bool
	ErrorMessage  string
	ErrorCode     string
	// FailureReason is for telemetry only. Keep it out of the HTML.
	FailureReason string
}

// Show the destination without exposing callback parameters or user info.
func (d authorizeTemplateData) ReturnTo() string {
	u, err := url.Parse(d.RedirectURI)
	if err != nil {
		return ""
	}
	if u.Scheme == "https" || u.Scheme == "http" {
		return u.Scheme + "://" + u.Host
	}
	return u.Scheme + ":"
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
}

func NewHandler(logger *slog.Logger, cfg *config.Config, emitEvent AnalyticsEmitter, meters *otelpkg.Meters) *Handler {
	return &Handler{
		logger:              logger,
		config:              cfg,
		tokenSecret:         []byte(cfg.OAuthTokenSecret),
		emitEvent:           emitEvent,
		meters:              meters,
		registrationLimiter: rate.NewLimiter(registrationsPerSec, registrationBurst),
	}
}

func (h *Handler) emit(ctx context.Context, event string, credential Credential, props map[string]any) {
	if h.emitEvent == nil {
		return
	}
	h.emitEvent(ctx, event, credential, props)
}

func (h *Handler) HandleProtectedResourceMetadata(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 h.issuerURL() + "/mcp",
		"authorization_servers":    []string{h.issuerURL()},
		"bearer_methods_supported": []string{"header"},
	})
}

func (h *Handler) HandleAuthorizationServerMetadata(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                h.issuerURL(),
		"authorization_endpoint":                h.issuerURL() + "/oauth/authorize",
		"token_endpoint":                        h.issuerURL() + "/oauth/token",
		"registration_endpoint":                 h.issuerURL() + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
	})
}

func readRegistrationBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if r.ContentLength > maxRegistrationBytes {
		return nil, &http.MaxBytesError{Limit: maxRegistrationBytes}
	}
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxRegistrationBytes))
}

func (h *Handler) HandleRegisterClient(w http.ResponseWriter, r *http.Request) {
	if !h.registrationLimiter.Allow() {
		// The bucket refills in fractions of a second. Retry-After takes whole seconds.
		w.Header().Set("Retry-After", "1")
		h.writeOAuthError(r, w, http.StatusTooManyRequests, "temporarily_unavailable",
			"Too many registration attempts. Wait for the delay in the Retry-After header.")
		return
	}

	body, err := readRegistrationBody(w, r)
	if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
		h.writeOAuthError(r, w, http.StatusRequestEntityTooLarge, "invalid_client_metadata",
			fmt.Sprintf("registration request body must be at most %d bytes", maxRegistrationBytes))
		return
	}
	var req registerClientRequest
	if err != nil || json.Unmarshal(body, &req) != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_client_metadata", "request body must be a single JSON object")
		return
	}
	if len(req.ClientName) > maxClientNameBytes {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_client_metadata",
			fmt.Sprintf("client_name must be at most %d bytes", maxClientNameBytes))
		return
	}

	req.ClientName = strings.TrimSpace(req.ClientName)
	if req.ClientName == "" {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_client_metadata", "client_name is required")
		return
	}
	if len(req.RedirectURIs) == 0 {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_redirect_uri", "at least one redirect URI is required")
		return
	}
	if len(req.RedirectURIs) > maxRedirectURIs {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_redirect_uri",
			fmt.Sprintf("redirect_uris must contain at most %d entries", maxRedirectURIs))
		return
	}

	for _, redirectURI := range req.RedirectURIs {
		if err := validateRedirectURI(redirectURI); err != nil {
			h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_redirect_uri", err.Error())
			return
		}
	}

	// Keep the encoded size stable for identical metadata near the client_id limit.
	createdAt := time.Now().UTC().Truncate(time.Second)
	clientID, err := EncryptClientID(req.RedirectURIs, req.ClientName, createdAt, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to register client")
		return
	}
	if len(clientID) > maxClientIDBytes {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_client_metadata",
			fmt.Sprintf("The encoded client_id exceeds %d bytes. Shorten client_name or reduce the redirect_uris list.", maxClientIDBytes))
		return
	}

	h.writeJSON(w, http.StatusCreated, registerClientResponse{
		ClientID:                clientID,
		ClientIDIssuedAt:        createdAt.Unix(),
		ClientName:              req.ClientName,
		RedirectURIs:            req.RedirectURIs,
		GrantTypes:              []string{"authorization_code", "refresh_token"},
		ResponseTypes:           []string{"code"},
		TokenEndpointAuthMethod: "none",
	})
}

func (h *Handler) HandleAuthorizePage(w http.ResponseWriter, r *http.Request) {
	params, err := h.validateAuthorizeRequest(r.URL.Query())
	if err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	h.renderAuthorizePage(w, r, http.StatusOK, params)
}

func (h *Handler) HandleAuthorizeSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", "form data is required")
		return
	}

	if !h.validateCSRF(r) {
		h.writeOAuthError(r, w, http.StatusForbidden, "access_denied", "invalid CSRF token")
		return
	}

	params, err := h.validateAuthorizeRequest(r.PostForm)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	signIn := h.signInEnabled() && r.PostFormValue("method") == methodSignIn
	params.APIKeyChosen = !signIn
	apiKey := strings.TrimSpace(r.FormValue("api_key"))
	signozURL := strings.TrimSpace(r.FormValue("signoz_url"))
	params.SignozURL = signozURL
	if !signIn && apiKey == "" {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, params, "invalid_request", "",
			"Enter your SigNoz API key to continue.")
		return
	}
	normalizedURL, err := util.NormalizeSigNozURLFormInput(signozURL)
	if err != nil {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, params, "invalid_request", "",
			"Enter a valid SigNoz URL, for example your-instance.signoz.cloud.")
		return
	}
	params.SignozURL = normalizedURL
	// Attribute mcp.oauth.failures to the tenant even if validation fails.
	r = r.WithContext(util.SetSigNozURL(r.Context(), normalizedURL))
	// Probing our own address returns a misleading 404 unless SigNoz shares this origin.
	if util.SameSigNozOrigin(normalizedURL, h.issuerURL()) && !util.SameSigNozOrigin(normalizedURL, h.config.URL) {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, params, "invalid_request", authFailureMCPServerURL,
			"That's the address of this MCP server, not your SigNoz workspace. Enter the URL you use to open SigNoz in your browser, for example your-instance.signoz.cloud.")
		return
	}
	// Check before dialing or issuing tokens for a user-supplied host.
	if !h.config.AllowsInstanceURL(normalizedURL) {
		h.renderAuthorizeError(w, r, http.StatusForbidden, params, "access_denied", authFailureDisallowedSignozURL,
			util.InstanceURLNotPermittedMessage())
		return
	}
	if signIn {
		h.startSignIn(w, r, params)
		return
	}
	if err := h.validateSigNozCredentials(r.Context(), normalizedURL, apiKey); err != nil {
		if errors.Is(err, client.ErrUnauthorized) {
			h.renderAuthorizeError(w, r, http.StatusUnauthorized, params, "access_denied", "",
				"We couldn't sign in to that SigNoz instance. Check the URL and API key, then try again.")
			return
		}
		h.renderInstanceError(w, r, params, err)
		return
	}

	code, err := EncryptAuthorizationCode(
		apiKey,
		normalizedURL,
		params.ClientID,
		params.RedirectURI,
		params.CodeChallenge,
		params.CodeChallengeMethod,
		time.Now().UTC().Add(h.config.AuthCodeTTL),
		h.tokenSecret,
	)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to generate authorization code")
		return
	}

	redirectURL, err := addAuthorizeResponse(params.RedirectURI, code, params.State)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to build redirect URL")
		return
	}

	h.clearCookie(w, csrfCookieName, h.authorizePath())

	h.emit(r.Context(), analytics.EventOAuthAuthorizationSubmitted, apiKeyCredential(apiKey, normalizedURL), map[string]any{
		analytics.AttrTenantURL: normalizedURL,
	})

	http.Redirect(w, r, redirectURL, http.StatusFound)
}

// Custom headers can contain proxy credentials. Send them only to SIGNOZ_URL.
func (h *Handler) upstream(signozURL string) (string, map[string]string) {
	signozURL = h.config.ResolveInstanceURL(signozURL)
	if signozURL == h.config.URL {
		return signozURL, h.config.CustomHeaders
	}
	return signozURL, nil
}

func (h *Handler) validateSigNozCredentials(ctx context.Context, signozURL, apiKey string) error {
	baseURL, headers := h.upstream(signozURL)
	return client.NewClient(h.logger, baseURL, apiKey, apiKeyHeader, headers).ValidateCredentials(ctx)
}

func (h *Handler) renderInstanceError(w http.ResponseWriter, r *http.Request, params authorizeTemplateData, err error) {
	switch {
	case errors.Is(err, client.ErrInstanceNotFound):
		h.renderAuthorizeError(w, r, http.StatusNotFound, params, "invalid_request", authFailureInstanceNotFound,
			"We couldn't find a SigNoz workspace at that URL. If your trial or subscription has ended, the workspace may have been deactivated — check your workspace status or contact SigNoz support.")
	case errors.Is(err, client.ErrNonJSONResponse):
		h.renderAuthorizeError(w, r, http.StatusBadGateway, params, "temporarily_unavailable", authFailureUnexpectedHTML,
			client.ErrNonJSONResponse.Error()+".")
	default:
		h.renderAuthorizeError(w, r, http.StatusBadGateway, params, "temporarily_unavailable", authFailureInstanceUnreachable,
			"We couldn't reach that SigNoz instance. Check the URL and try again.")
	}
}

func (h *Handler) renderAuthorizeError(w http.ResponseWriter, r *http.Request, status int, data authorizeTemplateData, code, reason, message string) {
	data.ErrorCode, data.FailureReason, data.ErrorMessage = code, reason, message
	h.renderAuthorizePage(w, r, status, data)
}

func (h *Handler) clearCookie(w http.ResponseWriter, name, path string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Path:     path,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.isSecure(),
		MaxAge:   -1,
	})
}

func (h *Handler) renderAuthorizePage(w http.ResponseWriter, r *http.Request, status int, data authorizeTemplateData) {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}

	csrfToken, err := randomURLSafeString(32)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to generate CSRF token")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    csrfToken,
		Path:     h.authorizePath(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.isSecure(),
		MaxAge:   int(h.config.AuthCodeTTL.Seconds()),
	})

	data.AuthorizePath = h.authorizePath()
	data.CSRFToken = csrfToken
	data.SignInEnabled = h.signInEnabled()

	if status >= http.StatusBadRequest && data.ErrorCode != "" {
		var extraAttrs []attribute.KeyValue
		if data.FailureReason != "" {
			extraAttrs = append(extraAttrs, attribute.String("mcp.auth.failure_reason", data.FailureReason))
		}
		h.recordOAuthFailure(ctx, r, status, data.ErrorCode, data.ErrorMessage, extraAttrs...)
	}

	if err := connectui.Authorize(w, status, data); err != nil {
		h.logger.ErrorContext(ctx, "failed to render authorization page", logpkg.ErrAttr(err))
	}
}

func (h *Handler) HandleToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", "form data is required")
		return
	}

	switch r.FormValue("grant_type") {
	case "authorization_code":
		h.handleAuthorizationCodeGrant(w, r)
	case "refresh_token":
		h.handleRefreshTokenGrant(w, r)
	default:
		h.writeOAuthError(r, w, http.StatusBadRequest, "unsupported_grant_type", "grant_type must be authorization_code or refresh_token")
	}
}

func (h *Handler) handleAuthorizationCodeGrant(w http.ResponseWriter, r *http.Request) {
	clientID := strings.TrimSpace(r.FormValue("client_id"))
	code := strings.TrimSpace(r.FormValue("code"))
	redirectURI := strings.TrimSpace(r.FormValue("redirect_uri"))
	codeVerifier := strings.TrimSpace(r.FormValue("code_verifier"))

	if clientID == "" || code == "" || redirectURI == "" || codeVerifier == "" {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", "client_id, code, redirect_uri, and code_verifier are required")
		return
	}

	if grant, err := decryptSessionCode(code, h.tokenSecret); err == nil {
		h.redeemSessionCode(w, r, grant, clientID, redirectURI, codeVerifier)
		return
	}
	apiKey, signozURL, authClientID, authRedirectURI, codeChallenge, codeChallengeMethod, _, err := DecryptAuthorizationCode(code, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "authorization code is invalid or expired")
		return
	}
	r = r.WithContext(util.SetSigNozURL(r.Context(), signozURL))
	if authClientID != clientID || authRedirectURI != redirectURI {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "authorization code does not match the client or redirect URI")
		return
	}
	if !ValidatePKCE(codeVerifier, codeChallenge, codeChallengeMethod) {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "PKCE validation failed")
		return
	}

	h.issueTokenPair(w, r, clientID, apiKey, signozURL, "authorization_code")
}

func (h *Handler) handleRefreshTokenGrant(w http.ResponseWriter, r *http.Request) {
	refreshTokenValue := strings.TrimSpace(r.FormValue("refresh_token"))
	clientID := strings.TrimSpace(r.FormValue("client_id"))
	if refreshTokenValue == "" {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}

	if grant, err := decryptSessionToken(refreshTokenValue, blobTypeSessionRefreshToken, h.tokenSecret); err == nil {
		h.refreshSession(w, r, grant, clientID)
		return
	}
	apiKey, signozURL, refreshClientID, _, err := DecryptRefreshToken(refreshTokenValue, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "refresh token is invalid or expired")
		return
	}
	r = r.WithContext(util.SetSigNozURL(r.Context(), signozURL))
	if clientID != "" && refreshClientID != clientID {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "refresh token does not belong to this client")
		return
	}

	h.issueTokenPair(w, r, refreshClientID, apiKey, signozURL, "refresh_token")
}

// The allowlist can change after a grant is issued. invalid_grant sends
// the client back through authorization against the current allowlist.
func (h *Handler) allowGrantFor(w http.ResponseWriter, r *http.Request, signozURL string) bool {
	if h.config.AllowsInstanceURL(signozURL) {
		return true
	}
	h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant",
		util.InstanceURLNotPermittedMessage(),
		attribute.String("mcp.auth.failure_reason", authFailureDisallowedSignozURL))
	return false
}

func (h *Handler) issueTokenPair(w http.ResponseWriter, r *http.Request, clientID, apiKey, signozURL, grantType string) {
	r = r.WithContext(util.SetSigNozURL(r.Context(), signozURL))

	if !h.allowGrantFor(w, r, signozURL) {
		return
	}

	accessTokenExpiresAt := time.Now().UTC().Add(h.config.AccessTokenTTL)
	accessToken, err := EncryptToken(apiKey, signozURL, clientID, accessTokenExpiresAt, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to create access token")
		return
	}

	refreshTokenValue, err := EncryptRefreshToken(
		apiKey,
		signozURL,
		clientID,
		time.Now().UTC().Add(h.config.RefreshTokenTTL),
		h.tokenSecret,
	)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to create refresh token")
		return
	}

	h.writeTokenResponse(w, tokenResponse{
		AccessToken:  accessToken,
		TokenType:    "Bearer",
		ExpiresIn:    int(h.config.AccessTokenTTL.Seconds()),
		RefreshToken: refreshTokenValue,
	})

	h.emit(r.Context(), analytics.EventOAuthTokenIssued, apiKeyCredential(apiKey, signozURL), map[string]any{
		analytics.AttrTenantURL: signozURL,
		analytics.AttrGrantType: grantType,
	})
}

func (h *Handler) validateAuthorizeRequest(values url.Values) (authorizeTemplateData, error) {
	clientID := strings.TrimSpace(values.Get("client_id"))
	redirectURI := strings.TrimSpace(values.Get("redirect_uri"))
	codeChallenge := strings.TrimSpace(values.Get("code_challenge"))
	codeChallengeMethod := strings.TrimSpace(values.Get("code_challenge_method"))

	if responseType := values.Get("response_type"); responseType != "" && responseType != "code" {
		return authorizeTemplateData{}, fmt.Errorf("response_type must be code")
	}
	if clientID == "" || redirectURI == "" {
		return authorizeTemplateData{}, fmt.Errorf("client_id and redirect_uri are required")
	}
	if codeChallenge == "" || codeChallengeMethod != "S256" {
		return authorizeTemplateData{}, fmt.Errorf("code_challenge and code_challenge_method=S256 are required")
	}

	redirectURIs, clientName, _, err := DecryptClientID(clientID, h.tokenSecret)
	if err != nil {
		return authorizeTemplateData{}, fmt.Errorf("client_id is not registered")
	}
	if !registeredRedirectURI(redirectURIs, redirectURI) {
		return authorizeTemplateData{}, fmt.Errorf("redirect_uri does not match the registered client")
	}

	return authorizeTemplateData{
		ClientID:            clientID,
		ClientName:          clientName,
		RedirectURI:         redirectURI,
		State:               values.Get("state"),
		CodeChallenge:       codeChallenge,
		CodeChallengeMethod: codeChallengeMethod,
		Scope:               values.Get("scope"),
	}, nil
}

func (h *Handler) validateCSRF(r *http.Request) bool {
	cookie, err := r.Cookie(csrfCookieName)
	if err != nil {
		return false
	}
	formToken := strings.TrimSpace(r.FormValue("csrf_token"))
	return formToken != "" && cookie.Value == formToken
}

func (h *Handler) writeTokenResponse(w http.ResponseWriter, resp tokenResponse) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	h.writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) recordOAuthFailure(ctx context.Context, r *http.Request, status int, code, description string, extraAttrs ...attribute.KeyValue) {
	if h.meters != nil {
		metricAttrs := []attribute.KeyValue{
			attribute.String("oauth.error_code", code),
			attribute.Int("http.response.status_code", status),
		}
		metricAttrs = append(metricAttrs, extraAttrs...)
		metricAttrs = otelpkg.AppendTenantURL(ctx, metricAttrs)
		h.meters.OAuthFailures.Add(ctx, 1, metric.WithAttributes(metricAttrs...))
	}

	// Count rejections from retry loops without logging each attempt.
	if status == http.StatusTooManyRequests || hasAttrValue(extraAttrs, "mcp.auth.failure_reason", authFailureDisallowedSignozURL) {
		return
	}

	attrs := []slog.Attr{
		slog.Int("http.response.status_code", status),
		slog.String("oauth.error_code", code),
		slog.String("oauth.error_description", description),
	}
	for _, kv := range extraAttrs {
		attrs = append(attrs, slog.String(string(kv.Key), kv.Value.String()))
	}
	attrs = append(attrs, logpkg.HTTPRequestAttrs(r)...)

	level := slog.LevelWarn
	if status >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	h.logger.LogAttrs(ctx, level, "OAuth request failed", attrs...)
}

func hasAttrValue(attrs []attribute.KeyValue, key, value string) bool {
	for _, a := range attrs {
		if string(a.Key) == key && a.Value.AsString() == value {
			return true
		}
	}
	return false
}

func (h *Handler) writeOAuthError(r *http.Request, w http.ResponseWriter, status int, code, description string, extraAttrs ...attribute.KeyValue) {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}

	h.recordOAuthFailure(ctx, r, status, code, description, extraAttrs...)

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	h.writeJSON(w, status, map[string]string{
		"error":             code,
		"error_description": description,
	})
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		h.logger.ErrorContext(context.Background(), "failed to write JSON response", logpkg.ErrAttr(err))
	}
}

func (h *Handler) issuerURL() string {
	return strings.TrimSuffix(h.config.OAuthIssuerURL, "/")
}

func (h *Handler) authorizePath() string { return h.externalPath("/oauth/authorize") }

// externalPath is path as the browser sees it, below the issuer's own path.
func (h *Handler) externalPath(path string) string {
	parsed, err := url.Parse(h.issuerURL())
	if err != nil {
		return path
	}
	return strings.TrimSuffix(parsed.Path, "/") + path
}

// Behind a TLS-terminating proxy, r.TLS is nil even for secure requests.
func (h *Handler) isSecure() bool {
	return strings.HasPrefix(h.config.OAuthIssuerURL, "https://")
}

func registeredRedirectURI(redirectURIs []string, redirectURI string) bool {
	for _, candidate := range redirectURIs {
		if candidate == redirectURI {
			return true
		}
	}
	return false
}

func validateRedirectURI(raw string) error {
	if len(raw) > maxRedirectURIBytes {
		return fmt.Errorf("each entry in redirect_uris must be at most %d bytes", maxRedirectURIBytes)
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("redirect URI is malformed: %w", err)
	}
	if parsed.Scheme == "" {
		return fmt.Errorf("redirect URI must include a scheme")
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("redirect URI fragments are not allowed")
	}

	host := strings.ToLower(parsed.Hostname())
	switch parsed.Scheme {
	case "http":
		// HTTP only allowed for loopback addresses (RFC 8252 §7.3)
		if host != "localhost" && host != "127.0.0.1" && host != "::1" {
			return fmt.Errorf("HTTP redirect URIs are only allowed for localhost, 127.0.0.1, or [::1]")
		}
	case "https":
		if host == "" {
			return fmt.Errorf("redirect URI host is required")
		}
	default:
		if !isAllowedCustomRedirectScheme(parsed.Scheme) {
			return fmt.Errorf("redirect URI scheme %q is not supported", parsed.Scheme)
		}
	}

	return nil
}

func isAllowedCustomRedirectScheme(scheme string) bool {
	switch strings.ToLower(scheme) {
	case "claude", "cursor":
		return true
	}

	// RFC 8252 private-use schemes should normally use a reverse-domain name.
	return strings.Contains(scheme, ".")
}

func addAuthorizeResponse(redirectURI, code, state string) (string, error) {
	return addRedirectParam(redirectURI, "code", code, state)
}

func addRedirectParam(redirectURI, name, value, state string) (string, error) {
	parsed, err := url.Parse(redirectURI)
	if err != nil {
		return "", err
	}

	query := parsed.Query()
	query.Set(name, value)
	if state != "" {
		query.Set("state", state)
	}
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}

func randomURLSafeString(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
