# Plan: Manage planned downtime for alert notifications

Status: In Progress
Issue: SigNoz/signoz-mcp-server#268, SigNoz/nerve-pod#368
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fplanned-downtime

## Context

MCP clients can read firing alerts but cannot schedule maintenance or change an existing
window. SigNoz exposes five operations on downtime schedules. An active window can mute
matching notifications while the rules keep evaluating. A window alone does not establish
whether any particular notification was suppressed.

## Approach

Generate the client from the pinned spec. Expose list, get, create, update and delete as
separate actions with the corresponding safety hints. Keep the API's nested schedule and
label expression. Reject accidental scope changes before a write and let SigNoz compile
expressions and check permissions. Use the stored record for edits and verify writes.

## Files to Modify

- `skaff.yml`, `internal/apiclient/` and `internal/client/` for the five routes and responses
- `internal/handler/tools/`, `guardrails/policy.go` and `pkg/instructions/` for tool behavior and routing
- `README.md`, `manifest.json` and the wire catalog for the advertised contract
- `tests/e2e/tests/` for the lifecycle on the pinned SigNoz release

## Key Decisions

### 2026-12-22

- Require an explicit selection on create. SigNoz treats an empty list as every rule.
  Preserve omitted selections, filters and other fields on update. Send one PUT so
  extending a window never creates a gap between deleting and recreating it.
- Follow the UI for one-time end times and weekly weekdays. Omitting those values
  can otherwise mean a permanent window or a window every day.
- Use SigNoz's status and kind and keep a distinction between a schedule and evidence
  about a particular alert. Richer alert status remains in SigNoz/nerve-pod#368.

## Reference Links

- https://github.com/SigNoz/signoz-mcp-server/issues/268
- https://github.com/SigNoz/nerve-pod/issues/368
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/alertmanagertypes/maintenance.go
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/frontend/src/container/PlannedDowntime/PlannedDowntimeForm.tsx

## Verification

Check registered handlers against a recording HTTP fixture, run the lifecycle against
disposable SigNoz, compare routing on the base and change, and run `make ci`.

## Outcome

Implementation in progress.
