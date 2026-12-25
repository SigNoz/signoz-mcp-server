// The chart page as a reader sees it in a host: what it draws for each kind of
// result, and what it says when it cannot draw one. Each case runs in a 700 px
// frame in the light theme and a 360 px frame in the dark one.

import assert from "node:assert/strict";
import { after, test } from "node:test";

import { buildView, emptyMessage, notDrawnText, plotPanel, unreadNote } from "../src/chart/model.ts";
import type { ToolInput, ToolResult, View } from "../src/chart/model.ts";
import { FAULT_TEXT, LATE_RESULT, RESULT_WAIT_MS } from "../src/shared/fallbacks.ts";
import { THEME_FAILS, announcedDuring, chartFixture, closeBrowser, draw, editedFixture, inEachFrame, liveTexts, plotInk, pointAt, settle, show, texts, waitForInk } from "./harness.ts";
import type { Frame, Show, Shown } from "./harness.ts";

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
			const call = chartFixture(name);
			const shown = await draw(chartIn(frame), call);
			await waitForInk(shown.frame, 0, 1000);
			// Each band is its series' slot color (no series here saves one) mixed with the surface at the fill's opacity, which the model decides.
			const view = modelOf(call) as Extract<View, { kind: "chart" }>;
			const [panel] = view.panels;
			const fills = new Map(plotPanel(panel, new Set()).series.map((series) => [panel.series[series.index].key, series.fill]));
			const bands = view.colorOrder.map((key, slot) => {
				const fill = fills.get(key);
				return { color: `var(--series-${slot + 1})`, share: fill === undefined || fill.kind === "none" ? 1 : fill.opacity };
			});
			const sums = new Map(panel.series.map((series) => [series.key, series.values.reduce<number>((sum, value) => sum + (value ?? 0), 0)]));
			const whole = [...sums.values()].reduce((sum, value) => sum + value, 0);
			const ink = await plotInk(shown.frame, 0, bands);
			assert.ok(ink, `${label} ${name}: no plot`);
			// A stack fills much of the plot, not a line's few percent.
			assert.ok(ink.painted > ink.area * 0.25, `${label} ${name}: ${ink.painted} of ${ink.area} plot pixels painted`);
			// Most of what is painted is the bands' colors, and each series with a tenth of the stack or more shows its own.
			const banded = ink.near.reduce((sum, count) => sum + count, 0);
			assert.ok(banded > ink.painted * 0.5, `${label} ${name}: ${banded} of ${ink.painted} painted pixels are a band's color`);
			view.colorOrder.forEach((key, slot) => {
				if ((sums.get(key) ?? 0) >= whole * 0.1) {
					assert.ok(ink.near[slot] > ink.area * 0.02, `${label} ${name}: series ${slot + 1} has ${ink.near[slot]} pixels of its band's color`);
				}
			});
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
		// The p99 column in the unit the panel saves, and the cell over the saved threshold says so in words.
		assert.deepEqual(await texts(table.frame, "table.scalar tbody td"), ["19,090,528", "213.84 ms", "5,923,249", "231.66 ms, 231.66 ms is above the saved threshold of 220 ms", "234,110", "213.84 ms"], label);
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
		assert.deepEqual(await texts(pie.frame, ".pie-facts"), ["19.1M · 75.6%", "5.9M · 23.5%", "234.1K · 0.9%"], label);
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

		const emptyCall = chartFixture("07-empty-metrics-time-series");
		const empty = await draw(chartIn(frame), emptyCall);
		await empty.frame.waitForSelector(".message:not(.pending)");
		assert.deepEqual(await texts(empty.frame, ".message"), [emptyMessage(modelOf(emptyCall) as Extract<View, { kind: "empty" }>)], label);
		await settle(empty, `${label} empty`);

		const otherCall = { input: {}, result: { content: [{ type: "text", text: "not json" }] } };
		const other = await draw(chartIn(frame), otherCall);
		await other.frame.waitForSelector(".message:not(.pending)");
		assert.deepEqual(await texts(other.frame, ".message"), [(modelOf(otherCall) as Extract<View, { kind: "unsupported" }>).message], label);
		await settle(other, `${label} other shape`);
	});
});

/** A client that gives no 2D canvas: every getContext("2d") returns null, or throws. */
const NO_CANVAS = `HTMLCanvasElement.prototype.getContext = function () { return null; };`;
const CANVAS_THROWS = `HTMLCanvasElement.prototype.getContext = function () { throw new Error("no 2d context in this client"); };`;

test("a chart this client gives no canvas says so in place of the plot, and the rest of the page still works", async () => {
	await inEachFrame(async (frame, label) => {
		for (const [refusal, breakFrame] of [
			["null", NO_CANVAS],
			["throws", CANVAS_THROWS],
		]) {
			const call = chartFixture("02-metrics-time-series-grouped");
			const shown = await draw(chartIn(frame, { breakFrame }), call);
			const case_ = `${label}, getContext ${refusal}`;
			await shown.frame.waitForSelector(".extras");
			assert.deepEqual(await texts(shown.frame, ".panel [role=status]"), [`Not drawn: ${notDrawnText((modelOf(call) as Extract<View, { kind: "chart" }>).panels[0])}`], case_);
			assert.equal(await shown.frame.$$eval(".plot canvas", (nodes) => nodes.length), 0, `${case_}: a plot was left in place`);
			// Nothing that needs a drawn chart is offered: no zoom, and no legend that hides series no chart shows.
			assert.deepEqual(await texts(shown.frame, ".zoom-bar, .legend"), [], case_);
			await shown.frame.click(`.extra-toggle >> text="Data table"`);
			assert.equal((await texts(shown.frame, ".extra-section table tbody tr")).length, 12, `${case_}: the data table's rows`);
			await shown.frame.click(`.extra-toggle >> text="Query"`);
			assert.match((await texts(shown.frame, "pre.query")).join(" "), /signoz_query_metrics/, case_);
			await settle(shown, case_);
		}

		// A stacked panel's fills, and a threshold's colors on a number and a top list, also measure colors on a canvas.
		for (const name of ["15-panel-bar-chart-stacked", "16-panel-area-chart-percent"]) {
			const call = chartFixture(name);
			const shown = await draw(chartIn(frame, { breakFrame: CANVAS_THROWS }), call);
			await shown.frame.waitForSelector(".extras");
			assert.deepEqual(await texts(shown.frame, ".panel [role=status]"), [`Not drawn: ${notDrawnText((modelOf(call) as Extract<View, { kind: "chart" }>).panels[0])}`], `${label} ${name}`);
			// No note tells how to read a plot, or its tooltip, that is not there.
			assert.deepEqual((await texts(shown.frame, ".panel-note")).filter((note) => /tooltip/i.test(note)), [], `${label} ${name}`);
			await settle(shown, `${label} ${name}`);
		}
		// Nor says how a plot that is not there is drawn: an unstacked bar panel's lines.
		const unstacked = editedFixture("15-panel-bar-chart-stacked", (payload) => {
			((payload.panel as Record<string, unknown>).options as Record<string, unknown>).visualization = { stackedBarChart: false };
		});
		const [lines] = (modelOf(unstacked) as Extract<View, { kind: "chart" }>).panels;
		assert.ok(lines.drawingRemarks.length > 0, label);
		for (const breakFrame of [undefined, CANVAS_THROWS]) {
			const shown = await draw(chartIn(frame, { breakFrame }), unstacked);
			await shown.frame.waitForSelector(".extras");
			const notes = await texts(shown.frame, ".panel-note");
			assert.deepEqual(
				lines.drawingRemarks.map((remark) => notes.includes(remark)),
				lines.drawingRemarks.map(() => breakFrame === undefined),
				`${label} unstacked bars, ${breakFrame === undefined ? "drawn" : "not drawn"}: ${JSON.stringify(notes)}`,
			);
			await settle(shown, `${label} unstacked bars`);
		}
		for (const [name, selector, values] of [
			["17-panel-number", ".stat-value", ["50K"]],
			["18-panel-top-list", ".bar-label", ["checkout-svc", "cart-svc", "payment-svc"]],
		] as const) {
			const shown = await draw(chartIn(frame, { breakFrame: CANVAS_THROWS }), chartFixture(name));
			await shown.frame.waitForSelector(selector);
			assert.deepEqual(await texts(shown.frame, selector), values, `${label} ${name}`);
			await settle(shown, `${label} ${name}`);
		}
	});
});

/** Two charts whose series differ: the first chart's services are renamed, so a legend shows whose series it keys. */
const TWO_CHARTS = editedFixture("05-traces-time-series-grouped-two-aggregations", (payload) =>
	eachSeries(payload, (series, at) => {
		if (at < 3) {
			for (const label of series.labels as { value: string }[]) {
				label.value = `${label.value}-queue`;
			}
		}
	}),
);

/**
 * What a reader gets when the first of two charts fails and the second draws:
 * the first says so in its place, with nothing to focus or describe there, the
 * second is painted, and the legend keys only the second's series.
 */
async function firstChartFailed(shown: Shown, label: string): Promise<void> {
	await shown.frame.waitForSelector(".panel:nth-of-type(2) .plot canvas", { state: "attached" });
	await waitForInk(shown.frame, 0, 100);
	const [first, second] = (modelOf(TWO_CHARTS) as Extract<View, { kind: "chart" }>).panels;
	const panels = await shown.frame.$$eval(".panel", (nodes) => nodes.map((node) => ({ canvas: node.querySelector("canvas") !== null, focusable: node.querySelectorAll("[tabindex]").length, pictures: node.querySelectorAll("[role=img]").length, said: [...node.querySelectorAll("[role=status]")].map((said) => said.textContent) })));
	assert.equal(panels.length, 2, label);
	assert.deepEqual(panels[0], { canvas: false, focusable: 0, pictures: 0, said: [`Not drawn: ${notDrawnText(first)}`] }, label);
	assert.equal(panels[1].canvas, true, label);
	const ink = await plotInk(shown.frame, 0);
	assert.ok(ink && ink.painted > ink.area * 0.01, `${label}: the second chart painted ${ink?.painted} pixels`);
	// Every legend entry hides or shows a series a drawn chart has.
	assert.deepEqual(await texts(shown.frame, ".legend-label"), second.series.map((series) => series.label), label);
	await shown.frame.click(`.extra-toggle >> text="Data table"`);
	assert.equal((await texts(shown.frame, ".extra-section caption")).length, 2, `${label}: the data table has both charts`);
}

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
		const shown = await draw(chartIn(frame, { breakFrame: firstThrows }), TWO_CHARTS);
		await firstChartFailed(shown, label);
		await settle(shown, label);
	});
});

test("a chart whose first paint fails says so in its place, and the view's other charts stay drawn", async () => {
	// Measuring text fails on the first chart's canvas only, while the chart lays out its first frame.
	const firstPaintFails = `
const real = CanvasRenderingContext2D.prototype.measureText;
let first;
CanvasRenderingContext2D.prototype.measureText = function (text) {
	first ??= this.canvas;
	if (this.canvas === first) {
		throw new Error("text could not be measured, as the test asked");
	}
	return real.call(this, text);
};`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: firstPaintFails }), TWO_CHARTS);
		await firstChartFailed(shown, label);
		await settle(shown, label);
	});
});

test("a client that will not read canvas pixels back still draws every chart and value", async () => {
	// Reading a pixel back is refused, as a client that guards against fingerprinting can: only the view's own color probe reads one.
	const pixelsRefused = `
const real = CanvasRenderingContext2D.prototype.getImageData;
CanvasRenderingContext2D.prototype.getImageData = function (...area) {
	if (!this.canvas.isConnected) {
		throw new DOMException("The canvas may not be read", "SecurityError");
	}
	return real.apply(this, area);
};`;
	await inEachFrame(async (frame, label) => {
		const stacked = await draw(chartIn(frame, { breakFrame: pixelsRefused }), chartFixture("15-panel-bar-chart-stacked"));
		await waitForInk(stacked.frame, 0, 1000);
		assert.deepEqual(await texts(stacked.frame, ".extra-toggle"), ["Data table", "Query"], `${label} stacked`);
		await settle(stacked, `${label} stacked`);

		const number = await draw(chartIn(frame, { breakFrame: pixelsRefused }), chartFixture("17-panel-number"));
		await number.frame.waitForSelector(".stat-value");
		assert.deepEqual(await texts(number.frame, ".stat-value, .stat-exact"), ["50K", "50,495"], `${label} number`);
		await settle(number, `${label} number`);
	});
});

test("a redraw that loses every canvas leaves no zoom control or legend behind", async () => {
	// Canvases work until the test sets window.noCanvas.
	const canvasGoes = `
const real = HTMLCanvasElement.prototype.getContext;
HTMLCanvasElement.prototype.getContext = function (...args) {
	return window.noCanvas ? null : real.apply(this, args);
};`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: canvasGoes }), chartFixture("02-metrics-time-series-grouped"));
		await waitForInk(shown.frame, 0, 100);
		// A drag across the middle of the plot zooms to it.
		const plot = await (await shown.frame.waitForSelector(".plot .u-over")).boundingBox();
		assert.ok(plot, label);
		await pointAt(shown, ".plot .u-over", plot.x + plot.width * 0.3, plot.y + plot.height / 2);
		await shown.page.mouse.down();
		await shown.page.mouse.move(plot.x + plot.width * 0.7, plot.y + plot.height / 2, { steps: 8 });
		await shown.page.mouse.up();
		await shown.frame.waitForSelector(".zoom-bar:not([hidden])");
		assert.equal((await texts(shown.frame, ".zoom-reset")).length, 1, `${label}: no zoom control after a drag`);

		await shown.frame.evaluate(() => Object.assign(window, { noCanvas: true }));
		await shown.change({ theme: frame.theme === "dark" ? "light" : "dark" });
		await shown.frame.waitForSelector(".callout >> text=Not drawn");
		assert.deepEqual(await texts(shown.frame, ".zoom-bar, .legend"), [], label);
		await settle(shown, label);
	});
});

/** What the model makes of a call: the page shows its words, which src/chart/model.test.ts pins. */
function modelOf(call: { input: Record<string, unknown>; result: Record<string, unknown> }): View {
	return buildView(call.input as ToolInput, call.result as ToolResult);
}

test("series and rows the view cannot read are counted on the page, never shown as no data", async () => {
	await inEachFrame(async (frame, label) => {
		// Every series with its values under another name.
		const renamed = editedFixture("02-metrics-time-series-grouped", (payload) =>
			eachSeries(payload, (series) => {
				series.samples = series.values;
				delete series.values;
			}),
		);
		const none = await draw(chartIn(frame), renamed);
		await none.frame.waitForSelector(".message:not(.pending)");
		const empty = modelOf(renamed) as Extract<View, { kind: "empty" }>;
		assert.ok(empty.unread, `${label}: the model read the renamed series as no data`);
		assert.deepEqual(await texts(none.frame, ".message"), [emptyMessage(empty)], label);
		// The view's one live region says it too.
		assert.deepEqual(await liveTexts(none.frame), [emptyMessage(empty)], label);
		await settle(none, `${label} none readable`);

		// One series so: the others are drawn, and a line says one is not.
		const oneRenamed = editedFixture("02-metrics-time-series-grouped", (payload) =>
			eachSeries(payload, (series, at) => {
				if (at === 0) {
					series.samples = series.values;
					delete series.values;
				}
			}),
		);
		const one = await draw(chartIn(frame), oneRenamed);
		await waitForInk(one.frame, 0, 100);
		assert.equal((await texts(one.frame, ".legend-label")).length, 2, label);
		const drawn = modelOf(oneRenamed) as Extract<View, { kind: "chart" }>;
		assert.ok(drawn.unread, label);
		assert.ok((await texts(one.frame, ".panel-note")).includes(unreadNote(drawn.unread)), `${label}: no note of the series not drawn`);
		// Said once, in the view's one live region, and not again when a theme change draws the chart again.
		assert.deepEqual(await liveTexts(one.frame), [unreadNote(drawn.unread)], label);
		assert.deepEqual(await announcedDuring(one.frame, () => one.change({ theme: frame.theme === "dark" ? "light" : "dark" })), [], `${label}: announced again after a theme change`);
		await settle(one, `${label} one unreadable`);

		// A scalar row that is not a row.
		const badRow = editedFixture("03-metrics-scalar-grouped", (payload) => {
			const [entry] = ((payload.data as Record<string, unknown>).data as { results: { data: unknown[] }[] }).results;
			entry.data[1] = { service: "cart-svc", value: 6509.224 };
		});
		const rows = await draw(chartIn(frame), badRow);
		await rows.frame.waitForSelector(".bar-row");
		assert.equal((await texts(rows.frame, ".bar-label")).length, 2, label);
		const section = modelOf(badRow) as Extract<View, { kind: "scalar" }>;
		assert.ok(section.unread, label);
		assert.ok((await texts(rows.frame, ".panel-note")).includes(unreadNote(section.unread)), `${label}: no note of the row not shown`);
		assert.deepEqual(await liveTexts(rows.frame), [unreadNote(section.unread)], label);
		await settle(rows, `${label} scalar row`);
	});
});

test("a result that does not come is called late, not pending forever, and draws when it does come", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await show(chartIn(frame, { clock: true }));
		const call = chartFixture("02-metrics-time-series-grouped");
		await shown.input(call.input);
		await shown.frame.waitForSelector(".pending");
		await shown.page.clock.runFor(RESULT_WAIT_MS - 1_000);
		assert.deepEqual(await texts(shown.frame, ".message"), ["Running the query…"], `${label}: before the wait is over`);
		await shown.page.clock.runFor(2_000);
		assert.deepEqual(await texts(shown.frame, ".message"), [LATE_RESULT.chart], label);
		// One live region says it, and a redraw for a theme change does not say it again.
		assert.deepEqual(await liveTexts(shown.frame), [LATE_RESULT.chart], label);
		assert.deepEqual(await announcedDuring(shown.frame, () => shown.change({ theme: frame.theme === "dark" ? "light" : "dark" })), [], `${label}: announced again after a theme change`);
		assert.deepEqual(await liveTexts(shown.frame), [LATE_RESULT.chart], label);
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

test("an error while a chart draws again ends in a visible message, and what was drawn stays", async () => {
	// Every stroke the plot draws throws once the test sets window.failDraw, after the first frame is painted.
	const failingDraw = `
const real = CanvasRenderingContext2D.prototype.setLineDash;
CanvasRenderingContext2D.prototype.setLineDash = function (...args) {
	if (window.failDraw) {
		throw new Error("drawing failed, as the test asked");
	}
	return real.apply(this, args);
};`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: failingDraw }), chartFixture("02-metrics-time-series-grouped"));
		await waitForInk(shown.frame, 0, 100);
		await shown.frame.evaluate(() => Object.assign(window, { failDraw: true }));
		// Hiding a series draws the chart again, in a microtask past any catch.
		await shown.frame.click(".legend-item >> nth=0");
		await shown.frame.waitForSelector("[role=alert]");
		assert.deepEqual(await texts(shown.frame, "[role=alert]"), [`Display error: ${FAULT_TEXT}`], label);
		assert.deepEqual(await texts(shown.frame, ".title"), ["signoz_calls_total"], label);
		assert.equal((await texts(shown.frame, ".legend-label")).length, 3, label);
		await settle(shown, label, { errors: /drawing failed, as the test asked/, fault: true });
	});
});

test("an error in a host message the chart handles ends in a visible message, and the chart stays", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(chartIn(frame, { breakFrame: THEME_FAILS }), chartFixture("02-metrics-time-series-grouped"));
		await waitForInk(shown.frame, 0, 100);
		await shown.frame.evaluate(() => Object.assign(window, { failTheme: true }));
		await shown.change({ theme: frame.theme === "dark" ? "light" : "dark" });
		await shown.frame.waitForSelector("[role=alert]");
		assert.deepEqual(await texts(shown.frame, "[role=alert]"), [`Display error: ${FAULT_TEXT}`], label);
		assert.equal((await texts(shown.frame, ".legend-label")).length, 3, label);
		await settle(shown, label, { fault: true });
	});
});
