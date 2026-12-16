// Turns a signoz_render_thread call (its arguments and its result) into the
// conversation the page draws. Plain data in and out, so it runs under
// `node --test`.
//
// The result holds SigNoz's thread route as signoz_get_trace_details reads it
// (pkg/types/spantypes thread.go and pkg/types/aiobservabilitytypes at the
// pinned release), each span cut to what this view reads:
//
//   traceId                     the trace, as the server cleaned the argument
//   summary                     GET /traces/{id}/summary
//     .startTimestampMillis, .endTimestampMillis   the whole trace, Unix milliseconds
//     .totalErrorSpansCount
//     .ai                       present when any span is an AI span: the whole trace's
//       .llmCallCount, .toolCallCount, .tokens{input, output, cacheRead, cacheWrite, reasoning}, .totalCost
//   spans[]                     the trace's AI spans in time order: LLM calls, tool calls, agent spans
//     .span_id, .name, service.name, .time_unix (Unix ms), .duration_nano,
//     .has_error, .status_code_string, .status_message
//     .attributes               only gen_ai.request.model, gen_ai.tool.name, gen_ai.agent.name,
//                               the gen_ai.usage.* token counts, and signoz.gen_ai.usage.tokens.cost
//     .formattedInput[]         messages: {role, name?, parts[]}
//     .formattedOutput[]        messages: {role, name?, parts[], finish_reason?}
//     .formatterWarnings[]      what SigNoz could not read of the span's messages
//   pagination                  hasMore, and nextCall: the signoz_get_trace_details call that
//                               reads the spans after the last one
//   omittedMessages             set when the first span left messages out to fit:
//                               {spanId, formattedInput?, formattedOutput?} counts
//   truncatedFieldCount         how many values were cut short; each ends in "… [cut: N characters]"
//
// A part is {type, ...}: text {content}, reasoning {content}, compaction
// {content?}, tool_call {id?, name, arguments}, tool_call_response {id?,
// response}, server_tool_call {id?, name, server_tool_call},
// server_tool_call_response {id?, server_tool_call_response}, blob {modality,
// content (base64), mime_type?}, file {modality, file_id, mime_type?}, uri
// {modality, uri, mime_type?}, or any other type as sent.
//
// Message text is the user's data: this file returns it as strings, and the
// page puts strings into text nodes only. No part is ever loaded: a blob, a
// file, or a URI is named in words.

import { formatDuration, formatNumber } from "../chart/format.ts";

export interface ToolInput {
	traceId?: unknown;
}

export interface ToolResult {
	content?: unknown;
	structuredContent?: unknown;
	isError?: unknown;
}

/** How a finish reason reads: SigNoz's tones (FINISH_REASON_TONES in its AIThreadMessage/utils.ts). */
export type Tone = "success" | "warning" | "error" | "info";

/** Text longer than this shows its start and a control for the rest, as the SigNoz UI does (MAX_TEXT_LENGTH). */
export const MAX_TEXT_LENGTH = 1000;
/** A tool result this short, and not JSON, sits on its label line (SigNoz's MAX_INLINE_RESULT_LENGTH). */
export const MAX_INLINE_RESULT_LENGTH = 80;
/** Lines of a JSON value shown before a control for the rest; the SigNoz UI clamps a JSON tree at 10 rows. */
export const MAX_JSON_LINES = 10;

/** Text to show, with what of it is shown before the reader asks for the rest. */
export interface Text {
	text: string;
	/** The start shown first, or null when the whole text is short enough to show. */
	preview: string | null;
	/** How long the value was when the server cut it to fit the result, or null when it is whole. */
	cutFrom: number | null;
	/** Whether the text is JSON, written out with indentation. */
	json: boolean;
}

export interface ToolResultView {
	/** What the tool returned, as text. */
	content: Text;
	/** Whether it is short and plain enough to sit on the label line. */
	inline: boolean;
}

/** A tool span that ran a call, drawn on the call. */
export interface ToolRun {
	card: number;
	name: string;
	duration: number;
	error: boolean;
	statusMessage: string;
}

export interface CallPart {
	kind: "call";
	server: boolean;
	id: string;
	name: string;
	args: Text | null;
	/** The call's result, from wherever in the conversation it was recorded, or null. */
	result: ToolResultView | null;
	ran: ToolRun | null;
}

export interface ResultPart {
	kind: "result";
	server: boolean;
	id: string;
	result: ToolResultView;
	/** The name of the call it answers, when that call is shown. */
	callName: string;
	/** Whether the result is drawn with its call, so only a mark stays here. */
	shownWithCall: boolean;
}

export type Part =
	| { kind: "text"; content: Text }
	| { kind: "thinking"; label: string; content: Text | null }
	| CallPart
	| ResultPart
	| { kind: "media"; words: string }
	| { kind: "other"; type: string; content: Text }
	| { kind: "empty" };

export interface Message {
	role: string;
	/** SigNoz's label for the role, or the role as sent when SigNoz has none. */
	label: string;
	name: string;
	finishReason: string;
	tone: Tone;
	/** System and developer messages start closed, as in the SigNoz UI. */
	closed: boolean;
	parts: Part[];
}

export type CardKind = "llm" | "tool" | "agent" | "span";

export interface Tokens {
	input: number | null;
	output: number | null;
	cacheRead: number | null;
	cacheWrite: number | null;
	reasoning: number | null;
}

/** One span of the conversation. */
export interface Card {
	index: number;
	id: string;
	name: string;
	service: string;
	kind: CardKind;
	model: string;
	toolName: string;
	agentName: string;
	tokens: Tokens | null;
	cost: number | null;
	/** Nanoseconds from the start of the trace. */
	start: number;
	duration: number;
	error: boolean;
	statusMessage: string;
	/** Leading input messages that repeat a conversation shown above, kept for a reader who opens them. */
	repeated: Message[];
	input: Message[];
	output: Message[];
	warnings: string[];
	/** False when the span has no input or output messages at all. */
	recorded: boolean;
	/** A tool span drawn on the call it ran, not as a card of its own. */
	merged: boolean;
	/** Messages the result left out of this span to fit, by side. */
	omitted: { input: number; output: number };
	/** Messages of the span not in a shape this view reads, in whole or in part. */
	unread: number;
}

export interface Turn {
	/** The user's messages that start the turn, and the system messages sent with them. */
	prompt: Message[];
	/** The cards before the answer: model steps, tool calls, agent spans. */
	work: Card[];
	/** The model call whose output answers the turn, or null when no call in it does. */
	answer: Card | null;
}

export interface Totals {
	/** "trace" when the counts are SigNoz's for the whole trace, "shown" when they are added up from the spans shown. */
	scope: "trace" | "shown";
	spans: number;
	more: boolean;
	llmCalls: number;
	toolCalls: number;
	tokens: Tokens;
	cost: number | null;
	/** Nanoseconds from the trace's first start to its last end, or null. */
	duration: number | null;
	/** Error spans in the whole trace, AI or not, or null when the summary gives none. */
	traceErrors: number | null;
	shownErrors: number;
	/** Models of the spans shown, in first-use order. */
	models: string[];
}

export interface Thread {
	traceId: string;
	cards: Card[];
	turns: Turn[];
	totals: Totals;
	notes: string[];
}

export type View =
	| { kind: "thread"; title: string; thread: Thread }
	| { kind: "empty"; title: string; message: string }
	| { kind: "error"; title: string; message: string }
	| { kind: "unsupported"; title: string; message: string };

type Json = Record<string, unknown>;

function isObject(value: unknown): value is Json {
	return typeof value === "object" && value !== null && !Array.isArray(value);
}

function asArray(value: unknown): unknown[] {
	return Array.isArray(value) ? value : [];
}

function asString(value: unknown): string {
	return typeof value === "string" ? value : typeof value === "number" || typeof value === "boolean" ? String(value) : "";
}

/** A number as the SigNoz UI reads an attribute: Number() of it, when finite. */
function asNumber(value: unknown): number | null {
	if (value === undefined || value === null || value === "" || typeof value === "boolean") {
		return null;
	}
	const number = Number(value);
	return Number.isFinite(number) ? number : null;
}

function plural(count: number, one: string, many: string, locale?: string): string {
	return `${formatNumber(count, locale, "exact")} ${count === 1 ? one : many}`;
}

function textBlocks(result: ToolResult): string[] {
	return asArray(result.content).flatMap((block) => (isObject(block) && block.type === "text" && typeof block.text === "string" ? [block.text] : []));
}

/** An object or a list parsed from JSON text, or null. */
function parseJsonValue(text: string): object | null {
	try {
		const parsed: unknown = JSON.parse(text);
		return typeof parsed === "object" && parsed !== null ? parsed : null;
	} catch {
		return null;
	}
}

/** A trace ID as signoz_render_thread reads it: lower case, without dashes, or the trace ID of a traceparent header. */
export function cleanTraceId(raw: string): string {
	const value = raw.trim().toLowerCase();
	const header = /^[0-9a-f]{2}-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}$/.exec(value);
	return header ? header[1] : value.replaceAll("-", "");
}

/** The mark the server puts at the end of a value it cut to fit the result. */
const CUT_MARK = /… \[cut: (\d+) characters\]$/;

/** Text as the view shows it: JSON objects and lists written out, long text with its start first. */
export function textOf(value: unknown): Text {
	let text = typeof value === "string" ? value : value === undefined || value === null ? "" : (JSON.stringify(value, null, 2) ?? "");
	const cut = CUT_MARK.exec(text);
	let json = typeof value === "object" && value !== null;
	if (typeof value === "string") {
		// JSON text reads as a value: the SigNoz UI draws it as a tree.
		const parsed = parseJsonValue(text);
		if (parsed !== null) {
			text = JSON.stringify(parsed, null, 2);
			json = true;
		}
	}
	let preview: string | null = null;
	if (json) {
		const lines = text.split("\n");
		if (lines.length > MAX_JSON_LINES) {
			preview = `${lines.slice(0, MAX_JSON_LINES).join("\n")}\n…`;
		}
	} else if (text.length > MAX_TEXT_LENGTH) {
		preview = `${text.slice(0, MAX_TEXT_LENGTH)}…`;
	}
	return { text, preview, cutFrom: cut ? Number(cut[1]) : null, json };
}

const ROLE_LABELS: Record<string, string> = { system: "System", developer: "Developer", user: "User", assistant: "Assistant", tool: "Tool" };

const FINISH_TONES: Record<string, Tone> = { stop: "success", tool_call: "success", length: "warning", content_filter: "warning", compaction: "info", error: "error" };

/** The key that links a tool result to its call: server and client calls can share an id, so the kind is part of it. */
function callKey(id: string, server: boolean): string {
	return `${server ? "server" : "client"}:${id}`;
}

function resultView(value: unknown): ToolResultView {
	const content = textOf(value);
	return { content, inline: !content.json && content.text.length <= MAX_INLINE_RESULT_LENGTH };
}

/** Words for a part that holds or points at a file: never loaded, named instead. */
function mediaWords(part: Json): string {
	const type = asString(part.type);
	const modality = asString(part.modality) || "content";
	const mime = asString(part.mime_type);
	const kind = `${modality.charAt(0).toUpperCase()}${modality.slice(1)}${mime ? ` (${mime})` : ""}`;
	if (type === "blob") {
		return `${kind}: ${formatNumber(asString(part.content).length, undefined, "exact")} characters of inline base64 data, not shown.`;
	}
	if (type === "file") {
		return `${kind}: file ${asString(part.file_id) || "with no id"} uploaded to the provider, not shown.`;
	}
	return `${kind} at ${asString(part.uri) || "an address not recorded"}, not loaded.`;
}

/** A part as the view draws it, or null when it is not an object with a type. */
function readPart(raw: unknown): Part | null {
	if (!isObject(raw) || typeof raw.type !== "string") {
		return null;
	}
	switch (raw.type) {
		case "text": {
			const content = asString(raw.content);
			return content.trim() === "" ? { kind: "empty" } : { kind: "text", content: textOf(content) };
		}
		case "reasoning":
		case "compaction":
			return { kind: "thinking", label: raw.type === "reasoning" ? "Thinking" : "Compaction", content: asString(raw.content) ? textOf(raw.content) : null };
		case "tool_call":
		case "server_tool_call": {
			const args = raw.type === "tool_call" ? raw.arguments : raw.server_tool_call;
			return { kind: "call", server: raw.type === "server_tool_call", id: asString(raw.id), name: asString(raw.name), args: args === undefined || args === null || args === "" ? null : textOf(args), result: null, ran: null };
		}
		case "tool_call_response":
		case "server_tool_call_response":
			return {
				kind: "result",
				server: raw.type === "server_tool_call_response",
				id: asString(raw.id),
				result: resultView(raw.type === "tool_call_response" ? raw.response : raw.server_tool_call_response),
				callName: "",
				shownWithCall: false,
			};
		case "blob":
		case "file":
		case "uri":
			return { kind: "media", words: mediaWords(raw) };
		default: {
			const { type, ...rest } = raw;
			const content = textOf(type === "generic" && "content" in rest ? rest.content : rest);
			return content.text.trim() === "" || content.text === "{}" ? { kind: "empty" } : { kind: "other", type, content };
		}
	}
}

/** A message as the view draws it, or null when it has no role or no list of parts. */
function readMessage(raw: unknown): { message: Message; unreadParts: number } | null {
	if (!isObject(raw) || typeof raw.role !== "string" || !Array.isArray(raw.parts)) {
		return null;
	}
	const parts = raw.parts.map(readPart);
	const read = parts.filter((part): part is Part => part !== null);
	const finishReason = asString(raw.finish_reason);
	return {
		message: {
			role: raw.role,
			label: ROLE_LABELS[raw.role] ?? raw.role,
			name: asString(raw.name),
			finishReason,
			tone: (finishReason && FINISH_TONES[finishReason.toLowerCase()]) || "info",
			closed: raw.role === "system" || raw.role === "developer",
			parts: read.length === 0 ? [{ kind: "empty" }] : read,
		},
		unreadParts: parts.length - read.length,
	};
}

/** A message's identity for spotting a repeat: its role and parts, keys in order, without finish_reason or name. */
function fingerprint(raw: unknown): string {
	const sorted = (value: unknown): unknown => {
		if (Array.isArray(value)) {
			return value.map(sorted);
		}
		if (isObject(value)) {
			return Object.fromEntries(
				Object.keys(value)
					.sort()
					.map((key) => [key, sorted(value[key])]),
			);
		}
		return value;
	};
	return isObject(raw) ? JSON.stringify([raw.role, sorted(raw.parts)]) : JSON.stringify(raw) ?? "";
}

/** The SigNoz UI's order (getAiSpanKind): a tool name makes a tool span, an agent name an agent span, a model or token count an LLM call. */
function kindOf(attributes: Json): CardKind {
	if (attributes["gen_ai.tool.name"] !== undefined) {
		return "tool";
	}
	if (attributes["gen_ai.agent.name"] !== undefined) {
		return "agent";
	}
	const llm = ["gen_ai.request.model", "gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.usage.cache_read.input_tokens", "gen_ai.usage.cache_creation.input_tokens", "gen_ai.usage.reasoning.output_tokens"];
	return llm.some((key) => attributes[key] !== undefined) ? "llm" : "span";
}

function tokensOf(attributes: Json): Tokens | null {
	const tokens: Tokens = {
		input: asNumber(attributes["gen_ai.usage.input_tokens"]),
		output: asNumber(attributes["gen_ai.usage.output_tokens"]),
		cacheRead: asNumber(attributes["gen_ai.usage.cache_read.input_tokens"]),
		cacheWrite: asNumber(attributes["gen_ai.usage.cache_creation.input_tokens"]),
		reasoning: asNumber(attributes["gen_ai.usage.reasoning.output_tokens"]),
	};
	return Object.values(tokens).some((value) => value !== null) ? tokens : null;
}

/**
 * Input tokens with cache reads and writes counted once, as the SigNoz UI
 * counts them (getTotalInputTokens): a provider that counts the cache inside
 * the input reports more input than cache, one that counts it apart less.
 */
export function totalInputTokens(tokens: Tokens): number {
	const input = tokens.input ?? 0;
	const cache = (tokens.cacheRead ?? 0) + (tokens.cacheWrite ?? 0);
	return input < cache ? input + cache : input;
}

/** The longest run of leading messages `input` shares with one of the conversations shown before it. */
function repeatedPrefix(input: string[], seen: string[][]): number {
	let longest = 0;
	for (const conversation of seen) {
		let at = 0;
		while (at < input.length && at < conversation.length && input[at] === conversation[at]) {
			at += 1;
		}
		longest = Math.max(longest, at);
	}
	return longest;
}

interface ReadSpans {
	cards: Card[];
	unreadSpans: number;
	unreadMessages: number;
}

/**
 * Reads the spans into cards, in the result's time order. A span's leading
 * input messages that repeat the start of a conversation shown before it (an
 * earlier span's input and output, in order) are kept apart as repeated: an
 * LLM call usually sends the whole conversation so far again. Only an exact
 * run from the first message counts, so a message is never hidden for
 * looking like another.
 */
function readCards(spans: unknown[], startMillis: number | null, omitted: Json | null): ReadSpans {
	const cards: Card[] = [];
	const seen: string[][] = [];
	let unreadSpans = 0;
	let unreadMessages = 0;
	for (const raw of spans) {
		if (!isObject(raw) || typeof raw.span_id !== "string" || raw.span_id === "") {
			unreadSpans += 1;
			continue;
		}
		const attributes = isObject(raw.attributes) ? raw.attributes : {};
		const rawInput = asArray(raw.formattedInput);
		const rawOutput = asArray(raw.formattedOutput);
		const prints = rawInput.map(fingerprint);
		const repeatedCount = repeatedPrefix(prints, seen);
		seen.push([...prints, ...rawOutput.map(fingerprint)]);
		let unread = 0;
		const read = (list: unknown[]): Message[] =>
			list.flatMap((item) => {
				const message = readMessage(item);
				if (message === null) {
					unread += 1;
					return [];
				}
				unread += message.unreadParts > 0 ? 1 : 0;
				return [message.message];
			});
		const start = asNumber(raw.time_unix);
		const own = omitted !== null && omitted.spanId === raw.span_id;
		const left = { input: own ? (asNumber(omitted.formattedInput) ?? 0) : 0, output: own ? (asNumber(omitted.formattedOutput) ?? 0) : 0 };
		const repeated = read(rawInput.slice(0, repeatedCount));
		const input = read(rawInput.slice(repeatedCount));
		const output = read(rawOutput);
		cards.push({
			index: cards.length,
			id: raw.span_id,
			name: asString(raw.name) || "(no name)",
			service: asString(raw["service.name"]),
			kind: kindOf(attributes),
			model: asString(attributes["gen_ai.request.model"]),
			toolName: asString(attributes["gen_ai.tool.name"]),
			agentName: asString(attributes["gen_ai.agent.name"]),
			tokens: tokensOf(attributes),
			cost: asNumber(attributes["signoz.gen_ai.usage.tokens.cost"]),
			start: start !== null && startMillis !== null ? Math.max(0, start - startMillis) * 1e6 : 0,
			duration: Math.max(0, asNumber(raw.duration_nano) ?? 0),
			error: raw.has_error === true || asString(raw.status_code_string) === "Error",
			statusMessage: asString(raw.status_message),
			repeated,
			input,
			output,
			warnings: asArray(raw.formatterWarnings).map(asString).filter(Boolean),
			recorded: rawInput.length > 0 || rawOutput.length > 0 || left.input + left.output > 0,
			merged: false,
			omitted: left,
			unread,
		});
		unreadMessages += unread;
	}
	return { cards, unreadSpans, unreadMessages };
}

function partsOf(messages: Message[]): Part[] {
	return messages.flatMap((message) => message.parts);
}

/**
 * Puts each tool result with its call, across the whole conversation: the
 * SigNoz UI links a result only to a call in its own span. A result whose call
 * is shown earlier moves under that call and leaves a mark where it was, unless
 * the call already has a result that reads differently. A tool span that only
 * repeats a call shown earlier and returns its result is drawn on that call.
 *
 * An id names a call only in its place: some agents use one again. A call in
 * a model's output is always a new call. A model's input sends the
 * conversation again in order, so the nth call of an id in it is the nth call
 * recorded with that id; a tool span runs the latest. A result answers the
 * call of its id last met in its own span, else the latest recorded.
 */
function linkCalls(cards: Card[]): void {
	const recorded = new Map<string, CallPart[]>();
	// A call sent again, folded or not, with the call it repeats.
	const replays: [CallPart, CallPart][] = [];
	for (const card of cards) {
		const asked = partsOf(card.input);
		const answered = partsOf(card.output);
		// SigNoz's tool formatter leaves the id out when a tool span has none: its one call and its one result go together.
		const looseCalls = asked.filter((part): part is CallPart => part.kind === "call" && part.id === "");
		const looseResults = answered.filter((part): part is ResultPart => part.kind === "result" && part.id === "");
		if (card.kind === "tool" && looseCalls.length === 1 && looseResults.length === 1 && looseCalls[0].server === looseResults[0].server) {
			looseCalls[0].result = looseResults[0].result;
			looseResults[0].callName = looseCalls[0].name;
			looseResults[0].shownWithCall = true;
		}
		const only = asked.length === 1 && asked[0].kind === "call" && asked[0].id !== "" ? asked[0] : null;
		const ran = only ? recorded.get(callKey(only.id, only.server))?.at(-1) : undefined;
		// A span with something to say of its own messages stays a card: a call has no place for its notes.
		const quiet = card.warnings.length === 0 && card.unread === 0;
		if (card.kind === "tool" && quiet && only && ran && ran.name === only.name && card.repeated.length === 0 && answered.every((part) => part.kind === "result" && part.id === only.id && part.server === only.server)) {
			card.merged = true;
			ran.ran = { card: card.index, name: card.name, duration: card.duration, error: card.error, statusMessage: card.statusMessage };
			const first = answered[0];
			if (first?.kind === "result" && ran.result === null) {
				ran.result = first.result;
			}
			continue;
		}
		const met = new Map<string, number>();
		const current = new Map<string, CallPart>();
		const record = (key: string, part: CallPart): void => {
			recorded.set(key, [...(recorded.get(key) ?? []), part]);
			current.set(key, part);
		};
		const answer = (part: ResultPart): void => {
			const key = callKey(part.id, part.server);
			const linked = current.get(key) ?? recorded.get(key)?.at(-1);
			if (!linked) {
				return;
			}
			part.callName = linked.name;
			if (linked.result === null) {
				linked.result = part.result;
				part.shownWithCall = true;
			} else if (linked.result.content.text === part.result.content.text) {
				part.shownWithCall = true;
			}
		};
		for (const part of [...partsOf(card.repeated), ...asked]) {
			if (part.kind === "call" && part.id !== "") {
				const key = callKey(part.id, part.server);
				const nth = met.get(key) ?? 0;
				met.set(key, nth + 1);
				const known = card.kind === "tool" ? recorded.get(key)?.at(-1) : recorded.get(key)?.[nth];
				if (known && known.name === part.name) {
					replays.push([part, known]);
					current.set(key, known);
				} else {
					record(key, part);
				}
			} else if (part.kind === "result" && part.id !== "") {
				answer(part);
			}
		}
		for (const part of answered) {
			if (part.kind === "call" && part.id !== "") {
				record(callKey(part.id, part.server), part);
			} else if (part.kind === "result" && part.id !== "") {
				answer(part);
			}
		}
	}
	// A call sent again reads as the one it repeats, result included, so the mark its result leaves points at something.
	for (const [part, known] of replays) {
		part.result = known.result;
		part.ran = known.ran;
	}
}

/** Whether a message is the user's own words: a user message with something other than tool results. */
function isPrompt(message: Message): boolean {
	return message.role === "user" && message.parts.some((part) => part.kind !== "result");
}

/** Whether a call's output answers the turn: text, and no tool call to wait on. */
function answers(card: Card): boolean {
	const parts = partsOf(card.output);
	return card.kind === "llm" && parts.some((part) => part.kind === "text") && !parts.some((part) => part.kind === "call");
}

/**
 * Lays the cards out by turn. A turn starts at a card whose new input holds
 * user's words not lifted before, once the turn before it has a prompt or a
 * model call; that prompt, and the system messages sent with it, are lifted
 * out of the card. Words lifted before do not start a turn: a call whose
 * input does not repeat the one before from its first message (a system
 * message with the time in it) sends them again. The same words are new
 * when a card's input holds them more times than they were asked before
 * ("Continue" twice). Its answer is its last
 * model call whose output is text with no tool call; the cards before that
 * are its work. A tool span drawn on its call is in no turn's list.
 */
function layTurns(cards: Card[]): Turn[] {
	const groups: { prompt: Message[]; cards: Card[] }[] = [];
	const asked = new Map<string, number>();
	const said = (message: Message): string => JSON.stringify([message.role, message.parts]);
	for (const card of cards) {
		// The nth time a card's input holds some words, folded history included, they are new if asked fewer than n times before.
		const met = new Map<string, number>();
		const count = (message: Message): number => {
			const times = (met.get(said(message)) ?? 0) + 1;
			met.set(said(message), times);
			return times;
		};
		card.repeated.filter(isPrompt).forEach(count);
		const fresh = card.input.filter((message) => isPrompt(message) && count(message) > (asked.get(said(message)) ?? 0));
		const lifts = fresh.length > 0;
		let current = groups.at(-1);
		const busy = current !== undefined && (current.prompt.length > 0 || current.cards.some((each) => each.kind === "llm"));
		if (current === undefined || (lifts && busy)) {
			current = { prompt: [], cards: [] };
			groups.push(current);
		}
		if (lifts) {
			const lifted = card.input.filter((message) => fresh.includes(message) || message.role === "system" || message.role === "developer");
			current.prompt.push(...lifted);
			card.input = card.input.filter((message) => !lifted.includes(message));
			for (const message of fresh) {
				asked.set(said(message), (asked.get(said(message)) ?? 0) + 1);
			}
		}
		current.cards.push(card);
	}
	return groups.map(({ prompt, cards: inTurn }) => {
		const last = inTurn.findLastIndex(answers);
		const answer = last === -1 ? null : inTurn[last];
		return { prompt, work: inTurn.filter((card) => card !== answer && !card.merged), answer };
	});
}

function readTotals(summary: Json, cards: Card[], more: boolean): Totals {
	const ai = isObject(summary.ai) ? summary.ai : null;
	const start = asNumber(summary.startTimestampMillis);
	const end = asNumber(summary.endTimestampMillis);
	const models: string[] = [];
	for (const card of cards) {
		if (card.model && !models.includes(card.model)) {
			models.push(card.model);
		}
	}
	const base = {
		spans: cards.length,
		more,
		duration: start !== null && end !== null && end >= start ? (end - start) * 1e6 : null,
		traceErrors: asNumber(summary.totalErrorSpansCount),
		shownErrors: cards.filter((card) => card.error).length,
		models,
	};
	if (ai) {
		const tokens = isObject(ai.tokens) ? ai.tokens : {};
		return {
			...base,
			scope: "trace",
			llmCalls: asNumber(ai.llmCallCount) ?? 0,
			toolCalls: asNumber(ai.toolCallCount) ?? 0,
			tokens: { input: asNumber(tokens.input), output: asNumber(tokens.output), cacheRead: asNumber(tokens.cacheRead), cacheWrite: asNumber(tokens.cacheWrite), reasoning: asNumber(tokens.reasoning) },
			cost: asNumber(ai.totalCost),
		};
	}
	const sum = (pick: (tokens: Tokens) => number | null): number | null => {
		const values = cards.flatMap((card) => {
			const value = card.tokens ? pick(card.tokens) : null;
			return value === null ? [] : [value];
		});
		return values.length === 0 ? null : values.reduce((total, value) => total + value, 0);
	};
	const costs = cards.flatMap((card) => (card.cost === null ? [] : [card.cost]));
	return {
		...base,
		scope: "shown",
		llmCalls: cards.filter((card) => card.kind === "llm").length,
		toolCalls: cards.filter((card) => card.kind === "tool").length,
		tokens: { input: sum((t) => t.input), output: sum((t) => t.output), cacheRead: sum((t) => t.cacheRead), cacheWrite: sum((t) => t.cacheWrite), reasoning: sum((t) => t.reasoning) },
		cost: costs.length === 0 ? null : costs.reduce((total, value) => total + value, 0),
	};
}

/** What the view says when the result has not come within the wait. src/shared/fallbacks.ts holds the other views' words. */
export const LATE_RESULT = "The result has not arrived yet. It may still come, and the conversation draws when it does. If it does not, ask for the thread again.";

/** What the view says of a trace with no AI spans, after the SigNoz UI's words (ThreadNoAiSpans). */
export const NO_AI_SPANS = "This trace has no spans from AI-related actions, so it has no conversation to show.";

/** The title to show while the conversation is still being read. */
export function pendingTitle(input: ToolInput | undefined): string {
	const traceId = cleanTraceId(asString(input?.traceId));
	return traceId === "" ? "Thread" : `Thread of trace ${traceId}`;
}

function buildThread(envelope: Json, title: string, locale?: string): View {
	const summary = isObject(envelope.summary) ? envelope.summary : {};
	const pagination = isObject(envelope.pagination) ? envelope.pagination : {};
	const more = pagination.hasMore === true;
	const omitted = isObject(envelope.omittedMessages) ? envelope.omittedMessages : null;
	const { cards, unreadSpans, unreadMessages } = readCards(asArray(envelope.spans), asNumber(summary.startTimestampMillis), omitted);
	if (cards.length === 0) {
		if (unreadSpans > 0) {
			return { kind: "unsupported", title, message: `SigNoz returned ${plural(unreadSpans, "span that is", "spans that are", locale)} not in a shape this view can read.` };
		}
		return { kind: "empty", title, message: NO_AI_SPANS };
	}
	linkCalls(cards);
	const turns = layTurns(cards);
	const notes: string[] = [];
	if (more) {
		notes.push(`More of the conversation follows these ${plural(cards.length, "span", "spans", locale)}. This view cannot load it: the call in the result's pagination.nextCall, signoz_get_trace_details with view "thread", reads it.`);
	}
	const cut = asNumber(envelope.truncatedFieldCount) ?? 0;
	if (cut > 0) {
		notes.push(`${plural(cut, "value is", "values are", locale)} cut short to fit the result, each marked where it is. signoz_get_trace_details with the trace ID and a span's ID returns that span whole.`);
	}
	if (unreadSpans > 0) {
		notes.push(`${plural(unreadSpans, "span of the result is", "spans of the result are", locale)} not in a shape this view can read, so ${unreadSpans === 1 ? "it is" : "they are"} left out.`);
	}
	if (unreadMessages > 0) {
		notes.push(`${plural(unreadMessages, "message is", "messages are", locale)} not in a shape this view can read, in whole or in part, so what cannot be read is left out.`);
	}
	return { kind: "thread", title, thread: { traceId: asString(envelope.traceId), cards, turns, totals: readTotals(summary, cards, more), notes } };
}

/**
 * Builds the view for a finished call. It never throws: a host mounts the view
 * for every call, including ones that failed.
 */
export function buildView(input: ToolInput | undefined, result: ToolResult, locale?: string): View {
	const blocks = textBlocks(result);
	let title = pendingTitle(input);
	if (result.isError === true) {
		return { kind: "error", title, message: blocks.join("\n\n").trim() || "The conversation could not be read, and the result says nothing more." };
	}
	const parsed = isObject(result.structuredContent) ? result.structuredContent : parseJsonValue(blocks[0] ?? "");
	const envelope = isObject(parsed) ? parsed : null;
	if (!envelope || !Array.isArray(envelope.spans) || !isObject(envelope.summary)) {
		return { kind: "unsupported", title, message: "This result holds no conversation in a shape this view reads." };
	}
	const traceId = asString(envelope.traceId);
	if (traceId !== "") {
		title = `Thread of trace ${traceId}`;
	}
	return buildThread(envelope, title, locale);
}

/** A card's kind in words. */
export function kindLabel(card: Card): string {
	return { llm: "LLM call", tool: "Tool call", agent: "Agent", span: "Span" }[card.kind];
}

/** Tokens as a card or the totals show them: in and out, then the cache and reasoning counts SigNoz has. */
export function tokenWords(tokens: Tokens, locale?: string): string {
	const words: string[] = [];
	if (tokens.input !== null || tokens.cacheRead !== null || tokens.cacheWrite !== null) {
		words.push(`${formatNumber(totalInputTokens(tokens), locale, "exact")} in`);
	}
	if (tokens.output !== null) {
		words.push(`${formatNumber(tokens.output, locale, "exact")} out`);
	}
	const extra: string[] = [];
	if (tokens.cacheRead) {
		extra.push(`${formatNumber(tokens.cacheRead, locale, "exact")} cache read`);
	}
	if (tokens.cacheWrite) {
		extra.push(`${formatNumber(tokens.cacheWrite, locale, "exact")} cache write`);
	}
	if (tokens.reasoning) {
		extra.push(`${formatNumber(tokens.reasoning, locale, "exact")} reasoning`);
	}
	return `${words.join(" / ")}${extra.length > 0 ? ` (${extra.join(", ")})` : ""}`;
}

/** A cost in US dollars, with the digits a fraction of a cent needs. */
export function costWords(cost: number, locale?: string): string {
	const options: Intl.NumberFormatOptions = { style: "currency", currency: "USD", maximumSignificantDigits: 4 };
	try {
		return new Intl.NumberFormat(locale, options).format(cost);
	} catch {
		// A host can send a tag this browser does not know.
		return new Intl.NumberFormat(undefined, options).format(cost);
	}
}

/** What a card's header says after its name: model, tool, or agent, then duration, tokens, cost. */
export function cardFacts(card: Card, locale?: string): string[] {
	const facts: string[] = [];
	const what = card.model || (card.kind === "tool" ? card.toolName : card.kind === "agent" ? card.agentName : "");
	if (what && what !== card.name) {
		facts.push(what);
	}
	facts.push(formatDuration(card.duration, locale));
	if (card.tokens) {
		facts.push(`${tokenWords(card.tokens, locale)} tokens`);
	}
	if (card.cost !== null) {
		facts.push(costWords(card.cost, locale));
	}
	return facts;
}

/** A card's accessible name: its kind, name, the facts its header shows, and an error. */
export function cardLabel(card: Card, locale?: string): string {
	return `${kindLabel(card)} ${card.name}: ${cardFacts(card, locale).join(", ")}${card.error ? ", failed" : ""}`;
}

/** Tool calls drawn on their calls, as a turn's work counts them. */
function ranCalls(cards: Card[]): CallPart[] {
	return cards.flatMap((card) => partsOf(card.output)).filter((part): part is CallPart => part.kind === "call" && part.ran !== null);
}

/** The label of a turn's work: what it holds, and how many of its spans failed. */
export function workLabel(work: Card[], locale?: string): string {
	const ran = ranCalls(work);
	const counts: [number, string, string][] = [
		[work.filter((card) => card.kind === "llm").length, "model call", "model calls"],
		[work.filter((card) => card.kind === "tool").length + ran.length, "tool call", "tool calls"],
		[work.filter((card) => card.kind === "agent").length, "agent span", "agent spans"],
		[work.filter((card) => card.kind === "span").length, "other span", "other spans"],
	];
	const words = counts.filter(([count]) => count > 0).map(([count, one, many]) => plural(count, one, many, locale));
	const failed = work.filter((card) => card.error).length + ran.filter((call) => call.ran?.error === true).length;
	return `Work: ${words.join(", ") || "nothing recorded"}${failed > 0 ? `, ${plural(failed, "error", "errors", locale)}` : ""}`;
}

/** The totals over the conversation, as label and value pairs. */
export function totalsRows(totals: Totals, locale?: string): [string, string][] {
	const scope = totals.scope === "trace" ? "" : " (spans shown)";
	const rows: [string, string][] = [["Spans shown", `${formatNumber(totals.spans, locale, "exact")}${totals.more ? ", more follow" : ""}`]];
	rows.push([`LLM calls${scope}`, formatNumber(totals.llmCalls, locale, "exact")]);
	rows.push([`Tool calls${scope}`, formatNumber(totals.toolCalls, locale, "exact")]);
	if (totals.models.length > 0) {
		rows.push([totals.more ? "Models (spans shown)" : "Models", totals.models.join(", ")]);
	}
	const tokens = tokenWords(totals.tokens, locale);
	if (tokens !== "") {
		rows.push([`Tokens${scope}`, tokens]);
	}
	if (totals.cost !== null) {
		rows.push([`Cost${scope}`, costWords(totals.cost, locale)]);
	}
	if (totals.duration !== null) {
		rows.push(["Duration", formatDuration(totals.duration, locale)]);
	}
	if (totals.traceErrors !== null && totals.traceErrors > 0) {
		rows.push(["Errors", `${plural(totals.traceErrors, "span", "spans", locale)} in the trace${totals.shownErrors > 0 ? `, ${formatNumber(totals.shownErrors, locale, "exact")} shown here` : ""}`]);
	} else if (totals.shownErrors > 0) {
		rows.push(["Errors", `${plural(totals.shownErrors, "span", "spans", locale)} shown here`]);
	}
	return rows;
}

/** What a card says of messages it does not show in full: none recorded, messages left out, and messages it could not read. */
export function cardNotes(card: Card, locale?: string): string[] {
	const notes: string[] = [];
	if (!card.recorded) {
		notes.push("This span has no input or output messages recorded.");
	}
	if (card.omitted.input > 0 || card.omitted.output > 0) {
		const parts: string[] = [];
		if (card.omitted.input > 0) {
			parts.push(`its ${plural(card.omitted.input, "earliest input message", "earliest input messages", locale)}`);
		}
		if (card.omitted.output > 0) {
			parts.push(`its ${plural(card.omitted.output, "last output message", "last output messages", locale)}`);
		}
		notes.push(`To fit the result, this span leaves out ${parts.join(" and ")}. signoz_get_trace_details with the trace ID and span ${card.id} returns it whole.`);
	}
	for (const warning of card.warnings) {
		notes.push(`SigNoz could not read all of this span's messages: ${warning}`);
	}
	if (card.unread > 0) {
		notes.push(`${plural(card.unread, "message of this span is", "messages of this span are", locale)} not in a shape this view can read, in whole or in part.`);
	}
	return notes;
}

/** The words of a disclosure that holds messages a card repeats from above. */
export function repeatedLabel(count: number, locale?: string): string {
	return `${plural(count, "earlier message", "earlier messages", locale)}, repeated from above`;
}

/** What a mark says where a tool result was, when the result is drawn with its call. */
export function movedResultWords(part: ResultPart): string {
	return `Result of ${part.callName || "the tool call"}: shown with its call.`;
}

/** What a value cut to fit the result says. */
export function cutWords(content: Text, locale?: string): string | null {
	return content.cutFrom === null ? null : `Cut to fit the result: ${formatNumber(content.cutFrom, locale, "exact")} characters in all.`;
}
