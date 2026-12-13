import assert from "node:assert/strict";
import { test } from "node:test";

import { formatDuration, formatFull, formatNumber, formatStep, formatTableValue, formatTick, formatTimestamp, formatValue, formatWindow } from "./format.ts";

test("numbers are written in full below 10,000 and compact above", () => {
	assert.equal(formatNumber(0, "en-US"), "0");
	assert.equal(formatNumber(0.012345, "en-US"), "0.01235");
	assert.equal(formatNumber(15.25, "en-US"), "15.25");
	assert.equal(formatNumber(9876, "en-US"), "9,876");
	assert.equal(formatNumber(12_940, "en-US"), "12.9K");
	assert.equal(formatNumber(4_200_000, "en-US"), "4.2M");
	assert.equal(formatNumber(-20_923.4, "en-US"), "-20.9K");
});

test("the full form keeps the digits the short form rounds away", () => {
	assert.equal(formatNumber(47344161, "en-US"), "47.3M");
	assert.equal(formatFull(47344161, "en-US"), "47,344,161");
	assert.equal(formatFull(36.4671234567, "en-US"), "36.4671234567");
	assert.equal(formatFull(1e-7, "en-US"), "0.0000001");
	assert.equal(formatTableValue(47_344_161, "number", "en-US"), "47,344,161");
	assert.equal(formatTableValue(184_812_046.14, "nanoseconds", "en-US"), "185 ms");
	assert.equal(formatTableValue(null, "number", "en-US"), "–");
});

test("a nanosecond duration is written in the unit that keeps it short", () => {
	assert.equal(formatDuration(850, "en-US"), "850 ns");
	assert.equal(formatDuration(42_500, "en-US"), "42.5 µs");
	assert.equal(formatDuration(187_400_000, "en-US"), "187 ms");
	assert.equal(formatDuration(6_300_000_000, "en-US"), "6.3 s");
	assert.equal(formatDuration(150_000_000_000, "en-US"), "2.5 min");
	assert.equal(formatDuration(0, "en-US"), "0 ns");
});

test("a missing value is a dash in either unit", () => {
	assert.equal(formatValue(null, "number", "en-US"), "–");
	assert.equal(formatValue(null, "nanoseconds", "en-US"), "–");
	assert.equal(formatValue(1_500_000, "nanoseconds", "en-US"), "1.5 ms");
});

test("a bucket width is written in its largest whole unit", () => {
	assert.equal(formatStep(5), "5 s");
	assert.equal(formatStep(60), "1 min");
	assert.equal(formatStep(90), "90 s");
	assert.equal(formatStep(3600), "1 h");
	assert.equal(formatStep(172_800), "2 d");
});

test("times follow the host's zone and show seconds only for sub-minute buckets", () => {
	const where = { locale: "en-US", timeZone: "Asia/Kolkata" };
	// 2026-12-06T16:53:00Z is 22:23 in Kolkata.
	assert.equal(formatTimestamp(1_796_575_980, 60, where), "Dec 6, 22:23");
	assert.equal(formatTimestamp(1_796_575_980, 5, where), "Dec 6, 22:23:00");
	assert.equal(formatTimestamp(1_796_575_980, 60, { locale: "en-US", timeZone: "UTC" }), "Dec 6, 16:53");
});

test("the window names its zone", () => {
	const window = formatWindow(1_796_575_980, 1_796_576_880, { locale: "en-US", timeZone: "UTC" });
	assert.match(window, /16:53/);
	assert.match(window, /17:08/);
	assert.match(window, /UTC/);
});

test("a locale or zone the runtime rejects falls back instead of throwing", () => {
	assert.doesNotThrow(() => formatNumber(1234, "not a locale"));
	assert.doesNotThrow(() => formatTimestamp(1_796_575_980, 60, { locale: "en-US", timeZone: "Mars/Olympus" }));
});

test("axis ticks use the tooltip's clock and name the date at midnight", () => {
	const utc = { locale: "en-US", timeZone: "UTC" };
	// 2026-12-06T16:53:00Z
	assert.equal(formatTick(1_796_575_980, 60, utc), "16:53");
	assert.equal(formatTick(1_796_575_980, 60, { locale: "en-US", timeZone: "Asia/Kolkata" }), "22:23");
	assert.equal(formatTick(1_796_575_985, 5, utc), "16:53:05");
	// 2026-12-07T00:00:00Z
	assert.equal(formatTick(1_796_601_600, 3600, utc), "Dec 7");
	assert.equal(formatTick(1_796_575_980, 86_400, utc), "Dec 6");
});
