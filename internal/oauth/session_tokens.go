package oauth

import (
	"errors"
	"time"
)

// SignozSession is a user's SigNoz session, issued by the instance's own OAuth server.
type SignozSession struct {
	SignozURL    string    `json:"signoz_url"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"session_expires_at"`
}

// pendingSignIn is the MCP client's authorization request while the browser is
// at the SigNoz instance. It travels as the encrypted OAuth state.
type pendingSignIn struct {
	Nonce               string    `json:"nonce"`
	SignozURL           string    `json:"signoz_url"`
	SignozCodeVerifier  string    `json:"signoz_code_verifier"`
	ClientID            string    `json:"client_id"`
	RedirectURI         string    `json:"redirect_uri"`
	State               string    `json:"state,omitempty"`
	Scope               string    `json:"scope,omitempty"`
	CodeChallenge       string    `json:"code_challenge"`
	CodeChallengeMethod string    `json:"code_challenge_method"`
	ExpiresAt           time.Time `json:"expires_at"`
}

type sessionCodePayload struct {
	Session             SignozSession `json:"session"`
	ClientID            string        `json:"client_id"`
	RedirectURI         string        `json:"redirect_uri"`
	CodeChallenge       string        `json:"code_challenge"`
	CodeChallengeMethod string        `json:"code_challenge_method"`
	ExpiresAt           time.Time     `json:"expires_at"`
}

// sessionTokenPayload backs both session access and refresh tokens. The blob
// type tells them apart.
type sessionTokenPayload struct {
	Session   SignozSession `json:"session"`
	ClientID  string        `json:"client_id"`
	ExpiresAt time.Time     `json:"expires_at"`
}

func expiredErr(expiresAt time.Time) error {
	if time.Now().After(expiresAt) {
		return ErrExpiredToken
	}
	return nil
}

// decryptPendingSignIn returns the payload with ErrExpiredToken when only its
// lifetime has passed, so the caller can offer the same request again.
func decryptPendingSignIn(state string, secret []byte) (pendingSignIn, error) {
	var p pendingSignIn
	if err := decryptTypedBlob(state, blobTypePendingSignIn, secret, &p); err != nil {
		return pendingSignIn{}, err
	}
	return p, expiredErr(p.ExpiresAt)
}

func decryptSessionCode(code string, secret []byte) (sessionCodePayload, error) {
	var p sessionCodePayload
	if err := decryptTypedBlob(code, blobTypeSessionCode, secret, &p); err != nil {
		return sessionCodePayload{}, err
	}
	return p, expiredErr(p.ExpiresAt)
}

func decryptSessionToken(token string, blobType byte, secret []byte) (sessionTokenPayload, error) {
	var p sessionTokenPayload
	if err := decryptTypedBlob(token, blobType, secret, &p); err != nil {
		return sessionTokenPayload{}, err
	}
	return p, expiredErr(p.ExpiresAt)
}

// EncryptSessionAccessToken seals a session for the MCP client, without the
// refresh token: the access token goes out on every request.
func EncryptSessionAccessToken(session SignozSession, clientID string, expiresAt time.Time, secret []byte) (string, error) {
	session.RefreshToken = ""
	return encryptTypedBlob(blobTypeSessionAccessToken, sessionTokenPayload{
		Session: session, ClientID: clientID, ExpiresAt: expiresAt.UTC(),
	}, secret)
}

func encryptSessionRefreshToken(session SignozSession, clientID string, expiresAt time.Time, secret []byte) (string, error) {
	session.AccessToken = ""
	return encryptTypedBlob(blobTypeSessionRefreshToken, sessionTokenPayload{
		Session: session, ClientID: clientID, ExpiresAt: expiresAt.UTC(),
	}, secret)
}

// Credential is what an access token this server issued stands for upstream.
type Credential struct {
	SignozURL string
	// AuthHeader and Value are the header SigNoz expects the credential on.
	AuthHeader string
	Value      string
}

const (
	apiKeyHeader        = "SIGNOZ-API-KEY"
	authorizationHeader = "Authorization"
)

func apiKeyCredential(apiKey, signozURL string) Credential {
	return Credential{SignozURL: signozURL, AuthHeader: apiKeyHeader, Value: apiKey}
}

func sessionCredential(s SignozSession) Credential {
	return Credential{SignozURL: s.SignozURL, AuthHeader: authorizationHeader, Value: "Bearer " + s.AccessToken}
}

// IsUserSession reports whether the credential acts as a SigNoz user rather
// than a service account.
func (c Credential) IsUserSession() bool { return c.AuthHeader == authorizationHeader }

// ResolveAccessToken decrypts an access token issued by this server. With
// ErrExpiredToken the credential is still returned, to attribute the failure.
func ResolveAccessToken(token string, secret []byte) (Credential, error) {
	apiKey, signozURL, _, _, err := DecryptToken(token, secret)
	if err == nil || errors.Is(err, ErrExpiredToken) {
		return apiKeyCredential(apiKey, signozURL), err
	}
	p, err := decryptSessionToken(token, blobTypeSessionAccessToken, secret)
	if err == nil || errors.Is(err, ErrExpiredToken) {
		return sessionCredential(p.Session), err
	}
	return Credential{}, err
}
