import { describe, expect, test } from 'bun:test';
import type { Snapshot } from '#lib/api/types.js';
import { allFeatures, featureOfRoute, featuresOf, hiddenFeature } from './features.js';
import { navFor, pagesFor } from './shell/nav.js';

describe('featureOfRoute', () => {
	test.each([
		['/docker', 'docker'],
		['/docker/[name]', 'docker'],
		['/terminal', 'terminal'],
		['/files', 'files'],
		['/desktop', 'desktop'],
		['/devices/coding', 'aiUsage'],
		['/threads', 'threads'],
		['/inference', 'inference'],
		['/devices', undefined],
		['/devices/[id]', undefined],
		['/dockerish', undefined],
		['/', undefined]
	])('%s belongs to %p', (route, want) => {
		expect(featureOfRoute(route)).toBe(want as never);
	});
});

describe('hiddenFeature', () => {
	test.each([
		['a page of a hidden feature', '/threads', { threads: false }, 'threads'],
		['a page of a shown feature', '/threads', { docker: false }, undefined],
		['a page of no feature', '/alerts', { threads: false }, undefined]
	])('%s', (_name, route, off, want) => {
		expect(hiddenFeature(route, { ...allFeatures, ...off })).toBe(want as never);
	});
});

describe('featuresOf', () => {
	test('every feature is on before the first snapshot', () => {
		expect(featuresOf(null)).toEqual(allFeatures);
	});

	test('the hub says which are on', () => {
		const features = { ...allFeatures, files: false };
		expect(featuresOf({ hub: { features } } as Snapshot)).toEqual(features);
	});
});

describe('navFor', () => {
	const hrefs = (admin: boolean, off: Partial<typeof allFeatures> = {}) =>
		pagesFor(admin, { ...allFeatures, ...off }).map((p): string => p.href);

	test.each([
		[
			'an admin with every feature',
			true,
			{},
			[
				'/',
				'/devices',
				'/alerts',
				'/checks',
				'/threads',
				'/inference',
				'/docker',
				'/terminal',
				'/files',
				'/activity',
				'/settings'
			]
		],
		[
			'a viewer with every feature',
			false,
			{},
			['/', '/devices', '/alerts', '/checks', '/threads', '/inference', '/docker', '/activity']
		],
		[
			'an admin without Threads and Docker',
			true,
			{ threads: false, docker: false },
			[
				'/',
				'/devices',
				'/alerts',
				'/checks',
				'/inference',
				'/terminal',
				'/files',
				'/activity',
				'/settings'
			]
		]
	])('%s', (_name, admin, off, want) => {
		expect(hrefs(admin, off)).toEqual(want);
	});

	test('a section with nothing left goes', () => {
		const sections = navFor(true, { ...allFeatures, docker: false }).map((s) => s.label);
		expect(sections).toEqual(['Monitor', 'Access', 'System']);
	});
});
