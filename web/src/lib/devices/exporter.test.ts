import { expect, test } from 'bun:test';
import { knowsUsage, parseExporterPort, takesExporter } from './exporter.js';

test.each([
	{ text: '', port: 0, ok: true },
	{ text: ' 9100 ', port: 9100, ok: true },
	{ text: '65535', port: 65535, ok: true },
	{ text: '0', port: 0, ok: false },
	{ text: '65536', port: 0, ok: false },
	{ text: '9100, 9200', port: 0, ok: false },
	{ text: '1e3', port: 0, ok: false }
])('the port in "$text"', ({ text, port, ok }) => {
	const got = parseExporterPort(text);
	expect(got.port).toBe(port);
	expect(got.problem === '').toBe(ok);
});

test.each([
	{ name: 'a server', os: 'linux', want: true },
	{ name: 'a Mac', os: 'macOS', want: true },
	{ name: 'a phone', os: 'android', want: false },
	{ name: "Bield's node", os: 'linux', self: true, want: false },
	{ name: "Bield's machine", os: 'linux', measuredBy: 'hub' as const, want: false }
])('takesExporter of $name', ({ os, self = false, measuredBy, want }) => {
	expect(takesExporter({ os, self, measuredBy })).toBe(want);
});

test('a node_exporter says nothing of what runs', () => {
	expect(knowsUsage({ measuredBy: 'agent' })).toBe(true);
	expect(knowsUsage({ measuredBy: 'hub' })).toBe(true);
	expect(knowsUsage({ measuredBy: 'node_exporter' })).toBe(false);
	expect(knowsUsage({})).toBe(false);
});
