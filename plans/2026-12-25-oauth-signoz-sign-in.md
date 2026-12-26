# Plan: oauth-signoz-sign-in

Status: In Progress
Issue:
PR: #568

## Context

The authorization page only accepts a service account API key, so tools run as a service account
instead of the person using them. #456 added sign-in by passing this server's callback into
SigNoz's login. SigNoz builds the identity provider's redirect URI from that callback's host, so
SSO providers rejected it with `redirect_uri_mismatch`, and #469 reverted it. SSO was never tested.

SigNoz now has its own OAuth server behind the `use_auth_client` flag. Login and consent run on the
SigNoz origin, so a provider only sees the callback it already has.

## Approach

Make this server an OAuth client of the user's SigNoz instance. After the user confirms the MCP
client on our page, send the browser to the instance, exchange its code for user tokens at
`/mcp/oauth/callback`, and wrap them in our own encrypted code and tokens. The server stays
stateless.

## Files to Modify

- `skaff.yml`, `internal/apiclient/` — OAuth metadata and token routes
- `internal/client/oauth.go` — upstream OAuth client
- `internal/oauth/` — sign-in flow, session tokens, authorize form
- `internal/mcp-server/server.go` — callback route, session forwarding
- `internal/config/config.go` — `OAUTH_UPSTREAM_CLIENT_ID`
- `mcp-apps/src/connect/`, `internal/connectui/assets/` — authorization page
- `README.md`, `docs/architecture.md`

## Key Decisions

### 2026-12-25 — Off by default

- Decision: the option shows only when `OAUTH_UPSTREAM_CLIENT_ID` is set.
- Rationale: SigNoz does not create a built-in client for this server yet, and an admin-created
  client has an ID that is valid on one instance only.

### 2026-12-25 — Always confirm on our page

- Decision: the user approves the MCP client here even if SigNoz skips its own consent.
- Rationale: anyone can register an MCP client, and SigNoz only knows this server.

### 2026-12-25 — No session check per request

- Decision: after a revocation, tools return an unauthorized error until the access token expires.
- Rationale: a check would add an upstream call to every request.

## Reference Links

- #456, #469: the first attempt and its revert

## Verification

Ran against a local SigNoz built from main plus its open consent page change, with Keycloak, in
headless Chrome following the real redirects. Browser cases, all passing:

- OIDC, SAML and a mock Google provider, starting logged out: the provider received only the SigNoz
  host, login returned to consent, and tools ran as that user. A viewer could not create a view.
- Password login, and a second client in a browser already logged in. A created view was attributed
  to the person.
- Denied consent, a used consent request, and a replayed callback: no token reached the client.
- Refresh, a retry with the previous refresh token, and `invalid_grant` once the auth client was
  disabled. After it was deleted, tools returned an unauthorized error.
- API key, including a wrong key first. The server log held no codes, state or tokens.

All `make ci` targets pass, run as separate targets.

Gaps: real Google was not tested. Waiting out the 10-minute consent limit was not tested; a used
request stood in for it. The browser tests are not part of this change.

## Outcome

Not shipped. Before enabling it: the SigNoz consent page must be in a release, and Google needs one
manual check with a real account. Deferred: a revoke endpoint on this server, the built-in SigNoz
client, and an e2e test here once the pinned SigNoz release has the consent page.
