# Plan: Explain service own time in trace details

Status: Done
Issue: SigNoz/nerve-pod#752
PR: https://github.com/SigNoz/signoz-mcp-server/pull/513

## Context

A service can rank first by own time because its outbound calls spent time
waiting. Agents used that ranking to answer questions about local work.

## Approach

Define span and service own time in the trace `view` description. For local work,
compare `ownTimeExcludingOutboundNano` across services. Subtracting it from
`ownTimeNano` gives the combined own time of Client and Producer spans.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go`, the wire catalog and
  `README.md` explain the two service fields.
- `tests/e2e/tests/test_trace_fields.py` distinguishes the service total from
  the individual spans in the existing two-span trace.

## Key Decisions

### 2026-12-15

The same overview request serves both questions, so OUT-7 calls for guidance
in the description. Excluding outbound spans can discard local processing,
which makes the result an estimate.

### 2026-12-16

Release this change after SigNoz ships SigNoz/signoz#13955. The overview already
forwards the new field, so this change only needs to explain how to read it.

## Reference Links

- [SigNoz/signoz#13955](https://github.com/SigNoz/signoz/pull/13955)
- [MCP guidance](../docs/mcp-best-practices.md)

## Verification

Full local CI and the ready-plan check passed. The focused e2e verified a 250 ms
service total and span own times of 150 ms and 100 ms. Only the trace `view`
description changed in the tool catalog.

Claude Code 2.1.347 loaded tools on demand. Sonnet 5.5 ran three fresh
sessions per prompt per build, alternating `48a8b6d` and the PR build (source
blob `135ca794`) on one synthetic 32-span trace on SigNoz `efa238189`. All 24
sessions were scored on the requested values.

| Question and expected answer | Base | PR | Mean turns |
| --- | --- | --- | --- |
| Payment Client span own time (15.5 ms) | 3/3 | 3/3 | 3 → 3 |
| Checkout Server span vs. service (1.2 and 84.1 ms) | 3/3 | 3/3 | 3.33 → 4 |
| Checkout work excluding outbound calls (2.6 ms) | 1/3 | 3/3 | 3 → 3 |
| Difference from total (81.5 ms across Client and Producer) | 3/3 | 3/3 | 4 → 4 |

Two base answers counted 0.3 ms of Producer time as local work. Three PR
explanations used imprecise labels, including one that applied the combined
service label to a single Client span.

## Outcome

The overview distinguishes total own time from estimated local work while
preserving the existing service ranking.
