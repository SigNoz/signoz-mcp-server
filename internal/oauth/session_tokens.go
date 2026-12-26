package oauth

import (
	"errors"
	"time"
)

type SignozSession struct {
	SignozURL    string    `json:"signoz_url"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"session_expires_at"`
}

// The encrypted OAuth state carries the MCP request through SigNoz sign-in.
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

// Access and refresh tokens share this payload type. The blob type distinguishes them.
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

// The access token travels with every request, so exclude the refresh token.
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

type Credential struct {
	SignozURL  string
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

func (c Credential) IsUserSession() bool { return c.AuthHeader == authorizationHeader }

// Return the credential with ErrExpiredToken so telemetry can attribute the failure.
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
