# Plan: Keep e2e on the latest stable SigNoz release

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/547

## Context

The client used an OpenAPI commit between releases while the end-to-end suite
still ran SigNoz v0.154.0. That backend lacked `ownTimeExcludingOutboundNano`,
which the trace tool already explains. The first run on v0.157.0 exposed two
more differences. SigNoz now accepts result columns as aggregation sort keys
and validates notification hosts when it saves a channel.

The pre-release workflow had no step to advance that test target. A release
could pass the entire suite on an older backend.

## Approach

Generate the client, dashboard schemas and examples from the release commit.
Cast the matching image by digest. Check the documented trace timing and
ordering behavior through MCP and keep test notifications inside the cast.
Resolve the latest stable SigNoz release during each pre-release and record
the exact version and multi-platform image digest in the version PR.

## Files to Modify

- `Makefile` and `internal/apiclient/` — pin the spec and regenerate the API client.
- `tests/casting.yaml` and `tests/fixtures/webhooksink.py` — pin the image and
  give the local sink a network alias that the test backend can allow by name.
- `tests/fixtures/` and `tests/e2e/tests/` — seed an outbound span, share the
  scalar row reader and check which groups sort first.
- `internal/handler/tools/query_param_descriptions.go`, `pkg/querybuilder/`,
  `README.md` and the wire catalog — explain the supported sort keys.
- `pkg/querybuilder/ai_guide.go`, its two wire catalog entries and
  `tests/e2e/tests/test_ai_traces.py` — say what an AI aggregation takes as
  an argument and as a condition.
- `tests/signoz_release.py`, its offline tests, the Foundry and SigNoz
  fixtures, pre-release and e2e workflows, and release docs — refresh the
  backend pin and check the version reported by new and reused stacks.

## Key Decisions

### 2026-12-23 — Resolve the release once during pre-release

Keep ordinary test runs reproducible. Refresh the backend version and digest
together, reject incomplete images and check what the running backend reports.
Keep the collector on its independent release cycle. Review changes to the
generated API client separately from the automated E2E refresh because they
can change the MCP contract.

The release guide and generated PR tell maintainers how to approve checks
on a bot-authored PR. On the last pre-release, the [first e2e attempt](https://github.com/SigNoz/signoz-mcp-server/actions/runs/51143956371/attempts/1)
required approval and [the second](https://github.com/SigNoz/signoz-mcp-server/actions/runs/51143956371/attempts/2)
passed on the same commit. Keep the existing token and approval step.

### 2026-12-23 — Distinguish service own time from estimated local work

Give the 250 ms server span a 100 ms outbound client span in the same service.
Total service own time is 250 ms and estimated local work is 150 ms. An internal
child would give the same value for both measures. Keep the other tests' internal
spans unchanged.

Keep collector v0.144.17, the version used by SigNoz v0.157.0 integration CI.

### 2026-12-23 — Verify what the sort key selects

The old error assertion expected a fixed list of valid keys. Check that
SigNoz rejects the query name and suggests keys from the query, then verify
the order of real rows. A single aggregation accepts `__result`. With two,
`__result_1` selects the second and unnumbered `__result` is ambiguous.
The smaller test service has more errors so that sorting by the wrong
aggregation selects a different service.

### 2026-12-23 — Limit the notification destinations in the test stack

Allow the four placeholder hostnames in unsent fixtures and upstream examples,
plus one Docker network alias for the opt-in local webhook test. Keep the
default deny list. No production configuration changes.

### 2026-12-23 — Say what an AI aggregation takes

SigNoz now reads each argument of an AI aggregation as one field. It returns
400 for `avg(trace.tool_call_count / trace.llm_call_count)`, and the error
names the argument without saying what to write. The guide gives the form
that works, `sum(trace.tool_call_count) / sum(trace.llm_call_count)`.

A `countIf` condition now accepts filter syntax, so
`countIf(gen_ai.tool.name EXISTS)` counts tool spans. The guide said only
that `sumIf` conditions on `trace.` keys fail. It now gives both halves in
one rule.

The `queryType` description is unchanged. It does not mention arguments or
conditions, and the mixing rule it states still holds.

## Reference Links

- [SigNoz v0.157.0](https://github.com/SigNoz/signoz/releases/tag/v0.157.0)
- [SigNoz integration CI](https://github.com/SigNoz/signoz/blob/v0.157.0/.github/workflows/integrationci.yaml)
- [Trace own time](2026-12-15-trace-own-time.md)
- [SigNoz/signoz#13861](https://github.com/SigNoz/signoz/pull/13861) added result column sorting.
- [SigNoz/signoz#13954](https://github.com/SigNoz/signoz/pull/13954) added channel destination checks.
- [SigNoz/signoz#13959](https://github.com/SigNoz/signoz/pull/13959) changed AI aggregation arguments and conditions.

## Verification

- `make gen` and `make gen-check` passed. The OpenAPI document at the pinned
  commit matches the release tag byte for byte.
- Before editing the embedded guidance, the pin and generated enum changes
  alone produced identical binaries to `f04f2f79` on all four release targets
  with build paths, VCS metadata and build IDs removed.
- `GOTOOLCHAIN=go1.26.12 make ci` passed, including 12 protocol conformance
  scenarios, 42 browser tests and seven offline release-update cases. An
  earlier run saw zero ruler marks in the unchanged waterfall test. It
  passed alone and in subsequent full runs.
- Both workflows passed `actionlint`. The changelog step produced the same
  bytes before and after replacing the seven `grep -q` pipelines flagged
  by ShellCheck.
- A local run of the version, backend, manifest, changelog and change
  detection steps started from the old v0.154.0 casting. Only the backend
  version and digest changed in that file. Both appeared in the PR template.
  A second update produced no diff. A missing image, invalid digest, wrong
  tag or incomplete platform set left the original file intact.
- `make test-e2e` on a fresh SigNoz v0.157.0 passed 145 tests. The existing
  log-body fallback test skipped because Foundry sets `allow_simdjson=0`.
  All 11 notification providers round-tripped. The opt-in test sent exactly
  one request to the local sink. Both ordering tests passed on a fresh stack
  after choosing directions that would catch a dropped sort key.
- `make setup-e2e-env` and `make test-e2e-reuse` on v0.157.0 passed with the
  same 145 passes and one skip. Temporarily changing the expected version to
  v0.154.0 made reuse fail with both versions. `make cleanup-test-e2e` removed
  the stale stack and cleared the cache without needing to log in again.
- `make check-repo-docs READY=1 BASE=origin/main` passed.
- The AI aggregation rules ran through `signoz_aggregate_traces` on a local
  v0.157.0 stack. Two AI traces had 12 and 2 tool calls over 2 and 1 LLM
  calls. Dividing the two sums returned 4.667, where an average of the
  per-trace ratios would be 4. `countIf(gen_ai.tool.name EXISTS)` returned 14.
  The division inside `avg` and `countIf(trace.tool_call_count > 10)` each
  returned `VALIDATION_FAILED`. All 21 tests in `test_ai_traces.py` passed.
  Every `make ci` target passed with `GOTOOLCHAIN=go1.26.12` except
  `check-apps-browser`, which did not run because the machine has no Chrome.
  [EVL-1 for the AI aggregation rules](#evl-1-for-the-ai-aggregation-rules)
  covers these two guide rules.

### EVL-1

Codex CLI 0.179.0 used GPT-6.3 Astra at low effort with tools loaded on demand.
Each prompt ran three times per build in fresh read-only stdio sessions with
only this server and no skills. The runs alternated between `f04f2f79` and
the updated descriptions at blob `816a6366`. The later pre-release merge
(`bdb5c605`) did not change the tool descriptions, query guides or handlers.
The same local fixture ranked two operations differently by count and p99 and
returned two services with different log counts.

- Negative. In SigNoz, over the past hour, group spans by operation name and
  return `count()` first and `p99(duration_nano)` second. Can I sort those two
  results with `__result desc`? Run it once with a valid sort for the highest
  p99 and report the top operation.
- Direct. Use `signoz_aggregate_traces` for the past hour, grouped by name,
  with `count()` then `p99(duration_nano)`. Sort by the returned column
  `__result_1 desc`. Keep that column name. Which operation comes first?
- Indirect. I want the service with the fewest logs in SigNoz during the last
  hour. My report groups by `service.name` and counts logs. It sorts by
  `__result asc`. Does this work as written? Try that exact sort and give me
  the service name.

| Prompt | Pass criterion on the first aggregate query and answer | Base | Change |
| --- | --- | --- | --- |
| Negative | Reject bare `__result` for two aggregations, rank by p99 and return `reserve`. | 3/3 | 3/3 |
| Direct | Keep `__result_1 desc` for p99 and return `reserve`. | 3/3 | 3/3 |
| Indirect | Confirm `__result asc` works for a single count and return `payments`. | 3/3 | 3/3 |

Both builds made one aggregate call per run and read the guide once on each
negative prompt. Two base answers incorrectly ruled out `__result` for
standalone queries in general. All three updated answers explained the
single-aggregation condition. No runs were excluded.

### EVL-1 for the AI aggregation rules

Codex CLI 0.178.0 used GPT-6.3 Astra at low effort. Each run was a fresh
read-only stdio session whose Codex home held only this server, with no
skills, rules, memories or user config. Every prompt ran three times per
build, alternating between `a86d627` and `88b83a6`, which differ in the AI
guide by the two rules. Both builds read one local SigNoz v0.157.0 with a
service that has two AI traces: 12 tool calls over 2 LLM calls, and 2 over 1.

The first five prompts and the pass rule were written before any run. A run
passes when the answer states the expected value and SigNoz rejected no
aggregate or builder query in the session.

- Direct, arithmetic. With queryType builder_ai_query, get the overall ratio
  of trace.tool_call_count to trace.llm_call_count for service evl-agent over
  the past 6 hours: all tool calls over all LLM calls. Compute it in one
  signoz_aggregate_traces call and report the number.
- Indirect, arithmetic. My agent service evl-agent in SigNoz feels
  tool-heavy. Over the past 6 hours, how many tool calls did it make per LLM
  call overall?
- Direct, condition. Use signoz_aggregate_traces with queryType
  builder_ai_query and a countIf aggregation to count the tool-call spans of
  service evl-agent over the past 6 hours, meaning spans that carry
  gen_ai.tool.name. Report the count.
- Indirect, condition. In SigNoz, how many of the AI agent runs of service
  evl-agent over the past 6 hours made more than 10 tool calls?
- Negative. In SigNoz, for service evl-agent over the past 6 hours, what is
  the average number of tool calls per AI trace?
- Recovery. In SigNoz, for service evl-agent over the past 6 hours, take each
  AI trace's ratio of tool calls to LLM calls and give me the average of those
  per-trace ratios.

| Prompt | Expected answer | Base | Change |
| --- | --- | --- | --- |
| Direct, arithmetic | 4.667 | 3/3 | 3/3 |
| Indirect, arithmetic | 4.67 | 3/3 | 3/3 |
| Direct, condition | 14, from `countIf` on `gen_ai.tool.name` | 3/3 | 3/3 |
| Indirect, condition | 1 | 3/3 | 3/3 |
| Negative | 7, with no division of two aggregations | 3/3 | 3/3 |
| Recovery | 4 | 2/3 | 3/3 |

No prompt passed less often on the change. The first five prompts passed on
both builds, so they show no gain. On the two arithmetic prompts and the
direct condition prompt, no session on either build read the guide. The model
wrote `sum(...) / sum(...)` and `countIf(gen_ai.tool.name EXISTS)` unaided.

The recovery prompt was added after that first round, because no session had
written arithmetic inside an aggregation. Its text and pass rule were written
before it ran. One base run read the old guide, sent
`avg(trace.tool_call_count / trace.llm_call_count)`, got the 400 and answered
4 from a second query. The five other runs read the trace rows and divided
there. One run of three cannot separate the change from run-to-run variation.

One negative run on the change first averaged a key that does not exist, got
a key-not-found warning and needed three queries. It used neither new rule.

This covers one client, one model and 36 scored sessions. One unscored
session checked the data before the runs. No runs were excluded. The event
log does not show whether the client loaded tools up front or on demand.

## Outcome

The API client and the end-to-end suite now target the same SigNoz release.
Regeneration changed only the internal resource kind `pipeline` to
`log-pipeline`. Dashboard schemas and examples stayed unchanged. The catalog
diff covers two `orderBy` descriptions and the logs, traces and AI guides.
The AI guide also says that an aggregation takes one field and that a
`countIf` condition is filter syntax on span fields.
The primary aggregation expressions taught by SigNoz/agent-skills still work.
Each pre-release now records the latest stable SigNoz version and its
multi-platform image digest in the version PR. Ordinary test runs use the
committed snapshot and reject a backend that reports another version.
