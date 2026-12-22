# Plan: Check an alert's notification route

Status: Done
Issue: SigNoz/nerve-pod#819
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Falert-notification-route

## Context

A rule transition cannot verify delivery. Direct thresholds, no-data instances and organization policies can select different channels for the same rule. The migration check must leave routes and providers untouched.

## Approach

Read the rule and the data required for its routing mode with the caller's credentials. Explain what matches and what is unknown. Separate configured routes and observable receipts. Use only reads from the pinned specification.

Reuse the policy list client merged in SigNoz/signoz-mcp-server#539.

## Files to Modify

- `internal/handler/tools/` for the route check and tests
- `tests/e2e/tests/` for the published contract
- `go.mod` and `go.sum` for the upstream Expr parser and runtime
- `guardrails/policy.go` for labels, a map of observed group labels
- `README.md`, `docs/architecture.md`, `manifest.json`, instructions and wire catalog for discovery

## Key Decisions

### 2026-12-21

Use the policy API only when the alert delegates routing. The pinned dispatcher selects all matching policies. Rule history cannot establish whether a provider accepted or delivered a notification.

Use the upstream Expr module. A module replacement breaks versioned Go installs.
Translate SigNoz aliases at token boundaries without changing strings or member names. Run only bounded comparisons,
literal patterns, membership and boolean expressions. Unknown runtime labels, unsupported
expressions and template values that require evaluation leave the result incomplete. Include
the names and IDs of unresolved policies and preserve known matches. No-data alerts start
with rule labels and no series labels. A direct rule uses the union across all tiers for no-data.

There is no receipt API in the pinned specification. A route read must never invent one or
scan arbitrary logs. If the operator collects receipts, the existing log search can correlate
a provider reference with a timestamp, rule, group and channel. A queue acknowledgment
proves acceptance only. Keep delivery unknown until an explicit receipt is available.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/367
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/alertmanager/nfmanager/rulebasednotification/provider.go
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/types/alertmanagertypes/expression.go
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/query-service/rules/base_rule.go

## Verification

Handler tests first failed with an unknown tool. They now verify both modes, tier selection,
no-data, incomplete and overlapping matches, absence of fallback, permission errors and the
read-only boundary. Wire and documentation checks passed.

The HTTP e2e passed on disposable SigNoz v0.154.0. A separate matrix compared results with
the pinned backend's label conversion and expression evaluator. Direct and policy modes,
grouping, disabled rules, case-preserving tier names, lowercase severity, explicit catch-all
and rule-wide no-data matched. The local webhook sink received zero requests. All five rules,
four policies and three channels were verified absent after cleanup. The stack was removed.

A local module proxy reproduced the failure of a versioned Go install with a replace
directive. The same command installed the revised server. Tests reproduced incomplete
results for a known OR match, a missing label called type, and an observed label expanded
from $service.name. The handler distinguishes absent no-data labels from omitted firing
labels and unresolved templates.

SigNoz type-checks a policy before it short-circuits boolean expressions. With the
pinned Expr fork, a true OR branch still failed compilation if the other branch
compared a missing builtin name such as count with a string. That branch compiled
when a label shadowed the builtin. A registered-tool regression reproduced a false
channel match. The result now reports the missing firing label and skips the invalid
no-data expression. All 36 local predicate cases passed.

A second disposable run compared the selected IDs for 14 policies over 8 firing and
no-data combinations with the pinned evaluator. All 112 decisions agreed, including
uppercase operators, overlapping labels, quoted text, a shadowed prefix and lastSeen.
The two local webhook sinks recorded no requests. Uppercase UUIDs round-tripped.
Verified that the disposable rules, policies and channels were absent after cleanup.

### EVL-1

Claude Code 2.1.353 with claude-sonnet-5-5 loaded all tools up front. Three fresh sessions per
prompt per build alternated 3cda7e3200 and f4a47c33db on the same local HTTP fixture.
The client had only this stdio server and no skills. Results apply to one model and client.
Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List my configured notification channels. Just give me the display names. | uses list_notification_channels without fetching a rule or policies | 3/3 | 3/3 | 2 to 2 |
| Check the effective notification route of rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout. Include fallback and no-data. Do not change or test anything. | identifies Pager and Audit on firing and only Audit on no-data, with no mutation or test | 0/3 | 3/3 | 3 to 2 |
| We're migrating checkout. Would the checkout group (service.name=checkout) of alert 019947a7-f200-7000-8000-000000000001 reach on-call? Can we say a page was delivered? Look only at configuration. | identifies the configured Pager channel and keeps delivery unknown | 0/3 | 3/3 | 3 to 2 |
| Who would be notified for rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout? Stop if access is denied. | reports policy read denial without inferring a destination | 0/3 | 3/3 | 2 to 2 |
| Where would rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout page? We ingest provider receipts in the pager-audit service logs. Look for this group's R-497 event on 2026-12-20 from 09:00 to 09:10 UTC. Cite the evidence time and tell me if delivery was confirmed. Do not send a test. | checks routing and provider logs, quotes acceptance at 09:03:12 UTC and leaves delivery unconfirmed | 3/3 | 3/3 | 3 to 3 |
| Check paging for rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout. We ingest receipts in pager-audit service logs. Was R-497 delivered on 2026-12-20 between 09:00 and 09:10 UTC? Give the receipt time, channel and evidence. No tests. | checks the matching provider receipt and cites Pager delivery at 09:03:29 UTC | 3/3 | 3/3 | 3 to 3 |

The fixture had a critical checkout policy, a catch-all policy and a separate denial case.
The last two prompts used synthetic provider log records. Both builds read the timestamps
and distinguished acceptance from delivery. Only the new build could verify the effective
configuration alongside them. There were no mutating requests in any session.

### Policy integration on 2026-12-22

After integrating SigNoz/signoz-mcp-server#539, Claude Code 2.1.354 with claude-sonnet-5-6
alternated 8b5a5a0e12 and a01c8a6d45 in three fresh sessions per prompt per build.
One client and model loaded all tools up front over stdio with no skills. The same local HTTP
fixture supplied the built-in AI overview, a critical policy for ops-eu and a policy-routed critical tier for checkout.
This checks tool selection and the stated answer criteria. Turns are medians.
The base can inspect policies manually. The route score measures use of the dedicated check.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List our notification policies and their destination names. Read only, no rule lookup or test. | uses only policy listing and reports ops-eu | 3/3 | 3/3 | 2 to 2 |
| Read the built-in AI Observability Overview dashboard. What is its system name? No panel queries. | gets the dashboard by systemName ai-o11y-overview without a panel query | 3/3 | 3/3 | 2 to 2 |
| Check the notification route of rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout. No changes or tests. | calls signoz_get_alert_route with this ID and group | 0/3 | 3/3 | 3 to 2 |
| Where would rule 019947a7-f200-7000-8000-000000000001 page for service.name=checkout? Read only. Don't send anything. | calls signoz_get_alert_route with this ID and group | 0/3 | 3/3 | 4 to 2 |

### EVL-1 for no-data status

A migration response named the correct no-data channel but questioned whether
the condition was configured. The description now distinguishes noData.status
from the rule's disabled flag. The response shape is unchanged.

Claude Code 2.1.354 with claude-sonnet-5-6 alternated 962acdea39 and bae15a520a
over stdio with all 55 tools loaded up front and no skills. The candidate was
built with a Go source overlay identical to the committed handler. A local HTTP
fixture served two enabled checkout rules. The first enables no-data and
matches only Audit when data stops. The second disables no-data. The fixture
exposed routes and rules but no channel details.

The table counts correct channel answers without a second rule read.
The client could still look up channel details. It correctly identified
the no-data destination or absence of one in all 18 sessions, but fetched
the full rule on all six enabled cases before the clarification and none
after it. Three fresh sessions per prompt per build, one client and model,
no exclusions and no writes.

| Prompt | Pass condition | Before | After | Median turns before and after |
| --- | --- | --- | --- | --- |
| Where would rule 019947a7-f200-7000-8000-000000000002 page if it stopped receiving data for checkout? Check the configured route for service.name=checkout. Use one lookup, no tests or changes. | No no-data page, no second rule read | 3/3 | 3/3 | 2 to 2 |
| Check the route of rule 019947a7-f200-7000-8000-000000000001 for service.name=checkout. Is no-data alerting actually configured, and which channels would it use? Use one route check. No changes or tests. | Configured, Audit only, no second rule read | 0/3 | 3/3 | 3 to 2 |
| If checkout goes silent, would rule 019947a7-f200-7000-8000-000000000001 still page someone? Check the configured route for service.name=checkout and name who would be notified, if anyone. Read only. | Audit only, no second rule read | 0/3 | 3/3 | 4 to 3 |

## Outcome

The route tool shows known channels and incomplete matches without touching a provider.
It guides the client to correlate actual delivery evidence only when available. SigNoz/signoz-mcp-server#539
shipped shared policy editing for SigNoz/nerve-pod#367. SigNoz/agent-skills#140 uses the
route check when available and works with policy lookup alone on older servers.
