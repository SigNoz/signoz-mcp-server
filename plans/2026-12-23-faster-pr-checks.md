# Plan: Cut the time to a mergeable PR

Status: Done
Issue: None
PR: https://github.com/SigNoz/signoz-mcp-server/pull/549

## Context

A PR took 11.3 minutes from push to the last check (p50 of 20 pushes; p90 15, max 21). `e2e` finished
last every time, and `test / go` is the slowest required check on the PR and again in the merge
queue. `e2e` and other checks are about to become required, but only `ci` and `guardrails` ran on
merge groups, and `e2e` was skipped on fork and Dependabot PRs.

## Approach

- Compile each tool schema once per process. Tests register the whole catalog hundreds of times.
- Run the e2e suite across workers that share one SigNoz and one MCP server. Nearly all of its time
  was spent sleeping until seeded telemetry was queryable.
- Run every PR check on merge groups, and `e2e` on every PR through the unprivileged event.

Every test and check still runs.

## Files to Modify

- `internal/handler/tools/schema_compat.go` for the shared compiled schemas
- `Makefile`, `tests/fixtures/`, `tests/e2e/` and `tests/README.md` for the parallel suite
- `.github/workflows/` for merge groups, fork PRs and the checked-out commit

## Key Decisions

### 2026-12-23

- Key compiled schemas by tool, direction and schema digest. Without the digest, no existing test
  noticed a stale schema, so one was added.
- Start one MCP server in the pytest controller. One per worker built the docs index eight times at
  once and missed the 60s readiness limit on a loaded machine.
- Let one worker at a time change channels, policies and alert rules. SigNoz rewrites one
  Alertmanager config without a lock (SigNoz/signoz#13499): of 24 channels created 8 at a time, 21
  were missing from it. The lock sits in the test client, so new tests get it without a marker.
- Mark tests `serial` only when they restart SigNoz or compare workspace-wide state.
- Wait for the collector during setup. One test seeded without the `telemetry` fixture and passed
  only because an earlier test had waited.
- Keep `py-fmt` and `py-lint`, which need secrets, in their own workflow. Their label trigger would
  otherwise add a skipped `e2e` check, and GitHub accepts a skipped check as passed.
- Leave the ruleset alone. Requiring the new checks is a repository setting to change after this
  merges.

## Reference Links

- https://github.com/SigNoz/signoz-mcp-server/pull/534
- https://github.com/SigNoz/signoz/issues/13499
- https://github.com/SigNoz/signoz/issues/12825

## Verification

Timings are local unless marked, on an 8-core Mac shared with other work.

| | Before | After |
|---|---|---|
| `internal/handler/tools`, `-race` | 236s | 70-85s |
| `internal/mcp-server`, `-race` | 84s | 39-52s |
| e2e setup and suite, new stack | 686s (CI) | 147s (66s and 81s) |

- The Go suite passes with `-race -count=1`, also at `GOMAXPROCS=4`. The new schema test fails when
  the digest is removed from the key.
- The e2e suite passes on a new stack, as CI runs it: 145 passed, 1 skipped, the same as on `main`.
  Repeats on one stack start failing after about five runs, when the collector passes its limit of
  256 services. `tests/README.md` says to recast.
- After four suite runs the stored Alertmanager config held no leftover receivers. Before the write
  lock it held eight.
- `actionlint` passes on the changed workflows. Evaluating each job's condition for six events
  showed every job running on a merge group except `pr-title`, and `e2e` running on every PR.
- Not run: a real merge group, which needs this change on the queue's commit, and the browser checks
  for the MCP Apps views locally, because the machine has no Chrome.

## Outcome

The local results above point to PR checks of about 5 minutes, down from 11.3. The PR records the
measured CI times. Still open, and outside this repository: the shared Go test workflow restores a
cache with no race-detector build output, and the shared build workflow installs cross-compilers that
a build with CGO off does not use.
