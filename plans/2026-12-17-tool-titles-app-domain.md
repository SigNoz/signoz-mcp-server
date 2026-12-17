# Plan: Tool titles and MCP Apps domain

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afix%2Fmcp-publishing-metadata

## Context

The public catalog scan found no tool titles and no ChatGPT domain for either view. A client that
declares MCP Apps can see more tools than the scan. Every registration needs a display title.

## Approach

Require a title when constructing a tool. Set the app domain on the shared view metadata so
resources/list and resources/read agree. Preserve tool identifiers, input schemas, CSP and page bytes.

## Files to Modify

- `internal/mcpcontract/` and tool registrations — require an explicit title, including for test tools.
- `internal/mcpapps/apps.go` — set the ChatGPT domain for each view.
- `internal/mcp-server/testdata/wire-catalog/` — review the changed fields and page digests.
- `README.md` and `docs/architecture.md` — document the public metadata.

## Key Decisions

### 2026-12-17 — Keep the ChatGPT domain specific to ChatGPT

- Decision: use the documented `openai/widgetDomain` alias with the public product origin.
- Rationale: Claude validates `ui.domain` against the connector URL hash and rejects it on stdio.
  A shared HTTPS URL there can prevent both views from rendering. The views need no network access.

## Reference Links

- [Manufact scan](https://manufact.com/leaderboard/signozmcp)
- [Claude connector review](https://claude.com/docs/connectors/building/review-criteria)
- [Claude sandbox domain validation](https://claude.com/docs/connectors/building/mcp-apps/troubleshooting#ui-domain-validation-fails)
- [ChatGPT resource metadata](https://developers.openai.com/plugins/reference#component-resource-_meta-fields)

## Verification

Compared production binaries on HTTP and stdio for both protocol versions. The number of titled
tools rose from zero to 51 with Apps support. Removing only the titles produced identical tool
definitions. Both resource listings and reads returned the domain and preserved the CSP.
`make ci` passed with Go 1.26.11 and Chrome for Testing, including all 21 browser tests.

## Outcome

Every registered tool now has a display title. Both views declare `https://signoz.io` for ChatGPT.
Directory review and client rendering in hosted ChatGPT and Claude remain external checks.
