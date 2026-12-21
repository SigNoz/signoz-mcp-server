// The conversation view's model, over signoz_render_thread results built in
// fixtures.ts as the server builds them from SigNoz's thread route.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";

import { MAX_TEXT_LENGTH, NO_AI_SPANS, NO_MESSAGES_NOTE, buildView, cardFacts, cardNotes, contextOf, endNote, finishWarning, initials, linkTarget, offsetWords, partialBanner, pendingTitle, persona, pillLabel, replyReceipt, silentThread, speaker, textOf, totalsRows, turnClock, workSteps, workSummary, workWords } from "./model.ts";
import type { CallPart, Card, Message, Part, ResultPart, Thread, View } from "./model.ts";
import { LONG_ANSWER, T0, TRACE, answer, call, conversation, llm, message, midway, output, result, silent, span, summary, text, unanswered } from "./fixtures.ts";

function thread(view: View): Thread {
	assert.equal(view.kind, "thread", JSON.stringify(view));
	return (view as Extract<View, { kind: "thread" }>).thread;
}

// Drawn for en-US, so the numbers in the words do not follow the locale of the machine running the tests.
function draw(spans: Record<string, unknown>[], extra: Record<string, unknown> = {}): Thread {
	return thread(buildView({ traceId: TRACE }, result({ spans, ...extra }), "en-US"));
}

function words(messages: Message[]): string[] {
	return messages.map((each) => `${each.label}: ${each.parts.map((part) => (part.kind === "text" ? part.content.text : part.kind)).join(" ")}`);
}

function byId(of: Thread, id: string): Card {
	const card = of.cards.find((each) => each.id === id);
	assert.ok(card, id);
	return card;
}

function partsOf(messages: Message[]): Part[] {
	return messages.flatMap((each) => each.parts);
}

test("a conversation reads by turn: the prompt, the work behind a summary, and the answer", () => {
	const view = draw(conversation());

	assert.equal(view.turns.length, 2);
	const [first, second] = view.turns;
	assert.deepEqual(words(first.prompt), [
		"System: You are a support agent for Example Store. Use the tools to look up orders and issue refunds. Never refund more than the captured amount.",
		"User: I was charged twice for order ord_7719, please refund the duplicate charge.",
	]);
	// The agent span and the model steps before the answer are the work; the tool spans are drawn on their calls.
	assert.deepEqual(
		first.work.map((card) => card.id),
		["agent", "llm1", "llm2"],
	);
	assert.equal(first.answer?.id, "llm3");
	assert.deepEqual(words(second.prompt), ["User: Please try again now."]);
	assert.deepEqual(second.work, []);
	assert.equal(second.answer?.id, "llm4");
	// The prompt is lifted out of its card, so it is not drawn twice.
	assert.deepEqual(byId(view, "llm1").input, []);
	assert.deepEqual(byId(view, "llm4").input, []);
});

test("an LLM call's replay of the conversation so far is kept apart, not drawn again", () => {
	const view = draw(conversation());

	assert.equal(byId(view, "llm1").repeated.length, 0);
	// llm2 sends the system message, the ask, and the lookup call again; only the lookup's result is new.
	assert.equal(byId(view, "llm2").repeated.length, 3);
	assert.equal(byId(view, "llm3").repeated.length, 5);
	assert.equal(byId(view, "llm4").repeated.length, 7);
	assert.deepEqual(words(byId(view, "llm4").repeated).slice(0, 2), words(view.turns[0].prompt));

	// Without a run that starts at the first message, nothing is hidden: the same words later in the input stay.
	const echo = message("user", text("hello"));
	const shuffled = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [echo], output: [output("stop", text("hi"))] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [message("system", text("be brief")), echo], output: [output("stop", text("hi again"))] }),
	]);
	assert.equal(byId(shuffled, "b").repeated.length, 0);
	assert.deepEqual(words(byId(shuffled, "b").input), ["System: be brief", "User: hello"]);
});

test("each tool call is drawn with its result and the span that ran it, and the result's own place keeps a mark", () => {
	const view = draw(conversation());

	const lookup = partsOf(byId(view, "llm1").output)[0] as CallPart;
	assert.equal(lookup.kind, "call");
	assert.equal(lookup.name, "lookup_order");
	assert.equal(lookup.args?.text, `{\n  "order_id": "ord_7719"\n}`);
	assert.ok(lookup.result?.content.text.includes(`"charges": [`), JSON.stringify(lookup.result));
	assert.deepEqual({ ...lookup.ran, duration: undefined }, { card: 2, name: "execute_tool lookup_order", duration: undefined, error: false, statusMessage: "" });

	const refund = partsOf(byId(view, "llm2").output)[0] as CallPart;
	assert.equal(refund.result?.content.text, "error: card network timeout");
	assert.equal(refund.result?.inline, true, "a short plain result sits on its label line");
	assert.equal(refund.ran?.error, true);
	assert.equal(refund.ran?.statusMessage, "card network timeout");
	assert.ok(byId(view, "tool1").merged && byId(view, "tool2").merged);

	// The result in the next call's input is the same one: a mark stays there.
	const moved = partsOf(byId(view, "llm2").input)[0] as ResultPart;
	assert.equal(moved.kind, "result");
	assert.equal(moved.shownWithCall, true);
	assert.equal(moved.callName, "lookup_order");
});

test("a result that reads differently from the one drawn with its call stays where it is, and an unknown call's result too", () => {
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", call("c1", "search", { q: "x" }))] }),
		span({ id: "t", name: "execute_tool search", at: 20, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", call("c1", "search", { q: "x" }))], output: [message("tool", answer("c1", "three hits"))] }),
		span({ id: "b", name: "chat", at: 30, took: 10, attributes: llm(1, 1), input: [message("tool", answer("c1", "three hits, abridged")), message("tool", answer("c9", "orphan"))], output: [output("stop", text("done"))] }),
	]);

	const [different, unknown] = partsOf(byId(view, "b").input) as ResultPart[];
	assert.equal(different.shownWithCall, false);
	assert.equal(different.callName, "search", "it still names the call it answers");
	assert.equal(unknown.shownWithCall, false);
	assert.equal(unknown.callName, "");
	assert.equal((partsOf(byId(view, "a").output)[0] as CallPart).result?.content.text, "three hits");
});

test("a tool span with no call drawn before it is a card of its own, its call and result together", () => {
	const view = draw([span({ id: "t", name: "execute_tool search", at: 0, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", call("c1", "search", { q: "x" }))], output: [message("tool", answer("c1", "hits"))] })]);

	const card = byId(view, "t");
	assert.equal(card.merged, false);
	assert.equal(card.kind, "tool");
	assert.equal((partsOf(card.input)[0] as CallPart).result?.content.text, "hits");
	assert.equal((partsOf(card.output)[0] as ResultPart).shownWithCall, true);
	assert.deepEqual(view.turns[0].work.map((each) => each.id), ["t"]);
	assert.equal(view.turns[0].answer, null);
	// The span is the run: its step counts as done though no call names it.
	const steps = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(workSummary(view, view.turns[0], steps).tools.map((tool) => [tool.name, tool.state]), [["search", "done"]]);
	// The row is named for the tool, and its facts do not name it again.
	assert.deepEqual(steps.map((step) => [step.name, step.facts]), [["search", ["5 ms"]]]);
	// With no result recorded either: the span still ran.
	const bare = draw([span({ id: "t", name: "execute_tool search", at: 0, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", call("c1", "search", { q: "x" }))] })]);
	assert.deepEqual(workSummary(bare, bare.turns[0], workSteps(bare, bare.turns[0], "en-US")).tools.map((tool) => tool.state), ["done"]);
});

test("a tool span whose call has no id shows its own result under the call", () => {
	// SigNoz's tool formatter leaves the id out when the span has no gen_ai.tool.call.id.
	const view = draw([span({ id: "t", name: "execute_tool search", at: 0, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", { type: "tool_call", name: "search", arguments: { q: "x" } })], output: [message("tool", { type: "tool_call_response", response: "hits" })] })]);

	const card = byId(view, "t");
	const searched = partsOf(card.input)[0] as CallPart;
	assert.equal(searched.result?.content.text, "hits");
	assert.equal((partsOf(card.output)[0] as ResultPart).shownWithCall, true);
});

test("a tool span SigNoz could not read in full is one step on its call, with the warning", () => {
	const lookup = call("c1", "lookup_order", { order_id: "o1" });
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", text("Where is my order?"))], output: [output("tool_call", lookup)] }),
		span({ id: "t", name: "execute_tool lookup_order", at: 10, took: 5, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", lookup)], output: [message("tool", answer("c1", "shipped"))], error: "bad gateway", warnings: ["gen_ai.tool.call.result: not JSON"] }),
	]);

	const steps = workSteps(view, view.turns[0], "en-US");
	// One row for the one run: failed, with its result and what SigNoz could not read.
	assert.deepEqual(steps.map((step) => [step.kind, step.name, step.failed]), [["model", "chat", false], ["tool", "lookup_order", true]]);
	assert.equal(steps[1].call?.result?.content.text, "shipped");
	assert.deepEqual(steps[1].notes, ["SigNoz could not read all of this span's messages: gen_ai.tool.call.result: not JSON"]);
	assert.deepEqual(workSummary(view, view.turns[0], steps).tools.map((tool) => tool.state), ["failed"]);
});

test("a tool span with a warning stays a card when its call is not a model call's, so has no row of its own", () => {
	const lookup = call("c1", "lookup_order", { order_id: "o1" });
	const tool = span({ id: "t", name: "execute_tool lookup_order", at: 10, took: 5, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", { type: "tool_call", id: "c1", name: "lookup_order" })], output: [message("tool", answer("c1", "shipped"))], warnings: ["gen_ai.tool.call.result: not JSON"] });
	const warned = ["SigNoz could not read all of this span's messages: gen_ai.tool.call.result: not JSON"];
	// The agent span records the call; no model call of the page does.
	const inAgent = draw([span({ id: "agent", name: "invoke_agent", at: 0, took: 50, attributes: { "gen_ai.agent.name": "support-agent" }, input: [message("user", text("Where is my order?"))], output: [message("assistant", lookup)] }), tool]);
	assert.equal(byId(inAgent, "t").merged, false);
	assert.deepEqual(workSteps(inAgent, inAgent.turns[0], "en-US").find((step) => step.kind === "tool")?.notes, warned);
	// Without a warning the span is drawn on the agent's call, as before, and the call takes the arguments only the span recorded.
	const calm = draw([span({ id: "agent", name: "invoke_agent", at: 0, took: 50, attributes: { "gen_ai.agent.name": "support-agent" }, input: [message("user", text("Where is my order?"))], output: [message("assistant", { type: "tool_call", id: "c1", name: "lookup_order" })] }), span({ id: "t", name: "execute_tool lookup_order", at: 10, took: 5, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", lookup)], output: [message("tool", answer("c1", "shipped"))] })]);
	assert.equal(byId(calm, "t").merged, true);
	assert.equal((partsOf(byId(calm, "agent").output)[0] as CallPart).args?.text.includes("o1"), true, "arguments recorded only on the tool span show on the call");
});

test("a failed tool and a failed model step are counted together in words", () => {
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", call("c1", "search", {}))], error: "rate limited" }),
		span({ id: "t", name: "execute_tool search", at: 10, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", call("c1", "search", {}))], output: [message("tool", answer("c1", "no"))], error: "timeout" }),
	]);
	const steps = workSteps(view, view.turns[0], "en-US");
	assert.equal(workWords(workSummary(view, view.turns[0], steps), "en-US"), "Worked for 15 ms, 2 steps failed");
});

test("a turn's time counts its own spans, not the tools of a turn its input sends again", () => {
	// A changed system message keeps the second input from folding, so it holds the first turn's call again.
	const lookup = call("c1", "lookup_order", { order_id: "o1" });
	const ask = message("user", text("Where is my order?"));
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:00.")), ask], output: [output("tool_call", lookup)] }),
		span({ id: "t", name: "execute_tool lookup_order", at: 10, took: 5, attributes: { "gen_ai.tool.name": "lookup_order" }, input: [message("assistant", lookup)], output: [message("tool", answer("c1", "shipped"))] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:00.")), ask, message("assistant", lookup), message("tool", answer("c1", "shipped"))], output: [output("stop", text("It has shipped."))] }),
		span({ id: "c", name: "chat", at: 5000, took: 200, attributes: llm(1, 1), input: [message("system", text("It is 10:05.")), ask, message("assistant", lookup), message("tool", answer("c1", "shipped")), message("assistant", text("It has shipped.")), message("user", text("Thanks. When will it arrive?"))], output: [output("stop", text("Tomorrow."))] }),
	]);

	assert.equal(view.turns.length, 2);
	assert.equal(turnClock(view, view.turns[1]), (T0 + 5000) / 1000);
});

test("tools a model called at once are listed as they started, and a span named for more than its tool says so", () => {
	const slow = call("c1", "search", { q: "a" });
	const fast = call("c2", "fetch", { url: "b" });
	const tool = (id: string, name: string, at: number, asked: Record<string, unknown>, callId: string) =>
		span({ id, name, at, took: 5, attributes: { "gen_ai.tool.name": id }, input: [message("assistant", asked)], output: [message("tool", answer(callId, "ok"))] });
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", slow, fast)] }),
		tool("fetch", "execute_tool fetch", 15, fast, "c2"),
		tool("search", "web.search attempt 2", 50, slow, "c1"),
		span({ id: "b", name: "chat", at: 80, took: 10, attributes: llm(1, 1), input: [message("user", text("go")), message("assistant", slow, fast), message("tool", answer("c1", "ok"), answer("c2", "ok"))], output: [output("stop", text("Done."))] }),
	]);

	const steps = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(steps.slice(1).map((step) => [step.name, offsetWords(step.offset, "en-US"), step.facts]), [
		["fetch", "+15 ms", ["5 ms"]],
		["search", "+50 ms", ["span web.search attempt 2", "5 ms"]],
	]);
});

test("model calls that overlap are listed with their tools in the order everything started", () => {
	const search = call("c1", "search", { q: "a" });
	const view = draw([
		span({ id: "a", name: "chat planner", at: 0, took: 300, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", search, call("c9", "never_ran", {}))] }),
		span({ id: "b", name: "chat critic", at: 10, took: 20, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", call("c2", "fetch", {}))] }),
		span({ id: "fetch", name: "execute_tool fetch", at: 40, took: 5, attributes: { "gen_ai.tool.name": "fetch" }, input: [message("assistant", call("c2", "fetch", {}))], output: [message("tool", answer("c2", "ok"))] }),
		span({ id: "search", name: "execute_tool search", at: 100, took: 5, attributes: { "gen_ai.tool.name": "search" }, input: [message("assistant", search)], output: [message("tool", answer("c1", "ok"))] }),
	]);

	const steps = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(steps.map((step) => [step.name, offsetWords(step.offset, "en-US")]), [
		["chat planner", "+0"],
		["chat critic", "+10 ms"],
		["fetch", "+40 ms"],
		["search", "+100 ms"],
		// A call no span ran has no time: it stays after the call it followed.
		["never_ran", ""],
	]);
});

test("without the trace's start, steps show no offsets and the work no duration; a failed model step is said in words", () => {
	const spans = [
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("tool_call", call("c1", "search", {}))], error: "rate limited" }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [message("user", text("go")), message("assistant", call("c1", "search", {}))], output: [output("stop", text("Done."))] }),
	];
	const view = thread(buildView({ traceId: TRACE }, result({ spans, summary: { ...summary(), startTimestampMillis: undefined } })));

	const steps = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(steps.map((step) => step.offset), [null, null]);
	const summed = workSummary(view, view.turns[0], steps);
	assert.equal(workWords(summed, "en-US"), "Worked, 1 step failed");
	// The model asked for a tool no span ran and nothing answered: not known, not done.
	assert.deepEqual(summed.tools.map((tool) => tool.state), ["unknown"]);
});

test("a call without an id takes no result outside a tool span", () => {
	// A model call that receives one tool's result and asks for another tool: the two are not a pair.
	const view = draw([
		span({
			id: "a",
			name: "chat",
			at: 0,
			took: 10,
			attributes: llm(1, 1),
			input: [message("user", text("Refund order o1.")), message("tool", { type: "tool_call_response", response: "order found" })],
			output: [output("tool_call", { type: "tool_call", name: "refund_payment", arguments: { order_id: "o1" } })],
		}),
	]);

	const card = byId(view, "a");
	assert.equal((partsOf(card.output)[0] as CallPart).result, null);
	assert.equal((partsOf(card.input)[0] as ResultPart).shownWithCall, false);
});

test("an id used again for another tool's call is a new call, with its own result and span", () => {
	const ask = message("user", text("Find the order and its status."));
	const search = call("0", "search", { q: "order" });
	const lookup = call("0", "lookup_order", { order_id: "o1" });
	const tool = (id: string, at: number, asked: Record<string, unknown>, response: string) =>
		span({ id, name: `execute_tool ${id}`, at, took: 5, attributes: { "gen_ai.tool.name": id }, input: [message("assistant", asked)], output: [message("tool", answer("0", response))] });
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("tool_call", search)] }),
		tool("search", 10, search, "hits"),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [ask, message("assistant", search), message("tool", answer("0", "hits"))], output: [output("tool_call", lookup)] }),
		tool("lookup_order", 30, lookup, "shipped"),
	]);

	const first = partsOf(byId(view, "a").output)[0] as CallPart;
	const second = partsOf(byId(view, "b").output)[0] as CallPart;
	assert.deepEqual([first.result?.content.text, first.ran?.name], ["hits", "execute_tool search"]);
	assert.deepEqual([second.result?.content.text, second.ran?.name], ["shipped", "execute_tool lookup_order"]);
});

test("an id used again for the same tool is a new call too, and folded history keeps each call with its own result", () => {
	const ask = message("user", text("Search twice."));
	const one = call("0", "search", { q: "order" });
	const two = call("0", "search", { q: "refund" });
	const history = [ask, message("assistant", one), message("tool", answer("0", "hits")), message("assistant", two), message("tool", answer("0", "none"))];
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("tool_call", one)] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: history.slice(0, 3), output: [output("tool_call", two)] }),
		span({ id: "c", name: "chat", at: 40, took: 10, attributes: llm(1, 1), input: history, output: [output("stop", text("Done."))] }),
	]);

	assert.equal((partsOf(byId(view, "a").output)[0] as CallPart).result?.content.text, "hits");
	assert.equal((partsOf(byId(view, "b").output)[0] as CallPart).result?.content.text, "none");
	// The last call folds all but the newest result; its folded calls read as the ones they repeat.
	const folded = partsOf(byId(view, "c").repeated).filter((part): part is CallPart => part.kind === "call");
	assert.deepEqual(folded.map((part) => part.result?.content.text), ["hits", "none"]);
	const results = [...partsOf(byId(view, "c").repeated), ...partsOf(byId(view, "c").input)].filter((part): part is ResultPart => part.kind === "result");
	assert.deepEqual(results.map((part) => [part.callName, part.shownWithCall]), [["search", true], ["search", true]]);
});

test("a tool run again with the same arguments, or again under the same call id, is a run of its own each time", () => {
	const ask = message("user", text("Check the order until it ships."));
	const poll = (): Record<string, unknown> => call("0", "lookup_order", { order_id: "o1" });
	const tool = { "gen_ai.tool.name": "lookup_order" };
	const run = (view: Thread): unknown[] => workSteps(view, view.turns[0], "en-US").filter((step) => step.kind === "tool").map((step) => [step.facts, step.failed, step.call?.result?.content.text, step.messages.length]);

	// Two model calls ask for the same lookup under the id the runner uses again: the second span is not a copy of the first.
	const polled = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("tool_call", poll())] }),
		span({ id: "t1", name: "execute_tool lookup_order", at: 20, took: 30, attributes: tool, input: [message("assistant", poll())], output: [message("tool", answer("0", "pending"))] }),
		span({ id: "b", name: "chat", at: 60, took: 10, attributes: llm(1, 1), input: [ask, message("assistant", poll()), message("tool", answer("0", "pending"))], output: [output("tool_call", poll())] }),
		span({ id: "t2", name: "execute_tool lookup_order", at: 80, took: 3000, attributes: tool, error: "timeout", input: [message("assistant", poll())], output: [message("tool", answer("0", "no answer"))] }),
	]);
	assert.deepEqual(run(polled), [
		[["30 ms"], false, "pending", 0],
		[["3 s"], true, "no answer", 0],
	]);
	assert.deepEqual(workSummary(polled, polled.turns[0], workSteps(polled, polled.turns[0], "en-US")).tools.map((each) => each.state), ["done", "failed"]);

	// One call, tried three times under its id, then the conversation sent again: each try keeps its own time, error, and result.
	const sent = [ask, message("assistant", poll()), message("tool", answer("0", "shipped"))];
	const retried = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("tool_call", poll())] }),
		span({ id: "t1", name: "execute_tool lookup_order", at: 20, took: 3000, attributes: tool, error: "timeout", input: [message("assistant", poll())] }),
		span({ id: "t2", name: "execute_tool lookup_order", at: 3100, took: 3000, attributes: tool, error: "timeout", input: [message("assistant", poll())], output: [message("tool", answer("0", "no answer"))] }),
		span({ id: "t3", name: "execute_tool lookup_order", at: 6200, took: 50, attributes: tool, input: [message("assistant", poll())], output: [message("tool", answer("0", "shipped"))] }),
		span({ id: "b", name: "chat", at: 6300, took: 10, attributes: llm(1, 1), input: sent, output: [output("stop", text("It shipped."))] }),
	]);
	assert.deepEqual(run(retried), [
		[["3 s"], true, undefined, 0],
		[["3 s"], true, "no answer", 0],
		[["50 ms"], false, "shipped", 0],
	]);
	// The answer's input sends the call again with the result of the last try, and reads as that try.
	const again = [...partsOf(byId(retried, "b").repeated), ...partsOf(byId(retried, "b").input)];
	assert.deepEqual(again.flatMap<unknown>((part) => (part.kind === "call" ? [part.result?.content.text] : part.kind === "result" ? [part.shownWithCall] : [])), ["shipped", true]);
});

test("a model that sends empty text beside a tool call has no empty bubble on its step", () => {
	const ask = message("user", text("Look it up."));
	const view = draw([span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("tool_call", text(""), call("c1", "search", { q: "x" }))] })]);
	assert.deepEqual(workSteps(view, view.turns[0], "en-US").map((step) => [step.kind, step.parts.map((part) => part.kind)]), [["model", []], ["tool", []]]);
	// With nothing else in the output, the step still says the model sent no content.
	const blank = draw([span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [ask], output: [output("stop", text(""))] })]);
	assert.deepEqual(workSteps(blank, blank.turns[0], "en-US").map((step) => step.parts.map((part) => part.kind)), [["empty"]]);
});

test("a user message sent again with a changed system message does not start a turn of its own", () => {
	// Some agents put the time in the system message, so a call's input does not repeat the one before from its first message.
	const ask = message("user", text("Where is my order?"));
	const lookup = call("c1", "lookup_order", { order_id: "o1" });
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:00.")), ask], output: [output("tool_call", lookup)] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:01.")), ask, message("assistant", lookup), message("tool", answer("c1", "shipped"))], output: [output("stop", text("It has shipped."))] }),
	]);

	assert.equal(view.turns.length, 1);
	assert.deepEqual(words(view.turns[0].prompt), ["System: It is 10:00.", "User: Where is my order?"]);
	assert.equal(view.turns[0].answer?.id, "b");
	// The second call's input is all drawn, as it was sent: nothing is hidden for resembling an earlier message.
	assert.deepEqual(words(byId(view, "b").input), ["System: It is 10:01.", "User: Where is my order?", "Assistant: call", "Tool: result"]);
	// The call sent again shows the result, beside the mark that says the result is with its call.
	const [sentAgain, itsResult] = partsOf(byId(view, "b").input).slice(-2) as [CallPart, ResultPart];
	assert.equal(sentAgain.result?.content.text, "shipped");
	assert.equal(itsResult.shownWithCall, true);
});

test("the same words asked again after an answer start a new turn", () => {
	const again = message("user", text("Continue"));
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [again], output: [output("stop", text("Part one."))] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [again, message("assistant", text("Part one.")), again], output: [output("stop", text("Part two."))] }),
	]);

	assert.deepEqual(view.turns.map((turn) => [words(turn.prompt), turn.answer?.id, turn.work.length]), [
		[["User: Continue"], "a", 0],
		[["User: Continue"], "b", 0],
	]);

	// The same when a changed system message keeps the second input from folding.
	const unfolded = draw([
		span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:00.")), again], output: [output("stop", text("Part one."))] }),
		span({ id: "b", name: "chat", at: 20, took: 10, attributes: llm(1, 1), input: [message("system", text("It is 10:01.")), again, message("assistant", text("Part one.")), again], output: [output("stop", text("Part two."))] }),
	]);
	assert.deepEqual(unfolded.turns.map((turn) => turn.answer?.id), ["a", "b"]);
});

test("a card shows its model, duration, tokens, and cost, and the totals are SigNoz's for the whole trace", () => {
	const view = draw(conversation(), { pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, view: "thread", cursor: "c" } } } });

	assert.deepEqual(cardFacts(byId(view, "llm1"), "en-US"), ["gpt-4o", "1.9 s", "812 in / 41 out tokens", "$0.00243"]);
	assert.deepEqual(cardFacts(byId(view, "tool2"), "en-US"), ["refund_payment", "3 s"]);
	assert.deepEqual(totalsRows(view.totals, "en-US"), [
		["LLM calls", "4"],
		["Tool calls", "2"],
		["Models (spans shown)", "gpt-4o"],
		// Input counts the cache read once: OpenAI counts it inside the input.
		["Tokens", "4,310 in / 380 out"],
		// The cache has an entry of its own, with the zero SigNoz counted.
		["Cache tokens", "1,024 read / 0 write"],
		["Cost", "$0.01853"],
		["Duration", "9.38 s"],
		["Errors", "1 span in the trace, 1 shown here"],
	]);

	// Without SigNoz's ai totals, the counts are added up from the spans shown, and say so.
	const own = thread(buildView({ traceId: TRACE }, result({ spans: conversation(), summary: summary({ ai: undefined }) })));
	const rows = Object.fromEntries(totalsRows(own.totals, "en-US"));
	assert.equal(rows["LLM calls (spans shown)"], "4");
	assert.equal(rows["Tool calls (spans shown)"], "2");
	assert.equal(rows["Tokens (spans shown)"], "4,310 in / 380 out");
	// No span carries a cache count, so the totals claim none.
	assert.equal(rows["Cache tokens (spans shown)"], undefined);
	assert.equal(rows["Cost (spans shown)"], "$0.00243");
	assert.equal(rows.Models, "gpt-4o");
});

test("long text shows its start first, JSON text reads as a value, and a cut value says so", () => {
	const answerText = (draw(conversation()).turns[1].answer?.output[0].parts[0] as Extract<Part, { kind: "text" }>).content;
	assert.equal(answerText.text, LONG_ANSWER);
	assert.equal(answerText.preview, `${LONG_ANSWER.slice(0, MAX_TEXT_LENGTH)}…`);

	const json = textOf(`{"rows":[1,2,3,4,5,6,7,8,9,10,11,12]}`);
	assert.equal(json.json, true);
	assert.ok(json.text.startsWith(`{\n  "rows": [\n    1,`), json.text);
	assert.ok(json.preview?.endsWith("\n…"), "a long value shows its first lines");

	const cut = textOf(`${"x".repeat(477)}… [cut: 1050 characters]`);
	assert.equal(cut.cutFrom, 1050);
	assert.equal(textOf(`{"rows":[{"sku":"a"}… [cut: 6000 characters]`).json, false, "a cut JSON value is text");
	assert.equal(textOf("plain").cutFrom, null);
});

test("markup, files, and addresses in messages stay words: nothing is a link or an image", () => {
	const view = draw([
		span({
			id: "a",
			name: "chat",
			at: 0,
			took: 10,
			attributes: llm(1, 1),
			input: [
				message("user", text(`<img src=x onerror="fetch('https://example.invalid')">![chart](https://example.invalid/chart.png)`), { type: "uri", modality: "image", uri: "https://example.invalid/cat.png", mime_type: "image/png" }, { type: "blob", modality: "image", content: "iVBORw0KGgo=", mime_type: "image/png" }, { type: "file", modality: "document", file_id: "file-42" }),
			],
			output: [output("stop", { type: "web_search_call", status: "completed" })],
		}),
	]);

	const prompt = partsOf(view.turns[0].prompt);
	assert.equal(prompt[0].kind, "text");
	assert.equal((prompt[0] as Extract<Part, { kind: "text" }>).content.text, `<img src=x onerror="fetch('https://example.invalid')">![chart](https://example.invalid/chart.png)`);
	assert.deepEqual(
		prompt.slice(1).map((part) => (part.kind === "media" ? part.words : part.kind)),
		["Image (image/png) at https://example.invalid/cat.png, not loaded.", "Image (image/png): 12 characters of inline base64 data, not shown.", "Document: file file-42 uploaded to the provider, not shown."],
	);
	// A blob cut to fit says the length SigNoz recorded, written for the host's locale as the view's other numbers are.
	for (const [locale, length] of [
		["en-US", "60,000"],
		["de-DE", "60.000"],
	]) {
		const cut = thread(buildView({ traceId: TRACE }, result({ spans: [span({ id: "a", name: "chat", at: 0, took: 10, attributes: llm(1, 1), input: [message("user", { type: "blob", modality: "image", content: "iVBORw0KGgo… [cut: 60000 characters]" })], output: [] })] }), locale));
		assert.deepEqual(
			partsOf(cut.turns[0].prompt).map((part) => (part.kind === "media" ? part.words : part.kind)),
			[`Image: ${length} characters of inline base64 data, not shown.`],
			locale,
		);
	}
	const other = byId(view, "a").output[0].parts[0];
	assert.equal(other.kind, "other");
	assert.equal((other as Extract<Part, { kind: "other" }>).type, "web_search_call");
});

test("a span with no messages, warnings from SigNoz, and messages left out to fit each say so", () => {
	const view = draw(
		[
			span({ id: "agent", name: "invoke_agent", at: 0, took: 10, attributes: { "gen_ai.agent.name": "support-agent" } }),
			span({ id: "b", name: "chat", at: 5, took: 5, attributes: llm(1, 1), input: [message("user", text("latest"))], output: [output("stop", text("ok"))], warnings: ["gen_ai.output.messages: unknown part type \"audio_delta\""] }),
		],
		{ omittedMessages: { spanId: "b", formattedInput: 412 } },
	);

	assert.deepEqual(cardNotes(byId(view, "agent"), "en-US"), ["This span has no input or output messages recorded."]);
	// A span that left out every message it had recorded some.
	const emptied = draw([span({ id: "c", name: "chat", at: 0, took: 5, attributes: llm(1, 1) })], { omittedMessages: { spanId: "c", formattedInput: 3 } });
	assert.deepEqual(cardNotes(byId(emptied, "c"), "en-US"), ["To fit, this span leaves out its 3 earliest input messages. To see them, ask the assistant to read span c in full."]);
	assert.deepEqual(cardNotes(byId(view, "b"), "en-US"), [
		"To fit, this span leaves out its 412 earliest input messages. To see them, ask the assistant to read span b in full.",
		`SigNoz could not read all of this span's messages: gen_ai.output.messages: unknown part type "audio_delta"`,
	]);
});

test("a result captured from SigNoz reads as one turn, its tool call drawn with its result and the replay folded", () => {
	// fixtures/captured.json: a signoz_render_thread result from the pinned SigNoz for test_render_thread.py's
	// seeded conversation, with the service and the SigNoz address replaced by synthetic ones.
	const captured = JSON.parse(readFileSync(new URL("./fixtures/captured.json", import.meta.url), "utf8")) as Record<string, unknown>;
	const view = thread(buildView({ traceId: "0b84fef47beb49a6a6a5bda4f72ffa26" }, captured));

	assert.equal(view.turns.length, 1);
	const [turn] = view.turns;
	assert.deepEqual(words(turn.prompt), ["System: You are a support agent. Use the tools to look up orders.", "User: Where is order ord_7719?"]);
	assert.deepEqual(
		turn.work.map((card) => card.kind),
		["agent", "llm"],
	);
	assert.equal(turn.answer?.name, "chat gpt-4o-mini");
	assert.equal(turn.answer?.repeated.length, 3);
	assert.deepEqual(words(turn.answer?.output ?? []), ["Assistant: Order ord_7719 has shipped."]);
	const lookup = partsOf(turn.work[1].output)[0] as CallPart;
	assert.equal(lookup.name, "lookup_order");
	assert.equal(lookup.ran?.name, "execute_tool lookup_order");
	assert.equal(lookup.result?.content.text, `{\n  "order_id": "ord_7719",\n  "status": "shipped"\n}`);
	assert.equal((partsOf(turn.answer?.input ?? [])[0] as ResultPart).shownWithCall, true);
	// SigNoz recorded no cost for these spans, so no cost is shown.
	assert.deepEqual(totalsRows(view.totals, "en-US"), [
		["LLM calls", "2"],
		["Tool calls", "1"],
		["Models", "gpt-4o-mini"],
		["Tokens", "700 in / 50 out"],
		["Cache tokens", "0 read / 0 write"],
		["Duration", "900 ms"],
	]);
});

test("a failed call, a trace without AI spans, a result of another shape, and unread entries each say what happened", () => {
	assert.deepEqual(buildView({ traceId: TRACE }, { isError: true, content: [{ type: "text", text: "SigNoz said no" }] }), { kind: "error", title: `Thread of trace ${TRACE}`, message: "SigNoz said no" });
	assert.deepEqual(buildView({ traceId: TRACE }, result({ spans: [] })), { kind: "empty", title: `Thread of trace ${TRACE}`, message: NO_AI_SPANS });
	assert.equal(buildView({ traceId: TRACE }, { content: [{ type: "text", text: "not json" }] }).kind, "unsupported");
	assert.equal(buildView({ traceId: TRACE }, result({ spans: [{ name: "no id" }] })).kind, "unsupported");
	assert.equal(pendingTitle({ traceId: `00-${TRACE}-00f067aa0ba902b7-01` }), `Thread of trace ${TRACE}`);

	const view = draw([...conversation(), { name: "no id" }, span({ id: "odd", name: "chat", at: 9000, took: 1, attributes: llm(1, 1), input: [{ parts: [] }, message("user", "not a part" as unknown as Record<string, unknown>)] })]);
	assert.ok(view.notes.includes("1 span of the result is not in a shape this view can read, so it is left out."), view.notes.join("\n"));
	assert.ok(view.notes.includes("2 messages are not in a shape this view can read, in whole or in part, so what cannot be read is left out."), view.notes.join("\n"));
	assert.deepEqual(cardNotes(byId(view, "odd"), "en-US"), ["2 messages of this span are not in a shape this view can read, in whole or in part."]);
});

test("the chat is with the agent: its name and initials, else the service's", () => {
	const view = draw(conversation());
	assert.deepEqual(persona(view, "Thread"), { name: "support-agent", initials: "SA" });
	assert.deepEqual(persona(draw(midway()), "Thread"), { name: "support-agent", initials: "SA" }, "no agent span: the service names it");
	assert.equal(initials("ResearchAgent"), "RA");
	assert.equal(initials("planner"), "PL");
	assert.equal(initials("  "), "AI");
});

test("each turn is dated by its first span, the tool spans drawn on its calls included", () => {
	const view = draw(conversation());
	assert.equal(turnClock(view, view.turns[0]), T0 / 1000);
	assert.equal(turnClock(view, view.turns[1]), (T0 + 7900) / 1000);
	const unknown = thread(buildView({ traceId: TRACE }, result({ spans: conversation(), summary: summary({ startTimestampMillis: undefined }) })));
	assert.equal(turnClock(unknown, unknown.turns[0]), null, "no clock without the trace's start");
});

test("who speaks and where: the user on the right, the agent on the left, a system message in a pill", () => {
	const [system, user] = draw(conversation()).turns[0].prompt;
	assert.deepEqual(speaker(system), { side: "system", who: "System", name: "" });
	assert.equal(pillLabel(system), "System prompt");
	assert.deepEqual(speaker(user), { side: "user", who: "User", name: "" });
	const named = draw([span({ id: "a", name: "chat", at: 0, took: 1, attributes: llm(1, 1), input: [{ role: "user", name: "dana", parts: [text("hi")] }], output: [output("stop", text("hello"))] })]);
	assert.deepEqual(speaker(named.turns[0].prompt[0]), { side: "user", who: "User", name: "dana" });
	assert.deepEqual(speaker(named.turns[0].answer!.output[0]), { side: "agent", who: "Assistant", name: "" });
	// A role or a finish reason is the trace's text: one named like a member of every object is shown as sent.
	const odd = draw([span({ id: "a", name: "chat", at: 0, took: 1, attributes: llm(1, 1), input: [message("toString", text("a")), message("__proto__", text("b"))], output: [output("constructor", text("c"))] })]);
	const sent = [...odd.cards[0].input, ...odd.cards[0].output];
	assert.deepEqual(sent.map((each) => [each.label, each.tone]), [["toString", "info"], ["__proto__", "info"], ["Assistant", "info"]]);
});

test("the work is a timeline: model calls and the tools they called, at their offsets, with the failure in words", () => {
	const view = draw(conversation());
	const steps = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(
		steps.map((step) => [step.kind, offsetWords(step.offset, "en-US"), step.name, step.failed]),
		[
			["agent", "+0", "invoke_agent support-agent", false],
			["model", "+5 ms", "chat gpt-4o", false],
			["tool", "+1.91 s", "lookup_order", false],
			["model", "+2.04 s", "chat gpt-4o", false],
			["tool", "+3.65 s", "refund_payment", true],
		],
	);
	assert.equal(steps[4].error, "card network timeout");
	assert.equal(steps[4].call?.result?.content.text, "error: card network timeout");
	assert.deepEqual(steps[1].facts, ["gpt-4o", "1.9 s", "812 in / 41 out tokens", "$0.00243"]);
	// The agent span's row does not say it records no messages: agent spans rarely do.
	assert.deepEqual(steps[0].notes, []);
	// What a model call sent again stays on its row, behind a disclosure.
	assert.equal(steps[3].context?.words, "3 earlier messages sent again, 1 new message");

	const summed = workSummary(view, view.turns[0], steps);
	assert.equal(workWords(summed, "en-US"), "Worked for 6.66 s");
	assert.deepEqual(
		summed.tools.map((tool) => [tool.name, tool.mark, tool.words]),
		[
			["lookup_order", "✓", "done"],
			["refund_payment", "✕", "failed"],
		],
	);
	assert.equal(summed.open, true, "a failed step opens the work");
});

test("work that went well starts closed, and a turn with no reply opens it", () => {
	const calm = draw(conversation().filter((each) => each.span_id !== "tool2").map((each) => ({ ...each, has_error: false, status_code_string: "Ok" })));
	assert.equal(workSummary(calm, calm.turns[0], workSteps(calm, calm.turns[0])).open, false);
	const open = draw(unanswered());
	assert.equal(open.turns[0].answer, null);
	assert.equal(workSummary(open, open.turns[0], workSteps(open, open.turns[0])).open, true);
});

test("under a reply: its receipt, an early stop when it did not end as usual, and the context it was sent", () => {
	const view = draw(conversation());
	const reply = view.turns[0].answer!;
	assert.deepEqual(replyReceipt(reply, "en-US"), ["gpt-4o", "answered in 1.2 s", "1,180 in / 61 out tokens"]);
	assert.equal(finishWarning(reply.output[0]), null, "an ordinary stop says nothing");
	assert.equal(contextOf(reply, "en-US")?.words, "5 earlier messages sent again, 1 new message");
	const cut = draw([span({ id: "a", name: "chat", at: 0, took: 1, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("length", text("It was a long"))] })]);
	assert.equal(finishWarning(cut.turns[0].answer!.output[0]), "The reply stopped early: it reached its output limit (finish reason length).");
	assert.equal(contextOf(cut.turns[0].answer!), null, "a reply sent only its prompt has no context to show");
	// A finish reason this view does not know is shown as sent, on the receipt.
	const odd = draw([span({ id: "a", name: "chat", at: 0, took: 1, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("max_tokens", text("It was a long"))] })]);
	assert.equal(replyReceipt(odd.turns[0].answer!, "en-US").at(-1), "finish reason max_tokens");
});

test("a model step that was cut short says so on its row", () => {
	const view = draw([
		span({ id: "a", name: "chat", at: 0, took: 1, attributes: llm(1, 1), input: [message("user", text("go"))], output: [output("length", text("Let me"))] }),
		span({ id: "b", name: "chat", at: 5, took: 1, attributes: llm(1, 1), input: [message("user", text("go")), message("assistant", text("Let me"))], output: [output("stop", text("Done."))] }),
	]);

	const [step] = workSteps(view, view.turns[0], "en-US");
	assert.deepEqual(step.notes, ["The reply stopped early: it reached its output limit (finish reason length)."]);
});

test("a thread whose spans record no messages says it once and shows what the agent did", () => {
	const view = draw(silent());
	assert.equal(silentThread(view), true);
	assert.equal(silentThread(draw(conversation())), false);
	assert.equal(view.turns.length, 1);
	assert.equal(view.turns[0].prompt.length, 0);
	assert.equal(view.turns[0].answer, null);
	const steps = workSteps(view, view.turns[0], "en-US");
	assert.equal(steps.length, 7);
	assert.ok(steps.every((step) => !step.notes.includes(NO_MESSAGES_NOTE)), "no row repeats the note");
	assert.ok(cardNotes(view.cards[1]).includes(NO_MESSAGES_NOTE), "the card still carries it");
	const summed = workSummary(view, view.turns[0], steps);
	assert.deepEqual(summed.tools.map((tool) => tool.mark), ["✓", "✕"], "a tool span that ended without an error ran");
	assert.equal(summed.open, true);
});

const MORE = { pagination: { hasMore: true, nextCall: { tool: "signoz_get_trace_details", arguments: { traceId: TRACE, view: "thread", cursor: "c" } } } };
const SHORTENED = "3 long values are shortened to fit. Text that is cut says so where it ends. To see a value in full, ask the assistant to read that span.";

test("a partial conversation says so above the chat, counting only the spans shown, and again where it ends", () => {
	const more = draw(conversation(), MORE);
	assert.deepEqual(partialBanner(more, false, "en-US"), {
		heading: "Partial conversation",
		lines: ["Showing the first 7 spans. Later messages, including the final reply, may be missing.", "To read the rest, ask the assistant to read the remaining spans of this thread."],
	});
	// With the button to open the thread in SigNoz, the banner points at it.
	assert.equal(partialBanner(more, true, "en-US")?.lines[1], "To read the rest, ask the assistant to read the remaining spans of this thread, or open the thread in SigNoz with the button above.");
	assert.equal(endNote(more), "The conversation continues past this point. Later messages are not shown.");
	assert.deepEqual(more.notes, [], "no other note repeats that more follows");
	assert.equal(partialBanner(draw(conversation().slice(0, 1), MORE), false, "en-US")?.lines[0], "Showing only the first span. Later messages, including the final reply, may be missing.");

	const whole = draw(conversation());
	assert.equal(partialBanner(whole, true, "en-US"), null);
	assert.equal(endNote(whole), null);
});

test("a partial result with spans this view cannot read counts every span sent, and one that draws no conversation still says more follows", () => {
	// The span left out is the first: the banner and the note agree that one of the two spans sent is shown.
	const skipped = thread(buildView({ traceId: TRACE }, result({ spans: [{ name: "no id" }, ...conversation().slice(0, 1)], ...MORE }), "en-US"));
	assert.equal(partialBanner(skipped, false, "en-US")?.lines[0], "Showing 1 of the first 2 spans. Later messages, including the final reply, may be missing.");
	assert.deepEqual(skipped.notes, ["1 span of the result is not in a shape this view can read, so it is left out."]);

	const follows = "More spans follow these: ask the assistant to read the rest of this thread.";
	assert.deepEqual(buildView({ traceId: TRACE }, result({ spans: [{ name: "no id" }], ...MORE }), "en-US"), { kind: "unsupported", title: `Thread of trace ${TRACE}`, message: `SigNoz returned 1 span that is not in a shape this view can read. ${follows}` });
	assert.deepEqual(buildView({ traceId: TRACE }, result({ spans: [], ...MORE }), "en-US"), { kind: "empty", title: `Thread of trace ${TRACE}`, message: `This result holds no spans from AI-related actions. ${follows}` });
});

test("values shortened to fit are a note of their own: with every span there is no banner, with more to come there are both", () => {
	const cut = draw(conversation(), { truncatedFieldCount: 3 });
	assert.equal(partialBanner(cut, true, "en-US"), null);
	assert.deepEqual(cut.notes, [SHORTENED]);

	const both = draw(conversation(), { ...MORE, truncatedFieldCount: 3 });
	assert.equal(partialBanner(both, false, "en-US")?.heading, "Partial conversation");
	assert.deepEqual(both.notes, [SHORTENED]);
});

test("when more follows, a call whose result is not in the spans shown does not say it has none", () => {
	// The first model call asks for a tool; its span and the reply are past the end of the result.
	const view = draw(conversation().slice(0, 2), MORE);
	const [turn] = view.turns;
	assert.equal(turn.answer, null);
	const summed = workSummary(view, turn, workSteps(view, turn, "en-US"));
	assert.deepEqual(
		summed.tools.map((tool) => [tool.name, tool.mark, tool.words]),
		[["lookup_order", "…", "no result in the spans shown"]],
	);
});

test("the link to SigNoz is the server's, unchanged, only when it is an absolute http or https URL", () => {
	const url = `https://signoz.example.com/trace/${TRACE}?tab=thread`;
	assert.equal(draw(conversation(), { webUrl: url }).webUrl, url);
	assert.equal(draw(conversation()).webUrl, null, "a server with no SigNoz address sends none");
	assert.equal(linkTarget("http://localhost:8080/trace/a?tab=thread"), "http://localhost:8080/trace/a?tab=thread");
	// An address a URL parser would rewrite (scheme and host case, the default port) stays as the server wrote it.
	assert.equal(linkTarget("HTTPS://Monitor.example:443/signoz/trace/abc?tab=thread"), "HTTPS://Monitor.example:443/signoz/trace/abc?tab=thread");
	for (const value of ["javascript:alert(1)", "data:text/html,hi", `/trace/${TRACE}?tab=thread`, "signoz.example.com/trace/a", "", 42, null]) {
		assert.equal(linkTarget(value), null, String(value));
	}
});
