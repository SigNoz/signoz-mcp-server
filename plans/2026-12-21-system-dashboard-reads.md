# Plan: Read system dashboards and run their panels

Status: Done
Issue: SigNoz/nerve-pod#696
PR: [feat/system-dashboard-reads into main](https://github.com/SigNoz/signoz-mcp-server/compare/main...feat/system-dashboard-reads)

## Context

The AI Observability overview displays a dashboard provisioned by SigNoz. The dashboard list
excludes it and its read response omits the id. The browser uses a local state key that fails
when sent to the dashboard id route. The pinned API exposes GetSystemDashboard by definition name.

## Approach

Let the existing dashboard read and panel query accept the bare system name in place of their
usual id. Resolve both through the tenant client. Keep ordinary dashboard reads, writes and list
pagination intact. Link the overview to its own UI page and keep unknown system pages unlinked.

## Files to Modify

- `skaff.yml`, `internal/apiclient/`, `internal/client/` for the generated read.
- `internal/handler/tools/`, `pkg/util/` for selectors, links, results and behavior tests.
- `guardrails/policy.go`, `pkg/instructions/`, `manifest.json`, `README.md`, `docs/` and
  the wire catalog for the advertised contract.
- `tests/e2e/tests/` for a read and a panel query against the pinned SigNoz release.

## Key Decisions

### 2026-12-21: Keep the definition name distinct from an id

The same two tasks apply to saved and built-in dashboards. Both tools use `systemName` so a
caller can carry the name from a read to a panel query. A display title is ambiguous, and the
name stored on the dashboard includes a reserved prefix the API rejects in the path.
The new vocabulary entry represents this distinct selector. Only the two reads accept it.

The input schemas express the choice with a conditional because some clients reject a
top-level `oneOf`. Both handlers enforce the same choice for clients that skip validation.
Neither read retries a failed request through the other route.

## Reference Links

- [System dashboard read](https://github.com/SigNoz/signoz/blob/a4f5c3bbdd00f60ee5f6b7f4d586956b593fd23b/docs/api/openapi.yml#L21532)
- [MCP review checklist](../docs/mcp-best-practices.md#11-evaluation-and-pr-review-checklist)

## Verification

`GOTOOLCHAIN=go1.26.11 make ci` passed, including the race detector, contract checks, both
protocol eras and all 42 browser tests. `make gen-check` reproduced the generated files.
Reviewed the MCP checklist in section 11 and ran `actionlint` on the guardrails workflow.

Two targeted e2e tests passed twice on ephemeral SigNoz v0.154.0. The MCP response preserved
the complete upstream spec, including all 29 panels and four variables, and returned the
overview link. With two calls seeded for one service and one for another, the LLM calls
panel returned two for the selected service. Both its title and id selected the same panel.

Compared `3dfe573d` with this change using three alternating pairs of fresh stdio processes.
The HTTP fixture served the pinned overview definition, a tenant dashboard, and a scalar
query result. The client loaded the catalog and supplied the calls directly.

| Request | Base | Change |
| --- | --- | --- |
| Read the system dashboard named ai-o11y-overview | 0/3 | 3/3 |
| Find how the AI Observability overview calculates Total cost | 0/3 | 3/3 |
| Run LLM calls for checkout in the last hour | 0/3 | 3/3 |
| Read the saved dashboard by its id | 3/3 | 3/3 |

On the new build a prefixed name and conflicting selectors failed before HTTP. Retrying
with the bare name worked in all three runs. This is a contract replay. EVL-1 model
selection was skipped because the fixture client supplies the calls and no isolated
model evaluation was configured. A Noz HTTP client also exercised both reads with modern
discovery and legacy initialization.

## Outcome

Both read tools return a reusable `systemName` for built-in dashboards. The dashboard
definition carries `readOnly: true`. Tenant id lookups and all write contracts stay intact.
