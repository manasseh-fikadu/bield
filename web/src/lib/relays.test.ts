import { describe, expect, test } from 'bun:test';
import { relayName } from './relays.js';

describe('relayName', () => {
	test.each([
		{ name: "one of Tailscale's", code: 'fra', want: 'Frankfurt (fra)' },
		{ name: "one of the tailnet's own", code: 'attic', want: 'attic' },
		{ name: 'none', code: undefined, want: undefined }
	])('$name', ({ code, want }) => {
		expect(relayName(code)).toBe(want);
	});
});
