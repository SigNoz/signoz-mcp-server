# Plan: Server identity in MCP discovery

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fmcp-server-identity

## Context

The registry entry includes a public website, icons, title and description. The running server
only returns a machine name and version, so clients cannot use that information.

## Approach

Embed the registry entry and decode its presentation fields into the SDK implementation. Keep the
existing MCP name and the version stamped into the binary. Use the same summary and documentation
URL in the desktop bundle.

## Files to Modify

- `registry.go` — read the public identity from embedded `server.json`.
- `internal/mcp-server/server.go` and the initialize wire fixture — expose the identity.
- `server.json` and `manifest.json` — align the capability summary and documentation link.
- `README.md` — explain how clients discover the server.

## Key Decisions

### 2026-12-17 — Reuse registry presentation fields

- Decision: use the SDK type to read only the fields it can publish.
- Rationale: the reverse-DNS registry name and published package version serve different purposes
  from the existing runtime identity. Clients should keep seeing `SigNozMCP` and the running version.

## Reference Links

- [MCP implementation schema](https://modelcontextprotocol.io/specification/2025-11-25/schema#implementation)
- [Manufact scan](https://manufact.com/leaderboard/signozmcp)

## Verification

Compared production binaries on HTTP and stdio for both protocol versions. The original name
and version stayed intact and the four presentation fields matched the registry. Validated
the entry against the MCP Registry schema and checked the website, SVG and 96 px and 144 px
PNGs over HTTPS. `make ci` passed with Go 1.26.11 and Chrome for Testing.

## Outcome

Both protocol versions now advertise the title, description, website and icons. The desktop
bundle uses the same description and documentation URL. Directory indexing follows release.
