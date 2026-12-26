// How the app words what a machine's GPUs are doing.

import type { GPU } from '#lib/api/types.js';
import { bytes, percent } from '#lib/format.js';

/** What a GPU is doing in a few words, such as "35% busy, 8.0 GB of 12.0 GB free". */
export function gpuText(g: GPU): string {
	if (g.asleep) {
		return 'asleep';
	}
	const parts: string[] = [];
	if (g.usage !== undefined) {
		parts.push(`${percent(g.usage)} busy`);
	}
	if (g.memory) {
		parts.push(`${bytes(g.memory.total - g.memory.used)} of ${bytes(g.memory.total)} free`);
	}
	return parts.join(', ');
}

/** A line about a machine's GPUs, or undefined if they say nothing. */
export function gpusText(gpus: GPU[] | undefined): string | undefined {
	return (
		(gpus ?? [])
			.map((g) => [g.name, gpuText(g)])
			.filter(([, text]) => text)
			.map(([name, text]) => `${name}: ${text}`)
			.join(' · ') || undefined
	);
}

/** The busiest of a machine's GPUs, or undefined if none says how busy it is. */
export function busiest(gpus: GPU[] | undefined): GPU | undefined {
	return (gpus ?? [])
		.filter((g) => g.usage !== undefined)
		.reduce<GPU | undefined>((a, g) => (a && a.usage! >= g.usage! ? a : g), undefined);
}
