# Plan: MCP Apps Saved Panel

Status: Done
Issue: https://github.com/SigNoz/nerve-pod/issues/17
PR: https://github.com/SigNoz/signoz-mcp-server/pull/499

## Context

SigNoz/nerve-pod#17 asks for dashboards in the conversation. The scope agreed for now is one
saved panel: the model names a dashboard and a panel, and the server runs the panel as the SigNoz
UI would. Whole dashboards are out. Among the servers compared, Datadog's `get_widget` is the
closest shipped feature; none of them draws a saved dashboard as one live view.

Without this tool a model rebuilds a panel by hand: it reads the dashboard with
`signoz_get_dashboard`, copies the query into `signoz_render_chart` or a query tool, and has to
work out the request type, the envelope, and the variables itself. In the evaluation below, the
base build did this in 9 of 9 sessions.

What the SigNoz UI does for a panel was read from the SigNoz source at the pinned release
(`9d5c5871`, v0.151.0) and checked against a live SigNoz on 2026-12-08:

- The panel's kind decides the request: `time_series` for time series, area chart, bar chart, and
  histogram panels; `scalar` for number, pie chart, top list, and table panels, with
  `formatOptions.formatTableResultForUI` for a table; `heatmap` and `raw` for the heatmap and list
  panels. `formatOptions.fillGaps` follows `visualization.fillSpans`.
- A panel holds one saved query. A `signoz/CompositeQuery` already holds `query_range` envelopes;
  any other kind is one spec to wrap in its envelope.
- A bar chart's builder queries with no step get one sized to about 80 bars. A top list with one
  builder query and no limit gets 10.
- SigNoz substitutes variables itself, from the request's `variables` field. A dynamic variable
  set to `__all__` drops the filter condition that names it.
- SigNoz answers a filter whose variable the request does not carry with no rows and no error.
- No endpoint runs a panel of an ordinary dashboard. The public-dashboard one is enterprise only
  and applies no variables.
- The UI at the pinned release does not apply a dashboard's saved `spec.duration`. It does from
  v0.152.0, when neither the URL nor the viewer's last pick sets a range.

In 15 dashboards of that instance (307 panels): 240 time series, 27 table, 23 number, 6 bar chart
(all stacked), 3 pie chart, 7 text, 1 list. Of the variables their panels use, all but one resolve
from a saved default or "every value".

## Approach

One tool, `signoz_render_panel`, with `dashboardId`, `panel` (an id or an exact title),
`variables`, and the query tools' `timeRange`, `start`, and `end`. It reads the dashboard, builds
the request, and runs it through the handler of `signoz_execute_builder_query`. The result wraps
SigNoz's response with the panel, its saved display options, and the request that ran. The
existing chart view draws it.

The view gains what a saved panel needs: every query of a panel on one chart, bars and areas,
stacking, and the units panels save.

## Files to Modify

- `internal/handler/tools/panels.go`, `register.go` — the tool
- `internal/handler/tools/charts.go` — the view's description names both tools
- `internal/mcpapps/apps.go` — `chart-v3.html`
- `mcp-apps/src/chart/model.ts`, `main.ts`, `format.ts`, `styles.css` — the saved-panel mode
- `mcp-apps/src/chart/fixtures/` — seven tool results for the test dashboard
- `internal/mcpapps/assets/chart.html` — rebuilt
- `internal/mcp-server/testdata/wire-catalog/` — the new tool, and the view's URI, text, size, and
  digest
- `README.md`, `manifest.json`, `docs/architecture.md`, `mcp-apps/README.md`, `tests/README.md`
- Tests: `panels_test.go`, `testdata/render_panel_dashboard.json`, `model.test.ts`,
  `format.test.ts`, `tests/e2e/tests/test_render_panel.py`

## Key Decisions

### 2026-12-08 — a tool of its own

- Decision: `signoz_render_panel`, not a mode of `signoz_render_chart`.
- Rationale: the inputs differ in kind. One takes a query the model wrote; the other takes the
  name of something saved and must not let the model rewrite it. The request type, the envelope,
  and the variables are the server's to work out (SUR-4).

### 2026-12-08 — `panel` is an id or an exact title

- Decision: an id matches first, then a title, compared without case. A title that several panels
  share is rejected with their ids. No partial match.
- Rationale: users name a panel by its title, and its id is a key they never see. With a title,
  the model can skip `signoz_get_dashboard`, whose result is often large. A partial match could
  draw the wrong panel without saying so.

### 2026-12-08 — the request is built here, from the UI's rules

- Decision: `panelDrawings` records, per panel kind, the request the UI sends.
- Rationale: SigNoz has no endpoint for it. The stored `queries[0].kind` agrees with the panel
  kind in all 300 data panels seen, but the UI reads the panel kind, so the tool does too.
- Cost: a new panel kind, or a changed rule, needs a change here. The e2e test checks each rule
  against the pinned release.

### 2026-12-08 — the query runs through the builder tool's handler

- Decision: the request goes to `handleExecuteBuilderQuery`, not straight to the client.
- Rationale: one path for result bounds, measurement notes, SigNoz warnings, and error texts.
- Cost: a builder query that saves no `limit` or `order` gets the server's defaults, which the UI
  does not add. A table with more than 100 groups shows 100. A note reports each default.

### 2026-12-08 — a variable takes the caller's value, then the selection the dashboard opens with

- Decision: the saved default; without one, every value when the variable allows it (`__all__`
  for a dynamic variable, the whole list for a custom one). Text variables use their value.
- Rationale: this is what a user sees on opening the dashboard.
- Not done: when a variable has no default and does not allow every value, the UI picks its first
  option. That depends on a values query and the variable's sort. The tool rejects the call and
  names the variable, with how to find values. It does the same for a query variable whose
  selection is every value, because that needs the variable's saved SQL run.
- Rationale: a first option chosen differently from the UI's would draw another service's data
  under the panel's title.
- Known limit, shared with the UI: SigNoz drops a condition for `__all__` only when the filter
  compares with `IN`. A filter written `key = $name` matches nothing when the variable is on
  every value, here and in the UI, and the tool adds no note for it.

### 2026-12-08 — a reference nothing resolves is never silent

- Decision: a variable the panel's query uses and nothing resolves is a validation error. A filter
  that names a variable the dashboard does not declare adds a note to the result and logs a WARN
  with a fixed marker.
- Rationale: SigNoz returns no rows for both, with no error. "No data" would read as an answer.
  Three number panels of the live sample have exactly this: a filter on a variable their dashboard
  no longer declares.

### 2026-12-08 — the window: the call's, then the panel's own, then the dashboard's, then 1h

- Decision: a range in the call replaces a panel's own saved range, and a note says so. Used
  without a range in the call, the panel's own range is also noted.
- Rationale: in the UI a panel's own range ignores the dashboard's picker. A user who asks for
  "the last 6 hours" means it, so the call wins, and the note keeps the difference visible.
- The dashboard's saved range is used although the UI at the pinned release ignores it. It is
  the range the dashboard's author chose, and the UI applies it from v0.152.0. All 15 live
  dashboards save none.
- The default is `1h`, the query tools' default, not the UI's 30 minutes.

### 2026-12-08 — the result wraps SigNoz's response

- Decision: `{dashboard, panel, query, result, notes}` as structured content. `result` is SigNoz's
  response unchanged. `query` is the request as it ran, with the defaults the handler filled.
- Rationale: the view needs the panel's title, kind, options, and legends, and none are in the
  envelope. The model needs the request to explain the numbers and to run it again. Structured
  content carries the notes to hosts that drop text blocks.

### 2026-12-08 — seven panel kinds are drawn

- Decision: time series, area chart, bar chart, number, table, top list, pie chart. The others
  are rejected with a coded error.
- Rationale: histogram, heatmap, scatter plot, and geo map panels each need a mark the view does
  not have. A list panel returns rows, and a text panel runs nothing.

### 2026-12-08 — the queries of a time series panel share one chart

- Decision: all series of all queries go on one pair of axes, each named by its saved legend, or
  else by its expression and group.
- Rationale: SigNoz draws a panel this way, and a panel has one unit. `signoz_render_chart` keeps
  one chart per query, because its queries can differ in unit.

### 2026-12-08 — an unstacked bar chart with several series is drawn as lines

- Decision: bars for one series or a stacked panel. Lines, with a remark under the chart, for an
  unstacked panel with several series.
- Rationale: the UI draws those bars on top of each other, which hides the smaller ones. Side by
  side, 80 buckets of six bars are a few pixels each.

### 2026-12-08 — a pie chart panel is drawn as bars

- Decision: one bar per row, like a top list.
- Rationale: bars on one baseline compare parts more exactly than slices, and hold more than six.
  This departs from the panel's look. The values and their order are the panel's.

### 2026-12-08 — units the view knows, and the rest as written

- Decision: time (`ns` to `d`), data size and data rate in bytes (SI and IEC), `percent`,
  `percentunit`, and the rate labels. Any other unit is written after the number as saved.
- Rationale: each was read from the UI's `UniversalUnitToGrafanaUnit` table at the pinned release
  and from the Grafana value formats it maps to. A panel saves either SigNoz's id (`By`, `us`,
  `{req}/s`) or Grafana's (`decbytes`, `µs`, `reqps`), and both are read. `By` is decimal and
  `bytes` is binary. An unknown unit that only follows the number cannot produce a wrong one.
  These cover every unit in the live sample but one, `{pod}`, which is written as saved.

### 2026-12-08 — not drawn: thresholds, custom colors, axis bounds, log scale

- Rationale: none changes a value. Each is in `panel.options` for the model to read.

## Reference Links

- [Chart plan](2026-12-06-mcp-apps-chart.md), [scalar results plan](2026-12-08-mcp-apps-scalar-results.md)
- [The UI's request builder](https://github.com/SigNoz/signoz/blob/9d5c5871cb56d139a0c4006a30e0d026f706ab07/frontend/src/pages/DashboardPage/DashboardContainer/queryV5/buildQueryRangeRequest.ts)
- [The server's panel query for public dashboards](https://github.com/SigNoz/signoz/blob/9d5c5871cb56d139a0c4006a30e0d026f706ab07/pkg/types/dashboardtypes/perses_public_dashboard.go)

## Verification

Run on 2026-12-08 over the scalar results branch.

**Checks.** `go test ./...` passes. Each `make ci` step passes when run alone: `check-fmt`, `lint`
(Go 1.26.11), `check-build`, `test-race`, `check-guardrails`, `check-protocol`,
`check-conformance`, `check-apps`, `check-e2e-style`, `check-repo-docs`. `check-deps` fails here
as it does on `main`, on a modified directory in the local module cache.

**Tests.**

- `internal/handler/tools/panels_test.go`, through the registered tool against an HTTP SigNoz
  that serves `testdata/render_panel_dashboard.json`: the request each of eight panels sends
  (request type, format options, envelopes, the bar chart step, the top list limit, the saved
  filter unchanged); the result's panel, request, SigNoz response, and notes in both text and
  structured content; five ways a variable resolves; the four window cases; ten rejections with
  `VALIDATION_FAILED` and no query sent; SigNoz's 404 and 400 with their codes; the note and WARN
  for an undeclared variable; the no-chart note; the bar step at six window lengths. Each of five
  changes to the tool (dropping "every value", the table merge, the step rule, the unresolved
  variable rejection, the call's range winning) fails a test. The test dashboard validates
  against `schemas/dashboard_create.json`.
- `mcp-apps`: 53 `node --test` cases. New: a saved panel's title, dashboard, unit, and decimal
  places; three queries on one chart named by their legends; stacked bars; area stacking; the
  line fallback for unstacked bars; a stack with a negative value; number, top list, and table
  panels; a host that passes only structured content; time, data, percent, and label units; a
  panel's decimal places.
- `tests/e2e/tests/test_render_panel.py`: 2 tests pass against an ephemeral SigNoz cast by Foundry
  v0.2.17. The whole e2e suite also passes on this branch: 132 passed, 1 skipped. Two services
  are seeded with 3
  and 5 spans. A saved default returns 3; the caller's value returns 5; "every value" of a dynamic
  variable returns both services, and one or two named values return those; a variable nothing
  resolves is rejected; the merged table has one column per query and the seeded counts; the bars
  sum to the seeded counts at a 60 s step; the top list is ranked with a limit of 10.

**Real dashboards.** The tool ran over all 307 panels of 15 dashboards read from a live SigNoz,
against a fake SigNoz that records requests. 297 built and sent a request. 8 were rejected as
list or text panels. 2 were rejected for a query variable whose selection is every value. For the
five panels that the live read had also run by hand, the tool's request equals the one live
SigNoz accepted, apart from the window, the `formatOptions` the UI always sends, and the bar
chart step. The 17 panels saved as ClickHouse SQL were not run against the live instance.

**In a host.** The reference host, ext-apps `basic-host` v2.1.0, driven by headless Chromium, with
the server over stateless HTTP against a fake SigNoz that serves the test dashboard. Seen working:
a line chart under the panel's title and the dashboard's name, in `req/s`; three queries on one
chart with their legends; stacked bars with a total in the tooltip, and the stack closing up when
a series is switched off; a stacked area chart as shares; a number panel filtered by a variable
from the call; a top list read with the arrow keys; a merged table with legends and a duration
column; a panel with its own range; a heatmap panel shown as its validation error; and a
356-pixel-wide frame with no horizontal overflow. The view raised no console error and no content
security policy violation. Real panels with SigNoz's real answers (27 stacked series, a 64-row
table) were drawn the same way in a minimal host.

No production host was exercised: not Claude, ChatGPT, VS Code, Cursor, or Goose.

**EVL-1.** Claude Code 2.1.337 headless, `claude-sonnet-5-5`, a fresh session per run with only
this server configured, three runs per prompt per build, builds alternated, one fake SigNoz. A
pass for a panel prompt is a `signoz_render_panel` call for the right dashboard and panel that
SigNoz accepted, with the wanted range or variable, and no chart call in its place. Base is the
scalar results branch.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Render the "Request rate" panel of the SigNoz dashboard "Checkout overview". | direct | 0/3 | 3/3 |
| There's a latency chart on our Checkout overview dashboard in SigNoz. Can you put it up for the last 6 hours? | indirect | 0/3 | 3/3 |
| Show me the Errors panel from the Checkout overview dashboard in SigNoz, for the payment-svc service only. | indirect, a variable | 0/3 | 3/3 |
| Which panels does the Checkout overview dashboard in SigNoz have, and what does each one measure? | negative | 3/3 | 3/3 |
| Use SigNoz to chart the p99 span latency by service over the last 6 hours. | negative | 3/3 | 3/3 |
| What is the p99 latency of checkout-svc over the last hour? | negative | 3/3 | 3/3 |

The base has no panel tool and cannot pass the first three. Its sessions read the dashboard and
rebuilt the query by hand, with `signoz_render_chart` or `signoz_aggregate_traces`. Turns per
session: 4 on the base and 3 on the head for the direct prompt, and 4 on both for the other two.

The first wording of `variables` gave the example `{"service.name": "checkout"}`. In all three
head sessions of the variable prompt, the model sent the attribute name as the key, got the
validation error that lists the dashboard's variables, and passed on its second call. The
description now says the key is the variable's own name, with `{"service": "checkout"}`. Run again
on that build, the three panel prompts passed 9 of 9 with no failed call; the model read the
dashboard first to find the variable's name. None of the 12 head sessions that called a render
tool told the user a chart was displayed. 45 sessions cost $6.36.

## Outcome

`signoz_render_panel` draws one panel of a saved dashboard: time series, area chart, bar chart,
number, table, top list, and pie chart panels, with the dashboard's variables and the panel's
range. The view draws bars, areas, and stacks, puts a panel's queries on one chart, and applies
the units panels save. It ships as `ui://signoz/chart-v3.html`.

- SigNoz/agent-skills needs no companion change: the tool is new and no existing tool, parameter,
  or result changes. A dashboard skill could teach it later.
- No breaking change. `tools/list` gains one tool.

Deferred, with no issue filed yet:

- Histogram, heatmap, scatter plot, and geo map panels.
- A variable with no saved default and no "every value", which the UI fills with its first
  option, and a query variable whose selection is every value.
- A panel's thresholds, custom colors, axis bounds, and log scale.
- A range picker and an "Open in SigNoz" link in the view. The result already carries the
  dashboard's `webUrl`.
- Whole dashboards, which SigNoz/nerve-pod#17 also names.

### Review fixes

The revised draft uses `chart-v3.1.html`. A saved table checks the exact column unit
before the query default. In a 320 px Chromium frame, 300 stacked buckets remained
visible. The handler reads filter variables separately from legend placeholders and
rejects multiple values for comparisons where SigNoz would use only the first.
The handler tests exercise both rejection and list selection. I skipped another
model evaluation for the variable wording because the failure depends on the saved
filter operator, which is absent from the initial tool description and prompt.
