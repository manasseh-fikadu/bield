// The parts of the dashboard an admin can hide in Settings, under Features.
// The hub sends the switches in the snapshot's `hub`, since viewers can't
// read the settings. Hiding one only changes the app: its API routes still
// answer.

import type { FeatureSettings, Snapshot } from '#lib/api/types.js';

export type Feature = keyof FeatureSettings;

/** Every feature on, as a new Bield has them. */
export const allFeatures: FeatureSettings = {
	docker: true,
	terminal: true,
	files: true,
	vsCode: true,
	desktop: true,
	aiUsage: true,
	threads: true,
	inference: true,
	stats: true
};

/** The features in the order the Settings page lists them, with their names. */
export const featureNames: Record<Feature, string> = {
	docker: 'Docker',
	terminal: 'Terminal',
	files: 'Files',
	vsCode: 'VS Code',
	desktop: 'Desktop',
	aiUsage: 'AI usage',
	threads: 'Threads',
	inference: 'Inference',
	stats: 'Stats'
};

/** What the hub says to show, or every feature before the first snapshot. */
export function featuresOf(snapshot: Snapshot | null | undefined): FeatureSettings {
	return snapshot?.hub.features ?? allFeatures;
}

/** The pages that belong to a feature, by the route they start with. */
const pages: [string, Feature][] = [
	['/docker', 'docker'],
	['/terminal', 'terminal'],
	['/files', 'files'],
	['/desktop', 'desktop'],
	['/devices/coding', 'aiUsage'],
	['/threads', 'threads'],
	['/inference', 'inference']
];

/** The feature a route's page belongs to, such as `docker` for /docker/[name]. */
export function featureOfRoute(route: string): Feature | undefined {
	return pages.find(([prefix]) => route === prefix || route.startsWith(`${prefix}/`))?.[1];
}

/** The feature of a route's page, if an admin hid it. */
export function hiddenFeature(route: string, features: FeatureSettings): Feature | undefined {
	const f = featureOfRoute(route);
	return f && !features[f] ? f : undefined;
}
