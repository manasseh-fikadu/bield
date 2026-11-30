// What the desktop page needs besides noVNC: where to connect, what to say
// when a desktop closes, and the keysyms the phone keyboard sends. The view
// itself is desktop/DesktopView.svelte.

/** Where a desktop's connection is. */
export interface DesktopStatus {
	state: 'connecting' | 'open' | 'closed' | 'failed';
	/** Why it failed or closed. */
	message?: string;
}

/** The WebSocket that carries VNC between noVNC and the device's desktop. */
export function desktopURL(location: { protocol: string; host: string }, deviceId: string): string {
	const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
	return `${scheme}://${location.host}/api/devices/${encodeURIComponent(deviceId)}/desktop/connect`;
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

/** Keys the phone keyboard has buttons for, which a phone's own keyboard lacks. */
export const extraKeys: { label: string; keysym: number }[] = [
	{ label: 'Esc', keysym: 0xff1b },
	{ label: 'Tab', keysym: 0xff09 },
	{ label: '←', keysym: 0xff51 },
	{ label: '↑', keysym: 0xff52 },
	{ label: '↓', keysym: 0xff54 },
	{ label: '→', keysym: 0xff53 }
];
