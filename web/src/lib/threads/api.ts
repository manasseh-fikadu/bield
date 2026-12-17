// The threads route: the live threads of the coding tools on every machine.

import { mutate, request } from '#lib/api/client.js';
import type { ThreadList, ThreadStopResult } from '#lib/api/types.js';

/** Every machine's live threads, which the page picks from itself. */
export function getThreads(): Promise<ThreadList> {
	return request('GET', 'threads');
}

/**
 * Sends a thread's process SIGTERM, or SIGKILL if one didn't stop it. If it
 * fails, a toast says why and the error is thrown on.
 */
export function stopThread(deviceId: string, id: string): Promise<ThreadStopResult> {
	return mutate('POST', `threads/${encodeURIComponent(deviceId)}/${encodeURIComponent(id)}/stop`);
}
