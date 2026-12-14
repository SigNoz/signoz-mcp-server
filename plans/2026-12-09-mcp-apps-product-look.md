# Plan: The Chart View Follows the SigNoz UI

Status: Done
Issue:
PR: https://github.com/SigNoz/signoz-mcp-server/pull/510

## Context

The chart view of `signoz_render_chart` and `signoz_render_panel` was compared with the SigNoz UI
(SigNoz/signoz at `2c2532a98a`, `frontend/src/lib/uPlotV2` and
`pages/DashboardPage/DashboardContainer/Panels`). Five things differed that the owner asked to
change:

- "Data table" and "Query" were two rows under every chart.
- A saved panel's series colors and thresholds were not read. The plan of
  SigNoz/signoz-mcp-server#499 left them out.
- The eighth series color was red. The SigNoz palette has no red: its own comment keeps red for
  thresholds and errors.
- A partial bucket was a shaded band. The SigNoz UI draws a dot in a dashed ring on a line, and a
  dashed outline around a bar.
- The grid was horizontal lines one pixel wide. The SigNoz UI draws both directions, a fifth of a
  pixel wide, with a border on each axis.

Not in this change: the series palette. The SigNoz UI hashes a series name into about 100 colors,
so a service has one color on every chart. The view keeps its eight colorblind-checked slots until
the owner decides; SigNoz/uforge-pod#6514 asks the frontend to publish it, with the naming and
threshold rules and the draw hooks this change copies by hand, as one package.

## Approach

All of it is in the view, shipped as `chart-v4`. `signoz_render_panel` already returns the saved
panel's options unchanged, so the server sends nothing new; the view reads three more fields of
them.

## Files to Modify

- `mcp-apps/src/chart/model.ts` — saved colors by the name the SigNoz UI gives a series, threshold
  lines, and the threshold a number, top list row, or table cell meets
- `mcp-apps/src/chart/format.ts` — `convertUnit`, between units of one kind
- `mcp-apps/src/chart/main.ts` — the grid, the partial-bucket marks, the threshold lines, saved
  colors, the value axis width, and the one-row footer
- `mcp-apps/src/chart/styles.css` — the eighth series color, the grid color, the footer
- `mcp-apps/src/chart/fixtures/`, `internal/handler/tools/testdata/render_panel_dashboard.json` —
  colors and thresholds on five panels
- `internal/mcpapps/apps.go`, `manifest.json`, `internal/mcp-server/testdata/wire-catalog/` —
  `chart-v4` and the view's size and hash
- `tests/e2e/tests/test_render_panel.py` — the fields the view now reads
- `pkg/dashboard/widgets.go` — what a threshold draws on a time series and a bar chart panel
- `README.md`, `mcp-apps/README.md`

## Key Decisions

### 2026-12-09 — a saved color is found by the name the SigNoz UI gives the series

- Decision: the view works out the SigNoz UI's name for each series and looks the saved color up
  under it. `signozBaseLabel` follows `getLabelName` and `signozSeriesLabel` follows
  `resolveSeriesLabelV5`.
- Rationale: `legend.customColors` is keyed by the name the UI shows, and the view shows a shorter
  one: `cart-svc` where the UI shows `{service.name="cart-svc"}`. A lookup by the view's own name
  would miss every grouped series without a legend, with no sign of it.
- The rule has cases: one or several builder queries, grouped or not, one or several aggregations.
  It is a copy of frontend code and will drift when that code changes, and no test here can see
  that: the e2e test reads back a key it wrote itself.
- A series with a saved color takes no color slot, so it does not push another series to gray.

### 2026-12-09 — thresholds: lines over time, colors on values

- Decision: a time series, area chart, or bar chart panel's thresholds are dashed lines with their
  labels, and the value axis reaches each one. A number, top list, or table panel's thresholds
  color the values that meet them: the text, or what is behind it. The first saved threshold a
  value meets wins. A top list's matching `background` threshold replaces its saved bar color.
- Rationale: this is what the SigNoz UI does (`useThresholdsDrawHook`, `evaluateThresholds`,
  `resolveRowColors`).
- A color alone carries the meaning in the UI. The view also says it in words: a line under a
  number, a tooltip on a table cell and a bar, and a note that lists a chart's threshold lines.
- Units follow the UI. A line's value is converted to the chart's unit. A compared value is
  converted to the threshold's unit when both are of one kind, and compared as it is when not.
  `convertUnit` holds the frontend's table of 106 unit ids and factors (`unitsMapping` under both
  the SigNoz and the Grafana id of each unit), generated from it, not retyped, with the rates per
  minute corrected (see the differences below).
- A threshold is written with fifteen digits and never compact, apart from how the panel rounds
  its values: a line at 0.25 on a panel of no decimal places is "0.25", not "0", and a limit of
  10,001 is not "10K". Two limits that differ past the fifteenth digit, or only once their unit
  is scaled, read alike.
- The words for a colored value give both numbers as they were compared: "50.495 s is above the
  saved threshold of 40 s". The value on screen is rounded and in its own unit, so by itself it
  can read as equal to the limit it is above. Where the two numbers differ and read alike at
  fifteen digits, each is written with every digit, unscaled.
- A value has one unit: the one it is shown in. A table column's unit is the one saved under the
  column's key, and a key of the form `query.expression` falls back to its query's name, as
  `getColumnUnit` does; a chart's is the panel's, or else the one its queries imply. Thresholds
  are placed and compared in that same unit.
- Only a missing unit and `none` mean "the chart's unit". A threshold in ms on an axis of
  `{count}` is left out like any other that does not convert.

### 2026-12-09 — where the view does not follow the SigNoz UI

- When a panel saves no unit and the view infers one (nanoseconds for a duration aggregate), a
  threshold is placed and compared in the inferred unit. The SigNoz UI shows the raw number and
  compares the raw number. Here the value reads `213.84 ms`, so it must not be colored for being
  "above 220 ms".
- A threshold's text color with too little contrast on the surface (under 4.5:1, or 3:1 for a
  headline number) becomes a block of that color before the value, and the value keeps its ink.
  On a threshold's background color the text turns black or white, whichever reads better. The
  contrast is measured on a pixel painted with the color and laid over the surface, so a
  translucent color and one in `oklch()` are measured like any other.

- A line threshold in a unit that cannot be converted to the panel's is left out, and the chart
  says so. The SigNoz UI draws it at zero (`Number(null)`), which is a wrong line.
- A line threshold saved with the unit `none` on a panel that has a unit is drawn at its value as
  saved. The panel editor saves `none` when nobody chose a unit, and the SigNoz UI draws that
  line at zero for the same reason as above.
- A panel saved as shares draws no threshold and says so, also when the view draws a single
  series of it as plain values: the saved threshold is a share, and has no place on either scale.
- `binBps` and `binbps` convert like any byte rate. The SigNoz UI lists them in no unit category,
  so it compares a value in them unconverted; here the value would then be colored for a
  threshold the number on screen does not meet.
- A rate per minute is a sixtieth of a rate per second. The frontend's table has the factor the
  other way round (`cpm`, `opm`, `rpm`, `wpm` at 60 against 1 for the rates per second), so the
  SigNoz UI draws a threshold of 60 a minute at 3,600 a second and reads 2 a second as a
  thirtieth of one a minute. Here 60 a minute is 1 a second. Reported as SigNoz/uforge-pod#6515;
  when it is fixed there, this difference is gone.
- The table is the frontend's, with its wrong numbers corrected and fifteen units added, and the
  view converts every pair it covers, for lines and for compared values alike. A pair it does
  not cover is compared number to number, which is the frontend's own fallback
  (`doesValueMatchThreshold`: "falls back to the raw value if invalid"), and the words beside
  the color say so and give both numbers. The UI gives the color with no word of it.
- The fifteen units are the ones the frontend's unit selector offers in these kinds and its
  table has no factor for: the decimal byte and bit rates from mega to peta (`MBy/s`, `GBy/s`,
  `TBy/s`, `PBy/s`, and `Mbit/s` to `Pbit/s`), the binary ones from gibi to pebi (`GiBy/s`,
  `TiBy/s`, `PiBy/s`, and `Gibit/s` to `Pibit/s`), and `{req}/min`, each under its SigNoz id
  and its Grafana id. The frontend does have the kilo, kibi and mebi rates and those from exa up. The owner asked for them on 2026-12-13. The SigNoz UI compares a value in
  one of them as a plain number, so 5,000,000 By/s is "above 10 MBy/s" there, and draws such a
  threshold line at zero; here it is 5 MB/s, under 10. The factors are what each prefix means,
  by a rule that gives all 28 data-rate factors the frontend does have.
- A conversion is the frontend's own arithmetic, a multiplication and a division in floating
  point, and keeps the tail that leaves: 0.07 as a ratio is 7.000000000000001 percent, and is
  colored as above 7 here as in the UI. The words then read "7.000000000000001 percent is above
  the saved threshold of 7 percent". Rounding the tail away was tried and taken out: any rule
  for it also rounds away a real difference, such as one byte above 2 PiB. The one change to
  the arithmetic: when the product is past what a number holds and the result is not, the
  ratio is taken first.
- A threshold with a comparison the view does not know colors nothing, as in the SigNoz UI, and
  the panel says so. One that names no comparison is "above", the saved-panel schema's default;
  the UI's code would apply none.
- A threshold's label is cut to the plot's width, and one that would sit on a label already
  drawn is left to the note under the chart, which names the first twenty thresholds and counts
  the rest. The SigNoz UI draws every label in full, over the
  axis and over each other.
- The threshold line is 1.5px wide with dashes of 6 and 3 on every display. The SigNoz UI sizes
  it in canvas pixels (2, with dashes of 10 and 5), so its weight depends on the display.

### 2026-12-09 — plum replaces red as the eighth series color

- Decision: slot 8 is `#8c197c` on the light surface and `#a148b4` on the dark one.
- Rationale: red is the default color of a threshold line, which this change adds. A search over
  hue, lightness, and chroma outside the red band, run through the palette validator, found plum
  the furthest from the other seven on both surfaces. Olive, cyan, and brown each failed a check
  on one surface.

### 2026-12-09 — one outline for a stacked column

- Decision: a bucket of a stacked bar chart in which a visible series is partial gets one dashed
  outline, around the whole column, in the axis text color. A lone series' bar is outlined in its
  own color. On lines, only the series SigNoz marked partial at a bucket gets a ring there.
- Rationale: the SigNoz UI outlines each series' bar from the baseline up, which nests as many
  rectangles as the stack has bands. The bucket is partial, not one band of it.

### 2026-12-09 — the footer is two toggles, not two `details` elements

- Decision: "Data table" and "Query" are buttons with `aria-expanded` on one row, and each opens
  its section under the row.
- Rationale: an open `details` element holds its content inside itself, so two on one row cannot
  both open to the full width without one of them jumping to another row.

### 2026-12-09 — a saved color reaches a style only as the browser computed it

- Decision: every saved color goes through `CSS.supports("color", …)` and is then read back as
  the `rgb()` the browser computes.
- Rationale: the text comes from a dashboard, not from this code. A canvas given text that is not
  a color keeps its last color without a word, and text such as `url(…)` must never reach a
  `background`.

### 2026-12-09 — the widget guidance says a threshold draws a line

- Decision: `signoz://dashboard/widgets-instructions` now says that a threshold of a time series
  or bar chart panel is a dashed horizontal line in its color, with its label. It said SigNoz
  colors the threshold label or tints the panel and draws no line. It does not say the y-axis
  reaches the line: a logarithmic axis does not, and neither does one whose threshold SigNoz
  cannot convert.
- Rationale: the old text was wrong, and the view now draws that line. The time series, area
  chart, and bar chart panels of the SigNoz UI all pass `spec.thresholds` to
  `thresholdsDrawHook`, and the saved-panel schema calls `color` "the CSS color of the line".
  The owner asked for the correction in this change.

### 2026-12-09 — the value axis is as wide as its longest label

- Found while checking the renders: at the fixed 64px a label such as `2,000 req/s` lost its
  first characters, before and after this change. The axis now fits its widest label. The charts
  of one view share the widest of their axes, so their plots stay lined up. It is never narrower
  than 64px and never wider than two fifths of the chart. When a unit with no short form would
  not fit, the axis shows the numbers alone and a line under the plot names the unit.

## Reference Links

- SigNoz/signoz at `2c2532a98a`: `frontend/src/lib/getLabelName.ts`,
  `pages/DashboardPage/DashboardContainer/Panels/utils/resolveSeriesLabel.ts`,
  `Panels/utils/evaluateThresholds.ts`, `Panels/kinds/TopListPanel/utils/rowDisplay.ts`,
  `lib/uPlotV2/hooks/useThresholdsDrawHook.ts`, `lib/uPlotV2/hooks/partialPointsDrawHook.ts`,
  `lib/uPlotV2/config/UPlotAxisBuilder.ts`, `lib/uPlotLib/utils/getGridColor.ts`,
  `constants/theme.ts`
- SigNoz/uforge-pod#6515 — the frontend converts rates per minute the wrong way round
- SigNoz/uforge-pod#6514 — publish a chart core package: the series palette and hash, the series
  naming rules, threshold matching, and the draw hooks, all of which this view copies or lacks

## Verification

**Checks**, with Go 1.26.11: `check-fmt`, `lint`, `check-build`, `test-race`, `check-guardrails`,
`check-protocol`, `check-conformance`, `check-e2e-style`, and `check-repo-docs` pass. The view's
type check and its 72 tests pass, and two builds of the page give the same bytes. `check-deps`
fails on this machine from a modified directory in the module cache, as it does on an untouched
checkout.

**The palette.** The validator of the `dataviz` skill, on the surfaces `#ffffff` and `#121317`,
adjacent pairs:

| | Light, with `#8c197c` | Dark, with `#a148b4` |
|---|---|---|
| Lightness band, chroma floor | pass | pass |
| Colorblind separation, worst pair | 11.8 (unchanged) | 10.1 (unchanged) |
| Normal vision, worst pair | 18.9, plum and violet | 15.4, plum and violet |

**In a host.** A local page that hosts the built view through `AppBridge` of
`@modelcontextprotocol/ext-apps` 2.1.0, at 1x and with the pixel ratio forced to 2, light and
dark, with the build before this change beside it. Drawn and looked at: the grid, the rings at
both ends of a line chart and of a 100% area chart, the outline on a stacked bar chart, a
threshold line with its label above and under the line, a threshold in ms on a panel in ns, a
saved series color, eleven series with plum as the eighth, a number on a threshold's background,
a top list with a saved bar color and both threshold formats, a table with a column threshold,
and the footer row. Two defects were found and fixed this way: the marks at the plot's edges were
cut in half, and the value axis cut a long label short.

**Review.** GPT-6.2 Astra at max effort read the uncommitted change against the frontend source
and asked for changes, with eight findings. All eight were checked and fixed:

1. A threshold was placed in the panel's saved unit while the axis used an inferred one, and a
   table column was shown in one unit and compared in another. Fixed: one unit per axis and column.
2. `convertUnit` did not know rate units such as `KiBy/s`, so 5,120 By/s met "above 10 KiBy/s".
   Fixed with the frontend's table; its own `convertValue` gives 5 for that pair, and so does this.
3. A partial flag was kept per bucket, so every series got a ring when one was partial. Fixed:
   per series.
4. A long custom unit could make the value axis wider than the chart. Fixed with the cap above.
5. A pie chart panel with several value columns lost its slice colors, and a label value holding
   `$$` missed its saved color. Fixed: slices are named as `getColName` names them and shown as a
   block in the table, and the placeholder is filled with a replacement string as the frontend
   fills it.
6. A table cell's threshold was explained only in a `title`, and a saved text color could be
   unreadable. Fixed: a line under the table or the bars says it, and the contrast rule above.
7. The e2e test saved the top list's default bar color, so it could not fail, and no threshold
   line carried a unit. Fixed: a color SigNoz would not write by itself, and a unit.
8. The widget guidance promised the y-axis reaches every threshold; a logarithmic axis does not.
   Fixed: the sentence excepts it.

**Second review.** The same reviewer read the fixes and asked for changes again: it ruled one of
the eight fixed and seven partly fixed, and added eleven findings and three weak tests. All were
checked against the code and the frontend source; all were real.

- A panel saved as shares drew its threshold when one series was left and the view drew plain
  values. Fixed: the saved stacking decides.
- A SQL column inherited the unit saved for its query's name. Fixed as `getColumnUnit` does it.
- A threshold in ms was drawn on an axis of `{count}`. Fixed: only a missing unit and `none`
  stand for the chart's unit.
- The axis labels of a chart too narrow for its unit took the panel's saved decimal places; the
  unit note could read "Values are in ." and overflow; charts of one view could have axes of
  different widths. Fixed: the view's own rounding, a note only for a unit that is written out,
  wrapping, and a width the charts share.
- A translucent color and one in `oklch()` passed the contrast check. Fixed: measured on a pixel.
- A table cell's threshold was not tied to the cell, and the note under a top list counted rows
  past the bars drawn. Fixed: each matched cell carries its rule as hidden text and a title, and
  the note covers the rows drawn.
- An ungrouped pie with two value columns is headline numbers, which showed no slice color. Fixed.
- `binBps` and `binbps`: kept and recorded above as a difference, with a test.
- The partial-bucket note stayed after the legend hid the only partial series, and said the
  value "reads low", which is not so for a percentile. Fixed: it follows the legend and says the
  bucket does not compare with a full one.
- The widget guidance still promised the y-axis reaches a threshold. Fixed: the sentence is gone.
- Tests that passed with the bug: the unit comparison (50,495 exceeds 40 with or without
  conversion), the top list's default blue in the fixture, a line threshold's unit of `none`,
  and the table threshold's color missing from the e2e assertion. Fixed.

**Third review.** GPT-6.3 Astra at max effort read the whole change afresh and then the second
round of fixes. It ruled nine of those fixed and two partly fixed, and asked for changes with ten
findings of its own and one that predates the change. All were checked against the code and the
frontend source; all were real, and all are fixed.

- Rates per minute converted the wrong way round, as they do in the frontend's table. Fixed, and
  recorded above as a difference.
- A threshold was described at the panel's rounding: 0.25 read "0", and 10,001 read "10K". Fixed:
  a limit is written with every digit.
- A bucket marked partial with no value put a ring on the series under it in a stack. Fixed: only
  a bucket with a value can be partial.
- A series' identity was built from the labels as shown, so an empty label value and the text
  "(empty)" were one series and shared a saved color. Fixed: from the labels as sent. A label
  named with a whole number is now listed first, as the frontend's object lists it.
- The words for a matched threshold named the threshold's unit when the numbers had been compared
  across units, and wrote a limit saved with `none` as a plain number beside a value in ms.
  Fixed: they say when the numbers were compared as they are, and a limit with no unit is read
  in the value's.
- A comparison the view does not know was applied as "above". Fixed: it colors nothing.
- A translucent saved color filled an area as if it were opaque. Fixed.
- A long threshold label ran over the value axis, and close labels over each other. Fixed.
- The test for `binbps` did not convert it, and one alias was tested against itself. Fixed.
- The README said units convert as they do in SigNoz. Fixed: it says what the view does.
- Already there before the change: a unit named like a property every object has, such as
  `constructor`, was read as a known unit. Fixed with the new helpers that repeated it.

Each new test was run against the code with its fix undone, and failed. The fixes were drawn in
the local host: a long label and two close ones, thresholds of 0.25 and 10,001 on a panel of no
decimal places, a stacked area with one saved color at 8% opacity and one transparent, and a
number in ms against a threshold in bytes.

**Final review.** GPT-6.3 Astra at max effort read the third round of fixes and then the whole
change. It ruled six of those fixes complete and five partly, and asked for changes with ten
findings, and two that predate the change. All ten were checked against the code, the frontend
source, and uPlot's; all were real. Nine are fixed and one is declined.

- A value scaled to its threshold's unit kept floating point's tail, so 0.07 as a ratio was
  "above 7 percent". Fixed: fifteen digits, and two ids of one unit are not scaled at all.
  (The rounding was taken out after the scoped review, below: the value is colored again, as in
  the UI, and the words give both numbers.)
- A bar chart with many buckets drew nothing. uPlot fills a bar too narrow for its outline with
  the outline's color, which is the surface's. This predates the change: the build at `4fa173b3`
  draws 160 buckets in a frame 300px wide as an empty plot. The wider value axis brought it to
  charts that were drawn before. Fixed: the colors go to uPlot per bar. Drawn before and after,
  and the outline of a partial bucket still sits on its column.
- A label value holding `$'` could grow the name SigNoz gives a series to megabytes, as it does
  in the frontend. Fixed: the lookup is given up past 1,024 characters.
- `MBy/s` and the larger data rates, and `{req}/min`, have no factor in the frontend's table.
  Declined at first, as the frontend's own behavior, and left to the owner, who asked for them:
  see below. The words for a value compared as a plain number give both numbers.
- Those words named the limit scaled to its unit beside a value scaled to another, so "50.5 s"
  read as above "500 B". Fixed: the limit unscaled, and both numbers.
- A translucent saved color let the band behind it show through a stacked bar. Fixed.
- Twelve digits wrote 1,000,000,000,001 as 1,000,000,000,000, and a threshold of 1e300 hours
  became an infinite line. Fixed: fifteen digits, and no line for what a number cannot hold.
- With no `__name__` label the frontend reads the label named `undefined`, and it keeps none
  named `__proto__`. Both followed now.
- A threshold's label could sit on a neighboring line, and a cut could split an accented letter.
  Fixed: a label takes the side of its line that is clear of every line and label, or is left to
  the note, and is cut between whole characters.
- Two weak tests: the conversion-noise case converted exactly, and the SQL alias test expected
  no match. Fixed; each new test fails with its fix undone.

Left for later, both older than this change: a tooltip that is open when the legend hides a
series stays until the pointer moves, and a label value that is an object with a `toString`
that is not a function makes the model throw.

**After the final review.** The owner asked for the fifteen units, and they are in the table
(see the differences above). Adding them showed a defect in the fix for the floating-point
tail: rounding every converted value to fifteen digits turned 2^50 bytes into a number ending
in 620. The rounding now applies only within the error of the scaling (and was taken out
altogether after the scoped review, below). Each new unit has a test
that fails when the unit is dropped or given another prefix's factor.

**Scoped review.** The same reviewer read only what changed since the third review, about 400
changed lines, and asked for changes: four blockers, four should-fix, and two nits, all in those
lines. All ten were real, and all are fixed.

- Three blockers came from one fix of the round before, the rounding of a converted value. It
  took a byte above 2 PiB for 2 PiB; it disagreed with the percent a panel shows at full
  precision; and a number too large for the multiplication fell back to comparing plain numbers
  of different units. The rounding is gone: see "a conversion is the frontend's own arithmetic"
  above.
- The words for a value compared as a plain number could read "0.3 against 0.3". Fixed with the
  words for every colored value, which now give both numbers, and every digit of each where
  they differ only past the fourteenth: rounded, or scaled to their units, such a pair reads
  alike or the wrong way round ("1,000 ms is below 1 s"). The words are built in `model.ts`
  now, where tests cover each form of them.
- The bound on a series name turned away names inside it, and built a large array to count with.
  Fixed: the view fills a placeholder with its own code, a character at a time, and stops at
  1,024 characters. It gives the engine's own result in 200,000 random cases. A color is now
  looked up only for the series that are drawn.
- Thousands of thresholds made each redraw slow. Fixed: lines are found by their pixel row, and
  a threshold with no label places none. Drawing 8,000 of them showed the note under the chart
  naming every one; it now names twenty and counts the rest. Timed in the local host with 8,000
  thresholds: a draw took 124 ms and 114 ms before, and 3.4 ms and 1.8 ms now.
- The test for the bound passed with the bound moved or removed. Fixed with names at the limit
  and one past it; every such change now fails a test.
- Claims that went too far, in the README, the plan, and two comments. Corrected.
- Two small ones: a label cut through the two halves of one character, and a legend that names
  `__proto__`. Fixed.

Left for later, in code this slice did not touch: a duration too large to count in nanoseconds
reads as infinite days, and a number of nanoseconds too small for a number reads as zero seconds.

Reopened by this round, for the owner to settle: with the rounding gone, 0.07 as a ratio is
colored as above 7 percent again, and 0.03 a second, which is 1.7999999999999998 a minute in
floating point, as below 1.8 a minute. The view says both numbers in words. The other course is
to scale in exact decimal arithmetic, which is more new code.

These fixes were not reviewed again.

**Not done.**

- The e2e suite was not run: this machine has no `foundryctl`, and the repository's workflows run
  only for PRs into `main`. `test_render_panel.py` now asserts the saved colors, thresholds, and
  bar color it creates come back as saved.
- No production host was exercised. The binary is built for a check in Claude Desktop.
- The rule for a series' name was checked against the frontend's source and against four panels
  of a real workspace that save colors, read without changing anything. Two of the four keys can
  be derived from what the dashboard saves, and the rule gives both: `Min`, the plain legend of a
  grouped metric query in a panel of three, and `shard (12)`, a PromQL legend with its
  placeholder filled. The other two are the same `Min` on a second panel and a key that matches
  no saved query. No saved color for a log or trace query, a formula, a bar chart, or a pie chart
  was found to check.

### Moved onto the rebased stack

The stack under this work was rebased and fixed while the reviews above ran, so they read an
older base. The work is now one commit on the stack's head `a307afc0`, in the single PR that
combines the stack. 23 conflicts in 8 files were resolved by hand:

- A table cell keeps the stack's full counts (`formatTableValue`) with the saved color and the
  threshold words of this work.
- `buildPanel` keeps the stack's ranking before the grid is filled and its Other band for a
  percent chart of more than 50 series, with this work's series identity, per-series partial
  flags, and a saved color looked up only for a drawn series.
- A table column's unit follows the stack's rule (the exact key, then the query's name; an empty
  entry means no unit), read with this work's one column key.
- A percent panel left with one series stays a percent chart, as the stack decided. Its
  thresholds are still left out, and the test says so.
- The view's URI is `chart-v4.html`, one step for the whole PR.

The view's 77 tests and every local check but `check-deps` (a modified shared module cache) pass.
GPT-6.3 Astra then compared the commit before and after the move against both sides and found
nothing lost, duplicated or combined wrongly.

### Made ready to merge

The branch was rebased onto `main` at `93043a9d` with no conflict. Four things changed after that:

- `main` gained a guardrail that lists every top-level parameter of a read-only tool with its
  meaning (SCH-7). The six names of the two render tools are new meanings and were added:
  `queryTool`, `queryArguments`, `title`, `dashboardId`, `panel`, `variables`. `dashboardId` is
  not `id`: `signoz_get_dashboard` reads one dashboard, and `signoz_render_panel` reads one panel
  inside a dashboard, as `signoz_get_trace_details` takes `traceId` beside `spanId`.
- The view applied the font CSS a host sends and painted host style variables with the
  `background` shorthand, so a URL in either made the page fetch it. It no longer applies host
  font CSS, and paints variables with `background-color`. Rendered before and after with URLs in
  both: the page before fetched six, the page after none, across 262 renders.
- A review loop of three rounds with GPT-6.3 Astra found three defects, all fixed and rendered
  before and after: a chart with one time bucket got an axis years wide; areas that are not
  stacked were filled solid and hid other series; a number panel or top list whose query has a
  second aggregation drew and colored both values. The second round approved. Two nits on
  synthetic step metadata were declined: a reported step of zero, and repeated tick labels for a
  five-second bucket on a wide chart.
- A read-only smoke test against a live SigNoz showed a result note naming a dashboard variable
  as a service (`service "$service.name"`). A variable reference is no longer read as a service
  name.

Proof gathered on the rebased branch:

- The view was rendered in headless Chromium in a local MCP Apps host, light at 700 px and dark
  at 360 px, for twelve groups of cases from the fixtures: line charts, partial buckets,
  thresholds and their units, 180-bucket and stacked bars, percent areas with an Other band,
  isolated readings, number, top list, table and pie panels, the keyboard path, and error, empty
  and unreadable results. No page error, no outside request, no horizontal scroll at 360 px.
- Both render tools ran read-only against a live SigNoz from this build: five saved panels
  returned data with their saved colors and thresholds, and a list panel was refused by name.
- The prompt comparison for the corrected threshold guidance, three runs per prompt per build
  against a fake SigNoz: the four prompts that ask for a threshold line went from 0 of 3 to 3 of 3
  each, because the old text made the agent tell the user no line would be drawn; three negative
  prompts stayed at 3 of 3.

After the PR left draft, a bot review raised two points:

- `signoz_render_panel` decoded a dashboard into its own structs, against the rule in
  `docs/testing.md` that a tool needing an upstream type uses the generated one. It now decodes
  through the generated dashboard types. A third review round compared both decoders and found
  supported dashboards read the same.
- When a panel's queries report different bucket widths, the chart uses the narrowest and the
  wider query is drawn as scattered dots. A fix that joined such a series was written and then
  taken out: the third review round showed it filled a stacked band across buckets the series has
  no reading in, and joined across a reading SigNoz returned as NaN. It is a follow-up, to be done
  for unstacked panels only and only when every reading has a value.

Left as follow-ups: a panel whose queries have different bucket widths draws the wider one as
dots; a threshold label can have a data line through it; a table count is shortened
when its column has a written-out unit; a long legend is cut at three rows with no visible
scrollbar; each load raises one content-security-policy report from a library's capability probe,
with nothing fetched.

## Outcome

Shipped in the single PR that combines the chart stack, SigNoz/signoz-mcp-server#510.

- SigNoz/agent-skills needs a companion change: `signoz-explaining-dashboards/SKILL.md` repeats
  the old claim ("a time series colors the threshold label or tints the panel background and
  draws no line") and cites the resource this change corrects. Not made yet.
- No breaking change. The view's resource is `ui://signoz/chart-v4.html`, and `chart-v3.html` is
  no longer registered. No release holds any version of the view: it exists only in the unmerged
  PRs of this stack, so no host can have `chart-v3` cached.
- The before-and-after prompt comparison for the corrected guidance is under "Made ready to
  merge" above.
- Not drawn: axis bounds, log scales, line styles and interpolation (the SigNoz UI's default is a
  spline; the view draws straight segments), and the hashed series palette.
