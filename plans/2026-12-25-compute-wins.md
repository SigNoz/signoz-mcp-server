# Plan: Cut repeated work in CI, the server and local test runs

Status: Done
Issue: None
PR: https://github.com/SigNoz/signoz-mcp-server/pull/567

## Context

An audit of agent transcripts and CI history found the same work being done more than once.

- In the last 300 pull request runs of each of five workflows, back to November 20, 189 were still
  going when a newer commit arrived. They used about 689 more runner-minutes. On December 23, 28 runs
  were canceled by hand while jobs waited up to 50 minutes for a runner.
- For a 50 MB log page the server allocated 365 to 459 MB to record the result's size and 310 MB to
  count its rows, and it buffered SigNoz's response twice. SigNoz/nerve-pod#417 names these copies.
- Editing one line of a test recompiled the e2e server image, four Chromes ran at once in the
  browser tests, and `check-guardrails` linked every test binary twice.

## Approach

Remove the repeated work and keep every check and every tool result as it is. Nine independent
changes, one commit each, which began as SigNoz/signoz-mcp-server#558 to
SigNoz/signoz-mcp-server#566.

## Files to Modify

- `.github/workflows/`: cancel pull request runs that a newer push replaces
- `internal/mcpcontract/result_size.go`, `internal/mcp-server/server.go`: result size
- `internal/handler/tools/completeness.go`: row counts
- `internal/client/`: one response buffer
- `.dockerignore`, `Makefile`: e2e image context and the guardrail check
- `mcp-apps/`: browser test parallelism and the chart zoom test
- `CLAUDE.md`: guidance for agents

## Key Decisions

### 2026-12-25

- Leave stacked pull requests out of the cancellation. GitHub can start two runs for one commit of a
  stack, and required checks look only at the latest, so canceling that one would block the merge. In
  SigNoz/signoz, where `e2eci` cancels by pull request, the later run was canceled in 1 of 34 pairs.
- Let `encoding/json` do the escaping when measuring text, in chunks, instead of reimplementing its
  rules. The size stays exact.
- Keep the size helper in `internal/mcpcontract`. It sets `Content` on a private copy, which a
  guardrail forbids in `internal/mcp-server`. The guardrail is unchanged.
- Take the guardrail inventory from the tests that ran, not from a separate listing.
- Ship the nine changes in one pull request, at the maintainer's request.
- Do not set a default `GOMEMLIMIT` here. An earlier plan, `mcp-oom-hardening.plan.md`, leaves it to
  the deployment.

## Reference Links

- https://github.com/SigNoz/nerve-pod/issues/417
- https://github.com/SigNoz/signoz-mcp-server/pull/549
- https://github.com/SigNoz/signoz/pull/14196 applies the same cancellation in SigNoz/signoz
- https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/optimizing-ci-for-stacked-pull-requests

## Verification

Local timings, on a 12-core Mac shared with other work.

| | Before | After |
|---|---|---|
| Server CPU, 8 log searches of 56 MB, 4 at a time | 33.6-35.0s | 22.8-25.1s |
| Rebuild the e2e image after a test edit | 34s | 1s |
| CPU for `make check-guardrails`, warm cache | 22.5s | 11.8s |
| Peak Chrome memory in the browser tests | 1,114-1,649 MB | 1,037-1,074 MB |

- Every step of `make ci` passes on the combined branch, and the live e2e suite passes in CI.
- Result sizes matched `json.Marshal` on 3,000 generated results, and row counts matched the old code
  on 60,000 generated payloads.
- `make check-guardrails` fails on a test missing from the inventory, an unlisted test, a failing
  test and a compile error.
- A second push canceled all six workflows running for the first commit on
  SigNoz/signoz-mcp-server#558.
- `chart.test.ts` passed 12 of 12 runs. In two of them the new wait recovered a lost mouse move.
- Not run: a merge queue run, and a stacked pull request.

## Outcome

All nine changes shipped as planned. The out-of-memory kills in SigNoz/nerve-pod#417 are not fixed:
peak memory stayed within the noise, and bounding result size is what addresses them. The guardrail
change shows no clear gain in CI, where compiling from a cold cache takes most of the step.
