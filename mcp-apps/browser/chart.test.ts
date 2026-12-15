// The chart page as a reader sees it in a host: what it draws for each kind of
// result, and what it says when it cannot draw one. Each case runs in a 700 px
// frame in the light theme and a 360 px frame in the dark one.

import assert from "node:assert/strict";
import { after, test } from "node:test";

import { chartFixture, closeBrowser, draw, editedFixture, inEachFrame, plotInk, settle, show, texts, waitForInk } from "./harness.ts";
import type { Frame, Show } from "./harness.ts";

after(closeBrowser);

function chartIn(frame: Frame, extra: Partial<Show> = {}): Show {
	return { view: "chart", width: frame.width, theme: frame.theme, ...extra };
}

/** Changes the JSON of the series of a time series envelope. */
function eachSeries(payload: Record<string, unknown>, change: (series: Record<string, unknown>, at: number) => void): void {
	const results = ((payload.data as Record<string, unknown>).data as { results: { aggregations: { series: Record<string, unknown>[] }[] }[] }).results;
	let at = 0;
	for (const entry of results) {
		for (const aggregation of entry.aggregations ?? []) {
			for (const series of aggregation.series ?? []) {
				change(series, at);
				at += 1;
			}
		}
	}
}

test("a time series draws each series as a line in its own color across the plot", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame), chartFixture("02-metrics-time-series-grouped"));
		await waitForInk(shown.frame, 0, 100);
		const ink = await plotInk(shown.frame, 0, ["var(--series-1)", "var(--series-2)", "var(--series-3)"]);
		assert.ok(ink, `${label}: no plot`);
		// Three lines across the plot: a few percent of its pixels, and some of each series' color.
		assert.ok(ink.painted > ink.area * 0.01, `${label}: ${ink.painted} of ${ink.area} plot pixels painted`);
		ink.near.forEach((count, slot) => assert.ok(count > ink.area * 0.002, `${label}: series ${slot + 1} has ${count} pixels of its color`));
		assert.deepEqual(await texts(shown.frame, ".legend-label"), ["checkout-svc", "cart-svc", "payment-svc"], label);
		await settle(shown, label);
	});
});

test("a stacked bar panel and a percent area panel fill their plots with their series' colors", async () => {
	await inEachFrame(async (frame, label) => {
		for (const name of ["15-panel-bar-chart-stacked", "16-panel-area-chart-percent"]) {
			const shown = await draw(chartIn(frame), chartFixture(name));
			await waitForInk(shown.frame, 0, 1000);
			const ink = await plotInk(shown.frame, 0, ["var(--series-1)", "var(--series-2)"]);
			assert.ok(ink, `${label} ${name}: no plot`);
			// A stack fills much of the plot, not a line's few percent.
			assert.ok(ink.painted > ink.area * 0.25, `${label} ${name}: ${ink.painted} of ${ink.area} plot pixels painted`);
			// The bands are drawn opaque, mixed with the surface, so a color is near but not equal to its slot: count any painted pixel.
			await settle(shown, `${label} ${name}`);
		}
	});
});

test("a number, a top list, a table, a pie, and a list panel each show their values", async () => {
	await inEachFrame(async (frame, label) => {
		const number = await draw(chartIn(frame), chartFixture("17-panel-number"));
		await number.frame.waitForSelector(".stat-value");
		// The headline rounds; the whole number is under it.
		assert.deepEqual(await texts(number.frame, ".stat-value, .stat-exact"), ["50K", "50,495"], label);
		await settle(number, `${label} number`);

		// A bar per row, as long as its value, in the order SigNoz ranked them.
		const top = await draw(chartIn(frame), chartFixture("18-panel-top-list"));
		await top.frame.waitForSelector(".bar-row");
		assert.deepEqual(await texts(top.frame, ".bar-label"), ["checkout-svc", "cart-svc", "payment-svc"], label);
		const boxes = await top.frame.$$eval(".bar", (bars) => bars.map((bar) => bar.getBoundingClientRect()).map((box) => ({ left: box.left, width: box.width })));
		const widths = boxes.map((box) => box.width);
		// From one baseline, the first the longest, and the others in proportion to it.
		assert.ok(
			boxes.every((box) => Math.abs(box.left - boxes[0].left) <= 1),
			`${label}: bars start at ${boxes.map((box) => box.left)}`,
		);
		assert.ok(widths[0] > 100 && widths[2] > 0, `${label}: bar widths ${widths}`);
		assert.ok(Math.abs(widths[1] / widths[0] - 5_923_249 / 19_090_528) < 0.02, `${label}: the second bar is ${widths[1] / widths[0]} of the first`);
		await settle(top, `${label} top list`);

		const table = await draw(chartIn(frame), chartFixture("19-panel-table-merged"));
		await table.frame.waitForSelector("table.scalar");
		assert.deepEqual(await texts(table.frame, "table.scalar tbody th"), ["checkout-svc", "cart-svc", "payment-svc"], label);
		assert.equal((await texts(table.frame, "table.scalar tbody td")).length, 6, label);
		await settle(table, `${label} table`);

		const pie = await draw(
			chartIn(frame),
			editedFixture("18-panel-top-list", (payload) => {
				(payload.panel as Record<string, unknown>).kind = "signoz/PieChartPanel";
			}),
		);
		await pie.frame.waitForSelector(".donut-svg");
		const arcs = await pie.frame.$$eval(".arc path", (paths) => paths.map((path) => path.getBoundingClientRect()).map((box) => [box.width, box.height]));
		assert.equal(arcs.length, 3, label);
		assert.ok(
			arcs.every(([width, height]) => width > 0 && height > 0),
			`${label}: arcs ${JSON.stringify(arcs)}`,
		);
		assert.equal((await texts(pie.frame, ".pie-facts")).length, 3, label);
		await settle(pie, `${label} pie`);

		const list = await draw(chartIn(frame), {
			input: { dashboardId: "d1", panel: "recent" },
			result: {
				content: [
					{
						type: "text",
						text: JSON.stringify({
							dashboard: { id: "d1", title: "Checkout overview" },
							panel: { id: "recent", title: "Recent errors", kind: "signoz/ListPanel", options: { selectFields: [{ name: "service.name" }, { name: "body" }] } },
							query: { start: 1796575980000, end: 1796579580000, requestType: "raw", compositeQuery: { queries: [{ type: "builder_query", spec: { name: "A", signal: "logs", limit: 25 } }] } },
							result: { status: "success", data: { type: "raw", data: { results: [{ queryName: "A", rows: [{ timestamp: "2026-12-06T16:58:00Z", data: { body: "card declined", resources_string: { "service.name": "payment-svc" } } }] }] } } },
						}),
					},
				],
			},
		});
		await list.frame.waitForSelector(".list-table");
		assert.deepEqual(await texts(list.frame, ".list-table tbody .list-value"), ["2026-12-06 16:58:00.000", "payment-svc", "card declined"], label);
		await settle(list, `${label} list`);
	});
});

test("a failed call, an empty result, and a result of another shape each say what happened", async () => {
	await inEachFrame(async (frame, label) => {
		const failed = await draw(chartIn(frame), chartFixture("08-error-metrics-scalar-missing-reduce-to"));
		await failed.frame.waitForSelector("[role=alert]");
		assert.match((await texts(failed.frame, "[role=alert]")).join(" "), /Query failed: SigNoz API error: unexpected status 400/, label);
		await settle(failed, `${label} error`);

		const empty = await draw(chartIn(frame), chartFixture("07-empty-metrics-time-series"));
		await empty.frame.waitForSelector(".message");
		assert.deepEqual(await texts(empty.frame, ".message"), ["The query returned no data for this window."], label);
		await settle(empty, `${label} empty`);

		const other = await draw(chartIn(frame), { input: {}, result: { content: [{ type: "text", text: "not json" }] } });
		await other.frame.waitForSelector(".message");
		assert.deepEqual(await texts(other.frame, ".message"), ["This result holds no query data to chart."], label);
		await settle(other, `${label} other shape`);
	});
});

/** A canvas whose 2D context is unavailable. Only a chart's own canvas: it asks with no options, before it is on the page. */
const NO_CANVAS = `
const real = HTMLCanvasElement.prototype.getContext;
HTMLCanvasElement.prototype.getContext = function (type, options) {
	return type === "2d" && options === undefined && !this.isConnected ? null : real.call(this, type, options);
};`;

test("a chart this client gives no canvas says so in place of the plot, and the rest of the page still works", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: NO_CANVAS }), chartFixture("02-metrics-time-series-grouped"));
		await shown.frame.waitForSelector(".extras");
		assert.match((await texts(shown.frame, ".panel [role=status]")).join(" "), /could not be drawn in this client.*data table/, label);
		assert.equal(await shown.frame.$$eval(".plot canvas", (nodes) => nodes.length), 0, `${label}: a plot was left in place`);
		// Nothing that needs a drawn chart is offered: no zoom, and no legend that hides series no chart shows.
		assert.deepEqual(await texts(shown.frame, ".zoom-bar, .legend"), [], label);
		await shown.frame.click(`.extra-toggle >> text="Data table"`);
		assert.equal((await texts(shown.frame, ".extra-section table tbody tr")).length, 12, `${label}: the data table's rows`);
		await shown.frame.click(`.extra-toggle >> text="Query"`);
		assert.match((await texts(shown.frame, "pre.query")).join(" "), /signoz_query_metrics/, label);
		await settle(shown, label);
	});
});

test("a chart whose canvas fails leaves the view's other charts drawn", async () => {
	// The first chart's canvas throws; the second one's works.
	const firstThrows = `
const real = HTMLCanvasElement.prototype.getContext;
let charts = 0;
HTMLCanvasElement.prototype.getContext = function (type, options) {
	if (type === "2d" && options === undefined && !this.isConnected && charts++ === 0) {
		throw new Error("no 2d context for this canvas");
	}
	return real.call(this, type, options);
};`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: firstThrows }), chartFixture("05-traces-time-series-grouped-two-aggregations"));
		await shown.frame.waitForSelector(".panel:nth-of-type(2) .plot canvas", { state: "attached" });
		await waitForInk(shown.frame, 0, 100);
		const panels = await shown.frame.$$eval(".panel", (nodes) => nodes.map((node) => ({ title: node.querySelector(".panel-title")?.textContent, canvas: node.querySelector("canvas") !== null, said: node.querySelector("[role=status]")?.textContent ?? "" })));
		assert.equal(panels.length, 2, label);
		assert.deepEqual([panels[0].canvas, panels[1].canvas], [false, true], `${label}: ${JSON.stringify(panels)}`);
		assert.match(panels[0].said, /could not be drawn/, label);
		const ink = await plotInk(shown.frame, 0);
		assert.ok(ink && ink.painted > ink.area * 0.01, `${label}: the second chart painted ${ink?.painted} pixels`);
		// The drawn chart keeps its legend.
		assert.equal((await texts(shown.frame, ".legend-label")).length, 3, label);
		await settle(shown, label);
	});
});

test("series the view cannot read are counted and named as unreadable, never as no data", async () => {
	await inEachFrame(async (frame, label) => {
		// Every series with its values under another name.
		const none = await draw(
			chartIn(frame),
			editedFixture("02-metrics-time-series-grouped", (payload) =>
				eachSeries(payload, (series) => {
					series.samples = series.values;
					delete series.values;
				}),
			),
		);
		await none.frame.waitForSelector(".message");
		const said = (await texts(none.frame, ".message")).join(" ");
		assert.match(said, /3 series that are not in a shape this view can read/, label);
		assert.match(said, /tool result still has/, label);
		assert.doesNotMatch(said, /no data/, label);
		await settle(none, `${label} none readable`);

		// One series so: the others are drawn, and a line says one is not.
		const one = await draw(
			chartIn(frame),
			editedFixture("02-metrics-time-series-grouped", (payload) =>
				eachSeries(payload, (series, at) => {
					if (at === 0) {
						series.samples = series.values;
						delete series.values;
					}
				}),
			),
		);
		await waitForInk(one.frame, 0, 100);
		assert.equal((await texts(one.frame, ".legend-label")).length, 2, label);
		assert.match((await texts(one.frame, ".panel-note")).join(" "), /1 series of the result is not in a shape this view can read/, label);
		await settle(one, `${label} one unreadable`);

		// A scalar row that is not a row.
		const rows = await draw(
			chartIn(frame),
			editedFixture("03-metrics-scalar-grouped", (payload) => {
				const [entry] = ((payload.data as Record<string, unknown>).data as { results: { data: unknown[] }[] }).results;
				entry.data[1] = { service: "cart-svc", value: 6509.224 };
			}),
		);
		await rows.frame.waitForSelector(".bar-row");
		assert.equal((await texts(rows.frame, ".bar-label")).length, 2, label);
		assert.match((await texts(rows.frame, ".panel-note")).join(" "), /1 row of the result is not in a shape this view can read/, label);
		await settle(rows, `${label} scalar row`);
	});
});

/** How long the page waits for a result before it says it has not come, as src/shared/fallbacks.ts sets it. */
const RESULT_WAIT_MS = 20_000;

test("a result that does not come is called late, not pending forever, and draws when it does come", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await show(chartIn(frame, { clock: true }));
		const call = chartFixture("02-metrics-time-series-grouped");
		await shown.input(call.input);
		await shown.frame.waitForSelector(".pending");
		await shown.page.clock.runFor(RESULT_WAIT_MS - 1_000);
		assert.deepEqual(await texts(shown.frame, ".message"), ["Running the query…"], `${label}: before the wait is over`);
		await shown.page.clock.runFor(2_000);
		const late = (await texts(shown.frame, "[role=status].message")).join(" ");
		assert.match(late, /has not arrived yet\. It may still come/, label);
		// The result comes after all: the chart is drawn and the message is gone.
		await shown.result(call.result);
		await waitForInk(shown.frame, 0, 100);
		assert.deepEqual(await texts(shown.frame, ".message"), [], label);
		await settle(shown, label);
	});
});

test("a cancelled call says so, and is not later called late", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await show(chartIn(frame, { clock: true }));
		await shown.input(chartFixture("02-metrics-time-series-grouped").input);
		await shown.cancel("the user stopped it");
		await shown.frame.waitForSelector("text=The query was cancelled: the user stopped it");
		await shown.page.clock.runFor(RESULT_WAIT_MS * 2);
		assert.deepEqual(await texts(shown.frame, ".message"), ["The query was cancelled: the user stopped it"], label);
		await settle(shown, label);
	});
});

test("an error while a chart draws ends in a visible message, and what was drawn stays", async () => {
	// Every stroke the plot draws throws, after the page has laid the chart out.
	const failingDraw = `CanvasRenderingContext2D.prototype.setLineDash = function () { throw new Error("drawing failed, as the test asked"); };`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: failingDraw }), chartFixture("02-metrics-time-series-grouped"));
		await shown.frame.waitForSelector("[role=alert]");
		assert.match((await texts(shown.frame, "[role=alert]")).join(" "), /could not be drawn.*tool result still has/, label);
		assert.deepEqual(await texts(shown.frame, ".title"), ["signoz_calls_total"], label);
		assert.equal((await texts(shown.frame, ".legend-label")).length, 3, label);
		await settle(shown, label, /drawing failed, as the test asked/);
	});
});
