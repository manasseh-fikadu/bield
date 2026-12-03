// What the action row at the top of a device's page does for VS Code and the
// desktop, from what their cards loaded.

import type { DeviceDesktop, DeviceEditor } from '#lib/api/types.js';

/**
 * open: it opens from the row. setup: it needs setting up, so the row links
 * to its card. card: it's installing, so the row links to the card under the
 * tool's plain name. hidden: the device can't run it, or hasn't said yet.
 * Waiting keeps a button from showing and going away again on a machine
 * without it, such as every machine in the demo.
 */
export type ToolAction = 'open' | 'setup' | 'card' | 'hidden';

/** What the row does for VS Code, from what the device said, or null before it answered. */
export function editorAction(e: DeviceEditor | null): ToolAction {
	if (!e || e.state === 'unavailable') {
		return 'hidden';
	}
	if (e.install?.running) {
		return 'card';
	}
	return e.state === 'installed' ? 'open' : 'setup';
}

/** What the row does for the desktop, from what the device said, or null before it answered. */
export function desktopAction(d: DeviceDesktop | null): ToolAction {
	if (!d || d.state === 'unavailable') {
		return 'hidden';
	}
	return d.state === 'ready' && d.enabled ? 'open' : 'setup';
}
