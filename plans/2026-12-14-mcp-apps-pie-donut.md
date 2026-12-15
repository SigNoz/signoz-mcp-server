# Plan: A Saved Pie Chart Panel Is a Donut

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/512

## Context

`signoz_render_panel` drew a pie chart panel as one horizontal bar per slice, or as headline
numbers or a table when its result had no groups or several value columns. The SigNoz dashboard
draws every pie chart panel as a donut. The reference is SigNoz/signoz at
`3c09545476989bfc03d2f68ade1e2d15995802b5`, `frontend/src`.

## Approach

All in the chart view, still `chart-v5` (unreleased). The model decides the slices, what folds
into Other, the arcs, their paths and labels, and the legend's words; `main.ts` draws an SVG and a
legend of buttons. No library. The server and `signoz_render_chart` are unchanged: a query tool's
result is never a pie.

## Files to Modify

- `mcp-apps/src/chart/model.ts` — `pieSlices`, `donut`, `donutTotalSize`, `shareText`; a pie
  chart panel's view is one `donut` section with every table in the data table
- `mcp-apps/src/chart/main.ts`, `styles.css` — the SVG donut and its legend
- `mcp-apps/src/chart/model.test.ts` — the tests below
- `README.md`, `mcp-apps/README.md` — the sentences that said a pie is drawn as bars
- `internal/mcpapps/assets/chart.html` and the wire catalog's size and hash of the page

## Key Decisions

### 2026-12-14 — what the donut follows

Sources: `pages/DashboardPage/DashboardContainer/Panels/kinds/PieChartPanel/prepareData.ts` and
`Renderer.tsx`; `lib/visualization/charts/Pie/Pie.tsx`, `utils/groupPieSlices.ts`,
`utils/slices.ts`, `utils/geometry.ts`, `utils/colors.ts`, `components/PieArc/PieArc.tsx`,
`components/PieCenterLabel/PieCenterLabel.tsx`; `lib/visualization/charts/utils/otherGroup.ts`;
`lib/getLabelName.ts`.

- Slices (`preparePieData`): every table in response order, one slice per row and value column.
  With one value column a slice is named as `getLabelName` names it (the legend filled in, the
  query name with no groups, else `{key="value"}`), with several "group · column". The color is
  the one saved under that name. A value that `Number()` does not read as above zero is no slice.
- Hidden slices leave first, then `groupPieSlices`: slices at or under 1% of the rest, or past
  the 14th largest, fold into one Other when two or more would; when none is over 1% the 14
  largest stay. The arcs run largest first with Other last (`compareSlices`), clockwise from 12
  o'clock, with a 0.01 radian gap; the hole is 0.6 of the radius (`getDonutGeometry`); a slice over
  3% gets a label at 1.3 radii with a leader line, cut to 12 characters and "..." past 15
  (`PieArc`); the hole shows the shown slices' total in the panel's unit, sized by
  `getScaledFontSize`. Hovering a slice or its legend entry dims the others to 40% (`getFillColor`).
- A pie chart panel with no groups or several value columns is a donut too, because the UI draws
  it so; the brief kept today's drawing only where the UI agreed with it.
- Every value is readable without color or hover: the legend lists each slice in the UI's order
  with its name, value, and share of the shown total ("hidden", "in Other"), each entry is a
  button that hides or shows the slice (`aria-pressed`), the SVG's accessible name lists the
  largest slices, and the data table keeps every row.

### 2026-12-14 — where it departs from the UI

- Colors: the view's eight series colors in the UI's slice order, then one gray, and Other a
  neutral border color; the UI hashes each slice's name into its palette.
- Labels: one that would overlap a larger slice's label is left out (the legend has every value),
  and the radius also leaves 76 px for a label's width, so labels stay inside a 360 px frame. The
  UI draws every label over 3% and at 360 px they overlap (drawn).
- Arcs: square corners and gaps of one angle at both radii; the UI rounds corners by 3 px.
- No pinned tooltip or drilldown: a slice's SVG title gives its value and share.
- No value above zero: the view keeps the data table and says so; the UI shows "No data".

### 2026-12-15 — second review round

- No slice and every slice hidden are two cases (`donut(...).empty`, "no slices" or "all
  hidden"). A pie of 0 and -1 said every slice was hidden and told the reader to select one in
  the legend, which it did not have. With no slice the view draws no donut and no legend, and the
  section's remark says no value is above zero; only a legend that hides every slice gets "Every
  slice is hidden. Select one in the legend to show it." Test: "a hidden slice leaves the donut,
  its total, and the shares of the others", and "a value of zero, below zero, or not a number is no
  slice, and the panel says so".
- The donut follows the display mode: its height (280 px inline, 480 px in full screen) was read
  only when the donut was drawn, so entering full screen kept 280 px until a legend click. The
  scalar view now registers each donut's redraw where a chart view registers its plots' new
  height, and clears it when it is torn down. Drawing code only, checked in headless Chromium.
- Not changing (owner decision): the positional palette, and the outside labels' 12-character
  cut, because the legend carries each full name.

## Reference Links

- SigNoz/signoz at `3c09545476989bfc03d2f68ade1e2d15995802b5`: the files named above

## Verification

- View tests (`npm test`, `npx tsc --noEmit`): a pie chart panel is a donut of its slices named
  and ordered as SigNoz lists them with their saved colors, also with two value columns; zero,
  negative, and unreadable values; the fold into Other (1% share, 14 largest, two or more, never
  one Other); arc order, angles, label threshold and cut, hole, radius, non-overlapping labels; a
  hidden slice; the hole's font size and the share's words. Each of eleven behaviors was undone
  once and a named test failed.
- Drawn in the local host (`AppBridge` of ext-apps 2.1.0, headless Chromium), light at 700 px and
  dark at 360 px: the top list fixture as a pie (three slices, a saved color, hover, a hidden
  slice, the data table), twenty services (Other of six, keyboard toggles), and two value columns
  (Other of two). No page error, no outside request, no horizontal scroll at 360 px.

- Second review round (2026-12-15), Claude Opus 5.5 in Claude Code: the two donut tests failed
  before `donut(...).empty` existed. Drawn in headless Chromium against the page at `013cf83f` and
  after, light at 700 px and dark at 360 px: a pie of 0 and -1 said "Every slice is hidden. Select
  one in the legend to show it." with no legend before, and only the section's remark after;
  entering full screen left the donut 280 px high before and drew it 480 px high after.
  With Go 1.26.11, each passed before every commit of the round: `check-fmt`, `lint`,
  `check-build`, `test-race`, `check-guardrails`, `check-conformance`, `check-apps`,
  `check-e2e-style`, `check-repo-docs`, and in `mcp-apps/` `npm test` and `npx tsc --noEmit`.
  `check-deps` was not run (a modified shared module cache on this machine) and neither was
  `check-protocol` (port 18080 is held by another program). The e2e suite was not run (no
  `foundryctl` here); the changed e2e tests pass the style check.

## Outcome

Done in SigNoz/signoz-mcp-server#512. No server, tool, or schema change; SigNoz/agent-skills needs no companion change.

Made ready to merge on 2026-12-15. Against a live SigNoz, read-only, 18 of 18 saved pie panels
rendered and `panel.options` equaled the saved plugin spec in each; a donut in its two saved
colors, one of 27 slices with Other, and one with no value above zero were drawn in the browser
harness with no page error. `make check-fmt lint check-build test-race check-guardrails check-apps check-e2e-style check-repo-docs` pass locally with Go 1.26.11, the view suite has 118 tests, and CI passed all 14 checks, the e2e suite against a real SigNoz included.

Follow-up, not done here: slices named like `{service.name="..."}` all read the same text in
their outside labels, because the UI's 12-character rule cuts them before the value; the legend
holds the full names.
