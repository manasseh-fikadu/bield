/** How long an upload may send nothing. Connecting to a machine takes up to 15 seconds. */
export const STALL_MS = 60_000;

/** Why an upload that sends nothing was given up on. */
export const STALLED =
	'The upload stopped partway. If Bield is behind a proxy, the proxy may not take files this big';

/** What to say about an answer to an upload that didn't come from Bield. */
export function proxyError(status: number, statusText: string): string {
	if (status === 413) {
		return "The proxy in front of Bield doesn't take files this big";
	}
	return `${status} ${statusText}`.trim();
}

/**
 * Calls `onStall` once if an upload of `total` bytes sends nothing for STALL_MS. Chromium
 * doesn't tell a page about an answer that comes before the whole file is sent, so a proxy that
 * refuses the file and stops reading would leave the upload waiting forever. Once everything is
 * sent there's no limit, since Bield may still be writing the file.
 */
export function watchStall(total: number, onStall: () => void) {
	let last = 0;
	let timer = total > 0 ? setTimeout(onStall, STALL_MS) : undefined;
	return {
		progress(sent: number): void {
			if (sent <= last) {
				return;
			}
			last = sent;
			clearTimeout(timer);
			if (sent < total) {
				timer = setTimeout(onStall, STALL_MS);
			}
		},
		stop(): void {
			clearTimeout(timer);
		}
	};
}
