import { clamp } from './ink';

export interface Scene {
	/** How tall the drawing is at a width, in CSS pixels. */
	height: (w: number) => number;
	/** Moves on by dt seconds. */
	step?: (dt: number) => void;
	draw: (c: CanvasRenderingContext2D, w: number, h: number) => void;
}

export const still = matchMedia('(prefers-reduced-motion: reduce)');

interface Figure {
	canvas: HTMLCanvasElement;
	scene: Scene;
	seen: boolean;
	dirty: boolean;
}

const figures: Figure[] = [];
let running = false;
let last = 0;
let calm = still.matches;

function paint({ canvas, scene }: Figure, dt: number) {
	const w = canvas.clientWidth;
	if (!w) {
		return;
	}
	const h = Math.round(scene.height(w));
	const dpr = Math.min(devicePixelRatio || 1, 3);
	if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
		canvas.width = Math.round(w * dpr);
		canvas.height = Math.round(h * dpr);
		canvas.style.height = `${h}px`;
	}
	scene.step?.(dt);
	const c = canvas.getContext('2d')!;
	c.setTransform(dpr, 0, 0, dpr, 0, 0);
	c.clearRect(0, 0, w, h);
	scene.draw(c, w, h);
}

function frame(now: number) {
	const dt = clamp((now - last) / 1000, 0, 0.05);
	last = now;
	// Chrome doesn't always send the change event when a frame reads the setting first.
	if (calm !== still.matches) {
		calm = still.matches;
		figures.forEach((f) => (f.dirty = true));
	}
	for (const f of figures) {
		if (f.seen && (!still.matches || f.dirty)) {
			f.dirty = false;
			paint(f, still.matches ? 0 : dt);
		}
	}
	running = !still.matches && !document.hidden && figures.some((f) => f.seen);
	if (running) {
		requestAnimationFrame(frame);
	}
}

function wake() {
	if (!running) {
		running = true;
		requestAnimationFrame((t) => {
			last = t;
			frame(t);
		});
	}
}

/**
 * Draws a scene in a canvas. It moves only while it's on screen, and stands still for people who
 * asked for less motion. Returns what redraws it after a change.
 */
export function show(canvas: HTMLCanvasElement, scene: Scene): () => void {
	const f: Figure = { canvas, scene, seen: false, dirty: true };
	figures.push(f);
	canvas.style.height = `${scene.height(canvas.clientWidth || 900)}px`;
	const redraw = () => {
		f.dirty = true;
		if (f.seen) {
			wake();
		}
	};
	new IntersectionObserver(
		([e]) => {
			f.seen = e!.isIntersecting;
			redraw();
		},
		{ rootMargin: '60px' }
	).observe(canvas);
	new ResizeObserver(redraw).observe(canvas);
	void document.fonts.ready.then(redraw);
	return redraw;
}

/** Moves the scene in a canvas on without painting each frame, and then paints it. For tests. */
export function skip(canvas: HTMLCanvasElement, seconds: number) {
	const f = figures.find((x) => x.canvas === canvas);
	if (f) {
		for (let t = 0; t < seconds - 1e-6; t += 0.05) {
			f.scene.step?.(0.05);
		}
		paint(f, 0);
	}
}

document.addEventListener('visibilitychange', () => !document.hidden && wake());
still.addEventListener('change', wake);

/** Where the pointer is on a canvas, in CSS pixels. */
export function spot(canvas: HTMLElement, e: { clientX: number; clientY: number }) {
	const b = canvas.getBoundingClientRect();
	return { x: e.clientX - b.left, y: e.clientY - b.top };
}
