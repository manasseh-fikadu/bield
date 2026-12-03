import { describe, expect, test } from 'bun:test';
import type { DockerContainerRow, UsageGroup, UsageProc } from '#lib/api/types.js';
import { actionsFor, controlCopy, groupTarget, procTarget, sshReady } from './control.js';

function group(
	kind: UsageGroup['kind'],
	name: string,
	extra: Partial<UsageGroup> = {}
): UsageGroup {
	return { key: `${kind}:${name}`, kind, name, cpu: 1, mem: 1, procs: 1, top: [], ...extra };
}

function proc(pid: number, name: string, extra: Partial<UsageProc> = {}): UsageProc {
	return { pid, name, user: '', cmd: '', cpu: 1, mem: 1, group: `other:${name}`, ...extra };
}

const web = {
	id: 'aaaabbbbccccdddd',
	name: 'web',
	protected: false
} as DockerContainerRow;
const bield = { id: '111122223333', name: 'roost-bield-1', protected: true } as DockerContainerRow;

describe('groupTarget', () => {
	test('a container by its short ID', () => {
		expect(groupTarget(group('container', 'aaaabbbbcccc'), [], [web, bield])).toEqual({
			kind: 'container',
			id: 'aaaabbbbccccdddd',
			name: 'web',
			protected: false
		});
	});
	test('a protected container', () => {
		expect(groupTarget(group('container', '111122223333'), [], [web, bield])?.protected).toBe(true);
	});
	test('a container Docker has no row for', () => {
		expect(groupTarget(group('container', 'ffffffffffff'), [], [web])).toBeNull();
	});
	test('a system service', () => {
		expect(groupTarget(group('service', 'nginx'), [], [])).toEqual({
			kind: 'service',
			unit: 'nginx',
			user: '',
			name: 'nginx',
			protected: false
		});
	});
	test('init is not a service to stop', () => {
		expect(groupTarget(group('service', 'systemd'), [], [])).toBeNull();
	});
	test("a user service is its processes' user's", () => {
		const g = group('user-service', 'syncthing');
		const procs = [proc(5, 'syncthing', { user: 'bob', group: g.key })];
		expect(groupTarget(g, procs, [], 'alice')).toMatchObject({ unit: 'syncthing', user: 'bob' });
	});
	test("or the SSH user's, without a process to tell", () => {
		expect(groupTarget(group('user-service', 'syncthing'), [], [], 'alice')).toMatchObject({
			user: 'alice'
		});
	});
	test.each(['session', 'kernel', 'app', 'other'] as const)('nothing for a %s', (kind) => {
		expect(groupTarget(group(kind, 'x'), [], [])).toBeNull();
	});
});

describe('procTarget', () => {
	test('a process', () => {
		expect(procTarget(proc(42, 'node', { protected: false }))).toEqual({
			kind: 'process',
			pid: 42,
			name: 'node',
			protected: false
		});
	});
	test('never PID 1', () => {
		expect(procTarget(proc(1, 'systemd'))).toBeNull();
	});
});

describe('actionsFor', () => {
	const p = { kind: 'process' as const, pid: 42, name: 'node', protected: false };
	test('force stop comes after stop', () => {
		expect(actionsFor(p)).toEqual(['stop']);
		expect(actionsFor(p, true)).toEqual(['stop', 'force-stop']);
	});
	test('services restart', () => {
		expect(
			actionsFor({ kind: 'service', unit: 'nginx', user: '', name: 'nginx', protected: false })
		).toEqual(['stop', 'restart']);
	});
});

describe('controlCopy', () => {
	test("names a user's service", () => {
		const target = {
			kind: 'service' as const,
			unit: 'syncthing',
			user: 'bob',
			name: 'syncthing',
			protected: false
		};
		expect(controlCopy({ target, action: 'stop' }).body).toContain(
			"bob's user service syncthing.service"
		);
	});
	test('says which PID', () => {
		const target = { kind: 'process' as const, pid: 42, name: 'node', protected: false };
		expect(controlCopy({ target, action: 'force-stop' })).toMatchObject({
			label: 'Force stop',
			done: 'Force stopped'
		});
		expect(controlCopy({ target, action: 'stop' }).body).toContain('PID 42');
	});
});

describe('sshReady', () => {
	test.each([
		{ state: undefined, want: false },
		{ state: 'not-set-up', want: false },
		{ state: 'host-key-changed', want: false },
		{ state: 'unchecked', want: true },
		{ state: 'ok', want: true },
		{ state: 'failing', want: true }
	] as const)('$state', ({ state, want }) => {
		expect(sshReady(state ? { state } : undefined)).toBe(want);
	});
});
