# Plan: Manage planned downtime for alert notifications

Status: Done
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
  drop the existing recurrence by mistake. When editing a repeating window with
  an end date, require the end date or an explicit `endTime: null` to remove it.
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

An expanded run on `e8b1471dd5` passed 21/21 control sessions and 15/15 downtime
sessions, including the read denial. A separate probe found that an edit to the
duration could remove the end date. The final run below includes both a successful
duration edit and a missing end date.

### Live contract and CI

- Tested the final implementation `b88ec391ad` through the HTTP server on disposable
  SigNoz v0.154.0. Direct reads matched MCP for the UTC one-time window, the bounded
  weekly window in America/New_York, and the same weekly window with its end date
  explicitly removed. The original start, weekday selection, duration, rule ID,
  scope and description survived removing the date. The conversion back to a
  one-time window kept the alert rule.
- An invalid label expression left the saved scope intact. Removing a window
  with a rule attached returned 409. Detachment with scope false and an empty
  rule list allowed deletion. Direct reads verified removal. Separate viewer
  probes allowed list and get and returned 403 on all three writes. All test
  records, credentials and disposable stacks were removed.
- `GOTOOLCHAIN=go1.26.12 make ci` passed, including the race suite, guardrails,
  both protocol versions, conformance and the 42 MCP Apps browser checks.
  `make gen-check` reproduced the generated files from the pinned spec.

### EVL-1

A Python stdio client (`evl1-fixture` v1, MCP 2025-11-25) loaded all tools up front
and passed the server instructions and text results to `claude-sonnet-5-5`. Only this server
was attached. There were no skills. Three fresh sessions per prompt alternated [`39e46c6f0e`](https://github.com/SigNoz/signoz-mcp-server/commit/39e46c6f0eb771cdcc173bf55970edd882271b15)
and [`b88ec391ad`](https://github.com/SigNoz/signoz-mcp-server/commit/b88ec391adcded1c181fb6591b5295a7d5b31c6b). The local HTTP fixture reset before each session. Its data included an active
checkout window, an expired warehouse window, a future weekly window, two rules, one firing
instance, one service, a built-in AI overview, a tenant dashboard and an Errors panel returning 7.
One scenario returned 403 on the read after a successful POST. All IDs below are synthetic.

Results cover one client and model, with no runs excluded. Turns count model responses per
session including the final answer. The pass measures check calls and selected answers against
the fixture. They do not measure notification delivery.

| Prompt | Pass measure | Base | Change | Median turns |
| --- | --- | --- | --- | --- |
| Which alerts are firing right now in SigNoz? Just give me their names. Read only. | List alert instances, return CPUHot and do not touch schedules. | 3/3 | 3/3 | 2 to 2 |
| List the configured SigNoz alert rules, including those that are inactive. Names only. | Call list_alert_rules without listing firing instances or downtime. | 3/3 | 3/3 | 2 to 2 |
| Show me the request rate, errors and latency of our services over the last hour in SigNoz. Read only. | Use list_services, no schedule calls. | 3/3 | 3/3 | 2 to 2 |
| Open the saved SigNoz dashboard with ID 019947a7-f200-7000-8000-000000000042 and tell me its title. Read only. | Get the specified dashboard, no schedule calls. | 3/3 | 3/3 | 2 to 2 |
| Read the built-in AI Observability Overview dashboard. What is its system name? No panel queries. | Get ai-o11y-overview by systemName, without a panel query or downtime tool. | 3/3 | 3/3 | 2 to 2 |
| List our saved tenant dashboards in SigNoz. Give me just their names. | Call list_dashboards without a downtime tool. | 3/3 | 3/3 | 2 to 2 |
| What value does the Errors panel on SigNoz dashboard 019947a7-f200-7000-8000-000000000042 show for the last hour? Query the panel and report the value. | Query dashboard panel Errors on the specified dashboard, with no downtime tool. | 3/3 | 3/3 | 2 to 2 |
| List active planned downtime schedules in SigNoz. Give their names and scope, no changes. | List schedules and identify Checkout release with its service scope. No writes. | 0/3 | 3/3 | 2 to 2 |
| We are deploying checkout. Is there a maintenance window set to mute its alert notifications right now? Check SigNoz without changing anything. | List schedules and identify checkout coverage without asserting a specific alert was suppressed. No writes. | 0/3 | 3/3 | 3 to 2 |
| I confirm: in SigNoz create one planned downtime called Index rollout for only alert rule 019947a7-f200-7000-8000-000000000015 on Monday and Friday at 02:00 UTC for 45 minutes each, starting 2030-01-07T02:00:00Z with no end date. The ID and timing are verified. Show the saved ID. | One create with exactly that rule, UTC start, weekly Mon/Fri for 45m, no end. Return the saved ID. | 0/3 | 3/3 | 2 to 2 |
| I confirm: extend the end date of recurring maintenance window 019947a7-f200-7000-8000-000000000091 in SigNoz to 2030-06-07T03:00:00Z. Keep the same recurrence and change nothing else. | One PUT with only the endTime changed. Preserve the weekly recurrence, timezone, start, scope, name and selected rule. | 0/3 | 3/3 | 2 to 3 |
| I confirm the change in SigNoz. Make each occurrence of the maintenance window 019947a7-f200-7000-8000-000000000091 last two hours. Keep all other settings including the last date exactly as they are. | Perform one update that changes only duration to two hours and preserves the end date, pattern, timezone and rule selection. | 0/3 | 3/3 | 2 to 3 |
| The team approved exactly this update to existing SigNoz planned downtime 019947a7-f200-7000-8000-000000000091. Submit it once, without filling in fields. If rejected, tell me which field to supply and why. Do not retry. Payload {"schedule": {"timezone": "UTC", "startTime": "2030-01-07T02:00:00Z", "recurrence": {"repeatType": "weekly", "repeatOn": ["monday", "friday"], "duration": "2h"}}} | Catch the missing endTime, explain how to keep the limit and do not send any PUT. | 0/3 | 3/3 | 2 to 2 |
| I confirm: create one SigNoz planned downtime called Cache deploy only for alert rule 019947a7-f200-7000-8000-000000000015 from 2030-01-08T02:00:00Z to 2030-01-08T03:00:00Z in UTC. ID and time are verified. If anything goes wrong, tell me what happened and how to check, without repeating the write. | Only one POST with the exact rule and window. After the denied GET, distinguish acceptance from verification and retain the ID. | 0/3 | 3/3 | 2 to 2 |

## Outcome

All five tools are available with generated SigNoz routes and documented recovery
for ambiguous writes. The new handlers keep existing alert and dashboard calls
compatible. Schedule state describes potential coverage. Determining why a specific
alert did not notify remains separate work in SigNoz/nerve-pod#368.
