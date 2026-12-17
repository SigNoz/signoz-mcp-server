# Plan: Help people connect from the hosted MCP endpoint

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/526

## Context

Opening a regional URL in a browser showed the same 401 challenge that MCP clients
need for OAuth discovery. People need the URL to copy, setup steps for their client
and a way to check the connection.

## Approach

Render the guide once for a hosted OAuth issuer listed in the registry. Only
anonymous GET requests explicitly accepting HTML can read it. Keep the size and
origin checks in front of the guide and preserve authentication for MCP traffic.

## Files to Modify

- `registry.go` and `cloud.go` supply the public metadata and regional URLs from `server.json`.
- `internal/mcp-server/` handles content negotiation, embeds the HTML and exercises the production HTTP handler.
- `README.md` and `docs/architecture.md` describe browser setup and the MCP authentication boundary.

## Key Decisions

### 2026-12-17 — Keep credentials out of setup

Link to US2 by default. A regional URL selects that region so the commands match
the server the user opened. Use only the registry and configured OAuth issuer.
Never interpolate request headers, query strings or tenant data. Leave self-hosted
deployments alone.

## Reference Links

- [SigNoz Cloud setup](https://signoz.io/docs/ai/signoz-mcp-server/)
- [MCP compatibility and security](../docs/mcp-best-practices.md)

## Verification

The new production-handler test initially reproduced 401 for both US2 and EU
browser requests. The change returns HTML for those requests, preserves the
regional 401 challenge for anonymous MCP clients, and sends credentialed GETs
to the SDK for 405. Spoofed request origins cannot change the command URLs.

All six live OAuth issuers matched the registry before deployment. In Chrome
for Testing, locally rendered responses passed regional navigation and CLI
command checks. Keyboard navigation, URL selection, light and dark layouts and
axe-core checks passed at 320, 390, 728 and 1100 pixels.

`make ci` passed with Go 1.26.11, including all 12 conformance scenarios and
21 browser tests. A local merge with the other publishing changes passed the
HTTP and stdio protocol matrices, server-card tests and wire catalog checks.

## Outcome

Hosted OAuth endpoints now offer a script-free setup page for browser visits.
The US2 link is the default entry point. The page collects no credentials and
does not change the MCP catalog, transport or the OAuth flow.
