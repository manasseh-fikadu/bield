// The threads route: the live threads of the coding tools on every machine.

import { request } from '#lib/api/client.js';
import type { ThreadList } from '#lib/api/types.js';

/** Every machine's live threads, which the page picks from itself. */
export function getThreads(): Promise<ThreadList> {
	return request('GET', 'threads');
}
