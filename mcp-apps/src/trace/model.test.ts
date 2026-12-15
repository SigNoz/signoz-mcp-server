// signoz_render_trace results as the server builds them from SigNoz's trace
// detail routes: the summary, compact span list items ({span, treeStats}) in
// tree order, and with spanId the span's parents and the span whole. The
// fields are those of pkg/types/spantypes at the pinned release; names are
// synthetic, and test_render_trace.py checks the fields against it.

import assert from "node:assert/strict";
import { test } from "node:test";

import { MAX_ROWS, buildView, highlightDetails, highlightLabel, highlightsHeading, keyAction, labelSide, partCount, pendingTitle, placement, reasonLabel, rowLabel, rowWindow, rulerMarks, rulerTicks, spanDetails, unloadedWords, visibleRows, windowNote } from "./model.ts";
import type { ToolResult, Trace, View } from "./model.ts";

const TRACE = "4bf92f3577b34da6a3ce929d0e0e4736";
/** 10:00:00 UTC on 2026-12-14, in Unix milliseconds. */
const T0 = Date.UTC(2026, 11, 14, 10);

interface SpanSpec {
	id: string;
	parent?: string;
	level: number;
	/** Spans below it in the whole trace. */
	below?: number;
	name?: string;
	service?: string;
	/** Milliseconds after T0. */
	at: number;
	/** Milliseconds. */
	took: number;
	error?: boolean;
	unmarked?: string;
}

/** A compact span list item as the server sends it: what the waterfall draws, and nothing else. */
function item(spec: SpanSpec): Record<string, unknown> {
	return {
		span: {
			span_id: spec.id,
			parent_span_id: spec.parent ?? "",
			name: spec.name ?? `op-${spec.id}`,
			"service.name": spec.service ?? "checkout-svc",
			kind_string: "Server",
			time_unix: T0 + spec.at,
			duration_nano: spec.took * 1e6,
			has_error: spec.error === true,
			status_code_string: spec.error ? "Error" : "Ok",
			status_message: spec.error ? "boom" : "",
		},
		treeStats: { level: spec.level, childCount: 0, subtreeSpanCount: spec.below ?? 0, ownTimeNano: 0, errorAncestorCount: 0 },
		...(spec.unmarked ? { unmarkedFailureKind: spec.unmarked } : {}),
	};
}

function summary(totalSpans: number, endMs: number, extra: Record<string, unknown> = {}): Record<string, unknown> {
	return { startTimestampMillis: T0, endTimestampMillis: T0 + endMs, totalSpansCount: totalSpans, totalErrorSpansCount: 0, hasMissingSpans: false, rootServiceName: "checkout-svc", ...extra };
}

/** A result as signoz_render_trace returns it: block 0 is the structured content as JSON. */
function result(envelope: Record<string, unknown>): ToolResult {
	return { content: [{ type: "text", text: JSON.stringify({ traceId: TRACE, ...envelope }) }] };
}

/** A whole trace or its first page, from the root. */
function fromRoot(specs: SpanSpec[], totalSpans = specs.length, endMs?: number): ToolResult {
	const end = endMs ?? Math.max(0, ...specs.map((spec) => spec.at + spec.took));
	const more = specs.length < totalSpans;
	return result({ summary: summary(totalSpans, end), items: specs.map(item), traceSpanCount: totalSpans, pagination: more ? { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, scope: "all", cursor: "c" } } } : { hasMore: false } });
}

function trace(view: View): Trace {
	assert.equal(view.kind, "trace");
	return (view as Extract<View, { kind: "trace" }>).trace;
}

function shape(of: Trace): string[] {
	return of.spans.map((span) => `${"  ".repeat(span.depth)}${span.id}`);
}

test("spans are drawn in SigNoz's tree order and depths, each placed against the whole trace", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			fromRoot([
				{ id: "root", level: 0, below: 3, at: 0, took: 1000 },
				{ id: "auth", parent: "root", level: 1, below: 1, at: 100, took: 200, service: "auth-svc" },
				{ id: "cache", parent: "auth", level: 2, at: 150, took: 50, service: "redis" },
				{ id: "db", parent: "root", level: 1, at: 600, took: 300, service: "postgres" },
			]),
		),
	);

	assert.deepEqual(shape(view), ["root", "  auth", "    cache", "  db"]);
	assert.equal(view.total, 1_000_000_000);
	assert.deepEqual(view.services, ["checkout-svc", "auth-svc", "redis", "postgres"]);
	const db = view.spans[3];
	assert.equal(db.start, 600_000_000);
	assert.deepEqual(placement(db, view.total), { left: 0.6, width: 0.3 });
	// A duration is written where the lane has room: after the bar, before it, or inside it.
	assert.deepEqual(
		view.spans.map((span) => labelSide(span, view.total)),
		["inside", "after", "after", "before"],
	);
	assert.equal(db.parent, 0);
	assert.deepEqual([db.position, db.siblings], [2, 2]);
	assert.equal(view.startText, "2026-12-14T10:00:00.000Z");
	assert.equal(view.traceId, TRACE);
	assert.deepEqual(view.notes, []);
	assert.equal(view.totalSpans, 4);
	assert.equal(view.partial, false);
	assert.equal(view.focus, null);
	assert.deepEqual(
		view.spans.map((span) => span.unloaded),
		[0, 0, 0, 0],
	);
});

test("the trace's bounds from SigNoz place every bar, also past the spans the result holds", () => {
	// The trace runs 5 s; the loaded spans end at 1 s.
	const view = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "root", level: 0, at: 0, took: 1000 }], 1, 5000)));
	assert.equal(view.total, 5_000_000_000);
	assert.deepEqual(placement(view.spans[0], view.total), { left: 0, width: 0.2 });

	// Spans that start a second into the trace, as below a parent list cut short, start a second in.
	const later = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "deep", level: 3, at: 1000, took: 1000 }], 10, 5000)));
	assert.equal(later.spans[0].start, 1_000_000_000);
	assert.equal(later.startText, "2026-12-14T10:00:00.000Z");
});

test("the first page of a larger trace says how many spans are loaded, and each cut-off subtree how many are not", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			fromRoot(
				[
					{ id: "root", level: 0, below: 9_999, at: 0, took: 1000 },
					{ id: "a", parent: "root", level: 1, below: 4, at: 10, took: 100 },
					{ id: "a1", parent: "a", level: 2, below: 0, at: 20, took: 10 },
					{ id: "b", parent: "root", level: 1, below: 50, at: 200, took: 100 },
				],
				10_000,
			),
		),
	);

	assert.equal(view.partial, true);
	assert.equal(view.totalSpans, 10_000);
	// subtreeSpanCount counts the spans below a span, not the span itself.
	assert.deepEqual(
		view.spans.map((span) => [span.id, span.unloaded]),
		[
			["root", 9_999 - 5 - 51],
			["a", 3],
			["a1", 0],
			["b", 50],
		],
	);
	assert.deepEqual(view.notes, [
		"4 of this trace's 10,000 spans are loaded, from the root in tree order. The other 9,996 are not, and this view cannot load them.",
		"A span marked with a count, such as “+12”, has that many spans below it that are not loaded. The tool result's pagination.nextCall lists the spans after the last one drawn. signoz_render_trace with another span's ID draws the spans below that span.",
	]);
	const b = view.spans[3];
	assert.equal(unloadedWords(b, "en-US"), "50 spans below it are not loaded");
	assert.match(rowLabel(b, "en-US"), /50 spans below it are not loaded$/);
	assert.equal(
		spanDetails(b, view, "en-US").find(([label]) => label === "Not loaded")?.[1],
		`50 spans below it are not loaded. This view cannot load them; signoz_render_trace with traceId ${TRACE} and spanId b draws them.`,
	);
	// A span whose children are not loaded has nothing to open.
	assert.equal(visibleRows(view, new Set())[3].parent, false);
});

test("with spanId the waterfall opens on that span: its parents above it, the span whole, and the spans below it", () => {
	const envelope = {
		summary: summary(40, 1000),
		spanId: "pay",
		ancestors: [item({ id: "root", level: 0, below: 39, at: 0, took: 1000 }), item({ id: "checkout", parent: "root", level: 1, below: 20, at: 50, took: 800 })],
		span: {
			span_id: "pay",
			trace_id: TRACE,
			parent_span_id: "checkout",
			name: "POST /charge",
			kind_string: "Client",
			time_unix: T0 + 100,
			duration_nano: 600e6,
			has_error: true,
			status_code_string: "Error",
			status_message: "card declined",
			resource: { "service.name": "payment-svc", "host.name": "pay-1" },
			attributes: { "http.status_code": 402, "payment.provider": "worldpay" },
			events: [{ name: "exception", timeUnixNano: (T0 + 350) * 1e6, attributeMap: { "exception.type": "Declined" }, isError: true }],
			references: [
				{ traceId: TRACE, spanId: "checkout", refType: "CHILD_OF" },
				{ traceId: "aa", spanId: "bb", refType: "FOLLOWS_FROM" },
			],
		},
		items: [item({ id: "retry", parent: "pay", level: 3, below: 0, at: 300, took: 100, service: "payment-svc" })],
		ancestorCount: 2,
		descendantCount: 4,
		pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, spanId: "pay", scope: "descendants", cursor: "c" } } },
		spanPagination: { hasMore: false },
	};
	const view = trace(buildView({ traceId: TRACE, spanId: "pay" }, result(envelope)));

	assert.deepEqual(shape(view), ["root", "  checkout", "    pay", "      retry"]);
	assert.equal(view.focus, 2);
	const pay = view.spans[2];
	assert.equal(pay.id, "pay");
	assert.equal(pay.detailsLoaded, true);
	assert.equal(pay.error, true);
	// Its parents have the rest of their spans below them not loaded; the span has 3 of its 4.
	assert.deepEqual(
		view.spans.map((span) => span.unloaded),
		[39 - 21, 20 - 5, 3, 0],
	);
	assert.deepEqual(pay.attributes, [
		["http.status_code", "402"],
		["payment.provider", "worldpay"],
	]);
	assert.deepEqual(pay.resource, [
		["host.name", "pay-1"],
		["service.name", "payment-svc"],
	]);
	assert.equal(pay.events.length, 1);
	assert.deepEqual(pay.events[0].attributes, [["exception.type", "Declined"]]);
	// 250 ms after the span's start, give or take what a number holds of epoch nanoseconds.
	assert.ok(Math.abs((pay.events[0].offset ?? 0) - 250e6) < 1_000, String(pay.events[0].offset));
	assert.deepEqual(pay.links[1], { traceId: "aa", spanId: "bb", refType: "FOLLOWS_FROM" });
	assert.equal(spanDetails(pay, view, "en-US").find(([label]) => label === "Status")?.[1], "Error: card declined");
	assert.equal(
		spanDetails(pay, view, "en-US").some(([label]) => label === "Attributes and events"),
		false,
	);
	assert.equal(view.notes[0], "The waterfall opens on payment-svc: POST /charge, with 2 parents above it and 1 of the 4 spans below it. The trace has 40 spans; the other 36 are not loaded, and this view cannot load them.");
	// The opening row is drawn, wherever it falls in the rows.
	const rows = visibleRows(view, new Set());
	assert.deepEqual(rowWindow(rows.length, 0, rows.findIndex((row) => row.span.index === view.focus)), { from: 0, to: 4 });
});

test("a compact span says its attributes and events are not in the result, and which call returns them", () => {
	const view = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "root", level: 0, at: 0, took: 10, unmarked: "http_5xx" }])));
	const details = Object.fromEntries(spanDetails(view.spans[0], view, "en-US"));

	// A compact span names its service on the span.
	assert.equal(view.spans[0].service, "checkout-svc");
	assert.equal(details["Attributes and events"], `Not in this result, which holds this span compact: its ids, timing, and status. signoz_get_trace_details with traceId ${TRACE} and spanId root returns the span whole.`);
	assert.equal(details.Failure, "Not marked as an error, but SigNoz found an HTTP 5xx response.");
	assert.deepEqual(view.spans[0].attributes, []);
});

test("a parent list cut below the root starts the waterfall there and says the spans above are not loaded", () => {
	const envelope = {
		summary: summary(10, 100),
		spanId: "s",
		ancestors: [item({ id: "p", parent: "q", level: 4, below: 2, at: 0, took: 100 })],
		span: { span_id: "s", trace_id: TRACE, parent_span_id: "p", name: "leaf", time_unix: T0 + 10, duration_nano: 1e6, resource: { "service.name": "checkout-svc" } },
		items: [],
		ancestorCount: 5,
		ancestorPagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, spanId: "s", scope: "ancestors", cursor: "c" } } },
		descendantCount: 0,
	};
	const view = trace(buildView({ traceId: TRACE }, result(envelope)));

	assert.deepEqual(shape(view), ["p", "  s"]);
	assert.equal(view.spans[0].parentNotLoaded, true);
	assert.equal(view.spans[0].rootReason, null);
	assert.match(rowLabel(view.spans[0], "en-US"), /its parent span is not loaded/);
	assert.ok(view.notes.includes("The waterfall starts below the root: the spans above its first span are not loaded. The tool result's ancestorPagination.nextCall lists them."), view.notes.join("\n"));
	assert.match(view.notes[0], /with 1 parent above it and no spans below it\. /);
	assert.equal(Object.fromEntries(spanDetails(view.spans[0], view, "en-US"))["Parent span ID"], "q (not loaded)");

	// Opened on a span of a trace whose every span is loaded: nothing is said of spans not loaded.
	const whole = trace(
		buildView(
			{ traceId: TRACE },
			result({
				summary: summary(2, 100),
				spanId: "s",
				ancestors: [item({ id: "p", level: 0, below: 1, at: 0, took: 100 })],
				span: { span_id: "s", trace_id: TRACE, parent_span_id: "p", name: "leaf", time_unix: T0 + 10, duration_nano: 1e6, resource: { "service.name": "checkout-svc" } },
				items: [],
				traceSpanCount: 2,
				ancestorCount: 1,
				descendantCount: 0,
			}),
		),
	);
	assert.equal(whole.partial, false);
	assert.equal(whole.notes[0], "The waterfall opens on checkout-svc: leaf, with 1 parent above it and no spans below it. The trace has 2 spans.");

	// A parent page SigNoz returned empty below its own count: the span sits below parents not loaded, not at the top of the trace.
	const empty = trace(buildView({ traceId: TRACE }, result({ ...envelope, ancestors: [], ancestorCount: 4, ancestorPagination: { hasMore: false, incomplete: true } })));
	assert.equal(empty.spans[0].id, "s");
	assert.equal(empty.spans[0].parentNotLoaded, true);
	assert.equal(empty.spans[0].rootReason, null);
	assert.ok(empty.notes.includes("The waterfall starts below the root: the spans above its first span are not loaded."), empty.notes.join("\n"));
});

test("a span whose parent SigNoz has no record of is at the top level and marked", () => {
	const specs: SpanSpec[] = [
		{ id: "root", level: 0, at: 0, took: 1000 },
		{ id: "lost", parent: "gone", level: 0, below: 1, at: 200, took: 100 },
		{ id: "child", parent: "lost", level: 1, at: 250, took: 10 },
	];
	const view = trace(buildView({ traceId: TRACE }, result({ summary: summary(3, 1000, { hasMissingSpans: true }), items: specs.map(item), traceSpanCount: 3, pagination: { hasMore: false } })));

	assert.deepEqual(shape(view), ["root", "lost", "  child"]);
	const lost = view.spans[1];
	assert.equal(lost.rootReason, "missing");
	assert.equal(lost.parent, null);
	assert.match(rowLabel(lost, "en-US"), /SigNoz has no record of its parent span/);
	assert.deepEqual(view.notes, ["1 span names a parent SigNoz has no record of, so it is drawn at the top level and marked."]);
	assert.equal(Object.fromEntries(spanDetails(lost, view, "en-US"))["Parent span ID"], "gone (SigNoz has no record of it)");
});

test("a span SigNoz cut out of a loop of parents is not called missing, and a root edge the result cannot explain is named neutrally", () => {
	// A names B as its parent and B names A: SigNoz keeps A at the top with B's id, and B under it.
	const loop = trace(
		buildView(
			{ traceId: TRACE },
			fromRoot([
				{ id: "a", parent: "b", level: 0, below: 1, at: 0, took: 100 },
				{ id: "b", parent: "a", level: 1, at: 10, took: 50 },
			]),
		),
	);
	assert.equal(loop.spans[0].rootReason, "loop");
	assert.doesNotMatch(rowLabel(loop.spans[0], "en-US"), /no record/);
	assert.equal(Object.fromEntries(spanDetails(loop.spans[0], loop, "en-US"))["Parent span ID"], "b (in the trace; SigNoz lists this span at the top level to break a loop of parents)");
	assert.deepEqual(loop.notes, ["1 span names a parent in the trace, but SigNoz lists it at the top level, as it does to break a loop of parents. It is drawn there and marked."]);

	// A span that names itself.
	const self = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "s", parent: "s", level: 0, at: 0, took: 10 }])));
	assert.equal(self.spans[0].rootReason, "loop");

	// Part of a trace with missing spans, and a parent the result does not hold: missing, or a loop member not loaded.
	const part = trace(buildView({ traceId: TRACE }, result({ summary: summary(50, 1000, { hasMissingSpans: true }), items: [item({ id: "x", parent: "elsewhere", level: 0, at: 0, took: 10 })], traceSpanCount: 50, pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: {} } } })));
	assert.equal(part.spans[0].rootReason, "unknown");
	assert.match(rowLabel(part.spans[0], "en-US"), /SigNoz lists it at the top level, and its parent span is not in this result/);
	assert.equal(Object.fromEntries(spanDetails(part.spans[0], part, "en-US"))["Parent span ID"], "elsewhere (not in this result)");
});

test("the span the waterfall opens on says what it gave up to fit the result, and the call that returns it whole", () => {
	const envelope = {
		summary: summary(3, 1000),
		spanId: "pay",
		ancestors: [item({ id: "root", level: 0, below: 2, at: 0, took: 1000 })],
		span: { span_id: "pay", trace_id: TRACE, parent_span_id: "root", name: "POST /charge", kind_string: "Client", time_unix: T0 + 100, duration_nano: 96e6, has_error: false, status_code_string: "Ok", status_message: "", resource: { "service.name": "payment-svc" }, attributes: { a: "1", b: "2" }, events: [], references: [] },
		spanPagination: { hasMore: true, omitted: { attributes: 37, events: 12 }, cutValues: 2, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, spanId: "pay", cursor: "c" } } },
		items: [],
		ancestorCount: 1,
		descendantCount: 0,
	};
	const view = trace(buildView({ traceId: TRACE, spanId: "pay" }, result(envelope)));
	const pay = view.spans[view.focus as number];

	assert.deepEqual([pay.service, pay.name, pay.duration], ["payment-svc", "POST /charge", 96e6]);
	assert.deepEqual(view.focusCut, { omitted: { attributes: 37, events: 12 }, cutValues: 2, inParts: true });
	assert.deepEqual(partCount(pay, view, "attributes"), { shown: 2, total: 39 });
	assert.deepEqual(partCount(pay, view, "events"), { shown: 0, total: 12 });
	assert.equal(partCount(pay, view, "references"), null);
	assert.equal(
		Object.fromEntries(spanDetails(pay, view, "en-US"))["Not in this result"],
		`37 of its 39 attributes and all 12 events are left out, and 2 values are cut short, to fit the result. signoz_get_trace_details with traceId ${TRACE} and spanId pay returns the span as JSON in parts, each result with the cursor of the next.`,
	);
	// A span the result holds whole says nothing of the kind.
	envelope.spanPagination = { hasMore: false } as typeof envelope.spanPagination;
	const whole = trace(buildView({ traceId: TRACE, spanId: "pay" }, result(envelope)));
	assert.equal(whole.focusCut, null);
	assert.equal(Object.fromEntries(spanDetails(whole.spans[whole.focus as number], whole, "en-US"))["Not in this result"], undefined);
});

test("the spans below the span the waterfall opens on go on in the result's next call, not in drawing it again", () => {
	const children = Array.from({ length: 59 }, (_, index): SpanSpec => ({ id: `c${index}`, parent: "pay", level: 1, at: 100 + index, took: 1 }));
	const envelope = {
		summary: summary(501, 1000),
		spanId: "pay",
		ancestors: [],
		span: { span_id: "pay", trace_id: TRACE, parent_span_id: "", name: "POST /batch", time_unix: T0, duration_nano: 900e6, resource: { "service.name": "batch-svc" } },
		spanPagination: { hasMore: false },
		items: children.map(item),
		ancestorCount: 0,
		descendantCount: 500,
		pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, spanId: "pay", scope: "descendants", cursor: "c" } } },
	};
	const view = trace(buildView({ traceId: TRACE, spanId: "pay" }, result(envelope)));
	const pay = view.spans[view.focus as number];

	assert.equal(pay.unloaded, 441);
	const notLoaded = Object.fromEntries(spanDetails(pay, view, "en-US"))["Not loaded"];
	assert.equal(notLoaded, "441 spans below it are not loaded. This view cannot load them; signoz_get_trace_details lists them from where this result stops, with the arguments in the tool result's pagination.nextCall.");
	assert.doesNotMatch(notLoaded, /signoz_render_trace/);
	assert.ok(view.notes.includes("A span marked with a count, such as “+12”, has that many spans below it that are not loaded. The tool result's pagination.nextCall lists the rest of the spans below the span it opens on. signoz_render_trace with another span's ID draws the spans below that span."), view.notes.join("\n"));
});

test("a span that starts before its parent or ends after it is drawn where it ran, and says so; starts are whole milliseconds", () => {
	const envelope = {
		summary: summary(5, 1000, { startTimestampMillis: T0 }),
		items: [
			item({ id: "root", level: 0, below: 4, at: 100, took: 500 }),
			item({ id: "early", parent: "root", level: 1, at: 0, took: 200 }),
			item({ id: "late", parent: "root", level: 1, at: 400, took: 600 }),
			item({ id: "both", parent: "root", level: 1, at: 50, took: 900 }),
		],
		traceSpanCount: 5,
	};
	// A child that ends less than a millisecond past its parent may not end past it at all.
	(envelope.items as { span: Record<string, unknown> }[]).push(item({ id: "close", parent: "root", level: 1, at: 100, took: 500 }) as { span: Record<string, unknown> });
	(envelope.items.at(-1) as { span: Record<string, unknown> }).span.duration_nano = 500e6 + 999_999;
	const view = trace(buildView({ traceId: TRACE }, result(envelope)));

	const outside = Object.fromEntries(view.spans.map((span) => [span.id, span.outside]));
	assert.deepEqual(outside, { root: null, early: "before", late: "after", both: "both", close: null });
	assert.equal(view.spans[0].start, 100_000_000);
	assert.match(rowLabel(view.spans[1], "en-US"), /starts before its parent$/);
});

test("a trace of one zero-length span draws one row with no bar width", () => {
	const view = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "only", level: 0, at: 0, took: 0 }])));

	assert.equal(view.spans.length, 1);
	assert.equal(view.total, 0);
	assert.deepEqual(placement(view.spans[0], view.total), { left: 0, width: 0 });
	assert.deepEqual(rulerTicks(view.total), [0]);
	assert.equal(rowLabel(view.spans[0], "en-US"), "checkout-svc: op-only. 0 ns, starting at the start of the trace");
});

test("an error span is marked in words as well as color, with its status", () => {
	const view = trace(buildView({ traceId: TRACE }, fromRoot([{ id: "root", level: 0, at: 0, took: 10, error: true }])));
	const [span] = view.spans;

	assert.equal(span.error, true);
	assert.match(rowLabel(span, "en-US"), /\. error$/);
	assert.equal(spanDetails(span, view, "en-US").find(([label]) => label === "Status")?.[1], "Error: boom");
});

test("collapsing a span hides its subtree", () => {
	const view = trace(
		buildView(
			{ traceId: TRACE },
			fromRoot([
				{ id: "root", level: 0, below: 3, at: 0, took: 1000 },
				{ id: "auth", parent: "root", level: 1, below: 1, at: 100, took: 200 },
				{ id: "cache", parent: "auth", level: 2, at: 150, took: 50 },
				{ id: "db", parent: "root", level: 1, at: 600, took: 300 },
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
	const chain = trace(buildView({ traceId: TRACE }, fromRoot(Array.from({ length: 1000 }, (_, index): SpanSpec => ({ id: `c${index}`, parent: index === 0 ? "" : `c${index - 1}`, level: index, below: 999 - index, at: index, took: 1000 - index })))));
	const wide = trace(buildView({ traceId: TRACE }, fromRoot(Array.from({ length: 1000 }, (_, index): SpanSpec => ({ id: `w${index}`, parent: index === 0 ? "" : "w0", level: index === 0 ? 0 : 1, below: index === 0 ? 999 : 0, at: index, took: 1 })))));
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
	assert.deepEqual(keyAction(rows, 3, " "), { select: true });
	assert.equal(keyAction(rows, 3, "a"), null);
});

test("the ruler marks round steps across the trace, as many as fit the lane", () => {
	assert.deepEqual(rulerTicks(1_000_000), [0, 200_000, 400_000, 600_000, 800_000, 1_000_000]);
	assert.deepEqual(rulerTicks(730), [0, 200, 400, 600]);
	assert.deepEqual(rulerTicks(4_200_000_000), [0, 1e9, 2e9, 3e9, 4e9]);

	// Labels 7 px a character; a label sits right of its tick, or left of it when it would leave the lane.
	const measure = (label: string): number => label.length * 7;
	const labels = (width: number): [string, boolean][] => rulerMarks(100e6, width, measure).map((mark) => [mark.label, mark.end]);
	assert.deepEqual(labels(600), [
		["0", false],
		["20 ms", false],
		["40 ms", false],
		["60 ms", false],
		["80 ms", false],
		["100 ms", true],
	]);
	// A 360 px frame leaves the lane about 160 px: a coarser step, so no two labels touch, with the labels
	// left of their ticks, which fits a finer step than right of them would.
	assert.deepEqual(labels(160), [
		["0", false],
		["50 ms", true],
		["100 ms", true],
	]);
	for (const total of [100e6, 24 * 60e9, 90e9, 3 * 3600e9, 1.2e9, 4 * 86_400e9]) {
		for (let width = 60; width <= 700; width += 7) {
			const spans = rulerMarks(total, width, measure).map((mark) => {
				const x = mark.share * width;
				const room = measure(mark.label) + 4;
				return mark.end ? [x - room, x] : [x, x + room];
			});
			for (const [index, [left, right]] of spans.entries()) {
				assert.ok(left >= 0 && right <= width, `a label leaves a ${width} px lane`);
				assert.ok(index === 0 || left >= spans[index - 1][1] + 6, `two labels touch in a ${width} px lane`);
			}
		}
	}

	// Steps are round in the unit they are written in, minutes and hours included, and zero has no unit.
	const read = (total: number, width: number): string[] => rulerMarks(total, width, measure).map((mark) => mark.label);
	assert.deepEqual(read(24 * 60e9, 600), ["0", "5 min", "10 min", "15 min", "20 min"]);
	assert.deepEqual(read(24 * 60e9, 160), ["0", "10 min", "20 min"]);
	assert.deepEqual(read(90e9, 600), ["0", "20 s", "40 s", "60 s", "80 s"]);
	assert.deepEqual(read(3 * 3600e9, 600), ["0", "1 h", "2 h", "3 h"]);
	assert.deepEqual(read(1.2e9, 600), ["0", "500 ms", "1,000 ms"]);
	assert.deepEqual(rulerTicks(24 * 60e9), [0, 5, 10, 15, 20].map((minutes) => minutes * 60e9));
});

test("the title names the trace the result holds, also when the call gave a traceparent header", () => {
	const header = `00-${TRACE.toUpperCase()}-00f067aa0ba902b7-01`;
	assert.equal(pendingTitle({ traceId: header }), `Trace ${TRACE}`);
	assert.equal(buildView({ traceId: header }, fromRoot([{ id: "root", level: 0, at: 0, took: 1 }])).title, `Trace ${TRACE}`);
	assert.equal(pendingTitle({ traceId: "4bf92f35-77b3-4da6-a3ce-929d0e0e4736" }), `Trace ${TRACE}`);
});

test("a failed call, an empty trace, and a result of another shape each say what happened", () => {
	assert.deepEqual(buildView({ traceId: TRACE }, { isError: true, content: [{ type: "text", text: "SigNoz said no" }] }), { kind: "error", title: `Trace ${TRACE}`, message: "SigNoz said no" });
	assert.equal(buildView({ traceId: TRACE }, fromRoot([])).kind, "empty");
	// Spans this view cannot read are not a trace with no spans.
	const unreadable = { summary: summary(2, 10), items: [null, { span: { span_id: "a" } }], traceSpanCount: 2 };
	assert.deepEqual(buildView({ traceId: TRACE }, result(unreadable)), { kind: "unsupported", title: `Trace ${TRACE}`, message: "SigNoz returned 2 spans that are not in a shape this view can read." });
	// The spans it can read are drawn, and the rest are counted.
	const mixed = { ...unreadable, items: [item({ id: "root", level: 0, at: 0, took: 1 }), null] };
	assert.deepEqual(trace(buildView({ traceId: TRACE }, result(mixed))).notes.at(-1), "1 span of the result is not in a shape this view can read, so it is left out.");
	assert.equal(buildView({ traceId: TRACE }, result({ data: { spans: [] } })).kind, "unsupported");
	assert.equal(buildView({ traceId: TRACE }, { content: [{ type: "text", text: "not json" }] }).kind, "unsupported");
	// A host that hands over only structured content.
	assert.equal(buildView({ traceId: TRACE }, { structuredContent: { summary: summary(1, 1), items: [item({ id: "root", level: 0, at: 0, took: 1 })], traceSpanCount: 1 } }).kind, "trace");
});

test("a result that leaves spans out shows SigNoz's highlights above the tree, one row per span with every reason", () => {
	const loaded: SpanSpec[] = [
		{ id: "root", level: 0, below: 299, at: 0, took: 5000 },
		{ id: "inv", parent: "root", level: 1, at: 100, took: 40, service: "inventory-svc", unmarked: "http_5xx" },
	];
	const charge = { ...item({ id: "e1", parent: "auth", level: 7, at: 4000, took: 400, service: "payment-svc", name: "charge card", error: true }), treeStats: { level: 7, childCount: 0, subtreeSpanCount: 0, ownTimeNano: 400e6, errorAncestorCount: 0 } };
	const rows = { ...item({ id: "t1", parent: "root", level: 1, at: 10, took: 2, service: "postgres", name: "SELECT rows" }), treeStats: { level: 1, childCount: 0, subtreeSpanCount: 0, ownTimeNano: 2e6, errorAncestorCount: 0, sameNameSiblings: { spanCount: 140, ownTimeNano: 280e6, errorSpanCount: 0 } } };
	const envelope = {
		summary: summary(300, 5000),
		items: loaded.map(item),
		traceSpanCount: 300,
		pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, scope: "all", cursor: "c" } } },
		highlights: {
			errorOrigins: { items: [charge], total: 12 },
			unmarkedFailures: { items: [item({ id: "inv", parent: "root", level: 1, at: 100, took: 40, service: "inventory-svc", unmarked: "http_5xx" })], total: 1 },
			timeSpent: { items: [rows, charge], total: 40 },
		},
	};
	const view = trace(buildView({ traceId: TRACE }, result(envelope)));

	// The tree is as without highlights: they are not spans of it, nor counted as loaded.
	assert.deepEqual(shape(view), ["root", "  inv"]);
	assert.equal(view.spans.length, 2);
	assert.equal(visibleRows(view, new Set()).length, 2);
	const highlights = view.highlights;
	assert.ok(highlights);
	assert.equal(highlightsHeading(highlights, "en-US"), "1 of 12 error origins · 1 unmarked failure · 2 of 40 time-spent groups");
	// One row per span, in the views' order, each with every reason SigNoz gives for it.
	assert.deepEqual(
		highlights.items.map((highlight) => [highlight.id, highlight.reasons.map((reason) => reasonLabel(reason, "en-US")), highlight.loaded]),
		[
			["e1", ["error origin", "time spent: 400 ms own"], null],
			["inv", ["unmarked failure: HTTP 5xx"], 1],
			["t1", ["time spent: 140 spans, 280 ms own"], null],
		],
	);
	const [deep] = highlights.items;
	assert.deepEqual(placement(deep, view.total), { left: 0.8, width: 0.08 });
	assert.equal(deep.error, true);
	assert.equal(highlightLabel(deep, "en-US"), "payment-svc: charge card. 400 ms, starting 4 s into the trace. error. highlighted as error origin and time spent: 400 ms own. not loaded in the waterfall below");
	const details = Object.fromEntries(highlightDetails(deep, view, "en-US"));
	assert.equal(details["Highlighted as"], "an error origin: an error span with no failing direct child, where an error starts; where time went: a span with no same-name sibling, with 400 ms of own time in all");
	assert.equal(details["Not loaded"], `This span is not among the spans the waterfall loads. signoz_render_trace with traceId ${TRACE} and spanId e1 draws the spans around it, and signoz_get_trace_details with the same traceId and spanId returns the span whole.`);
	assert.equal(details["Parent span ID"], "auth");
	// A highlighted span the tree loads says why in its own details.
	assert.equal(Object.fromEntries(spanDetails(view.spans[1], view, "en-US"))["Highlighted as"], "a failure not marked as an error: SigNoz found an HTTP 5xx response");
	assert.equal(Object.fromEntries(spanDetails(view.spans[0], view, "en-US"))["Highlighted as"], undefined);

	// SigNoz's bounds are whole milliseconds. A highlighted span the tree does not hold, ending after them, still has its width.
	const late = item({ id: "late", parent: "auth", level: 7, at: 5000, took: 0, name: "flush" });
	(late.span as Record<string, unknown>).duration_nano = 800e3;
	const past = trace(buildView({ traceId: TRACE }, result({ ...envelope, highlights: { errorOrigins: { items: [late], total: 1 } } })));
	assert.equal(past.total, 5000e6 + 800e3);
	assert.ok(placement((past.highlights as NonNullable<Trace["highlights"]>).items[0], past.total).width > 0);

	// A result without highlights has none, and a highlighted span without an id is left out.
	assert.equal(trace(buildView({ traceId: TRACE }, fromRoot(loaded, 300))).highlights, null);
	const unnamed = trace(buildView({ traceId: TRACE }, result({ ...envelope, highlights: { errorOrigins: { items: [{ span: { name: "x" } }, charge], total: 2 } } })));
	assert.deepEqual(unnamed.highlights?.items.map((highlight) => highlight.id), ["e1"]);
	assert.equal(highlightsHeading(unnamed.highlights as NonNullable<Trace["highlights"]>, "en-US"), "1 of 2 error origins");
});
