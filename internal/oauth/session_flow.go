package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/SigNoz/signoz-mcp-server/internal/client"
	"github.com/SigNoz/signoz-mcp-server/pkg/analytics"
	logpkg "github.com/SigNoz/signoz-mcp-server/pkg/log"
	"github.com/SigNoz/signoz-mcp-server/pkg/util"
	"go.opentelemetry.io/otel/attribute"
)

// In this flow the server is an OAuth client of the user's SigNoz instance.
// The instance runs login (password or SSO) and consent on its own origin, so
// an identity provider only ever sees the SigNoz host.

const (
	// methodSignIn is the authorize form's "method" value for signing in to SigNoz.
	methodSignIn = "signoz"

	signInCookiePrefix = "signoz_mcp_oauth_signin_"
	// signInTTL covers SigNoz's own limits: 10 minutes to sign in and approve,
	// then 5 minutes to redeem the code.
	signInTTL = 15 * time.Minute

	authFailureSignInUnsupported   = "signin_unsupported"
	authFailureSignInMisconfigured = "signin_misconfigured"
	authFailureSignInExpired       = "signin_expired"
	authFailureSignInWrongBrowser  = "signin_wrong_browser"
	authFailureSignInRejected      = "signin_rejected"
	authFailureSignInDenied        = "signin_denied"
	authFailureSessionRejected     = "session_rejected"
)

func (h *Handler) signInEnabled() bool { return h.config.OAuthUpstreamClientID != "" }

func (h *Handler) callbackURL() string { return h.issuerURL() + "/mcp/oauth/callback" }

func (h *Handler) callbackPath() string { return h.externalPath("/mcp/oauth/callback") }

func (h *Handler) oauthClient(signozURL string) *client.OAuthClient {
	baseURL, headers := h.upstream(signozURL)
	return client.NewOAuthClient(h.logger, baseURL, headers)
}

// signInCookieName keeps sign-ins in parallel tabs apart.
func signInCookieName(nonce string) string { return signInCookiePrefix + nonce[:min(8, len(nonce))] }

// startSignIn sends the browser to the instance to sign in. params.SignozURL
// has passed the allowlist.
func (h *Handler) startSignIn(w http.ResponseWriter, r *http.Request, params authorizeTemplateData) {
	endpoint, err := h.oauthClient(params.SignozURL).AuthorizationEndpoint(r.Context())
	if err == nil && !h.trustsAuthorizationEndpoint(params.SignozURL, endpoint) {
		h.logger.WarnContext(r.Context(), "SigNoz advertises an authorization endpoint on a host that is not permitted",
			slog.String("oauth.authorization_host", endpoint.Host))
		err = client.ErrOAuthMisconfigured
	}
	switch {
	case errors.Is(err, client.ErrOAuthUnsupported):
		params.APIKeyChosen = true
		h.renderAuthorizeError(w, r, http.StatusBadRequest, params, "invalid_request", authFailureSignInUnsupported,
			"This SigNoz workspace doesn't support signing in from here yet. Use a service account API key instead.")
		return
	case errors.Is(err, client.ErrOAuthMisconfigured):
		params.APIKeyChosen = true
		h.renderAuthorizeError(w, r, http.StatusBadGateway, params, "invalid_request", authFailureSignInMisconfigured,
			"This SigNoz workspace's external URL isn't set up for sign-in. Ask your SigNoz administrator to check it, or use a service account API key instead.")
		return
	case err != nil:
		h.renderInstanceError(w, r, params, err)
		return
	}

	nonce, err := randomURLSafeString(32)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to start sign-in")
		return
	}
	verifier, err := randomURLSafeString(32)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to start sign-in")
		return
	}
	state, err := encryptTypedBlob(blobTypePendingSignIn, pendingSignIn{
		Nonce:               nonce,
		SignozURL:           params.SignozURL,
		SignozCodeVerifier:  verifier,
		ClientID:            params.ClientID,
		RedirectURI:         params.RedirectURI,
		State:               params.State,
		Scope:               params.Scope,
		CodeChallenge:       params.CodeChallenge,
		CodeChallengeMethod: params.CodeChallengeMethod,
		ExpiresAt:           time.Now().UTC().Add(signInTTL),
	}, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to start sign-in")
		return
	}

	challenge := sha256.Sum256([]byte(verifier))
	query := endpoint.Query()
	query.Set("response_type", "code")
	query.Set("client_id", h.config.OAuthUpstreamClientID)
	query.Set("redirect_uri", h.callbackURL())
	query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
	query.Set("code_challenge_method", "S256")
	query.Set("resource", h.issuerURL()+"/mcp")
	query.Set("state", state)
	endpoint.RawQuery = query.Encode()

	// Only the browser that approved this client may finish the sign-in.
	http.SetCookie(w, &http.Cookie{
		Name:     signInCookieName(nonce),
		Value:    nonce,
		Path:     h.callbackPath(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.isSecure(),
		MaxAge:   int(signInTTL.Seconds()),
	})
	h.clearCookie(w, csrfCookieName, h.authorizePath())
	redirectPrivately(w, r, endpoint.String())
}

// trustsAuthorizationEndpoint keeps an instance from sending the browser to a
// host the operator did not permit. SIGNOZ_URL is often an internal address, so
// the operator's own instance may name any public host.
func (h *Handler) trustsAuthorizationEndpoint(signozURL string, endpoint *url.URL) bool {
	if util.SameSigNozOrigin(signozURL, h.config.URL) {
		return true
	}
	return h.config.AllowsInstanceURL(endpoint.Scheme + "://" + endpoint.Host)
}

// HandleCallback receives the browser back from the SigNoz instance.
func (h *Handler) HandleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	pending, err := decryptPendingSignIn(query.Get("state"), h.tokenSecret)
	if err != nil && !errors.Is(err, ErrExpiredToken) {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_request", "state is missing or invalid")
		return
	}
	r = r.WithContext(util.SetSigNozURL(r.Context(), pending.SignozURL))
	// Errors before the redirect show the form again: the user can retry the
	// same request, and nothing reaches the client without a new submission.
	retry := authorizeTemplateData{
		ClientID:            pending.ClientID,
		RedirectURI:         pending.RedirectURI,
		State:               pending.State,
		Scope:               pending.Scope,
		CodeChallenge:       pending.CodeChallenge,
		CodeChallengeMethod: pending.CodeChallengeMethod,
		SignozURL:           pending.SignozURL,
	}
	if _, name, _, err := DecryptClientID(pending.ClientID, h.tokenSecret); err == nil {
		retry.ClientName = name
	}
	if err != nil {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, retry, "invalid_request", authFailureSignInExpired,
			"Your sign-in took too long and expired. Try again.")
		return
	}
	cookieName := signInCookieName(pending.Nonce)
	if cookie, err := r.Cookie(cookieName); err != nil || cookie.Value != pending.Nonce {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, retry, "access_denied", authFailureSignInWrongBrowser,
			"This sign-in was started in another browser, or it already finished. Try again.")
		return
	}
	h.clearCookie(w, cookieName, h.callbackPath())

	switch upstreamErr := query.Get("error"); {
	case upstreamErr == "access_denied":
		h.recordOAuthFailure(r.Context(), r, http.StatusFound, "access_denied", "user denied access",
			attribute.String("mcp.auth.failure_reason", authFailureSignInDenied))
		location, err := addRedirectParam(pending.RedirectURI, "error", "access_denied", pending.State)
		if err != nil {
			h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to build redirect URL")
			return
		}
		redirectPrivately(w, r, location)
		return
	case upstreamErr != "" || query.Get("code") == "":
		h.renderAuthorizeError(w, r, http.StatusBadGateway, retry, "server_error", authFailureSignInRejected,
			"SigNoz couldn't complete the sign-in. Try again, or use a service account API key.")
		return
	}
	// The allowlist may have changed since the sign-in started.
	if !h.config.AllowsInstanceURL(pending.SignozURL) {
		h.renderAuthorizeError(w, r, http.StatusForbidden, retry, "access_denied", authFailureDisallowedSignozURL,
			util.InstanceURLNotPermittedMessage())
		return
	}

	token, err := h.oauthClient(pending.SignozURL).ExchangeCode(r.Context(),
		h.config.OAuthUpstreamClientID, query.Get("code"), pending.SignozCodeVerifier, h.callbackURL())
	if errors.Is(err, client.ErrOAuthRejected) {
		h.renderAuthorizeError(w, r, http.StatusBadRequest, retry, "invalid_grant", authFailureSignInRejected,
			"SigNoz didn't accept the sign-in. Try again.")
		return
	}
	if err != nil {
		h.renderInstanceError(w, r, retry, err)
		return
	}

	session := newSession(pending.SignozURL, token)
	code, err := encryptTypedBlob(blobTypeSessionCode, sessionCodePayload{
		Session:             session,
		ClientID:            pending.ClientID,
		RedirectURI:         pending.RedirectURI,
		CodeChallenge:       pending.CodeChallenge,
		CodeChallengeMethod: pending.CodeChallengeMethod,
		ExpiresAt:           time.Now().UTC().Add(h.config.AuthCodeTTL),
	}, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to generate authorization code")
		return
	}
	location, err := addAuthorizeResponse(pending.RedirectURI, code, pending.State)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to build redirect URL")
		return
	}
	h.emit(r.Context(), analytics.EventOAuthAuthorizationSubmitted, sessionCredential(session), map[string]any{
		analytics.AttrTenantURL: pending.SignozURL,
	})
	redirectPrivately(w, r, location)
}

func newSession(signozURL string, token *client.OAuthToken) SignozSession {
	return SignozSession{
		SignozURL:    signozURL,
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		ExpiresAt:    time.Now().UTC().Add(time.Duration(token.ExpiresIn) * time.Second),
	}
}

// redirectPrivately keeps codes and state in either URL out of caches and
// Referer headers.
func redirectPrivately(w http.ResponseWriter, r *http.Request, location string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, location, http.StatusFound)
}

func (h *Handler) redeemSessionCode(w http.ResponseWriter, r *http.Request, grant sessionCodePayload, clientID, redirectURI, codeVerifier string) {
	r = r.WithContext(util.SetSigNozURL(r.Context(), grant.Session.SignozURL))
	if grant.ClientID != clientID || grant.RedirectURI != redirectURI {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "authorization code does not match the client or redirect URI")
		return
	}
	if !ValidatePKCE(codeVerifier, grant.CodeChallenge, grant.CodeChallengeMethod) {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "PKCE validation failed")
		return
	}
	if !h.allowGrantFor(w, r, grant.Session.SignozURL) {
		return
	}
	h.issueSessionTokens(w, r, grant.Session, clientID, "authorization_code")
}

func (h *Handler) refreshSession(w http.ResponseWriter, r *http.Request, grant sessionTokenPayload, clientID string) {
	signozURL := grant.Session.SignozURL
	r = r.WithContext(util.SetSigNozURL(r.Context(), signozURL))
	if clientID != "" && grant.ClientID != clientID {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "refresh token does not belong to this client")
		return
	}
	if !h.allowGrantFor(w, r, signozURL) {
		return
	}

	// A client that disconnects must not lose the pair SigNoz just rotated:
	// its retry then lands inside SigNoz's reuse window.
	token, err := h.oauthClient(signozURL).Refresh(context.WithoutCancel(r.Context()),
		h.config.OAuthUpstreamClientID, grant.Session.RefreshToken)
	if errors.Is(err, client.ErrOAuthRejected) {
		h.writeOAuthError(r, w, http.StatusBadRequest, "invalid_grant", "the SigNoz session has ended; sign in again",
			attribute.String("mcp.auth.failure_reason", authFailureSessionRejected))
		return
	}
	if err != nil {
		// Not invalid_grant: the client must keep its refresh token and retry.
		h.logger.WarnContext(r.Context(), "could not refresh a SigNoz session", logpkg.ErrAttr(err))
		h.writeOAuthError(r, w, http.StatusBadGateway, "server_error", "could not reach SigNoz to refresh the session; try again")
		return
	}
	h.issueSessionTokens(w, r, newSession(signozURL, token), grant.ClientID, "refresh_token")
}

func (h *Handler) issueSessionTokens(w http.ResponseWriter, r *http.Request, session SignozSession, clientID, grantType string) {
	now := time.Now().UTC()
	expiresAt := now.Add(h.config.AccessTokenTTL)
	if session.ExpiresAt.Before(expiresAt) {
		expiresAt = session.ExpiresAt
	}
	accessToken, err := EncryptSessionAccessToken(session, clientID, expiresAt, h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to create access token")
		return
	}
	refreshToken, err := encryptSessionRefreshToken(session, clientID, now.Add(h.config.RefreshTokenTTL), h.tokenSecret)
	if err != nil {
		h.writeOAuthError(r, w, http.StatusInternalServerError, "server_error", "failed to create refresh token")
		return
	}

	h.writeTokenResponse(w, tokenResponse{
		AccessToken: accessToken,
		TokenType:   "Bearer",
		// A code redeemed late can outlive its session; the client refreshes at once.
		ExpiresIn:    max(1, int(expiresAt.Sub(now).Seconds())),
		RefreshToken: refreshToken,
	})
	h.emit(r.Context(), analytics.EventOAuthTokenIssued, sessionCredential(session), map[string]any{
		analytics.AttrTenantURL: session.SignozURL,
		analytics.AttrGrantType: grantType,
	})
}
