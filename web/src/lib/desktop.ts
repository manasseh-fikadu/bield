// What the desktop page needs besides noVNC: where to connect, what to say
// when a desktop closes, and the keysyms the phone keyboard sends. The view
// itself is desktop/DesktopView.svelte.

/** Where a desktop's connection is. A Mac's waits in signin for a name and password. */
export interface DesktopStatus {
	state: 'signin' | 'connecting' | 'open' | 'closed' | 'failed';
	/** Why it failed or closed. */
	message?: string;
}

/**
 * How a desktop trades sharpness for speed. Fast scales the screen down on
 * the device to the size of the view, and lowers the JPEG quality when the
 * link is slow. Sharp sends the screen at its own size.
 */
export type DesktopQuality = 'fast' | 'sharp';

/**
 * The WebSocket that carries VNC between noVNC and the device's desktop. With
 * fit, the device scales its screen down to fit in it.
 */
export function desktopURL(
	location: { protocol: string; host: string },
	deviceId: string,
	fit?: { width: number; height: number }
): string {
	const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
	const url = `${scheme}://${location.host}/api/devices/${encodeURIComponent(deviceId)}/desktop/connect`;
	const w = Math.round(fit?.width ?? 0);
	const h = Math.round(fit?.height ?? 0);
	return w > 0 && h > 0 ? `${url}?width=${w}&height=${h}` : url;
}

/**
 * The WebSocket that sets up a desktop that comes as video (see
 * desktop/video-session.ts). A virtual desktop starts at size, if given.
 */
export function desktopVideoURL(
	location: { protocol: string; host: string },
	deviceId: string,
	size?: { width: number; height: number }
): string {
	return desktopURL(location, deviceId, size).replace('/desktop/connect', '/desktop/video');
}

/**
 * The JPEG quality, 0 to 9, to ask the device for, given how fast updates
 * come in, in bytes a second, or null before Bield knows.
 */
export function qualityLevel(quality: DesktopQuality, bytesPerSecond: number | null): number {
	const steps: [number, number][] =
		quality === 'fast'
			? [
					[200_000, 1],
					[600_000, 3],
					[2_000_000, 5],
					[Infinity, 7]
				]
			: [
					[1_000_000, 5],
					[Infinity, 8]
				];
	if (bytesPerSecond === null) {
		return quality === 'fast' ? 2 : 6;
	}
	return steps.find(([below]) => bytesPerSecond < below)?.[1] ?? 7;
}

/**
 * LinkMeter measures how fast the device's updates come in. noVNC asks for
 * an update, waits for it, and asks for the next once it has read it, so the
 * messages between one request and the next are one update. The time from
 * its first message to its last is how long it took to arrive, without the
 * round trip, the wait for the screen to change, or the time noVNC takes to
 * read and draw it. Updates too small to time are left out.
 */
export class LinkMeter {
	#first: number | null = null;
	#last = 0;
	#bytes = 0;
	#rate: number | null = null;

	/** Bytes a second, averaged over the last few updates, or null before one. */
	get rate(): number | null {
		return this.#rate;
	}

	/** Call with each message noVNC sends. */
	sent(data: ArrayBufferLike | ArrayBufferView, now: number) {
		const bytes = ArrayBuffer.isView(data)
			? new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
			: new Uint8Array(data);
		// A FramebufferUpdateRequest: type 3, and ten bytes long.
		if (bytes.length !== 10 || bytes[0] !== 3) {
			return;
		}
		if (this.#first !== null && this.#bytes >= 16_000 && this.#last > this.#first) {
			const sample = (this.#bytes * 1000) / (this.#last - this.#first);
			this.#rate = this.#rate === null ? sample : (this.#rate + sample) / 2;
		}
		this.#first = null;
		this.#bytes = 0;
	}

	/** Call with the size of each message that comes in. */
	received(bytes: number, now: number) {
		// The first message's bytes came in by the time it's seen, so the time
		// is from it, and its bytes don't count.
		if (this.#first === null) {
			this.#first = now;
		} else {
			this.#bytes += bytes;
			this.#last = now;
		}
	}
}

/**
 * What to say when a desktop closes. noVNC says only whether it closed
 * cleanly, and the hub closes it cleanly when no one used it for a while
 * or an admin turned it off, so a clean close says it may have been either.
 */
export function closedMessage(clean: boolean): string {
	return clean
		? 'The desktop closed. It closes when no one has used it for a while, and when an admin turns it off.'
		: "The connection dropped, or Bield couldn't open it.";
}

/** Keys that have a keysym of their own, by the name a KeyboardEvent gives them. */
const namedKeys: Record<string, number> = {
	Backspace: 0xff08,
	Tab: 0xff09,
	Enter: 0xff0d,
	Escape: 0xff1b,
	Delete: 0xffff,
	Home: 0xff50,
	ArrowLeft: 0xff51,
	ArrowUp: 0xff52,
	ArrowRight: 0xff53,
	ArrowDown: 0xff54,
	PageUp: 0xff55,
	PageDown: 0xff56,
	End: 0xff57
};

/**
 * The X keysym for a key, as KeyboardEvent.key names it: a named key, such
 * as Enter, or one character. Latin-1 characters are their own keysyms, and
 * the rest of Unicode is 0x01000000 plus the code point. It returns null for
 * anything else, such as Shift on its own.
 */
export function keysymFor(key: string): number | null {
	if (key in namedKeys) {
		return namedKeys[key];
	}
	const chars = [...key];
	if (chars.length !== 1) {
		return null;
	}
	const cp = chars[0].codePointAt(0) as number;
	if (cp === 0x0a || cp === 0x0d) {
		return namedKeys.Enter;
	}
	if (cp < 0x20 || (cp >= 0x7f && cp < 0xa0)) {
		return null;
	}
	return cp <= 0xff ? cp : 0x01000000 + cp;
}

/** The keysyms to type text with, one character at a time, leaving out what can't be typed. */
export function keysymsFor(text: string): number[] {
	const out: number[] = [];
	for (const ch of text) {
		const sym = keysymFor(ch);
		if (sym !== null) {
			out.push(sym);
		}
	}
	return out;
}

/**
 * Keys the phone keyboard has buttons for, which a phone's own keyboard
 * lacks, with their keysyms for VNC and scancodes for RDP.
 */
export const extraKeys: { label: string; keysym: number; scancode: number }[] = [
	{ label: 'Esc', keysym: 0xff1b, scancode: 0x01 },
	{ label: 'Tab', keysym: 0xff09, scancode: 0x0f },
	{ label: '←', keysym: 0xff51, scancode: 0xe04b },
	{ label: '↑', keysym: 0xff52, scancode: 0xe048 },
	{ label: '↓', keysym: 0xff54, scancode: 0xe050 },
	{ label: '→', keysym: 0xff53, scancode: 0xe04d }
];

/**
 * The WebSocket that carries RDP between IronRDP and the device's desktop,
 * which POST /api/devices/{id}/desktop/rdp opened.
 */
export function rdpURL(location: { protocol: string; host: string }, deviceId: string): string {
	const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
	return `${scheme}://${location.host}/api/devices/${encodeURIComponent(deviceId)}/desktop/rdp`;
}

/**
 * The WebSocket that carries the Guacamole protocol between
 * guacamole-common-js and guacd, for a Windows machine's desktop, which POST
 * /api/devices/{id}/desktop/guacamole opened. guacamole-common-js adds the
 * token.
 */
export function guacURL(location: { protocol: string; host: string }, deviceId: string): string {
	const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
	return `${scheme}://${location.host}/api/devices/${encodeURIComponent(deviceId)}/desktop/guacamole`;
}

/** What to say when a Windows desktop failed, from the Guacamole status guacd or the hub gave. */
export function guacFailure(code: number, message: string | undefined): string {
	switch (code) {
		case 0x0301:
			return 'Windows turned down the name and password. Use the name and password of an account on the machine, not a PIN.';
		case 0x0303:
			return message
				? `Windows turned the account away: ${message}`
				: 'Windows turned the account away.';
		case 0x0207:
		case 0x0208:
			return message
				? `Bield couldn't reach Remote Desktop: ${message}`
				: "Bield couldn't reach Remote Desktop.";
	}
	return message || closedMessage(false);
}
