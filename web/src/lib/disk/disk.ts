// How the UI walks a device's folders.

import type { DiskFileSystem } from '#lib/api/types.js';

/** A folder on the way to another, for a breadcrumb. */
export interface Crumb {
	name: string;
	path: string;
}

/** The folders from a file system's mount point down to path. */
export function crumbs(path: string, mount = '/'): Crumb[] {
	const out: Crumb[] = [{ name: mount, path: mount }];
	if (path === mount || !path.startsWith(mount === '/' ? '/' : `${mount}/`)) {
		return out;
	}
	let at = mount === '/' ? '' : mount;
	for (const part of path.slice(at.length).split('/').filter(Boolean)) {
		at = `${at}/${part}`;
		out.push({ name: part, path: at });
	}
	return out;
}

/** The path of a folder in another. */
export function childPath(dir: string, name: string): string {
	return dir === '/' ? `/${name}` : `${dir}/${name}`;
}

/** How full something is, in percent, or null if its size is 0. */
export function usedPercent(used: number, size: number): number | null {
	return size > 0 ? (used / size) * 100 : null;
}

/** The file system a path is on: the one with the longest mount point that holds it. */
export function fileSystemOf(path: string, fss: DiskFileSystem[]): DiskFileSystem | undefined {
	let best: DiskFileSystem | undefined;
	for (const fs of fss) {
		const holds = fs.mount === '/' || path === fs.mount || path.startsWith(`${fs.mount}/`);
		if (holds && (!best || fs.mount.length > best.mount.length)) {
			best = fs;
		}
	}
	return best;
}
