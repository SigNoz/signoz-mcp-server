// Shows a built view in headless Chrome the way an MCP Apps host does, and
// reports what a reader would see and anything the page did that it must not.
//
// The page is the HTML the server embeds (internal/mcpapps/assets), loaded
// into a sandboxed iframe by host.ts through the ext-apps AppBridge. The host
// page itself is served from memory, so nothing listens on a port, and every
// other request any frame makes is refused and reported: a view loads nothing.

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { build } from "esbuild";
import { chromium } from "playwright-core";
import type { Browser, BrowserContext, Frame as PageFrame, Page } from "playwright-core";

import { FAULT_TEXT } from "../src/shared/fallbacks.ts";
import { chromeExecutable } from "./chrome.ts";
import type { Answer, HostOptions } from "./host.ts";

const here = dirname(fileURLToPath(import.meta.url));

/** The built pages. MCP_APPS_PAGES names another directory of them, such as an earlier build to compare with. */
const PAGES = process.env.MCP_APPS_PAGES ? resolve(process.env.MCP_APPS_PAGES) : resolve(here, "../../internal/mcpapps/assets");

/** The test host's address. It resolves nowhere: the harness answers it from memory. */
const HOST = "http://mcp-apps-host.invalid/";

let running: Promise<Browser> | undefined;

/**
 * The browser a test file's cases share, launched by the first case that
 * draws. A file whose cases a name filter skips launches none, so nothing is
 * left running for an after hook that does not run.
 */
function browser(): Promise<Browser> {
	running ??= chromium.launch({ executablePath: chromeExecutable(), headless: true });
	return running;
}

/** Closes the shared browser, if a case launched it. */
export async function closeBrowser(): Promise<void> {
	await (await running)?.close();
	running = undefined;
}

let hostPage: Promise<string> | undefined;

/** The host page: host.ts bundled with the AppBridge, inline. Built once per run, and never into a view. */
function hostHtml(): Promise<string> {
	hostPage ??= build({ entryPoints: [resolve(here, "host.ts")], bundle: true, format: "iife", target: "es2022", write: false, logLevel: "warning" }).then(
		(output) => `<!doctype html><html><head><meta charset="utf-8"><title>host</title></head><body style="margin:0"><script>${output.outputFiles[0].text.replaceAll("</script", "<\\/script")}</script></body></html>`,
	);
	return hostPage;
}

export type View = "chart" | "trace" | "thread";
export type Theme = "light" | "dark";

export interface Frame {
	width: number;
	theme: Theme;
}

/** The two frames each case is drawn in: wide in the light theme, and the narrowest host column in the dark one. */
export const FRAMES: Frame[] = [
	{ width: 700, theme: "light" },
	{ width: 360, theme: "dark" },
];

/** Runs a case in every frame at the same time, each in its own browser context. label names the frame for a failure. */
export async function inEachFrame(run: (frame: Frame, label: string) => Promise<void>): Promise<void> {
	await Promise.all(FRAMES.map((frame) => run(frame, `${frame.width} px ${frame.theme}`)));
}

export interface Show {
	view: View;
	width: number;
	theme: Theme;
	/** Script run in the view's frame before the page's own, to give it a browser that fails in some way. */
	breakFrame?: string;
	/** Installs a fake clock in every frame, which the test moves with page.clock. */
	clock?: boolean;
	/** The capabilities the host declares and how it answers a request to open a link (host.ts). */
	host?: HostOptions;
}

export interface Shown {
	page: Page;
	/** The view's frame. */
	frame: PageFrame;
	input(args: Record<string, unknown>): Promise<void>;
	result(result: Record<string, unknown>): Promise<void>;
	cancel(reason?: string): Promise<void>;
	/** Sends a host context change, such as a new theme. */
	change(context: Record<string, unknown>): Promise<void>;
	/** Uncaught errors, console errors, requests, WebSockets, and asks of the host the view made. A test expects none unless it caused them. */
	problems(): Promise<string[]>;
	/** The URLs the view asked the host to open, in a case whose host lets it. */
	opened(): Promise<string[]>;
	/** Ends the ask a holding host received at this place in opened(), and resolves once the view has handled the answer. */
	answer(at: number, answer: Answer): Promise<void>;
	close(): Promise<void>;
}

/** A local page draws in well under a second; a wait this long means the condition never comes. */
const WAIT_MS = 10_000;

/** Settles as `work` does, or fails saying what never finished after WAIT_MS. */
async function within<T>(work: Promise<T>, what: string): Promise<T> {
	let timer: ReturnType<typeof setTimeout> | undefined;
	const late = new Promise<never>((_, reject) => {
		timer = setTimeout(() => reject(new Error(`${what} did not finish within ${WAIT_MS / 1000} s`)), WAIT_MS);
	});
	// Closing the context rejects an abandoned page call; that is not a second failure.
	work.catch(() => undefined);
	try {
		return await Promise.race([work, late]);
	} finally {
		clearTimeout(timer);
	}
}

/** Loads a view into a fresh browser context, through the handshake, before any tool input or result. */
export async function show(spec: Show): Promise<Shown> {
	const [html, host] = await Promise.all([Promise.resolve(readFileSync(resolve(PAGES, `${spec.view}.html`), "utf8")), hostHtml()]);
	// Fixed size and density, and no animation, so every run draws the same pixels.
	const context = await (await browser()).newContext({ viewport: { width: spec.width + 40, height: 900 }, deviceScaleFactor: 1, colorScheme: spec.theme, reducedMotion: "reduce" });
	try {
		context.setDefaultTimeout(WAIT_MS);
		const problems: string[] = [];
		await context.route("**/*", (route) => {
			const request = route.request();
			if (request.url() === HOST && request.frame().parentFrame() === null) {
				return route.fulfill({ contentType: "text/html; charset=utf-8", body: host });
			}
			problems.push(`request: ${request.method()} ${request.url()}`);
			return route.abort("blockedbyclient");
		});
		// HTTP routing does not see WebSockets. A routed one never reaches a server; it is closed as soon as it opens.
		await context.routeWebSocket(/.*/, (socket) => {
			problems.push(`websocket: ${socket.url()}`);
			return socket.close({ code: 1008, reason: "a view connects to nothing" });
		});
		// The clock first: a timer the break script sets is then on it too.
		if (spec.clock) {
			await context.clock.install();
		}
		if (spec.breakFrame) {
			// Only in the view's frame: the host page is the test's own.
			await context.addInitScript({ content: `if (window.parent !== window) {\n${spec.breakFrame}\n}` });
		}
		const page = await context.newPage();
		page.on("pageerror", (error) => problems.push(`uncaught: ${error.message}`));
		page.on("console", (message) => {
			if (message.type() === "error") {
				problems.push(`console.error: ${message.text()}`);
			}
		});
		// A socket the routing above missed, should one ever get past it.
		page.on("websocket", (socket) => problems.push(`websocket opened: ${socket.url()}`));
		await page.goto(HOST);
		// The host's load() waits for the view's side of the handshake, which a broken page never sends.
		await within(
			page.evaluate((load) => window.host.load(load), {
				html,
				width: spec.width,
				context: { theme: spec.theme, displayMode: "inline" as const, availableDisplayModes: ["inline" as const], locale: "en-US", timeZone: "UTC", containerDimensions: { width: spec.width, maxHeight: 6000 } },
				host: spec.host,
			}),
			`the ${spec.view} view's MCP Apps handshake`,
		);
		const frame = await (await page.waitForSelector("iframe")).contentFrame();
		if (!frame) {
			throw new Error("the view's frame did not load");
		}
		return shownOf(context, page, frame, problems);
	} catch (error) {
		await context.close();
		throw error;
	}
}

function shownOf(context: BrowserContext, page: Page, frame: PageFrame, problems: string[]): Shown {
	return {
		page,
		frame,
		input: (args) => page.evaluate((sent) => window.host.input(sent), args),
		result: (result) => page.evaluate((sent) => window.host.result(sent), result),
		cancel: (reason) => page.evaluate((sent) => window.host.cancel(sent), reason),
		change: (next) => page.evaluate((sent) => window.host.change(sent), next),
		async problems() {
			const asked = await page.evaluate(() => window.host.asked());
			return [...problems, ...asked.map((method) => `asked the host: ${method}`)];
		},
		opened: () => page.evaluate(() => window.host.opened()),
		answer: (at, answer) => page.evaluate(([place, how]) => window.host.answer(place, how), [at, answer] as const),
		close: () => context.close(),
	};
}

/** A break script for a host message handler: applying a theme fails once the test sets window.failTheme, after the page has drawn. */
export const THEME_FAILS = `
const real = Element.prototype.setAttribute;
Element.prototype.setAttribute = function (name, value) {
	if (name === "data-theme" && window.failTheme) {
		throw new Error("the theme could not be applied, as the test asked");
	}
	return real.call(this, name, value);
};`;

/** Shows a view, sends it a call's arguments and result, and returns it. */
export async function draw(spec: Show, call: { input: Record<string, unknown>; result: Record<string, unknown> }): Promise<Shown> {
	const shown = await show(spec);
	await shown.input(call.input);
	await shown.result(call.result);
	return shown;
}

/**
 * What every case ends on: the page fits its frame without scrolling sideways,
 * made no request or WebSocket, asked the host for nothing, hit no error, and
 * did not fall back to its last-resort message. A case that causes any of these
 * on purpose names them (errors) and says whether it expects that message (fault).
 */
export async function settle(shown: Shown, label: string, caused: { errors?: RegExp; fault?: boolean } = {}): Promise<void> {
	assert.equal(await scrollsSideways(shown.frame), false, `${label}: the page scrolls sideways`);
	const problems = (await shown.problems()).filter((problem) => !caused.errors?.test(problem));
	assert.deepEqual(problems, [], `${label}: the page made requests, asked the host for something, or hit an error`);
	const faulted = await shown.frame.evaluate((text) => document.body.innerText.includes(text), FAULT_TEXT);
	assert.equal(faulted, caused.fault === true, `${label}: ${faulted ? "the page fell back to" : "the page did not show"} its last-resort message`);
	await shown.close();
}

/**
 * Moves the mouse over an element of the view, to a point of the page, and returns once the view sees it there.
 * For a moment after the host resizes the view's frame, Chrome can still send the mouse to the host page, and a
 * press or drag sent then never reaches the view.
 */
export async function pointAt(shown: Shown, selector: string, x: number, y: number): Promise<void> {
	const end = Date.now() + WAIT_MS;
	do {
		await shown.page.mouse.move(x, y);
		if (await shown.frame.evaluate((target) => document.querySelector(target)?.matches(":hover") === true, selector)) {
			return;
		}
	} while (Date.now() < end);
	throw new Error(`the mouse did not reach ${selector} within ${WAIT_MS / 1000} s`);
}

/** Whether the view's document is wider than its frame, which a reader would scroll sideways. */
export function scrollsSideways(frame: PageFrame): Promise<boolean> {
	return frame.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
}

/** What a chart's plot area holds: how many pixels are painted, and how many are near each of the given CSS colors. */
export interface PlotInk {
	/** Device pixels of the plot area. */
	area: number;
	/** Pixels painted at least half opaque: series and marks, not the faint grid. */
	painted: number;
	/** Per color asked for, opaque pixels within a small distance of it as this page resolves it. */
	near: number[];
}

/** A CSS color, or one mixed with the page's surface at a share of it, as an opaque stacked band is painted. */
export type InkColor = string | { color: string; share: number };

/** Reads the nth chart's canvas inside its plot area, or null when it has no canvas. */
export function plotInk(frame: PageFrame, index: number, colors: InkColor[] = []): Promise<PlotInk | null> {
	return frame.evaluate(
		({ index, colors }) => {
			const host = document.querySelectorAll(".plot")[index];
			const canvas = host?.querySelector("canvas");
			const over = host?.querySelector(".u-over");
			const context = canvas?.getContext("2d");
			if (!canvas || !over || !context || canvas.width === 0) {
				return null;
			}
			const box = canvas.getBoundingClientRect();
			const plot = over.getBoundingClientRect();
			const ratio = canvas.width / box.width;
			const left = Math.round((plot.left - box.left) * ratio);
			const top = Math.round((plot.top - box.top) * ratio);
			const width = Math.round(plot.width * ratio);
			const height = Math.round(plot.height * ratio);
			if (width <= 0 || height <= 0) {
				return { area: 0, painted: 0, near: colors.map(() => 0) };
			}
			const pixels = context.getImageData(left, top, width, height).data;
			// A color as the page resolves it, light or dark, as red, green, and blue.
			const rgb = (color: string): number[] => {
				const probe = document.createElement("span");
				probe.style.color = color;
				document.body.append(probe);
				const resolved = getComputedStyle(probe).color;
				probe.remove();
				return (resolved.match(/[\d.]+/g) ?? []).slice(0, 3).map(Number);
			};
			const surface = rgb("var(--color-background-primary)");
			const targets = colors.map((color) => {
				if (typeof color === "string") {
					return rgb(color);
				}
				return rgb(color.color).map((channel, i) => Math.round(channel * color.share + surface[i] * (1 - color.share)));
			});
			const near = targets.map(() => 0);
			let painted = 0;
			for (let at = 0; at < pixels.length; at += 4) {
				if (pixels[at + 3] < 128) {
					continue;
				}
				painted += 1;
				targets.forEach((target, which) => {
					if (pixels[at + 3] > 200 && target.every((channel, i) => Math.abs(channel - pixels[at + i]) <= 24)) {
						near[which] += 1;
					}
				});
			}
			return { area: width * height, painted, near };
		},
		{ index, colors },
	);
}

/** Waits until the nth chart has painted at least `least` pixels of its plot area. */
export async function waitForInk(frame: PageFrame, index: number, least: number): Promise<void> {
	await frame.waitForFunction(
		({ index, least }) => {
			const host = document.querySelectorAll(".plot")[index];
			const canvas = host?.querySelector("canvas");
			const context = canvas?.getContext("2d");
			if (!canvas || !context || canvas.width === 0) {
				return false;
			}
			const pixels = context.getImageData(0, 0, canvas.width, canvas.height).data;
			let painted = 0;
			for (let at = 3; at < pixels.length; at += 4) {
				if (pixels[at] >= 128) {
					painted += 1;
				}
			}
			return painted >= least;
		},
		{ index, least },
	);
}

/** What a screen reader is told of as it changes: a status, an alert, or a live region. */
const LIVE = "[role=status], [role=alert], [aria-live]";

/** The text of every live region that holds any, in document order. */
export function liveTexts(frame: PageFrame): Promise<string[]> {
	return frame.$$eval(LIVE, (nodes) => nodes.map((node) => (node.textContent ?? "").trim()).filter(Boolean));
}

interface Announcing {
	said: string[];
	note(records: MutationRecord[]): void;
	watcher: MutationObserver;
	before: Element | null | undefined;
}

/**
 * What live regions announce while `change` runs and the view draws again:
 * each change inside a live region, and each live region added with text.
 * Waits for the redraw: the view's first element is replaced.
 */
export async function announcedDuring(frame: PageFrame, change: () => Promise<void>): Promise<string[]> {
	await frame.evaluate((live) => {
		const said: string[] = [];
		const note = (records: MutationRecord[]): void => {
			for (const record of records) {
				const target = record.target instanceof Element ? record.target : record.target.parentElement;
				const region = target?.closest(live);
				if (region) {
					said.push(`changed: ${region.textContent ?? ""}`);
					continue;
				}
				for (const node of record.addedNodes) {
					if (node instanceof Element) {
						for (const added of [node, ...node.querySelectorAll(live)].filter((each) => each.matches(live) && each.textContent)) {
							said.push(`added: ${added.textContent}`);
						}
					}
				}
			}
		};
		const watcher = new MutationObserver(note);
		watcher.observe(document.body, { childList: true, characterData: true, subtree: true });
		Object.assign(window, { announcing: { said, note, watcher, before: document.getElementById("app")?.firstElementChild } satisfies Announcing });
	}, LIVE);
	await change();
	await frame.waitForFunction(() => document.getElementById("app")?.firstElementChild !== (window as unknown as { announcing: Announcing }).announcing.before);
	return frame.evaluate(() => {
		const { said, note, watcher } = (window as unknown as { announcing: Announcing }).announcing;
		note(watcher.takeRecords());
		watcher.disconnect();
		return said;
	});
}

/** The visible text of every element matching a selector, in document order. */
export function texts(frame: PageFrame, selector: string): Promise<string[]> {
	return frame.$$eval(selector, (nodes) => nodes.filter((node) => (node as HTMLElement).offsetParent !== null || getComputedStyle(node).position === "fixed").map((node) => (node.textContent ?? "").trim()));
}

/** A JSON fixture of src/chart/fixtures as the host sends it: the call's arguments and its result's text blocks. */
export function chartFixture(name: string): { input: Record<string, unknown>; result: Record<string, unknown> } {
	const fixture = JSON.parse(readFileSync(resolve(here, `../src/chart/fixtures/${name}.json`), "utf8")) as { tool: string; arguments: Record<string, unknown>; isError: boolean; payload: unknown; notes: string[] };
	const first = typeof fixture.payload === "string" ? fixture.payload : JSON.stringify(fixture.payload);
	return {
		// signoz_render_chart takes the query tool and its arguments; signoz_query_dashboard_panel takes the panel's own.
		input: fixture.tool === "signoz_query_dashboard_panel" ? fixture.arguments : { queryTool: fixture.tool, queryArguments: fixture.arguments },
		result: { content: [first, ...fixture.notes].map((text) => ({ type: "text", text })), isError: fixture.isError },
	};
}

/** A fixture whose first block's JSON is changed by `edit` before it is sent. */
export function editedFixture(name: string, edit: (payload: Record<string, unknown>) => void): { input: Record<string, unknown>; result: Record<string, unknown> } {
	const call = chartFixture(name);
	const blocks = call.result.content as { type: string; text: string }[];
	const payload = JSON.parse(blocks[0].text) as Record<string, unknown>;
	edit(payload);
	blocks[0] = { type: "text", text: JSON.stringify(payload) };
	return call;
}
