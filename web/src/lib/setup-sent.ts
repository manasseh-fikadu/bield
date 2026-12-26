// When the overview sends an admin to the first-run setup. It's apart from
// setup.ts so the overview doesn't load all of the setup for it.

/**
 * Whether to send the caller to the setup: they're an admin, the hub says no
 * one has finished it, and they haven't been sent in this browser tab.
 */
export function shouldOpenSetup(
	admin: boolean,
	hub: { setupDone: boolean } | undefined,
	alreadySent: boolean
): boolean {
	return admin && hub !== undefined && !hub.setupDone && !alreadySent;
}

const sentKey = 'bield:setup-sent';

/** Whether this browser tab has been sent to the setup, or has left it. */
export function setupSent(): boolean {
	try {
		return sessionStorage.getItem(sentKey) === '1';
	} catch {
		// Storage can be off, such as in a private window. The setup then
		// opens again on the next visit to the overview, which is harmless.
		return false;
	}
}

/**
 * Remembers that this tab has been sent to the setup, so the overview doesn't
 * send it again, such as when an admin leaves without finishing, or finishes
 * before the hub's snapshot says so.
 */
export function markSetupSent(): void {
	try {
		sessionStorage.setItem(sentKey, '1');
	} catch {
		// See setupSent.
	}
}
