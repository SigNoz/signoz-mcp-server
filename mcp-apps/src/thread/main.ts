// The thread view: what an MCP Apps host shows for a signoz_render_thread call.
//
// The host loads this page in a sandboxed iframe and sends it the call's
// arguments and result over postMessage. The page draws them and asks the
// server for nothing: every message on screen came from the one tool result
// the model also received. model.ts decides what each turn, card, and part
// says; this file draws it.
//
// Message text is the user's data. It goes into the page with textContent
// only, never as markup, and no part is loaded: the page has no img, no link,
// and makes no request.

import { App, applyDocumentTheme, applyHostStyleVariables } from "@modelcontextprotocol/ext-apps";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps";

import { formatDuration, formatNumber, formatTimestamp } from "../chart/format.ts";
import type { Locale } from "../chart/format.ts";
import { FAULT_LABEL, FAULT_TEXT, guarded, resultWait, stateReadout, watchFaults } from "../shared/fallbacks.ts";
import { LATE_RESULT, buildView, cardFacts, cardLabel, cardNotes, cutWords, kindLabel, movedResultWords, pendingTitle, repeatedLabel, totalsRows, workLabel } from "./model.ts";
import type { CallPart, Card, Message, Part, Text, Thread, ToolInput, ToolResult, ToolResultView, Turn } from "./model.ts";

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

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
	const node = document.createElement(tag);
	if (className) {
		node.className = className;
	}
	// Names and messages come from the tool result: text, never markup.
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

function subtitleFor(thread: Thread, startMillis: number | null): string {
	const parts: string[] = [];
	const service = thread.cards[0]?.service;
	if (service) {
		parts.push(service);
	}
	parts.push(`${formatNumber(thread.turns.length, where.locale, "exact")} ${thread.turns.length === 1 ? "turn" : "turns"}`);
	if (thread.totals.duration !== null) {
		parts.push(formatDuration(thread.totals.duration, where.locale));
	}
	if (startMillis !== null) {
		parts.push(formatTimestamp(startMillis / 1000, 1, where));
	}
	return parts.join(" · ");
}

/**
 * Text that shows its start first when it is long, with a control for the
 * rest. JSON reads in a fixed-width block.
 */
function longText(content: Text, className: string): HTMLElement {
	const block = el("div", `long ${className}`);
	const body = el(content.json ? "pre" : "div", content.json ? "json" : "text", content.preview ?? content.text);
	block.append(body);
	if (content.preview !== null) {
		const toggle = el("button", "more", "Show more");
		toggle.type = "button";
		toggle.setAttribute("aria-expanded", "false");
		toggle.addEventListener("click", () => {
			const open = toggle.getAttribute("aria-expanded") !== "true";
			body.textContent = open ? content.text : (content.preview ?? content.text);
			toggle.textContent = open ? "Show less" : "Show more";
			toggle.setAttribute("aria-expanded", String(open));
		});
		block.append(toggle);
	}
	const cut = cutWords(content, where.locale);
	if (cut) {
		block.append(el("p", "cut-note", cut));
	}
	return block;
}

function chip(label: string, value?: string, tone?: string): HTMLElement {
	const node = el("span", `chip${tone ? ` tone-${tone}` : ""}`);
	node.append(el("span", "chip-label", label));
	if (value !== undefined) {
		node.append(el("span", "chip-value", value));
	}
	return node;
}

function drawResult(view: ToolResultView, label: string): HTMLElement {
	const box = el("div", "call-result");
	const line = el("div", "part-head");
	line.append(chip(label, view.inline ? view.content.text || "(empty)" : undefined, "success"));
	box.append(line);
	if (!view.inline) {
		box.append(longText(view.content, "result-body"));
	} else if (view.content.cutFrom !== null) {
		box.append(el("p", "cut-note", cutWords(view.content, where.locale) ?? ""));
	}
	return box;
}

function drawCall(part: CallPart): HTMLElement {
	const box = el("div", `call${part.ran?.error ? " error" : ""}`);
	const line = el("div", "part-head");
	line.append(chip(part.server ? "Server tool call" : "Tool call"), el("code", "tool-name", part.name || "(no name)"));
	if (part.ran) {
		line.append(el("span", "ran", `ran in ${part.ran.name}, ${formatDuration(part.ran.duration, where.locale)}`));
		if (part.ran.error) {
			line.append(el("span", "error-badge", "Error"));
		}
	}
	box.append(line);
	if (part.ran?.error && part.ran.statusMessage) {
		box.append(el("p", "status-message", part.ran.statusMessage));
	}
	if (part.args) {
		box.append(longText(part.args, "args"));
	}
	if (part.result) {
		box.append(drawResult(part.result, "Result"));
	} else if (part.id !== "") {
		// Without an id, a result elsewhere cannot be told apart from another call's, so nothing is claimed.
		box.append(el("p", "quiet", "No result for this call in the spans shown."));
	}
	return box;
}

function drawPart(part: Part): HTMLElement {
	switch (part.kind) {
		case "text":
			return longText(part.content, "part");
		case "thinking": {
			const box = el("details", "thinking");
			box.append(el("summary", undefined, part.label));
			box.append(part.content ? longText(part.content, "part") : el("p", "quiet", "Not recorded."));
			return box;
		}
		case "call":
			return drawCall(part);
		case "result":
			if (part.shownWithCall) {
				return el("p", "moved", movedResultWords(part));
			}
			return drawResult(part.result, part.callName ? `Result of ${part.callName}` : part.server ? "Server tool result" : "Tool result");
		case "media":
			return el("p", "media", part.words);
		case "other": {
			const box = el("div", "other");
			box.append(chip(part.type));
			box.append(longText(part.content, "part"));
			return box;
		}
		case "empty":
			return el("p", "quiet", "No content");
	}
}

function drawMessage(message: Message, side: "input" | "output"): HTMLElement {
	const parts = message.parts.map(drawPart);
	const finish = message.finishReason ? chip("Finish reason", message.finishReason, message.tone) : null;
	const role = `${message.label || "(no role)"}${message.name ? ` (${message.name})` : ""}`;
	if (message.closed) {
		// System and developer messages start closed, as in the SigNoz UI.
		const box = el("details", "message closed");
		box.append(el("summary", "role", role), ...parts);
		if (finish) {
			box.append(finish);
		}
		return box;
	}
	const box = el("div", `message role-${message.role === "user" || message.role === "assistant" || message.role === "tool" ? message.role : "other"}`);
	const head = el("div", "role", role);
	if (side === "output") {
		head.append(el("span", "badge", "Output"));
	}
	box.append(head, ...parts);
	if (finish) {
		box.append(finish);
	}
	return box;
}

function drawCard(card: Card, answer: boolean): HTMLElement {
	const box = el("article", `card kind-${card.kind}${card.error ? " error" : ""}${answer ? " answer" : ""}`);
	box.setAttribute("aria-label", cardLabel(card, where.locale));
	const head = el("header", "card-head");
	const line = el("div", "card-line");
	line.append(el("span", "kind", kindLabel(card)), el("span", "card-name", card.name));
	if (card.error) {
		line.append(el("span", "error-badge", "Error"));
	}
	head.append(line, el("p", "facts", cardFacts(card, where.locale).join(" · ")));
	box.append(head);
	if (card.error && card.statusMessage) {
		box.append(el("p", "status-message", card.statusMessage));
	}
	for (const note of cardNotes(card, where.locale)) {
		box.append(el("p", "card-note", note));
	}
	if (card.repeated.length > 0) {
		const repeated = el("details", "repeated");
		repeated.append(el("summary", undefined, repeatedLabel(card.repeated.length, where.locale)), ...card.repeated.map((message) => drawMessage(message, "input")));
		box.append(repeated);
	}
	box.append(...card.input.map((message) => drawMessage(message, "input")), ...card.output.map((message) => drawMessage(message, "output")));
	return box;
}

function drawTurn(turn: Turn, at: number): HTMLElement {
	const box = el("li", "turn");
	box.append(el("h2", "turn-title", `Turn ${formatNumber(at + 1, where.locale, "exact")}`));
	if (turn.prompt.length > 0) {
		const prompt = el("div", "prompt");
		prompt.append(...turn.prompt.map((message) => drawMessage(message, "input")));
		box.append(prompt);
	}
	if (turn.work.length > 0) {
		const work = el("details", `work${turn.work.some((card) => card.error) ? " error" : ""}`);
		// With no answer to read, the work is the turn: it starts open.
		work.open = turn.answer === null;
		work.append(el("summary", undefined, workLabel(turn.work, where.locale)), ...turn.work.map((card) => drawCard(card, false)));
		box.append(work);
	}
	if (turn.answer) {
		box.append(drawCard(turn.answer, true));
	}
	return box;
}

function renderThread(thread: Thread, title: string, startMillis: number | null): void {
	root.append(header(title, subtitleFor(thread, startMillis)));
	for (const note of thread.notes) {
		root.append(el("p", "panel-note", note));
	}
	const totals = el("section", "totals");
	totals.setAttribute("aria-label", "Totals");
	const list = el("dl", "totals-list");
	for (const [label, value] of totalsRows(thread.totals, where.locale)) {
		const row = el("div", "total");
		row.append(el("dt", undefined, label), el("dd", undefined, value));
		list.append(row);
	}
	totals.append(list);
	root.append(totals);
	const turns = el("ol", "turns");
	turns.setAttribute("aria-label", "Conversation");
	turns.append(...thread.turns.map(drawTurn));
	root.append(turns);
}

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

/** The trace's start, for the subtitle, read the way the model reads the summary. */
function startOf(value: ToolResult): number | null {
	const blocks = Array.isArray(value.content) ? value.content : [];
	let envelope: unknown = value.structuredContent;
	if (typeof envelope !== "object" || envelope === null) {
		try {
			envelope = JSON.parse((blocks[0] as { text?: string } | undefined)?.text ?? "");
		} catch {
			return null;
		}
	}
	const start = (envelope as { summary?: { startTimestampMillis?: unknown } } | null)?.summary?.startTimestampMillis;
	return typeof start === "number" && Number.isFinite(start) ? start : null;
}

function draw(): void {
	const lateNow = !result && cancelled === undefined && late;
	report(lateNow ? LATE_RESULT : "");
	root.replaceChildren();
	if (cancelled !== undefined) {
		root.append(header(pendingTitle(input)), el("p", "message", cancelled));
		return;
	}
	if (!result) {
		const message = el("p", lateNow ? "message" : "message pending", lateNow ? LATE_RESULT : "Reading the conversation…");
		// The readout announces the late result; this copy is for the eye.
		if (!lateNow) {
			message.setAttribute("role", "status");
		}
		root.append(header(pendingTitle(input)), message);
		return;
	}
	const view = buildView(input, result, where.locale);
	switch (view.kind) {
		case "thread":
			renderThread(view.thread, view.title, startOf(result));
			return;
		case "error":
			root.append(header(view.title), callout("danger", "Could not read the conversation", view.message));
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

// The specification requires a view to declare the modes it can be shown in. The conversation asks for none other.
const app = new App({ name: "SigNoz Thread", version: "1.0.0" }, { availableDisplayModes: ["inline"] }, { autoResize: true });

// Handlers go on before connect(): a host may send the arguments and the
// result as soon as the handshake completes.
app.ontoolinput = guarded(fault, (params) => {
	input = (params.arguments ?? {}) as ToolInput;
	result = undefined;
	cancelled = undefined;
	late = false;
	waiting.start();
	render();
});
app.ontoolresult = guarded(fault, (params) => {
	waiting.stop();
	late = false;
	result = params as ToolResult;
	cancelled = undefined;
	render();
});
app.ontoolcancelled = guarded(fault, (params) => {
	waiting.stop();
	cancelled = params.reason ? `The conversation was not read: ${params.reason}` : "The conversation was not read: the call was cancelled.";
	render();
});
app.onhostcontextchanged = guarded(fault, (context) => {
	if (applyHostContext(context)) {
		render();
	}
});
app.onteardown = () => {
	waiting.stop();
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
		root.replaceChildren(header("SigNoz thread"), el("p", "callout danger", `Could not reach the host: ${error instanceof Error ? error.message : String(error)}`));
	},
);
