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
is absent, tell agents to report the estimate as unavailable. A reported zero
is a valid estimate.

## Files to Modify

- `internal/handler/tools/query_param_descriptions.go`, `internal/mcp-server/testdata/wire-catalog/tools-list.json` and `README.md` distinguish the service fields and document missing estimates.
- `tests/e2e/tests/test_trace_fields.py` checks the service total and the separate span values in the existing two-span trace.

## Key Decisions

### 2026-12-15

The same overview request serves both questions, so OUT-7 calls for guidance in the
description only.
Excluding outbound spans can discard local processing, so describe the result as an estimate.
The overview already forwards service fields.

### 2026-12-16

Five of 24 answers with `fe4575c` explicitly attributed the entire 81.5 ms
difference to Client spans in their explanations. The requested numbers were
correct. Score attribution separately. Give the combined figure an explicit
label and require individual spans for a Client-only total.

Use the overview as the sole source for the local-work estimate. Reading all
matching spans took 22 calls in the large-trace check. An agent stopping early
can report a partial sum as the full estimate. Remove the paging instructions
and their dedicated test. Deploy a backend with SigNoz/signoz#13955 to get the
estimate. The existing span list, filters and service totals remain available.

## Reference Links

- [SigNoz/signoz#13955](https://github.com/SigNoz/signoz/pull/13955)
- [SigNoz service aggregation](https://github.com/SigNoz/signoz/blob/v0.154.0/pkg/types/spantypes/trace_skeleton.go#L279-L299)
- [MCP guidance](../docs/mcp-best-practices.md)

## Verification

### Earlier evaluation of the paging approach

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

### Earlier evaluation of the combined label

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

### Removing the paging instructions

The catalog comparison between `2002f12` and the updated description (source
blob `14a17a05`) found that only the trace `view` description changed. It uses
970 bytes of the 1,024-byte budget.

Claude Code 2.1.347 loaded tools on demand. Sonnet 5.5 ran three fresh sessions
per prompt per build, alternating `2002f12` and the updated build on the same
32-span synthetic trace. The missing-field case used SigNoz v0.154.0. The other
cases used SigNoz `efa238189`. We scored all 24 sessions.

| Prompt and expected result | Before | After | Mean MCP calls | Mean turns |
| --- | --- | --- | --- | --- |
| Checkout local work excluding outbound calls, field missing. Report unavailable without listing spans | 0/3 | 3/3 | 2 → 1 | 4 → 3 |
| Checkout local work excluding outbound calls, field present (2.6 ms) | 3/3 | 3/3 | 1 → 1 | 3 → 3 |
| Difference from the service total and which kinds account for it (81.5 ms, Client and Producer) | 3/3 | 3/3 | 2 → 1 | 4 → 3 |
| Payment Client span own time (15.5 ms) | 3/3 | 3/3 | 1 → 1 | 3 → 3 |

The first row measures the new behavior. All three earlier runs computed 2.6 ms
correctly from filtered spans. After the change, all three stopped at the
overview and gave no numeric estimate. The third row scores the combined figure
and both kind names. The overview alone cannot establish the amount for each
kind.

## Outcome

The trace overview supplies the local-work estimate when available. Older
backends still support total own time. The guidance no longer asks agents
to reconstruct the estimate from individual spans.

Full local CI and the ready-plan check passed. The focused trace details e2e
ran against v0.154.0 with temporary fixture wiring. It verified 250 ms of service
own time and 150 ms and 100 ms for the root and child spans. Both builds
preserved the backend service fields in text and structured results.
