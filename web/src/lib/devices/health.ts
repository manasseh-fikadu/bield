// How the app words how healthy a machine's drives are.

import type { DriveHealth, Status } from '#lib/api/types.js';
import { ago } from '#lib/format.js';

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

/**
 * When a drive said how it is, or '' if that's as recent as it gets: Bield asks
 * once an hour, but not a drive that's asleep.
 */
export function driveAsOf(d: DriveHealth, now: number): string {
	if (!d.asleep && now - Date.parse(d.at) < 2 * 60 * 60 * 1000) return '';
	return `as of ${ago(d.at, now)}`;
}
