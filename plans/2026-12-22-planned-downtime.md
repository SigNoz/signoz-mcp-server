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
- `README.md`, `docs/architecture.md`, `manifest.json` and the wire catalog for the advertised contract
- `tests/e2e/tests/` for the lifecycle on the pinned SigNoz release

## Key Decisions

### 2026-12-22

- Require an explicit selection on create. SigNoz treats an empty list as every rule.
  Preserve omitted selections, filters and other fields on update. Send one PUT so
  extending a window never creates a gap between deleting and recreating it.
- Follow the UI for one-time end times and weekly weekdays. Omitting those values
  can otherwise mean a permanent window or a window every day.
- Require an explicit `recurrence: null` when converting an existing repeating
  schedule into one continuous window. An edit to the end date alone must never
  drop the existing recurrence by mistake.
- Sort the matching rows by ID before paging. The backend has no guaranteed order.
  Reversing two rows between requests otherwise returned the first window twice.
- SigNoz rejected deletion of a window with attached rules. Leave detachment to
  a separate explicit update with `alertIds: []` and `scope: "false"` together.
  This removes the references without extending the mute to every rule. Check
  both existence before delete and absence afterwards because a missing ID can
  return 204 from DELETE.
- Use SigNoz's status and kind and keep a distinction between a schedule and evidence
  about a particular alert. Richer alert status remains in SigNoz/nerve-pod#368.

## Reference Links

- https://github.com/SigNoz/signoz-mcp-server/issues/268
- https://github.com/SigNoz/nerve-pod/issues/368
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/alertmanagertypes/maintenance.go
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/frontend/src/container/PlannedDowntime/PlannedDowntimeForm.tsx

## Verification

The recorded HTTP checks reproduced a missing rule selection, changing page order,
an accidental switch to continuous downtime, and a denied read after creation.
The last case showed that a client using only text blocks lost the new ID, even
though the structured error included it. Return the ID in both places. A repeat
of the 16 stdio failure and recovery cases showed no write replay.

The initial EVL-1 comparison of `39e46c6f` and `aa8de2fd` passed 3/3 on both
builds for firing alerts, service rate/errors/latency and a dashboard by ID.
The change passed 3/3 for direct and indirect window discovery and a weekly
create, up from 0/3 for each. The text-only recovery prompt missed the ID in
all three runs, motivating the change above.

## Outcome

Implementation in progress.
