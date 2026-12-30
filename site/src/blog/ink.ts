export type P = readonly [number, number];

export const ink = {
	ground: '#0b0c0d',
	sheet: '#101112',
	raised: '#17181a',
	hover: '#1e2022',
	line: '#222427',
	strong: '#303337',
	track: '#4a4e54',
	dim: '#35383d',
	fg: '#ecedee',
	muted: '#a6a9ad',
	faint: '#7d8085',
	lamp: '#dde7f3',
	amber: '#f5b544',
	red: '#f4615d',
	blue: '#7fa9f5'
} as const;

export const MONO = '"IBM Plex Mono", ui-monospace, Menlo, monospace';
export const SANS = '"Host Grotesk Variable", system-ui, sans-serif';

export const clamp = (x: number, a = 0, b = 1) => Math.min(b, Math.max(a, x));
export const lerp = (a: number, b: number, t: number) => a + (b - a) * t;
export const smooth = (a: number, b: number, x: number) => {
	const t = clamp((x - a) / (b - a));
	return t * t * (3 - 2 * t);
};
/** Moves a value towards another at the same rate whatever the frame rate. */
export const ease = (from: number, to: number, rate: number, dt: number) =>
	lerp(from, to, 1 - Math.exp(-rate * dt));

/** A colour like #7fa9f5 at an opacity. */
export const fade = (hex: string, a: number) => {
	const n = parseInt(hex.slice(1), 16);
	return `rgb(${n >> 16} ${(n >> 8) & 255} ${n & 255} / ${clamp(a)})`;
};

type C = CanvasRenderingContext2D;

export interface Type {
	size?: number;
	color?: string;
	align?: CanvasTextAlign;
	sans?: boolean;
	weight?: number;
}

export function text(c: C, s: string, x: number, y: number, o: Type = {}) {
	c.font = `${o.weight ?? 400} ${o.size ?? 12}px ${o.sans ? SANS : MONO}`;
	c.textAlign = o.align ?? 'left';
	c.textBaseline = 'middle';
	c.fillStyle = o.color ?? ink.muted;
	c.fillText(s, x, y);
}

export interface Box {
	x: number;
	y: number;
	w: number;
	h: number;
}

export function box(
	c: C,
	b: Box,
	o: { fill?: string; stroke?: string; r?: number; dash?: number[]; width?: number } = {}
) {
	c.beginPath();
	c.roundRect(b.x + 0.5, b.y + 0.5, b.w - 1, b.h - 1, o.r ?? 8);
	if (o.fill) {
		c.fillStyle = o.fill;
		c.fill();
	}
	if (o.stroke) {
		c.setLineDash(o.dash ?? []);
		c.lineWidth = o.width ?? 1;
		c.strokeStyle = o.stroke;
		c.stroke();
		c.setLineDash([]);
	}
}

/** A dot that's lit, with a little light around it. */
export function lamp(c: C, x: number, y: number, color: string, on = 1, r = 3.5) {
	if (on > 0.02) {
		const g = c.createRadialGradient(x, y, 0, x, y, r * 3.4);
		g.addColorStop(0, fade(color, 0.34 * on));
		g.addColorStop(1, fade(color, 0));
		c.fillStyle = g;
		c.fillRect(x - r * 5, y - r * 5, r * 10, r * 10);
	}
	c.beginPath();
	c.arc(x, y, r, 0, Math.PI * 2);
	c.fillStyle = on > 0.02 ? fade(color, 0.35 + 0.65 * on) : ink.track;
	c.fill();
}

/** A box with a header: a lamp, a name, and a word on the right. */
export function card(
	c: C,
	b: Box,
	o: { title: string; side?: string; color?: string; on?: number; edge?: string }
) {
	const head = 34;
	box(c, b, { fill: ink.sheet, stroke: o.edge ?? ink.strong });
	c.save();
	c.beginPath();
	c.roundRect(b.x + 1, b.y + 1, b.w - 2, b.h - 2, 7);
	c.clip();
	c.fillStyle = ink.raised;
	c.fillRect(b.x, b.y, b.w, Math.min(head, b.h));
	c.restore();
	if (b.h > head + 4) {
		c.fillStyle = ink.line;
		c.fillRect(b.x + 1, b.y + head, b.w - 2, 1);
	}
	lamp(c, b.x + 16, b.y + head / 2, o.color ?? ink.lamp, o.on ?? 1);
	text(c, o.title, b.x + 29, b.y + head / 2 + 0.5, { color: ink.fg, size: 12, weight: 500 });
	if (o.side) {
		text(c, o.side, b.x + b.w - 12, b.y + head / 2 + 0.5, {
			color: ink.faint,
			size: 11,
			align: 'right'
		});
	}
}

/** The faint dots behind a drawing. */
export function dots(c: C, w: number, h: number, gap = 20) {
	c.fillStyle = 'rgb(255 255 255 / 0.045)';
	for (let y = gap / 2; y < h; y += gap) {
		for (let x = ((w / 2) % gap) - gap; x < w; x += gap) {
			c.fillRect(x - 0.5, y - 0.5, 1, 1);
		}
	}
}

/** A line through points, with rounded corners. */
export function wire(
	c: C,
	p: readonly P[],
	o: {
		color?: string | CanvasGradient;
		dash?: number[];
		width?: number;
		r?: number;
		slide?: number;
	} = {}
) {
	c.beginPath();
	c.moveTo(...p[0]!);
	for (let i = 1; i < p.length - 1; i++) {
		c.arcTo(...p[i]!, ...p[i + 1]!, o.r ?? 10);
	}
	c.lineTo(...p[p.length - 1]!);
	c.setLineDash(o.dash ?? []);
	c.lineDashOffset = -(o.slide ?? 0);
	c.lineWidth = o.width ?? 1;
	c.strokeStyle = o.color ?? ink.dim;
	c.lineCap = o.dash ? 'butt' : 'round';
	c.stroke();
	c.setLineDash([]);
}

export const long = (p: readonly P[]) =>
	p.slice(1).reduce((s, q, i) => s + Math.hypot(q[0] - p[i]![0], q[1] - p[i]![1]), 0);

/** The point a part t of the way along a line. */
export function on(p: readonly P[], t: number): P {
	let left = clamp(t) * long(p);
	for (let i = 1; i < p.length; i++) {
		const [a, b] = [p[i - 1]!, p[i]!];
		const d = Math.hypot(b[0] - a[0], b[1] - a[1]);
		if (left <= d || i === p.length - 1) {
			const k = d ? Math.min(1, left / d) : 0;
			return [lerp(a[0], b[0], k), lerp(a[1], b[1], k)];
		}
		left -= d;
	}
	return p[0]!;
}

/** The part of a line between two parts of its length. */
export function part(p: readonly P[], from: number, to: number): P[] {
	const total = long(p);
	const [a, b] = [clamp(from) * total, clamp(to) * total];
	const out: P[] = [on(p, from)];
	let s = 0;
	for (let i = 1; i < p.length; i++) {
		s += Math.hypot(p[i]![0] - p[i - 1]![0], p[i]![1] - p[i - 1]![1]);
		if (s > a && s < b) {
			out.push(p[i]!);
		}
	}
	out.push(on(p, to));
	return out;
}

/** A small label on a coloured plate, such as a packet. */
export function chip(
	c: C,
	s: string,
	x: number,
	y: number,
	color: string,
	o: { a?: number; size?: number; strike?: boolean } = {}
) {
	const size = o.size ?? 11;
	c.save();
	c.globalAlpha *= o.a ?? 1;
	c.font = `500 ${size}px ${MONO}`;
	const w = Math.round(c.measureText(s).width) + 16;
	const h = size + 11;
	const b = { x: Math.round(x - w / 2), y: Math.round(y - h / 2), w, h };
	box(c, b, { fill: ink.ground, r: 5 });
	box(c, b, { fill: fade(color, 0.16), stroke: fade(color, 0.85), r: 5 });
	text(c, s, x, y + 0.5, { size, color, align: 'center', weight: 500 });
	if (o.strike) {
		c.strokeStyle = color;
		c.beginPath();
		c.moveTo(b.x + 5, y + 0.5);
		c.lineTo(b.x + w - 5, y + 0.5);
		c.stroke();
	}
	c.restore();
}

/** Where a packet is that travels along a line as k goes from 0 to 1, and how solid it looks. */
const travel = (k: number) => ({ t: smooth(0, 1, k), a: Math.min(1, k * 12, (1 - k) * 12) });

/** The light a packet leaves on its line. */
export function trail(c: C, p: readonly P[], k: number, color: string) {
	if (k <= 0 || k >= 1) {
		return;
	}
	const { t, a } = travel(k);
	const tail = part(p, Math.max(0, t - 0.22), t);
	if (long(tail) > 1) {
		const g = c.createLinearGradient(...tail[0]!, ...tail[tail.length - 1]!);
		g.addColorStop(0, fade(color, 0));
		g.addColorStop(1, fade(color, a));
		wire(c, tail, { width: 2, color: g });
	}
}

export function packet(c: C, p: readonly P[], k: number, s: string, color: string, size?: number) {
	if (k > 0 && k < 1) {
		const { t, a } = travel(k);
		chip(c, s, ...on(p, t), color, { a, size });
	}
}
