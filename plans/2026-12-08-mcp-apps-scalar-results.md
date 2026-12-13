# Plan: MCP Apps Scalar Results

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/17
PR: https://github.com/SigNoz/signoz-mcp-server/pull/498

## Context

`signoz_render_chart` (SigNoz/signoz-mcp-server#497) charts time series only and rejects a scalar
request with a coded error. A user who asks for "a bar chart of requests by service" or "the
error count as one number" therefore gets no view. Grafana, PostHog, and Coralogix pick the
visual from the result's shape; rejecting scalar results is the outlier.

A saved dashboard panel is the next piece of SigNoz/nerve-pod#17, and four of its panel kinds
(Number, Table, TopList, PieChart) return scalar results. This change is what they will draw
with.

The scalar envelope was read from a live SigNoz on 2026-12-08, through the deployed server:

- `data.type` is `scalar`. Each entry of `data.data.results` has `columns[]` (`name`,
  `queryName`, `aggregationIndex`, `columnType` of `group` or `aggregation`) and `data[]`, one
  array per row with one cell per column.
- A value column is named `__result_0`, `__result_1`, …, or `__result` for a formula. The result
  never repeats the expression.
- A query that matched nothing returns `columns: null` and `data: []`.
- With `formatOptions.formatTableResultForUI`, SigNoz merges every query into one entry with
  `queryName: ""`. Each column keeps its own `queryName`. A group that one query did not return
  holds the string `"n/a"`.
- Without it, each query is its own entry, in no fixed order.
- A scalar result carries no times. The query tools add a `window queried:` note with the
  window in Unix milliseconds; the builder tool does not.

## Approach

`signoz_render_chart` accepts `requestType: scalar` as well as `time_series`. It still fills
`time_series` when the caller leaves the type out, and still rejects every other value.

The view picks the form from the shape of each result entry, with no parameter for it:

- One row without groups and up to four values: headline numbers.
- Groups with exactly one value each, none negative: one bar per row, in the order SigNoz
  returned the rows.
- Anything else: a table.

Several entries (a formula and its inputs) are one section each, as a time series is one panel
each.

## Files to Modify

- `internal/handler/tools/charts.go` — accept `scalar`; check the result against its request type
- `internal/mcpapps/apps.go` — `chart-v2.html`
- `mcp-apps/src/chart/model.ts`, `main.ts`, `format.ts`, `styles.css` — scalar sections and forms
- `mcp-apps/src/chart/fixtures/` — two more captured results
- `internal/mcpapps/assets/chart.html` — rebuilt
- `internal/mcp-server/testdata/wire-catalog/` — the tool's text and `_meta`, the resource's URI,
  size, and digest
- `README.md`, `manifest.json`, `docs/architecture.md`, `mcp-apps/README.md`, `tests/README.md`
- Tests: `charts_test.go`, `model.test.ts`, `format.test.ts`, `tests/e2e/tests/test_render_chart.py`

## Key Decisions

### 2026-12-08 — the result's shape picks the form

- Decision: no chart-type parameter. One row is numbers, grouped rows with one value are bars,
  the rest is a table.
- Rationale: a parameter would let the model ask for a form the data cannot fill, and would need
  a rule for each mismatch. Grafana's render tool decides the same way, "never from a
  model-supplied argument".
- Alternatives rejected: a `chartType` parameter; a picker in the view (later, if asked for).

### 2026-12-08 — bars keep SigNoz's row order and one color

- Decision: the view does not sort rows. Every bar has the same color.
- Rationale: the query's `order` already ranks the rows, and the query tools default it to the
  value, descending. Re-sorting would override an order the caller chose. The bars compare one
  measure, and the row label names each, so a color per bar would encode nothing.

### 2026-12-08 — a negative value sends grouped rows to the table

- Decision: bars are drawn only when every value is zero or more.
- Rationale: the bars grow from one zero baseline at the left edge. A two-sided scale is a
  different chart, and a table shows signed values without one.

### 2026-12-08 — the window comes from the tool's note, then from the arguments

- Decision: the view reads `window queried: … (Unix ms A to B)` from the result's notes. Without
  it, it uses the builder request's `start` and `end`, or shows the caller's `timeRange` as "Last
  6h".
- Rationale: a number with no window is ambiguous, and a relative range read a day later is
  wrong. The note holds the window the tool resolved.
- Cost: the view depends on the note's text. The e2e test asserts the note's form. If the note
  changes, the view falls back to the arguments; it does not show a wrong window.

### 2026-12-08 — every change to the page ships under a new URI

- Decision: `ui://signoz/chart-v2.html`, and the rule in `internal/mcpapps/apps.go` and
  `mcp-apps/README.md` now says every page change raises the version.
- Rationale: the specification lets a host cache a view by its URI. The earlier rule raised the
  version only for a change the old page could not draw, which leaves a cached host with a page
  whose bug was already fixed. A cached `chart-v1.html` cannot draw a scalar result at all.

### 2026-12-08 — the request type stays `time_series` when omitted

- Decision: no change to the default, although `signoz_aggregate_logs` and
  `signoz_aggregate_traces` default to `scalar` on a direct call.
- Rationale: #497 documents this default, and "chart X" most often means over time.

## Reference Links

- [Chart plan](2026-12-06-mcp-apps-chart.md)
- [Grafana's form selection](https://github.com/grafana/mcp-grafana/blob/f811a5e4ede6a1cd80afe8a2753916205d3ce6b6/docs/mcp-apps.md)
- [MCP Apps specification 2026-01-26](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx)

## Verification

Run on 2026-12-08 over `1777bddb` (SigNoz/signoz-mcp-server#497).

**Checks.** `go test ./...` passes. Each `make ci` step passes when run alone: `check-fmt`, `lint`,
`check-build`, `test-race`, `check-guardrails`, `check-protocol`, `check-conformance`,
`check-apps`, `check-e2e-style`, `check-repo-docs`. `lint` needs the Go 1.26.11 toolchain that
`go.mod` names; under the machine's Go 1.27 it fails to type-check the standard library.
`check-deps` fails here as it does on `main`: `go mod verify` reports a modified `gopsutil`
directory in the local module cache. The branch does not touch `go.mod` or `go.sum`.

**Tests.**

- `mcp-apps`: 36 `node --test` cases. New: a single value as a headline number over the window
  the tool queried; grouped rows as bars in SigNoz's order; a scalar formula call as one section
  per query; a merged table with a column per aggregation and a gap for `"n/a"`; several ungrouped
  values; a negative value sending rows to the table; a SQL alias naming its column; the row cap;
  an empty result with and without its columns.
- `internal/handler/tools/charts_test.go`: a scalar call through each kind of query tool returns
  what the direct call returns and sends SigNoz the same request; a request for rows is rejected
  with `VALIDATION_FAILED` before SigNoz is called; a result whose type differs from its request
  type is returned unchanged with a WARN, in both directions.
- `tests/e2e/tests/test_render_chart.py`: 6 tests pass against an ephemeral SigNoz cast by
  Foundry v0.2.17. The first run failed one of them and corrected the plan's Context: a grouped
  traces query that matches nothing returns `data: []` with its `columns` still named, not
  `columns: null`. The view already drew that as "no data"; the test and a view test now cover
  both forms.

**In a host.** The reference host, ext-apps `basic-host` v2.1.0, driven by headless Chromium, with
the server over stateless HTTP against a fake SigNoz. Seen working: a headline number with the
exact value under it; bars with the hover tooltip and arrow-key reading; a two-query scalar call
as two bar sections with their data tables; a merged table with a duration column, in the dark
theme; a 356-pixel-wide frame with no horizontal overflow; a line chart as before; and a request
for rows shown as the validation error. The view raised no console error and no content security
policy violation.

No production host was exercised: not Claude, ChatGPT, VS Code, Cursor, or Goose.

**EVL-1.** Claude Code 2.1.337 headless, `claude-sonnet-5-5`, a fresh session per run with only
this server configured, three runs per prompt per build, builds alternated. Both builds talked to
one fake SigNoz. A pass is the first SigNoz call: the chart tool with the wanted request type and
grouping, accepted as written. For the negative prompt, a pass is an answer from a query tool
with no chart call. Base is `1777bddb`.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Use SigNoz to draw a bar chart of span counts per service for the last hour. | direct | 0/3 | 3/3 |
| I want to see at a glance which services produced the most spans over the past day. Show me a ranking I can look at, not a trend line. | indirect | 0/3 | 3/3 |
| Put the total number of spans from the last 6 hours on screen for me as one big number. | indirect | 0/3 | 3/3 |
| Which service had the most spans in the last hour? | negative | 3/3 | 3/3 |
| Use SigNoz to chart the p99 span latency by service over the last 6 hours. | unchanged path | 3/3 | 3/3 |
| I'd like a visual of how the volume of error logs has moved over the past day. | unchanged path | 3/3 | 3/3 |

Every session took two turns on both builds. On the base build the three scalar prompts went to
`signoz_aggregate_traces`, because its chart tool refuses a scalar request; the base cannot pass
them. Claude Code does not declare MCP Apps, so every head session that called the chart tool got
the no-chart note, and none of the 15 told the user a chart was displayed. 36 sessions cost
$3.37.

## Outcome

`signoz_render_chart` accepts `requestType: scalar`. The view draws a scalar result as headline
numbers, one bar per group, or a table, chosen from the result's shape, and ships as
`ui://signoz/chart-v2.html`.

- SigNoz/agent-skills needs no companion change: the tool accepts one more value, and no skill
  teaches it yet.
- No breaking change against a release. `chart-v1.html` and the scalar rejection exist only in
  SigNoz/signoz-mcp-server#497, which this branch is stacked on.

Deferred, with no issue filed yet:

- A picker in the view to switch between bars and the table.
- Sorting a table by a column.

### Review fixes

The revised draft uses `chart-v2.1.html`. Scalar labels use the same query names and
normalized expressions as time series. The full readout preserves small nonzero values.
In Chromium, moving down the service ranking updated the live region with the service
name and full count. The chart parameter now specifies the required metric reducer.
The original prompt evaluation covered traces. I used the captured missing-reducer
failure and the metric tool contract for this correction and skipped a fresh model run.
