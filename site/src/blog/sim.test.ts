import { expect, test } from 'bun:test';
import { BEAT, FULL, flow, heard, judge, reads, type Pipe } from './sim';

test('pings go on while the replies come through DERP, five at most', () => {
	expect(heard(['direct', 'direct'])).toEqual(['direct']);
	expect(heard(['derp', 'direct', 'direct'])).toEqual(['derp', 'direct']);
	expect(heard(['derp', 'derp', 'derp', 'peer'])).toEqual(['derp', 'derp', 'derp', 'peer']);
	expect(heard(Array(9).fill('derp'))).toHaveLength(5);
});

const minutes = (n: number, v: number | null) => Array<number | null>(n * 4).fill(v);

test('a spike of a minute opens nothing, but would with a rule for each sample', () => {
	const r = judge([...minutes(10, 20), ...minutes(1, 99), ...minutes(10, 20)]);
	expect(r.alerts).toEqual([]);
	expect(r.naive).toHaveLength(1);
});

test('flapping around the limit is one alert', () => {
	const flap = Array.from({ length: 80 }, (_, i) => (i % 4 === 3 ? 86 : 99));
	const r = judge([...minutes(6, 20), ...flap, ...minutes(8, 20)]);
	expect(r.naive.length).toBeGreaterThan(15);
	expect(r.alerts).toHaveLength(1);
	expect(r.alerts[0]!.to).toBeDefined();
});

test('an alert ends when the average was first under the limit, a minute later', () => {
	const r = judge([...minutes(10, 99), ...minutes(5, 0)]);
	const [a] = r.alerts;
	expect(r.average[a!.to!]!).toBeLessThan(90);
	expect(r.average[a!.to! - 1]!).toBeGreaterThanOrEqual(90);
});

test('an alert stays open while nothing is heard, and resolves once there is news', () => {
	const silent = judge([...minutes(10, 99), ...minutes(20, null)]);
	expect(silent.alerts).toHaveLength(1);
	expect(silent.alerts[0]!.to).toBeUndefined();
	const back = judge([...minutes(10, 99), ...minutes(20, null), ...minutes(6, 10)]);
	expect(back.alerts).toHaveLength(1);
	expect(back.alerts[0]!.to! * BEAT).toBeGreaterThanOrEqual(30 * 60);
});

test('a longer range reads fewer rows than a day of samples has', () => {
	expect(reads('24 hours')).toMatchObject({ tier: '5 min', rows: 288, raw: 2880 });
	expect(reads('90 days')).toMatchObject({ tier: '1 hour', rows: 2160, raw: 259_200 });
});

test('a screen that stops fills each buffer in turn, and then the program waits', () => {
	let p: Pipe = { window: 0, ssh: 0, pty: 0, shown: 0, rate: 0 };
	for (let i = 0; i < 100; i++) {
		p = flow(p, 5000, 0.05);
	}
	expect(p.window).toBeLessThan(FULL.window / 2);
	expect(p.rate).toBeGreaterThan(1000);
	for (let i = 0; i < 200; i++) {
		p = flow(p, 0, 0.05);
	}
	expect(p).toMatchObject({ window: FULL.window, ssh: FULL.ssh, pty: FULL.pty });
	expect(p.rate).toBeCloseTo(0);
});
