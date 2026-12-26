// Geometry shared by the charts.

/** A value at a time, in Unix milliseconds. The value is null where there's no data. */
export interface Point {
	ts: number;
	v: number | null;
}

/** A point on the drawing, in pixels. */
type XY = [x: number, y: number];

/**
 * Splits points into the runs a line joins. A null value or a gap longer
 * than maxGap between two points ends a run, so the line breaks there
 * instead of drawing over missing data.
 */
export function runs(
	points: Point[],
	x: (ts: number) => number,
	y: (v: number) => number,
	maxGap: number
): XY[][] {
	const out: XY[][] = [];
	let run: XY[] = [];
	let prevTs: number | null = null;
	for (const p of points) {
		if (p.v === null || (prevTs !== null && p.ts - prevTs > maxGap)) {
			if (run.length) {
				out.push(run);
			}
			run = [];
		}
		if (p.v === null) {
			prevTs = null;
			continue;
		}
		run.push([x(p.ts), y(p.v)]);
		prevTs = p.ts;
	}
	if (run.length) {
		out.push(run);
	}
	return out;
}

/** The SVG path of a line through run. */
export function linePath(run: XY[]): string {
	return run.map(([x, y], i) => `${i ? 'L' : 'M'}${x.toFixed(1)},${y.toFixed(1)}`).join('');
}

/** The SVG path of the area between a line through run and the baseline y. */
export function areaPath(run: XY[], baseline: number): string {
	const first = run[0][0].toFixed(1);
	const last = run[run.length - 1][0].toFixed(1);
	return `${linePath(run)}L${last},${baseline}L${first},${baseline}Z`;
}

/** The usual time between points: the median of the first 50 gaps. */
export function typicalStep(points: Point[]): number {
	const gaps: number[] = [];
	for (let i = 1; i < Math.min(points.length, 50); i++) {
		gaps.push(points[i].ts - points[i - 1].ts);
	}
	gaps.sort((a, b) => a - b);
	return gaps[Math.floor(gaps.length / 2)] || 60_000;
}

/** A round number at or above v for the top of an axis: 1, 2, 2.5 or 5 times a power of ten. */
export function niceMax(v: number): number {
	if (v <= 0) {
		return 1;
	}
	const exp = 10 ** Math.floor(Math.log10(v));
	const f = v / exp;
	const nice = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
	return nice * exp;
}

/** The bottom of an axis: 0, or a round number at or below v if that's negative, as niceMax's. */
export function niceMin(v: number): number {
	return v < 0 ? -niceMax(-v) : 0;
}

/** The index of the value in sorted that's nearest to target. sorted must not be empty. */
export function nearest(sorted: number[], target: number): number {
	let lo = 0;
	let hi = sorted.length - 1;
	while (lo < hi) {
		const mid = (lo + hi) >> 1;
		if (sorted[mid] < target) {
			lo = mid + 1;
		} else {
			hi = mid;
		}
	}
	return lo > 0 && target - sorted[lo - 1] < sorted[lo] - target ? lo - 1 : lo;
}

/** A label on a chart's time axis, at a time in Unix milliseconds. */
export interface TimeTick {
	ts: number;
	label: string;
}

const minute = 60_000;
const hour = 60 * minute;
const day = 24 * hour;

/** The steps an axis can take under a day, from midnight, in minutes. */
const minuteSteps = [5, 10, 15, 30, 60, 120, 180, 360, 720];
const daySteps = [1, 2, 3, 7, 14, 28];
const monthSteps = [1, 2, 3, 6, 12];

/**
 * Up to `max` labels for a time axis from t0 to t1, at round local times:
 * every quarter of an hour, every six hours, every other day. Midnight gets the date
 * instead of the time, so the day a time belongs to can be read off. Days are
 * counted back from the last, which is the one people look for.
 */
export function timeTicks(t0: number, t1: number, max: number): TimeTick[] {
	const span = t1 - t0;
	const from = new Date(t0);
	const date = (d: Date) => d.toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
	const inside = (d: Date) => d.getTime() >= t0 && d.getTime() <= t1;
	const fits = (step: number) => span / step < Math.max(2, max);

	if (span <= 0) {
		return [
			{
				ts: t0,
				label: from.toLocaleString(undefined, {
					month: 'short',
					day: 'numeric',
					hour: 'numeric',
					minute: '2-digit'
				})
			}
		];
	}

	const minutes = minuteSteps.find((n) => fits(n * minute));
	if (minutes) {
		const out: TimeTick[] = [];
		// The Date constructor counts from local midnight, so a day the clocks change has round times too.
		for (let i = 0; ; i++) {
			const d = new Date(from.getFullYear(), from.getMonth(), from.getDate(), 0, i * minutes);
			if (d.getTime() > t1) {
				return out;
			}
			// An hour the clocks skip in spring comes out as the hour after it, which comes again.
			if (inside(d) && d.getTime() > (out.at(-1)?.ts ?? -Infinity)) {
				const midnight = d.getHours() === 0 && d.getMinutes() === 0;
				const time = d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
				out.push({ ts: d.getTime(), label: midnight ? date(d) : time });
			}
		}
	}

	const last = new Date(t1);
	const out: TimeTick[] = [];
	const days = daySteps.find((n) => fits(n * day));
	const months = monthSteps.find((n) => fits(n * 30 * day)) ?? 12;
	for (let i = 0; ; i++) {
		const d = days
			? new Date(last.getFullYear(), last.getMonth(), last.getDate() - i * days)
			: new Date(last.getFullYear(), last.getMonth() - i * months, 1);
		if (d.getTime() < t0) {
			return out.reverse();
		}
		out.push({ ts: d.getTime(), label: date(d) });
	}
}

/** What a series says at a glance. */
export interface Reading {
	/** The latest value, or null if the last points before `to` are missing. */
	now: number | null;
	high: number | null;
	low: number | null;
}

/** The latest, highest and lowest values of points, up to the time `to`, one every `step` milliseconds. */
export function reading(points: Point[], to: number, step: number): Reading {
	const known = points.filter((p): p is { ts: number; v: number } => p.v !== null);
	const last = known.at(-1);
	return {
		now: last && to - last.ts <= 3 * Math.max(step, minute) ? last.v : null,
		high: known.length ? known.reduce((m, p) => Math.max(m, p.v), -Infinity) : null,
		low: known.length ? known.reduce((m, p) => Math.min(m, p.v), Infinity) : null
	};
}

/**
 * The time of the first value in any of the series, if it's far enough after
 * `from` that the chart starts out empty, or null.
 */
export function startsLate(series: Point[][], from: number, to: number): number | null {
	const firsts = series.flatMap((points) => points.find((p) => p.v !== null)?.ts ?? []);
	const first = Math.min(...firsts);
	return firsts.length && first - from > (to - from) * 0.1 ? first : null;
}
