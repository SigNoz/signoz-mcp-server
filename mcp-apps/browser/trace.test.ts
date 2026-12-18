// The trace page as a reader sees it in a host: the waterfall it draws, its
// highlights, and what it says when it cannot draw a trace. Each case runs in
// a 700 px frame in the light theme and a 360 px frame in the dark one.

import assert from "node:assert/strict";
import { after, test } from "node:test";

import type { Frame as PageFrame } from "playwright-core";

import { FAULT_TEXT, LATE_RESULT, RESULT_WAIT_MS } from "../src/shared/fallbacks.ts";
import { TRACE, fromRoot, item, result, summary } from "../src/trace/fixtures.ts";
import type { SpanSpec } from "../src/trace/fixtures.ts";
import { HIGHLIGHTS_UNREAD } from "../src/trace/model.ts";
import { THEME_FAILS, announcedDuring, closeBrowser, draw, inEachFrame, liveTexts, settle, show, texts } from "./harness.ts";
import type { Frame, Show } from "./harness.ts";

after(closeBrowser);

function traceIn(frame: Frame, extra: Partial<Show> = {}): Show {
	return { view: "trace", width: frame.width, theme: frame.theme, ...extra };
}

const input = { traceId: TRACE };

/** Four of a trace's 300 spans, from the root, with SigNoz's highlights of the whole trace. */
const LOADED: SpanSpec[] = [
	{ id: "root", level: 0, below: 299, at: 0, took: 5000 },
	{ id: "auth", parent: "root", level: 1, below: 1, at: 100, took: 1000, service: "auth-svc" },
	{ id: "cache", parent: "auth", level: 2, at: 300, took: 50, service: "redis" },
	{ id: "inv", parent: "root", level: 1, at: 1200, took: 40, service: "inventory-svc", unmarked: "http_5xx" },
];
const charge = { ...item({ id: "e1", parent: "auth", level: 7, at: 4000, took: 400, service: "payment-svc", name: "charge card", error: true }), treeStats: { level: 7, childCount: 0, subtreeSpanCount: 0, ownTimeNano: 400e6, errorAncestorCount: 0 } };
const partial = {
	summary: summary(300, 5000),
	items: LOADED.map(item),
	traceSpanCount: 300,
	pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, scope: "all", cursor: "c" } } },
};
const highlights = {
	errorOrigins: { items: [charge], total: 12 },
	unmarkedFailures: { items: [item(LOADED[3])], total: 1 },
	timeSpent: { items: [charge], total: 40 },
};

/** Each bar's box, the lane it sits in, and the row's text, for the rows of the tree. */
function bars(frame: PageFrame, selector: string): Promise<{ text: string; bar: { left: number; width: number }; lane: { left: number; width: number } }[]> {
	return frame.$$eval(selector, (rows) =>
		rows.map((row) => {
			const bar = (row.querySelector(".bar") as HTMLElement).getBoundingClientRect();
			const lane = (row.querySelector(".lane") as HTMLElement).getBoundingClientRect();
			return { text: row.querySelector(".labels")?.textContent ?? "", bar: { left: bar.left, width: bar.width }, lane: { left: lane.left, width: lane.width } };
		}),
	);
}

test("the waterfall draws each span as a bar placed by its start and length on the ruler, in tree order", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(traceIn(frame), { input, result: result({ ...partial, highlights }) as Record<string, unknown> });
		await shown.frame.waitForSelector(".rows .row");
		const rows = await bars(shown.frame, ".rows .row");
		assert.deepEqual(
			rows.map((row) => row.text),
			["checkout-svcop-root", "auth-svcop-auth", "redisop-cache", "inventory-svcop-inv"],
			label,
		);
		// The trace runs 5 s: each bar starts and ends where its span does, to a pixel.
		for (const [at, row] of rows.entries()) {
			const span = LOADED[at];
			assert.ok(row.bar.width > 0, `${label}: ${span.id} has no width`);
			assert.ok(Math.abs(row.bar.left - row.lane.left - (span.at / 5000) * row.lane.width) <= 1, `${label}: ${span.id} starts at ${row.bar.left - row.lane.left} px of ${row.lane.width}`);
			assert.ok(Math.abs(row.bar.width - Math.max((span.took / 5000) * row.lane.width, 0)) <= 2, `${label}: ${span.id} is ${row.bar.width} px wide`);
		}
		// The ruler marks steps across the same lane.
		const ticks = await shown.frame.$$eval(".ruler-lane .tick", (nodes) => nodes.map((node) => node.getBoundingClientRect().left));
		const lane = await shown.frame.$eval(".ruler-lane", (node) => node.getBoundingClientRect());
		assert.ok(ticks.length >= 2, `${label}: ${ticks.length} ruler marks`);
		assert.ok(
			ticks.every((left) => left >= lane.left - 1 && left <= lane.right + 1),
			`${label}: a ruler mark off the lane`,
		);
		await settle(shown, label);
	});
});

test("the highlights block lists SigNoz's highlights, and one chosen with the keyboard opens its details", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(traceIn(frame), { input, result: result({ ...partial, highlights }) as Record<string, unknown> });
		await shown.frame.waitForSelector(".highlights .highlight");
		assert.deepEqual(await texts(shown.frame, ".highlights-counts"), ["1 of 12 error origins · 1 unmarked failure · 1 of 40 time-spent groups"], label);
		const marks = await bars(shown.frame, ".highlights .highlight");
		assert.equal(marks.length, 2, label);
		// The span the tree does not load sits on the ruler at its start, 4 s into the 5 s trace.
		assert.ok(Math.abs(marks[0].bar.left - marks[0].lane.left - 0.8 * marks[0].lane.width) <= 1 && marks[0].bar.width > 0, `${label}: ${JSON.stringify(marks[0])}`);

		await shown.frame.focus(".highlights .highlight >> nth=0");
		await shown.page.keyboard.press("Enter");
		await shown.frame.waitForSelector(".details-title");
		assert.deepEqual(await texts(shown.frame, ".details-title"), ["payment-svc: charge card"], label);
		assert.equal(await shown.frame.getAttribute(".highlights .highlight >> nth=0", "aria-pressed"), "true", label);

		// A highlight the tree loads selects its row.
		await shown.frame.focus(".highlights .highlight >> nth=1");
		await shown.page.keyboard.press("Space");
		await shown.frame.waitForSelector(".rows .row.selected");
		assert.deepEqual(await texts(shown.frame, ".rows .row.selected .labels"), ["inventory-svcop-inv"], label);
		assert.deepEqual(await texts(shown.frame, ".details-title"), ["inventory-svc: op-inv"], label);
		await settle(shown, label);
	});
});


test("a partial trace without highlights says they could not be read; a whole trace and one with them do not", async () => {
	await inEachFrame(async (frame, label) => {
		const without = await draw(traceIn(frame), { input, result: result(partial) as Record<string, unknown> });
		await without.frame.waitForSelector(".rows .row");
		assert.ok((await texts(without.frame, "[role=status]")).includes(`No highlights: ${HIGHLIGHTS_UNREAD}`), `${label}: no word that the highlights could not be read`);
		await settle(without, `${label} without`);

		for (const [name, call] of [
			["with highlights", result({ ...partial, highlights })],
			["whole", fromRoot(LOADED.map((span) => ({ ...span, below: 0 })))],
		] as const) {
			const shown = await draw(traceIn(frame), { input, result: call as Record<string, unknown> });
			await shown.frame.waitForSelector(".rows .row");
			assert.ok(!(await shown.frame.evaluate(() => document.body.innerText)).includes(HIGHLIGHTS_UNREAD), `${label} ${name}: says the highlights could not be read`);
			await settle(shown, `${label} ${name}`);
		}
	});
});

test("a failed call, an empty trace, and a result of another shape each say what happened", async () => {
	await inEachFrame(async (frame, label) => {
		const failed = await draw(traceIn(frame), { input, result: { isError: true, content: [{ type: "text", text: "SigNoz said no" }] } });
		await failed.frame.waitForSelector("[role=alert]");
		assert.deepEqual(await texts(failed.frame, "[role=alert]"), ["Could not read the trace: SigNoz said no"], label);
		await settle(failed, `${label} error`);

		const empty = await draw(traceIn(frame), { input, result: fromRoot([]) as Record<string, unknown> });
		await empty.frame.waitForSelector(".message:not(.pending)");
		assert.deepEqual(await texts(empty.frame, ".message"), ["SigNoz returned no spans for this trace ID."], label);
		await settle(empty, `${label} empty`);

		const other = await draw(traceIn(frame), { input, result: { content: [{ type: "text", text: "not json" }] } });
		await other.frame.waitForSelector(".message:not(.pending)");
		assert.deepEqual(await texts(other.frame, ".message"), ["This result holds no spans in a shape this view reads."], label);
		await settle(other, `${label} other shape`);
	});
});


test("a host that connects and sends no result gets a late message, and the trace draws when it comes", async () => {
	await inEachFrame(async (frame, label) => {
		// The handshake only: no arguments, no result.
		const shown = await show(traceIn(frame, { clock: true }));
		await shown.frame.waitForSelector(".pending");
		await shown.page.clock.runFor(RESULT_WAIT_MS + 1_000);
		assert.deepEqual(await texts(shown.frame, ".message"), [LATE_RESULT.trace], label);
		// One live region says it, and a redraw for a new locale does not say it again.
		assert.deepEqual(await liveTexts(shown.frame), [LATE_RESULT.trace], label);
		assert.deepEqual(await announcedDuring(shown.frame, () => shown.change({ locale: "en-GB" })), [], `${label}: announced again after a locale change`);
		assert.deepEqual(await liveTexts(shown.frame), [LATE_RESULT.trace], label);
		await shown.input(input);
		await shown.result(result({ ...partial, highlights }) as Record<string, unknown>);
		await shown.frame.waitForSelector(".rows .row");
		assert.deepEqual(await texts(shown.frame, ".message.pending"), [], label);
		assert.ok(!(await shown.frame.evaluate(() => document.body.innerText)).includes(LATE_RESULT.trace), `${label}: still says the result is late`);
		await settle(shown, label);
	});
});

test("an error while the waterfall is built ends in a visible message, and what was drawn stays", async () => {
	// Drawing a tree row fails.
	const failingRow = `
const real = Element.prototype.setAttribute;
Element.prototype.setAttribute = function (name, value) {
	if (name === "aria-level") {
		throw new Error("a row could not be drawn, as the test asked");
	}
	return real.call(this, name, value);
};`;
	await inEachFrame(async (frame, label) => {
		const shown = await draw(traceIn(frame, { breakFrame: failingRow }), { input, result: result({ ...partial, highlights }) as Record<string, unknown> });
		await shown.frame.waitForSelector("[role=alert]");
		assert.deepEqual(await texts(shown.frame, "[role=alert]"), [`Display error: ${FAULT_TEXT}`], label);
		assert.deepEqual(await texts(shown.frame, ".title"), [`Trace ${TRACE}`], label);
		await settle(shown, label, { errors: /as the test asked/, fault: true });
	});
});

test("an error in a host message the waterfall handles ends in a visible message, and the waterfall stays", async () => {
	await inEachFrame(async (frame, label) => {
		const shown = await draw(traceIn(frame, { breakFrame: THEME_FAILS }), { input, result: result({ ...partial, highlights }) as Record<string, unknown> });
		await shown.frame.waitForSelector(".rows .row");
		await shown.frame.evaluate(() => Object.assign(window, { failTheme: true }));
		await shown.change({ theme: frame.theme === "dark" ? "light" : "dark" });
		await shown.frame.waitForSelector("[role=alert]");
		assert.deepEqual(await texts(shown.frame, "[role=alert]"), [`Display error: ${FAULT_TEXT}`], label);
		assert.equal((await texts(shown.frame, ".rows .row")).length, 4, label);
		await settle(shown, label, { fault: true });
	});
});
