import { afterEach, beforeEach, describe, expect, jest, test } from 'bun:test';
import {
	buttons,
	click,
	cursorStyle,
	Gestures,
	InputQueue,
	moveTo,
	press,
	shownSize,
	Wheel,
	type GestureDetail,
	type InputEvent
} from './video.js';

/** Does what packets say, once each and in order, as bield-desktop does. */
class Machine {
	done = 0;
	did: InputEvent[] = [];
	packets: string[] = [];
	take(packet: string): string {
		this.packets.push(packet);
		const { n, e } = JSON.parse(packet) as { n: number; e: (InputEvent | 0)[] };
		expect(n).toBeLessThanOrEqual(this.done + 1);
		e.forEach((event, i) => {
			if (n + i > this.done) {
				this.done = n + i;
				if (event !== 0) this.did.push(event);
			}
		});
		return JSON.stringify({ n: this.done });
	}
}

describe('InputQueue', () => {
	let clock = 0;
	const realNow = performance.now;
	beforeEach(() => {
		jest.useFakeTimers();
		clock = 1000;
		performance.now = () => clock;
	});
	afterEach(() => {
		jest.useRealTimers();
		performance.now = realNow;
	});
	const pass = (ms: number) => {
		for (let i = 0; i < ms; i++) {
			clock++;
			jest.advanceTimersByTime(1);
		}
	};

	test('sends a key right away, and again until it is confirmed', () => {
		const sent: string[] = [];
		const q = new InputQueue();
		q.connect((p) => sent.push(p));
		q.push(['k', 97, true]);
		expect(sent).toEqual(['{"n":1,"e":[["k",97,true]]}']);
		pass(15);
		expect(sent.length).toBe(2);
		pass(30);
		expect(sent.length).toBe(3);
		pass(75);
		expect(sent.length).toBe(4);
		pass(400);
		expect(sent.length).toBe(6);
		q.confirm('{"n":1}');
		pass(1000);
		expect(sent.length).toBe(6);
		expect(q.waiting).toBe(0);
	});

	test('packets carry everything before them', () => {
		const sent: string[] = [];
		const q = new InputQueue();
		q.connect((p) => sent.push(p));
		q.push(['k', 97, true]);
		q.push(['k', 97, false]);
		expect(sent[1]).toBe('{"n":1,"e":[["k",97,true],["k",97,false]]}');
		q.confirm('{"n":1}');
		q.push(['k', 98, true]);
		expect(sent.at(-1)).toBe('{"n":2,"e":[["k",97,false],["k",98,true]]}');
		// An old answer changes nothing.
		q.confirm('{"n":1}');
		expect(q.waiting).toBe(2);
		q.close();
	});

	test('keeps moves few, and the last one', () => {
		const sent: string[] = [];
		const q = new InputQueue();
		q.connect((p) => sent.push(p));
		for (let i = 0; i <= 8; i++) {
			q.push(['m', i / 10, 0]);
			pass(1);
		}
		expect(sent).toEqual(['{"n":1,"e":[["m",0,0]]}']);
		pass(1);
		expect(sent[1]).toBe('{"n":1,"e":[0,["m",0.8,0]]}');
		// A click goes at once, after the move before it.
		q.push(['m', 0.9, 0], ...click(1));
		expect(sent[2]).toBe('{"n":1,"e":[0,0,["m",0.9,0],["b",1,true],["b",1,false]]}');
		q.close();
	});

	test('everything happens once and in order over a network that loses half', () => {
		const m = new Machine();
		const q = new InputQueue();
		let coin = 0;
		const lost = () => (coin = (coin * 1103515245 + 12345) & 0x7fffffff) % 1000 < 500;
		q.connect((p) => {
			if (lost()) return;
			setTimeout(() => {
				const answer = m.take(p);
				if (!lost()) setTimeout(() => q.confirm(answer), 40);
			}, 40);
		});
		const want: InputEvent[] = [];
		for (let i = 0; i < 400; i++) {
			const e = press(1000 + i);
			want.push(...e);
			q.push(...e);
			if (i % 20 === 0) pass(7);
		}
		pass(20_000);
		expect(m.did).toEqual(want);
		expect(q.waiting).toBe(0);
		expect(Math.max(...m.packets.map((p) => p.length))).toBeLessThan(1100);
	});

	test('what is pushed before it connects goes after', () => {
		const sent: string[] = [];
		const q = new InputQueue();
		q.push(['k', 97, true]);
		pass(500);
		q.connect((p) => sent.push(p));
		expect(sent).toEqual(['{"n":1,"e":[["k",97,true]]}']);
		q.close();
		q.push(['k', 98, true]);
		pass(500);
		expect(sent.length).toBe(1);
	});
});

test('moveTo', () => {
	const rect = { left: 100, top: 50, width: 800, height: 400 };
	expect(moveTo(500, 150, rect)).toEqual(['m', 0.5, 0.25]);
	expect(moveTo(0, 1000, rect)).toEqual(['m', 0, 1]);
	expect(moveTo(367, 50, rect)).toEqual(['m', 0.33375, 0]);
	expect(moveTo(1, 1, { left: 0, top: 0, width: 0, height: 0 })).toEqual(['m', 0, 0]);
});

test('Wheel scrolls a step at a time', () => {
	const w = new Wheel();
	const turn = (deltaX: number, deltaY: number, deltaMode = 0) =>
		w.turn({ deltaX, deltaY, deltaMode });
	expect(turn(0, 120)).toEqual([...click(5), ...click(5)]);
	// 20 were left of those.
	expect(turn(0, 30)).toEqual(click(5));
	expect(turn(0, -30)).toEqual([]);
	expect(turn(0, -30)).toEqual(click(4));
	expect(turn(3, 0, 1)).toEqual(click(7));
	// 10 were left the other way.
	expect(turn(-3, 4, 1)).toEqual([...click(6), ...click(5)]);
	expect(turn(0, 5000)).toHaveLength(20);
	expect(turn(0, 0)).toEqual([]);
});

test('shownSize', () => {
	const screen = { width: 3000, height: 2000 };
	expect(shownSize(screen, { width: 1350, height: 1200 }, true)).toEqual({
		width: 1350,
		height: 900
	});
	expect(shownSize(screen, { width: 1350, height: 1200 }, false)).toEqual(screen);
	expect(shownSize({ width: 800, height: 600 }, { width: 1600, height: 1800 }, true)).toEqual({
		width: 1600,
		height: 1200
	});
	expect(shownSize({ width: 0, height: 0 }, { width: 10, height: 10 }, true)).toEqual({
		width: 0,
		height: 0
	});
});

test('cursorStyle', () => {
	const plain = 'url("data:image/png;base64,AAAA") 10 4, default';
	expect(cursorStyle({ png: 'AAAA', x: 10, y: 4 }, 1)).toEqual([plain, plain]);
	expect(cursorStyle({ png: 'AAAA', x: 10, y: 4 }, 0.5)).toEqual([
		'image-set(url("data:image/png;base64,AAAA") 2.00x) 5 2, default',
		plain
	]);
	expect(cursorStyle({ png: 'AAAA' }, 1)[0]).toBe('url("data:image/png;base64,AAAA") 0 0, default');
});

describe('Gestures', () => {
	const move = (x: number, y: number): InputEvent => ['m', x, y];
	const at = (type: GestureDetail['type'], x: number, y: number, mx = 0, my = 0) => ({
		type,
		clientX: x,
		clientY: y,
		magnitudeX: mx,
		magnitudeY: my
	});

	test('a tap clicks, and a second one near it clicks at the same point', () => {
		const g = new Gestures();
		expect(g.turn('gesturestart', at('onetap', 10, 10), move, 0)).toEqual([
			['m', 10, 10],
			...click(buttons.left)
		]);
		expect(g.turn('gestureend', at('onetap', 10, 10), move, 5)).toEqual([]);
		expect(g.turn('gesturestart', at('onetap', 20, 15), move, 300)[0]).toEqual(['m', 10, 10]);
		expect(g.turn('gesturestart', at('onetap', 20, 15), move, 2000)[0]).toEqual(['m', 20, 15]);
	});

	test('one finger drags', () => {
		const g = new Gestures();
		expect([
			...g.turn('gesturestart', at('drag', 1, 1), move, 0),
			...g.turn('gesturemove', at('drag', 2, 2), move, 0),
			...g.turn('gestureend', at('drag', 3, 3), move, 0)
		]).toEqual([
			['m', 1, 1],
			['b', buttons.left, true],
			['m', 2, 2],
			['m', 3, 3],
			['b', buttons.left, false]
		]);
	});

	test('two fingers scroll the way they move, a step at a time', () => {
		const g = new Gestures();
		g.turn('gesturestart', at('twodrag', 5, 5), move, 0);
		expect(g.turn('gesturemove', at('twodrag', 5, 5, 0, 40), move, 0)).toEqual([['m', 5, 5]]);
		expect(g.turn('gesturemove', at('twodrag', 5, 5, 0, 110), move, 0)).toEqual([
			['m', 5, 5],
			...click(buttons.up),
			...click(buttons.up)
		]);
		expect(g.turn('gesturemove', at('twodrag', 5, 5, 0, 40), move, 0)).toEqual([
			['m', 5, 5],
			...click(buttons.down)
		]);
	});

	test('a pinch zooms with Ctrl', () => {
		const g = new Gestures();
		g.turn('gesturestart', at('pinch', 5, 5, 60, 80), move, 0);
		expect(g.turn('gesturemove', at('pinch', 5, 5, 120, 160), move, 0)).toEqual([
			['m', 5, 5],
			['k', 0xffe3, true],
			...click(buttons.up),
			['k', 0xffe3, false]
		]);
	});
});
