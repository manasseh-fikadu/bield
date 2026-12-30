/** A number from 0 to 1 that's always the same for the same input. */
export function hash(x: number, y = 0): number {
	const s = Math.sin(x * 127.1 + y * 311.7) * 43758.5453;
	return s - Math.floor(s);
}

/** Smooth noise from 0 to 1. */
export function wave(x: number, y = 0): number {
	const i = Math.floor(x);
	const t = x - i;
	const k = t * t * (3 - 2 * t);
	return hash(i, y) * (1 - k) + hash(i + 1, y) * k;
}
