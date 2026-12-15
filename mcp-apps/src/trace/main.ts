// The trace view: what an MCP Apps host shows for a signoz_render_trace call.
//
// The host loads this page in a sandboxed iframe and sends it the call's
// arguments and result over postMessage. The page draws them and asks the
// server for nothing: every span on screen came from the one tool result the
// model also received. model.ts decides the rows; this file draws them.

import { App, applyDocumentTheme, applyHostStyleVariables } from "@modelcontextprotocol/ext-apps";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps";

import { formatDuration, formatNumber, formatTimestamp } from "../chart/format.ts";
import type { Locale } from "../chart/format.ts";
import { FAULT_LABEL, FAULT_TEXT, LATE_RESULT, guarded, resultWait, stateReadout, watchFaults } from "../shared/fallbacks.ts";
import {
	HIGHLIGHTS_UNREAD,
	MAX_ATTRIBUTES,
	MAX_ROWS,
	ROOT_WORDS,
	buildView,
	highlightDetails,
	highlightLabel,
	highlightsHeading,
	keyAction,
	labelSide,
	partCount,
	pendingTitle,
	placement,
	reasonLabel,
	rowLabel,
	rowWindow,
	rulerMarks,
	spanDetails,
	unloadedWords,
	visibleRows,
	windowNote,
} from "./model.ts";
import type { Highlight, Highlights, Row, Span, ToolInput, ToolResult, Trace } from "./model.ts";

/** Categorical color slots defined in the shared theme. Later services share one gray. */
const SERVICE_SLOTS = 8;

const root = document.getElementById("app") as HTMLElement;

const readout = el("div", "sr-only");
readout.setAttribute("role", "status");
readout.setAttribute("aria-live", "polite");
readout.setAttribute("aria-atomic", "true");
root.before(readout);
const report = stateReadout(readout);

let input: ToolInput | undefined;
let result: ToolResult | undefined;
let cancelled: string | undefined;
let where: Locale = {};
/** Spans whose children the reader closed, by index. */
const collapsed = new Set<number>();
/** The span whose details are open, and the row that has the keyboard focus. */
let selected: number | null = null;
/** The highlight whose details are open, when it is a span the tree does not load. */
let selectedHighlight: number | null = null;
let focused = 0;
/** The first row drawn: the waterfall draws MAX_ROWS rows from here. */
let windowFrom = 0;

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
	const node = document.createElement(tag);
	if (className) {
		node.className = className;
	}
	// Names, attributes, and messages come from the tool result: text, never markup.
	if (text !== undefined) {
		node.textContent = text;
	}
	return node;
}

function callout(kind: "warning" | "danger", label: string, text: string): HTMLElement {
	const box = el("p", `callout ${kind}`);
	box.append(el("span", "callout-label", `${label}: `), text);
	box.setAttribute("role", kind === "danger" ? "alert" : "status");
	return box;
}

function header(title: string, subtitle?: string): HTMLElement {
	const block = el("header", "header");
	const heading = el("div", "header-text");
	heading.append(el("h1", "title", title));
	if (subtitle) {
		heading.append(el("p", "subtitle", subtitle));
	}
	block.append(heading);
	return block;
}

function serviceColor(trace: Trace, service: string): string {
	const slot = trace.services.indexOf(service) + 1;
	return slot >= 1 && slot <= SERVICE_SLOTS ? `var(--series-${slot})` : "var(--series-rest)";
}

function subtitleFor(trace: Trace): string {
	const first = trace.spans[0];
	let count = `${formatNumber(trace.totalSpans, where.locale, "exact")} ${trace.totalSpans === 1 ? "span" : "spans"}`;
	if (trace.partial) {
		count += `, ${formatNumber(trace.spans.length, where.locale, "exact")} loaded`;
	}
	const parts = [`${first.service}: ${first.name}`, count, formatDuration(trace.total, where.locale)];
	if (trace.startSeconds !== null) {
		parts.push(formatTimestamp(trace.startSeconds, 1, where));
	}
	return parts.join(" · ");
}

let measurer: CanvasRenderingContext2D | null | undefined;

/** The width of a ruler label in pixels, in the font the ruler draws it in. */
function labelWidth(lane: HTMLElement, label: string): number {
	if (measurer === undefined) {
		// A client can refuse a canvas by throwing: labels are then measured by their length, as with null.
		try {
			measurer = document.createElement("canvas").getContext("2d");
		} catch {
			measurer = null;
		}
	}
	if (!measurer) {
		return label.length * 7;
	}
	measurer.font = getComputedStyle(lane).font;
	return Math.ceil(measurer.measureText(label).width);
}

/** The time ruler over the bars: a tick at each round step of the trace's duration, as many as the lane has room for. */
function ruler(trace: Trace): { node: HTMLElement; destroy(): void } {
	const line = el("div", "ruler");
	line.setAttribute("aria-hidden", "true");
	line.append(el("div", "ruler-label", "Span"));
	const lane = el("div", "ruler-lane");
	line.append(lane);
	let width = -1;
	const draw = (): void => {
		if (lane.clientWidth === width) {
			return;
		}
		width = lane.clientWidth;
		lane.replaceChildren(
			...rulerMarks(trace.total, width, (label) => labelWidth(lane, label), where.locale).map((mark) => {
				const tick = el("span", mark.end ? "tick end" : "tick", mark.label);
				tick.style.left = `${mark.share * 100}%`;
				return tick;
			}),
		);
	};
	const resize = new ResizeObserver(draw);
	resize.observe(lane);
	return { node: line, destroy: () => resize.disconnect() };
}

function badge(className: string, text: string, title: string): HTMLElement {
	const mark = el("span", `badge ${className}`, text);
	mark.title = title;
	mark.setAttribute("aria-hidden", "true");
	return mark;
}

function renderTrace(trace: Trace, title: string): () => void {
	root.append(header(title, subtitleFor(trace)));
	for (const note of trace.notes) {
		root.append(el("p", "panel-note", note));
	}
	if (trace.highlightsUnread) {
		root.append(callout("warning", "No highlights", HIGHLIGHTS_UNREAD));
	}

	const waterfall = el("div", "waterfall");
	const timeRuler = ruler(trace);
	waterfall.append(timeRuler.node);
	// SigNoz's highlights of the whole trace, on the same ruler: buttons, not rows of the tree, so the tree's keys and paging do not see them.
	const marked = trace.highlights ? el("section", "highlights") : null;
	if (marked) {
		waterfall.append(marked);
	}
	const tree = el("div", "rows");
	tree.setAttribute("role", "tree");
	tree.setAttribute("aria-label", `Spans of the trace. Up and down arrow keys move between spans, right and left open and close a span's children, and Enter shows a span's details.`);
	const more = el("p", "panel-note");
	// Paging buttons are in the tab order; the arrow keys move the window too.
	const paging = el("div", "paging");
	const earlier = el("button", "control", "Earlier rows");
	const later = el("button", "control", "Later rows");
	earlier.type = "button";
	later.type = "button";
	paging.append(earlier, later);
	waterfall.append(tree, more, paging);
	root.append(waterfall);
	const details = el("section", "details");
	details.setAttribute("aria-label", "Span details");
	root.append(details);

	/** Every row not under a collapsed span; MAX_ROWS of them are drawn. */
	let rows: Row[] = [];

	function drawRows(): void {
		rows = visibleRows(trace, collapsed);
		if (!rows.some((row) => row.span.index === focused)) {
			// The focused row went under a collapsed span: focus moves to the nearest row above.
			focused = [...rows].reverse().find((row) => row.span.index < focused)?.span.index ?? rows[0]?.span.index ?? 0;
		}
		const shown = rowWindow(
			rows.length,
			windowFrom,
			rows.findIndex((row) => row.span.index === focused),
		);
		windowFrom = shown.from;
		tree.replaceChildren(...rows.slice(shown.from, shown.to).map((row) => drawRow(row.span, row.parent, row.expanded)));
		const note = windowNote(rows.length, shown.from, shown.to, where.locale);
		more.hidden = note === null;
		more.textContent = note ?? "";
		paging.hidden = note === null;
		earlier.hidden = shown.from === 0;
		later.hidden = shown.to >= rows.length;
	}

	/** Moves the drawn rows by a page, and the keyboard focus to the first of them. */
	function page(step: 1 | -1): void {
		const shown = rowWindow(rows.length, windowFrom + step * MAX_ROWS, null);
		windowFrom = shown.from;
		focused = rows[shown.from]?.span.index ?? focused;
		drawRows();
		readout.textContent = more.textContent ?? "";
		// The pressed button keeps the focus unless the last page hid it.
		const pressed = step === 1 ? later : earlier;
		(pressed.hidden ? (step === 1 ? earlier : later) : pressed).focus();
	}
	earlier.addEventListener("click", () => page(-1));
	later.addEventListener("click", () => page(1));

	/** A span's lane: its bar placed by start and duration, and the duration where it does not cover the bar's ends. */
	function lane(span: { start: number; duration: number; service: string }): HTMLElement {
		const node = el("div", "lane");
		const { left, width } = placement(span, trace.total);
		const bar = el("span", "bar");
		bar.style.left = `${left * 100}%`;
		bar.style.width = `${width * 100}%`;
		bar.style.setProperty("--key-color", serviceColor(trace, span.service));
		const side = labelSide(span, trace.total);
		const time = el("span", `duration ${side}`, formatDuration(span.duration, where.locale));
		if (side === "after") {
			time.style.left = `calc(${(left + width) * 100}% + 4px)`;
		} else if (side === "before") {
			time.style.right = `calc(${(1 - left) * 100}% + 4px)`;
		} else {
			// On the bar's middle, so both of its ends stay visible.
			time.style.left = `${(left + width / 2) * 100}%`;
		}
		node.append(bar, time);
		return node;
	}

	/** The highlights block: a heading with each view's counts, and a row per highlighted span. */
	function drawHighlights(highlights: Highlights): void {
		if (!marked) {
			return;
		}
		marked.setAttribute("aria-label", "Highlights");
		const head = el("div", "highlights-head");
		head.append(el("h2", "highlights-title", "Highlights"), el("span", "highlights-counts", highlightsHeading(highlights, where.locale)));
		const list = el("ul", "highlights-list");
		list.append(
			...highlights.items.map((highlight, at) => {
				const entry = el("li");
				entry.append(drawHighlight(highlight, at));
				return entry;
			}),
		);
		marked.replaceChildren(head, list);
	}

	function drawHighlight(highlight: Highlight, at: number): HTMLElement {
		const chosen = at === selectedHighlight || (highlight.loaded !== null && highlight.loaded === selected);
		const button = el("button", `highlight${highlight.error ? " error" : ""}${chosen ? " selected" : ""}`);
		button.type = "button";
		button.setAttribute("aria-label", highlightLabel(highlight, where.locale));
		button.setAttribute("aria-pressed", String(chosen));
		const name = el("span", "highlight-name");
		const line = el("span", "highlight-line");
		const key = el("span", "key block");
		key.style.setProperty("--key-color", serviceColor(trace, highlight.service));
		const labels = el("span", "labels");
		labels.append(el("span", "service", highlight.service), el("span", "operation", highlight.name));
		line.append(key, labels);
		if (highlight.error) {
			line.append(badge("error-badge", "!", "Error"));
		}
		const reasons = el("span", "reasons");
		for (const reason of highlight.reasons) {
			reasons.append(el("span", `reason ${reason.view}`, reasonLabel(reason, where.locale)));
		}
		name.append(line, reasons, el("span", "span-id", highlight.loaded === null ? `span ${highlight.id}, not loaded below` : `span ${highlight.id}`));
		button.append(name, lane(highlight));
		button.addEventListener("click", () => selectHighlight(at));
		return button;
	}

	/** Selects a highlight: its row in the tree when the tree loads it, opening the spans above it; else its details. */
	function selectHighlight(at: number): void {
		const highlight = trace.highlights?.items[at];
		if (!highlight) {
			return;
		}
		if (highlight.loaded !== null) {
			for (let up = trace.spans[highlight.loaded].parent; up !== null; up = trace.spans[up].parent) {
				collapsed.delete(up);
			}
			select(trace.spans[highlight.loaded]);
			return;
		}
		selected = null;
		selectedHighlight = at;
		drawRows();
		if (trace.highlights) {
			drawHighlights(trace.highlights);
		}
		(marked?.querySelectorAll(".highlight")[at] as HTMLElement | undefined)?.focus();
		drawHighlightDetails(highlight);
		readout.textContent = `Details of ${highlight.service}: ${highlight.name} are shown below the waterfall.`;
	}

	function drawHighlightDetails(highlight: Highlight): void {
		details.replaceChildren(el("h2", "details-title", `${highlight.service}: ${highlight.name}`));
		const fields = el("dl", "fields");
		for (const [label, value] of highlightDetails(highlight, trace, where.locale)) {
			fields.append(el("dt", undefined, label), el("dd", undefined, value));
		}
		details.append(fields);
	}

	function drawRow(span: Span, parent: boolean, expanded: boolean): HTMLElement {
		const row = el("div", `row${span.error ? " error" : ""}${span.index === selected ? " selected" : ""}`);
		row.setAttribute("role", "treeitem");
		row.setAttribute("aria-level", String(span.depth + 1));
		row.setAttribute("aria-setsize", String(span.siblings));
		row.setAttribute("aria-posinset", String(span.position));
		row.setAttribute("aria-selected", String(span.index === selected));
		row.setAttribute("aria-label", rowLabel(span, where.locale));
		if (parent) {
			row.setAttribute("aria-expanded", String(expanded));
		}
		row.tabIndex = span.index === focused ? 0 : -1;
		row.dataset.index = String(span.index);

		const name = el("div", `name${span.rootReason !== null || span.parentNotLoaded ? " orphan" : ""}`);
		name.style.setProperty("--depth", String(span.depth));
		const toggle = el("span", "toggle", parent ? (expanded ? "▾" : "▸") : "");
		toggle.setAttribute("aria-hidden", "true");
		if (parent) {
			toggle.addEventListener("click", (event) => {
				event.stopPropagation();
				setExpanded(span, !expanded);
			});
		}
		const key = el("span", "key block");
		key.style.setProperty("--key-color", serviceColor(trace, span.service));
		const labels = el("span", "labels");
		labels.append(el("span", "service", span.service), el("span", "operation", span.name));
		name.append(toggle, key, labels);
		if (span.error) {
			name.append(badge("error-badge", "!", "Error"));
		}
		if (span.rootReason !== null) {
			// A loop is SigNoz's own cut, so it gets its own mark; a missing or unknown parent gets the question mark.
			const words = ROOT_WORDS[span.rootReason];
			name.append(badge("orphan-badge", span.rootReason === "loop" ? "↺" : "?", `${words.charAt(0).toUpperCase()}${words.slice(1)}`));
		}
		if (span.parentNotLoaded) {
			name.append(badge("orphan-badge", "↑", "Its parent span is not loaded"));
		}
		// Children the result does not hold cannot be opened: the row says how many instead of offering to.
		const unloaded = unloadedWords(span, where.locale);
		if (unloaded) {
			const count = span.unloaded === null ? "+" : `+${formatNumber(span.unloaded, where.locale)}`;
			const mark = el("span", "unloaded-badge", count);
			mark.title = `${unloaded.charAt(0).toUpperCase()}${unloaded.slice(1)}`;
			mark.setAttribute("aria-hidden", "true");
			name.append(mark);
		}

		row.append(name, lane(span));
		row.addEventListener("click", () => select(span));
		return row;
	}

	/** Moves the keyboard focus to a span's row, moving the drawn rows first when it is not among them. */
	function focusRow(index: number): void {
		focused = index;
		if (!tree.querySelector(`[data-index="${index}"]`)) {
			drawRows();
		}
		for (const node of tree.children) {
			(node as HTMLElement).tabIndex = Number((node as HTMLElement).dataset.index) === index ? 0 : -1;
		}
		(tree.querySelector(`[data-index="${index}"]`) as HTMLElement | null)?.focus();
	}

	function setExpanded(span: Span, open: boolean): void {
		if (open) {
			collapsed.delete(span.index);
		} else {
			collapsed.add(span.index);
		}
		focused = span.index;
		drawRows();
		focusRow(span.index);
		readout.textContent = `${span.name}: ${open ? "children shown" : "children hidden"}.`;
	}

	function select(span: Span): void {
		selected = span.index;
		selectedHighlight = null;
		focused = span.index;
		drawRows();
		if (trace.highlights) {
			drawHighlights(trace.highlights);
		}
		focusRow(span.index);
		drawDetails(span);
		readout.textContent = `Details of ${span.service}: ${span.name} are shown below the waterfall.`;
	}

	function drawDetails(span: Span): void {
		details.replaceChildren(el("h2", "details-title", `${span.service}: ${span.name}`));
		const fields = el("dl", "fields");
		for (const [label, value] of spanDetails(span, trace, where.locale)) {
			fields.append(el("dt", undefined, label), el("dd", undefined, value));
		}
		details.append(fields);
		details.append(...pairsTable("Attributes", span.attributes, partCount(span, trace, "attributes")), ...pairsTable("Resource", span.resource, partCount(span, trace, "resource")));
		const events = partCount(span, trace, "events");
		if (events !== null && span.events.length === 0) {
			details.append(el("h3", "details-heading", `Events (${countText(0, events)})`));
		}
		if (span.events.length > 0) {
			details.append(el("h3", "details-heading", `Events (${countText(span.events.length, events)})`));
			const list = el("ul", "events");
			for (const event of span.events) {
				const item = el("li");
				const when = event.offset === null ? "time not recorded" : `${formatDuration(event.offset, where.locale)} after the span started`;
				item.append(el("span", "event-name", event.name), el("span", "event-time", when));
				if (event.attributes.length > 0) {
					item.append(el("span", "event-attributes", event.attributes.map(([key, value]) => `${key}=${value}`).join(", ")));
				}
				list.append(item);
			}
			details.append(list);
		}
		const links = partCount(span, trace, "references");
		if (links !== null && span.links.length === 0) {
			details.append(el("h3", "details-heading", `Links (${countText(0, links)})`));
		}
		if (span.links.length > 0) {
			details.append(el("h3", "details-heading", `Links (${countText(span.links.length, links)})`));
			const list = el("ul", "events");
			for (const link of span.links) {
				list.append(el("li", undefined, `${link.refType === "" ? "" : `${link.refType}: `}trace ${link.traceId || "unknown"}, span ${link.spanId || "unknown"}`));
			}
			details.append(list);
		}
	}

	/** A heading's count: how many entries, or how many are shown of how many when the result left some out. */
	function countText(shown: number, count: { shown: number; total: number } | null): string {
		return count === null ? formatNumber(shown, where.locale) : `${formatNumber(count.shown, where.locale)} of ${formatNumber(count.total, where.locale)} shown`;
	}

	function pairsTable(heading: string, pairs: [string, string][], count: { shown: number; total: number } | null = null): HTMLElement[] {
		if (pairs.length === 0) {
			return count === null ? [] : [el("h3", "details-heading", `${heading} (${countText(0, count)})`)];
		}
		const table = el("table", "pairs");
		const body = el("tbody");
		for (const [key, value] of pairs.slice(0, MAX_ATTRIBUTES)) {
			const line = el("tr");
			const name = el("th", undefined, key);
			name.scope = "row";
			line.append(name, el("td", undefined, value));
			body.append(line);
		}
		table.append(body);
		const nodes: HTMLElement[] = [el("h3", "details-heading", `${heading} (${countText(pairs.length, count)})`), table];
		if (pairs.length > MAX_ATTRIBUTES) {
			nodes.push(el("p", "panel-note", `Showing ${formatNumber(MAX_ATTRIBUTES, where.locale)} of ${formatNumber(pairs.length, where.locale)}. The tool result has them all.`));
		}
		return nodes;
	}

	tree.addEventListener("keydown", (event) => {
		const at = rows.findIndex((row) => row.span.index === focused);
		const action = at === -1 ? null : keyAction(rows, at, event.key);
		if (action === null) {
			return;
		}
		event.preventDefault();
		const { span } = rows[at];
		if ("open" in action) {
			setExpanded(span, action.open);
		} else if ("select" in action) {
			select(span);
		} else {
			focusRow(rows[action.focus].span.index);
		}
	});

	drawRows();
	if (trace.highlights) {
		drawHighlights(trace.highlights);
	}
	const openHighlight = selectedHighlight === null ? undefined : trace.highlights?.items[selectedHighlight];
	if (selected !== null && trace.spans[selected]) {
		drawDetails(trace.spans[selected]);
	} else if (openHighlight) {
		drawHighlightDetails(openHighlight);
	} else {
		details.append(el("p", "message", "Select a span to see its ids, status, timing, attributes, and events."));
	}
	return () => timeRuler.destroy();
}

/** Tears down what the current render observes. */
let dispose: (() => void) | undefined;

/** Set when the result did not come within the wait. */
let late = false;
const waiting = resultWait(() => {
	if (!result && cancelled === undefined) {
		late = true;
		render();
	}
});

/** Set once the current render has said that an error stopped part of it. */
let faulted = false;

/** Says, once per render, that an error stopped part of the view, under the title and over whatever was drawn. */
function fault(): void {
	if (faulted) {
		return;
	}
	faulted = true;
	const box = callout("danger", FAULT_LABEL, FAULT_TEXT);
	const title = root.querySelector(".header");
	if (title) {
		title.after(box);
	} else {
		root.prepend(header(pendingTitle(input)), box);
	}
}
watchFaults(fault);

function render(): void {
	faulted = false;
	try {
		draw();
	} catch {
		fault();
	}
}

function draw(): void {
	dispose?.();
	dispose = undefined;
	const lateNow = !result && cancelled === undefined && late;
	report(lateNow ? LATE_RESULT.trace : "");
	root.replaceChildren();
	if (cancelled !== undefined) {
		root.append(header(pendingTitle(input)), el("p", "message", cancelled));
		return;
	}
	if (!result) {
		const message = el("p", lateNow ? "message" : "message pending", lateNow ? LATE_RESULT.trace : "Reading the trace…");
		// The readout announces the late result; this copy is for the eye.
		if (!lateNow) {
			message.setAttribute("role", "status");
		}
		root.append(header(pendingTitle(input)), message);
		return;
	}
	const view = buildView(input, result);
	switch (view.kind) {
		case "trace":
			dispose = renderTrace(view.trace, view.title);
			return;
		case "error":
			root.append(header(view.title), callout("danger", "Could not read the trace", view.message));
			return;
		case "empty":
		case "unsupported":
			root.append(header(view.title), el("p", "message", view.message));
			return;
	}
}

/** What the host last sent of the things the page is drawn with. */
let painted = "";

/** Applies what the host sent and reports whether the page needs a redraw. A size change alone does not. */
function applyHostContext(context: McpUiHostContext | undefined): boolean {
	if (!context) {
		return false;
	}
	if (context.theme) {
		applyDocumentTheme(context.theme);
	}
	if (context.styles?.variables) {
		applyHostStyleVariables(context.styles.variables);
	}
	// Not the host's font CSS: it can load fonts from the network, which this page never does.
	// The host's --font-sans still names its family, with local fallbacks in theme.css.
	if (context.locale) {
		where = { ...where, locale: context.locale };
	}
	if (context.timeZone) {
		where = { ...where, timeZone: context.timeZone };
	}
	if (context.safeAreaInsets) {
		const { top, right, bottom, left } = context.safeAreaInsets;
		root.style.padding = `${16 + top}px ${16 + right}px ${16 + bottom}px ${16 + left}px`;
	}
	// The theme and styles are CSS and need no redraw; text in the locale does.
	const now = JSON.stringify(where);
	const changed = now !== painted;
	painted = now;
	return changed;
}

// The specification requires a view to declare the modes it can be shown in. The waterfall asks for none other.
const app = new App({ name: "SigNoz Trace", version: "1.0.0" }, { availableDisplayModes: ["inline"] }, { autoResize: true });

// Handlers go on before connect(): a host may send the arguments and the
// result as soon as the handshake completes.
app.ontoolinput = guarded(fault, (params) => {
	input = (params.arguments ?? {}) as ToolInput;
	result = undefined;
	cancelled = undefined;
	late = false;
	waiting.start();
	collapsed.clear();
	selected = null;
	selectedHighlight = null;
	focused = 0;
	windowFrom = 0;
	render();
});
app.ontoolresult = guarded(fault, (params) => {
	waiting.stop();
	late = false;
	result = params as ToolResult;
	cancelled = undefined;
	// A call that names a span opens on it, once per result: a later redraw keeps the reader's own selection.
	try {
		const view = buildView(input, result);
		if (view.kind === "trace" && view.trace.focus !== null) {
			selected = view.trace.focus;
			focused = view.trace.focus;
		}
	} catch {
		// render() builds the view again and says what went wrong.
	}
	render();
});
app.ontoolcancelled = guarded(fault, (params) => {
	waiting.stop();
	cancelled = params.reason ? `The trace was not read: ${params.reason}` : "The trace was not read: the call was cancelled.";
	render();
});
app.onhostcontextchanged = guarded(fault, (context) => {
	if (applyHostContext(context)) {
		render();
	}
});
app.onteardown = () => {
	waiting.stop();
	try {
		dispose?.();
	} catch {
		// The view is going away: nothing is left to say it in.
	}
	dispose = undefined;
	return {};
};

render();
app.connect().then(
	guarded(fault, () => {
		// The handshake is done: from now on the host owes the view a result.
		if (!result && cancelled === undefined) {
			waiting.start();
		}
		if (applyHostContext(app.getHostContext())) {
			render();
		}
	}),
	(error: unknown) => {
		root.replaceChildren(header("SigNoz trace"), el("p", "callout danger", `Could not reach the host: ${error instanceof Error ? error.message : String(error)}`));
	},
);
