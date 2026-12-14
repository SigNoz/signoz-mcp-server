// Two result shapes. The waterfall: SigNoz's trace waterfall response, spans in
// tree order with their depths, the fields of pkg/types/spantypes
// waterfall_trace.go and waterfall_span.go at v0.151.0. The rows: what
// signoz_get_trace_details returns, SigNoz's raw query_range envelope, one row
// per span, newest first, the fields of pkg/querier/consume.go and
// tracestelemetryschema at the same release; signoz_render_trace returns it
// from a SigNoz without the waterfall endpoint. Both pinned releases are the
// ones the server and the e2e suite use; names are synthetic, and
// test_render_trace.py checks the fields against it.

import assert from "node:assert/strict";
import { test } from "node:test";

import { MAX_ROWS, SPAN_LIMIT, buildView, keyAction, labelSide, parseInstant, placement, rowLabel, rowWindow, rulerMarks, rulerTicks, spanDetails, unloadedWords, visibleRows, windowNote } from "./model.ts";
import type { ToolResult, Trace, View } from "./model.ts";

const TRACE = "4bf92f3577b34da6a3ce929d0e0e4736";

interface SpanSpec {
	id: string;
	parent?: string;
	name?: string;
	service?: string;
	/** Microseconds after 10:00:00 UTC. */
	at: number;
	/** Microseconds. */
	took: number;
	error?: boolean;
	extra?: Record<string, unknown>;
}

function row(spec: SpanSpec): Record<string, unknown> {
	const nanos = String(spec.at * 1000).padStart(9, "0");
	const timestamp = `2026-12-14T10:00:0${Math.floor(spec.at / 1e6)}.${nanos.slice(-9)}Z`;
	return {
		timestamp,
		data: {
			timestamp,
			trace_id: TRACE,
			span_id: spec.id,
			parent_span_id: spec.parent ?? "",
			name: spec.name ?? `op-${spec.id}`,
			kind: 2,
			kind_string: "Server",
			duration_nano: spec.took * 1000,
			has_error: spec.error === true,
			status_code: spec.error ? 2 : 1,
			status_code_string: spec.error ? "Error" : "Ok",
			status_message: spec.error ? "boom" : "",
			attributes: { "http.route": "/checkout", "http.status_code": 200 },
			resource: { "service.name": spec.service ?? "checkout-svc" },
			events: [],
			links: [],
			...spec.extra,
		},
	};
}

function result(specs: SpanSpec[], extra: { nextCursor?: string } = {}): { content: { type: string; text: string }[] } {
	// SigNoz returns spans newest first.
	const rows = specs.map(row).sort((a, b) => ((a.timestamp as string) < (b.timestamp as string) ? 1 : -1));
	const payload = { status: "success", data: { type: "raw", data: { results: [{ queryName: "A", nextCursor: extra.nextCursor ?? "", rows }] } } };
	return { content: [{ type: "text", text: JSON.stringify(payload) }] };
}

function trace(view: View): Trace {
	assert.equal(view.kind, "trace");
	return (view as Extract<View, { kind: "trace" }>).trace;
}

function shape(of: Trace): string[] {
	return of.spans.map((span) => `${"  ".repeat(span.depth)}${span.id}`);
}

test("spans are a tree in start order, children under their parent, each placed against the whole trace", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "root", at: 0, took: 1000 },
				{ id: "db", parent: "root", at: 600, took: 300, service: "postgres" },
				{ id: "auth", parent: "root", at: 100, took: 200, service: "auth-svc" },
				{ id: "cache", parent: "auth", at: 150, took: 50, service: "redis" },
			]),
		),
	);

	assert.deepEqual(shape(view), ["root", "  auth", "    cache", "  db"]);
	assert.equal(view.total, 1_000_000);
	assert.deepEqual(view.services, ["checkout-svc", "auth-svc", "redis", "postgres"]);
	const db = view.spans[3];
	assert.equal(db.start, 600_000);
	assert.deepEqual(placement(db, view.total), { left: 0.6, width: 0.3 });
	// A duration is written where the lane has room: after the bar, before it, or inside it.
	assert.deepEqual(
		view.spans.map((span) => labelSide(span, view.total)),
		["inside", "after", "after", "before"],
	);
	assert.equal(db.parent, 0);
	assert.deepEqual([db.position, db.siblings], [2, 2]);
	assert.equal(view.startText, "2026-12-14T10:00:00.000000000Z");
	assert.deepEqual(view.notes, []);
	// The result holds the whole trace as far as it knows: every row is a span, and none has children left out.
	assert.equal(view.totalSpans, 4);
	assert.equal(view.partial, false);
	assert.deepEqual(
		view.spans.map((span) => span.unloaded),
		[0, 0, 0, 0],
	);
});

test("a span whose parent is not in the result is drawn at the top level and marked", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "root", at: 0, took: 1000 },
				{ id: "lost", parent: "gone", at: 200, took: 100 },
				{ id: "child", parent: "lost", at: 250, took: 10 },
			]),
		),
	);

	assert.deepEqual(shape(view), ["root", "lost", "  child"]);
	const lost = view.spans[1];
	assert.equal(lost.orphan, true);
	assert.equal(lost.parent, null);
	assert.match(rowLabel(lost, "en-US"), /its parent span is not in this result/);
	assert.deepEqual(view.notes, ["1 span has a parent that is not in this result, so it is drawn at the top level and marked."]);
	assert.match(spanDetails(lost, view, "en-US").find(([label]) => label === "Parent span ID")?.[1] ?? "", /^gone \(not in this result\)$/);
});

test("a span that starts before its parent or ends after it is drawn where it ran, and says so", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "root", at: 100, took: 500 },
				{ id: "early", parent: "root", at: 0, took: 200 },
				{ id: "late", parent: "root", at: 400, took: 600 },
				{ id: "both", parent: "root", at: 50, took: 900 },
			]),
		),
	);

	const outside = Object.fromEntries(view.spans.map((span) => [span.id, span.outside]));
	assert.deepEqual(outside, { root: null, early: "before", both: "both", late: "after" });
	// The trace starts with the earliest span, not with the root.
	assert.equal(view.spans[0].start, 100_000);
	assert.equal(view.total, 1_000_000);
	assert.match(rowLabel(view.spans[1], "en-US"), /starts before its parent$/);
});

test("a trace of one zero-length span draws one row with no bar width", () => {
	const view = trace(buildView({ traceId: TRACE }, result([{ id: "only", at: 0, took: 0 }])));

	assert.equal(view.spans.length, 1);
	assert.equal(view.total, 0);
	assert.deepEqual(placement(view.spans[0], view.total), { left: 0, width: 0 });
	assert.deepEqual(rulerTicks(view.total), [0]);
	assert.equal(rowLabel(view.spans[0], "en-US"), "checkout-svc: op-only. 0 ns, starting at the start of the trace");
});

test("an error span is marked in words as well as color, with its status", () => {
	const view = trace(buildView({ traceId: TRACE }, result([{ id: "root", at: 0, took: 10, error: true }])));
	const [span] = view.spans;

	assert.equal(span.error, true);
	assert.match(rowLabel(span, "en-US"), /\. error$/);
	assert.equal(spanDetails(span, view, "en-US").find(([label]) => label === "Status")?.[1], "Error: boom");
});

test("a span's details carry its attributes, resource, events, and links from the result", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{
					id: "root",
					at: 0,
					took: 1000,
					extra: {
						events: [{ name: "exception", timeUnixNano: 1797242400000250000, attributes: { "exception.type": "Timeout" } }],
						links: [{ traceId: "aa", spanId: "bb" }],
					},
				},
			]),
		),
	);
	const [span] = view.spans;

	assert.deepEqual(span.attributes, [
		["http.route", "/checkout"],
		["http.status_code", "200"],
	]);
	assert.deepEqual(span.resource, [["service.name", "checkout-svc"]]);
	assert.equal(span.events.length, 1);
	assert.equal(span.events[0].name, "exception");
	// 250 µs after the span's start, give or take what a number holds of epoch nanoseconds.
	assert.ok(Math.abs((span.events[0].offset ?? 0) - 250_000) < 1_000, String(span.events[0].offset));
	assert.deepEqual(span.events[0].attributes, [["exception.type", "Timeout"]]);
	assert.deepEqual(span.links, [{ traceId: "aa", spanId: "bb", refType: "" }]);
});

test("start times keep every nanosecond, which epoch nanoseconds in a number would not", () => {
	assert.deepEqual(parseInstant("2026-12-14T10:00:00.000000001Z"), { seconds: 1797242400, nanos: 1 });
	assert.deepEqual(parseInstant("2026-12-14T15:30:00.5+05:30"), { seconds: 1797242400, nanos: 500_000_000 });
	assert.equal(parseInstant("yesterday"), null);

	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "a", at: 0, took: 0 },
				{ id: "b", at: 0, took: 0, extra: { timestamp: "2026-12-14T10:00:00.000000001Z" } },
			]),
		),
	);
	assert.deepEqual(
		view.spans.map((span) => span.start),
		[0, 1],
	);
});

test("spans that name each other as parents are drawn from the earliest, and duplicate ids keep the first", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "x", parent: "y", at: 10, took: 5 },
				{ id: "y", parent: "x", at: 20, took: 5 },
				{ id: "root", at: 0, took: 100 },
				{ id: "dup", parent: "root", at: 30, took: 5 },
				{ id: "dup", parent: "root", at: 40, took: 5, name: "second" },
				{ id: "kid", parent: "dup", at: 45, took: 1 },
			]),
		),
	);

	assert.deepEqual(shape(view), ["root", "  dup", "  dup", "    kid", "x", "  y"]);
	// A child of the shared id goes under the first span with it in the result, which SigNoz returns newest first.
	const kid = view.spans.find((span) => span.id === "kid");
	assert.equal(view.spans[kid?.parent as number].name, "second");
	assert.deepEqual(view.notes, [
		"1 group of spans names each other as parents. The earliest span of each group is drawn at the top level.",
		"1 span has the same id as another span. Children of that id are drawn under the one SigNoz returned first.",
	]);

	// a and b name each other; c names a and starts first. The loop is a and b, broken at a, and c stays a's child.
	const skewed = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "a", parent: "b", at: 10, took: 5 },
				{ id: "b", parent: "a", at: 20, took: 5 },
				{ id: "c", parent: "a", at: 0, took: 5 },
			]),
		),
	);
	assert.deepEqual(shape(skewed), ["a", "  c", "  b"]);
	assert.equal(skewed.spans[1].outside, "before");
	assert.deepEqual(skewed.notes, ["1 group of spans names each other as parents. The earliest span of each group is drawn at the top level."]);

	// A span that names itself is drawn at the top level, and says so.
	const itself = trace(buildView({ traceId: TRACE }, result([{ id: "s", parent: "s", at: 0, took: 5 }])));
	assert.deepEqual(shape(itself), ["s"]);
	assert.deepEqual(itself.notes, ["1 span names itself as its parent, so it is drawn at the top level."]);
});

test("a result that may be cut says so, and how many spans are unknown", () => {
	const specs = Array.from({ length: SPAN_LIMIT }, (_, index): SpanSpec => ({ id: `s${index}`, parent: index === 0 ? "" : "s0", at: index, took: 1 }));
	const full = trace(buildView({ traceId: TRACE }, result(specs)));
	assert.match(full.notes[0], /^SigNoz returned 1,000 spans, the most signoz_get_trace_details reads, newest first, so the trace may have more\. .*how many is not known\.$/);

	// SigNoz sets a cursor when a page is full; a cursor on a shorter result still means more spans.
	const paged = trace(buildView({ traceId: TRACE }, result([{ id: "root", at: 0, took: 1 }], { nextCursor: "abc" })));
	assert.equal(paged.notes[0], "SigNoz returned 1 span, newest first, and says the trace has more. Its earliest spans, often the root, can be missing, and how many is not known.");

	const whole = trace(buildView({ traceId: TRACE }, result([{ id: "root", at: 0, took: 1 }])));
	assert.deepEqual(whole.notes, []);
});

test("collapsing a span hides its subtree", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			result([
				{ id: "root", at: 0, took: 1000 },
				{ id: "auth", parent: "root", at: 100, took: 200 },
				{ id: "cache", parent: "auth", at: 150, took: 50 },
				{ id: "db", parent: "root", at: 600, took: 300 },
			]),
		),
	);
	const ids = (collapsed: number[]): string[] => visibleRows(view, new Set(collapsed)).map((entry) => entry.span.id);

	assert.deepEqual(ids([]), ["root", "auth", "cache", "db"]);
	assert.deepEqual(ids([1]), ["root", "auth", "db"]);
	assert.deepEqual(ids([0]), ["root"]);
	// A collapsed leaf has nothing to hide.
	assert.deepEqual(ids([2]), ["root", "auth", "cache", "db"]);
	assert.deepEqual(
		visibleRows(view, new Set([1])).map((entry) => [entry.span.id, entry.parent, entry.expanded]),
		[
			["root", true, true],
			["auth", true, false],
			["db", false, true],
		],
	);

	assert.deepEqual(visibleRows(view, new Set([0])), [{ span: view.spans[0], parent: true, expanded: false }]);
});

test("the waterfall draws MAX_ROWS rows at a time, and the arrow keys and the paging controls reach every row", () => {
	// A chain of 1,000 spans, each the child of the one before, and a root with 999 children.
	const chain = trace(buildView({ traceId: TRACE }, result(Array.from({ length: 1000 }, (_, index): SpanSpec => ({ id: `c${index}`, parent: index === 0 ? "" : `c${index - 1}`, at: index, took: 1000 - index })))));
	const wide = trace(buildView({ traceId: TRACE }, result(Array.from({ length: 1000 }, (_, index): SpanSpec => ({ id: `w${index}`, parent: index === 0 ? "" : "w0", at: index, took: 1 })))));
	for (const shown of [chain, wide]) {
		const rows = visibleRows(shown, new Set());
		assert.equal(rows.length, 1000);
		assert.deepEqual(rowWindow(rows.length, 0, 0), { from: 0, to: MAX_ROWS });
		assert.equal(windowNote(rows.length, 0, MAX_ROWS), "Showing rows 1 to 500 of 1,000. “Later rows” and the arrow keys reach the rest.");
		// End moves the focus to the last row, and the window moves so the row is drawn.
		assert.deepEqual(keyAction(rows, 0, "End"), { focus: 999 });
		assert.deepEqual(rowWindow(rows.length, 0, 999), { from: 500, to: 1000 });
		assert.deepEqual(keyAction(rows, 999, "Home"), { focus: 0 });
		// "Later rows" moves a whole window, which stops at the end; "Earlier rows" back.
		assert.deepEqual(rowWindow(rows.length, MAX_ROWS, null), { from: 500, to: 1000 });
		assert.deepEqual(rowWindow(rows.length, 900, null), { from: 500, to: 1000 });
		assert.equal(windowNote(rows.length, 500, 1000), "Showing rows 501 to 1,000 of 1,000. “Earlier rows” and the arrow keys reach the rest.");
	}

	const rows = visibleRows(chain, new Set());
	// Right on the last row drawn moves to its first child, the next row, and the window follows.
	assert.deepEqual(keyAction(rows, 499, "ArrowRight"), { focus: 500 });
	assert.deepEqual(rowWindow(rows.length, 0, 500), { from: 1, to: 501 });
	// Left closes an open span, and on a closed one moves to its parent.
	assert.deepEqual(keyAction(rows, 500, "ArrowLeft"), { open: false });
	const closed = visibleRows(chain, new Set([chain.spans[500].index]));
	assert.equal(closed.length, 501);
	assert.deepEqual(keyAction(closed, 500, "ArrowRight"), { open: true });
	assert.deepEqual(keyAction(visibleRows(wide, new Set()), 998, "ArrowLeft"), { focus: 0 });
	assert.deepEqual(keyAction(rows, 3, "Enter"), { select: true });
	assert.equal(keyAction(rows, 3, "a"), null);
	assert.equal(windowNote(10, 0, 10), null);
});

test("the ruler marks round steps across the trace, as many as fit the lane", () => {
	assert.deepEqual(rulerTicks(1_000_000), [0, 200_000, 400_000, 600_000, 800_000, 1_000_000]);
	assert.deepEqual(rulerTicks(730), [0, 200, 400, 600]);
	assert.deepEqual(rulerTicks(4_200_000_000), [0, 1e9, 2e9, 3e9, 4e9]);

	// Labels 7 px a character; a label sits right of its tick, or left of it when it would leave the lane.
	const measure = (label: string): number => label.length * 7;
	const labels = (width: number): [string, boolean][] => rulerMarks(100e6, width, measure).map((mark) => [mark.label, mark.end]);
	assert.deepEqual(labels(600), [
		["0 ns", false],
		["20 ms", false],
		["40 ms", false],
		["60 ms", false],
		["80 ms", false],
		["100 ms", true],
	]);
	// A 360 px frame leaves the lane about 160 px: a coarser step, so no two labels touch.
	assert.deepEqual(labels(160), [
		["0 ns", false],
		["100 ms", true],
	]);
	for (let width = 60; width <= 700; width += 7) {
		const spans = rulerMarks(100e6, width, measure).map((mark) => {
			const x = mark.share * width;
			const room = measure(mark.label) + 4;
			return mark.end ? [x - room, x] : [x, x + room];
		});
		for (const [index, [left, right]] of spans.entries()) {
			assert.ok(left >= 0 && right <= width, `a label leaves a ${width} px lane`);
			assert.ok(index === 0 || left >= spans[index - 1][1] + 6, `two labels touch in a ${width} px lane`);
		}
	}
});

test("a failed call, an empty trace, and a result of another shape each say what happened", () => {
	assert.deepEqual(buildView({ traceId: TRACE }, { isError: true, content: [{ type: "text", text: "SigNoz said no" }] }), { kind: "error", title: `Trace ${TRACE}`, message: "SigNoz said no" });
	assert.equal(buildView({ traceId: TRACE }, result([])).kind, "empty");
	const rowsOf = (rows?: unknown): ToolResult => ({ content: [{ type: "text", text: JSON.stringify({ data: { type: "raw", data: { results: [{ queryName: "A", ...(rows === undefined ? {} : { rows }) }] } } }) }] });
	assert.equal(buildView({ traceId: TRACE }, rowsOf(null)).kind, "empty");
	assert.equal(buildView({ traceId: TRACE }, rowsOf([])).kind, "empty");
	// Rows this view cannot read, or no rows key, are not a trace with no spans.
	assert.deepEqual(buildView({ traceId: TRACE }, rowsOf([null])), { kind: "unsupported", title: `Trace ${TRACE}`, message: "SigNoz returned 1 row that is not a span this view can read." });
	assert.equal(buildView({ traceId: TRACE }, rowsOf()).kind, "unsupported");
	// The spans it can read are drawn, and the rest are counted.
	const mixed = JSON.parse(result([{ id: "root", at: 0, took: 1 }]).content[0].text);
	mixed.data.data.results[0].rows.push(null, { timestamp: "2026-12-14T10:00:00Z" });
	assert.deepEqual(trace(buildView({ traceId: TRACE }, { structuredContent: mixed })).notes, ["2 rows of the result are not spans this view can read, so they are left out."]);
	assert.equal(buildView({ traceId: TRACE }, { content: [{ type: "text", text: JSON.stringify({ data: { type: "scalar", data: { results: [] } } }) }] }).kind, "unsupported");
	assert.equal(buildView({ traceId: TRACE }, { content: [{ type: "text", text: "not json" }] }).kind, "unsupported");
	// A host that hands over only structured content.
	const structured = JSON.parse(result([{ id: "root", at: 0, took: 1 }]).content[0].text);
	assert.equal(buildView({ traceId: TRACE }, { structuredContent: structured }).kind, "trace");
});

// The waterfall shape: SigNoz's response for POST /api/v4/traces/{id}/waterfall.

/** 10:00:00 UTC on 2026-12-14, in Unix milliseconds. */
const T0 = Date.UTC(2026, 11, 14, 10);

interface WaterfallSpec {
	id: string;
	parent?: string;
	level: number;
	/** The span's subtree, itself included, in the whole trace. */
	subtree?: number;
	name?: string;
	service?: string;
	/** Milliseconds after T0: SigNoz sends starts in whole milliseconds. */
	at: number;
	/** Microseconds. */
	took: number;
	error?: boolean;
	extra?: Record<string, unknown>;
}

function waterfallSpan(spec: WaterfallSpec): Record<string, unknown> {
	const subtree = spec.subtree ?? 1;
	return {
		trace_id: TRACE,
		span_id: spec.id,
		parent_span_id: spec.parent ?? "",
		name: spec.name ?? `op-${spec.id}`,
		kind_string: "Server",
		time_unix: T0 + spec.at,
		duration_nano: spec.took * 1000,
		has_error: spec.error === true,
		status_code: spec.error ? 2 : 1,
		status_code_string: spec.error ? "Error" : "Ok",
		status_message: spec.error ? "boom" : "",
		attributes: { "http.route": "/checkout" },
		resource: { "service.name": spec.service ?? "checkout-svc" },
		scope: {},
		events: [],
		references: [],
		flags: 0,
		is_remote: "",
		trace_state: "",
		level: spec.level,
		has_children: subtree > 1,
		sub_tree_node_count: subtree,
		...spec.extra,
	};
}

function waterfall(specs: WaterfallSpec[], data: Record<string, unknown> = {}): { content: { type: string; text: string }[] } {
	const spans = specs.map(waterfallSpan);
	const ends = spans.map((span) => (span.time_unix as number) + Math.ceil((span.duration_nano as number) / 1e6));
	const payload = {
		status: "success",
		data: {
			startTimestampMillis: Math.min(...spans.map((span) => span.time_unix as number)),
			endTimestampMillis: Math.max(...ends),
			rootServiceName: "checkout-svc",
			rootServiceEntryPoint: "op-root",
			totalSpansCount: spans.length,
			totalErrorSpansCount: 0,
			spans,
			hasMissingSpans: false,
			uncollapsedSpans: null,
			hasMore: false,
			webUrl: `https://signoz.example.com/trace/${TRACE}`,
			...data,
		},
	};
	return { content: [{ type: "text", text: JSON.stringify(payload) }] };
}

test("a whole trace from SigNoz's waterfall is drawn in its order, at its depths, against the whole trace", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			waterfall([
				{ id: "root", level: 0, subtree: 4, at: 0, took: 1000_000 },
				// SigNoz's order stands even where it is not start order: the view does not sort again.
				{ id: "db", parent: "root", level: 1, at: 600, took: 300_000, service: "postgres" },
				{ id: "auth", parent: "root", level: 1, subtree: 2, at: 100, took: 200_000, service: "auth-svc" },
				{
					id: "cache",
					parent: "auth",
					level: 2,
					at: 150,
					took: 50_000,
					service: "redis",
					extra: {
						events: [{ name: "miss", timeUnixNano: (T0 + 150) * 1e6 + 20_000_000, attributeMap: { key: "user:1" } }],
						references: [{ traceId: TRACE, spanId: "auth", refType: "CHILD_OF" }],
					},
				},
			]),
		),
	);

	assert.deepEqual(shape(view), ["root", "  db", "  auth", "    cache"]);
	assert.deepEqual(
		view.spans.map((span) => span.parent),
		[null, 0, 0, 2],
	);
	assert.deepEqual(view.spans[0].children, [1, 2]);
	assert.deepEqual([view.spans[2].position, view.spans[2].siblings], [2, 2]);
	assert.deepEqual(view.services, ["checkout-svc", "postgres", "auth-svc", "redis"]);
	// Starts are whole milliseconds from the trace's start, durations nanoseconds.
	assert.equal(view.spans[1].start, 600_000_000);
	assert.equal(view.total, 1_000_000_000);
	assert.deepEqual(placement(view.spans[1], view.total), { left: 0.6, width: 0.3 });
	assert.equal(view.startText, "2026-12-14T10:00:00.000Z");
	const cache = view.spans[3];
	assert.deepEqual(cache.events, [{ name: "miss", offset: 20_000_000, attributes: [["key", "user:1"]] }]);
	assert.deepEqual(cache.links, [{ traceId: TRACE, spanId: "auth", refType: "CHILD_OF" }]);
	assert.equal(view.totalSpans, 4);
	assert.equal(view.partial, false);
	assert.deepEqual(
		view.spans.map((span) => span.unloaded),
		[0, 0, 0, 0],
	);
	assert.deepEqual(view.notes, []);
	// Every span with children opens and closes, as in the rows shape.
	assert.deepEqual(
		visibleRows(view, new Set([2])).map((row) => [row.span.id, row.parent, row.expanded]),
		[
			["root", true, true],
			["db", false, true],
			["auth", true, false],
		],
	);
});

test("starts in whole milliseconds: an end less than a millisecond past its parent's is not called outside it", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			waterfall([
				{ id: "root", level: 0, subtree: 3, at: 10, took: 5_000 },
				// Both may start up to a millisecond later than SigNoz says; this one may well end inside its parent.
				{ id: "close", parent: "root", level: 1, at: 11, took: 4_300 },
				{ id: "past", parent: "root", level: 1, at: 11, took: 6_000 },
			]),
		),
	);

	assert.deepEqual(
		view.spans.map((span) => span.outside),
		[null, null, "after"],
	);
});

test("a window of a larger trace says how many spans the trace has, how many are loaded, and that the view cannot load the rest", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			waterfall(
				[
					{ id: "root", level: 0, subtree: 50_000, at: 0, took: 9_000_000 },
					{ id: "auth", parent: "root", level: 1, subtree: 3, at: 100, took: 200_000 },
					{ id: "token", parent: "auth", level: 2, at: 120, took: 50_000 },
					{ id: "session", parent: "auth", level: 2, at: 180, took: 50_000 },
					{ id: "batch", parent: "root", level: 1, subtree: 49_996, at: 400, took: 8_000_000 },
				],
				// SigNoz's bounds cover the whole trace, also the spans the window leaves out.
				{ totalSpansCount: 50_000, totalErrorSpansCount: 12, hasMore: true, uncollapsedSpans: ["root", "auth"], endTimestampMillis: T0 + 12_000 },
			),
		),
	);

	assert.equal(view.totalSpans, 50_000);
	assert.equal(view.partial, true);
	assert.equal(view.total, 12_000_000_000);
	assert.deepEqual(view.notes, [
		"SigNoz returned 5 of this trace's 50,000 spans, from the root down in tree order. The other 49,995 are not loaded, and this view cannot load them; the SigNoz trace page can. A span marked with a count, such as “+12”, has that many spans below it that are not loaded.",
	]);
	// The spans left out are counted where they are cut off, once: not again on each span above.
	assert.deepEqual(
		view.spans.map((span) => [span.id, span.unloaded]),
		[
			["root", 0],
			["auth", 0],
			["token", 0],
			["session", 0],
			["batch", 49_995],
		],
	);
});

test("trace bounds that are a length, not Unix milliseconds, are drawn from the first span, as the SigNoz UI draws them", () => {
	const spans: WaterfallSpec[] = [
		{ id: "root", level: 0, subtree: 2, at: 0, took: 2_000_000 },
		{ id: "child", parent: "root", level: 1, at: 500, took: 1_000_000 },
	];
	// Bounds in Unix milliseconds, wider than the spans returned: the window is drawn against the whole trace.
	const absolute = trace(buildView({ traceId: TRACE }, waterfall(spans, { startTimestampMillis: T0, endTimestampMillis: T0 + 4_000 })));
	assert.equal(absolute.total, 4_000_000_000);
	assert.equal(absolute.spans[1].start, 500_000_000);
	// The same trace with its bounds as a length from 0.
	const length = trace(buildView({ traceId: TRACE }, waterfall(spans, { startTimestampMillis: 0, endTimestampMillis: 4_000 })));
	assert.equal(length.total, 4_000_000_000);
	assert.equal(length.spans[1].start, 500_000_000);
	assert.equal(length.startText, "2026-12-14T10:00:00.000Z");
});

test("a span whose children SigNoz did not return is not drawn as one that opens, and says what is not loaded", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			waterfall(
				[
					{ id: "root", level: 0, subtree: 40, at: 0, took: 9_000 },
					{ id: "batch", parent: "root", level: 1, subtree: 38, at: 4, took: 8_000, name: "process batch" },
					// No count from SigNoz: the view still knows its children are not here.
					{ id: "flush", parent: "root", level: 1, at: 5, took: 1_000, extra: { has_children: true, sub_tree_node_count: undefined } },
				],
				{ totalSpansCount: 40, hasMore: true },
			),
		),
	);
	const rows = visibleRows(view, new Set());
	const batch = rows.findIndex((row) => row.span.id === "batch");

	assert.deepEqual([rows[batch].parent, rows[batch].expanded], [false, true]);
	// Right does not open it: there is nothing to show. Left still moves to its parent.
	assert.deepEqual(keyAction(rows, batch, "ArrowRight"), { focus: batch });
	assert.deepEqual(keyAction(rows, batch, "ArrowLeft"), { focus: 0 });
	assert.equal(view.spans[batch].unloaded, 37);
	assert.match(rowLabel(view.spans[batch], "en-US"), /\. 37 spans below it are not loaded$/);
	assert.deepEqual(
		spanDetails(view.spans[batch], view, "en-US").find(([label]) => label === "Not loaded"),
		["Not loaded", "37 spans below it are not loaded. This view cannot load them."],
	);
	const flush = view.spans.find((span) => span.id === "flush");
	assert.equal(flush?.unloaded, null);
	assert.equal(unloadedWords(flush as (typeof view.spans)[number], "en-US"), "the spans below it are not loaded");
	assert.equal(unloadedWords(view.spans[0], "en-US"), "", "the root's loaded children are not reported as missing");
});

test("SigNoz's stand-in for a parent it has no record of is drawn as Missing Span and marked", () => {
	const standIn = { name: "Missing Span", resource: {}, kind_string: "", status_code_string: "", attributes: {} };
	const view = trace(
		buildView(
			{ traceId: TRACE },
			waterfall(
				[
					{ id: "root", level: 0, subtree: 1, at: 0, took: 9_000 },
					{ id: "gone", level: 0, subtree: 2, at: 3, took: 2_000, extra: standIn },
					{ id: "orphan", parent: "gone", level: 1, at: 3, took: 2_000, service: "worker" },
					// A recorded span that happens to have the name is a span like any other.
					{ id: "named", level: 0, at: 5, took: 1_000, name: "Missing Span", service: "worker" },
				],
				{ totalSpansCount: 3, hasMissingSpans: true },
			),
		),
	);

	assert.deepEqual(
		view.spans.map((span) => [span.id, span.placeholder]),
		[
			["root", false],
			["gone", true],
			["orphan", false],
			["named", false],
		],
	);
	assert.equal(view.spans[2].parent, 1);
	assert.deepEqual(view.services, ["checkout-svc", "worker"]);
	assert.deepEqual(view.notes, ["SigNoz has no record of 1 span that other spans name as their parent; it is drawn as “Missing Span” and marked, with those spans under it."]);
	assert.match(rowLabel(view.spans[1], "en-US"), /SigNoz has no record of this span/);
});

test("a waterfall with no spans, spans this view cannot read, or a window that starts below the root each say so", () => {
	assert.equal(buildView({ traceId: TRACE }, waterfall([], { totalSpansCount: 0, startTimestampMillis: 0, endTimestampMillis: 0 })).kind, "empty");
	const unreadable = JSON.parse(waterfall([{ id: "root", level: 0, at: 0, took: 1 }]).content[0].text) as { data: { spans: unknown[] } };
	unreadable.data.spans = [null, { name: "no id", level: 0 }];
	assert.deepEqual(buildView({ traceId: TRACE }, { structuredContent: unreadable }), {
		kind: "unsupported",
		title: `Trace ${TRACE}`,
		message: "SigNoz returned 2 spans that are not in a shape this view can read.",
	});
	const mixed = JSON.parse(waterfall([{ id: "root", level: 0, at: 0, took: 1 }]).content[0].text) as { data: { spans: unknown[] } };
	mixed.data.spans.push({ span_id: "no level" });
	assert.deepEqual(trace(buildView({ traceId: TRACE }, { structuredContent: mixed })).notes, ["1 span of the result is not in a shape this view can read, so it is left out."]);

	// A window whose first spans sit below spans it does not hold.
	const below = trace(
		buildView(
			{ traceId: TRACE },
			waterfall(
				[
					{ id: "deep", parent: "above", level: 3, at: 0, took: 1 },
					{ id: "deeper", parent: "deep", level: 4, at: 0, took: 1 },
				],
				{ totalSpansCount: 900, hasMore: true },
			),
		),
	);
	assert.deepEqual(
		below.spans.map((span) => [span.id, span.orphan, span.parent]),
		[
			["deep", true, null],
			["deeper", false, 0],
		],
	);
	assert.match(below.notes[1], /^1 span has a parent that is not in this result/);
});
