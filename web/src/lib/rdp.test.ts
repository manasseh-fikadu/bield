import { expect, test } from 'bun:test';
import { rdpURL } from './desktop.js';
import { desktopPoint, keysFor, rdpFailure, rdpKey, sameKey, scancodeFor } from './rdp.js';

function key(
	k: string,
	code: string,
	mods: { ctrl?: boolean; alt?: boolean; meta?: boolean; altGr?: boolean } = {}
) {
	return {
		key: k,
		code,
		ctrlKey: !!mods.ctrl,
		altKey: !!mods.alt,
		metaKey: !!mods.meta,
		getModifierState: (m: string) => m === 'AltGraph' && !!mods.altGr
	};
}

test.each([
	['a letter', key('a', 'KeyA'), { unicode: 'a' }],
	['a capital, with Shift', key('A', 'KeyA'), { unicode: 'A' }],
	['what the layout makes', key('é', 'Digit2'), { unicode: 'é' }],
	[
		'AltGr, which is Ctrl+Alt on Windows',
		key('@', 'KeyQ', { ctrl: true, alt: true, altGr: true }),
		{ unicode: '@' }
	],
	['Ctrl+C', key('c', 'KeyC', { ctrl: true }), { scancode: 0x2e }],
	['Alt+Tab', key('Tab', 'Tab', { alt: true }), { scancode: 0x0f }],
	['Shift itself', key('Shift', 'ShiftLeft'), { scancode: 0x2a }],
	['an arrow', key('ArrowLeft', 'ArrowLeft'), { scancode: 0xe04b }],
	['the Windows key', key('Meta', 'MetaLeft', { meta: true }), { scancode: 0xe05b }],
	["a key Bield doesn't know", key('Unidentified', 'Lang9'), null]
])('rdpKey: %s', (_, e, want) => {
	expect(rdpKey(e)).toEqual(want);
});

test('scancodeFor', () => {
	expect(scancodeFor('Enter')).toBe(0x1c);
	expect(scancodeFor('OSLeft')).toBe(scancodeFor('MetaLeft'));
	expect(scancodeFor('nothing')).toBeNull();
});

test('sameKey', () => {
	expect(sameKey({ scancode: 1 }, { scancode: 1 })).toBe(true);
	expect(sameKey({ unicode: 'a' }, { unicode: 'a' })).toBe(true);
	expect(sameKey({ unicode: 'a' }, { unicode: 'A' })).toBe(false);
	expect(sameKey({ scancode: 0x1e }, { unicode: 'a' })).toBe(false);
});

test('keysFor', () => {
	expect(keysFor('hi\r\n\tö\u0007')).toEqual([
		{ unicode: 'h' },
		{ unicode: 'i' },
		{ scancode: 0x1c },
		{ scancode: 0x0f },
		{ unicode: 'ö' }
	]);
});

test.each([
	['the middle, scaled', 150, 100, { x: 640, y: 400 }],
	['the corner', 50, 50, { x: 0, y: 0 }],
	['past the edge', 400, 300, { x: 1279, y: 799 }]
])('desktopPoint: %s', (_, x, y, want) => {
	expect(
		desktopPoint(x, y, { left: 50, top: 50, width: 200, height: 100 }, { width: 1280, height: 800 })
	).toEqual(want);
});

test('rdpFailure', () => {
	expect(rdpFailure(4, 403, '')).toContain('already opened');
	expect(rdpFailure(4, 410, '')).toBe('An admin closed the desktop.');
	expect(rdpFailure(1, undefined, '')).toContain('user name and password');
	expect(rdpFailure(0, undefined, 'it broke')).toBe('it broke');
	expect(rdpFailure(0, undefined, '')).toBe("Bield couldn't open the desktop.");
});

test('rdpURL', () => {
	expect(rdpURL({ protocol: 'https:', host: 'bield.example.ts.net' }, 'a b')).toBe(
		'wss://bield.example.ts.net/api/devices/a%20b/desktop/rdp'
	);
});
