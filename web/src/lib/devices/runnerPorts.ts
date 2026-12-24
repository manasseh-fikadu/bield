// The extra ports where a device's agent looks for model runners, which an
// admin sets in its Edit dialog.

import type { Device } from '#lib/api/types.js';
import { versionBefore } from '#lib/coding/coding.js';

/** The first agent that looks at them. */
export const runnerPortsSince = '1.8.0';

/** The most a device can have, as the hub's maxRunnerPorts. */
const most = 10;

/** The ports in a field, such as "9000, 9001", or what is wrong with it. */
export function parsePorts(text: string): { ports: number[]; problem: string } {
	const ports = [...new Set(text.split(/[\s,]+/).filter(Boolean))].map((s) =>
		/^\d+$/.test(s) ? Number(s) : NaN
	);
	if (ports.some((p) => !(p >= 1 && p <= 65535))) {
		return { ports: [], problem: 'Ports are numbers from 1 to 65535, with commas between them.' };
	}
	if (ports.length > most) {
		return { ports: [], problem: `A device can have at most ${most} extra ports.` };
	}
	return { ports, problem: '' };
}

/** Whether a device's agent is there but too old to look at extra ports. */
export function agentIgnoresPorts(d: Pick<Device, 'agent'>): boolean {
	return !!d.agent?.version && versionBefore(d.agent.version, runnerPortsSince);
}
