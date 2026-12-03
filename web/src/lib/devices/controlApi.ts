// The requests that stop and restart what runs on a device.

import { mutate } from '#lib/api/client.js';
import type { ProcessStopResult, ServiceActionResult } from '#lib/api/types.js';
import { runDockerAction } from '#lib/docker/api.js';
import { controlCopy, type PendingControl } from './control.js';

/**
 * Does an action. If it fails, a toast says why and the error is thrown on.
 * It returns a sentence for a toast, such as "Stopped nginx".
 */
export async function runControl(
	deviceId: string,
	pending: PendingControl,
	allowProtected: boolean
): Promise<string> {
	const { target, action } = pending;
	const done = controlCopy(pending).done;
	const id = encodeURIComponent(deviceId);
	switch (target.kind) {
		case 'container': {
			const res = await runDockerAction(
				deviceId,
				target.id,
				action === 'restart' ? 'restart' : 'stop',
				allowProtected
			);
			return res.changed ? `${done} ${target.name}` : `${target.name} was stopped already`;
		}
		case 'service': {
			const res = await mutate<ServiceActionResult>(
				'POST',
				`devices/${id}/services/${action === 'restart' ? 'restart' : 'stop'}`,
				{
					unit: target.unit,
					user: target.user || undefined,
					allowProtected: allowProtected || undefined
				}
			);
			return `${done} ${res.unit}`;
		}
		case 'process': {
			const res = await mutate<ProcessStopResult>(
				'POST',
				`devices/${id}/processes/${target.pid}/stop`,
				{
					force: action === 'force-stop' || undefined,
					allowProtected: allowProtected || undefined
				}
			);
			return `${done} ${res.name} (PID ${res.pid})`;
		}
	}
}
