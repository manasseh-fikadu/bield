import { expect, test } from 'bun:test';
import { closedMessage, desktopURL, keysymFor, keysymsFor } from './desktop.js';

test.each([
	[
		'http:',
		'bield.example.ts.net',
		'laptop',
		'ws://bield.example.ts.net/api/devices/laptop/desktop/connect'
	],
	[
		'https:',
		'bield.example.ts.net',
		'n1 2/3',
		'wss://bield.example.ts.net/api/devices/n1%202%2F3/desktop/connect'
	]
])('desktopURL(%s, %s, %s)', (protocol, host, id, want) => {
	expect(desktopURL({ protocol, host }, id)).toBe(want);
});

test.each([
	['a', 0x61],
	['Z', 0x5a],
	[' ', 0x20],
	['~', 0x7e],
	['é', 0xe9],
	['€', 0x010020ac],
	['😀', 0x0101f600],
	['Enter', 0xff0d],
	['\n', 0xff0d],
	['Backspace', 0xff08],
	['ArrowLeft', 0xff51],
	['Shift', null],
	['\u0007', null],
	['ab', null],
	['', null]
])('keysymFor(%p)', (key, want) => {
	expect(keysymFor(key)).toBe(want);
});

test.each([
	['hi there', [0x68, 0x69, 0x20, 0x74, 0x68, 0x65, 0x72, 0x65]],
	['a\nb', [0x61, 0xff0d, 0x62]],
	['x\u0000y', [0x78, 0x79]],
	['', []]
])('keysymsFor(%p)', (text, want) => {
	expect(keysymsFor(text)).toEqual(want);
});

test.each([
	[
		true,
		'The desktop closed. It closes when no one has used it for a while, and when an admin turns it off.'
	],
	[false, "The connection dropped, or Bield couldn't open it."]
])('closedMessage(%p)', (clean, want) => {
	expect(closedMessage(clean)).toBe(want);
});
