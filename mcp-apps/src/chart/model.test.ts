// The fixtures are results captured from a live SigNoz through the query tools
// and then sanitized: structure and values are as returned, names are synthetic.
// Each holds the query tool, the arguments sent to it, the JSON of the first
// result block, and the text of the blocks after it.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { MAX_PANELS, MAX_SERIES_PER_PANEL, buildView, unitForExpression } from "./model.ts";
import type { ToolInput, ToolResult, View } from "./model.ts";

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
		input: { queryTool: fixture.tool, queryArguments: fixture.arguments },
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
	assert.equal(panel.unit, "number");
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
		["number", "nanoseconds"],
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

test("a scalar result is reported as not chartable", () => {
	for (const name of ["03-metrics-scalar-grouped", "04-traces-scalar-grouped", "09-builder-formula-scalar"]) {
		const { input, result } = load(name);
		const view = buildView(input, result);

		assert.equal(view.kind, "unsupported", name);
		assert.ok(view.kind === "unsupported" && view.message.includes("scalar"), name);
	}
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
		assert.equal(unitForExpression(expression), "nanoseconds", expression);
	}
	for (const expression of ["count()", "count(duration_nano)", "rate(duration_nano)", "p99(http.server.duration)", "A / B", ""]) {
		assert.equal(unitForExpression(expression), "number", expression);
	}
});
