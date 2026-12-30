import {
	box,
	card,
	clamp,
	dots,
	ease,
	fade,
	ink,
	lamp,
	on,
	packet,
	text,
	trail,
	wire,
	type Box,
	type P
} from './ink';
import { heard, type Route } from './sim';
import { show, still } from './stage';

type Way = 'idle' | 'ready' | 'blocked' | 'none';
interface Path {
	replies: Route[];
	peer: Way;
	direct: Way;
}
export const PATHS = {
	peer: { replies: ['derp', 'derp', 'derp', 'peer'], peer: 'idle', direct: 'blocked' },
	direct: { replies: ['derp', 'direct'], peer: 'none', direct: 'idle' },
	busy: { replies: ['direct'], peer: 'none', direct: 'ready' },
	derp: {
		replies: ['derp', 'derp', 'derp', 'derp', 'derp'],
		peer: 'none',
		direct: 'blocked'
	}
} satisfies Record<string, Path>;

export const MS = { direct: 12, peer: 31, derp: 94 };
const HUE = { direct: ink.lamp, peer: ink.amber, derp: ink.blue };
const ROUTES = ['derp', 'peer', 'direct'] as const;
const NAME = { derp: 'derp', peer: 'peer relay', direct: 'direct' };
/** Seconds for a ping or its pong here, and from one ping to the next. */
const LEG = 0.75;
const NEXT = 1.9;
const REST = 5;

/** Pings to one machine, and which of three ways each of them can take. */
export function pong(
	canvas: HTMLCanvasElement,
	first: keyof typeof PATHS,
	tell: (got: Route[], back: number) => void
) {
	let path: Path = PATHS[first];
	let got = heard(path.replies);
	let t = 0;
	let clock = 0;
	let told = -1;
	const open = { derp: 1, peer: 0, direct: 0 };

	/** When a path that was idle is ready again, which is just before the ping that uses it. */
	const ready = () => (got.length - 1) * NEXT - 0.25;
	const usable = (r: Route) =>
		r === 'derp' || path[r] === 'ready' || (path[r] === 'idle' && t >= ready());
	const report = () => {
		const back = still.matches
			? got.length
			: Math.min(got.length, Math.max(0, Math.floor((t - 2 * LEG) / NEXT) + 1));
		if (back !== told) {
			told = back;
			tell(got, back);
		}
	};
	const again = () => {
		t = still.matches ? got.length * NEXT : 0;
		report();
	};

	const redraw = show(canvas, {
		height: (w) => (w < 620 ? 336 : 330),
		step(dt) {
			clock += dt;
			t += dt;
			if (still.matches || t > got.length * NEXT + REST) {
				again();
			}
			for (const r of ROUTES) {
				open[r] = still.matches ? Number(usable(r)) : ease(open[r], Number(usable(r)), 8, dt);
			}
			report();
		},
		draw(c, w, h) {
			const tall = w < 620;
			dots(c, w, h);
			const now = Math.floor(t / NEXT);
			const active = now < got.length && !still.matches ? got[now]! : null;
			const winner = t > got.length * NEXT - 0.4 ? got[got.length - 1]! : null;

			const ends = tall
				? {
						bield: { x: 14, y: 14, w: w - 28, h: 34 },
						machine: { x: 14, y: h - 48, w: w - 28, h: 34 }
					}
				: {
						bield: { x: 24, y: h / 2 - 41, w: 158, h: 82 },
						machine: { x: w - 182, y: h / 2 - 41, w: 158, h: 82 }
					};
			const door = (i: number): Box => {
				if (tall) {
					const dw = (w - 28 - 16) / 3;
					return { x: 14 + i * (dw + 8), y: h / 2 - 42, w: dw, h: 84 };
				}
				const dw = Math.min(270, w * 0.3);
				return { x: (w - dw) / 2, y: 20 + i * 100, w: dw, h: 90 };
			};
			const line = (i: number): P[] => {
				const b = door(i);
				if (tall) {
					const x = b.x + b.w / 2;
					return [
						[x, ends.bield.y + ends.bield.h],
						[x, ends.machine.y]
					];
				}
				const [y, m] = [b.y + b.h / 2, h / 2 + (i - 1) * 16];
				const [x0, x1] = [ends.bield.x + ends.bield.w, ends.machine.x];
				const lane = (b.x - x0) * 0.42;
				return [
					[x0, m],
					[x0 + lane, m],
					[x0 + lane, y],
					[x1 - lane, y],
					[x1 - lane, m],
					[x1, m]
				];
			};

			ROUTES.forEach((r, i) => {
				const p = line(i);
				const lit = active === r || winner === r ? 1 : 0;
				wire(c, p, { color: ink.dim, dash: [2, 5] });
				if (open[r] > 0.02) {
					wire(c, p, {
						color: fade(HUE[r], open[r] * (lit ? 0.85 : 0.28)),
						width: lit ? 1.75 : 1
					});
				}
				if (r !== 'derp' && path[r] === 'idle' && !usable(r)) {
					// Tailscale looks for the path again while the pings go through DERP.
					for (let k = 0; k < 5; k++) {
						const u = (clock * 0.42 + k / 5) % 1;
						const a = 0.75 * Math.sin(Math.PI * u);
						lamp(c, ...on(p, k % 2 ? 1 - u : u), HUE[r], a, 1.8);
					}
				}
			});

			// A packet goes behind the box it passes, so it never covers the words in it.
			if (active) {
				const p = line(ROUTES.indexOf(active));
				const k = t - now * NEXT;
				const back = [...p].reverse();
				const hue = HUE[active];
				trail(c, p, k / LEG, hue);
				trail(c, back, (k - LEG) / LEG, hue);
				packet(c, p, k / LEG, `ping ${now + 1}`, hue);
				packet(c, back, (k - LEG) / LEG, 'pong', hue);
			}

			const word = (r: Route) => {
				if (r === 'derp') {
					return tall ? 'always open' : 'always open, but a detour';
				}
				if (path[r] === 'none') {
					return tall ? 'not set up' : 'not set up on this tailnet';
				}
				if (path[r] === 'blocked') {
					return tall ? 'blocked' : 'blocked by a symmetric NAT';
				}
				return usable(r) ? 'open' : tall ? 'checking' : 'idle, being checked again';
			};
			ROUTES.forEach((r, i) => {
				const b = door(i);
				const hue = HUE[r];
				const can = open[r];
				const lit = active === r || winner === r;
				const shut = r !== 'derp' && (path[r] === 'blocked' || path[r] === 'none');
				box(c, b, {
					fill: ink.sheet,
					stroke: lit ? fade(hue, 0.4 + 0.6 * can) : can > 0.5 ? ink.track : ink.strong,
					dash: shut ? [3, 3] : undefined
				});
				if (lit) {
					box(c, b, { fill: fade(hue, 0.07 * can) });
				}
				const x = b.x + (tall ? 11 : 18);
				const size = tall ? 11 : 13;
				lamp(c, x + 2, b.y + (tall ? 19 : 25), hue, can * (lit ? 1 : 0.6), tall ? 2.8 : 3.5);
				text(c, NAME[r], x + (tall ? 11 : 16), b.y + (tall ? 19 : 25), {
					size,
					weight: 500,
					color: shut ? ink.track : ink.fg
				});
				const ms = shut ? '' : `${MS[r]} ms`;
				if (tall) {
					text(c, ms, x, b.y + 42, { size: 11, color: can > 0.5 ? ink.muted : ink.track });
				} else {
					text(c, ms, b.x + b.w - 16, b.y + 25, {
						size: 12,
						align: 'right',
						color: can > 0.5 ? ink.fg : ink.track
					});
				}
				text(c, word(r), x, b.y + (tall ? 63 : 49), {
					size: tall ? 10 : 12,
					color: shut ? ink.track : can > 0.5 ? ink.muted : hue
				});
				const track = { x, y: b.y + (tall ? 74 : 67), w: b.w - (x - b.x) * 2, h: 4 };
				if (!shut) {
					const k = r === 'derp' || path[r] === 'ready' ? 1 : clamp(t / ready());
					box(c, track, { fill: ink.dim, r: 2 });
					if (k > 0.03) {
						box(c, { ...track, w: track.w * k }, { fill: fade(hue, 0.35 + 0.5 * can), r: 2 });
					}
				}
			});

			const count = Math.min(got.length, now + 1);
			const s = winner
				? `${got.length} ${got.length === 1 ? 'ping' : 'pings'}, done`
				: `ping ${count} of up to 5`;
			card(c, ends.bield, { title: 'bield', side: tall ? s : '', color: ink.amber });
			card(c, ends.machine, { title: 'machine', side: tall ? 'answers' : '' });
			if (!tall) {
				text(c, s, ends.bield.x + 14, ends.bield.y + 58, { size: 11, color: ink.muted });
				text(c, 'answers each one', ends.machine.x + 14, ends.machine.y + 58, {
					size: 11,
					color: ink.muted
				});
			}
		}
	});
	return {
		path(name: keyof typeof PATHS) {
			path = PATHS[name];
			got = heard(path.replies);
			told = -1;
			again();
			redraw();
		},
		again() {
			told = -1;
			again();
			redraw();
		}
	};
}
