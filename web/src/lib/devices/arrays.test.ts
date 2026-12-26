import { describe, expect, test } from 'bun:test';
import { arrayKind, arrayState } from './arrays.js';

describe('arrayKind', () => {
	test('names the kind of RAID, or a ZFS pool', () => {
		expect(arrayKind({ name: 'md0', level: 'raid10', state: 'ok' })).toBe('RAID 10');
		expect(arrayKind({ name: 'md0', level: 'linear', state: 'ok' })).toBe('linear');
		expect(arrayKind({ name: 'md0', state: 'inactive' })).toBe('RAID');
		expect(arrayKind({ name: 'tank', level: 'zfs', state: 'ok' })).toBe('ZFS pool');
	});
});

describe('arrayState', () => {
	test('says what is wrong', () => {
		const state = (a: object) => arrayState({ name: 'md0', state: 'ok', ...a });
		expect(state({})).toEqual({ status: 'online', text: 'Healthy' });
		expect(state({ failed: ['sdb1'] })).toEqual({ status: 'attention', text: 'Failed drive' });
		expect(state({ state: 'degraded', failed: ['sdb1'] })).toEqual({
			status: 'attention',
			text: 'Degraded'
		});
		expect(state({ state: 'failed' })).toEqual({ status: 'offline', text: 'Failed' });
		expect(state({ state: 'inactive' })).toEqual({ status: 'offline', text: 'Not running' });
	});
});
