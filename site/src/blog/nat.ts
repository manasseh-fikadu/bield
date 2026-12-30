import {
	box,
	card,
	chip,
	dots,
	ease,
	fade,
	ink,
	lamp,
	on,
	packet,
	part,
	smooth,
	trail,
	text,
	wire,
	type Box,
	type P
} from './ink';
import { show, still } from './stage';

export const STEPS = ['relay', 'endpoints', 'punch', 'direct', 'idle'] as const;
export type Step = (typeof STEPS)[number];
const LENGTH: Record<Step, number> = {
	relay: 4.8,
	endpoints: 5.6,
	punch: 7.4,
	direct: 4.8,
	idle: 7
};
/** What a step looks like when nothing moves. */
const REST: Record<Step, number> = {
	relay: 1.2,
	endpoints: 1.3,
	punch: 2.1,
	direct: 1.4,
	idle: 2.2
};

const HERE = '203.0.113.7:41641';
const THERE = '198.51.100.24:52811';

/** Two machines behind NATs finding a way to each other. */
export function nat(canvas: HTMLCanvasElement, done: () => void) {
	let t = 0;
	let clock = 0;
	let step: Step = 'relay';
	let hard = false;
	let lineUp = 0;
	let frozen = false;

	const layout = (w: number) => {
		if (w < 700) {
			const cw = Math.min(236, w - 116);
			const x = 16;
			const mid = x + cw / 2 - 40;
			const boxes = {
				bield: { x, y: 16, w: cw, h: 36 },
				a: { x, y: 92, w: cw, h: 124 },
				b: { x, y: 300, w: cw, h: 124 },
				mac: { x, y: 464, w: cw, h: 36 },
				derp: { x: w - 80, y: 224, w: 68, h: 68 }
			};
			const lane = x + cw - 26;
			const rx = boxes.derp.x + 34;
			return {
				tall: true,
				...boxes,
				relay: [
					[lane, 52],
					[lane, 128],
					[lane, 150],
					[rx, 150],
					[rx, 258],
					[rx, 366],
					[lane, 366],
					[lane, 464]
				] as P[],
				direct: [
					[mid, 52],
					[mid, 92],
					[mid, 216],
					[mid, 300],
					[mid, 424],
					[mid, 464]
				] as P[],
				// Where a packet meets the other router.
				wallA: 0.5,
				wallB: 0.5
			};
		}
		const cw = Math.min(182, w * 0.2);
		const ends = Math.min(140, w * 0.152);
		const top = 176;
		const a = { x: 24 + ends + 42, y: top, w: cw, h: 138 };
		const b = { x: w - 24 - ends - 42 - cw, y: top, w: cw, h: 138 };
		const derp = { x: w / 2 - 82, y: 30, w: 164, h: 62 };
		const low = top + 107;
		const high = top + 58;
		return {
			tall: false,
			bield: { x: 24, y: top + 26, w: ends, h: 104 },
			a,
			b,
			derp,
			mac: { x: w - 24 - ends, y: top + 26, w: ends, h: 104 },
			relay: [
				[24 + ends, high],
				[a.x, high],
				[a.x + cw, high],
				[a.x + cw + 34, high],
				[a.x + cw + 34, 61],
				[w / 2, 61],
				[b.x - 34, 61],
				[b.x - 34, high],
				[b.x, high],
				[w - 24 - ends, high]
			] as P[],
			direct: [
				[24 + ends, low],
				[a.x, low],
				[a.x + cw, low],
				[b.x, low],
				[b.x + cw, low],
				[w - 24 - ends, low]
			] as P[]
		};
	};

	const redraw = show(canvas, {
		height: (w) => (w < 700 ? 516 : 356),
		step(dt) {
			if (frozen && !still.matches) {
				return;
			}
			clock += dt;
			t += dt;
			if (t > LENGTH[step]) {
				t = 0;
				done();
			}
			const now = still.matches ? REST[step] : t;
			const up = !hard && (step === 'direct' || (step === 'idle' && (now < 1 || now > 5.1)));
			lineUp = still.matches ? Number(up) : ease(lineUp, Number(up), 6, dt);
		},
		draw(c, w, h) {
			const l = layout(w);
			const now = still.matches ? REST[step] : t;
			dots(c, w, h);
			const small = l.tall;
			const size = small ? 10 : 11;

			const mapped = {
				a: step === 'punch' ? smooth(0.75, 1, now) : step === 'direct' || step === 'idle' ? 1 : 0,
				b: step === 'punch' ? smooth(2.65, 2.9, now) : step === 'direct' || step === 'idle' ? 1 : 0
			};
			const drop = { a: 0, b: 0 };
			if (step === 'punch') {
				drop.b = smooth(1.9, 2, now) * smooth(2.7, 2.5, now);
				if (hard) {
					drop.a = smooth(4, 4.1, now) * smooth(4.9, 4.7, now);
					drop.b = Math.max(drop.b, smooth(6.2, 6.3, now) * smooth(7.3, 7.1, now));
				}
			}

			wire(c, l.relay, {
				color: fade(ink.blue, 0.45 - 0.2 * lineUp),
				dash: [3, 4],
				slide: clock * 8
			});
			wire(c, l.direct, { color: ink.dim, dash: [2, 5] });
			if (lineUp > 0.01) {
				wire(c, l.direct, { color: fade(ink.lamp, 0.9 * lineUp), width: 1.75 });
				for (let i = 0; i < 9; i++) {
					const u = (clock * 0.22 + i / 9) % 1;
					lamp(c, ...on(l.direct, i % 2 ? u : 1 - u), ink.lamp, lineUp, 2.2);
				}
			}

			const end = (b: Box, name: string, addr: string, color: string) => {
				card(c, b, { title: name, color });
				if (b.h > 40) {
					text(c, addr, b.x + 14, b.y + 56, { size, color: ink.muted });
					text(c, 'udp :41641', b.x + 14, b.y + 77, { size, color: ink.faint });
				} else {
					text(c, addr, b.x + b.w - 12, b.y + 18, { size, color: ink.faint, align: 'right' });
				}
			};
			const table = (
				b: Box,
				addr: string,
				on2: number,
				port: string,
				peer: string,
				bad: number,
				odd = false
			) => {
				card(c, b, {
					title: 'nat',
					side: addr,
					color: bad > 0.05 ? ink.red : ink.lamp,
					on: bad > 0.05 ? bad : 0.4,
					edge: bad > 0.05 ? fade(ink.red, 0.35 + 0.65 * bad) : undefined
				});
				const row = (y: number, a: string, z: string, k: number, color: string) => {
					const r = { x: b.x + 8, y: y - 19, w: b.w - 16, h: 38 };
					box(
						c,
						r,
						k > 0.02
							? { fill: fade(color, 0.09 * k), stroke: fade(color, 0.15 + 0.4 * k), r: 5 }
							: { stroke: ink.line, r: 5, dash: [3, 3] }
					);
					if (k > 0.02) {
						text(c, a, r.x + 9, y - 8, { size, color: fade(ink.fg, k) });
						text(c, z, r.x + 9, y + 8, { size, color: fade(color, k) });
					} else {
						text(c, 'no mapping yet', r.x + 9, y, { size, color: ink.track });
					}
				};
				const first = b.y + (small ? 58 : 58);
				row(first, 'tcp out', '→ derp:443', 1, ink.blue);
				row(first + (small ? 44 : 49), `udp ${port}`, `→ ${peer}`, on2, odd ? ink.red : ink.lamp);
			};
			const moving: (() => void)[] = [];
			const S = (p: P[], from: number, takes: number, s: string, color: string) => {
				const k = (now - from) / takes;
				trail(c, p, k, color);
				moving.push(() => packet(c, p, k, s, color, size));
			};
			const lost = (p: P[], k: number, s: string) => {
				if (k > 0) {
					moving.push(() => chip(c, s, ...on(p, wall), ink.red, { a: k, size, strike: true }));
				}
			};
			const back = [...l.relay].reverse();
			const home = [...l.direct].reverse();
			const wall = small ? 0.62 : 0.64;

			if (step === 'relay' || (hard && (step === 'direct' || step === 'idle'))) {
				S(l.relay, 0.2, 2, 'ping', ink.blue);
				S(back, 2.4, 2, 'pong', ink.blue);
			} else if (step === 'endpoints') {
				S(l.relay, 0.2, 2.3, small ? HERE : `try ${HERE}`, ink.blue);
				S(back, 2.9, 2.3, small ? THERE : `try ${THERE}`, ink.blue);
			} else if (step === 'punch') {
				S(part(l.direct, 0, wall), 0.2, 1.8, 'udp ping', ink.amber);
				lost(l.direct, drop.b, 'udp ping');
				if (hard) {
					S(part(home, 0, wall), 2.2, 1.9, 'from :61007', ink.lamp);
					lost(home, drop.a, 'from :61007');
					S(part(l.direct, 0, wall), 4.5, 1.8, 'to :52811', ink.amber);
				} else {
					S(home, 2.2, 1.7, 'udp ping', ink.lamp);
					S(l.direct, 4, 1.5, 'pong', ink.amber);
					S(l.direct, 4.5, 1.5, 'udp ping', ink.amber);
					S(home, 5.8, 1.5, 'pong', ink.lamp);
				}
			} else if (step === 'idle') {
				S(l.relay, 1.2, 1.5, 'ping', ink.blue);
				S(back, 2.8, 1.5, 'pong', ink.blue);
				S(l.direct, 3.2, 1, 'udp ping', ink.lamp);
				S(home, 4.2, 1, 'pong', ink.lamp);
			}

			table(l.a, '203.0.113.7', mapped.a, ':41641', THERE, drop.a);
			table(l.b, '198.51.100.24', mapped.b, hard ? ':61007' : ':52811', HERE, drop.b, hard);

			// The words of a packet go over the routers, and its trail under them.
			moving.forEach((draw) => draw());
			end(l.bield, 'bield', '192.168.1.10', ink.amber);
			end(l.mac, 'macbook', '10.0.0.5', ink.lamp);

			card(
				c,
				l.derp,
				small
					? { title: 'derp', color: ink.blue }
					: { title: 'derp nyc', side: 'tcp 443', color: ink.blue }
			);
			if (small) {
				text(c, 'tcp 443', l.derp.x + 12, l.derp.y + 51, { size: 10, color: ink.faint });
			} else {
				text(c, 'sees only ciphertext', w / 2, l.derp.y + 49, {
					size: 11,
					color: ink.faint,
					align: 'center'
				});
			}
		}
	});
	return {
		go(s: Step) {
			step = s;
			t = 0;
			redraw();
		},
		freeze(on2: boolean) {
			frozen = on2;
		},
		hard(on2: boolean) {
			hard = on2;
			t = 0;
			redraw();
		}
	};
}
