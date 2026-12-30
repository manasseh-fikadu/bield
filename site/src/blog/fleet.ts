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
	smooth,
	text,
	trail,
	wire,
	type Box,
	type P
} from './ink';
import { hash, wave } from './seed';
import { show, spot, still } from './stage';

interface Machine {
	name: string;
	/** The round trip in milliseconds. */
	ms: number;
	/** Whether a relay is the only way to it. */
	far?: boolean;
}

/** A made-up tailnet: the machines left of Bield, and the ones right of it. */
const SIDES: Machine[][] = [
	[
		{ name: 'cabin-pi', ms: 94, far: true },
		{ name: 'nas', ms: 2 },
		{ name: 'homelab', ms: 4 },
		{ name: 'desktop', ms: 3 }
	],
	[
		{ name: 'work-laptop', ms: 41, far: true },
		{ name: 'vps-fra', ms: 24 },
		{ name: 'vps-nyc', ms: 88 },
		{ name: 'macbook', ms: 19 }
	]
];
/** Seconds between a machine's heartbeats here, and how long one is on its way. */
const EVERY = 1.3;
const FLY = { direct: 0.8, derp: 1.7 };
const KEEP = 40;

interface Row extends Machine {
	side: number;
	row: number;
	off: boolean;
	/** Seconds since it was unplugged or plugged back in. */
	since: number;
	/** How much of its traffic goes directly. */
	direct: number;
	beat: number;
	n: number;
	/** What its heartbeats said, newest first. null is one that didn't come. */
	got: (number | null)[];
	slide: number;
	flash: number;
	sent: { at: number; cpu: number; far: boolean }[];
}

const cpu = (id: number, n: number) =>
	clamp(0.12 + 0.75 * wave(n / 7, id + 1) ** 1.6 + 0.16 * (hash(n, id) - 0.5), 0.06, 0.96);

/** Machines that send heartbeats to Bield, and what Bield makes of them. */
export function fleet(canvas: HTMLCanvasElement, o: { small?: boolean } = {}) {
	const rows: Row[] = SIDES.flatMap((list, side) =>
		list.map((m, row) => {
			const id = side * 4 + row;
			return {
				...m,
				side,
				row,
				off: false,
				since: 99,
				direct: m.far ? 0 : 1,
				beat: hash(id, 5) * EVERY,
				n: 100,
				got: Array.from({ length: KEEP }, (_, i) => cpu(id, 100 - i)),
				slide: 0,
				flash: 0,
				sent: []
			};
		})
	);
	const id = (m: Row) => m.side * 4 + m.row;
	let clock = 0;
	let over = -1;
	let mine = false;
	let news = { text: 'every machine is reporting', bad: false, age: 9 };

	const say = (words: string, bad = false) => (news = { text: words, bad, age: 0 });
	const flip = (m: Row) => {
		m.off = !m.off;
		m.since = 0;
		if (!m.off) {
			m.beat = EVERY;
			m.direct = 0;
		}
		if (still.matches) {
			m.since = 99;
			m.direct = m.far ? 0 : 1;
			m.got = m.off
				? [...Array.from({ length: 5 }, () => null), ...m.got].slice(0, KEEP)
				: Array.from({ length: KEEP }, (_, i) => cpu(id(m), 100 - i));
			say(m.off ? `${m.name} is offline` : `${m.name} is back`, m.off);
		}
	};
	const push = (m: Row, v: number | null) => {
		m.got.unshift(v);
		m.got.length = KEEP;
		m.slide = 1;
		m.flash = v === null ? 0 : 1;
	};

	const layout = (w: number) => {
		const tall = w < 620;
		const count = o.small ? (tall ? 2 : 3) : 4;
		const foot = o.small ? 0 : 34;
		if (tall) {
			const each = 50;
			const hub = { x: 14, y: 14, w: w - 28, h: 34 + each * count + foot };
			const derp = { x: 14, y: hub.y + hub.h + 26, w: 92, h: 34 };
			const top = derp.y + derp.h + 26;
			const cw = (w - 28 - 44) / 2;
			return { tall, count, foot, each, hub, derp, cw, ch: 46, top, h: top + count * 56 + 4 };
		}
		const each = o.small ? 48 : 68;
		const hw = Math.min(420, w * 0.44);
		const cw = Math.min(178, w * 0.19);
		const derp = { x: w / 2 - 80, y: o.small ? 14 : 24, w: 160, h: 34 };
		const hub = {
			x: (w - hw) / 2,
			y: derp.y + derp.h + (o.small ? 20 : 34),
			w: hw,
			h: 34 + each * count + foot
		};
		return {
			tall,
			count,
			foot,
			each,
			hub,
			derp,
			cw,
			ch: o.small ? 40 : 50,
			top: 0,
			h: hub.y + hub.h + 24
		};
	};
	type L = ReturnType<typeof layout>;

	const place = (l: L, w: number, m: Row): Box => {
		if (l.tall) {
			return {
				x: m.side ? w - 14 - l.cw : 14,
				y: l.top + m.row * 56,
				w: l.cw,
				h: l.ch
			};
		}
		const y = l.hub.y + 34 + l.each * (m.row + 0.5) - l.ch / 2;
		return { x: m.side ? w - 24 - l.cw : 24, y: Math.round(y), w: l.cw, h: l.ch };
	};
	const paths = (l: L, w: number, m: Row): { direct: P[]; derp: P[] } => {
		const b = place(l, w, m);
		const y = b.y + b.h / 2;
		const dir = m.side ? -1 : 1;
		const edge = m.side ? b.x : b.x + b.w;
		const mid = l.derp.y + l.derp.h / 2;
		const [dx, dw] = [l.derp.x + l.derp.w / 2, l.derp.w / 2];
		if (l.tall) {
			const lane = w / 2 + (m.side ? 8 : -8);
			const bottom = l.hub.y + l.hub.h;
			const out: P[] = [
				[dx, mid],
				[dx, bottom]
			];
			return {
				direct: [
					[edge, y],
					[lane, y],
					[lane, bottom]
				],
				derp: m.far
					? m.side
						? [[b.x + b.w / 2, b.y], [b.x + b.w / 2, mid], ...out]
						: [[dx, b.y], ...out]
					: [[edge, y], [lane, y], [lane, mid], ...out]
			};
		}
		const end = m.side ? l.hub.x + l.hub.w : l.hub.x;
		const lane = edge + (dir * Math.abs(end - edge)) / 2;
		const into: P[] = [
			[dx - dir * dw, mid],
			[dx - dir * 12, mid],
			[dx - dir * 12, l.hub.y]
		];
		return {
			direct: [
				[edge, y],
				[end, y]
			],
			derp: m.far
				? [[b.x + b.w / 2, b.y], [b.x + b.w / 2, mid], ...into]
				: [[edge, y], [lane, y], [lane, mid], ...into]
		};
	};

	const redraw = show(canvas, {
		height: (w) => layout(w).h,
		step(dt) {
			clock += dt;
			news.age += dt;
			if (!mine) {
				// Until someone tries it, one machine after another goes away and comes back.
				const order = [6, 2, 5, 1];
				const m = rows[order[Math.floor(clock / 17) % order.length]!]!;
				const at = clock % 17;
				if (!still.matches && m.off !== (at > 4 && at < 9)) {
					flip(m);
				}
			}
			for (const m of rows) {
				const was = m.since;
				m.since += dt;
				const passed = (s: number) => was < s && m.since >= s;
				if (m.off && passed(1.4)) {
					say(`${m.name} is offline`, true);
				} else if (!m.off && passed(1.9)) {
					say(`${m.name} is back${m.far ? '' : ', on the relay for now'}`);
				} else if (!m.off && !m.far && passed(4.6)) {
					say(`${m.name} has a direct path again`);
				}
				m.direct = m.far ? 0 : ease(m.direct, Number(!m.off && m.since > 4.2), 7, dt);
				m.slide = ease(m.slide, 0, 9, dt);
				m.flash = ease(m.flash, 0, 1.6, dt);
				m.beat += dt;
				if (m.beat >= EVERY) {
					m.beat -= EVERY;
					m.n++;
					if (m.off) {
						push(m, null);
					} else {
						m.sent.push({ at: clock, cpu: cpu(id(m), m.n), far: m.far || m.since < 4.2 });
					}
				}
				while (m.sent[0] && clock - m.sent[0].at > (m.sent[0].far ? FLY.derp : FLY.direct)) {
					push(m, m.sent.shift()!.cpu);
				}
			}
		},
		draw(c, w, h) {
			const l = layout(w);
			const here = rows.filter((m) => m.row < l.count);
			dots(c, w, h);
			const gone = (m: Row) => m.off && m.since > 1.4;

			for (const m of here) {
				const p = paths(l, w, m);
				const relayed = m.far ? 1 : m.since < 99 ? 1 - m.direct : 0;
				if (relayed > 0.02) {
					const a = m.off ? 0.16 : 0.55;
					if (!m.off || m.far) {
						wire(c, p.derp, {
							color: fade(ink.blue, a * relayed),
							dash: [3, 4],
							slide: m.off ? 0 : clock * 10
						});
					}
				}
				if (!m.far) {
					wire(c, p.direct, { color: ink.dim, dash: [2, 5] });
					if (m.direct > 0.02) {
						wire(c, p.direct, { color: fade(ink.lamp, 0.34 * m.direct) });
					}
				}
			}
			for (const m of here) {
				const p = paths(l, w, m);
				for (const s of m.sent) {
					const line = s.far ? p.derp : p.direct;
					const k = (clock - s.at) / (s.far ? FLY.derp : FLY.direct);
					const hue = s.far ? ink.blue : ink.lamp;
					trail(c, line, k, hue);
					const [x, y] = on(line, smooth(0, 1, k));
					lamp(c, x, y, hue, 1, 3.2);
				}
			}

			card(c, l.derp, { title: 'derp', side: l.tall ? '' : 'relay', color: ink.blue });

			const hub = l.hub;
			const down = here.filter(gone).length;
			card(c, hub, {
				title: 'bield',
				side: `${here.length - down} of ${here.length} online`,
				color: ink.amber,
				edge: ink.track
			});
			const half = hub.w / 2;
			c.fillStyle = ink.line;
			c.fillRect(Math.round(hub.x + half), hub.y + 35, 1, l.each * l.count);
			for (let r = 1; r < l.count + (l.foot ? 1 : 0); r++) {
				c.fillRect(hub.x + 1, hub.y + 34 + r * l.each, hub.w - 2, 1);
			}

			const pitch = l.tall ? 8 : 10;
			const bar = l.tall ? 5 : 7;
			for (const m of here) {
				const out = gone(m);
				const x0 = hub.x + (m.side ? half + 1 : 1);
				const y0 = hub.y + 34 + m.row * l.each;
				const x1 = x0 + half - 2;
				const label = y0 + (l.each > 60 ? 17 : 13);
				if (over === id(m)) {
					c.fillStyle = 'rgb(255 255 255 / 0.03)';
					c.fillRect(x0, y0 + 1, half - 2, l.each - 1);
				}
				const last = m.got.find((v) => v !== null) ?? 0;
				text(c, m.name, x0 + 12, label, { size: 11, color: out ? ink.amber : ink.muted });
				text(c, out ? 'offline' : `${Math.round(last * 100)}%`, x1 - 12, label, {
					size: 11,
					align: 'right',
					color: out ? ink.amber : ink.fg
				});

				const base = y0 + l.each - (l.each > 60 ? 9 : 6);
				const room = base - label - 10;
				c.save();
				c.beginPath();
				c.rect(x0 + 12, y0, half - 26, l.each);
				c.clip();
				// The newest is on the side that the machine is on.
				for (let i = 0; i < KEEP; i++) {
					const v = m.got[i]!;
					const d = 12 + (i - m.slide) * pitch;
					if (d > half) {
						break;
					}
					const x = m.side ? x1 - d - bar : x0 + d;
					if (v === null) {
						c.fillStyle = fade(ink.amber, 0.65);
						c.fillRect(x, base - 2, bar, 2);
						continue;
					}
					const old = 1 - d / half;
					const a = (0.2 + 0.5 * old) * (out ? 0.55 : 1);
					c.fillStyle = fade(ink.lamp, i === 0 ? a + (1 - a) * m.flash : a);
					const tall = Math.max(3, v * room);
					c.beginPath();
					c.roundRect(x, base - tall, bar, tall, [1.5, 1.5, 0, 0]);
					c.fill();
				}
				c.restore();
			}
			if (l.foot) {
				const y = hub.y + hub.h - l.foot / 2;
				const a = smooth(0, 0.35, news.age);
				const hue = news.bad ? ink.amber : ink.lamp;
				lamp(c, hub.x + 16, y, hue, 0.4 + 0.6 * smooth(3, 0, news.age), 2.8);
				text(c, news.text, hub.x + 29, y + 0.5, {
					size: 11,
					color: fade(news.bad ? ink.amber : ink.muted, a)
				});
			}

			for (const m of here) {
				const b = place(l, w, m);
				const up = over === id(m);
				const hue = m.off ? ink.track : ink.lamp;
				box(c, b, {
					fill: up ? ink.hover : ink.raised,
					stroke: up ? ink.track : ink.strong,
					dash: m.off ? [3, 3] : undefined
				});
				const x = b.x + 16;
				lamp(c, x, b.y + b.h / 2 - 8, hue, m.off ? 0 : 0.6 + 0.4 * smooth(0.5, 0, m.beat), 3.5);
				text(c, m.name, x + 13, b.y + b.h / 2 - 8, {
					size: 12,
					weight: 500,
					color: m.off ? ink.faint : ink.fg
				});
				const relayed = m.far || m.direct < 0.5;
				const way = relayed ? `derp ${m.far ? m.ms : m.ms + 72} ms` : `direct ${m.ms} ms`;
				text(
					c,
					up ? (m.off ? 'plug in' : 'unplug') : m.off ? 'unplugged' : way,
					x + 13,
					b.y + b.h / 2 + 9,
					{
						size: 11,
						color: up ? ink.fg : m.off ? ink.track : relayed ? ink.blue : ink.faint
					}
				);
			}
		}
	});

	if (o.small) {
		return;
	}
	const near = (e: { clientX: number; clientY: number }) => {
		const p = spot(canvas, e);
		const w = canvas.clientWidth;
		const l = layout(w);
		const inside = (b: Box) => p.x >= b.x && p.x <= b.x + b.w && p.y >= b.y && p.y <= b.y + b.h;
		return rows.findIndex(
			(m) =>
				inside(place(l, w, m)) ||
				inside({
					x: l.hub.x + (m.side ? l.hub.w / 2 : 0),
					y: l.hub.y + 34 + m.row * l.each,
					w: l.hub.w / 2,
					h: l.each
				})
		);
	};
	canvas.addEventListener('pointermove', (e) => {
		over = e.pointerType === 'mouse' ? near(e) : -1;
		canvas.style.cursor = over < 0 ? '' : 'pointer';
		redraw();
	});
	canvas.addEventListener('pointerleave', () => {
		over = -1;
		redraw();
	});
	/** From the first time someone tries it, machines only go away when they say so. */
	const take = () => {
		if (!mine) {
			mine = true;
			rows.forEach((m) => m.off && flip(m));
		}
	};
	const toggle = (i: number) => {
		const off = rows[i]!.off;
		take();
		if (rows[i]!.off === off) {
			flip(rows[i]!);
		}
		label();
		redraw();
	};
	canvas.addEventListener('click', (e) => {
		const i = near(e);
		if (i >= 0) {
			toggle(i);
		}
	});

	// The same for a keyboard and a screen reader: a button on each machine that the mouse ignores.
	const buttons = rows.map((_, i) => {
		const b = document.createElement('button');
		b.type = 'button';
		b.className = 'plug';
		b.addEventListener('click', () => toggle(i));
		b.addEventListener('focus', () => {
			take();
			over = i;
			label();
			redraw();
		});
		b.addEventListener('blur', () => {
			over = -1;
			redraw();
		});
		return b;
	});
	const label = () =>
		rows.forEach((m, i) => (buttons[i]!.textContent = `${m.off ? 'Plug in' : 'Unplug'} ${m.name}`));
	label();
	canvas.after(...buttons);
	new ResizeObserver(() => {
		const w = canvas.clientWidth;
		const l = layout(w);
		rows.forEach((m, i) => {
			const b = place(l, w, m);
			buttons[i]!.style.cssText = `left:${b.x}px;top:${b.y}px;width:${b.w}px;height:${b.h}px`;
		});
	}).observe(canvas);
}
