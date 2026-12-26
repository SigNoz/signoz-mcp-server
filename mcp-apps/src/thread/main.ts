// The sandboxed iframe renders only the tool result the host sends over postMessage.
// Treat messages as untrusted text. Never load attachments or fetch more data.
// Forward webUrl unchanged only on a click and only if the host advertised openLinks.

import { App, applyDocumentTheme, applyHostStyleVariables } from "@modelcontextprotocol/ext-apps";
import type { McpUiHostContext } from "@modelcontextprotocol/ext-apps";

import { formatDuration, formatNumber, formatTimestamp } from "../chart/format.ts";
import type { Locale } from "../chart/format.ts";
import { FAULT_LABEL, FAULT_TEXT, guarded, resultWait, stateReadout, watchFaults } from "../shared/fallbacks.ts";
import { LATE_RESULT, OPEN_FAILED, OPEN_LABEL, SILENT_NOTE, buildView, cardNotes, contextOf, cutWords, endNote, finishWarning, finishWords, movedResultWords, offsetWords, partialBanner, pendingTitle, persona, pillLabel, replyReceipt, silentThread, speaker, stepKindWords, totalsRows, turnClock, workSteps, workSummary, workWords } from "./model.ts";
import type { CallPart, Card, Context, Message, Part, Persona, Step, Text, Thread, ToolInput, ToolResult, Turn, WorkSummary } from "./model.ts";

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
let refusedLink: string | null = null;
// Invalidate pending openLink replies on each click or new result. Input alone
// hides the button until the next result arrives.
let asks = 0;
let drawnFor: ToolResult | undefined;
let drewLink = false;

function el<K extends keyof HTMLElementTagNameMap>(tag: K, className?: string, text?: string): HTMLElementTagNameMap[K] {
	const node = document.createElement(tag);
	if (className) {
		node.className = className;
	}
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

function facts(className: string, items: string[]): HTMLElement {
	const line = el("p", className);
	items.forEach((item, at) => {
		if (at > 0) {
			const dot = el("span", "sep", " · ");
			dot.setAttribute("aria-hidden", "true");
			line.append(dot);
		}
		line.append(el("span", undefined, item));
	});
	return line;
}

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

function label(text: string): HTMLElement {
	return el("span", "io-label", text);
}

function drawCallBody(part: CallPart): HTMLElement[] {
	const nodes: HTMLElement[] = [];
	if (part.args) {
		const box = el("div", "io");
		box.append(label("Arguments"), longText(part.args, "args"));
		nodes.push(box);
	}
	const box = el("div", "io result");
	if (part.result?.inline) {
		const line = el("p", "io-line");
		line.append(label("Result"), el("span", "inline-result", part.result.content.text || "(empty)"));
		box.append(line);
	} else if (part.result) {
		box.append(label("Result"), longText(part.result.content, "result-body"));
	} else if (part.id !== "") {
		// Without a call ID we cannot tell whether a result elsewhere belongs here.
		box.append(el("p", "quiet", "No result for this call in the spans shown."));
	}
	if (box.childElementCount > 0) {
		nodes.push(box);
	}
	return nodes;
}

function drawCall(part: CallPart): HTMLElement {
	const box = el("div", `call${part.ran?.error ? " failed" : ""}`);
	const line = el("p", "call-head");
	line.append(el("span", "call-kind", part.server ? "Server tool call" : "Tool call"), el("code", "tool-name", part.name || "(no name)"));
	if (part.ran) {
		line.append(el("span", "ran", `ran in ${part.ran.name}, ${formatDuration(part.ran.duration, where.locale)}`));
		if (part.ran.error) {
			line.append(failMark());
		}
	}
	box.append(line);
	if (part.ran?.error && part.ran.statusMessage) {
		box.append(el("p", "status-message", part.ran.statusMessage));
	}
	box.append(...drawCallBody(part));
	return box;
}

function failMark(): HTMLElement {
	return el("span", "fail-mark", "✕ failed");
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
			return drawResult(part);
		case "media":
			return el("p", "media", part.words);
		case "other": {
			const box = el("div", "other");
			box.append(label(part.type), longText(part.content, "part"));
			return box;
		}
		case "empty":
			return el("p", "quiet", "No content");
	}
}

function drawResult(part: Extract<Part, { kind: "result" }>): HTMLElement {
	const box = el("div", "io result");
	const name = part.callName ? `Result of ${part.callName}` : part.server ? "Server tool result" : "Tool result";
	if (part.result.inline) {
		const line = el("p", "io-line");
		line.append(label(name), el("span", "inline-result", part.result.content.text || "(empty)"));
		box.append(line);
	} else {
		box.append(label(name), longText(part.result.content, "result-body"));
	}
	return box;
}

function whoSays(who: string): HTMLElement {
	return el("span", "sr-only", `${who}:`);
}

function drawPill(message: Message): HTMLElement {
	const box = el("details", "pill");
	const summary = el("summary", undefined, message.name ? `${pillLabel(message)} (${message.name})` : pillLabel(message));
	box.append(summary);
	const body = el("div", "pill-body");
	body.append(...message.parts.map(drawPart));
	box.append(body);
	return box;
}

function drawUser(message: Message): HTMLElement {
	const who = speaker(message);
	const row = el("div", "row user");
	if (who.name) {
		row.append(el("p", "sender", who.name));
	}
	const bubble = el("div", "bubble user");
	bubble.append(whoSays(who.who), ...message.parts.map(drawPart));
	row.append(bubble);
	return row;
}

function drawChatMessage(message: Message, persona: Persona): HTMLElement {
	const who = speaker(message);
	if (who.side === "system") {
		return drawPill(message);
	}
	if (who.side === "user") {
		return drawUser(message);
	}
	const row = agentRow(persona);
	const bubble = el("div", "bubble agent");
	bubble.append(whoSays(who.name ? `${who.who} ${who.name}` : who.who), ...message.parts.map(drawPart));
	row.column.append(bubble);
	return row.node;
}

function agentRow(persona: Persona, avatarShown = true): { node: HTMLElement; column: HTMLElement } {
	const node = el("div", "row agent");
	// Reserve the avatar gutter so later rows in the turn stay aligned.
	const avatar = el("span", avatarShown ? "avatar small" : "avatar small blank", persona.initials);
	avatar.setAttribute("aria-hidden", "true");
	const column = el("div", "column");
	node.append(avatar, column);
	return { node, column };
}

function drawQuietMessage(message: Message): HTMLElement {
	const box = el("div", `quiet-message role-${speaker(message).side}`);
	const who = speaker(message);
	box.append(el("p", "quiet-role", who.name ? `${who.who} (${who.name})` : who.who), ...message.parts.map(drawPart));
	const finish = finishWords(message);
	if (finish) {
		box.append(el("p", "finish-warning", finish));
	}
	return box;
}

function drawContext(context: Context, summary: string): HTMLElement {
	const box = el("details", "context");
	box.append(el("summary", undefined, `${summary}: ${context.words}`), ...context.messages.map(drawQuietMessage));
	return box;
}

function drawStep(step: Step): HTMLElement {
	const row = el("li", `step kind-${step.kind}${step.failed ? " failed" : ""}`);
	const dot = el("span", "dot");
	dot.setAttribute("aria-hidden", "true");
	const body = el("div", "step-body");
	const head = el("p", "step-head");
	const offset = offsetWords(step.offset, where.locale);
	if (offset) {
		head.append(el("span", "offset", offset));
	}
	head.append(el("span", "sr-only", `${stepKindWords(step.kind)}: `), el(step.kind === "tool" ? "code" : "span", "step-name", step.name));
	if (step.facts.length > 0) {
		head.append(el("span", "step-facts", step.facts.join(" · ")));
	}
	if (step.failed) {
		head.append(failMark());
	}
	body.append(head);
	if (step.error) {
		body.append(el("p", "status-message", step.error));
	}
	for (const note of step.notes) {
		body.append(el("p", "card-note", note));
	}
	if (step.parts.length > 0) {
		const said = el("div", "bubble agent small");
		said.append(whoSays("Assistant"), ...step.parts.map(drawPart));
		body.append(said);
	}
	if (step.call) {
		const io = drawCallBody(step.call);
		if (io.length > 0) {
			const box = el("details", "io-box");
			box.open = step.failed;
			box.append(el("summary", undefined, "Arguments and result"), ...io);
			body.append(box);
		}
	}
	body.append(...step.messages.map(drawQuietMessage));
	if (step.context) {
		body.append(drawContext(step.context, "Input"));
	}
	row.append(dot, body);
	return row;
}

function drawWork(steps: Step[], summary: WorkSummary): HTMLElement {
	const box = el("details", `work${summary.failed > 0 ? " failed" : ""}`);
	box.open = summary.open;
	const line = el("summary");
	line.append(el("span", "worked", workWords(summary, where.locale)));
	for (const tool of summary.tools) {
		const mark = el("span", `tool-mark ${tool.state}`);
		const sign = el("span", "sign", tool.mark);
		sign.setAttribute("aria-hidden", "true");
		mark.append(el("span", "tool-mark-name", tool.name), sign, el("span", "sr-only", ` ${tool.words}`));
		if (tool.state === "failed") {
			const word = el("span", "fail-word", "failed");
			word.setAttribute("aria-hidden", "true");
			mark.append(word);
		}
		line.append(mark);
	}
	box.append(line);
	const rail = el("ol", "rail");
	rail.setAttribute("aria-label", "Steps");
	rail.append(...steps.map(drawStep));
	box.append(rail);
	return box;
}

function drawReply(card: Card, persona: Persona, avatarShown: boolean): HTMLElement {
	const { node, column } = agentRow(persona, avatarShown);
	node.classList.add("reply");
	for (const message of card.output) {
		const bubble = el("div", "bubble agent");
		const who = speaker(message);
		bubble.append(whoSays(who.name ? `${who.who} ${who.name}` : who.who), ...message.parts.map(drawPart));
		column.append(bubble);
		const warning = finishWarning(message);
		if (warning) {
			column.append(el("p", "finish-warning", warning));
		}
	}
	if (card.error) {
		const line = el("p", "status-message");
		line.append(failMark(), ` ${card.statusMessage || "The call failed."}`);
		column.append(line);
	}
	column.append(facts("receipt", replyReceipt(card, where.locale)));
	for (const note of cardNotes(card, where.locale)) {
		column.append(el("p", "card-note", note));
	}
	const context = contextOf(card, where.locale);
	if (context) {
		column.append(drawContext(context, "Context sent with this reply"));
	}
	return node;
}

function drawTurn(thread: Thread, turn: Turn, at: number, persona: Persona): HTMLElement {
	const box = el("li", "turn");
	const name = `Turn ${formatNumber(at + 1, where.locale, "exact")}`;
	const clock = turnClock(thread, turn);
	const time = clock === null ? "" : formatTimestamp(clock, 1, where);
	box.append(el("h2", "sr-only", time ? `${name}, ${time}` : name));
	if (time) {
		const divider = el("div", "divider");
		divider.setAttribute("aria-hidden", "true");
		divider.append(el("span", "divider-time", time));
		box.append(divider);
	}
	box.append(...turn.prompt.map((message) => drawChatMessage(message, persona)));
	const steps = workSteps(thread, turn, where.locale);
	if (steps.length > 0) {
		const { node, column } = agentRow(persona);
		column.append(drawWork(steps, workSummary(thread, turn, steps)));
		box.append(node);
	}
	if (turn.answer) {
		box.append(drawReply(turn.answer, persona, steps.length === 0));
	}
	return box;
}

function hostOpensLinks(): boolean {
	return app.getHostCapabilities()?.openLinks !== undefined;
}

function showRefusal(status: Element, url: string): void {
	status.replaceChildren(el("span", undefined, OPEN_FAILED), " ", el("span", "link-address", url));
}

function clearRefusal(): void {
	refusedLink = null;
	root.querySelector(".link-status[role='status']")?.replaceChildren();
	root.querySelector(".link-kept")?.remove();
}

async function openThread(url: string): Promise<void> {
	try {
		const ask = ++asks;
		clearRefusal();
		let refused: boolean;
		try {
			refused = (await app.openLink({ url })).isError === true;
		} catch {
			refused = true;
		}
		if (ask !== asks || !refused) {
			return;
		}
		refusedLink = url;
		// A redraw can replace the live region while openLink is pending.
		const status = root.querySelector(".link-status[role='status']");
		if (status) {
			showRefusal(status, url);
		}
	} catch {
		fault();
	}
}

function openControl(url: string): HTMLElement {
	const box = el("div", "open-link");
	const button = el("button", "control open-button", OPEN_LABEL);
	button.type = "button";
	// Mount the empty live region first so screen readers announce the refusal.
	const status = el("p", "link-status");
	status.setAttribute("role", "status");
	status.setAttribute("aria-live", "polite");
	button.addEventListener("click", () => {
		void openThread(url);
	});
	box.append(button, status);
	if (refusedLink === url) {
		// Keep the refusal outside the live region on redraw to avoid a second announcement.
		const kept = el("p", "link-status link-kept");
		showRefusal(kept, url);
		box.append(kept);
	}
	return box;
}

function chatHeader(title: string, persona: Persona | null, subtitle: string, link: string | null): HTMLElement {
	const block = el("header", "header chat-header");
	if (persona) {
		const avatar = el("span", "avatar", persona.initials);
		avatar.setAttribute("aria-hidden", "true");
		block.append(avatar);
	}
	const heading = el("div", "header-text");
	heading.append(el("h1", "title", title));
	if (subtitle) {
		heading.append(el("p", "subtitle", subtitle));
	}
	if (link !== null) {
		heading.append(openControl(link));
	}
	block.append(heading);
	return block;
}

function drawPartial(thread: Thread, linkable: boolean): HTMLElement | null {
	const banner = partialBanner(thread, linkable, where.locale);
	if (!banner) {
		return null;
	}
	const box = el("section", "partial");
	const heading = el("h2", "partial-heading", banner.heading);
	heading.id = "partial-heading";
	box.setAttribute("aria-labelledby", heading.id);
	box.append(heading, ...banner.lines.map((line) => el("p", "partial-line", line)));
	return box;
}

function renderThread(thread: Thread, title: string): void {
	const who = persona(thread, title);
	const subtitle = [thread.traceId ? `trace ${thread.traceId}` : "", thread.startMillis === null ? "" : formatTimestamp(thread.startMillis / 1000, 1, where)].filter(Boolean).join(" · ");
	const link = thread.webUrl !== null && hostOpensLinks() ? thread.webUrl : null;
	drewLink = link !== null;
	root.append(chatHeader(who.name, who, subtitle, link));
	const totals = el("section", "totals");
	totals.setAttribute("aria-label", "Totals");
	const list = el("dl", "totals-list");
	for (const [name, value] of totalsRows(thread.totals, where.locale)) {
		const row = el("div", "total");
		row.append(el("dt", undefined, name), el("dd", undefined, value));
		list.append(row);
	}
	totals.append(list);
	root.append(totals);
	const partial = drawPartial(thread, link !== null);
	if (partial) {
		root.append(partial);
	}
	for (const note of thread.notes) {
		root.append(el("p", "panel-note", note));
	}
	const turns = el("ol", "turns");
	turns.setAttribute("aria-label", "Conversation");
	if (silentThread(thread)) {
		const { node, column } = agentRow(who);
		node.classList.add("notice-row");
		column.append(el("p", "notice", SILENT_NOTE));
		root.append(node);
	}
	turns.append(...thread.turns.map((turn, at) => drawTurn(thread, turn, at, who)));
	root.append(turns);
	const end = endNote(thread);
	if (end) {
		root.append(el("p", "end-note", end));
	}
}

let late = false;
const waiting = resultWait(() => {
	if (!result && cancelled === undefined) {
		late = true;
		render();
	}
});

let faulted = false;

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
		// Redrawing the same result replaces the button. Preserve keyboard focus and scroll position.
		const onButton = result === drawnFor && document.activeElement?.classList.contains("open-button") === true;
		draw();
		drawnFor = result;
		if (onButton) {
			root.querySelector<HTMLElement>(".open-button")?.focus({ preventScroll: true });
		}
	} catch {
		fault();
	}
}

function draw(): void {
	const lateNow = !result && cancelled === undefined && late;
	report(lateNow ? LATE_RESULT : "");
	root.replaceChildren();
	drewLink = false;
	if (cancelled !== undefined) {
		root.append(header(pendingTitle(input)), el("p", "message", cancelled));
		return;
	}
	if (!result) {
		if (lateNow) {
			// The persistent readout already announces this message.
			root.append(header(pendingTitle(input)), el("p", "message", LATE_RESULT));
			return;
		}
		const row = el("div", "row agent");
		const gutter = el("span", "avatar small blank");
		gutter.setAttribute("aria-hidden", "true");
		const bubble = el("div", "bubble agent typing pending");
		bubble.setAttribute("role", "status");
		bubble.append(el("span", "sr-only", "Reading the conversation…"));
		for (let dot = 0; dot < 3; dot++) {
			const mark = el("span", "typing-dot");
			mark.setAttribute("aria-hidden", "true");
			bubble.append(mark);
		}
		row.append(gutter, bubble);
		root.append(header(pendingTitle(input)), row);
		return;
	}
	const view = buildView(input, result, where.locale);
	switch (view.kind) {
		case "thread":
			renderThread(view.thread, view.title);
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

let tallest: number | null = null;

// A temporary scrollbar reflows text twice while the host resizes the iframe.
// Show it only when the content exceeds the host's height limit.
function fitScrollbar(): void {
	const height = Math.ceil(root.getBoundingClientRect().height);
	document.documentElement.classList.toggle("scrolls", tallest !== null && height > tallest);
}
// Safe-area insets can change padding alone, leaving the content box unchanged.
new ResizeObserver(fitScrollbar).observe(root, { box: "border-box" });

let painted = "";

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
	// Skip host font CSS because it can trigger network requests. Use local fallbacks for --font-sans.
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
	if (context.containerDimensions) {
		const size = context.containerDimensions;
		tallest = "height" in size ? size.height : (size.maxHeight ?? null);
	}
	// A new height limit alone won't trigger ResizeObserver.
	fitScrollbar();
	// Only localized text needs a redraw. CSS handles theme and style changes.
	const now = JSON.stringify(where);
	const changed = now !== painted;
	painted = now;
	return changed;
}

// MCP Apps requires views to declare their supported display modes.
const app = new App({ name: "SigNoz Thread", version: "1.0.0" }, { availableDisplayModes: ["inline"] }, { autoResize: true });

// Register before connect() because tool messages can arrive as soon as the handshake completes.
app.ontoolinput = guarded(fault, (params) => {
	input = (params.arguments ?? {}) as ToolInput;
	result = undefined;
	cancelled = undefined;
	refusedLink = null;
	late = false;
	waiting.start();
	render();
});
app.ontoolresult = guarded(fault, (params) => {
	waiting.stop();
	late = false;
	result = params as ToolResult;
	cancelled = undefined;
	refusedLink = null;
	asks++;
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
		if (!result && cancelled === undefined) {
			waiting.start();
		}
		// A result can render before the handshake reveals the host's link capabilities.
		const linkChanged = result !== undefined && drewLink !== hostOpensLinks();
		if (applyHostContext(app.getHostContext()) || linkChanged) {
			render();
		}
	}),
	(error: unknown) => {
		root.replaceChildren(header("SigNoz thread"), el("p", "callout danger", `Could not reach the host: ${error instanceof Error ? error.message : String(error)}`));
	},
);
