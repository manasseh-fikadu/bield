import { clamp, dots, ease, fade, ink, lamp, smooth, text, wire } from './ink';
import { hash } from './seed';
import { BEAT, STALE } from './sim';
import { show, spot, still } from './stage';

/** How much faster than real time it runs. */
const FAST = 9;

export type Trouble = 'none' | 'agent' | 'power';
interface Row {
	name: string;
	cpu: number;
	/** When it sent each heartbeat, and what the CPU was. */
	beats: { at: number; cpu: number }[];
	next: number;
	trouble: Trouble;
	/** When the power went, and since when Tailscale says it's offline. */
	cut: number;
	offline: boolean;
	alarm: number;
}

/** Each machine's heartbeats, and the deadline that each of them moves on. */
export function beats(
	canvas: HTMLCanvasElement,
	tell: (rows: { name: string; trouble: Trouble }[]) => void
) {
	let now = 0;
	const rows: Row[] = [
		['nas', 0.5],
		['homelab', 0.72],
		['vps-fra', 0.36],
		['pi-garage', 0.44]
	].map(([name, cpu], i) => ({
		name: name as string,
		cpu: cpu as number,
		beats: [],
		next: -200 + i * 3.9,
		trouble: 'none',
		cut: 0,
		offline: false,
		alarm: 0
	}));

	const step = (dt: number) => {
		now += dt * FAST;
		for (const r of rows) {
			while (r.next <= now) {
				if (r.trouble === 'none') {
					r.beats.push({
						at: r.next,
						cpu: clamp(r.cpu + (hash(r.next, r.cpu) - 0.5) * 0.5, 0.04, 1)
					});
				}
				// The script measures for a moment first, so it isn't exactly 15 seconds.
				r.next += BEAT + hash(r.next, 3) * 0.8;
			}
			r.beats = r.beats.filter((b) => now - b.at < 260);
			// Tailscale takes a while to say that a machine is gone.
			r.offline = r.trouble === 'power' && now - r.cut > 40;
			r.alarm = ease(r.alarm, Number(silent(r)), 7, dt);
		}
	};
	const age = (r: Row) => now - (r.beats[r.beats.length - 1]?.at ?? now - 999);
	const silent = (r: Row) => age(r) > STALE && !r.offline;
	step(0.001);

	const geometry = (w: number) => {
		const small = w < 620;
		const x0 = small ? 14 : 148;
		const x1 = small ? w - 14 : w - 206;
		// 100 seconds of past, and as much future as the deadline needs.
		const past = small ? 80 : 110;
		const sec = (x1 - x0) / (past + STALE + 6);
		return { small, x0, x1, sec, nowX: x0 + past * sec, top: 54, row: small ? 88 : 72 };
	};

	const redraw = show(canvas, {
		height: (w) => (w < 620 ? 54 + 4 * 88 + 14 : 54 + 4 * 72 + 14),
		step,
		draw(c, w, h) {
			const g = geometry(w);
			dots(c, w, h);
			const size = g.small ? 10 : 11;
			text(c, 'now', g.nowX, 22, { size, align: 'center', color: ink.fg });
			text(c, 'heartbeats', (g.x0 + g.nowX) / 2, 22, { size, align: 'center', color: ink.faint });
			text(c, g.small ? 'deadline' : 'until the deadline', g.nowX + (g.x1 - g.nowX) / 2 + 8, 22, {
				size,
				align: 'center',
				color: ink.faint
			});
			for (let s = -100; s <= 90; s += 30) {
				const x = g.nowX + (s + 10) * g.sec;
				if (s !== -10 && x > g.x0 && x < g.x1) {
					c.fillStyle = ink.line;
					c.fillRect(x, 38, 1, 5);
				}
			}

			rows.forEach((r, i) => {
				const y = g.top + g.row * i;
				const lane = { y: y + (g.small ? 24 : 8), h: 40 };
				const base = lane.y + lane.h;
				const quiet = age(r);
				const left = STALE - quiet;
				const bad = r.alarm;
				const off = r.offline;
				const hue = off ? ink.track : bad > 0.5 ? ink.amber : ink.lamp;
				if (i) {
					c.fillStyle = ink.line;
					c.fillRect(g.small ? 14 : 24, y - 6, w - (g.small ? 28 : 48), 1);
				}

				const ty = g.small ? y + 10 : lane.y + lane.h / 2;
				lamp(c, g.small ? 20 : 30, ty, hue, off ? 0 : 1);
				text(c, r.name, g.small ? 33 : 44, ty, {
					size: g.small ? 12 : 13,
					color: ink.fg,
					weight: 500
				});

				c.fillStyle = ink.line;
				c.fillRect(g.x0, base, g.x1 - g.x0, 1);

				// What's left before the report is too old.
				if (left > 0 && !off) {
					const end = g.nowX + left * g.sec;
					const grad = c.createLinearGradient(g.nowX, 0, end, 0);
					const warn = smooth(45, 5, left);
					grad.addColorStop(0, fade(warn > 0.5 ? ink.amber : ink.lamp, 0.02));
					grad.addColorStop(1, fade(warn > 0.5 ? ink.amber : ink.lamp, 0.12 + 0.12 * warn));
					c.fillStyle = grad;
					c.fillRect(g.nowX, lane.y + 6, end - g.nowX, lane.h - 6);
					c.fillStyle = warn > 0.5 ? ink.amber : fade(ink.lamp, 0.8);
					c.fillRect(end - 0.75, lane.y + 1, 1.5, lane.h - 1);
					c.beginPath();
					c.moveTo(end, lane.y + 1);
					c.lineTo(end - 9, lane.y + 5.5);
					c.lineTo(end, lane.y + 10);
					c.fill();
				}

				for (const b of r.beats) {
					const x = g.nowX - (now - b.at) * g.sec;
					if (x < g.x0) {
						continue;
					}
					const old = now - b.at;
					const fresh = Math.exp(-old * 0.13);
					const a = smooth(g.x0, g.x0 + 40, x) * (0.5 + 0.5 * fresh);
					const tall = 5 + b.cpu * (lane.h - 8);
					const bw = Math.max(3, 6 * g.sec);
					c.fillStyle = fade(ink.lamp, a);
					c.beginPath();
					c.roundRect(x - bw / 2, base - tall, bw, tall, [2, 2, 0, 0]);
					c.fill();
					if (old < 6) {
						c.strokeStyle = fade(ink.lamp, 0.5 * (1 - old / 6));
						c.lineWidth = 1;
						c.beginPath();
						c.roundRect(x - bw / 2 - old, base - tall - old, bw + old * 2, tall + old, 3);
						c.stroke();
					}
				}

				if (bad > 0.02) {
					const from = Math.max(g.x0, g.nowX - (quiet - STALE) * g.sec);
					c.fillStyle = fade(ink.amber, 0.14 * bad);
					c.fillRect(from, lane.y + 6, g.nowX - from, lane.h - 6);
					c.fillStyle = fade(ink.amber, bad);
					c.fillRect(from, lane.y + 6, 1.5, lane.h - 6);
				}

				const words: [string, string, string] = off
					? ['offline', 'says Tailscale', ink.muted]
					: bad > 0.5
						? ['agent went silent', `${Math.floor(quiet)} s, but it’s online`, ink.amber]
						: quiet > BEAT + 4
							? ['waiting', `${Math.max(0, Math.ceil(left))} s left`, ink.fg]
							: [
									'reporting',
									`cpu ${Math.round((r.beats[r.beats.length - 1]?.cpu ?? 0) * 100)}% · ${Math.floor(quiet)} s ago`,
									ink.fg
								];
				if (g.small) {
					text(c, words[0], w - 14, y + 10, { size: 11, color: words[2], align: 'right' });
				} else {
					text(c, words[0], g.x1 + 20, lane.y + 13, { size: 12, color: words[2], weight: 500 });
					text(c, words[1], g.x1 + 20, lane.y + 31, { size: 11, color: ink.faint });
				}
			});
			wire(
				c,
				[
					[g.nowX, 36],
					[g.nowX, h - 12]
				],
				{ color: fade(ink.fg, 0.55) }
			);
		}
	});

	const report = () => tell(rows.map(({ name, trouble }) => ({ name, trouble })));
	const set = (i: number, trouble: Trouble) => {
		const r = rows[i];
		if (!r) {
			return;
		}
		r.trouble = r.trouble === trouble ? 'none' : trouble;
		if (r.trouble === 'none') {
			r.next = now + 2;
		}
		r.cut = now;
		if (still.matches) {
			for (let s = 0; s < 14; s += 0.05) {
				step(0.05);
			}
		}
		report();
		redraw();
	};
	const which = (e: { clientX: number; clientY: number }) => {
		const g = geometry(canvas.clientWidth);
		return Math.floor((spot(canvas, e).y - g.top + 6) / g.row);
	};
	canvas.addEventListener(
		'pointermove',
		(e) => (canvas.style.cursor = rows[which(e)] ? 'pointer' : '')
	);
	canvas.addEventListener('click', (e) => {
		const i = which(e);
		if (rows[i]) {
			set(i, rows[i]!.trouble === 'none' ? 'agent' : rows[i]!.trouble);
		}
	});
	report();
	return set;
}
