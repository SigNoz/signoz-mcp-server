// The Chrome the browser tests drive. They download no browser: the machine's
// own Chrome, or the one CHROME_PATH names. Run as a script, it names the
// Chrome it found, or fails once, saying how to name one.

import { existsSync } from "node:fs";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";

/** Where Chrome usually is, after CHROME_PATH and CHROME_BIN. */
const INSTALLED: Partial<Record<NodeJS.Platform, string[]>> = {
	darwin: ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium"],
	linux: ["/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser"],
	win32: [`${process.env.PROGRAMFILES ?? "C:\\Program Files"}\\Google\\Chrome\\Application\\chrome.exe`, `${process.env.LOCALAPPDATA ?? ""}\\Google\\Chrome\\Application\\chrome.exe`],
};

/** The Chrome the tests drive. The tests download no browser, so a machine without one fails here, saying how to name one. */
export function chromeExecutable(): string {
	for (const variable of ["CHROME_PATH", "CHROME_BIN"]) {
		const named = process.env[variable];
		if (named) {
			if (!existsSync(named)) {
				throw new Error(`${variable} is ${named}, which does not exist. Point it at a Chrome, Chromium, or chrome-headless-shell executable.`);
			}
			return named;
		}
	}
	const found = (INSTALLED[process.platform] ?? []).find((path) => existsSync(path));
	if (!found) {
		throw new Error(
			`The browser tests need Chrome, and none is installed where Chrome usually is (${(INSTALLED[process.platform] ?? []).join(", ") || "no known place on this platform"}). Install Google Chrome, or set CHROME_PATH to a Chrome, Chromium, or chrome-headless-shell executable.`,
		);
	}
	return found;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
	try {
		console.log(`Chrome: ${chromeExecutable()}`);
	} catch (error) {
		console.error(error instanceof Error ? error.message : String(error));
		process.exit(1);
	}
}
