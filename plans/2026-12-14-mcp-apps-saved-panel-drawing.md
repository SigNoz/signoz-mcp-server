# Plan: A Saved Panel Is Drawn as the Dashboard Draws It

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/512

## Context

`signoz_render_panel` draws a saved panel with the chart view. Two things drew differently from
the SigNoz UI:

- A number panel showed up to four headline numbers, or bars or a table when its query returned
  several rows. The SigNoz UI shows one number.
- A time series or area chart panel was drawn with straight lines that break at every missing
  bucket, whatever the panel saved. The SigNoz UI reads the panel's line interpolation, line
  style, points, fill, and span-gaps options, and by default draws a spline across every gap.

The reference is SigNoz/signoz at `3c09545476989bfc03d2f68ade1e2d15995802b5`, `frontend/src`.

`panel.options` in the tool's result is the panel's whole plugin spec, so `chartAppearance`
already reaches the view. The server sends nothing new.

## Approach

All in the view (`mcp-apps/src/chart`), shipped as `chart-v5`. The model decides what is drawn;
`main.ts` hands it to uPlot. `signoz_render_chart` is unchanged: its lines stay straight and break
at a missing bucket, as its README section says.

## Files to Modify

- `mcp-apps/src/chart/model.ts` — the number panel's one value; `LineStyle` read from
  `chartAppearance`; `plotPanel`: what uPlot draws (heights, breaks, path, fill, points)
- `mcp-apps/src/chart/main.ts` — hands `plotPanel` to uPlot; the data table for a number panel
- `mcp-apps/src/chart/styles.css` — the legend key of a dashed line
- `mcp-apps/src/chart/model.test.ts` — the tests below
- `internal/mcpapps/apps.go`, `manifest.json`, `README.md`, `mcp-apps/README.md`,
  `internal/mcp-server/testdata/wire-catalog/` — `chart-v5` and the view's size and hash
- `tests/e2e/tests/test_render_panel.py` — the line options round-trip through a saved dashboard

## Key Decisions

### 2026-12-14 — the number a number panel shows

- Decision: in the order SigNoz returned the results, the first that has rows; its first row;
  that row's first value column, or its first cell when it has none; read with `Number(raw)`, as
  the UI reads it. A null or empty cell is 0, the thresholds are compared with that 0, and a note
  says the cell was empty and the dashboard shows it as 0. Only a cell `Number()` cannot read
  (text, or no cell) passes the choice to the next result, as in the UI. When the result holds more
  than one value, a note says how many, and the data table lists every section; when a query has
  more rows than the table keeps (200), the note says the table has the first 200 of each.
- Rationale: `prepareNumberData` in `Panels/kinds/NumberPanel/prepareData.ts`, over the tables
  `prepareScalarTables` builds in response order. The view sorted sections by query name, which
  would pick another value when a result comes back out of order.
- Changed in review (owner decision): the first version passed a null cell to the next result,
  which could show another query's value, or "no data" with the table gone.
- Where it still differs: the number label names the row's group values, which the UI does not
  show.
- Changed in the second review (2026-12-15): the data table of a number panel colored every
  value that met a threshold, so with `[1, 999999]` and a threshold of 10,000 the headline showed
  1 uncolored and the table painted 999,999 red and said it exceeds the threshold. The panel
  compares only the number it shows, so the table keeps every value and colors none. Test: "a
  number panel and a top list draw and color their first value only".

### 2026-12-14 — the saved line options and their defaults

Read from `Panels/kinds/TimeSeriesPanel/utils/buildConfig.ts`,
`Panels/kinds/AreaChartPanel/utils/buildConfig.ts`, `Panels/utils/chartAppearance/resolvers.ts`
and `enumMaps.ts`, `lib/uPlotV2/config/UPlotSeriesBuilder.ts`, `lib/uPlotV2/utils/fillOpacity.ts`
and `generateGradientFill.ts`, and the generated `DashboardtypesTimeSeriesChartAppearanceDTO` and
`DashboardtypesAreaChartAppearanceDTO`.

| Option | Wire | Default when not saved | Drawn here |
|---|---|---|---|
| Interpolation | `lineInterpolation`: `linear`, `spline`, `step_before`, `step_after` | spline; an unknown value too | `uPlot.paths` linear, spline, stepped with align -1 or 1, as the UI's builders |
| Line style | `lineStyle`: `solid`, `dashed` | solid | dashed is 8 px on 8 px |
| Points | `showPoints` | off | a 5 px dot on every value |
| Fill | `fillMode`: time series `none`, `solid`, `gradient`; area `solid`, `gradient` | none on a time series; solid on an area chart, also for `none` or an unknown value | color at the fill opacity; the gradient's stops at 0, 0.6 (opacity × 0x40/0x70), and 1 (transparent) |
| Fill opacity | area only, `fillOpacity` 0 to 1 | 0x70/255 | clamped to 0..1 |
| Gaps | `spanGaps.fillOnlyBelow`, `spanGaps.fillLessThan` | every gap is crossed | see below |

- A bar chart panel has none of these, also when its several unstacked series are drawn as lines.
- A single value no line reaches is still a dot, which is the UI's `DrawStyle.Points` for one
  visible value and its `isolatedPointFilter` in threshold mode.

### 2026-12-14 — which gaps a line is drawn across

- Decision: `plotPanel` in the model decides what uPlot draws, and `main.ts` hands it over.
  Buckets any series has a point in are the UI's time axis (`Panel.occupied`); the others only
  fill the query's grid. A line is drawn across a grid-only bucket unless a saved duration breaks
  it there. With every gap crossed (the default, and `fillOnlyBelow: false`), an unstacked
  series' missing value is crossed too. With a duration, every line breaks between two times of
  the UI's axis that are further apart than it: over the grid-only buckets between them, or at a
  break point put halfway between two adjacent buckets; and an unstacked series' missing value
  where another series has one breaks its line. The duration is raised to the smallest step of
  any query. A value no line reaches gets a dot. `Panel.series` keeps null at a missing value, so
  the tooltip, the data table, and the average read it as missing.
- Changed in review: the first version checked a duration only across grid buckets, so a line was
  drawn on between values further apart with no grid bucket between them (no step reported,
  times off the grid, or a grid over 5,000 buckets).
- Rationale: the UI lines every series up on the union of their timestamps (`prepareAlignedData`),
  turns null into undefined when every gap is crossed, and with a duration keeps uPlot's own
  span-gaps off and inserts a null where consecutive timestamps are further apart
  (`applySpanGapsToAlignedData` in `lib/uPlotV2/utils/dataUtils.ts`). A bucket another series has
  a point in is therefore a break for a series that lacks it. The view puts buckets on the
  query's grid instead, so the rule is restated on the grid; it gives the same lines.
- The duration is read as the UI's `resolveSpanGaps` reads it, with `isValidTimeSpan` and
  `intervalToSeconds` of Grafana's `rangeUtil` (`@grafana/data` 11.6.15), else as `Number()`.
  Those were run on the forms a panel can save, and the model follows their results: `1h30m` is
  3,600 seconds (the first part only), `15.5` is 15, `1.5` is 1.5, `1e3` is 1, `+5m` is 300,
  and `0s`, `-5m`, `1.5h`, or ` 5m` cross every gap. A value that is not a duration crosses every
  gap and the chart says so; the UI throws for some (`5x`, `$gap`, `now/d`) and shows no chart.
- A chart with crossed buckets says how many under the plot and in its accessible description.

### 2026-12-14 — a stack

- Decision: a stack counts a missing value as 0 where another series has a value, as the UI's
  `stackSeries` (`lib/visualization/charts/utils/stackSeriesUtils.ts`) does before it spans gaps,
  so a band missing a value has no height there. A hidden series adds nothing. A stacked bar is
  not drawn where its series has no value.
- Changed in review: the first version drew a line across the missing value, so a percent band
  showed 90% for a series the tooltip had no value for.
- Changed in the second review (2026-12-15): `plotPanel` gave every hidden series null values,
  stacked or not, and a legend click refreshed the data only for a stack. A chart drawn again
  while a series was hidden (a host locale change redraws) then drew that series with no pixels
  once the legend showed it, while the legend and the accessible name counted it. Without a stack
  a hidden series now keeps its values and uPlot hides it, as at `6d79092c`; the crossed-bucket
  note counts only the series shown. Test: "a stacked series adds nothing where it has no value
  or is hidden, ...".

### 2026-12-14 — where the drawing differs from the SigNoz UI

- A stacked band is painted down to the axis over the band under it, so its fill is the color
  mixed with the surface at the saved opacity, opaque. The UI fills between bands with the
  translucent color. On the surface the two look alike, but the grid does not show through, and
  a gradient's last stop is the surface, not transparent. Accepted in review; `mcp-apps/README.md`
  says so.
- Dashes are 8 px in CSS pixels on every display. The UI's are 10 canvas pixels, half as long on
  a 2x display. Accepted in review.

### 2026-12-14 — rebased onto the chart PR at `6d79092c`

- The chart PR gained its own first-value rule: a number panel or top list whose query has a second
  aggregation draws and colors only the first value column, with a remark. Kept for a top list as
  written (`prepareTopListRows` ranks the first value column and ignores the others). For a number
  panel this plan's `numberSection` is the one rule, since it already takes the first value column
  of the first result with rows (`prepareNumberData` reads `isValueColumn`, the first one): the
  second aggregation is not drawn or colored, and the "result holds N values" remark and the data
  table cover it, so the number panel no longer drops the column before the data table sees it.
  Both sets of tests pass, merged in "a number panel and a top list draw and color their first
  value only".
- The chart PR's see-through fill for areas that are not stacked (`wash`) is this plan's
  `fade`: every area chart panel is filled through its line options, translucent unless stacked
  (`opaque: stacked`, tested in "a saved panel that saves no line options..."). The branch it
  replaced, an area mark without line options, could not be reached and was removed.
- The chart PR decodes the dashboard through the generated types and keeps the plugin spec as
  stored, so `chartAppearance` reaches the view unchanged; the panel handler test now saves every
  line option on a panel and asserts it comes back in `panel.options`.

## Reference Links

- SigNoz/signoz at `3c09545476989bfc03d2f68ade1e2d15995802b5`: the files named above, and
  `frontend/src/pages/DashboardPage/DashboardContainer/queryV5/uplotData.ts`,
  `prepareScalarTables.ts`,
  `PanelEditor/ConfigPane/sections/ChartAppearanceSection/DisconnectValuesField.tsx`
- `@grafana/data` 11.6.15, `dist/esm/datetime/rangeutil.mjs`

## Verification

- View tests: 82 pass (`npm test`), and `npx tsc --noEmit` is clean. New tests cover the
  defaults, every option as saved, unknown values, the gap rule (shorter gaps only, never across
  another series' point, floored at the step, every gap, an unreadable duration), the duration
  parser, and the number panel (response order, a null cell, the note, the data table, no value).
  The `signoz_render_chart` gap test now also asserts that nothing is crossed.
- Drawn in a local host (`AppBridge` of `@modelcontextprotocol/ext-apps` 2.1.0, headless
  Chromium), light at 700 px and dark at 360 px: a number panel with several values and its data
  table, a time series panel saving nothing with missing buckets, one with every option saved, a
  stacked area chart with a gradient, and a `signoz_render_chart` time series with gaps. No page
  error and no network request.
- With Go 1.26.11, each passed: `check-fmt`, `lint`, `check-build`, `test-race`,
  `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`, `check-e2e-style`,
  `check-repo-docs`. `check-deps` was not run: it fails on this machine from a modified shared
  module cache.
- Not run: the e2e suite (no `foundryctl` here). `test_render_panel.py` now saves every line
  option on a time series panel and an area chart panel and asserts each comes back as saved;
  it allows SigNoz to add defaults beside them (a follow-up commit loosened the first, exact
  comparison, which nothing here could check against v0.151.0). The generated types of the
  pinned spec (`9d5c5871`, which is v0.151.0) carry every option, `fillOpacity` included.

- Review round (2026-12-14), reported by GPT-6.3 Astra and fixed by Claude Opus 5.5 in Claude
  Code. The tests were written first and failed on the code before the fix: a stacked series
  missing a value (the bottom band `[90,90,0,90,90]`), a line broken between values further apart
  than the duration with no empty bucket between them (no step, times off the grid, a grid over
  5,000 buckets), the duration forms as `rangeUtil` reads them (taken from running `@grafana/data`
  11.6.15 itself), and a number panel's empty first value (0, the thresholds on 0, the note, the
  data table, the 201-row note). Undoing each fix fails its test, and so does drawing every line
  with the plain path. Drawn before and after in the local host (`AppBridge` of ext-apps 2.1.0 in
  headless Chromium 145, fixture results only): the percent band, a 2m gap over samples four
  minutes apart and over times off the grid, and a number panel with an empty first value, alone
  and before another query. No page error, no network request.
- With Go 1.26.11, each passed before every review commit: `check-fmt`, `lint`, `check-build`,
  `test-race`, `check-guardrails`, `check-protocol`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run: it fails on this machine from a modified shared module cache.

- Second review round (2026-12-15), Claude Opus 5.5 in Claude Code. Drawn in headless Chromium
  against the page at `013cf83f` and after, light at 700 px and dark at 360 px: hide cart-svc in
  the request-rate panel, change the host locale to `de-DE`, show cart-svc again. Before, the
  legend and the accessible name counted three series and the plot held no pixel of cart-svc's
  color; after, 3,961 (700 px) and 1,591 (360 px) pixels, as when first drawn. Both chart tests
  fail without their fix.
  With Go 1.26.11, each passed before every commit of the round: `check-fmt`, `lint`,
  `check-build`, `test-race`, `check-guardrails`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run (a modified shared module cache on this machine) and neither was
  `check-protocol` (port 18080 is held by another program). The e2e suite was not run (no
  `foundryctl` here); the changed e2e tests pass the style check.

## Outcome

Done in SigNoz/signoz-mcp-server#512, shipped in the view as `chart-v5`. No server change and no breaking change.
SigNoz/agent-skills needs no companion change: no tool, parameter, or payload changed.

Made ready to merge on 2026-12-15. A review found that a line with a saved gap duration kept
its two ends drawn across a break when empty buckets sat beside another series' value; a run of
missing values that holds a break is now a break throughout, with a model test and a
before-and-after render. `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style check-repo-docs` pass locally with Go 1.26.11, the view suite has 118 tests, and CI passed all 14 checks, the e2e suite against a real SigNoz included.
