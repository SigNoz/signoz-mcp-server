# Plan: Explain service own time in trace details

Status: Done
Issue: SigNoz/nerve-pod#752
PR: https://github.com/SigNoz/signoz-mcp-server/pull/513

## Context

A service's own time includes uncovered time in Client and Producer spans. Agents
used that total to answer a question that excluded waits on other services.

## Approach

Define own time in the view description. To estimate local work, filter out Client
and Producer spans and sum the remaining spans' own time per service across pages.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go`, `internal/mcp-server/testdata/wire-catalog/tools-list.json` and `README.md` explain the filter.
- `tests/fixtures/telemetry.py` and `tests/e2e/tests/test_trace_fields.py` verify it on a caller and a callee.

## Key Decisions

### 2026-12-15

The same overview request serves both questions, so OUT-7 calls for guidance in the
description only. Omit the grouped `time_spent` view when summing individual spans.
Excluding outbound spans can discard local processing, so describe the result as an estimate.

## Reference Links

- [SigNoz service aggregation](https://github.com/SigNoz/signoz/blob/v0.154.0/pkg/types/spantypes/trace_skeleton.go#L279-L299)
- [MCP guidance](../docs/mcp-best-practices.md)

## Verification

`make ci` and the focused trace e2e passed on SigNoz v0.154.0. The caller's total
fell from 20 to 10 ms after filtering. The callee retained 15 ms.

EVL-1 compared `389d190` with the final description (blob `81635f6e` on `f16c1e2`).
Claude Code 2.1.347 loaded tools on demand. Haiku 5.5 and Sonnet 5.5 at medium
effort each ran three fresh sessions per prompt and build, alternating builds.
All 36 answers were graded manually on one reconstructed 32-span trace on
SigNoz v0.154.0. The trace fit one page. No runs were excluded.

| Question | Expected | Before | After | Mean turns |
| --- | --- | --- | --- | --- |
| How long did checkout spend on its payment call beyond payment's own duration? | 15.5 ms | 6/6 | 6/6 | 3 to 3 |
| Which service has the most own time excluding Client and Producer spans? | email, 45.1 ms | 6/6 | 6/6 | 3 to 3 |
| Which service spent the most time on its own work, excluding waits on other services? | email | 0/6 | 6/6 | 3.67 to 4 |

## Outcome

All six sessions used the filter for the indirect question and identified email.
The overview and the backend calculation remain unchanged.
