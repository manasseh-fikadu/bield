import { clamp, dots, fade, ink, text, wire, type P } from './ink';
import { wave, hash } from './seed';
import { judge, type Reading, type Span } from './sim';
import { show, spot, still } from './stage';

/** 90 minutes, with a sample every 15 seconds. */
const N = 360;
const LIMIT = 90;
type Samples = (number | null)[];

const make = (f: (minute: number, i: number) => number | null): Samples =>
	Array.from({ length: N }, (_, i) => {
		const v = f(i / 4, i);
		return v === null ? null : clamp(v, 0, 100);
	});
const calm = (i: number) => 16 + wave(i / 14, 1) * 20 + wave(i / 3, 2) * 9;

export const PRESETS = {
	backup: () =>
		make((m, i) =>
			m > 21 && m < 23.4 ? 96 + hash(i) * 4 : m > 55 && m < 57.6 ? 95 + hash(i) * 5 : calm(i)
		),
	flapping: () =>
		make((m, i) =>
			m > 16 && m < 66
				? 95 + 4 * Math.sin(i * 0.6) - (hash(i, 4) < 0.2 ? 13 : 0) + hash(i, 5) * 3
				: calm(i)
		),
	silent: () =>
		make((m, i) => (m > 34 && m < 58 ? null : m > 12 && m < 40 ? 96 + hash(i) * 4 : calm(i)))
} as const;
export type Preset = keyof typeof PRESETS;

/** A chart of a CPU that people draw on, and the alerts that come of it. */
export function signal(canvas: HTMLCanvasElement, tell: (r: Reading, mine: boolean) => void) {
	let samples: Samples = PRESETS.flapping();
	let r = judge(samples, LIMIT);
	let shown = still.matches ? 1 : 0;
	let erase = false;
	let drawn: { i: number; v: number } | null = null;
	let pointer: { x: number; y: number } | null = null;

	const geometry = (w: number) => {
		const small = w < 620;
		const x0 = small ? 14 : 30;
		const x1 = w - (small ? 40 : 62);
		const top = 28;
		const bottom = small ? 214 : 252;
		return {
			small,
			x0,
			x1,
			top,
			bottom,
			x: (i: number) => x0 + ((x1 - x0) * i) / (N - 1),
			y: (v: number) => bottom - ((bottom - top) * v) / 100,
			lanes: [bottom + 40, bottom + 94] as const
		};
	};

	const redraw = show(canvas, {
		height: (w) => (w < 620 ? 348 : 388),
		step(dt) {
			shown = still.matches ? 1 : Math.min(1, shown + dt * (0.32 + shown * 0.5));
		},
		draw(c, w, h) {
			const g = geometry(w);
			const size = g.small ? 10 : 11;
			dots(c, w, h);
			const upTo = Math.floor(shown * (N - 1));

			for (const v of [0, 50, 100]) {
				c.fillStyle = ink.line;
				c.fillRect(g.x0, Math.round(g.y(v)), g.x1 - g.x0, 1);
				text(c, `${v}%`, g.x1 + 10, g.y(v), { size, color: ink.faint });
			}
			for (let m = 0; m <= 90; m += g.small ? 30 : 15) {
				text(c, m === 90 ? '90 min' : `${m}`, g.x(Math.min(N - 1, m * 4)), g.bottom + 14, {
					size,
					align: m === 0 ? 'left' : m === 90 ? 'right' : 'center',
					color: ink.track
				});
			}

			// Where nothing was heard for more than 90 seconds, no one knows.
			c.save();
			c.beginPath();
			let any = false;
			for (let i = 0; i <= upTo; i++) {
				if (!r.fresh[i]) {
					c.rect(g.x(i), g.top, g.x(1) - g.x(0) + 0.5, g.lanes[1] + 22 - g.top);
					any = true;
				}
			}
			if (any) {
				c.clip();
				c.strokeStyle = fade(ink.muted, 0.13);
				c.lineWidth = 1;
				c.beginPath();
				for (let x = -h; x < w; x += 7) {
					c.moveTo(x, h);
					c.lineTo(x + h, 0);
				}
				c.stroke();
			}
			c.restore();

			const run = (values: Samples, each: (p: P[]) => void) => {
				let p: P[] = [];
				for (let i = 0; i <= upTo; i++) {
					const v = values[i];
					if (v === null || v === undefined) {
						if (p.length > 1) {
							each(p);
						}
						p = [];
					} else {
						p.push([g.x(i), g.y(v)]);
					}
				}
				if (p.length > 1) {
					each(p);
				}
			};
			const trace = (p: P[]) => {
				c.beginPath();
				p.forEach(([x, y], i) => (i ? c.lineTo(x, y) : c.moveTo(x, y)));
			};

			run(samples, (p) => {
				trace(p);
				c.strokeStyle = fade(ink.lamp, 0.5);
				c.lineWidth = 1;
				c.lineJoin = 'round';
				c.stroke();
				c.lineTo(p[p.length - 1]![0], g.bottom);
				c.lineTo(p[0]![0], g.bottom);
				const fill = c.createLinearGradient(0, g.top, 0, g.bottom);
				fill.addColorStop(0, fade(ink.lamp, 0.17));
				fill.addColorStop(1, fade(ink.lamp, 0.01));
				c.fillStyle = fill;
				c.fill();
			});
			// The part over the limit, in amber.
			c.save();
			c.beginPath();
			c.rect(g.x0, g.top - 4, g.x1 - g.x0, g.y(LIMIT) - g.top + 4);
			c.clip();
			run(samples, (p) => {
				trace(p);
				c.strokeStyle = fade(ink.amber, 0.85);
				c.stroke();
			});
			c.restore();

			wire(
				c,
				[
					[g.x0, g.y(LIMIT)],
					[g.x1, g.y(LIMIT)]
				],
				{ color: fade(ink.amber, 0.7), dash: [4, 4] }
			);
			text(c, `${LIMIT}%`, g.x1 + 10, g.y(LIMIT) + 3, { size, color: ink.amber });

			run(r.average, (p) => {
				trace(p);
				c.strokeStyle = ink.ground;
				c.lineWidth = 5;
				c.stroke();
				c.strokeStyle = ink.fg;
				c.lineWidth = 2;
				c.stroke();
			});

			const lane = (y: number, name: string, spans: Span[], hue: string) => {
				const n = spans.filter((s) => s.from <= upTo).length;
				text(c, name, g.x0, y - 1, { size, color: ink.muted });
				text(c, `${n} ${n === 1 ? 'alert' : 'alerts'}`, g.x1, y - 1, {
					size,
					color: n ? hue : ink.faint,
					align: 'right',
					weight: 500
				});
				c.fillStyle = ink.raised;
				c.beginPath();
				c.roundRect(g.x0, y + 12, g.x1 - g.x0, 14, 3);
				c.fill();
				for (const s of spans) {
					if (s.from <= upTo) {
						const a = g.x(s.from);
						const b = Math.max(a + 2.5, g.x(Math.min(s.to ?? N - 1, upTo)));
						c.fillStyle = fade(hue, 0.3);
						c.beginPath();
						c.roundRect(a, y + 12, b - a, 14, Math.min(3, (b - a) / 2));
						c.fill();
						c.fillStyle = hue;
						c.fillRect(a, y + 12, 2, 14);
					}
				}
			};
			lane(
				g.lanes[0],
				g.small ? 'a rule on each sample' : 'a rule that looks at each sample',
				r.naive,
				ink.red
			);
			lane(g.lanes[1], 'bield', r.alerts, ink.amber);

			if (
				pointer &&
				pointer.x > g.x0 &&
				pointer.x < g.x1 &&
				pointer.y < g.bottom + 6 &&
				shown === 1
			) {
				c.beginPath();
				c.arc(pointer.x, pointer.y, erase ? 11 : 4.5, 0, Math.PI * 2);
				c.strokeStyle = erase ? ink.muted : ink.fg;
				c.lineWidth = 1.25;
				c.stroke();
			}
		}
	});

	const put = (e: PointerEvent) => {
		const g = geometry(canvas.clientWidth);
		const p = spot(canvas, e);
		const i = Math.round(clamp((p.x - g.x0) / (g.x1 - g.x0)) * (N - 1));
		const v = clamp(((g.bottom - p.y) / (g.bottom - g.top)) * 100, 0, 100);
		const from = drawn ?? { i, v };
		const [a, b] = [Math.min(from.i, i), Math.max(from.i, i)];
		for (let k = a - (erase ? 3 : 0); k <= b + (erase ? 3 : 0); k++) {
			if (k >= 0 && k < N) {
				const t = i === from.i ? 1 : (k - from.i) / (i - from.i);
				samples[k] = erase
					? null
					: clamp(from.v + (v - from.v) * t + (hash(k, 8) - 0.5) * 2, 0, 100);
			}
		}
		drawn = { i, v };
		r = judge(samples, LIMIT);
		tell(r, true);
	};
	const onChart = (e: { clientX: number; clientY: number }) =>
		spot(canvas, e).y < geometry(canvas.clientWidth).bottom + 6;
	// A finger on the chart draws. Below it, the page still scrolls.
	canvas.addEventListener(
		'touchstart',
		(e) => e.touches.length === 1 && onChart(e.touches[0]!) && e.preventDefault(),
		{ passive: false }
	);
	canvas.addEventListener('pointerdown', (e) => {
		if (onChart(e)) {
			canvas.setPointerCapture(e.pointerId);
			shown = 1;
			drawn = null;
			put(e);
			redraw();
		}
	});
	canvas.addEventListener('pointermove', (e) => {
		pointer = spot(canvas, e);
		if (drawn) {
			put(e);
		}
		redraw();
	});
	for (const type of ['pointerup', 'pointercancel', 'pointerleave'] as const) {
		canvas.addEventListener(type, () => {
			if (type === 'pointerleave') {
				pointer = null;
			}
			drawn = null;
			redraw();
		});
	}
	tell(r, false);
	return {
		preset(p: Preset) {
			samples = PRESETS[p]();
			r = judge(samples, LIMIT);
			shown = still.matches ? 1 : 0;
			tell(r, false);
			redraw();
		},
		erase(on: boolean) {
			erase = on;
		}
	};
}
