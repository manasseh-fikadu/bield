import { box, dots, ease, fade, ink, lerp, smooth, text } from './ink';
import { wave } from './seed';
import { show, still } from './stage';

/** Samples that arrive in a second here. In Bield, one does every 30 seconds. */
const RATE = 15;
const FOLD = 10;
const HOUR = 120;
/** Seconds a finished bucket takes to land on the track below. */
const FALL = 0.75;

const cpu = (i: number) =>
	0.06 +
	0.5 * wave(i / 130, 1) ** 2 +
	0.36 * wave(i / 23, 2) ** 2.4 +
	0.3 * wave(i / 1.3, 3) * wave(i / 31, 4);
const cache = new Map<string, number>();
const mean = (from: number, n: number) => {
	const key = `${from}/${n}`;
	let m = cache.get(key);
	if (m === undefined) {
		m = 0;
		for (let i = 0; i < n; i++) {
			m += cpu(from + i) / n;
		}
		cache.set(key, m);
	}
	return m;
};

/** Samples as they're folded into buckets of five minutes, and those into hours. */
export function tiers(canvas: HTMLCanvasElement) {
	let n = 6000 + 7;
	let read: 'raw' | '5 min' | '1 hour' = '1 hour';
	const lit = { raw: 0, '5 min': 0, '1 hour': 1 };

	const redraw = show(canvas, {
		height: (w) => (w < 620 ? 378 : 372),
		step(dt) {
			n += dt * RATE;
			for (const k of ['raw', '5 min', '1 hour'] as const) {
				lit[k] = still.matches ? Number(k === read) : ease(lit[k], Number(k === read), 7, dt);
			}
			if (cache.size > 4000) {
				cache.clear();
			}
		},
		draw(c, w, h) {
			const small = w < 620;
			const size = small ? 10 : 11;
			dots(c, w, h);
			const x0 = small ? 14 : 190;
			const x1 = w - (small ? 14 : 28);
			const row = (h - 24) / 3;
			const tall = small ? 62 : 74;
			const widths = [small ? 4 : 5, small ? 11 : 15, small ? 26 : 40] as const;
			const each = [1, FOLD, HOUR] as const;
			const names = ['raw', '5 min', '1 hour'] as const;
			const kept = ['a row every 30 s', 'averages of 5 minutes', 'averages of an hour'];
			const life = ['kept 48 hours', 'kept 14 days', 'kept up to 90 days'];
			const base = (k: number) => 24 + row * k + row - (small ? 16 : 24);
			// The x of the right edge of a bar, which has to be over before it stands.
			const edge = (k: 0 | 1 | 2, i: number) => x1 - (n / each[k] - (i + 1)) * widths[k];

			names.forEach((name, at) => {
				const k = at as 0 | 1 | 2;
				const y = base(k);
				const on = lit[name];
				if (on > 0.02) {
					box(
						c,
						{
							x: small ? 5 : 14,
							y: y - tall - (small ? 24 : 12),
							w: w - (small ? 10 : 28),
							h: tall + (small ? 34 : 26)
						},
						{ fill: fade(ink.lamp, 0.045 * on), stroke: fade(ink.lamp, 0.4 * on) }
					);
				}
				if (small) {
					text(c, name, x0, y - tall - 10, { size: 11, color: ink.fg, weight: 500 });
					text(c, life[k]!, x1, y - tall - 10, { size, color: ink.faint, align: 'right' });
				} else {
					text(c, name === 'raw' ? 'raw samples' : name, 30, y - tall + 12, {
						size: 13,
						color: ink.fg,
						weight: 500
					});
					text(c, kept[k]!, 30, y - tall + 34, { size, color: ink.muted });
					text(c, life[k]!, 30, y - tall + 52, { size, color: ink.faint });
				}
				c.fillStyle = ink.strong;
				c.fillRect(x0, y, x1 - x0, 1);

				const step = widths[k];
				const newest = Math.floor(n / each[k]) - 1;
				const many = Math.ceil((x1 - x0) / step) + 1;
				for (let i = newest; i > newest - many; i--) {
					const right = edge(k, i);
					if (right - step < x0) {
						break;
					}
					const age = (n - (i + 1) * each[k]) / RATE;
					// A bucket shows up once it has landed.
					if (k && age < FALL) {
						continue;
					}
					const v = k ? mean(i * each[k], each[k]) : cpu(i);
					const a = smooth(x0, x0 + 50, right) * (0.36 + 0.5 * on);
					const next = k < 2 ? each[(k + 1) as 1 | 2] / each[k] : 0;
					const odd = next ? Math.floor(i / next) % 2 : 0;
					const flash = k ? Math.max(0, 1 - (age - FALL) / 0.7) : 0;
					c.fillStyle = fade(ink.lamp, Math.min(1, a * (odd ? 0.62 : 1) + flash * 0.5));
					const bh = Math.max(1.5, v * tall);
					c.fillRect(right - step + 1, y - bh, step - 1, bh);
				}
			});

			// The bucket that's on its way down.
			for (const k of [1, 2] as const) {
				const i = Math.floor(n / each[k]) - 1;
				const age = (n - (i + 1) * each[k]) / RATE;
				if (age >= FALL || still.matches) {
					continue;
				}
				const t = smooth(0, FALL, age);
				const v = mean(i * each[k], each[k]);
				const up = (k - 1) as 0 | 1;
				const ratio = each[k] / each[up];
				const wide = widths[up] * ratio;
				const fromRight = edge(up, (i + 1) * ratio - 1);
				const bw = lerp(wide, widths[k], t);
				const right = lerp(fromRight, edge(k, i), t);
				const y = lerp(base(up), base(k), t);
				const bh = v * tall;
				c.fillStyle = fade(ink.amber, 0.2);
				c.strokeStyle = ink.amber;
				c.lineWidth = 1;
				c.beginPath();
				c.rect(right - bw + 0.5, y - bh + 0.5, bw - 1, bh - 1);
				c.fill();
				c.stroke();
			}
		}
	});
	return (tier: typeof read) => {
		read = tier;
		redraw();
	};
}
