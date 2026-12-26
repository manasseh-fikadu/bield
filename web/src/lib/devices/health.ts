// How the app words how healthy a machine's drives are.

import type { DriveHealth, Status } from '#lib/api/types.js';

/** How healthy a drive is, in a word or two and as a lamp. */
export function driveState(d: DriveHealth): { status: Status; text: string } {
	switch (d.state) {
		case 'failing':
			return { status: 'offline', text: 'Failing' };
		case 'unreadable':
			return { status: 'attention', text: 'Unreadable sectors' };
		case 'worn':
			return { status: 'attention', text: 'Worn out' };
		case 'hot':
			return { status: 'attention', text: 'Too hot or cold' };
		case 'unknown':
			return { status: 'unknown', text: d.asleep ? 'Asleep' : 'Unknown' };
	}
	return { status: 'online', text: 'Healthy' };
}
