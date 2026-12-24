import { readFileSync } from 'node:fs';
import { expect, test } from 'bun:test';
import { healthyAttribute, healthyGreenKey } from './healthy.js';

test('the switch is stored under the same kind of key as the other preferences', () => {
	expect(healthyGreenKey).toBe('bield.healthy.green');
});

test('the green option points at the text green and skips the light theme', () => {
	const css = readFileSync(new URL('../routes/layout.css', import.meta.url), 'utf8');
	expect(css).toContain("html[data-healthy='green']:not([data-theme='light'])");
	expect(css).toContain('--color-healthy: var(--color-green-fg)');
	expect(css).toContain('--color-healthy: var(--color-lamp)');
	// Charts and map lines keep these. The green option must not rewrite them.
	expect(css).toContain('--color-track: #4a4e54;');
	expect(css).toContain('--color-lamp: #dde7f3;');
});

test.each([
	[false, null, null, null],
	[false, undefined, null, null],
	[false, '/', null, null],
	[false, '/', 'green', null],
	[true, null, null, 'green'],
	[true, '/', null, 'green'],
	[true, '/devices/[id]', null, 'green'],
	[true, '/design', null, 'green'],
	// The map in another dashboard goes by its address, not the switch.
	[false, '/embed/map', null, null],
	[true, '/embed/map', null, null],
	[false, '/embed/map', 'green', 'green'],
	[true, '/embed/map', 'green', 'green'],
	[true, '/embed/map', '', null],
	[true, '/embed/map', 'red', null]
] as const)(
	'data-healthy when enabled=%s on %s with ?healthy=%j is %s',
	(enabled, routeId, param, want) => {
		expect(healthyAttribute(enabled, routeId, param)).toBe(want);
	}
);
