import { describe, expect, test } from 'bun:test';
import type { DeviceDesktop, DeviceEditor, EditorInstall } from '#lib/api/types.js';
import { desktopAction, editorAction, type ToolAction } from './tools.js';

function editor(extra: Partial<DeviceEditor>): DeviceEditor {
	return { state: 'not-installed', running: false, openBy: [], ...extra } as DeviceEditor;
}

function desktop(extra: Partial<DeviceDesktop>): DeviceDesktop {
	return { state: 'ready', enabled: false, openBy: [], ...extra } as DeviceDesktop;
}

const installing = { running: true } as EditorInstall;
const failed = { running: false, ok: false } as EditorInstall;

describe('editorAction', () => {
	test.each<[string, DeviceEditor | null, ToolAction]>([
		['before the device answers', null, 'hidden'],
		["on a machine that can't run it", editor({ state: 'unavailable' }), 'hidden'],
		['not installed', editor({}), 'setup'],
		['gone from the device', editor({ state: 'missing' }), 'setup'],
		['after a failed install', editor({ install: failed }), 'setup'],
		['while it installs', editor({ install: installing }), 'card'],
		['installed', editor({ state: 'installed' }), 'open'],
		['installed and stopped', editor({ state: 'installed', running: false }), 'open'],
		['while it updates', editor({ state: 'installed', install: installing }), 'card']
	])('%s', (_, e, want) => {
		expect(editorAction(e)).toBe(want);
	});
});

describe('desktopAction', () => {
	test.each<[string, DeviceDesktop | null, ToolAction]>([
		['before the device answers', null, 'hidden'],
		["on a machine that can't open it", desktop({ state: 'unavailable', enabled: true }), 'hidden'],
		['not installed', desktop({ state: 'not-installed' }), 'setup'],
		['allowed and not installed', desktop({ state: 'not-installed', enabled: true }), 'setup'],
		['ready and not allowed', desktop({}), 'setup'],
		['ready and allowed', desktop({ enabled: true }), 'open']
	])('%s', (_, d, want) => {
		expect(desktopAction(d)).toBe(want);
	});
});
