// What the banner about a newer release of Bield shows, and the browser's
// memory of the releases an admin hid it for.

import type { HubUpdate } from '#lib/api/types.js';

export const upgradeDocs = 'https://manasseh-fikadu.github.io/bield/docs/upgrading/';

export const dockerUpgrade = 'docker compose pull && docker compose up -d';

export type UpdateState = 'available' | 'installing' | 'failed';

/** An admin can hide a release that's out, but not an upgrade someone asked for. */
export function updateState(
	update: HubUpdate | undefined,
	hidden: string | null
): UpdateState | undefined {
	if (!update) {
		return undefined;
	}
	if (update.failed) {
		return 'failed';
	}
	if (update.requestedAt) {
		return 'installing';
	}
	return update.version === hidden ? undefined : 'available';
}

/** The answer to POST /api/upgrade knows it was asked for before the stream does. */
export function latestUpdate(
	sent: HubUpdate | undefined,
	asked: HubUpdate | undefined
): HubUpdate | undefined {
	if (!sent || !asked?.requestedAt || asked.version !== sent.version) {
		return sent;
	}
	const sentAt = sent.requestedAt ? Date.parse(sent.requestedAt) : 0;
	return Date.parse(asked.requestedAt) > sentAt ? asked : sent;
}

export function restartedOn(seen: string | undefined, now: string | undefined): string | undefined {
	return seen && now && now !== seen ? now : undefined;
}

const hiddenKey = 'bield:update-hidden';

export function hiddenRelease(): string | null {
	try {
		return localStorage.getItem(hiddenKey);
	} catch {
		// Storage is off, as in some private windows: the banner shows.
		return null;
	}
}

export function hideRelease(version: string) {
	try {
		localStorage.setItem(hiddenKey, version);
	} catch {
		// It shows again on the next load, which is no reason to fail.
	}
}
