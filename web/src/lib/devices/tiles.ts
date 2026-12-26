// How a device's metric tiles share the width, whatever number of them the
// device has.

/**
 * The grid for n tiles: how many go in a row at each width, and how many
 * columns the last one takes, so the last row never stops short. The classes
 * are written out for Tailwind, which finds them by reading this file.
 */
export function tileGrid(n: number): string {
	const phone = n % 2 ? 'grid-cols-2 max-md:[&>:last-child]:col-span-2' : 'grid-cols-2';
	return `${phone} ${wide[Math.min(Math.max(n, 2), 10)]}`;
}

const wide: Record<number, string> = {
	2: 'md:grid-cols-2',
	3: 'md:grid-cols-3',
	4: 'md:grid-cols-4',
	5: 'md:grid-cols-3 md:max-xl:[&>:last-child]:col-span-2 xl:grid-cols-5',
	6: 'md:grid-cols-3 xl:grid-cols-6',
	7: 'md:grid-cols-4 md:[&>:last-child]:col-span-2',
	8: 'md:grid-cols-4',
	9: 'md:grid-cols-3 xl:grid-cols-5 xl:[&>:last-child]:col-span-2',
	10: 'md:grid-cols-4 md:max-xl:[&>:last-child]:col-span-3 xl:grid-cols-5'
};
