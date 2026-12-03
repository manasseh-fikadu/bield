// Stopping and restarting what runs on a device, from its usage: containers
// through Docker, and services and processes over SSH.

import type { DeviceSSH, DockerContainerRow, UsageGroup, UsageProc } from '#lib/api/types.js';
import { groupName } from '#lib/usage.js';

/** Something an admin can stop from a usage row. */
export type ControlTarget =
	| { kind: 'container'; id: string; name: string; protected: boolean }
	| { kind: 'service'; unit: string; user: string; name: string; protected: boolean }
	| { kind: 'process'; pid: number; name: string; protected: boolean };

export type ControlAction = 'stop' | 'restart' | 'force-stop';

/** An action waiting for an admin to confirm it. */
export interface PendingControl {
	target: ControlTarget;
	action: ControlAction;
}

/** The actions a target offers, in menu order. Force stop comes once Stop was sent. */
export function actionsFor(target: ControlTarget, termSent = false): ControlAction[] {
	if (target.kind === 'process') {
		return termSent ? ['stop', 'force-stop'] : ['stop'];
	}
	return ['stop', 'restart'];
}

/** Whether Bield can log in to a device over SSH, as services and processes need. */
export function sshReady(ssh: DeviceSSH | undefined): boolean {
	return !!ssh && ssh.state !== 'not-set-up' && ssh.state !== 'host-key-changed';
}

/** Whether a target needs SSH, rather than Docker. */
export function needsSSH(target: ControlTarget): boolean {
	return target.kind !== 'container';
}

/**
 * The container a usage group is. A group is named by the container's short
 * ID, which the list of containers has in full.
 */
export function containerOf(
	g: UsageGroup,
	containers: DockerContainerRow[]
): DockerContainerRow | undefined {
	if (g.kind !== 'container') {
		return undefined;
	}
	const name = groupName(g.key);
	return containers.find((c) => c.id.startsWith(name) || c.name === name);
}

/**
 * What an admin can stop of a usage group, or null: a container Docker
 * knows, or a systemd service. A user service is the user's whose processes
 * are in it, or else the SSH user's, which the dialog names.
 */
export function groupTarget(
	g: UsageGroup,
	procs: UsageProc[],
	containers: DockerContainerRow[],
	sshUser = ''
): ControlTarget | null {
	switch (g.kind) {
		case 'container': {
			const c = containerOf(g, containers);
			return c ? { kind: 'container', id: c.id, name: c.name, protected: !!c.protected } : null;
		}
		case 'service':
			if (g.name === 'systemd') {
				return null;
			}
			return { kind: 'service', unit: g.name, user: '', name: g.name, protected: !!g.protected };
		case 'user-service': {
			if (g.name.includes(' ')) {
				return null;
			}
			const user = procs.find((p) => p.group === g.key && p.user)?.user ?? sshUser;
			return { kind: 'service', unit: g.name, user, name: g.name, protected: !!g.protected };
		}
	}
	return null;
}

/** What an admin can stop of a process, or null for PID 1, which Bield never stops. */
export function procTarget(p: UsageProc): ControlTarget | null {
	if (p.pid === 1) {
		return null;
	}
	return { kind: 'process', pid: p.pid, name: p.name, protected: !!p.protected };
}

interface Copy {
	/** The action as a verb for a button, such as "Stop". */
	label: string;
	/** What the dialog says it does. */
	body: string;
	/** What the toast says once it's done: "Stopped". */
	done: string;
}

/** What Bield says before and after an action. */
export function controlCopy({ target, action }: PendingControl): Copy {
	switch (target.kind) {
		case 'container':
			return action === 'restart'
				? {
						label: 'Restart',
						body: 'Docker stops the container (SIGTERM, then SIGKILL after 10 seconds) and starts it again. Anything it serves is briefly unavailable.',
						done: 'Restarted'
					}
				: {
						label: 'Stop',
						body: 'Docker sends SIGTERM, and kills the container if it still runs after 10 seconds. It stays stopped until it is started again, unless its restart policy starts it.',
						done: 'Stopped'
					};
		case 'service': {
			const whose = target.user ? `${target.user}'s user service ` : 'the service ';
			const how = target.user
				? `systemctl --user`
				: 'systemctl, with sudo if the SSH user isn’t root';
			return action === 'restart'
				? {
						label: 'Restart',
						body: `Runs ${how} to restart ${whose}${unitName(target.unit)}. Anything it serves is briefly unavailable.`,
						done: 'Restarted'
					}
				: {
						label: 'Stop',
						body: `Runs ${how} to stop ${whose}${unitName(target.unit)}. It stays stopped until it is started again, or the machine restarts.`,
						done: 'Stopped'
					};
		}
		case 'process':
			return action === 'force-stop'
				? {
						label: 'Force stop',
						body: `Sends SIGKILL to PID ${target.pid}. The process ends at once, without saving anything or cleaning up. If a service or container runs it, it may start again.`,
						done: 'Force stopped'
					}
				: {
						label: 'Stop',
						body: `Sends SIGTERM to PID ${target.pid}, which asks it to exit. Bield checks first that the PID is still ${target.name}. If a service or container runs it, it may start again.`,
						done: 'Stopped'
					};
	}
}

function unitName(unit: string): string {
	return unit.includes('.') ? unit : `${unit}.service`;
}
