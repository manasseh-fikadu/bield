// Which machines' agents Bield can update or take back, and how far it is.

import type {
	AgentRollout,
	AgentRolloutAction,
	AgentRolloutMachine,
	Device
} from '#lib/api/types.js';
import { plural } from '#lib/format.js';
import type { Status } from '#lib/status.js';

/** A machine to pick in the dialog. */
export interface Pick {
	id: string;
	name: string;
	/** Such as "v1.8.1", or "v1.9.1 to v1.8.1" for going back. */
	versions: string;
	/** Its turn comes when it's back. */
	offline: boolean;
}

/** Whether Bield can log in to a machine, or could when it was last online. */
function reachable(d: Device): boolean {
	switch (d.ssh?.state) {
		case 'ok':
		case 'unchecked':
			return true;
		case 'failing':
			return !d.online;
		default:
			return false;
	}
}

/** The machines an action is for, and the names of those Bield can't log in to. */
export function rolloutPicks(
	devices: Device[],
	action: AgentRolloutAction
): { picks: Pick[]; byHand: string[] } {
	const all = devices.filter((d) =>
		action === 'update' ? d.agent?.version && d.agent.outdated : d.agent?.previous
	);
	return {
		picks: all.filter(reachable).map((d) => ({
			id: d.id,
			name: d.name,
			versions:
				action === 'update'
					? `v${d.agent?.version}`
					: `v${d.agent?.version} to v${d.agent?.previous}`,
			offline: !d.online
		})),
		byHand: all.filter((d) => !reachable(d)).map((d) => d.name)
	};
}

const states: Record<AgentRolloutMachine['state'], { label: string; status: Status }> = {
	waiting: { label: 'Waiting', status: 'unknown' },
	offline: { label: "Offline, done when it's back", status: 'unknown' },
	running: { label: 'Updating…', status: 'attention' },
	done: { label: 'Updated', status: 'online' },
	failed: { label: 'Failed', status: 'offline' },
	skipped: { label: 'Left as it was', status: 'unknown' }
};

export function machineState(
	m: AgentRolloutMachine,
	action: AgentRolloutAction
): { label: string; status: Status } {
	const { label, status } = states[m.state];
	if (action === 'rollback' && m.state === 'running') {
		return { label: 'Going back…', status };
	}
	return m.state === 'done' ? { label: `Now v${m.to}`, status } : { label, status };
}

const count = (r: AgentRollout, state: AgentRolloutMachine['state']) =>
	r.machines.filter((m) => m.state === state).length;

/** Whether Bield still waits for machines that are offline. */
export const waits = (r: AgentRollout) => !r.running && count(r, 'offline') > 0;

/** What a rollout is doing, or how it went. */
export function rolloutTitle(r: AgentRollout): string {
	const done = count(r, 'done');
	const back = r.action === 'rollback';
	if (r.running) {
		return `${back ? 'Taking agents back' : 'Updating agents'}: ${done} of ${r.machines.length} done`;
	}
	const failed = count(r, 'failed');
	const offline = count(r, 'offline');
	if (!done && !failed && !offline) {
		return back ? 'No agent went back' : 'No agent was updated';
	}
	const parts = [];
	if (done) {
		parts.push(back ? `Took ${plural(done, 'agent')} back` : `Updated ${plural(done, 'agent')}`);
	}
	if (failed) {
		parts.push(`${plural(failed, 'machine')} failed`);
	}
	if (offline) {
		parts.push(`${plural(offline, 'machine')} offline`);
	}
	return parts.join(', ');
}

/** What an admin should know about a rollout, after its title. */
export function rolloutNote(r: AgentRollout): string {
	if (r.halted) {
		return 'The first machine failed, so Bield left the others alone. The next try starts with another one.';
	}
	if (r.running && count(r, 'done') === 0 && r.machines.length > 1) {
		return 'One machine goes first. The others follow once its agent reports. You can close this page.';
	}
	if (r.running) {
		return 'You can close this page.';
	}
	return '';
}
