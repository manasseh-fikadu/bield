import { describe, expect, test } from 'bun:test';
import {
	areaPath,
	linePath,
	nearest,
	niceMax,
	niceMin,
	runs,
	reading,
	startsLate,
	timeTicks,
	typicalStep,
	type Point
} from './path.js';

const identity = (n: number) => n;

describe('runs', () => {
	test.each<{ name: string; points: Point[]; maxGap: number; want: [number, number][][] }>([
		{ name: 'no points', points: [], maxGap: 1, want: [] },
		{
			name: 'one run',
			points: [
				{ ts: 0, v: 1 },
				{ ts: 1, v: 2 }
			],
			maxGap: 1,
			want: [
				[
					[0, 1],
					[1, 2]
				]
			]
		},
		{
			name: 'breaks at a null',
			points: [
				{ ts: 0, v: 1 },
				{ ts: 1, v: null },
				{ ts: 2, v: 3 }
			],
			maxGap: 1,
			want: [[[0, 1]], [[2, 3]]]
		},
		{
			name: 'breaks at a long gap',
			points: [
				{ ts: 0, v: 1 },
				{ ts: 1, v: 2 },
				{ ts: 5, v: 3 }
			],
			maxGap: 2,
			want: [
				[
					[0, 1],
					[1, 2]
				],
				[[5, 3]]
			]
		},
		{
			name: 'only nulls',
			points: [
				{ ts: 0, v: null },
				{ ts: 1, v: null }
			],
			maxGap: 1,
			want: []
		}
	])('$name', ({ points, maxGap, want }) => {
		expect(runs(points, identity, identity, maxGap)).toEqual(want);
	});
});

describe('paths', () => {
	const run: [number, number][] = [
		[0, 10],
		[5, 2.25]
	];

	test('linePath', () => {
		expect(linePath(run)).toBe('M0.0,10.0L5.0,2.3');
	});

	test('areaPath closes down to the baseline', () => {
		expect(areaPath(run, 20)).toBe('M0.0,10.0L5.0,2.3L5.0,20L0.0,20Z');
	});
});

describe('niceMax', () => {
	test.each([
		{ v: 0, want: 1 },
		{ v: -3, want: 1 },
		{ v: 1, want: 1 },
		{ v: 1.2, want: 2 },
		{ v: 2.2, want: 2.5 },
		{ v: 3, want: 5 },
		{ v: 7, want: 10 },
		{ v: 42, want: 50 },
		{ v: 1100, want: 2000 }
	])('$v → $want', ({ v, want }) => {
		expect(niceMax(v)).toBe(want);
	});
});

describe('niceMin', () => {
	test.each([
		{ v: 0, want: 0 },
		{ v: 3, want: 0 },
		{ v: -0.4, want: -0.5 },
		{ v: -5.2, want: -10 }
	])('$v → $want', ({ v, want }) => {
		expect(niceMin(v)).toBe(want);
	});
});

describe('nearest', () => {
	const sorted = [0, 10, 20, 30];
	test.each([
		{ target: -5, want: 0 },
		{ target: 4, want: 0 },
		{ target: 6, want: 1 },
		{ target: 20, want: 2 },
		{ target: 99, want: 3 }
	])('$target → index $want', ({ target, want }) => {
		expect(nearest(sorted, target)).toBe(want);
	});

	test('one value', () => {
		expect(nearest([7], 100)).toBe(0);
	});
});

describe('typicalStep', () => {
	test('is the median gap', () => {
		const points = [0, 60, 120, 900, 960].map((ts) => ({ ts, v: 1 }));
		expect(typicalStep(points)).toBe(60);
	});

	test('is a minute with too few points', () => {
		expect(typicalStep([{ ts: 0, v: 1 }])).toBe(60_000);
	});
});

describe('timeTicks', () => {
	const at = (month: number, day: number, hour = 0, minute = 0) =>
		new Date(2026, month - 1, day, hour, minute).getTime();
	const date = (month: number, day: number) =>
		new Date(at(month, day)).toLocaleDateString(undefined, { month: 'short', day: 'numeric' });
	const time = (hour: number, minute = 0) =>
		new Date(at(1, 1, hour, minute)).toLocaleTimeString(undefined, {
			hour: 'numeric',
			minute: '2-digit'
		});

	test.each([
		{
			name: 'an hour',
			from: at(12, 4, 9, 7),
			to: at(12, 4, 10, 7),
			max: 5,
			want: [time(9, 15), time(9, 30), time(9, 45), time(10)]
		},
		{
			name: 'a day, with the date at midnight',
			from: at(12, 4, 15, 20),
			to: at(12, 5, 15, 20),
			max: 5,
			want: [time(18), date(12, 5), time(6), time(12)]
		},
		{
			name: 'a week, back from today',
			from: at(12, 1, 15),
			to: at(12, 8, 15),
			max: 5,
			want: [date(12, 2), date(12, 4), date(12, 6), date(12, 8)]
		},
		{
			name: 'a week on a phone',
			from: at(12, 1, 15),
			to: at(12, 8, 15),
			max: 3,
			want: [date(12, 2), date(12, 5), date(12, 8)]
		},
		{
			name: 'a day each for daily points',
			from: at(12, 1),
			to: at(12, 7),
			max: 8,
			want: [1, 2, 3, 4, 5, 6, 7].map((d) => date(12, d))
		},
		{
			name: 'a year, by months',
			from: at(1, 10),
			to: at(12, 20),
			max: 5,
			want: [date(3, 1), date(6, 1), date(9, 1), date(12, 1)]
		}
	])('$name', ({ from, to, max, want }) => {
		const ticks = timeTicks(from, to, max);
		expect(ticks.map((t) => t.label)).toEqual([...want]);
		expect(ticks.every((t) => t.ts >= from && t.ts <= to)).toBe(true);
	});

	test('an hour the clocks skip has no label, and no other has two', () => {
		const zone = process.env.TZ;
		process.env.TZ = 'America/New_York';
		try {
			const ticks = timeTicks(
				Date.parse('2026-03-08T06:45:00Z'),
				Date.parse('2026-03-08T07:45:00Z'),
				5
			);
			expect(ticks.map((t) => new Date(t.ts).toISOString().slice(11, 16))).toEqual([
				'06:45',
				'07:00',
				'07:15',
				'07:30',
				'07:45'
			]);
		} finally {
			if (zone === undefined) {
				delete process.env.TZ;
			} else {
				process.env.TZ = zone;
			}
		}
	});

	test('all at one time is one label', () => {
		expect(timeTicks(at(12, 4), at(12, 4), 5)).toHaveLength(1);
	});
});

describe('reading', () => {
	const minute = 60_000;
	const points = [3, 9, null, 1, 4].map((v, i) => ({ ts: i * minute, v }));

	test('says the latest, highest and lowest', () => {
		expect(reading(points, 5 * minute, minute)).toEqual({ now: 4, high: 9, low: 1 });
	});

	test('an old value is not the latest', () => {
		expect(reading(points, 60 * minute, minute).now).toBeNull();
	});

	test('nothing has no reading', () => {
		expect(reading([{ ts: 0, v: null }], 0, minute)).toEqual({ now: null, high: null, low: null });
	});
});

describe('startsLate', () => {
	const at = (ts: number) => [
		{ ts: 0, v: null },
		{ ts, v: 1 }
	];
	test.each([
		{ name: 'from the start', series: [at(5)], want: null },
		{ name: 'halfway', series: [at(60), at(50)], want: 50 },
		{ name: 'no data', series: [[]], want: null }
	])('$name', ({ series, want }) => {
		expect(
			startsLate(
				series.map((s) => [...s]),
				0,
				100
			)
		).toBe(want);
	});
});
