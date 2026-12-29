import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { after, before, test } from "node:test";
import { chromium, type Browser, type Page } from "playwright-core";
import { chromeExecutable } from "./chrome.ts";

let browser: Browser;
before(async () => {
	browser = await chromium.launch({ executablePath: chromeExecutable(), headless: true });
});
after(async () => browser?.close());

// Replay the Go responses as top-level documents so Chrome enforces their policies.
async function serve(page: Page, pages: Record<string, string>): Promise<void> {
	await page.route("**/*", (route) => {
		const name = pages[route.request().url()];
		if (!name) return route.abort();
		const load = (ext: string) => readFileSync(new URL(`../.storybook/generated/${name}.${ext}`, import.meta.url), "utf8");
		return route.fulfill({
			contentType: "text/html; charset=utf-8",
			headers: { "Content-Security-Policy": load("csp") },
			body: load("html"),
		});
	});
}

test("changing region updates the command copied by keyboard and both editor install links", async (t) => {
	const page = await browser.newPage();
	t.after(() => page.close());
	const us = "https://mcp.us2.signoz.cloud/mcp";
	const eu = "https://mcp.eu.signoz.cloud/mcp";
	await serve(page, { [us]: "US2", [eu]: "EU" });
	await page.addInitScript(() => {
		Object.defineProperty(navigator, "clipboard", {
			value: { writeText: async (text: string) => sessionStorage.setItem("copied", text) },
		});
	});
	await page.goto(us);
	await page.getByRole("link", { name: "EU", exact: true }).click();
	await page.waitForURL(eu);
	await page.getByRole("radio", { name: "Codex CLI" }).focus();
	await page.keyboard.press("Space");
	await page.getByRole("button", { name: "Copy Codex commands" }).press("Enter");
	await page.getByRole("status").filter({ hasText: "Copied" }).waitFor();
	assert.equal(
		await page.evaluate(() => sessionStorage.getItem("copied")),
		"codex mcp add signoz --url https://mcp.eu.signoz.cloud/mcp\ncodex mcp login signoz",
	);

	await page.getByText("VS Code", { exact: true }).click();
	const vscode = new URL(await page.getByRole("link", { name: "Add to VS Code" }).evaluate((a: HTMLAnchorElement) => a.href));
	assert.equal(vscode.protocol + vscode.pathname, "vscode:mcp/install");
	assert.deepEqual(JSON.parse(decodeURIComponent(vscode.search.slice(1))), { name: "signoz", type: "http", url: eu });

	await page.getByText("Grok Build", { exact: true }).click();
	const grok = new URL(await page.getByRole("link", { name: "Add to Grok Build" }).evaluate((a: HTMLAnchorElement) => a.href));
	assert.equal(grok.protocol + "//" + grok.host + grok.pathname, "cursor://anysphere.cursor-deeplink/mcp/install");
	assert.equal(grok.searchParams.get("name"), "signoz");
	assert.deepEqual(JSON.parse(Buffer.from(grok.searchParams.get("config") ?? "", "base64").toString()), { url: eu });
});

test("setup without scripts keeps client instructions reachable and hides inactive copy controls", async (t) => {
	const page = await browser.newPage({ javaScriptEnabled: false, viewport: { width: 320, height: 700 } });
	t.after(() => page.close());
	const guide = "https://mcp.us2.signoz.cloud/mcp";
	await serve(page, { [guide]: "US2" });
	await page.goto(guide);
	await page.getByText("Claude Code", { exact: true }).click();
	assert.equal(
		await page.locator("pre:visible").filter({ hasText: "claude mcp" }).innerText(),
		"claude mcp add --scope user --transport http signoz https://mcp.us2.signoz.cloud/mcp",
	);
	assert.equal(await page.getByRole("button", { name: /^Copy/ }).count(), 0);
	assert.ok(
		await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
		"the command must wrap on a narrow screen",
	);
});

test("workspace focus highlights only the input, leaving the label and help text unboxed", async (t) => {
	const page = await browser.newPage({ javaScriptEnabled: false, reducedMotion: "reduce" });
	t.after(() => page.close());
	const authorization = "https://mcp.us2.signoz.cloud/oauth/authorize";
	await serve(page, { [authorization]: "web-signin" });
	await page.goto(authorization);

	const input = page.getByTestId("workspace-url").first();
	const border = () => input.evaluate((el) => getComputedStyle(el).borderColor);
	const idle = await border();
	await page.getByLabel("Workspace URL").first().focus();
	const boxed = await page.locator("form :focus-within:has(label)").evaluateAll((groups) =>
		groups.some((group) => getComputedStyle(group).outlineStyle !== "none"),
	);
	assert.equal(boxed, false, "the focus outline must not surround the whole field");
	assert.notEqual(await border(), idle, "the input border should show keyboard focus");
});

test("the bad workspace page keeps the submitted address visible and requires a new key", async (t) => {
	const page = await browser.newPage({ javaScriptEnabled: false });
	t.after(() => page.close());
	const authorization = "https://mcp.us2.signoz.cloud/oauth/authorize";
	await serve(page, { [authorization]: "web-error" });
	await page.goto(authorization);
	assert.equal(await page.getByRole("alert").count(), 1);
	assert.ok(await page.getByText("ChatGPT", { exact: true }).isVisible());
	assert.ok(await page.getByText("https://chatgpt.com", { exact: true }).isVisible());
	assert.equal(await page.getByLabel("Workspace URL").inputValue(), "https://mcp.us2.signoz.cloud");
	const key = page.getByLabel("Service account API key");
	assert.equal(await key.getAttribute("type"), "password");
	assert.equal(await key.inputValue(), "");
	await page.getByRole("button", { name: "Authorize access" }).click();
	assert.ok(
		await key.evaluate((field) => field === document.activeElement),
		"a blank key should block submission and focus the password field",
	);
});

test("Enter in the workspace address starts sign-in, and the API key form waits until it is opened", async (t) => {
	const page = await browser.newPage({ javaScriptEnabled: false });
	t.after(() => page.close());
	const authorization = "https://mcp.us2.signoz.cloud/oauth/authorize";
	await serve(page, { [authorization]: "web-signin" });
	await page.goto(authorization);
	const key = page.getByLabel("Service account API key");
	assert.equal(await key.isVisible(), false);

	await page.getByLabel("Workspace URL").first().fill("signoz.example.com");
	const [request] = await Promise.all([
		page.waitForRequest((r) => r.method() === "POST"),
		page.getByLabel("Workspace URL").first().press("Enter"),
	]);
	const form = new URLSearchParams(request.postData() ?? "");
	assert.equal(form.get("method"), "signoz");
	assert.equal(form.get("signoz_url"), "signoz.example.com");
	assert.equal(form.has("api_key"), false);

	await page.goto(authorization);
	await page.getByText("Use a service account API key instead").click();
	assert.ok(await key.isVisible());
});
