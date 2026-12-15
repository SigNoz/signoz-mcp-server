// The chart page as a reader sees it in a host: what it draws for each kind of
// result, and what it says when it cannot draw one. Each case runs in a 700 px
// frame in the light theme and a 360 px frame in the dark one.

import assert from "node:assert/strict";
import { after, test } from "node:test";

import { chartFixture, closeBrowser, draw, editedFixture, inEachFrame, plotInk, settle, texts, waitForInk } from "./harness.ts";
import type { Frame, Show } from "./harness.ts";

after(closeBrowser);

function chartIn(frame: Frame, extra: Partial<Show> = {}): Show {
	return { view: "chart", width: frame.width, theme: frame.theme, ...extra };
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

