import { SvelteSet } from 'svelte/reactivity';

/**
 * The processes Stop was sent to, as "device:pid". Their menus offer Force
 * stop, for one that ignores SIGTERM.
 */
export const termSent = new SvelteSet<string>();
