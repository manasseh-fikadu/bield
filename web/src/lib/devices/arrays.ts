// How the app words how a machine's RAID arrays and ZFS pools are.

import type { DiskArray, Status } from '#lib/api/types.js';

/** What kind of array it is, such as "RAID 1" or "ZFS pool". */
export function arrayKind(a: DiskArray): string {
	if (a.level === 'zfs') {
		return 'ZFS pool';
	}
	const raid = a.level?.match(/^raid(\d+)$/);
	return raid ? `RAID ${raid[1]}` : (a.level ?? 'RAID');
}

/** How an array is, in a word or two and as a lamp. A failed drive counts even if a spare took over. */
export function arrayState(a: DiskArray): { status: Status; text: string } {
	switch (a.state) {
		case 'degraded':
			return { status: 'attention', text: 'Degraded' };
		case 'failed':
			return { status: 'offline', text: 'Failed' };
		case 'inactive':
			return { status: 'offline', text: 'Not running' };
	}
	return a.failed?.length
		? { status: 'attention', text: 'Failed drive' }
		: { status: 'online', text: 'Healthy' };
}
