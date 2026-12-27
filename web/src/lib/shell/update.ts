// What the banner about a newer release of Bield and an upgrade to it shows,
// and the browser's memory of what an admin hid.

import type { HubUpdate, HubUpgrade, Startup, UpgradeStep } from '#lib/api/types.js';

export const upgradeDocs = 'https://manasseh-fikadu.github.io/bield/docs/upgrading/';

export const dockerUpgrade = 'docker compose pull && docker compose up -d';

const releases = 'https://github.com/manasseh-fikadu/bield/releases';

export const releasePage = (version: string) => `${releases}/tag/${version}`;

/** An admin can hide a release that's out. */
export function shownUpdate(
	update: HubUpdate | undefined,
	hidden: string | null
): HubUpdate | undefined {
	return update?.version === hidden ? undefined : update;
}

export type UpgradeState = 'running' | 'done' | 'failed' | 'reverted';

/** Bield on the new version is the end of it, though install.sh still watches it for a moment. */
export function upgradeState(upgrade: HubUpgrade, version: string): UpgradeState {
	switch (upgrade.step) {
		case 'done':
		case 'failed':
		case 'reverted':
			return upgrade.step;
		default:
			return version === upgrade.to ? 'done' : 'running';
	}
}

/** The answer to a request knows about the upgrade before the stream does. */
export function latestUpgrade(
	sent: HubUpgrade | undefined,
	asked: HubUpgrade | undefined
): HubUpgrade | undefined {
	if (!asked || !sent) {
		return asked ?? sent;
	}
	// install.sh writes whole seconds.
	const askedAt = Math.floor(Date.parse(asked.startedAt) / 1000) * 1000;
	return Date.parse(sent.startedAt) >= askedAt ? sent : asked;
}

/** Whether a release came out after an upgrade ended, which then matters more than how it went. */
export function isNewsSince(
	update: HubUpdate | undefined,
	ended: Pick<HubUpgrade, 'from' | 'to'>
): boolean {
	return !!update && update.version !== ended.from && update.version !== ended.to;
}

export interface UpgradeLine {
	label: string;
	state: 'done' | 'now' | 'next';
}

const upgradeSteps: { step: UpgradeStep; label: string }[] = [
	{ step: 'download', label: 'Download' },
	{ step: 'backup', label: 'Save a backup' },
	{ step: 'install', label: 'Install' },
	{ step: 'start', label: 'Start' }
];

/**
 * Whether Bield is out of reach because it's restarting. A stream that drops
 * earlier on is a glitch, unless Bield stays away.
 */
export function isRestarting(upgrade: HubUpgrade, connected: boolean, away: boolean): boolean {
	return !connected && (away || upgrade.step === 'install' || upgrade.step === 'start');
}

/** The steps of an upgrade, or of going back, up to where it is. */
export function upgradeLines(upgrade: HubUpgrade, restarting: boolean): UpgradeLine[] {
	const steps = upgrade.rollback ? upgradeSteps.slice(2) : upgradeSteps;
	const at = restarting ? steps.length - 1 : steps.findIndex((s) => s.step === upgrade.step);
	return steps.map((s, i) => ({
		label: upgrade.rollback && s.step === 'install' ? `Put ${upgrade.to} back` : s.label,
		state: i < at ? 'done' : i === Math.max(at, 0) ? 'now' : 'next'
	}));
}

/** What Bield does while it updates its database, such as "Converting metrics (2 of 5)". */
export function startupText(startup: Startup | null): string {
	if (!startup || startup.total === 0) {
		return '';
	}
	return `${startup.label} (${Math.min(startup.done + 1, startup.total)} of ${startup.total})`;
}

export function restartedOn(seen: string | undefined, now: string | undefined): string | undefined {
	return seen && now && now !== seen ? now : undefined;
}

const hiddenKey = 'bield:update-hidden';
const hiddenUpgradeKey = 'bield:upgrade-hidden';

function read(key: string): string | null {
	try {
		return localStorage.getItem(key);
	} catch {
		// Storage is off, as in some private windows: the banner shows.
		return null;
	}
}

function write(key: string, value: string) {
	try {
		localStorage.setItem(key, value);
	} catch {
		// It shows again on the next load, which is no reason to fail.
	}
}

export const hiddenRelease = () => read(hiddenKey);
export const hideRelease = (version: string) => write(hiddenKey, version);

/** The upgrade whose outcome an admin has seen, by when it started. */
export const hiddenUpgrade = () => read(hiddenUpgradeKey);
export const hideUpgrade = (startedAt: string) => write(hiddenUpgradeKey, startedAt);
