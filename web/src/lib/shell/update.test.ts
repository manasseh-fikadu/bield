import { describe, expect, test } from 'bun:test';
import type { HubUpdate, HubUpgrade, Startup } from '#lib/api/types.js';
import {
	isNewsSince,
	isRestarting,
	latestUpgrade,
	restartedOn,
	shownUpdate,
	startupText,
	upgradeLines,
	upgradeState
} from './update.js';

const out: HubUpdate = {
	version: 'v0.10.0',
	url: 'https://github.com/manasseh-fikadu/bield/releases/tag/v0.10.0',
	install: 'service'
};
const upgrade: HubUpgrade = {
	from: 'v0.9.0',
	to: 'v0.10.0',
	step: 'download',
	startedAt: '2026-12-09T10:00:01Z',
	updatedAt: '2026-12-09T10:00:01Z'
};
const back: HubUpgrade = { ...upgrade, rollback: true, from: 'v0.10.0', to: 'v0.9.0' };

describe('shownUpdate', () => {
	test.each([
		{ name: 'no release', update: undefined, hidden: null, want: undefined },
		{ name: 'a release that is out', update: out, hidden: null, want: out },
		{ name: 'hidden for this release', update: out, hidden: 'v0.10.0', want: undefined },
		{ name: 'hidden for an older release', update: out, hidden: 'v0.9.1', want: out }
	])('$name', ({ update, hidden, want }) => {
		expect(shownUpdate(update, hidden)).toEqual(want);
	});
});

describe('upgradeState', () => {
	test.each([
		{ name: 'asked for', step: 'requested', version: 'v0.9.0', want: 'running' },
		{ name: 'under way', step: 'backup', version: 'v0.9.0', want: 'running' },
		{ name: 'the new version answers', step: 'start', version: 'v0.10.0', want: 'done' },
		{ name: 'done', step: 'done', version: 'v0.10.0', want: 'done' },
		{ name: 'failed', step: 'failed', version: 'v0.9.0', want: 'failed' },
		{ name: 'reverted', step: 'reverted', version: 'v0.9.0', want: 'reverted' }
	] as const)('$name', ({ step, version, want }) => {
		expect(upgradeState({ ...upgrade, step }, version)).toBe(want);
	});
});

describe('latestUpgrade', () => {
	const asked: HubUpgrade = {
		...upgrade,
		step: 'requested',
		startedAt: '2026-12-09T10:00:00.5Z'
	};
	test.each([
		{ name: 'nothing asked', sent: upgrade, asked: undefined, want: upgrade },
		{ name: 'nothing sent yet', sent: undefined, asked, want: asked },
		{ name: 'the stream caught up', sent: upgrade, asked, want: upgrade },
		{
			name: 'within the second it was asked in',
			sent: { ...upgrade, startedAt: '2026-12-09T10:00:00Z' },
			asked,
			want: { ...upgrade, startedAt: '2026-12-09T10:00:00Z' }
		},
		{
			name: 'the stream still has the one before',
			sent: { ...upgrade, step: 'failed', startedAt: '2026-12-09T09:40:00Z' } as HubUpgrade,
			asked,
			want: asked
		}
	])('$name', ({ sent, asked, want }) => {
		expect(latestUpgrade(sent, asked)).toEqual(want);
	});
});

describe('upgradeLines', () => {
	const states = (u: HubUpgrade, restarting: boolean) =>
		upgradeLines(u, restarting).map((l) => `${l.label}: ${l.state}`);

	test('an upgrade', () => {
		expect(states({ ...upgrade, step: 'backup' }, false)).toEqual([
			'Download: done',
			'Save a backup: now',
			'Install: next',
			'Start: next'
		]);
	});
	test('asked for', () => {
		expect(states({ ...upgrade, step: 'requested' }, false)[0]).toBe('Download: now');
	});
	test('Bield restarts before it says so', () => {
		expect(states({ ...upgrade, step: 'install' }, true).slice(2)).toEqual([
			'Install: done',
			'Start: now'
		]);
	});
	test('going back', () => {
		expect(states({ ...back, step: 'install' }, false)).toEqual([
			'Put v0.9.0 back: now',
			'Start: next'
		]);
	});
});

describe('isNewsSince', () => {
	const out = (version: string) => ({ version, url: '', install: 'service' }) as HubUpdate;
	test.each([
		{ name: 'nothing is out', update: undefined, want: false },
		{ name: 'the release that was undone', update: out(back.from), want: false },
		{ name: 'the one that failed to install', update: out(back.to), want: false },
		{ name: 'a newer one', update: out('v0.99.0'), want: true }
	])('$name', ({ update, want }) => {
		expect(isNewsSince(update, back)).toBe(want);
	});
});

describe('isRestarting', () => {
	test.each([
		{ name: 'in reach', step: 'install', connected: true, away: false, want: false },
		{
			name: 'a glitch during the backup',
			step: 'backup',
			connected: false,
			away: false,
			want: false
		},
		{
			name: 'the steps after it never arrived',
			step: 'backup',
			connected: false,
			away: true,
			want: true
		},
		{ name: 'after the install', step: 'install', connected: false, away: false, want: true }
	] as const)('$name', ({ step, connected, away, want }) => {
		expect(isRestarting({ ...upgrade, step }, connected, away)).toBe(want);
	});
});

describe('startupText', () => {
	const startup: Startup = {
		label: 'Converting metrics',
		done: 1,
		total: 5,
		startedAt: '2026-12-09T10:00:00Z'
	};
	test.each([
		{ name: 'no answer', startup: null, want: '' },
		{ name: 'nothing to say yet', startup: { ...startup, total: 0 }, want: '' },
		{ name: 'in the middle', startup, want: 'Converting metrics (2 of 5)' },
		{ name: 'at the end', startup: { ...startup, done: 5 }, want: 'Converting metrics (5 of 5)' }
	])('$name', ({ startup, want }) => {
		expect(startupText(startup)).toBe(want);
	});
});

describe('restartedOn', () => {
	test.each([
		{ name: 'first snapshot', seen: undefined, now: 'v0.9.0', want: undefined },
		{ name: 'same version', seen: 'v0.9.0', now: 'v0.9.0', want: undefined },
		{ name: 'upgraded', seen: 'v0.9.0', now: 'v0.10.0', want: 'v0.10.0' },
		{ name: 'no snapshot yet', seen: 'v0.9.0', now: undefined, want: undefined }
	])('$name', ({ seen, now, want }) => {
		expect(restartedOn(seen, now)).toBe(want);
	});
});
