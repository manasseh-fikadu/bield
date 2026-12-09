import { describe, expect, test } from 'bun:test';
import type { HubUpdate } from '#lib/api/types.js';
import { latestUpdate, restartedOn, updateState } from './update.js';

const out: HubUpdate = {
	version: 'v0.10.0',
	url: 'https://github.com/manasseh-fikadu/bield/releases/tag/v0.10.0',
	install: 'service'
};
const asked: HubUpdate = { ...out, requestedAt: '2026-12-09T10:00:00.5Z' };

describe('updateState', () => {
	test.each([
		{ name: 'no release', update: undefined, hidden: null, want: undefined },
		{ name: 'a release that is out', update: out, hidden: null, want: 'available' },
		{ name: 'hidden for this release', update: out, hidden: 'v0.10.0', want: undefined },
		{ name: 'hidden for an older release', update: out, hidden: 'v0.9.1', want: 'available' },
		{ name: 'asked for', update: asked, hidden: null, want: 'installing' },
		{ name: 'asked for, though hidden', update: asked, hidden: 'v0.10.0', want: 'installing' },
		{
			name: 'did not finish',
			update: { ...asked, failed: true },
			hidden: 'v0.10.0',
			want: 'failed'
		}
	] as const)('$name', ({ update, hidden, want }) => {
		expect(updateState(update, hidden)).toBe(want);
	});
});

describe('latestUpdate', () => {
	test.each([
		{ name: 'nothing asked', sent: out, asked: undefined, want: out },
		{ name: 'the stream has not caught up', sent: out, asked, want: asked },
		{ name: 'the stream caught up', sent: asked, asked, want: asked },
		{
			name: 'asked again after a failure',
			sent: { ...out, requestedAt: '2026-12-09T09:40:00Z', failed: true },
			asked,
			want: asked
		},
		{
			name: 'someone asked later',
			sent: { ...out, requestedAt: '2026-12-09T10:05:00Z' },
			asked,
			want: { ...out, requestedAt: '2026-12-09T10:05:00Z' }
		},
		{
			name: 'a newer release since',
			sent: { ...out, version: 'v0.11.0' },
			asked,
			want: { ...out, version: 'v0.11.0' }
		},
		{ name: 'no release any more', sent: undefined, asked, want: undefined }
	])('$name', ({ sent, asked, want }) => {
		expect(latestUpdate(sent, asked)).toEqual(want);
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
