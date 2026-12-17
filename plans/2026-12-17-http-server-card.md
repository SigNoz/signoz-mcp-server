# Plan: Discover a remote server before authentication

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fhttp-server-card

## Context

The regional MCP endpoints lack SEP-2127 discovery. An anonymous request to the endpoint's
`/server-card` URL returns 404. The existing fallback lists several regions together.

## Approach

Serve a static, cacheable card at the reserved URL for the configured public HTTPS endpoint.
Reuse the registry identity and the running version. Keep each response independent of the
request's headers, credentials and tenant. Keep the MCP transport behind authentication.

## Files to Modify

- `registry.go` — expose the registry identity with the running version.
- `internal/mcp-server/server.go`, `server_card.go` and `server_card_test.go` — mount and check public discovery.
- `README.md` and `docs/architecture.md` — explain the public route and its trust boundary.

## Key Decisions

### 2026-12-17 — Publish only the local remote

- Decision: use the HTTPS origin already published by the OAuth server. Do not infer an origin
  from the request or list every public cloud region on every installation.
- Rationale: the issuer already identifies this deployment's public MCP endpoint. The reserved
  server-card URL works independently of a site-wide catalog. The card uses the registry's
  reverse-DNS identifier, preserving the existing runtime name for MCP clients.

## Reference Links

- [SEP-2127](https://modelcontextprotocol.io/seps/2127-mcp-server-cards)
- [Discovery requirements](https://github.com/modelcontextprotocol/experimental-ext-server-card/blob/main/docs/discovery.md)
- [Server Card schema](https://github.com/modelcontextprotocol/experimental-ext-server-card/blob/main/schema.json)

## Verification

The unauthenticated route returned 404 before the change and 200 afterwards. The response
validated against the extension's ServerCard schema. Tests cover the advertised origin, invalid
configuration, CORS, conditional requests and the existing 401 on the transport. Ran both
protocol versions on HTTP and stdio. `make ci` passed with Go 1.26.11 and Chrome for Testing.

## Outcome

Each HTTPS OAuth deployment publishes one cacheable card at its reserved endpoint.
Production TLS and rate limiting belong at the public ingress. No catalog or tenant data
is served on this route.
