// Number and time formatting for the chart. Pure functions, so the rules are
// tested without a browser.

import type { Unit } from "./model.ts";

export interface Locale {
	/** BCP 47 tag from the host, or undefined for the browser's own. */
	locale?: string;
	/** IANA zone from the host, or undefined for the browser's own. */
	timeZone?: string;
}

const formatters = new Map<string, Intl.NumberFormat>();

function numberFormat(locale: string | undefined, options: Intl.NumberFormatOptions): Intl.NumberFormat {
	const key = `${locale ?? ""}|${JSON.stringify(options)}`;
	let formatter = formatters.get(key);
	if (!formatter) {
		try {
			formatter = new Intl.NumberFormat(locale, options);
		} catch {
			// A host can send a tag this browser does not know.
			formatter = new Intl.NumberFormat(undefined, options);
		}
		formatters.set(key, formatter);
	}
	return formatter;
}

/**
 * A count or rate. In full below 10,000 (four significant digits, so 0.01235
 * and 9,876 both keep their meaning), compact from there up (12.9K, 4.2M).
 */
export function formatNumber(value: number, locale?: string): string {
	if (Math.abs(value) >= 10_000) {
		return numberFormat(locale, { notation: "compact", maximumFractionDigits: 1 }).format(value);
	}
	return numberFormat(locale, { maximumSignificantDigits: 4 }).format(value);
}

/**
 * A number with every digit that matters, for the place a reader goes to check
 * the short form: 47,344,161 behind 47.3M.
 */
export function formatFull(value: number, locale?: string): string {
	return numberFormat(locale, { maximumSignificantDigits: 17 }).format(value);
}

const DURATION_STEPS: { limit: number; divisor: number; suffix: string }[] = [
	{ limit: 1e3, divisor: 1, suffix: "ns" },
	{ limit: 1e6, divisor: 1e3, suffix: "µs" },
	{ limit: 1e9, divisor: 1e6, suffix: "ms" },
	{ limit: 60e9, divisor: 1e9, suffix: "s" },
	{ limit: 3600e9, divisor: 60e9, suffix: "min" },
	{ limit: Number.POSITIVE_INFINITY, divisor: 3600e9, suffix: "h" },
];

/** A span duration given in nanoseconds, in the unit that keeps it short. */
export function formatDuration(nanoseconds: number, locale?: string): string {
	const magnitude = Math.abs(nanoseconds);
	const step = DURATION_STEPS.find((candidate) => magnitude < candidate.limit) ?? DURATION_STEPS[DURATION_STEPS.length - 1];
	const scaled = nanoseconds / step.divisor;
	return `${numberFormat(locale, { maximumSignificantDigits: 3 }).format(scaled)} ${step.suffix}`;
}

export function formatValue(value: number | null, unit: Unit, locale?: string): string {
	if (value === null) {
		return "–";
	}
	return unit === "nanoseconds" ? formatDuration(value, locale) : formatNumber(value, locale);
}

/** Scalar tables need the digits that compact labels leave out. */
export function formatTableValue(value: number | null, unit: Unit, locale?: string): string {
	return value !== null && unit === "number" ? formatFull(value, locale) : formatValue(value, unit, locale);
}

/** Bucket width in words: 60 becomes "1 min", 90 becomes "90 s". */
export function formatStep(seconds: number): string {
	if (seconds >= 86_400 && seconds % 86_400 === 0) {
		return `${seconds / 86_400} d`;
	}
	if (seconds >= 3_600 && seconds % 3_600 === 0) {
		return `${seconds / 3_600} h`;
	}
	if (seconds >= 60 && seconds % 60 === 0) {
		return `${seconds / 60} min`;
	}
	return `${seconds} s`;
}

function dateFormat(where: Locale, options: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
	try {
		return new Intl.DateTimeFormat(where.locale, { ...options, timeZone: where.timeZone });
	} catch {
		// An unknown locale tag or zone name falls back to the browser's own.
		return new Intl.DateTimeFormat(undefined, options);
	}
}

/**
 * One bucket's time for the tooltip and the table. Seconds show only when the
 * buckets are narrower than a minute.
 */
export function formatTimestamp(unixSeconds: number, stepSeconds: number | null, where: Locale): string {
	return dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: stepSeconds !== null && stepSeconds < 60 ? "2-digit" : undefined,
		hourCycle: "h23",
	}).format(new Date(unixSeconds * 1000));
}

/** The window a chart covers, for the line under its title. */
export function formatWindow(startSeconds: number, endSeconds: number, where: Locale): string {
	const format = dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23",
		timeZoneName: "short",
	});
	const start = new Date(startSeconds * 1000);
	const end = new Date(endSeconds * 1000);
	try {
		return format.formatRange(start, end);
	} catch {
		return `${format.format(start)} to ${format.format(end)}`;
	}
}

/**
 * A label for one tick of the time axis, in the same 24-hour clock and zone as
 * the tooltip. A tick at midnight, or on an axis whose ticks are a day or more
 * apart, names its date; ticks under a minute apart show seconds.
 */
export function formatTick(unixSeconds: number, tickSpacingSeconds: number, where: Locale): string {
	const parts = dateFormat(where, {
		month: "short",
		day: "numeric",
		hour: "2-digit",
		minute: "2-digit",
		second: "2-digit",
		hourCycle: "h23",
	}).formatToParts(new Date(unixSeconds * 1000));
	const part = (type: Intl.DateTimeFormatPartTypes): string => parts.find((entry) => entry.type === type)?.value ?? "";
	const clock = `${part("hour")}:${part("minute")}`;
	if (tickSpacingSeconds < 60) {
		return `${clock}:${part("second")}`;
	}
	if (tickSpacingSeconds >= 86_400 || clock === "00:00") {
		return dateFormat(where, { month: "short", day: "numeric" }).format(new Date(unixSeconds * 1000));
	}
	return clock;
}
