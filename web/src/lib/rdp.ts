// What the RDP view needs besides IronRDP: the scancodes of the keyboard's
// keys, and how a key press becomes an RDP key or a Unicode character. The
// view itself is desktop/RdpView.svelte.

/**
 * The scancodes of a PC keyboard's keys, by KeyboardEvent.code. Extended
 * keys have 0xE0 in their high byte, as IronRDP takes them.
 */
const scancodes: Record<string, number> = {
	Escape: 0x01,
	Digit1: 0x02,
	Digit2: 0x03,
	Digit3: 0x04,
	Digit4: 0x05,
	Digit5: 0x06,
	Digit6: 0x07,
	Digit7: 0x08,
	Digit8: 0x09,
	Digit9: 0x0a,
	Digit0: 0x0b,
	Minus: 0x0c,
	Equal: 0x0d,
	Backspace: 0x0e,
	Tab: 0x0f,
	KeyQ: 0x10,
	KeyW: 0x11,
	KeyE: 0x12,
	KeyR: 0x13,
	KeyT: 0x14,
	KeyY: 0x15,
	KeyU: 0x16,
	KeyI: 0x17,
	KeyO: 0x18,
	KeyP: 0x19,
	BracketLeft: 0x1a,
	BracketRight: 0x1b,
	Enter: 0x1c,
	ControlLeft: 0x1d,
	KeyA: 0x1e,
	KeyS: 0x1f,
	KeyD: 0x20,
	KeyF: 0x21,
	KeyG: 0x22,
	KeyH: 0x23,
	KeyJ: 0x24,
	KeyK: 0x25,
	KeyL: 0x26,
	Semicolon: 0x27,
	Quote: 0x28,
	Backquote: 0x29,
	ShiftLeft: 0x2a,
	Backslash: 0x2b,
	KeyZ: 0x2c,
	KeyX: 0x2d,
	KeyC: 0x2e,
	KeyV: 0x2f,
	KeyB: 0x30,
	KeyN: 0x31,
	KeyM: 0x32,
	Comma: 0x33,
	Period: 0x34,
	Slash: 0x35,
	ShiftRight: 0x36,
	NumpadMultiply: 0x37,
	AltLeft: 0x38,
	Space: 0x39,
	CapsLock: 0x3a,
	F1: 0x3b,
	F2: 0x3c,
	F3: 0x3d,
	F4: 0x3e,
	F5: 0x3f,
	F6: 0x40,
	F7: 0x41,
	F8: 0x42,
	F9: 0x43,
	F10: 0x44,
	ScrollLock: 0x46,
	Numpad7: 0x47,
	Numpad8: 0x48,
	Numpad9: 0x49,
	NumpadSubtract: 0x4a,
	Numpad4: 0x4b,
	Numpad5: 0x4c,
	Numpad6: 0x4d,
	NumpadAdd: 0x4e,
	Numpad1: 0x4f,
	Numpad2: 0x50,
	Numpad3: 0x51,
	Numpad0: 0x52,
	NumpadDecimal: 0x53,
	IntlBackslash: 0x56,
	F11: 0x57,
	F12: 0x58,
	IntlRo: 0x73,
	IntlYen: 0x7d,
	NumpadEnter: 0xe01c,
	ControlRight: 0xe01d,
	NumpadDivide: 0xe035,
	PrintScreen: 0xe037,
	AltRight: 0xe038,
	NumLock: 0xe045,
	Pause: 0xe046,
	Home: 0xe047,
	ArrowUp: 0xe048,
	PageUp: 0xe049,
	ArrowLeft: 0xe04b,
	ArrowRight: 0xe04d,
	End: 0xe04f,
	ArrowDown: 0xe050,
	PageDown: 0xe051,
	Insert: 0xe052,
	Delete: 0xe053,
	MetaLeft: 0xe05b,
	MetaRight: 0xe05c,
	// Firefox before 118 called the Windows keys OS.
	OSLeft: 0xe05b,
	OSRight: 0xe05c,
	ContextMenu: 0xe05d
};

/** The scancode of the key KeyboardEvent.code names, or null for one Bield doesn't know. */
export function scancodeFor(code: string): number | null {
	return scancodes[code] ?? null;
}

const modifierCodes = new Set([
	'ControlLeft',
	'ControlRight',
	'AltLeft',
	'AltRight',
	'ShiftLeft',
	'ShiftRight',
	'MetaLeft',
	'MetaRight',
	'OSLeft',
	'OSRight'
]);

/** A key as the desktop gets it: a scancode, or a character. */
export type RdpKey = { scancode: number } | { unicode: string };

/**
 * How a key press goes to the desktop. A key that makes a character with
 * nothing but Shift or AltGr held goes as that character, so the desktop
 * types what the browser's keyboard layout says, whatever its own layout.
 * GNOME, for one, drops Shift from scancodes that come with it. The rest
 * (Ctrl+C, arrows, F-keys and the modifiers themselves) go as scancodes. It
 * returns null for a key with neither.
 */
export function rdpKey(
	e: Pick<KeyboardEvent, 'key' | 'code' | 'ctrlKey' | 'altKey' | 'metaKey' | 'getModifierState'>
): RdpKey | null {
	const altGr = e.getModifierState('AltGraph');
	const chord = e.metaKey || (e.ctrlKey && !altGr) || (e.altKey && !altGr);
	if ([...e.key].length === 1 && !chord && !modifierCodes.has(e.code)) {
		return { unicode: e.key };
	}
	const scancode = scancodeFor(e.code);
	return scancode === null ? null : { scancode };
}

/** Whether two keys are the same, to release the one that was pressed. */
export function sameKey(a: RdpKey, b: RdpKey): boolean {
	return 'scancode' in a && 'scancode' in b
		? a.scancode === b.scancode
		: 'unicode' in a && 'unicode' in b && a.unicode === b.unicode;
}

/** The keys to type text with, a character at a time, with Enter for a line break. */
export function keysFor(text: string): RdpKey[] {
	const out: RdpKey[] = [];
	for (const ch of text.replace(/\r\n?/g, '\n')) {
		if (ch === '\n') {
			out.push({ scancode: scancodes.Enter });
		} else if (ch === '\t') {
			out.push({ scancode: scancodes.Tab });
		} else if ((ch.codePointAt(0) as number) >= 0x20) {
			out.push({ unicode: ch });
		}
	}
	return out;
}

/** The keys Ctrl+Alt+Del presses, in order. */
export const ctrlAltDel = [scancodes.ControlLeft, scancodes.AltLeft, scancodes.Delete];

/**
 * Where a pointer is on the desktop, given where it is in the canvas that
 * shows it, which CSS may have scaled. It keeps it on the desktop.
 */
export function desktopPoint(
	clientX: number,
	clientY: number,
	rect: { left: number; top: number; width: number; height: number },
	size: { width: number; height: number }
): { x: number; y: number } {
	const clamp = (v: number, max: number) =>
		Math.min(Math.max(Math.round(v), 0), Math.max(max - 1, 0));
	return {
		x: clamp(rect.width ? ((clientX - rect.left) * size.width) / rect.width : 0, size.width),
		y: clamp(rect.height ? ((clientY - rect.top) * size.height) / rect.height : 0, size.height)
	};
}

/** IronRDP numbers mouse buttons as PointerEvent.button does. */
export function rdpButton(button: number): number | null {
	return button >= 0 && button <= 4 ? button : null;
}

/**
 * What to say when Bield couldn't open an RDP desktop, from IronRDP's error
 * kind and the HTTP status the hub answered, if any.
 */
export function rdpFailure(
	kind: number | undefined,
	httpStatus: number | undefined,
	detail: string
): string {
	switch (httpStatus) {
		case 403:
			return 'That desktop was already opened, or it waited too long. Reconnect to open it again.';
		case 410:
			return 'An admin closed the desktop.';
	}
	// IronErrorKind: 1 WrongPassword, 2 LogonFailure, 3 AccessDenied, 6 NegotiationFailure.
	switch (kind) {
		case 1:
		case 2:
			return 'The desktop turned down the user name and password. If you changed them in Desktop Sharing, reconnect.';
		case 3:
			return 'The desktop turned Bield away.';
		case 6:
			return "Bield and the desktop couldn't agree on how to connect. " + detail;
	}
	return detail || "Bield couldn't open the desktop.";
}
