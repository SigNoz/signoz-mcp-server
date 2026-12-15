# Plan: Explain service own time in trace details

Status: Done
Issue: SigNoz/nerve-pod#752
PR: https://github.com/SigNoz/signoz-mcp-server/pull/513

## Context

A service's own time includes uncovered time in Client and Producer spans. Agents
used that total to answer a question that excluded waits on other services.

## Approach

Distinguish span and service own time in the view description. Explain that the
difference between the service fields is the combined own time of Client and
Producer spans. For estimated local work, compare
`ownTimeExcludingOutboundNano` across services in the overview. When that field
is absent, exclude Client and Producer spans and sum span own time across pages.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go`, `internal/mcp-server/testdata/wire-catalog/tools-list.json` and `README.md` explain both paths.
- `tests/fixtures/telemetry.py` and `tests/e2e/tests/test_trace_fields.py` verify the fallback on a caller and a callee.

## Key Decisions

### 2026-12-15

The same overview request serves both questions, so OUT-7 calls for guidance in the
description only. Omit the grouped `time_spent` view when summing individual spans.
Excluding outbound spans can discard local processing, so describe the result as an estimate.
The overview already forwards service fields. Keep the fallback for the pinned
release and treat a reported zero as a valid value.

### 2026-12-16

Five of 24 answers with `fe4575c` explicitly attributed the entire 81.5 ms
difference to Client spans in their explanations. The requested numbers were
correct. Score attribution separately. Give the combined figure an explicit
label and require individual spans for a Client-only total.

## Reference Links

- [Trace highlights change](https://github.com/SigNoz/signoz/pull/13955)
- [SigNoz service aggregation](https://github.com/SigNoz/signoz/blob/v0.154.0/pkg/types/spantypes/trace_skeleton.go#L279-L299)
- [MCP guidance](../docs/mcp-best-practices.md)

## Verification

`make ci` and the focused trace e2e passed on SigNoz v0.154.0. The caller's total
fell from 20 to 10 ms after filtering. The callee retained 15 ms.

The initial EVL-1 run on a 32-span synthetic trace on v0.154.0 compared the
original description (`389d190`) with the filter alone (`397aace`). Correct answers to the indirect
question rose from 0/6 to 6/6. Both controls scored 6/6 on both builds.

For the larger comparison, three builds of `49f3895` differed only in the
registered view description. They used the original text from `389d190`, the
filter recipe (source blob `81635f6e`) and the overview guidance (source blob
`1f895cec`). All used SigNoz `efa238189` and a synthetic trace
with 1,033 spans across 12 services. Claude Code 2.1.347 loaded tools on demand.
Haiku 5.5 and Sonnet 5.5 each ran three fresh sessions per prompt and build,
alternating builds. All 54 answers were graded manually. None hit the ten-turn limit.

| Question | Expected | Original | Filter | Overview | Mean turns in build order |
| --- | --- | --- | --- | --- | --- |
| How long did checkout spend on its payment call beyond payment's own duration? | 15.5 ms | 6/6 | 6/6 | 6/6 | 3 / 3.17 / 3 |
| Which service has the most own time excluding Client and Producer spans? | email, 45.1 ms | 6/6 | 6/6 | 6/6 | 4 / 3.5 / 3 |
| Which services did the trace visit and which did the most work excluding waits? | All 12 services, email | 3/6 | 6/6 | 6/6 | 3.5 / 4 / 3 |

### Span and service questions

The same client and models ran three sessions each per prompt and build on a
32-span synthetic trace on SigNoz `efa238189`. The initial comparison used
`f16c1e2` and `fe4575c`. Each paired question required every value to have the
correct label. The three misses on the base build included 0.3 ms of Producer
time in the estimate, giving 2.9 ms.

| Question | Expected | Base | Overview |
| --- | --- | --- | --- |
| Checkout Server span versus service own time | 1.2 and 84.1 ms | 6/6 | 6/6 |
| Checkout work excluding outbound calls | 2.6 ms | 5/6 | 6/6 |
| Payment Client span contribution to checkout | 15.5 ms | 6/6 | 6/6 |
| Compare all four values | All four correctly labelled | 4/6 | 6/6 |

### Explaining the difference

On the same 32-span fixture, we compared `fe4575c` with a first revision that
defined the difference (description source blob `66092582`). We alternated
those builds, then ran the final wording (source blob `b2edce6c`) on the same
trace. The final wording names the label to use and says that a Client-only
total needs span data. Only the registered `view` description differed.
All 90 sessions used the client, models and three trials per prompt described
above. No runs were excluded. We graded requested values separately from
additional claims in the explanations.

| Question on the 32-span checkout trace | Expected | Previous | First revision | Final |
| --- | --- | --- | --- | --- |
| Payment Client span contribution | 15.5 ms | 6/6 | 6/6 | 6/6 |
| Server span versus service own time | 1.2 and 84.1 ms | 6/6 | 6/6 | 6/6 |
| Estimated local work | 2.6 ms | 6/6 | 6/6 | 6/6 |
| Compare all four values | All four correctly labelled | 6/6 | 6/6 | 6/6 |
| Difference between total and local work, and which kinds account for it | 81.5 ms across Client and Producer | 6/6 | 6/6 | 6/6 |

Across the four prompts that did not ask for a breakdown, 4/24 previous
answers, 9/24 first-revision answers and 2/24 final answers attributed all 81.5
ms to Client spans. The correct split was 81.2 ms Client and 0.3 ms Producer.
Two other final explanations used ambiguous labels and one gave an incorrect
outbound subtotal. This small sample measures a single trace.

## Outcome

The final wording kept all 30 requested answers correct, including the six
questions about the two outbound kinds. It reduced the observed Client-only
attribution errors in supporting text. The fallback remains available when
the service estimate is absent. Full local CI and the ready-plan check passed.

On the large trace, all six sessions with `fe4575c` answered the indirect
question from one overview call. Sessions with the filter recipe read the overview and the first
filtered page. Reading all 1,017 matching spans took 22 calls in a separate
check. Their per-service sums matched the overview. Very large service lists
can still require multiple windows.
