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
	assert.equal(formatTableValue(47_344_161, "", "en-US"), "47,344,161");
	assert.equal(formatTableValue(47_344_161.256, "{count}", "en-US", 2), "47,344,161.26");
	assert.equal(formatTableValue(184_812_046.14, "ns", "en-US"), "185 ms");
	assert.equal(formatTableValue(null, "", "en-US"), "–");
});

test("a nanosecond duration is written in the unit that keeps it short", () => {
	assert.equal(formatDuration(850, "en-US"), "850 ns");
	assert.equal(formatDuration(42_500, "en-US"), "42.5 µs");
	assert.equal(formatDuration(187_400_000, "en-US"), "187 ms");
	assert.equal(formatDuration(6_300_000_000, "en-US"), "6.3 s");
	assert.equal(formatDuration(150_000_000_000, "en-US"), "2.5 min");
	assert.equal(formatDuration(0, "en-US"), "0 ns");
});

test("a missing value is a dash in any unit", () => {
	assert.equal(formatValue(null, "", "en-US"), "–");
	assert.equal(formatValue(null, "ns", "en-US"), "–");
	assert.equal(formatValue(null, "By", "en-US"), "–");
});

test("a time unit is scaled from the unit the panel saves", () => {
	assert.equal(formatValue(187, "ms", "en-US"), "187 ms");
	assert.equal(formatValue(6300, "ms", "en-US"), "6.3 s");
	assert.equal(formatValue(0.25, "s", "en-US"), "250 ms");
	assert.equal(formatValue(90, "s", "en-US"), "1.5 min");
	assert.equal(formatValue(42_500, "ns", "en-US"), "42.5 µs");
	assert.equal(formatValue(36, "h", "en-US"), "1.5 d");
});

test("bytes step by 1000 for the SI units and by 1024 for the IEC ones", () => {
	assert.equal(formatValue(1_500_000, "By", "en-US"), "1.5 MB");
	assert.equal(formatValue(1_500_000, "decbytes", "en-US"), "1.5 MB");
	assert.equal(formatValue(1_572_864, "bytes", "en-US"), "1.5 MiB");
	assert.equal(formatValue(2_500, "Bps", "en-US"), "2.5 kB/s");
	assert.equal(formatValue(512, "bytes", "en-US"), "512 B");
	assert.equal(formatValue(3, "gbytes", "en-US"), "3 GiB");
	// SigNoz's own ids for the same units.
	assert.equal(formatValue(2_500, "By/s", "en-US"), "2.5 kB/s");
	assert.equal(formatValue(1_500, "kBy", "en-US"), "1.5 MB");
	assert.equal(formatValue(2, "GBy", "en-US"), "2 GB");
	assert.equal(formatValue(1_536, "KiBy", "en-US"), "1.5 MiB");
	assert.equal(formatValue(3, "GiBy", "en-US"), "3 GiB");
});

test("a percent is as saved, and a ratio is scaled to one", () => {
	assert.equal(formatValue(42.5, "percent", "en-US"), "42.5%");
	assert.equal(formatValue(0.425, "percentunit", "en-US"), "42.5%");
});

test("a unit that only labels the number follows it, and an unknown one is written as saved", () => {
	assert.equal(formatValue(1284, "reqps", "en-US"), "1,284 req/s");
	assert.equal(formatValue(12, "{count}/s", "en-US"), "12 c/s");
	assert.equal(formatValue(12, "{read}/s", "en-US"), "12 rd/s");
	assert.equal(formatValue(1284, "{count}", "en-US"), "1,284");
	assert.equal(formatValue(7, "{pod}", "en-US"), "7 {pod}");
	assert.equal(formatValue(1284, "none", "en-US"), "1,284");
	assert.equal(formatValue(1284, "short", "en-US"), "1,284");
});

test("a panel's decimal places replace this view's own rounding", () => {
	assert.equal(formatValue(36.4671, "", "en-US"), "36.47");
	assert.equal(formatValue(36.4671, "", "en-US", 0), "36");
	assert.equal(formatValue(36.4671, "", "en-US", 3), "36.467");
	assert.equal(formatValue(36.4671, "", "en-US", "full"), "36.4671");
	assert.equal(formatValue(187.456, "ms", "en-US", 1), "187.5 ms");
	assert.equal(formatValue(47_344_161, "", "en-US", 2), "47.34M");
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
