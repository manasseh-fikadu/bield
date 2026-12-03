import { describe, expect, test } from 'bun:test';
import type { DiskFileSystem } from '#lib/api/types.js';
import { childPath, crumbs, fileSystemOf, usedPercent } from './disk.js';

describe('crumbs', () => {
	test.each([
		{ path: '/', mount: '/', want: ['/'] },
		{ path: '/var/lib/docker', mount: '/', want: ['/', '/var', '/var/lib', '/var/lib/docker'] },
		{ path: '/srv/data/a', mount: '/srv/data', want: ['/srv/data', '/srv/data/a'] },
		{ path: '/srv/database', mount: '/srv/data', want: ['/srv/data'] }
	])('$path from $mount', ({ path, mount, want }) => {
		expect(crumbs(path, mount).map((c) => c.path)).toEqual([...want]);
	});
	test('names each folder', () => {
		expect(crumbs('/var/log', '/').map((c) => c.name)).toEqual(['/', 'var', 'log']);
	});
});

test('childPath', () => {
	expect(childPath('/', 'var')).toBe('/var');
	expect(childPath('/var', 'log')).toBe('/var/log');
});

test('usedPercent', () => {
	expect(usedPercent(25, 100)).toBe(25);
	expect(usedPercent(0, 0)).toBeNull();
});

describe('fileSystemOf', () => {
	const fs = (mount: string) => ({ mount }) as DiskFileSystem;
	const all = [fs('/'), fs('/srv'), fs('/srv/data')];
	test.each([
		{ path: '/var', want: '/' },
		{ path: '/srv/x', want: '/srv' },
		{ path: '/srv/data', want: '/srv/data' },
		{ path: '/srv/database', want: '/srv' }
	])('$path', ({ path, want }) => {
		expect(fileSystemOf(path, all)?.mount).toBe(want);
	});
});
