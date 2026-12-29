// The node_exporter of a device, which an admin can have Bield read in place of
// an agent, by setting its port in the Edit dialog.

import type { Device } from '#lib/api/types.js';

/** The port in a field, or 0 for an empty one, or what is wrong with it. */
export function parseExporterPort(text: string): { port: number; problem: string } {
	const s = text.trim();
	if (!s) {
		return { port: 0, problem: '' };
	}
	const port = /^\d+$/.test(s) ? Number(s) : NaN;
	return port >= 1 && port <= 65535
		? { port, problem: '' }
		: { port: 0, problem: 'The port is a number from 1 to 65535.' };
}

/** Whether Bield can read a node_exporter on a device: on Linux and macOS, but not on its own machine. */
export function takesExporter(d: Pick<Device, 'os' | 'self' | 'measuredBy'>): boolean {
	return !d.self && d.measuredBy !== 'hub' && ['linux', 'macos'].includes(d.os.toLowerCase());
}

/** Whether Bield knows what runs on a device, which a node_exporter doesn't say. */
export function knowsUsage(d: Pick<Device, 'measuredBy'>): boolean {
	return d.measuredBy === 'hub' || d.measuredBy === 'agent';
}
