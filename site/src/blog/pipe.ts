import { box, card, chip, dots, ease, fade, ink, on, text, wire, type Box, type P } from './ink';
import { FULL, WRITES, flow, type Pipe } from './sim';
import { show, still } from './stage';

export const SCREENS = { fast: 6000, slow: 260, frozen: 0 } as const;
export type Screen = keyof typeof SCREENS;

const GRID = 8;

/** A program's output on its way to a browser, and what holds it up. */
export function pipe(canvas: HTMLCanvasElement) {
	let p: Pipe = { window: 0, ssh: 0, pty: 0, shown: 0, rate: 0 };
	let screen: Screen = 'fast';
	let running = true;
	let clock = 0;
	let rate = 0;
	let acks: number[] = [];
	let shownAt = 0;

	const step = (dt: number) => {
		clock += dt;
		// Small steps, so a slow frame doesn't change where it settles.
		for (let i = 0; i < 5; i++) {
			p = flow(p, SCREENS[screen], dt / 5, running ? WRITES : 0);
		}
		rate = ease(rate, p.rate, 9, dt);
		acks = acks.map((a) => a + dt / 0.8).filter((a) => a < 1);
		if (p.shown - shownAt > (screen === 'fast' ? 900 : 130)) {
			shownAt = p.shown;
			acks.push(0);
		}
	};
	const settle = () => {
		if (still.matches) {
			for (let i = 0; i < 400; i++) {
				step(0.05);
			}
			acks = [];
		}
	};
	settle();

	const redraw = show(canvas, {
		height: (w) => (w < 700 ? 498 : 300),
		step,
		draw(c, w, h) {
			dots(c, w, h);
			const small = w < 700;
			const size = 11;
			const held = {
				program: running && rate < 40,
				ssh: p.ssh >= FULL.ssh * 0.985,
				hub: p.window >= FULL.window * 0.97
			};
			const speed = (k: number) =>
				k >= 1000 ? `${(k / 1024).toFixed(1)} MiB/s` : `${Math.round(k)} KiB/s`;
			const cards = [
				{
					title: 'yes',
					side: '',
					color: held.program ? ink.red : ink.lamp,
					on: running ? 1 : 0,
					a: running ? (held.program ? 'write() blocks' : 'writing') : 'stopped by ^C',
					b: running && !held.program ? speed(rate) : ''
				},
				{
					title: 'sshd',
					side: 'host',
					color: held.ssh ? ink.amber : ink.lamp,
					on: 1,
					a: held.ssh ? 'no window left' : 'reads the pty',
					b: ''
				},
				{
					title: 'bield',
					side: 'hub',
					color: held.hub ? ink.amber : ink.lamp,
					on: 1,
					a: held.hub ? 'awaits an ack' : 'reads ssh',
					b: ''
				},
				{
					title: 'xterm',
					side: 'tab',
					color: screen === 'frozen' ? ink.track : ink.lamp,
					on: screen === 'frozen' ? 0 : 1,
					a: { fast: 'keeps up', slow: 'draws slowly', frozen: 'doesn’t draw' }[screen],
					b: ''
				}
			];
			const tanks = [
				{ name: 'pty', cap: 'a few KiB', k: p.pty / FULL.pty },
				{ name: 'ssh window', cap: '2 MiB', k: p.ssh / FULL.ssh },
				{ name: 'bield’s window', cap: '1 MiB', k: p.window / FULL.window }
			];

			const tank = (b: Box, t: (typeof tanks)[number]) => {
				const full = t.k > 0.97;
				const hue = full ? ink.amber : ink.lamp;
				box(c, b, { fill: ink.ground, stroke: full ? fade(ink.amber, 0.6) : ink.strong, r: 6 });
				const wide = small ? GRID * 4 : GRID;
				const high = small ? 2 : GRID;
				const gx = (b.w - 10) / wide;
				const gy = (b.h - 10) / high;
				const cells = wide * high;
				const lit = t.k * cells;
				for (let i = 0; i < cells; i++) {
					// It fills from the bottom, or from the left when it lies down.
					const col = small ? Math.floor(i / high) : i % wide;
					const line = small ? i % high : high - 1 - Math.floor(i / wide);
					const a = Math.min(1, Math.max(0, lit - i));
					c.fillStyle = a > 0.01 ? fade(hue, 0.25 + 0.6 * a) : 'rgb(255 255 255 / 0.035)';
					c.fillRect(b.x + 5 + col * gx + 1, b.y + 5 + line * gy + 1, gx - 2, gy - 2);
				}
			};

			if (small) {
				const cw = w - 28;
				let y = 14;
				cards.forEach((k, i) => {
					card(
						c,
						{ x: 14, y, w: cw, h: 36 },
						{ title: k.title, side: k.b || k.a, color: k.color, on: k.on }
					);
					y += 36;
					const t = tanks[i];
					if (t) {
						wire(
							c,
							[
								[34, y + 2],
								[34, y + 82]
							],
							{ color: ink.dim, dash: [3, 4], slide: clock * 14 }
						);
						text(c, t.name, 52, y + 17, { size, color: ink.muted });
						text(c, t.cap, w - 14, y + 17, { size, color: ink.faint, align: 'right' });
						tank({ x: 52, y: y + 30, w: cw - 38, h: 36 }, t);
						y += 84;
					}
				});
				text(c, 'the browser acks what it has drawn', w / 2, h - 24, {
					size: 10,
					align: 'center',
					color: ink.faint
				});
				return;
			}

			const tw = 92;
			const gap = 13;
			const cw = (w - 48 - 3 * tw - 6 * gap) / 4;
			const mid = 128;
			cards.forEach((k, i) => {
				const x = 24 + i * (cw + tw + gap * 2);
				const b = { x, y: mid - 48, w: cw, h: 96 };
				card(c, b, { title: k.title, side: k.side, color: k.color, on: k.on });
				text(c, k.a, x + 14, b.y + 56, {
					size,
					color: k.color === ink.lamp || !k.on ? ink.muted : k.color
				});
				if (k.b) {
					text(c, k.b, x + 14, b.y + 76, { size, color: ink.fg });
				}
				const t = tanks[i];
				if (t) {
					const tx = x + cw + gap;
					wire(
						c,
						[
							[x + cw, mid],
							[tx, mid]
						],
						{ color: ink.track, dash: [3, 3], slide: clock * 16 }
					);
					wire(
						c,
						[
							[tx + tw, mid],
							[tx + tw + gap, mid]
						],
						{ color: ink.track, dash: [3, 3], slide: clock * 16 }
					);
					tank({ x: tx, y: mid - 46, w: tw, h: 92 }, t);
					text(c, t.name, tx + tw / 2, mid - 66, {
						size,
						align: 'center',
						color: t.k > 0.97 ? ink.amber : ink.muted
					});
					text(c, t.cap, tx + tw / 2, mid + 62, { size, align: 'center', color: ink.faint });
				}
			});

			// What the browser drew goes back to the hub, which can then send as much again.
			const hub = 24 + 2 * (cw + tw + gap * 2) + cw / 2;
			const end = 24 + 3 * (cw + tw + gap * 2) + cw / 2;
			const back: P[] = [
				[end, mid + 48],
				[end, 238],
				[hub, 238],
				[hub, mid + 48]
			];
			wire(c, back, { color: ink.dim, dash: [3, 4] });
			for (const a of acks) {
				const [x, y] = on(back, a);
				chip(c, 'ack', x, y, ink.lamp, { a: Math.min(1, a * 8, (1 - a) * 8) });
			}
			text(c, 'what xterm has drawn', (hub + end) / 2, 262, {
				size,
				align: 'center',
				color: ink.faint
			});

			// Keys go the other way, past every buffer.
			const first = 24 + cw / 2;
			const keys: P[] = [
				[end - 24, mid - 48],
				[end - 24, 24],
				[first, 24],
				[first, mid - 48]
			];
			wire(c, keys, { color: ink.dim, dash: [3, 4] });
			c.fillStyle = ink.sheet;
			c.fillRect(w / 2 - 68, 16, 136, 16);
			text(c, 'keys, such as ^C', w / 2, 24, { size, align: 'center', color: ink.faint });
			const k = (clock - pressed) / 0.7;
			if (k > 0 && k < 1) {
				const [x, y] = on(keys, k);
				chip(c, '^C', x, y, ink.amber);
			}
		}
	});
	let pressed = -9;
	let stopping = false;

	return {
		screen(s: Screen) {
			screen = s;
			settle();
			redraw();
		},
		interrupt(done: () => void) {
			if (stopping) {
				return;
			}
			if (!running) {
				running = true;
				done();
			} else {
				pressed = clock;
				stopping = true;
				setTimeout(
					() => {
						stopping = false;
						running = false;
						settle();
						done();
						redraw();
					},
					still.matches ? 0 : 700
				);
			}
			settle();
			redraw();
		},
		get running() {
			return running;
		}
	};
}
