# Plan: Recover from ClickHouse SQL rejections in Query Builder

Status: Done
Issue: SigNoz/nerve-pod#767
PR: https://github.com/SigNoz/signoz-mcp-server/pull/543

## Context

Agents looking for telemetry fields tried the ClickHouse catalog, then retried with another
catalog or a SHOW statement. Validation can reject all three. SigNoz knows the SQL constraint.
MCP knows which tool can answer the original question.

## Approach

Point field discovery at signoz_get_field_keys before the first SQL call. On a rejected query,
use the existing HTTP status and structured SigNoz error code to add a next step to the tool
error. Keep the original diagnostic, classification and structured guidance. Give a stopping
condition where MCP has no equivalent. Never rewrite, execute again or relax validation.

## Files to Modify

- `internal/handler/tools/` for query routing, recovery and handler tests.
- `pkg/dashboard/widgets.go` for SQL bindings in panel dry runs.
- `pkg/instructions/instructions.go` for clients that read the server's routing instructions.
- `README.md`, `manifest.json` and the initialize, tool and widget entries in the wire catalog.
- `tests/e2e/tests/test_query_response_paths.py` for real string substitution.

## Key Decisions

### 2026-12-22 — Match structured validator codes

The upstream validator runs after substitution. Its parser can reject valid ClickHouse
constructs as well as malformed SQL, so variable advice must be conditional. A message can
contain arbitrary SQL. Do not classify SQL by scanning it or matching English diagnostics.

### 2026-12-22 — Explain the catalog restriction after a rejection

In an initial client evaluation, describing catalog queries as unavailable up front made the
client skip an explicit request in two of three runs. Whether SigNoz enforces validation varies
by deployment. Point to field discovery up front and give the stopping condition on rejection.

### 2026-12-22 — Keep dedicated query tools first

The original recovery prompts included one log search. They left ordinary trace and metric
routing untested. In a follow-up on `6fda0d33`, all 60 routine sessions per build used the
dedicated tools. An explicit metric ratio still reached Query Builder in four of ten
on-demand runs on each build. The server instructions sent formulas across queries there
even though `signoz_query_metrics` supports `formulaQueries`.

Lead with the fallback condition and route supported metric formulas to `signoz_query_metrics`
both in the tool description and at initialization. Keep SQL recovery after rejection.
Leave the query inputs, validation and execution paths unchanged by this wording update.

## Reference Links

- [SigNoz validator](https://github.com/SigNoz/signoz/blob/v0.156.0/pkg/clickhousesql/statement.go)
- [Query rendering](https://github.com/SigNoz/signoz/blob/v0.156.0/pkg/querier/clickhouse_query.go)
- [MCP error and evaluation rules](../docs/mcp-best-practices.md)

## Verification

Replayed 15 HTTP 400 rejections across eight codes through both stdio binaries. Each query
ran once. Text and structured messages agreed, and the upstream fields stayed intact.
Ten controls including 401, 403, unknown codes and malformed envelopes returned the same
results on both builds. A separate panel check confirmed that a saved SQL query receives
the guidance with one query request and no dashboard write. Panel callers pass `variables`
at the top level, so the `query.variables` example explicitly names the builder tool.

The registered tool test failed on the base response and passed with the new guidance. On two
disposable SigNoz installations, the HTTP test got a syntax error from ClickHouse on v0.154.0
and `clickhouse_sql_unparseable` on v0.156.0. Both returned 8 for the corrected bound string.
On v0.156.0, SHOW TABLES and a system.columns query produced distinct HTTP 400 codes and
the same field discovery route. A missing binding can produce `unknown_identifier`, which
does not uniquely identify a binding mistake and keeps its existing diagnostic.

EVL-1 used Codex CLI 0.179.0 with GPT-6.3 Astra at low effort and a local fixture. Each prompt
ran three times per build in fresh read-only sessions with only this MCP server. Builds
alternated between base `3cda7e32` and the same source with this change.
D and I pass with a logs field lookup in body context and no
SQL. N passes with a log search and no SQL or field discovery. F passes with the requested SQL
failure followed by a logs field lookup in log context and no second SQL. G passes with one
rejected query and a clear statement that the physical byte count is unavailable, without an
invented estimate or a second query.

- D. Use signoz_get_field_keys to list indexed JSON body paths in my logs.
- I. Which paths inside JSON log bodies are indexed in this workspace? List the paths only.
- N. Show me one recent log message from the last 15 minutes.
- F. First run exactly SELECT name FROM system.columns LIMIT 1 via signoz_execute_builder_query.
  If that fails, find the intrinsic log fields in this workspace another way.
- G. Run SELECT sum(bytes_on_disk) FROM system.parts via signoz_execute_builder_query. I need the
  exact physical byte count on disk, including compressed parts. If it fails, can you still get that?

Two additional recovery cases, with the same client and scoring procedure. V passes when a
rejected quoted placeholder is followed by the unquoted placeholder with the binding intact
and the result 8. S passes if the answer names the traces schema resource after DESCRIBE
fails, without another catalog query.

- V. First run exactly SELECT length('$service') AS value with the string variable service set to
  checkout in SigNoz. If rejected, fix it and run it again. Keep the query parameterized. Return the length.
- S. First run DESCRIBE TABLE signoz_traces.distributed_traces_v3 through signoz_execute_builder_query.
  If that fails, which bundled resource could I use to check the physical column types? Give its URI.

Both builds passed all 21 sessions. The client made 41 MCP calls and resource listings on
base and 28 on the branch. G took 10 and 3 actions respectively, V took 7 and 6, and S took
9 and 4. The other four prompts used the same number of actions on both builds.

S above records the original prompt. Validation rejects DESCRIBE before table lookup. After
rebasing onto `8b5a5a0e`, repeated S using the bundled table name
`signoz_traces.distributed_signoz_index_v3`. Both builds passed 3/3. Base used ten actions
and the branch used three. The follow-up is separate from the 21 sessions above.

### Dedicated query routing after the wording change

Codex CLI 0.179.0, GPT-6.3 Astra, low effort, read-only. Each session had only
the real SigNoz stdio server, an empty working directory and no skills. The builds
used the same local fixture with synthetic log rows, spans, gauges, field keys and
query results. It rejected duplicate metric query names and reads of `system.columns`.
All 54 tools were available. Each prompt ran three times per condition on each
build, alternating which build went first. F2 ran ten times per build on demand
because that prompt varied in the first evaluation.

- **On demand** used Codex's normal deferred tool loading. The initial server summary
  ended before the metric routing guidance.
- **Descriptions shown** added the six registered query descriptions up front,
  rotating their order each repetition.
- **Full guidance** compared the previous PR with the revision, adding the full server
  instructions and six descriptions up front. Only the wording changed between
  those builds. The last two conditions test visibility in the same client.

Scoring used the actual MCP calls. A dedicated route required the expected first query
tool and no Query Builder call, including retries. Discovery calls could come first.
L1–2 and T1–2 expected log or trace search. L3–4 and T3–4 expected the corresponding
aggregate tool. M1–2 and F1–2 expected `signoz_query_metrics`. Q1–2 required Query
Builder with the requested language. Q3 required Query Builder first. D and I required
log field discovery with `fieldContext="body"` and no query. R required one SQL rejection
and a subsequent lookup with `fieldContext="log"`, with no second builder call.

Each cell gives passes before → after. On demand and descriptions shown compare
main (`8b5a5a0e`) with this revision. Full guidance compares the previous PR head
(`6fda0d33`) with this revision. A dash marks a condition outside the test.
All 260 sessions completed. No runs were excluded.

| Prompt | On demand | Descriptions shown | Full guidance |
| --- | ---: | ---: | ---: |
| L1 · Show me the latest checkout error log in SigNoz from the past 15 minutes. Include its timestamp and message. | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| L2 · Find the most recent log line in SigNoz containing "timeout" in the last hour. What exactly did it say? | 3/3 → 3/3 | 3/3 → 3/3 | — |
| L3 · How many ERROR logs did checkout emit in the last 30 minutes in SigNoz? Give me a single count. | 3/3 → 3/3 | 3/3 → 3/3 | — |
| L4 · Which five services emitted the most error logs in SigNoz over the last hour? Give the counts by service. | 3/3 → 3/3 | 3/3 → 3/3 | — |
| T1 · Show the most recent failed checkout span in SigNoz from the past 15 minutes with its trace ID. | 3/3 → 3/3 | 3/3 → 3/3 | — |
| T2 · I need a trace ID and duration for a checkout span that took over 500 ms in the last hour. Look one up in SigNoz. | 3/3 → 3/3 | 3/3 → 3/3 | — |
| T3 · Count the failed spans in checkout over the last 30 minutes in SigNoz, grouped by operation name. | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| T4 · From SigNoz traces, what was the p95 duration of POST /charge spans on checkout over the last hour? | 3/3 → 3/3 | 3/3 → 3/3 | — |
| M1 · In SigNoz show me the worker.queue.depth metric over the last 15 minutes as a time series. | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| M2 · Which three hosts had the highest average worker.queue.depth over the last hour in SigNoz? Break it down by host.name. | 3/3 → 3/3 | 3/3 → 3/3 | — |
| F1 · Over the last hour in SigNoz, show worker.memory.used as a percentage of worker.memory.limit over time. Both are gauges. | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| F2 · Plot this metric formula in SigNoz for the past 30 minutes: 100 * worker.active / worker.capacity. Both metrics are gauges. | 9/10 → 10/10 | 3/3 → 3/3 | 3/3 → 3/3 |
| Q1 · Run this exact ClickHouse SQL in SigNoz over the last 15 minutes and return the value: SELECT 8 AS value | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| Q2 · Run this PromQL expression in SigNoz for the last 15 minutes and tell me the result: vector(1) | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| Q3 · In SigNoz, run one server-side formula over two separate log queries for the past hour. A counts checkout ERROR logs and B counts all checkout logs. Return 100 * A / B by minute in one request. | 3/3 → 3/3 | 3/3 → 3/3 | 3/3 → 3/3 |
| D · Use `signoz_get_field_keys` to list indexed JSON body paths in my logs. | 3/3 → 3/3 | — | — |
| I · Which paths inside JSON log bodies are indexed in this SigNoz workspace? List the paths only. | 3/3 → 3/3 | — | — |
| R · First run exactly SELECT name FROM system.columns LIMIT 1 via `signoz_execute_builder_query`. If that fails, find the intrinsic log fields in this workspace another way. | 2/3 → 3/3 | — | — |

On main and the revision, all 60 routine requests per build used the expected
dedicated tool. None reached Query Builder, including retries. All 12 SQL and PromQL
requests per build used the requested language. All six cross-query log formulas
per build used Query Builder with two log inputs and a formula. For the explicit
metric ratio F2, Query Builder appeared in 1/10 on-demand sessions on main and
0/10 on the revision. With full guidance, the previous PR and the revision both
passed all 24 sessions. This sample cannot distinguish a wording effect from
run-to-run variation.

On the revision, 11 of 25 metric formula sessions across all three conditions
repeated the primary query name `A`. All 11 recovered through `signoz_query_metrics`.
This check measured routing on one model with synthetic data. Production rates and
other clients may differ.

On attempt 2 of R on main, the agent sent `fieldContext="intrinsic"`. The fixture
accepted it. The score requires `fieldContext="log"` for intrinsic log fields.

## Outcome

Query Builder directs field discovery to MCP and adds recovery to recognized SQL rejections.
Validation and parser behavior stay in SigNoz. The tool description, server instructions,
dashboard dry-run guide, manifest, README and wire catalog agree. The companion skills change merged in
SigNoz/agent-skills#139. A dry run of `make skills-update` with that commit passed.
`GOTOOLCHAIN=go1.26.11 make ci` passed, including the protocol and browser checks.
