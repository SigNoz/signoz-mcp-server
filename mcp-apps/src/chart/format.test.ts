import assert from "node:assert/strict";
import { test } from "node:test";

import { convertUnit, formatDuration, formatFull, formatExact, formatNumber, formatStep, formatTableValue, formatTick, formatTimestamp, formatValue, formatWindow } from "./format.ts";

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
	assert.equal(formatValue(7, "constructor", "en-US"), "7 constructor");
	assert.equal(formatValue(7, "toString", "en-US"), "7 toString");
});

test("a panel's decimal places replace this view's own rounding", () => {
	assert.equal(formatValue(36.4671, "", "en-US"), "36.47");
	assert.equal(formatValue(36.4671, "", "en-US", 0), "36");
	assert.equal(formatValue(36.4671, "", "en-US", 3), "36.467");
	assert.equal(formatValue(36.4671, "", "en-US", "full"), "36.4671");
	assert.equal(formatValue(187.456, "ms", "en-US", 1), "187.5 ms");
	assert.equal(formatValue(47_344_161, "", "en-US", 2), "47.34M");
});

test("a threshold's limit keeps the digits that tell it from another limit", () => {
	assert.equal(formatExact(0.25, "", "en-US"), "0.25");
	assert.equal(formatExact(10_001, "", "en-US"), "10,001");
	assert.equal(formatExact(12_500, "reqps", "en-US"), "12,500 req/s");
	assert.equal(formatExact(1_234_567, "ns", "en-US"), "1.234567 ms");
	assert.equal(formatExact(0.07, "percentunit", "en-US"), "7%");
	assert.equal(formatExact(90, "s", "en-US"), "1.5 min");
	assert.equal(formatExact(100, "s", "en-US"), "100 s");
	// Scaling gives 1.0399999999999998 ms in floating point.
	assert.equal(formatExact(1_039_999.999_999_999_9, "ns", "en-US"), "1.04 ms");
	assert.equal(formatExact(1_000_000_000_001, "", "en-US"), "1,000,000,000,001");
	assert.equal(formatExact(1_099_511_627_777, "bytes", "en-US"), "1.00000000000091 TiB");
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
	assert.equal(formatTimestamp(1_796_575_980, 60, where), "Dec 6, 22:23");
	assert.equal(formatTimestamp(1_796_575_980, 5, where), "Dec 6, 22:23:00");
	assert.equal(formatTimestamp(1_796_575_980, 60, { locale: "en-US", timeZone: "UTC" }), "Dec 6, 16:53");
});

test("the window names its zone, and its seconds when asked", () => {
	const window = formatWindow(1_796_575_980, 1_796_576_880, { locale: "en-US", timeZone: "UTC" });
	assert.match(window, /16:53/);
	assert.match(window, /17:08/);
	assert.match(window, /UTC/);
	assert.equal(formatWindow(1_796_575_980, 1_796_576_010, { locale: "en-US", timeZone: "UTC" }, true), "Dec 6, 16:53:00 UTC\u2009–\u200916:53:30 UTC");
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

test("a value converts between units of one kind", () => {
	assert.equal(convertUnit(300, "ms", "ns"), 300_000_000);
	assert.equal(convertUnit(90, "s", "min"), 1.5);
	assert.equal(convertUnit(2, "MiBy", "By"), 2 * 1024 * 1024);
	assert.equal(convertUnit(0.25, "percentunit", "percent"), 25);
	assert.equal(convertUnit(5120, "By/s", "KiBy/s"), 5);
	assert.equal(convertUnit(5120, "binBps", "KiBs"), 5);
	assert.equal(convertUnit(40_960, "binbps", "KiBy/s"), 5);
	assert.equal(convertUnit(7, "reqps", "{req}/s"), 7);
	assert.equal(convertUnit(60, "{count}/min", "{count}/s"), 1);
	assert.equal(convertUnit(2, "cps", "cpm"), 120);
	assert.equal(convertUnit(120, "opm", "ops"), 2);
	assert.equal(convertUnit(3, "{read}/s", "rpm"), 180);
	assert.equal(convertUnit(90, "{write}/min", "wps"), 1.5);
	// Threshold comparisons must preserve SigNoz's floating-point rounding.
	assert.equal(convertUnit(0.07, "percentunit", "percent"), 7.000000000000001);
	assert.equal(convertUnit(0.03, "cps", "cpm"), 1.7999999999999998);
	assert.equal(convertUnit(0.07, "percent", "%"), 0.07);
	// Even a one-byte difference above 2 PiB is representable.
	assert.equal(convertUnit(2 ** 51 + 1, "By", "PiBy"), 2 + 2 ** -50);
	assert.equal(convertUnit(7, "PiBy", "By"), 7 * 2 ** 50);
	// The intermediate product overflows even though the result fits.
	assert.equal(convertUnit(1e300, "PiBy", "TiBy"), 1.024e303);
	assert.equal(convertUnit(Number.MAX_VALUE / 8, "By", "bit"), Number.MAX_VALUE);
	assert.equal(convertUnit(1e300, "h", "ns"), Number.POSITIVE_INFINITY);
});

test("the units SigNoz offers and has no factor for convert too", () => {
	const prefixes: [string, number][] = [
		["M", 1e6],
		["G", 1e9],
		["T", 1e12],
		["P", 1e15],
		["Gi", 2 ** 30],
		["Ti", 2 ** 40],
		["Pi", 2 ** 50],
	];
	for (const [prefix, times] of prefixes) {
		assert.equal(convertUnit(1, `${prefix}By/s`, "By/s"), times, `${prefix}By/s`);
		assert.equal(convertUnit(1, `${prefix}bit/s`, "bit/s"), times, `${prefix}bit/s`);
		assert.equal(convertUnit(8, `${prefix}bit/s`, `${prefix}By/s`), 1, `${prefix}bit/s in bytes`);
		assert.equal(convertUnit(1, `${prefix}Bs`, "By/s"), times, `${prefix}Bs`);
		assert.equal(convertUnit(1, `${prefix}bits`, "bit/s"), times, `${prefix}bits`);
	}
	// SigNoz compares these as plain numbers because its table lacks MBy/s.
	assert.equal(convertUnit(5_000_000, "By/s", "MBy/s"), 5);
	assert.equal(convertUnit(2, "{req}/s", "{req}/min"), 120);
	assert.equal(convertUnit(90, "reqpm", "reqps"), 1.5);
	assert.equal(convertUnit(5, "By", "ns"), null);
	assert.equal(convertUnit(5, "By/s", "By"), null);
	assert.equal(convertUnit(5, "none", "By"), null);
	assert.equal(convertUnit(5, "celsius", "ms"), null);
});
