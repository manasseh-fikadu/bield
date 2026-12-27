import { describe, expect, test } from 'bun:test';
import type {
	AgentRollout,
	AgentRolloutMachine,
	Device,
	DeviceSSH,
	SSHState
} from '#lib/api/types.js';
import { machineState, rolloutNote, rolloutPicks, rolloutTitle, waits } from './rollout.js';

const device = (
	name: string,
	agent: Device['agent'],
	state: SSHState = 'ok',
	online = true
): Device => ({ id: name, name, online, agent, ssh: { state } as DeviceSSH }) as Device;

const old = { version: '1.8.1', outdated: true };

describe('rolloutPicks', () => {
	const devices = [
		device('nas', old),
		device('pi', { version: '1.9.1', previous: '1.8.1' }),
		device('attic', old, 'failing', false),
		device('vps', old, 'failing'),
		device('laptop', { ...old, previous: '1.7.0' }, 'not-set-up'),
		device('new', { version: '' }),
		device('phone', undefined, 'not-set-up')
	];
	test('an update', () => {
		expect(rolloutPicks(devices, 'update')).toEqual({
			picks: [
				{ id: 'nas', name: 'nas', versions: 'v1.8.1', offline: false },
				{ id: 'attic', name: 'attic', versions: 'v1.8.1', offline: true }
			],
			byHand: ['vps', 'laptop']
		});
	});
	test('going back', () => {
		expect(rolloutPicks(devices, 'rollback')).toEqual({
			picks: [{ id: 'pi', name: 'pi', versions: 'v1.9.1 to v1.8.1', offline: false }],
			byHand: ['laptop']
		});
	});
});

describe('a rollout', () => {
	const rollout = (
		states: AgentRolloutMachine['state'][],
		more: Partial<AgentRollout> = {}
	): AgentRollout => ({
		action: 'update',
		by: 'alex@example.com',
		startedAt: '2026-12-27T10:00:00Z',
		running: false,
		machines: states.map((state, i) => ({
			id: `${i}`,
			name: `m${i}`,
			state,
			from: '1.8.1',
			to: '1.9.1'
		})),
		...more
	});
	test.each([
		{
			name: 'the first one',
			r: rollout(['running', 'waiting'], { running: true }),
			title: 'Updating agents: 0 of 2 done',
			note: 'One machine goes first. The others follow once its agent reports. You can close this page.',
			offline: false
		},
		{
			name: 'one machine alone',
			r: rollout(['running'], { running: true }),
			title: 'Updating agents: 0 of 1 done',
			note: 'You can close this page.',
			offline: false
		},
		{
			name: 'the others',
			r: rollout(['done', 'running'], { running: true, action: 'rollback' }),
			title: 'Taking agents back: 1 of 2 done',
			note: 'You can close this page.',
			offline: false
		},
		{
			name: 'done but for one that is offline',
			r: rollout(['done', 'offline']),
			title: 'Updated 1 agent, 1 machine offline',
			note: '',
			offline: true
		},
		{
			name: 'only one that is offline',
			r: rollout(['offline']),
			title: '1 machine offline',
			note: '',
			offline: true
		},
		{
			name: 'stopped before the first',
			r: rollout(['skipped']),
			title: 'No agent was updated',
			note: '',
			offline: false
		},
		{
			name: 'some failed',
			r: rollout(['done', 'done', 'failed'], { action: 'rollback' }),
			title: 'Took 2 agents back, 1 machine failed',
			note: '',
			offline: false
		},
		{
			name: 'halted',
			r: rollout(['failed', 'skipped'], { halted: true }),
			title: '1 machine failed',
			note: 'The first machine failed, so Bield left the others alone. The next try starts with another one.',
			offline: false
		}
	])('$name', ({ r, title, note, offline }) => {
		expect(rolloutTitle(r)).toBe(title);
		expect(rolloutNote(r)).toBe(note);
		expect(waits(r)).toBe(offline);
	});
	test('a machine', () => {
		const [running, done] = rollout(['running', 'done']).machines;
		expect(machineState(running, 'update').label).toBe('Updating…');
		expect(machineState(running, 'rollback').label).toBe('Going back…');
		expect(machineState(done, 'update').label).toBe('Now v1.9.1');
	});
});
