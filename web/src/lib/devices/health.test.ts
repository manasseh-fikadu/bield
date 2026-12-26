import { describe, expect, test } from 'bun:test';
import type { DriveState } from '#lib/api/types.js';
import { driveState } from './health.js';

describe('driveState', () => {
	test('says how healthy a drive is', () => {
		const state = (state: DriveState, asleep?: boolean) =>
			driveState({ name: 'sda', at: '2026-12-26T12:00:00Z', state, asleep });
		expect(state('ok')).toEqual({ status: 'online', text: 'Healthy' });
		expect(state('ok', true)).toEqual({ status: 'online', text: 'Healthy' });
		expect(state('failing')).toEqual({ status: 'offline', text: 'Failing' });
		expect(state('unreadable').status).toBe('attention');
		expect(state('worn').status).toBe('attention');
		expect(state('hot').status).toBe('attention');
		expect(state('unknown')).toEqual({ status: 'unknown', text: 'Unknown' });
		expect(state('unknown', true)).toEqual({ status: 'unknown', text: 'Asleep' });
	});
});
