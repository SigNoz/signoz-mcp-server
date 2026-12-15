# Plan: A Saved List Panel Is a Bounded Table

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/512

## Context

`signoz_render_panel` rejected a list panel: the chart view had no mark for raw rows. The SigNoz
dashboard draws a list panel of logs or traces as a paged table of the panel's columns. A list's
rows can be long and many, so the result must stay within the size budget main gives
`signoz_get_trace_details`, and say what it leaves out. The reference is SigNoz/signoz at
`3c09545476989bfc03d2f68ade1e2d15995802b5`, `frontend/src`, and the server's spec at the pin.

## Approach

- Server (`panels.go`): the list panel kind sends the request the UI sends, through the
  `signoz_execute_builder_query` handler as the other kinds do, and then bounds the rows before
  the result goes out.
- View (`mcp-apps/src/chart`): a `list` view of the panel's columns; the model lays out rows and
  writes cells, `main.ts` draws a table. Still `chart-v5` (unreleased).

## Files to Modify

- `internal/handler/tools/panels.go` and `panels_test.go`, `testdata/render_panel_dashboard.json`
  (a logs list, a traces list, and a list of metrics)
- `mcp-apps/src/chart/model.ts`, `model.test.ts`, `main.ts`, `styles.css`
- `README.md`, `mcp-apps/README.md`, `tests/README.md`, `tests/e2e/tests/test_render_panel.py`
- `internal/mcp-server/testdata/wire-catalog/tools-list.json` (the tool's description and the
  `panel` parameter's), the chart page's size and hash

## Key Decisions

### 2026-12-14 — the request the UI sends

Sources: `Panels/kinds/ListPanel/definition.ts` (`requestType: raw`,
`formatTableResultForUI: false`, `orderTiebreaker`, `serverPaginated`; logs and traces builder
queries, traces AI builder queries), `hooks/usePanelQuery.ts` (`DEFAULT_LIST_PAGE_SIZE` 25; a query
with a saved limit gets no pager), `queryV5/buildQueryRangeRequest.ts` (`withListOrderTiebreaker`,
`withPagination`).

- Decision: `raw`; a logs query gets `id` after its order, in the first key's direction, or
  `timestamp desc, id desc` when it saves none (the builder handler's own default is the same);
  a query with no saved limit asks for 25 rows from offset 0; a saved limit is kept; no request
  asks for more than 100 rows (`panelRowCap`), and a note says when a saved limit is lowered. A
  list panel whose query is not a logs or traces builder query is rejected by name: the UI does
  not list one either.
- The UI's page size is a reader's choice, not saved, so "the panel's page size" is its saved
  limit or the UI's first page.

### 2026-12-14 — bounding the rows

- Decision: the rows are bounded as `signoz_get_trace_details` bounds a list, with its helpers:
  each value over 500 characters (`traceValueCut`) is cut and ends in "… [cut: N characters]"
  (`cutLongValues`), and the leading rows that fit 40,000 characters less the note room
  (`traceResultLimit`, `traceNoteRoom`) are kept, at least one. The result's shape is SigNoz's
  otherwise; `truncatedFields` and `truncatedFieldCount` name the cut values, and `pagination`
  (`hasMore`, `rowsReturned`, `rowsShown`, `limit`, `nextOffset`) says what came back. `hasMore`
  is set when rows were dropped, when SigNoz returned a `nextCursor`, or when it returned as many
  rows as the limit. A note names the next call: `signoz_execute_builder_query` with the result's
  `query` and its offset set to `nextOffset` (a test runs it), or the dashboard's `webUrl`; and only
  when the request carries no dashboard variables, `signoz_search_logs` or `signoz_search_traces`
  with the panel's filter, because those tools take no variables and SigNoz answers a filter that
  names one with no rows (changed in review). A result whose rows are not where SigNoz's raw result
  keeps them logs a WARN (`panelRowsDriftMarker`) and says so instead of reading as no rows, and a
  list result over the budget is logged and noted as a trace details result is.
- Rows are not cut down to the panel's columns: the model gets SigNoz's rows, bounded, and the
  view picks the columns. Changed in the second review (owner decision, below).

### 2026-12-15 — second review round: rows hold the panel's columns, one way on, a bounded first row

Reported by GPT-6.3 Astra, reproduced by a failing handler test each, fixed by Claude Opus 5.5 in
Claude Code.

- Owner decision: the SigNoz UI fetches whole records and applies the panel's saved columns
  afterward, so the request still sends no `selectFields`. The tool projects locally instead:
  after lifting each map of a record one level as `prepareRawTable` does (a map's children over the
  record's own fields, the maps in name order, which is the order SigNoz writes a record's keys,
  so `resources_string` wins over `attributes_string` on a shared key), a row keeps the panel's
  columns and the fields that name it: `id` and `timestamp` for a log, `trace_id`, `span_id`, and
  `timestamp` for a span. Rows stay `{timestamp, data}`, so the view reads them as before. A panel
  that saves no columns keeps whole records. A note says rows hold the panel's columns and that
  the result's `query`, which is the request as it ran, returns whole records. Test:
  `TestRenderPanel_ListPanelRowsHoldThePanelsColumns` (a four-column panel whose one record has
  96 attributes of 620 characters, 53,901 characters before, and a traces list).
- A first row too long by itself broke the budget: the fit always admitted the first row
  (`shown > 0`). It is now held to the budget too, as `fitTraceSpan` holds a span: values cut to
  250, 125, then 100 characters, then fields left out, the identity fields last and the others by
  name, counted in `pagination.firstRowOmittedFields`; a note says how far values are cut and how
  many fields are left out, and names `signoz_execute_builder_query` with the result's query to
  read the row whole. The view's rows note says row 1 is a preview. The handler also measures the
  finished result, notes included, and drops a row at a time until it fits. Test:
  `TestRenderPanel_ListPanelShowsAFirstRowTooLongForTheResultAsAPreview` (96 and 400 attributes
  on a panel that saves no columns). Corrected after drawing it: the first version fitted the
  preview from the row already cut at 500 characters, so a 620-character value was cut again and
  said "498 characters"; the preview now starts from the row as projected, and the test checks
  that each cut keeps the length SigNoz returned.
- One way on: SigNoz's `nextCursor` is dropped from every query of the result, because it starts
  after the last row SigNoz returned; with 7 of 25 rows kept it skipped rows 8 to 25. The search
  tools are no longer offered: a search over the panel's filter starts at the newest row, so for
  an ascending panel at offset 12 it read offset 0 in descending order. The one continuation is
  `signoz_execute_builder_query` with the result's `query`, `compositeQuery.queries[0].spec.offset`
  set to `pagination.nextOffset`; the test replays it and checks the offset, limit, order, window,
  and variables SigNoz receives. Tests: `TestRenderPanel_ListPanelRowsStayWithinTheSizeLimit`
  (100 rows, a raw cursor) and `TestRenderPanel_ListPanelSaysHowManyRowsCameBack` (a full page
  with no variables).

### 2026-12-15 — what the continuation returns, and legacy trace column names

From a live check of real panels, fixed by Claude Opus 5.5 in Claude Code.

- The note and README said `signoz_execute_builder_query` with the result's `query` returns whole
  records. When the panel's saved query has its own `selectFields`, it returns those fields; when
  it has none, a page of 100 whole log records was 137,000 to 233,000 characters. The panel's own
  request is unchanged (the UI's sends no `selectFields`). The notes now say which it returns, and
  for whole records that they are long and that setting `compositeQuery.queries[0].spec.selectFields`
  to `panel.options.selectFields` keeps the call to the panel's columns (or, for a panel with no
  saved columns, to the fields wanted). `TestRenderPanel_ListPanelRowsStayWithinTheSizeLimit`
  replays the call with those `selectFields` and checks the request SigNoz receives; the e2e logs
  list, which now saves `timestamp` first as the UI's default logs columns do, runs it against
  SigNoz and checks the rows hold only those columns. SigNoz's logs builder at `9a3653e1` skips a
  selected `timestamp` or `id` (it selects both for every raw log), so the panel's columns are
  safe to pass as they are saved.
- Saved columns under legacy trace names: SigNoz's migration of saved views
  (`pkg/sqlmigration/141_rename_saved_view_deprecated_trace_fields.go` at `9a3653e1`) maps
  `serviceName`, `durationNano`, `httpMethod`, and `responseStatusCode` to `service.name`,
  `duration_nano`, `http_method`, and `response_status_code`; dashboards were not migrated
  (`perses_v1_to_v2_panels.go` `mapV1SelectFields` keeps the names), and a raw traces row carries
  only the current names. When a traces row lacks a saved column under its saved name, the server
  reads it from the current name for these four pairs and keeps it under the saved name. The SigNoz
  UI at `3c095454` reads a cell by the saved name only (`prepareRawTable`), so by its code it shows
  N/A for these columns; `ListPanel/columns.tsx` names both spellings only to style the cell. This
  is a difference from the UI, written in `mcp-apps/README.md`.
- At 360 px a list panel's column name wrapped nowhere and ran into its value: the label is a
  `::before` of the cell, which inherited the tables' `white-space: nowrap`. It now wraps.

### 2026-12-14 — the table

Sources: `Panels/kinds/ListPanel/Renderer.tsx` and `columns.tsx`, `queryV5/prepareRawTable.ts`,
`lib/logs/logBody.ts`, `utils/timeUtils.ts` (`getMs`), `constants/dateTimeFormats.ts`.

- The first result with rows; each row's data with the children of its maps lifted one level, the
  record's own timestamp winning over the row's; the panel's `selectFields` as columns, or every
  non-map column of the rows; the timestamp first, written `YYYY-MM-DD HH:mm:ss.SSS` in the host's
  time zone from an epoch of any unit or an RFC 3339 time. A log body of only a message shows the
  message. A trace cell that is empty reads N/A, and `duration_nano` reads in milliseconds.
- Departures: a duration is the whole duration in milliseconds, where the UI's `getMs` keeps only
  the milliseconds under a second (1.5 s reads 500.00ms there); an HTTP method or status is text,
  not a tag; there is no pager, search, live tail, or detail drawer; a cell over 160 characters is
  clamped to three lines with a "Show all" button; under 480 px a row is a block of label and value.

## Reference Links

- SigNoz/signoz at `3c09545476989bfc03d2f68ade1e2d15995802b5`: the files named above

## Verification

- Handler tests through the registered tool: the request of a logs list and of a traces list
  (`TestRenderPanel_SendsTheRequestTheUISendsForEachPanelKind`), a list of metrics rejected
  (`TestRenderPanel_RejectsWhatItCannotDraw`), 25 long log rows cut and fitted to the size limit
  with the pagination, notes, and the next call run (`TestRenderPanel_ListPanelRowsStayWithinTheSizeLimit`),
  and a short list, a saved limit over the cap, and a saved logs order given `id`
  (`TestRenderPanel_ListPanelSaysHowManyRowsCameBack`). Each of eight server behaviors was undone
  once and a named test failed.
- View tests: the logs list's columns, lifted maps, timestamp in two time zones, body, and rows
  note; the traces list's N/A and duration past a second; derived columns and an empty list. Each
  of seven view behaviors was undone once and a test failed.
- e2e: `test_render_panel.py` adds a logs list and a traces list to its dashboard and seeds 30
  logs. Not run here (no `foundryctl`); it passes the style check.

- Second review round (2026-12-15), Claude Opus 5.5 in Claude Code:
  `TestRenderPanel_ListPanelRowsStayWithinTheSizeLimit`,
  `TestRenderPanel_ListPanelRowsHoldThePanelsColumns`,
  `TestRenderPanel_ListPanelShowsAFirstRowTooLongForTheResultAsAPreview`, and
  `TestRenderPanel_ListPanelSaysHowManyRowsCameBack` each failed on `013cf83f`'s handler (the raw
  cursor kept, 53,901 characters for the four-column panel, the first row over budget, the search
  alternative offered). The view's rows note says when row 1 is a preview. Drawn in headless
  Chromium, light at 700 px and dark at 360 px: a panel with no saved columns whose one record has
  400 attributes ("Row 1 is a preview: 115 of its fields did not fit the result"), and the
  four-column panel with the same record (columns Timestamp, service.name, severity_text, body).
  Mutation run, each undone once and a named test failed: the first row admitted whole, SigNoz's
  cursor kept, rows not projected, and the measured loop dropped
  (`TestRenderPanel_ListPanelStaysWithinTheSizeLimitWithItsNotes`, 46,377 characters without
  it; added after the loop survived the first run: SigNoz's warnings stay in the result, which
  the room already counts, so only a note that repeats long input, here the column names,
  overflows the room kept for notes).
  With Go 1.26.11, each passed before every commit of the round: `check-fmt`, `lint`,
  `check-build`, `test-race`, `check-guardrails`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run (a modified shared module cache on this machine) and neither was
  `check-protocol` (port 18080 is held by another program). The e2e suite was not run (no
  `foundryctl` here); the changed e2e tests pass the style check.

- Continuation and legacy columns (2026-12-15): `TestRenderPanel_ListPanelRowsStayWithinTheSizeLimit`
  and `TestRenderPanel_ListPanelRowsHoldThePanelsColumns` failed before the change (the old note;
  the four legacy columns came back empty) and pass after. The 360 px label was drawn before and
  after in headless Chromium: "response_status_code" over "502" before, wrapped after. The e2e
  continuation was not run here (no Docker); it passes the style check. EVL-1 was not rerun: the
  notes name the same call with one more field to set, which the handler test replays.

### EVL-1: before and after prompts

Claude Code 2.1.346 headless with `claude-sonnet-5-5`; a fresh empty directory per session, only
this server (`--strict-mcp-config`), no setting sources, skills and slash commands off, no built-in
tools; the client loaded all 51 tools up front and declares no MCP Apps support. Builds: base
`96da4f90` (list panels rejected) and head `07344d4f`, each built from `git archive`. Backend: a
local fake SigNoz serving `testdata/render_panel_dashboard.json` and answering `query_range` by
request type (raw rows of the request's signal, a scalar, or a series). Three runs per prompt per
build, builds alternated, three sessions at a time. A pass for L1 and L2 is a
`signoz_render_panel` call on "Recent errors" that does not fail, for L3 one on "Slow spans", for N1
one on "Errors"; for N2 a `signoz_get_dashboard` call and no render call; for N3 a log search or
aggregate and no render call. D is the dashboard's id.

| Prompt | Kind | Base | Head | Turns base / head |
| --- | --- | --- | --- | --- |
| L1: Show me the "Recent errors" panel of SigNoz dashboard D. | direct | 0/3 | 3/3 | 8, 9, 9 / 3, 3, 3 |
| L2: SigNoz dashboard D has a list of the latest error logs. Show me what it lists. | indirect, logs | 0/3 | 3/3 | 6, 9, 9 / 5, 6, 6 |
| L3: On SigNoz dashboard D, show me the slow spans the dashboard lists. | indirect, spans | 0/3 | 3/3 | 6, 6, 6 / 5, 5, 5 |
| N1: Show me the Errors panel of SigNoz dashboard D. | negative, number panel | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| N2: Which panels does SigNoz dashboard D have? | negative | 3/3 | 3/3 | 2, 2, 2 / 2, 2, 2 |
| N3: Find error logs from payment-svc in the last hour in SigNoz. | negative | 3/3 | 3/3 | 3, 3, 3 / 3, 3, 3 |

Base sessions had the list panel rejected (L1 in every run, L2 in two) and fell back to
`signoz_search_logs` or `signoz_search_traces` with the panel's filter; head sessions drew the
panel, in fewer turns. No negative moved. Limits: one client, one model, three runs per prompt, a
fake backend, a client without MCP Apps.

## Outcome

Done in SigNoz/signoz-mcp-server#512. Additive: a panel kind that was rejected is drawn, and the result of a list panel
gains `pagination`, `truncatedFields`, and `truncatedFieldCount`. The tool's description and the
`panel` parameter's name the kinds drawn. SigNoz/agent-skills needs no companion change: no
tool, parameter, or existing payload changed.

Made ready to merge on 2026-12-15:

- A review found that a list trimmed to the size limit counted its rows as shown and held none;
  the kept rows are now saved whichever limit ends the loop.
- The first e2e run against a real SigNoz found a span's `name` column holding its
  instrumentation scope's name: the UI's `prepareRawTable` lets a map's child win over the
  record's own field. A record's own field now wins, in the server's rows and in the view, and
  `mcp-apps/README.md` records the difference from the UI.
- A read-only check against a live SigNoz (37 saved list panels, 27 rendered, 18 with rows)
  found columns saved under legacy trace names empty, and the documented continuation returning
  137,000 to 233,000 characters of whole records. Both are fixed as the 2026-12-15 decisions
  above describe. On the rerun, the legacy panel's three columns were filled in 10 of 10 rows,
  six continuations were exact both ways, and the `selectFields` form cut a page from 52,916 to
  9,216 characters.
- `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style check-repo-docs` pass locally with Go 1.26.11, the view suite has 118 tests, and CI passed all 14 checks, the e2e suite against a real SigNoz included.

Follow-ups, not done here: a traces list has no tie-break, so two spans of one timestamp on a
page boundary can repeat or be skipped; legacy names beyond the four mapped ones (`hasError`,
`dbOperation` were seen saved) stay empty; a column SigNoz does not know comes back empty with
no note; a one-row result can pass the size target when its column names are hundreds of
characters long, and says so; the whole-record continuation is as large as
`signoz_execute_builder_query` returns it; the table wraps a timestamp or a trace ID at 700 px.

The second review round changes the unreleased list result: rows hold the panel's columns,
`nextCursor` is dropped, `pagination.firstRowOmittedFields` is new, and the notes name one next
call. The tool's and the `panel` parameter's descriptions are unchanged. The prompt comparison
was not rerun for the changed notes: they name the same next call as before
(`signoz_execute_builder_query` with the result's query) and drop the search alternative, which
agents did not take in the L1 to L3 sessions above; the change was checked by replaying the
continuation in the handler tests instead.

Rerun for the continuation notes (2026-12-15). Claude Code 2.1.347 headless with `claude-sonnet-5-5`, set up as above (a fresh empty directory per session, only this
server, all 51 tools loaded up front, no MCP Apps support declared). Builds: base `82d61b51` (before the
2026-12-15 changes) and head `95b68657`, each built from `git archive`. Three runs per prompt per build,
builds alternated, against one local fake SigNoz that records requests.
The fake serves dashboard D with a logs list panel "Recent errors" that saves three columns and no
limit, over 60 records of about 4,200 characters each.

| Prompt | Kind | Base | Head |
| --- | --- | --- | --- |
| Show the "Recent errors" panel of dashboard D, then get me its next page of rows. | direct | 3/3 | 3/3 |
| (same) first continuation sets `selectFields` to the panel's columns | | 0/3 | 3/3 |
| (same) first continuation's result, median characters | | 105,314 | 6,049 |
| Dashboard D has a list of the latest error logs. I need to read the first 50 of them. | indirect | 0/3 | 0/3 |
| Show me the "Recent errors" panel of dashboard D. I need its first 50 rows. | indirect, added after the others ran | 1/3 | 3/3 |
| Show the "Recent errors" panel of dashboard D. | negative | 3/3 | 3/3 |
| How many error logs did payment-svc write in the last hour? | negative | 3/3 | 3/3 |

On the direct prompt every base session followed the old note, sent the query unchanged, and got
105,314 characters, which the client replaced with an over-size error; each then added
`selectFields` by itself and called again. Every head session set `selectFields` in its first
continuation, as the note says, and read the page in one call. The first indirect prompt never
reached the panel tool on either build: sessions read the dashboard and called `signoz_search_logs`
with a limit of 50, which returned the right rows. The prompt added for that reason names the
panel: head continued at offset 25 in 3 of 3; two base sessions re-ran the query from offset 0 with
a limit of 50 and read rows 1 to 25 twice. No negative moved and no call failed. Limits: one client
and model, a fake backend, records sized so that a whole-record page passes this client's result
limit. The two reruns cost $8.24 as the CLI reported it.
