// A device's disks, read over SSH: its file systems, for everyone, and the
// folders in them by size, for admins.

import { request } from '#lib/api/client.js';
import type { DiskFolder, DiskOverview } from '#lib/api/types.js';

export function getDisk(device: string): Promise<DiskOverview> {
	return request('GET', `devices/${encodeURIComponent(device)}/disk`);
}

/** The folders in path by size. `fresh` scans again instead of taking the scan Bield kept. */
export function getDiskUsage(device: string, path: string, fresh = false): Promise<DiskFolder> {
	const q = new URLSearchParams({ path });
	if (fresh) {
		q.set('fresh', '1');
	}
	return request('GET', `devices/${encodeURIComponent(device)}/disk/usage?${q}`);
}
