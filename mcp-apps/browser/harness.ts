// Serve the host from memory so the test needs no port. The embedded view
// must be self-contained, so any other network request fails the case.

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

const PAGES = process.env.MCP_APPS_PAGES ? resolve(process.env.MCP_APPS_PAGES) : resolve(here, "../../internal/mcpapps/assets");

const HOST = "http://mcp-apps-host.invalid/";

let running: Promise<Browser> | undefined;

/** Launch lazily because a name filter can skip every case and its cleanup hook. */
function browser(): Promise<Browser> {
	running ??= chromium.launch({ executablePath: chromeExecutable(), headless: true });
	return running;
}

export async function closeBrowser(): Promise<void> {
	await (await running)?.close();
	running = undefined;
}

let hostPage: Promise<string> | undefined;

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

/** 360 px is the narrowest host column. */
export const FRAMES: Frame[] = [
	{ width: 700, theme: "light" },
	{ width: 360, theme: "dark" },
];

export async function inEachFrame(run: (frame: Frame, label: string) => Promise<void>): Promise<void> {
	await Promise.all(FRAMES.map((frame) => run(frame, `${frame.width} px ${frame.theme}`)));
}

export interface Show {
	view: View;
	width: number;
	theme: Theme;
	/** Runs in the view before its own scripts. */
	breakFrame?: string;
	/** The fake clock covers every frame. */
	clock?: boolean;
	host?: HostOptions;
}

export interface Shown {
	page: Page;
	frame: PageFrame;
	input(args: Record<string, unknown>): Promise<void>;
	result(result: Record<string, unknown>): Promise<void>;
	cancel(reason?: string): Promise<void>;
	change(context: Record<string, unknown>): Promise<void>;
	/** Includes browser errors, network traffic and unexpected host requests. */
	problems(): Promise<string[]>;
	opened(): Promise<string[]>;
	/** Indexes opened() and waits for the view to handle the answer. */
	answer(at: number, answer: Answer): Promise<void>;
	close(): Promise<void>;
}

const WAIT_MS = 10_000;

async function within<T>(work: Promise<T>, what: string): Promise<T> {
	let timer: ReturnType<typeof setTimeout> | undefined;
	const late = new Promise<never>((_, reject) => {
		timer = setTimeout(() => reject(new Error(`${what} did not finish within ${WAIT_MS / 1000} s`)), WAIT_MS);
	});
	// Closing the context can reject a pending page call after the timeout already failed.
	work.catch(() => undefined);
	try {
		return await Promise.race([work, late]);
	} finally {
		clearTimeout(timer);
	}
}

/** Returns after the handshake, before tool input or results. */
export async function show(spec: Show): Promise<Shown> {
	const [html, host] = await Promise.all([Promise.resolve(readFileSync(resolve(PAGES, `${spec.view}.html`), "utf8")), hostHtml()]);
	// Fix the viewport and pixel density and reduce motion for repeatable pixel checks.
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
		// HTTP routing misses WebSockets.
		await context.routeWebSocket(/.*/, (socket) => {
			problems.push(`websocket: ${socket.url()}`);
			return socket.close({ code: 1008, reason: "a view connects to nothing" });
		});
		// Timers in breakFrame must use the fake clock too.
		if (spec.clock) {
			await context.clock.install();
		}
		if (spec.breakFrame) {
			await context.addInitScript({ content: `if (window.parent !== window) {\n${spec.breakFrame}\n}` });
		}
		const page = await context.newPage();
		page.on("pageerror", (error) => problems.push(`uncaught: ${error.message}`));
		page.on("console", (message) => {
			if (message.type() === "error") {
				problems.push(`console.error: ${message.text()}`);
			}
		});
		// Catch sockets that bypass routing.
		page.on("websocket", (socket) => problems.push(`websocket opened: ${socket.url()}`));
		await page.goto(HOST);
		// A broken page can leave the host waiting indefinitely for the handshake.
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

export const THEME_FAILS = `
const real = Element.prototype.setAttribute;
Element.prototype.setAttribute = function (name, value) {
	if (name === "data-theme" && window.failTheme) {
		throw new Error("the theme could not be applied, as the test asked");
	}
	return real.call(this, name, value);
};`;

export async function draw(spec: Show, call: { input: Record<string, unknown>; result: Record<string, unknown> }): Promise<Shown> {
	const shown = await show(spec);
	await shown.input(call.input);
	await shown.result(call.result);
	return shown;
}

export async function settle(shown: Shown, label: string, caused: { errors?: RegExp; fault?: boolean } = {}): Promise<void> {
	assert.equal(await scrollsSideways(shown.frame), false, `${label}: the page scrolls sideways`);
	const problems = (await shown.problems()).filter((problem) => !caused.errors?.test(problem));
	assert.deepEqual(problems, [], `${label}: the page made requests, asked the host for something, or hit an error`);
	const faulted = await shown.frame.evaluate((text) => document.body.innerText.includes(text), FAULT_TEXT);
	assert.equal(faulted, caused.fault === true, `${label}: ${faulted ? "the page fell back to" : "the page did not show"} its last-resort message`);
	await shown.close();
}

// After an iframe resize Chrome can still send clicks and drags to the host.
// Wait for the view to register the hover before pressing.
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

export function scrollsSideways(frame: PageFrame): Promise<boolean> {
	return frame.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth);
}

export interface PlotInk {
	/** Device pixels of the plot area. */
	area: number;
	/** The opacity cutoff excludes the faint grid. */
	painted: number;
	/** Opaque pixels near each requested color, in request order. */
	near: number[];
}

/** Stacked bands blend the series color with the surface before painting. */
export type InkColor = string | { color: string; share: number };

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

const LIVE = "[role=status], [role=alert], [aria-live]";

export function liveTexts(frame: PageFrame): Promise<string[]> {
	return frame.$$eval(LIVE, (nodes) => nodes.map((node) => (node.textContent ?? "").trim()).filter(Boolean));
}

interface Announcing {
	said: string[];
	note(records: MutationRecord[]): void;
	watcher: MutationObserver;
	before: Element | null | undefined;
}

// Count changes inside live regions and new regions that already contain text.
// Replacing the first child of #app signals that the redraw finished.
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

export function texts(frame: PageFrame, selector: string): Promise<string[]> {
	return frame.$$eval(selector, (nodes) => nodes.filter((node) => (node as HTMLElement).offsetParent !== null || getComputedStyle(node).position === "fixed").map((node) => (node.textContent ?? "").trim()));
}

export function chartFixture(name: string): { input: Record<string, unknown>; result: Record<string, unknown> } {
	const fixture = JSON.parse(readFileSync(resolve(here, `../src/chart/fixtures/${name}.json`), "utf8")) as { tool: string; arguments: Record<string, unknown>; isError: boolean; payload: unknown; notes: string[] };
	const first = typeof fixture.payload === "string" ? fixture.payload : JSON.stringify(fixture.payload);
	return {
		// signoz_render_chart takes the query tool and its arguments; signoz_query_dashboard_panel takes the panel's own.
		input: fixture.tool === "signoz_query_dashboard_panel" ? fixture.arguments : { queryTool: fixture.tool, queryArguments: fixture.arguments },
		result: { content: [first, ...fixture.notes].map((text) => ({ type: "text", text })), isError: fixture.isError },
	};
}

export function editedFixture(name: string, edit: (payload: Record<string, unknown>) => void): { input: Record<string, unknown>; result: Record<string, unknown> } {
	const call = chartFixture(name);
	const blocks = call.result.content as { type: string; text: string }[];
	const payload = JSON.parse(blocks[0].text) as Record<string, unknown>;
	edit(payload);
	blocks[0] = { type: "text", text: JSON.stringify(payload) };
	return call;
}
