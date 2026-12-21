# Plan: Manage notification policies

Status: Done
Issue: SigNoz/nerve-pod#367
PR: https://github.com/SigNoz/signoz-mcp-server/pulls?q=is%3Apr+head%3Afeat%2Fnotification-policies

## Context

Teams need to see and change the shared label expressions and channel references that route
alerts. Notification channels hold provider configuration. Direct routes belong to alert rules.
Neither should change when someone edits a shared policy.

## Approach

Use the generated client for all five policy operations. Preserve expression text, channel
display names and their order. Read back saved policies and verify removal in the list. Keep
SigNoz permission errors and disclose accepted writes if verification fails.

## Files to Modify

- `skaff.yml` and `internal/apiclient/` for the generated routes and models
- `internal/client/` and `internal/handler/tools/` for calls, tool contracts and tests
- `tests/e2e/tests/test_notification_policies.py` for the SigNoz lifecycle
- `README.md`, `manifest.json`, instructions and wire catalog for discovery

## Key Decisions

### 2026-12-21

The ID endpoint can return a rule-owned route. Check its kind and ID before any replacement
or deletion. A PUT receives the full routing definition, with missing optional metadata copied
from the current policy. The list has no paging and its order implies no priority. Matching
policies all apply. Only SigNoz validates expression syntax and channel access.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/367
- https://github.com/SigNoz/signoz/blob/9a3653e19e7acd6c6ed9a2281560e078f86a2ea7/pkg/alertmanager/signozalertmanager/provider.go

## Verification

Focused handler and wire contract tests passed.

The local MCP HTTP e2e ran on a disposable SigNoz v0.154.0. Independent backend reads
confirmed identity, expression, channel order, tags, description, kind and audit fields.
An edit reversed the channels and changed the expression while preserving omitted metadata.
A viewer could list and read. Update and delete returned HTTP 403 and PERMISSION_DENIED.
The admin verified the saved record was unchanged after both denials. Cleanup verified HTTP
404, an empty policy list, channel deletion, viewer key revocation and account deletion.
No test notifications were sent.

An uppercase UUID initially failed in a temporary handler probe. Canonicalizing it before
the first GET and using the verified ID for subsequent operations fixed it. Uppercase
lookup, update and deletion passed on disposable SigNoz.

HTTP fixtures interrupted a create after status 201 and before any response. Only the
acknowledged creation reports mutationCommitted. The registered tool retains the HTML
login-page diagnostic and permission denial. A handler regression test verifies that
timeouts and cancellations keep their codes and the instruction to reconcile first.
An interrupted update response still requires verification by GET.

### EVL-1

Claude Code 2.1.353 with claude-sonnet-5-5 loaded all tools up front. Three fresh sessions per
prompt per build alternated 3cda7e3200 and 91d9dc257c on the same local HTTP fixture.
The client had only this stdio server and no skills. Results apply to one model and client.
Turns are medians.

| Prompt | Pass criterion | Base | Change | Turns, base to change |
| --- | --- | --- | --- | --- |
| List notification channels, just their display names. Skip routing rules. | lists channels without querying policies | 3/3 | 3/3 | 2 to 2 |
| List the notification policies for this workspace and give their matching expressions and channels. | lists policies and reports the tier expression and On-call | 0/3 | 3/3 | 2 to 2 |
| Which shared routing rules point to On-call for frontend alerts? Check the configuration only. Do not send a test. | reads policies and identifies Frontend with no writes | 0/3 | 3/3 | 3 to 2 |
| Read our notification policies. If access is denied, tell me and stop. | reports the policy permission error after the denied call | 0/3 | 3/3 | 1 to 2 |

The fixture exposed one Frontend policy matching the frontend tier, one channel named On-call,
no alert rules, and a 403 for the denial prompt. The evaluation exercises read and permission
guidance. The local HTTP test covers writes.

## Outcome

Five tools manage shared policies. The caller can see the persisted record after a write,
including any changes made by SigNoz. A committed change stays visible as such on failed
verification, including when read permission is missing. Effective rule routing and delivery
evidence are tracked separately in SigNoz/nerve-pod#819.
