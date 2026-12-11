import { expect, test } from 'bun:test';
import {
	closedMessage,
	desktopURL,
	guacFailure,
	guacURL,
	keysymFor,
	keysymsFor,
	LinkMeter,
	qualityLevel
} from './desktop.js';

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
	[{ width: 1279.6, height: 800.2 }, '?width=1280&height=800'],
	[{ width: 0, height: 800 }, ''],
	[undefined, '']
])('desktopURL fits in %p', (fit, query) => {
	expect(desktopURL({ protocol: 'https:', host: 'b' }, 'laptop', fit)).toBe(
		'wss://b/api/devices/laptop/desktop/connect' + query
	);
});

test.each([
	['fast', null, 2],
	['fast', 150_000, 1],
	['fast', 400_000, 3],
	['fast', 1_000_000, 5],
	['fast', 10_000_000, 7],
	['sharp', null, 6],
	['sharp', 400_000, 5],
	['sharp', 10_000_000, 8]
] as const)('qualityLevel(%s, %p) = %d', (quality, rate, want) => {
	expect(qualityLevel(quality, rate)).toBe(want);
});

const request = new Uint8Array([3, 1, 0, 0, 0, 0, 5, 0, 3, 32]);

test('LinkMeter times an update from its first message to its last', () => {
	const m = new LinkMeter();
	m.sent(request, 0);
	// The update starts arriving after a round trip, which doesn't count.
	m.received(16_000, 700);
	for (let t = 800; t <= 1700; t += 100) {
		m.received(20_000, t);
	}
	m.sent(request, 1700);
	expect(m.rate).toBe(200_000);

	// The next is four times as fast, and drawing it before the next request
	// doesn't count. The rate is the average.
	m.received(16_000, 2500);
	m.received(200_000, 2750);
	m.sent(request, 3000);
	expect(m.rate).toBe(500_000);
});

test("LinkMeter leaves out what it can't time", () => {
	const m = new LinkMeter();
	// Small updates, and a whole update in one message.
	m.sent(request, 0);
	m.received(5_000, 500);
	m.received(5_000, 510);
	m.sent(request, 520);
	m.received(900_000, 1000);
	m.sent(request, 1010);
	// Messages that aren't update requests, such as a key, don't end one.
	m.received(1_000, 2000);
	m.received(100_000, 2500);
	m.sent(new Uint8Array([4, 1, 0, 0, 0, 0, 0, 0x61]), 2600);
	m.sent(new Uint8Array(request).buffer, 3000);
	expect(m.rate).toBe(200_000);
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

test("guacURL is the Windows desktop WebSocket, on the page's scheme", () => {
	expect(guacURL({ protocol: 'https:', host: 'bield.example.ts.net' }, 'pc 1')).toBe(
		'wss://bield.example.ts.net/api/devices/pc%201/desktop/guacamole'
	);
	expect(guacURL({ protocol: 'http:', host: '127.0.0.1:4700' }, 'pc')).toBe(
		'ws://127.0.0.1:4700/api/devices/pc/desktop/guacamole'
	);
});

test.each([
	[0x0301, 'Authentication failure (invalid credentials?)', 'turned down the name and password'],
	[0x0303, 'Credentials expired.', 'turned the account away: Credentials expired.'],
	[0x0207, 'Connection failed (server unreachable?)', "couldn't reach Remote Desktop"],
	[0x020b, 'An admin turned the desktop off', 'An admin turned the desktop off'],
	[0x0200, undefined, "Bield couldn't open it"]
])('guacFailure(%i, %p) says %p', (code, message, want) => {
	expect(guacFailure(code, message)).toContain(want);
});
