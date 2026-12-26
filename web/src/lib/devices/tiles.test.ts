import { describe, expect, test } from 'bun:test';
import { tileGrid } from './tiles.js';

/** How many columns the tiles fill at a width, and how many a row has. */
function filled(n: number, width: 'phone' | 'md' | 'xl'): { cells: number; columns: number } {
	let columns = 0;
	let span = 1;
	for (const c of tileGrid(n).split(' ')) {
		const parts = c.split(':');
		const rule = c.slice(c.lastIndexOf(':') + 1);
		const variants = parts.filter((p) => ['md', 'xl', 'max-md', 'max-xl'].includes(p));
		const applies = variants.every(
			(v) =>
				(v === 'md' && width !== 'phone') ||
				(v === 'xl' && width === 'xl') ||
				(v === 'max-md' && width === 'phone') ||
				(v === 'max-xl' && width !== 'xl')
		);
		if (!applies) {
			continue;
		}
		if (rule.startsWith('grid-cols-')) {
			columns = Number(rule.slice('grid-cols-'.length));
		} else {
			span = Number(rule.slice('col-span-'.length));
		}
	}
	return { cells: n - 1 + span, columns };
}

describe('tileGrid', () => {
	for (const width of ['phone', 'md', 'xl'] as const) {
		test.each([2, 3, 4, 5, 6, 7, 8, 9, 10])(`fills the last row of %d tiles on ${width}`, (n) => {
			const { cells, columns } = filled(n, width);
			expect(columns).toBeGreaterThan(1);
			expect(cells % columns).toBe(0);
		});
	}
});
