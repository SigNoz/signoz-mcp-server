// The fixtures are results captured from a live SigNoz through the query tools
// and then sanitized: structure and values are as returned, names are synthetic.
// Each holds the query tool, the arguments sent to it, the JSON of the first
// result block, and the text of the blocks after it.
//
// The panel-* fixtures are results of signoz_render_panel for the dashboard in
// internal/handler/tools/testdata/render_panel_dashboard.json. The tool built
// each one; the SigNoz answer inside it is synthetic, in the captured shape.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { MAX_PANELS, MAX_ROWS, MAX_SERIES_PER_PANEL, buildView, ruleText, singleBucketRange, unitForExpression, verdictText } from "./model.ts";
import type { Paint, ToolInput, ToolResult, View } from "./model.ts";

interface Fixture {
	tool: string;
	arguments: Record<string, unknown>;
	isError: boolean;
	payload: unknown;
	notes: string[];
}

function load(name: string): { input: ToolInput; result: ToolResult } {
	const fixture = JSON.parse(readFileSync(new URL(`./fixtures/${name}.json`, import.meta.url), "utf8")) as Fixture;
	const first = typeof fixture.payload === "string" ? fixture.payload : JSON.stringify(fixture.payload);
	return {
		input: fixture.tool === "signoz_render_panel" ? (fixture.arguments as ToolInput) : { queryTool: fixture.tool, queryArguments: fixture.arguments },
		result: {
			content: [first, ...fixture.notes].map((text) => ({ type: "text", text })),
			isError: fixture.isError,
		},
	};
}

function chart(view: View): Extract<View, { kind: "chart" }> {
	assert.equal(view.kind, "chart");
	return view as Extract<View, { kind: "chart" }>;
}

function scalar(view: View): Extract<View, { kind: "scalar" }> {
	assert.equal(view.kind, "scalar");
	return view as Extract<View, { kind: "scalar" }>;
}

function ascending(values: number[]): boolean {
	return values.every((value, index) => index === 0 || values[index - 1] < value);
}

test("an ungrouped metric is one panel with one series named after the metric", () => {
	const { input, result } = load("01-metrics-time-series-single");
	const view = chart(buildView(input, result));

	assert.equal(view.title, "signoz_calls_total");
	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.equal(panel.series.length, 1);
	assert.equal(panel.series[0].label, "signoz_calls_total");
	assert.deepEqual(panel.groupKeys, []);
	assert.equal(panel.stepSeconds, 60);
	assert.equal(panel.unit, "");
	assert.ok(ascending(panel.times));
	assert.equal(panel.series[0].values.length, panel.times.length);
});

test("a grouped metric draws one series per group, highest average first", () => {
	const { input, result } = load("02-metrics-time-series-grouped");
	const [panel] = chart(buildView(input, result)).panels;

	assert.deepEqual(panel.groupKeys, ["service.name"]);
	assert.equal(panel.series.length, 3);
	const means = panel.series.map((series) => series.mean);
	assert.deepEqual(means, [...means].sort((a, b) => b - a));
	for (const series of panel.series) {
		assert.match(series.label, /-svc$/);
	}
});

test("two aggregations become two panels that share series colors and durations read as time", () => {
	const { input, result } = load("05-traces-time-series-grouped-two-aggregations");
	const view = chart(buildView(input, result));

	assert.deepEqual(
		view.panels.map((panel) => panel.title),
		["count()", "p99(duration_nano)"],
	);
	assert.deepEqual(
		view.panels.map((panel) => panel.unit),
		["", "ns"],
	);
	const expressions = ["", " count() ", "p99(duration_nano)"];
	for (const aggregations of [expressions, JSON.stringify(expressions)]) {
		const normalized = chart(buildView({ ...input, queryArguments: { aggregations } }, result));
		assert.deepEqual(normalized.panels, view.panels);
	}
	// Each service is one entity: it keeps one color slot in both panels.
	assert.equal(view.colorOrder.length, 3);
	for (const panel of view.panels) {
		assert.deepEqual([...panel.series.map((series) => series.key)].sort(), [...view.colorOrder].sort());
	}
});

test("points that arrive newest first are drawn oldest first", () => {
	const { input, result } = load("06-logs-time-series-count");
	const [panel] = chart(buildView(input, result)).panels;

	assert.ok(ascending(panel.times));
	assert.equal(panel.series[0].label, "count()");
});

test("a bucket SigNoz marked partial stays marked at its place on the time axis", () => {
	const { input, result } = load("02-metrics-time-series-grouped");
	const [panel] = chart(buildView(input, result)).panels;

	// query_metrics flags the bucket that starts before the window.
	assert.equal(panel.partial[0], true);
	assert.equal(panel.partial.filter(Boolean).length, 1);
});

test("a formula call draws its inputs and the formula, each named from the request", () => {
	const { input, result } = load("09-builder-formula-time-series");
	const view = chart(buildView(input, result));

	// The result lists B, F1, A; the view orders them by query name.
	assert.deepEqual(
		view.panels.map((panel) => `${panel.id} ${panel.title}`),
		["A:0 countIf(has_error = true)", "B:0 count()", "F1:0 A / B"],
	);
	for (const panel of view.panels) {
		assert.ok(ascending(panel.times));
	}
});

test("a metric named F is an input when the server assigns the formula to B", () => {
	const results = [["A", 1], ["F", 4], ["B", 0.25]].map(([queryName, value]) => ({
		queryName,
		aggregations: [{ index: 0, series: [{ values: [{ timestamp: 1000, value }] }] }],
	}));
	const result = { structuredContent: { data: { type: "time_series", data: { results } } } };
	const inputs = [{ name: "F", metricName: "requests" }];
	for (const formulaQueries of [inputs, JSON.stringify(inputs)]) {
		const queryArguments = { metricName: "errors", formula: "A / F", formulaQueries };
		const { panels } = chart(buildView({ queryTool: "signoz_query_metrics", queryArguments }, result));
		assert.deepEqual(panels.map((panel) => [panel.title, panel.series[0].values[0]]), [
			["A · errors", 1], ["A / F", 0.25], ["F · requests", 4],
		]);
	}
});

test("the caller's title wins over the derived one", () => {
	const { input, result } = load("01-metrics-time-series-single");
	const view = buildView({ ...input, title: "  Checkout calls  " }, result);

	assert.equal(view.title, "Checkout calls");
});

test("a query that matched nothing is an empty view that keeps the SigNoz warning", () => {
	const { input, result } = load("07-empty-logs-time-series-warning");
	const view = buildView(input, result);

	assert.equal(view.kind, "empty");
	assert.ok(view.kind === "empty" && view.warnings.some((warning) => warning.includes("not found in metadata")));

	for (const name of ["07-empty-traces-time-series", "07-empty-metrics-time-series"]) {
		const empty = load(name);
		assert.equal(buildView(empty.input, empty.result).kind, "empty", name);
	}
});

test("the blocks after the result are kept as notes", () => {
	const { input, result } = load("10-metrics-time-series-with-note");
	const view = chart(buildView(input, result));

	assert.ok(view.notes.some((note) => note.startsWith("note: signoz_calls_total counts every span")));
	assert.ok(view.notes.some((note) => note.startsWith("[Decisions applied]")));
});

test("a failed call shows the error text instead of a chart", () => {
	const { input, result } = load("08-error-traces-bogus-request-type");
	const view = buildView(input, result);

	assert.equal(view.kind, "error");
	assert.ok(view.kind === "error" && view.message.includes('"requestType" "bogus" is invalid'));
});

test("one ungrouped value is a headline number over the window the tool queried", () => {
	const { input, result } = load("11-logs-scalar-single");
	const view = scalar(buildView(input, result));

	assert.equal(view.title, "count()");
	assert.deepEqual(view.window, { startMs: 1796678976457, endMs: 1796679876457 });
	assert.equal(view.sections.length, 1);
	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(section.columns, [{ label: "count()", role: "value", unit: "", decimals: null }]);
	assert.deepEqual(section.rows, [[58195253]]);
});

test("one value per group is a bar per row, in the order SigNoz returned the rows", () => {
	const traces = load("04-traces-scalar-grouped");
	const [byService] = scalar(buildView(traces.input, traces.result)).sections;

	assert.equal(byService.form, "bars");
	assert.equal(byService.title, "count() by service.name");
	assert.deepEqual(
		byService.columns.map((column) => `${column.role} ${column.label}`),
		["group service.name", "value count()"],
	);
	assert.deepEqual(
		byService.rows.map((row) => row[0]),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
	assert.ok(byService.rows.every((row) => typeof row[1] === "number"));

	const metrics = load("03-metrics-scalar-grouped");
	const [byMetric] = scalar(buildView(metrics.input, metrics.result)).sections;
	assert.equal(byMetric.form, "bars");
	assert.equal(byMetric.title, "signoz_calls_total by service.name");
});

test("a scalar formula call is one section per query, named from the request", () => {
	const { input, result } = load("09-builder-formula-scalar");
	const view = scalar(buildView(input, result));

	assert.deepEqual(
		view.sections.map((section) => `${section.id} ${section.form} ${section.title}`),
		["A bars countIf(has_error = true) by service.name", "B bars count() by service.name", "F1 bars A / B by service.name"],
	);
	// The builder request carries its own bounds, and its result has no window note.
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576880000 });
});

test("the scalar ratio is attached to the formula and not its input F", () => {
	const queryArguments = { metricName: "errors", formula: "A / F", formulaQueries: [{ name: "F", metricName: "requests" }] };
	const results = [["B", 0.25], ["F", 4]].map(([queryName, value]) => ({
		queryName, columns: [{ queryName, columnType: "aggregation", name: "__result" }], data: [[value]],
	}));
	const result = { structuredContent: { data: { type: "scalar", data: { results } } } };
	const view = scalar(buildView({ queryTool: "signoz_query_metrics", queryArguments }, result));
	assert.deepEqual(view.sections.map((s) => [s.title, s.rows[0][0]]), [["A / F", 0.25], ["F · requests", 4]]);
});

test("queries SigNoz merged into one table keep a column per aggregation and a gap where a query has no row", () => {
	const { input, result } = load("12-builder-scalar-merged-table");
	const [table] = scalar(buildView(input, result)).sections;

	assert.equal(table.form, "table");
	assert.deepEqual(
		table.columns.map((column) => `${column.label} [${column.unit}]`),
		["service.name []", "count() (A) []", "p99(duration_nano) [ns]", "count() (B) []"],
	);
	// SigNoz writes "n/a" where a query returned no row for the group.
	assert.deepEqual(table.rows[0], ["checkout-svc", 47344161, 184812046.14, null]);
	assert.deepEqual(table.rows[4], ["billing-svc", null, null, 2048]);
	assert.equal(table.totalRows, 7);
});

// SigNoz results in the shapes the fixtures do not cover, built by hand.
function scalarResult(columns: [name: string, type: "group" | "aggregation", index?: number][], rows: unknown[][]): ToolResult {
	const payload = {
		status: "success",
		data: {
			type: "scalar",
			data: {
				results: [
					{
						queryName: "A",
						columns: columns.map(([name, columnType, aggregationIndex = 0]) => ({ name, queryName: "A", aggregationIndex, columnType })),
						data: rows,
					},
				],
			},
		},
	};
	return { content: [{ type: "text", text: JSON.stringify(payload) }] };
}

test("a scalar query that matched nothing is an empty view, with or without its columns", () => {
	for (const name of ["07-empty-traces-scalar", "07-empty-metrics-scalar"]) {
		const { input, result } = load(name);
		assert.equal(buildView(input, result).kind, "empty", name);
	}
	// A grouped traces query that matches nothing still names its columns.
	const named = scalarResult([["service.name", "group"], ["__result_0", "aggregation"]], []);
	assert.equal(buildView({ queryTool: "signoz_aggregate_traces", queryArguments: { aggregations: "count()" } }, named).kind, "empty");
});


test("a few ungrouped values are headline numbers, each named after its aggregation", () => {
	const input: ToolInput = { queryTool: "signoz_aggregate_traces", queryArguments: { aggregations: JSON.stringify(["", "count()", "p99(duration_nano)"]), timeRange: "6h" } };
	const view = scalar(buildView(input, scalarResult([["__result_0", "aggregation", 0], ["__result_1", "aggregation", 1]], [[1200, 6.3e9]])));

	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(
		section.columns.map((column) => `${column.label} [${column.unit}]`),
		["count() []", "p99(duration_nano) [ns]"],
	);
	// No tool note and no bounds in the arguments: the window is the range the caller asked for.
	assert.deepEqual(view.window, { last: "6h" });
});

test("grouped rows with a negative value go to the table, because bars grow from zero", () => {
	const input: ToolInput = { queryTool: "signoz_aggregate_logs", queryArguments: { aggregations: "count()" } };
	const columns: Parameters<typeof scalarResult>[0] = [["service.name", "group"], ["__result_0", "aggregation"]];

	assert.equal(scalar(buildView(input, scalarResult(columns, [["a", 5], ["b", -2]]))).sections[0].form, "table");
	assert.equal(scalar(buildView(input, scalarResult(columns, [["a", 5], ["b", 0]]))).sections[0].form, "bars");
});

test("a SQL alias names its column, and a group with no value is labeled as empty", () => {
	const input: ToolInput = { queryTool: "signoz_execute_builder_query", queryArguments: { query: { compositeQuery: { queries: [{ type: "clickhouse_sql", spec: { name: "A", query: "SELECT ..." } }] } } } };
	const view = scalar(buildView(input, scalarResult([["region", "group"], ["requests", "aggregation"]], [[null, 7], ["", 3]])));

	const [section] = view.sections;
	assert.deepEqual(
		section.columns.map((column) => column.label),
		["region", "requests"],
	);
	assert.deepEqual(section.rows, [["(empty)", 7], ["(empty)", 3]]);
});

test("a section keeps its first rows and reports how many the query returned", () => {
	const rows = Array.from({ length: MAX_ROWS + 50 }, (_, index) => [`service-${index}`, index]);
	const view = scalar(buildView({ queryTool: "signoz_aggregate_logs", queryArguments: { aggregations: "count()" } }, scalarResult([["service.name", "group"], ["__result_0", "aggregation"]], rows)));

	const [section] = view.sections;
	assert.equal(section.rows.length, MAX_ROWS);
	assert.equal(section.totalRows, MAX_ROWS + 50);
	assert.equal(section.rows[0][0], "service-0");
});

test("a result type the view does not draw says which it is", () => {
	const view = buildView({}, { content: [{ type: "text", text: JSON.stringify({ status: "success", data: { type: "raw", data: { results: [] } } }) }] });

	assert.equal(view.kind, "unsupported");
	assert.ok(view.kind === "unsupported" && view.message.includes("raw"));
});

test("a result that is not the query envelope does not throw", () => {
	for (const content of [undefined, [], [{ type: "text", text: "not json" }], [{ type: "text", text: "[1,2]" }], [{ type: "image" }]]) {
		assert.equal(buildView(undefined, { content }).kind, "unsupported");
	}
});

test("malformed points and labels are skipped, not drawn as zero", () => {
	const envelope = {
		data: {
			type: "time_series",
			data: {
				results: [
					{
						queryName: "A",
						aggregations: [
							{
								index: 0,
								series: [
									{
										labels: [{ key: { name: "host" }, value: "" }, "junk"],
										values: [{ timestamp: 2000, value: "NaN" }, { timestamp: 1000, value: "7.5" }, { value: 3 }, null, { timestamp: 3000, value: null }],
									},
								],
							},
						],
					},
				],
			},
		},
	};
	const [panel] = chart(buildView({}, { content: [{ type: "text", text: JSON.stringify(envelope) }] })).panels;

	assert.deepEqual(panel.times, [1, 2, 3]);
	assert.deepEqual(panel.series[0].values, [7.5, null, null]);
	assert.equal(panel.series[0].label, "(empty)");
});

function sparse(timestamps: number[], stepSeconds?: number): string {
	return JSON.stringify({
		data: {
			type: "time_series",
			meta: stepSeconds === undefined ? {} : { stepIntervals: { A: stepSeconds } },
			data: {
				results: [
					{
						queryName: "A",
						aggregations: [{ index: 0, series: [{ values: timestamps.map((timestamp) => ({ timestamp, value: 1 })) }] }],
					},
				],
			},
		},
	});
}

test("a bucket SigNoz left out is a gap, not a line drawn across it", () => {
	// Errors in three scattered one-minute buckets.
	const text = sparse([60_000, 300_000, 360_000], 60);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [60, 120, 180, 240, 300, 360]);
	assert.deepEqual(panel.series[0].values, [1, null, null, null, 1, 1]);
});

test("without a reported bucket width the smallest spacing sets the grid", () => {
	const text = sparse([0, 30_000, 120_000]);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [0, 30, 60, 90, 120]);
});

test("timestamps that are off the reported grid are drawn as returned", () => {
	const text = sparse([0, 61_000, 180_000], 60);
	const [panel] = chart(buildView({}, { content: [{ type: "text", text }] })).panels;

	assert.deepEqual(panel.times, [0, 61, 180]);
});

test("a panel keeps its highest series and reports how many the query returned", () => {
	const series = Array.from({ length: MAX_SERIES_PER_PANEL + 25 }, (_, index) => ({
		labels: [{ key: { name: "pod" }, value: `pod-${index}` }],
		values: [{ timestamp: 1000, value: index, partial: index === 0 }],
	}));
	const results = Array.from({ length: MAX_PANELS + 2 }, (_, index) => ({
		queryName: `Q${index}`,
		aggregations: [{ index: 0, series }],
	}));
	results.reverse();
	const text = JSON.stringify({ data: { type: "time_series", data: { results } } });
	const view = chart(buildView({}, { content: [{ type: "text", text }] }));

	assert.equal(view.panels.length, MAX_PANELS);
	assert.equal(view.omittedPanels, 2);
	const [panel] = view.panels;
	assert.equal(panel.title, "Q0");
	assert.deepEqual(panel.partial, [false]);
	assert.equal(panel.series.length, MAX_SERIES_PER_PANEL);
	assert.equal(panel.totalSeries, MAX_SERIES_PER_PANEL + 25);
	assert.equal(panel.series[0].label, `pod-${MAX_SERIES_PER_PANEL + 24}`);
});

test("only a value aggregate over duration_nano reads as a duration", () => {
	for (const expression of ["p99(duration_nano)", "avg(duration_nano)", " P50( duration_nano ) ", "sum(duration_nano)"]) {
		assert.equal(unitForExpression(expression), "ns", expression);
	}
	for (const expression of ["count()", "count(duration_nano)", "rate(duration_nano)", "p99(http.server.duration)", "A / B", ""]) {
		assert.equal(unitForExpression(expression), "", expression);
	}
});

// signoz_render_panel: the saved panel decides the title, the unit, and the marks.

test("a saved time series panel is one chart under the panel's title and the dashboard's name", () => {
	const { input, result } = load("13-panel-time-series-grouped");
	const view = chart(buildView(input, result));

	assert.equal(view.title, "Request rate");
	assert.equal(view.context, "Checkout overview");
	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.equal(panel.mark, "line");
	assert.equal(panel.stack, "none");
	// The panel saves its unit and decimal places; the expression implies neither.
	assert.equal(panel.unit, "reqps");
	assert.equal(panel.decimals, 1);
	assert.deepEqual(panel.groupKeys, ["service.name"]);
	assert.deepEqual(
		panel.series.map((series) => series.label),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
	// The disclosure shows the request that ran, which the call's arguments do not hold.
	assert.ok(view.details.some((line) => line.includes('"requestType": "time_series"')));
	assert.ok(view.details.some((line) => line.includes("Request rate (TimeSeriesPanel)")));
});

test("the queries of a saved panel share one chart, each series named by its legend", () => {
	const { input, result } = load("14-panel-time-series-three-queries");
	const view = chart(buildView(input, result));

	assert.equal(view.panels.length, 1);
	const [panel] = view.panels;
	assert.deepEqual(
		panel.series.map((series) => series.label).sort(),
		["p50", "p90", "p99"],
	);
	assert.equal(panel.unit, "ns");
	assert.equal(new Set(view.colorOrder).size, 3);

	const plain = withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = { unit: "" }));
	assert.equal(chart(plain).panels[0].unit, "");
	const inferred = withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = {}));
	assert.equal(chart(inferred).panels[0].unit, "ns");
});

test("a stacked bar chart panel is bars that stack", () => {
	const { input, result } = load("15-panel-bar-chart-stacked");
	const [panel] = chart(buildView(input, result)).panels;

	assert.equal(panel.mark, "bars");
	assert.equal(panel.stack, "normal");
	assert.equal(panel.series.length, 3);
	assert.deepEqual(panel.remarks, []);
});

test("an area chart panel keeps its saved stacking", () => {
	const { input, result } = load("16-panel-area-chart-percent");
	const [panel] = chart(buildView(input, result)).panels;

	assert.equal(panel.mark, "area");
	assert.equal(panel.stack, "percent");

	const filtered = withPanel("16-panel-area-chart-percent", (payload) => {
		payload.result.data.data.results[0].aggregations[0].series.length = 1;
	});
	assert.equal(chart(filtered).panels[0].stack, "percent");
});

test("a capped percent chart keeps every series in the bucket total", () => {
	const { input, result } = load("16-panel-area-chart-percent");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	const count = MAX_SERIES_PER_PANEL * 2;
	const aggregation = payload.result.data.data.results[0].aggregations[0];
	aggregation.series = Array.from({ length: count }, (_, index) => ({
		labels: [{ key: { name: "service.name" }, value: `service-${index}` }],
		values: [{ timestamp: 0, value: 1 }],
	}));
	// Only the lowest-ranked series has a reading after the gap.
	aggregation.series.at(-1).values.push({ timestamp: 120_000, value: 0, partial: true });

	const [panel] = chart(buildView(input, { structuredContent: payload })).panels;
	const total = panel.series.reduce((sum, series) => sum + (series.values[0] ?? 0), 0);
	assert.equal(total, count);
	assert.equal(panel.series.length, MAX_SERIES_PER_PANEL);
	assert.deepEqual(panel.series.at(-1)?.values, [count - MAX_SERIES_PER_PANEL + 1, null, 0]);
	assert.deepEqual(panel.partial, [false, false, true]);
});

// A panel result with its options changed, for the saved settings the fixtures do not cover.
function withPanel(name: string, change: (payload: { panel: { kind: string; title: string; options: Record<string, unknown> }; result: { data: { data: { results: { aggregations: { series: { values: { value: number }[] }[] }[] }[] } } } }) => void): View {
	const { input, result } = load(name);
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	change(payload);
	return buildView(input, { ...result, content: [{ type: "text", text: JSON.stringify(payload) }] });
}

test("an unstacked bar chart panel with several series is drawn as lines and says so", () => {
	const view = chart(withPanel("15-panel-bar-chart-stacked", (payload) => (payload.panel.options.visualization = { stackedBarChart: false })));
	const [panel] = view.panels;

	assert.equal(panel.mark, "line");
	assert.equal(panel.stack, "none");
	assert.match(panel.remarks[0], /not stacked, so its 3 series are drawn as lines/);
});

test("a stack with a value below zero is drawn unstacked and says so", () => {
	const view = chart(withPanel("16-panel-area-chart-percent", (payload) => (payload.result.data.data.results[0].aggregations[0].series[0].values[0].value = -5)));
	const [panel] = view.panels;

	assert.equal(panel.stack, "none");
	assert.match(panel.remarks[0], /below zero/);
});

test("a panel with no title is named after what its query computes", () => {
	const view = chart(withPanel("13-panel-time-series-grouped", (payload) => (payload.panel.title = "")));

	assert.equal(view.title, "rate()");
});

test("a saved number panel is a headline number with the panel's decimal places", () => {
	const { input, result } = load("17-panel-number");
	const view = scalar(buildView(input, result));

	assert.equal(view.title, "Errors");
	assert.equal(view.context, "Checkout overview");
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576580000 });
	const [section] = view.sections;
	assert.equal(section.form, "stat");
	assert.deepEqual(section.columns, [{ label: "count()", role: "value", unit: "", decimals: 0 }]);

	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	payload.query.compositeQuery.queries[0].spec.aggregations[0].expression = "p99(duration_nano)";
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "");
	delete payload.panel.options.formatting.unit;
	assert.equal(scalar(buildView(input, { structuredContent: payload })).sections[0].columns[0].unit, "ns");
});

test("a saved top list panel is a bar per row in the order the query ranked them", () => {
	const { input, result } = load("18-panel-top-list");
	const [section] = scalar(buildView(input, result)).sections;

	assert.equal(section.form, "bars");
	assert.deepEqual(
		section.rows.map((row) => row[0]),
		["checkout-svc", "cart-svc", "payment-svc"],
	);
});

test("a number panel and a top list draw and color their first value only", () => {
	// A second aggregation of the query, which SigNoz ignores on both panels.
	const second = (payload: Parameters<Parameters<typeof withPanel>[1]>[0]): void => {
		const table = payload.result.data.data.results[0] as unknown as { columns: Record<string, unknown>[]; data: unknown[][] };
		const value = table.columns.findIndex((column) => column.columnType === "aggregation");
		table.columns.push({ ...table.columns[value], name: "__result_1", aggregationIndex: 1 });
		table.data = table.data.map((row) => [...row, 999_999]);
		payload.panel.options.thresholds = [{ value: 0, color: "red", operator: "above", format: "text" }];
	};

	const [number] = scalar(withPanel("17-panel-number", second)).sections;
	assert.equal(number.form, "stat");
	assert.equal(number.rows.flat().includes(999_999), false);
	assert.equal(number.paints.flat().filter((paint) => paint !== null).length, 1);
	assert.match(number.remarks.join(" "), /One other value of its query is in the result and not drawn/);

	const [top] = scalar(withPanel("18-panel-top-list", second)).sections;
	assert.equal(top.form, "bars");
	assert.equal(top.rows.flat().includes(999_999), false);

	// A table panel has a column for every value.
	const [table] = scalar(
		withPanel("18-panel-top-list", (payload) => {
			second(payload);
			payload.panel.kind = "signoz/TablePanel";
		}),
	).sections;
	assert.equal(table.rows.flat().includes(999_999), true);
	assert.deepEqual(table.remarks, []);
});

test("a chart with one bucket spans that bucket", () => {
	assert.deepEqual(singleBucketRange([1_800_000_000], 60), [1_799_999_970, 1_800_000_030]);
	assert.equal(singleBucketRange([1_800_000_000, 1_800_000_060], 60), null);
});

test("a saved table panel stays a table, with each column's legend and unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const [section] = scalar(buildView(input, result)).sections;

	assert.equal(section.form, "table");
	assert.deepEqual(
		section.columns.map((column) => `${column.label} [${column.unit}] ${column.decimals}`),
		["service.name [] null", "Requests [] 2", "p99 [ns] 2"],
	);

	// A single aggregation uses the query name even if an old expression key remains.
	const plain = scalar(withPanel("19-panel-table-merged", (payload) => {
		payload.panel.options.formatting = { columnUnits: { B: "", "B.p99(duration_nano)": "ms" } };
	}));
	assert.equal(plain.sections[0].columns[2].unit, "");

	// One group column and one value column would be bars anywhere else.
	const narrow = scalar(withPanel("18-panel-top-list", (payload) => (payload.panel.kind = "signoz/TablePanel")));
	assert.equal(narrow.sections[0].form, "table");
});

test("a table's expression unit overrides its query default, including an explicit no unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	const spec = payload.query.compositeQuery.queries[0].spec;
	spec.aggregations = [{ expression: "p50(duration_nano)" }, { expression: "p99(duration_nano)", alias: "Latency" }];
	payload.query.compositeQuery.queries.length = 1;
	Object.assign(payload.result.data.data.results[0].columns[2], { queryName: "A", aggregationIndex: 1, name: "__result_1" });
	for (const unit of ["ms", "", "none"]) {
		payload.panel.options.formatting.columnUnits = { A: "s", "A.p99(duration_nano)": unit };
		const [section] = scalar(buildView(input, { structuredContent: payload })).sections;
		assert.equal(section.columns[1].unit, "s");
		assert.equal(section.columns[2].unit, unit);
		assert.equal(section.columns[2].label, "Latency");
	}
});

test("a saved SQL table uses each result alias, even when its query has a legend and a unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const payload = JSON.parse((result.content as { text: string }[])[0].text);
	payload.query.compositeQuery.queries = [{ type: "clickhouse_sql", spec: { name: "A", legend: "Summary" } }];
	const { columns } = payload.result.data.data.results[0];
	columns[1].name = "requests";
	Object.assign(columns[2], { name: "latency", queryName: "A" });
	payload.panel.options.formatting.columnUnits = { A: "s", latency: "ns" };
	const [section] = scalar(buildView(input, { structuredContent: payload })).sections;
	assert.deepEqual(section.columns.slice(1).map(({ label, unit }) => [label, unit]), [["requests", ""], ["latency", "ns"]]);
});

// What a panel saves beyond its query: colors and thresholds.

// The payload with its queries open to change, for the cases where the name SigNoz gives a series depends on them.
type Queries = { query: { compositeQuery: { queries: { spec: Record<string, unknown> }[] } } };

function saved(name: string): View {
	const { input, result } = load(name);
	return buildView(input, result);
}

test("a series takes the color its panel saved under the name SigNoz shows for it", () => {
	// One grouped query with no legend: SigNoz names the series {key="value"}.
	const grouped = chart(saved("13-panel-time-series-grouped"));
	assert.deepEqual(
		grouped.panels[0].series.map((series) => [series.label, series.color]),
		[
			["checkout-svc", null],
			["cart-svc", "#eccd03"],
			["payment-svc", null],
		],
	);

	// Several queries with no grouping: SigNoz names each series by its query's legend.
	const queries = chart(saved("14-panel-time-series-three-queries"));
	assert.deepEqual(Object.fromEntries(queries.panels[0].series.map((series) => [series.label, series.color])), { p50: null, p90: null, p99: "#b44be1" });

	// A legend with a placeholder: SigNoz fills it in, and the color is saved under the result.
	const legend = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			(payload as unknown as Queries).query.compositeQuery.queries[0].spec.legend = "{{service.name}}";
			payload.panel.options.legend = { customColors: { "payment-svc": "teal", '{service.name="cart-svc"}': "#eccd03" } };
		}),
	);
	assert.deepEqual(Object.fromEntries(legend.panels[0].series.map((series) => [series.label, series.color])), { "checkout-svc": null, "cart-svc": null, "payment-svc": "teal" });

	// SigNoz fills a placeholder with a replacement string, so "$$" in a value names the series "$".
	const dollars = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const data = payload as unknown as Queries & { result: { data: { data: { results: { aggregations: { series: { labels: { value: string }[] }[] }[] }[] } } } };
			data.query.compositeQuery.queries[0].spec.legend = "{{service.name}}";
			data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = "$$";
			payload.panel.options.legend = { customColors: { $: "#445566" } };
		}),
	);
	assert.equal(dollars.panels[0].series.find((series) => series.label === "$$")?.color, "#445566");

	// A grouped query with two aggregations: SigNoz puts the aggregation before the name.
	const two = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			(payload as unknown as Queries).query.compositeQuery.queries[0].spec.aggregations = [{ expression: "rate()" }, { expression: "count()" }];
			payload.panel.options.legend = { customColors: { 'rate()-{service.name="cart-svc"}': "#112233" } };
		}),
	);
	assert.equal(two.panels[0].series.find((series) => series.label === "cart-svc")?.color, "#112233");

	type Labels = { result: { data: { data: { results: { aggregations: { series: { labels: { key: { name: string }; value: string }[] }[] }[] }[] } } } };

	// An empty label value and the text "(empty)" read alike here, and are two series with a color each.
	const alike = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[0].labels[0].value = "";
			series[1].labels[0].value = "(empty)";
			payload.panel.options.legend = { customColors: { '{service.name=""}': "#111111", '{service.name="(empty)"}': "#222222" } };
		}),
	);
	const twins = alike.panels[0].series.filter((series) => series.label === "(empty)");
	assert.notEqual(twins[0].key, twins[1].key);
	assert.deepEqual(twins.map((series) => series.color).sort(), ["#111111", "#222222"]);

	// SigNoz reads the labels off an object, which lists a whole-number name before the others.
	const numbered = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[1].labels = [
				{ key: { name: "zone" }, value: "west" },
				{ key: { name: "1" }, value: "x" },
			];
			payload.panel.options.legend = { customColors: { '{1="x",zone="west"}': "#333333" } };
		}),
	);
	assert.equal(numbered.panels[0].series.find((series) => series.label === "west, x")?.color, "#333333");

	// With no __name__ label, SigNoz puts the label named "undefined" before the braces, and it keeps none named "__proto__".
	const quirks = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const { series } = (payload as unknown as Labels).result.data.data.results[0].aggregations[0];
			series[0].labels.push({ key: { name: "undefined" }, value: "x" });
			series[1].labels.unshift({ key: { name: "__proto__" }, value: "y" });
			payload.panel.options.legend = { customColors: { 'x{service.name="checkout-svc",undefined="x"}': "#444444", '{service.name="cart-svc"}': "#555555" } };
		}),
	);
	assert.deepEqual(
		quirks.panels[0].series.map((series) => series.color),
		["#444444", "#555555", null],
	);

	// "$'" in a value is the rest of the name, as SigNoz's own replace has it.
	const rest = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const data = payload as unknown as Queries & Labels;
			data.query.compositeQuery.queries[0].spec.legend = "{{service.name}} here";
			data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = "$'";
			payload.panel.options.legend = { customColors: { " here here": "#666666" } };
		}),
	);
	assert.equal(rest.panels[0].series.find((series) => series.label === "$' here")?.color, "#666666");

	// The color of the series whose label value is `value`, on a panel with this legend and these saved colors.
	const named = (legend: string, value: string, customColors: Record<string, string>): string | null | undefined =>
		chart(
			withPanel("13-panel-time-series-grouped", (payload) => {
				const data = payload as unknown as Queries & Labels;
				data.query.compositeQuery.queries[0].spec.legend = legend;
				data.result.data.data.results[0].aggregations[0].series[1].labels[0].value = value;
				payload.panel.options.legend = { customColors };
			}),
		).panels[0].series[1].color;

	// A name of 1,024 characters is looked up, and one of 1,025 is given up, though a color is saved under it.
	assert.equal(named("{{service.name}}", "x".repeat(1024), { ["x".repeat(1024)]: "#777777" }), "#777777");
	assert.equal(named("ab{{service.name}}", "x".repeat(1023), { [`ab${"x".repeat(1023)}`]: "#777777" }), null);
	// "$'" 61 times over fills in nothing 61 times: the name is "cart", well inside the limit.
	assert.equal(named("{{service.name}}", `${"$'".repeat(61)}cart`, { cart: "#888888" }), "#888888");
	// "$&" is the placeholder itself and "$`" the name before it.
	assert.equal(named("a-{{service.name}}", "$&|$`", { "a-{{service.name}}|a-": "#999999" }), "#999999");
	// Forty placeholders, each tripling the name, would make one of a quintillion characters: given up at once.
	assert.equal(named("{{service.name}}".repeat(40), "$'$'", { anything: "#aaaaaa" }), null);
	// A key the series lacks reads "undefined", or what every object has under that name.
	assert.equal(named("{{missing}} {{__proto__}} {{service.name}}", "cart-svc", { "undefined [object Object] cart-svc": "#bbbbbb" }), "#bbbbbb");
});

test("a saved threshold is a line at its value in the panel's unit", () => {
	const [rate] = chart(saved("13-panel-time-series-grouped")).panels;
	assert.deepEqual(rate.thresholds, [{ value: 2500, label: "Capacity", color: "#F1575F" }]);

	// Saved as 300 ms on a panel in nanoseconds.
	const [latency] = chart(saved("14-panel-time-series-three-queries")).panels;
	assert.deepEqual(latency.thresholds, [{ value: 300_000_000, label: "SLO", color: "#F1575F" }]);

	// The panel saves no unit and its queries imply nanoseconds: 300 ms is still 300 ms on that axis.
	const [inferred] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.formatting = {}))).panels;
	assert.equal(inferred.unit, "ns");
	assert.deepEqual(inferred.thresholds, [{ value: 300_000_000, label: "SLO", color: "#F1575F" }]);

	// The panel editor saves "none" when nobody chose a unit: the value is in the panel's unit.
	const [unitless] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 250_000_000, unit: "none", color: "Red", label: "" }]))).panels;
	assert.deepEqual(unitless.thresholds, [{ value: 250_000_000, label: "", color: "Red" }]);
	assert.deepEqual(unitless.remarks, []);

	// 60 a minute is 1 a second. SigNoz's own table has it the other way round, at 3,600 a second.
	const [minute] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "{count}/s" };
			payload.panel.options.thresholds = [{ value: 60, unit: "{count}/min", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(minute.thresholds, [{ value: 1, label: "", color: "red" }]);

	// 10 MB a second on an axis of bytes a second. SigNoz has no factor for MBy/s and draws this line at zero.
	const [mega] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "MBy/s", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(mega.thresholds, [{ value: 10_000_000, label: "", color: "red" }]);
});

test("a threshold the chart cannot place is left out, and the chart says so", () => {
	// Bytes on a panel of durations.
	const [bytes] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 5, unit: "By", color: "red", label: "Size" }]))).panels;
	assert.deepEqual(bytes.thresholds, []);
	assert.match(bytes.remarks.join(" "), /One threshold is left out/);

	// A panel saved as shares has thresholds in shares, which have no place on the chart's own scale.
	const [shares] = chart(withPanel("16-panel-area-chart-percent", (payload) => (payload.panel.options.thresholds = [{ value: 80, color: "red", label: "Peak" }]))).panels;
	assert.equal(shares.stack, "percent");
	assert.deepEqual(shares.thresholds, []);
	assert.match(shares.remarks.join(" "), /threshold is not drawn/);

	// The same panel filtered down to one series is still drawn as shares, and still draws no threshold.
	const [alone] = chart(
		withPanel("16-panel-area-chart-percent", (payload) => {
			payload.panel.options.thresholds = [{ value: 80, color: "red", label: "Peak" }];
			const [aggregation] = payload.result.data.data.results[0].aggregations;
			aggregation.series = aggregation.series.slice(0, 1);
		}),
	).panels;
	assert.equal(alone.stack, "percent");
	assert.deepEqual(alone.thresholds, []);

	// A count is not a duration: a threshold in ms has no place on an axis of {count}.
	const [counts] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			payload.panel.options.formatting = { unit: "{count}" };
			payload.panel.options.thresholds = [{ value: 5, unit: "ms", color: "red", label: "Slow" }];
		}),
	).panels;
	assert.deepEqual(counts.thresholds, []);
	assert.match(counts.remarks.join(" "), /One threshold is left out/);

	// 1e300 hours in nanoseconds is more than a number holds: no line, where an infinite one would break the axis.
	const [huge] = chart(withPanel("14-panel-time-series-three-queries", (payload) => (payload.panel.options.thresholds = [{ value: 1e300, unit: "h", color: "red", label: "" }]))).panels;
	assert.deepEqual(huge.thresholds, []);
	assert.match(huge.remarks.join(" "), /One threshold is left out/);

	// The same threshold on an axis of days is a number, and is drawn.
	const [days] = chart(
		withPanel("14-panel-time-series-three-queries", (payload) => {
			payload.panel.options.formatting = { unit: "d" };
			payload.panel.options.thresholds = [{ value: 1e300, unit: "h", color: "red", label: "" }];
		}),
	).panels;
	assert.deepEqual(days.thresholds, [{ value: 1e300 * (3_600_000_000_000 / 86_400_000_000_000), label: "", color: "red" }]);
});

test("the first saved threshold a number meets colors it", () => {
	const { input, result } = load("17-panel-number");
	const [section] = scalar(buildView(input, result)).sections;

	// 50,495 is above both saved thresholds; the one saved first applies.
	assert.deepEqual(section.paints, [[{ color: "#F1575F", on: "background", comparison: "above", limit: 10000, unit: "", compared: 50_495, plain: false }]]);

	const quiet = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 60000, color: "red", operator: "above", format: "text" }])));
	assert.deepEqual(quiet.sections[0].paints, [[null]]);
});

test("a number is compared in the threshold's unit when the panel's unit converts to it", () => {
	// The panel's value is 50,495 ms, which is 50.495 s: under a threshold of 60 s, though 50,495 is over 60.
	const under = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 60, unit: "s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(under.sections[0].paints, [[null]]);

	const over = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 40, unit: "s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(over.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 40, unit: "s", compared: 50.495, plain: false });
});

test("a threshold whose unit does not convert is compared number to number, and says so", () => {
	// Bytes are not a duration. SigNoz then compares 50,495 with 5 as they are.
	const mixed = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 5, unit: "By", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(mixed.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 5, unit: "By", compared: 50_495, plain: true });

	// The panel editor saves "none" where nobody chose a unit: the limit is then in the value's unit, 40,000 ms.
	const bare = scalar(
		withPanel("17-panel-number", (payload) => {
			payload.panel.options.formatting = { unit: "ms" };
			payload.panel.options.thresholds = [{ value: 40_000, unit: "none", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(bare.sections[0].paints[0][0], { color: "red", on: "text", comparison: "above", limit: 40_000, unit: "ms", compared: 50_495, plain: false });

	// A value with no unit against a limit in ms: SigNoz compares 50,495 with 60,000, not with 60 s.
	const unitless = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 60_000, unit: "ms", color: "red", operator: "below", format: "text" }])));
	assert.deepEqual(unitless.sections[0].paints[0][0], { color: "red", on: "text", comparison: "below", limit: 60_000, unit: "ms", compared: 50_495, plain: true });
});

test("a converted value is compared as SigNoz's arithmetic gives it, and the paint carries that number", () => {
	const at = (value: number, unit: string, threshold: Record<string, unknown>): { compared: number; plain: boolean } | null =>
		scalar(
			withPanel("17-panel-number", (payload) => {
				(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[value]];
				payload.panel.options.formatting = { unit };
				payload.panel.options.thresholds = [{ color: "red", format: "text", ...threshold }];
			}),
		).sections[0].paints[0][0];

	// 0.07 as a ratio is 7.000000000000001 percent in floating point, which SigNoz colors as above 7 and not as equal to it.
	assert.equal(at(0.07, "percentunit", { value: 7, unit: "percent", operator: "above" })?.compared, 7.000000000000001);
	assert.equal(at(0.07, "percentunit", { value: 7, unit: "percent", operator: "equal" }), null);
	// Two ids of one unit: the value is not scaled, so it is not below itself.
	assert.equal(at(0.03, "{req}/s", { value: 0.03, unit: "reqps", operator: "below" }), null);
	// One byte above 2 PiB is above 2 PiB.
	assert.equal(at(2 ** 51 + 1, "By", { value: 2, unit: "PiBy", operator: "above" })?.compared, 2 + 2 ** -50);
	// 1e300 PiB is 1.024e303 TiB, above 1e301 TiB, though as plain numbers 1e300 is below 1e301.
	assert.deepEqual(at(1e300, "PiBy", { value: 1e301, unit: "TiBy", operator: "above" }), { color: "red", on: "text", comparison: "above", limit: 1e301, unit: "TiBy", compared: 1.024e303, plain: false });
	assert.equal(at(1e300, "PiBy", { value: 1e301, unit: "TiBy", operator: "below" }), null);
});

test("the words for a colored value give the two numbers as they were compared", () => {
	const paint = (comparison: Paint["comparison"], compared: number, limit: number, unit: string, plain = false): Paint => ({ color: "red", on: "text", comparison, limit, unit, compared, plain });
	const says = (...parts: Parameters<typeof paint>): string => verdictText(paint(...parts), "en-US");

	assert.equal(says("above", 50_495, 10_000, ""), "50,495 is above the saved threshold of 10,000");
	// 50,495 ms against a limit of 40 s: the value as it was compared, in the limit's unit.
	assert.equal(says("above", 50.495, 40, "s"), "50.495 s is above the saved threshold of 40 s");
	assert.equal(says("below_or_equal", 0.25, 0.25, "s"), "250 ms is at or below the saved threshold of 250 ms");
	assert.equal(says("not_equal", 3, 7, "percent"), "3% is not equal to the saved threshold of 7%");
	// Bytes against a value in ms: plain numbers, and the limit keeps the unit it was saved in.
	assert.equal(says("above", 50_495, 500, "By", true), "As plain numbers, 50,495 is above the saved threshold of 500 By");

	// 0.07 as a ratio is 7.000000000000001 percent in floating point. At fifteen digits both read 7%.
	assert.equal(says("above", 7.000000000000001, 7, "percent"), "7.000000000000001 percent is above the saved threshold of 7 percent");
	// Scaled to their units these read "1,000 ms" and "1 s", the wrong way round for "below".
	assert.equal(says("below", 0.9999999999999999, 1, "s"), "0.9999999999999999 s is below the saved threshold of 1 s");
	assert.equal(says("above", 0.1 + 0.2, 0.3, "s", true), "As plain numbers, 0.30000000000000004 is above the saved threshold of 0.3 s");
	// Numbers that read apart at fifteen digits are left as they read.
	assert.equal(says("above", 7.00000000001, 7, "percent"), "7.00000000001% is above the saved threshold of 7%");

	// What a column is colored for, with no one value to give.
	assert.equal(ruleText(paint("above", 231_660_000, 220_000_000, "ns"), "en-US"), "above the saved threshold of 220 ms");
	assert.equal(ruleText(paint("below", 3, 500, "By", true), "en-US"), "below the saved threshold of 500 By, compared as plain numbers");

	// Through a panel: the number panel's 50,495 against its first saved threshold.
	const { input, result } = load("17-panel-number");
	const [first] = scalar(buildView(input, result)).sections[0].paints[0];
	assert.equal(verdictText(first as Paint, "en-US"), "50,495 is above the saved threshold of 10,000");
});

test("a threshold with a comparison this view does not know colors nothing, and the panel says so", () => {
	const view = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 5, color: "red", operator: "between", format: "text" }])));
	assert.deepEqual(view.sections[0].paints, [[null]]);
	assert.match(view.sections[0].remarks.join(" "), /One saved threshold uses a comparison this view does not know/);

	// A threshold that names no comparison is "above", the default of the saved-panel schema.
	const unnamed = scalar(withPanel("17-panel-number", (payload) => (payload.panel.options.thresholds = [{ value: 5, color: "red" }])));
	assert.equal(unnamed.sections[0].paints[0][0]?.comparison, "above");
	assert.deepEqual(unnamed.sections[0].remarks, []);
});

test("a value is compared in the unit it is shown in", () => {
	// 5,120 bytes a second is 5 KiB a second, which is not above 10.
	const rate = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5120]];
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "KiBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(rate.sections[0].paints, [[null]]);

	// SigNoz lists binBps in no unit category and compares it unconverted, which colors this value.
	// Here it is 5 KiB a second like the value above, and is not colored.
	const legacy = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5120]];
			payload.panel.options.formatting = { unit: "binBps" };
			payload.panel.options.thresholds = [{ value: 10, unit: "KiBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(legacy.sections[0].paints, [[null]]);

	// 2 a second is 120 a minute, which is above 60. SigNoz's own table makes it a thirtieth of one.
	const minute = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[2]];
			payload.panel.options.formatting = { unit: "cps" };
			payload.panel.options.thresholds = [{ value: 60, unit: "cpm", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.equal(minute.sections[0].paints[0][0]?.limit, 60);

	// 5,000,000 bytes a second is 5 MB a second, which is not above 10. SigNoz has no factor for
	// MBy/s, compares 5,000,000 with 10, and colors the value.
	const mega = scalar(
		withPanel("17-panel-number", (payload) => {
			(payload as unknown as { result: { data: { data: { results: { data: number[][] }[] } } } }).result.data.data.results[0].data = [[5_000_000]];
			payload.panel.options.formatting = { unit: "By/s" };
			payload.panel.options.thresholds = [{ value: 10, unit: "MBy/s", color: "red", operator: "above", format: "text" }];
		}),
	);
	assert.deepEqual(mega.sections[0].paints, [[null]]);

	// A table column with no saved unit is shown as the duration its expression implies, and compared as one.
	const [table] = scalar(withPanel("19-panel-table-merged", (payload) => (payload.panel.options.formatting = {}))).sections;
	assert.equal(table.columns[2].unit, "ns");
	assert.deepEqual(
		table.paints.map((row) => row[2]?.on ?? null),
		[null, "background", null],
	);
});

test("a table column's own unit wins over its query's", () => {
	const view = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			const spec = (payload as unknown as Queries).query.compositeQuery.queries[1].spec;
			spec.aggregations = [{ expression: "p99(duration_nano)" }, { expression: "count()" }];
			payload.panel.options.formatting = { columnUnits: { B: "s", "B.p99(duration_nano)": "ms" } };
			payload.panel.options.thresholds = [{ columnName: "B.p99(duration_nano)", value: 220_000_000, unit: "ms", color: "red", operator: "above", format: "text" }];
		}),
	);
	const [section] = view.sections;
	// The cell is shown in ms and compared in ms: 231,660,000 is above 220,000,000.
	assert.equal(section.columns[2].unit, "ms");
	assert.deepEqual(
		section.paints.map((row) => row[2]?.on ?? null),
		[null, "text", null],
	);
});

test("a SQL column takes only the unit saved under its own alias", () => {
	// One SQL query returns the columns "A" and "value"; the panel saves seconds for "A".
	const view = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			const data = payload as unknown as Queries & { query: { compositeQuery: { queries: { type: string }[] } }; result: { data: { data: { results: { columns: { name: string; queryName: string }[]; data: unknown[][] }[] } } } };
			data.query.compositeQuery.queries = [{ type: "clickhouse_sql", spec: { name: "A", query: "SELECT 1" } }];
			const [table] = data.result.data.data.results;
			Object.assign(table.columns[1], { name: "A", queryName: "A" });
			Object.assign(table.columns[2], { name: "value", queryName: "A" });
			table.data = [
				["checkout-svc", 3, 10],
				["cart-svc", 3, 80],
			];
			payload.panel.options.formatting = { columnUnits: { A: "s" } };
			payload.panel.options.thresholds = [{ columnName: "value", value: 50, unit: "ms", color: "red", operator: "above", format: "text" }];
		}),
	);
	const [section] = view.sections;
	assert.deepEqual(
		section.columns.map((column) => column.unit),
		["", "s", ""],
	);
	// 10 with no unit of its own is compared as it is, and is not above 50. As seconds it would be.
	assert.equal(section.paints[0][2], null);
	// 80 is above 50, and the threshold names the column by its alias: only that column is colored.
	assert.deepEqual(
		section.paints[1].map((paint) => paint?.on ?? null),
		[null, null, "text"],
	);
});

test("a top list keeps its saved bar color, and a threshold recolors the bar or the value", () => {
	const { input, result } = load("18-panel-top-list");
	const [section] = scalar(buildView(input, result)).sections;

	// Not the blue SigNoz gives a top list by default, which a view could have built in.
	assert.deepEqual(section.colors, [
		[null, "#9C27B0"],
		[null, "#9C27B0"],
		[null, "#9C27B0"],
	]);
	assert.deepEqual(
		section.paints.map((row) => row[1] && `${row[1].on} ${row[1].color} ${row[1].comparison}`),
		["background #F1575F above", null, "text #FFD778 below"],
	);
});

test("a table threshold colors only the column it names, compared in that column's unit", () => {
	const { input, result } = load("19-panel-table-merged");
	const [section] = scalar(buildView(input, result)).sections;

	// Column B is in nanoseconds and the threshold is 220 ms: only 231.66 ms is above it.
	assert.deepEqual(
		section.paints.map((row) => row.map((paint) => paint && paint.on)),
		[
			[null, null, null],
			[null, null, "background"],
			[null, null, null],
		],
	);
});

test("a pie chart panel's rows take the colors saved for its slices", () => {
	const view = scalar(
		withPanel("18-panel-top-list", (payload) => {
			payload.panel.kind = "signoz/PieChartPanel";
			payload.panel.options = { legend: { customColors: { '{service.name="cart-svc"}': "#eccd03" } } };
		}),
	);
	assert.deepEqual(
		view.sections[0].colors.map((row) => row[1]),
		[null, "#eccd03", null],
	);
	assert.deepEqual(view.sections[0].paints.flat(), [null, null, null, null, null, null]);

	// A pie with two value columns is a table here, and SigNoz names each slice after its group and its column.
	const [two] = scalar(
		withPanel("19-panel-table-merged", (payload) => {
			payload.panel.kind = "signoz/PieChartPanel";
			payload.panel.options = { legend: { customColors: { "cart-svc · Requests": "#112233", "cart-svc · p99": "#445566" } } };
		}),
	).sections;
	assert.equal(two.form, "table");
	assert.deepEqual(two.colors, [
		[null, null, null],
		[null, "#112233", "#445566"],
		[null, null, null],
	]);
});

test("only the series SigNoz marked partial is marked in a bucket", () => {
	const view = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const [first] = payload.result.data.data.results[0].aggregations[0].series;
			(first.values[first.values.length - 1] as { partial?: boolean }).partial = true;
		}),
	);
	const [panel] = view.panels;
	const last = panel.times.length - 1;
	assert.equal(panel.partial[last], true);
	assert.deepEqual(
		panel.series.map((series) => series.partial[last]),
		[true, false, false],
	);

	// A bucket SigNoz marked partial and gave no value has no point to mark.
	const [empty] = chart(
		withPanel("13-panel-time-series-grouped", (payload) => {
			const [first] = payload.result.data.data.results[0].aggregations[0].series;
			Object.assign(first.values[first.values.length - 1], { value: null, partial: true });
		}),
	).panels;
	assert.equal(empty.partial[last], false);
	assert.deepEqual(
		empty.series.map((series) => series.partial[last]),
		[false, false, false],
	);
});

test("a host that hands over only structured content still gets the panel and its notes", () => {
	const { input, result } = load("17-panel-number");
	const blocks = result.content as { text: string }[];
	const structuredContent = { ...JSON.parse(blocks[0].text), notes: blocks.slice(1).map((block) => block.text) };
	const view = scalar(buildView(input, { structuredContent, content: [] }));

	assert.equal(view.title, "Errors");
	assert.deepEqual(view.window, { startMs: 1796575980000, endMs: 1796576580000 });
	assert.ok(view.notes.length > 0);
});

test("a failed panel call is titled with the panel that was asked for", () => {
	const view = buildView({ panel: "Errors" }, { isError: true, content: [{ type: "text", text: 'Parameter validation failed: "panel" ...' }] });

	assert.equal(view.kind, "error");
	assert.equal(view.title, "Errors");
});
