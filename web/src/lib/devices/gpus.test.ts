import { describe, expect, test } from 'bun:test';
import { busiest, gpusText, gpuText } from './gpus.js';

const gib = 2 ** 30;
const nvidia = { name: 'NVIDIA A2', usage: 35.4, memory: { used: 4 * gib, total: 16 * gib } };

describe('gpuText', () => {
	test('says how busy a GPU is and how much memory is left', () => {
		expect(gpuText(nvidia)).toBe('35% busy, 12.0 GB of 16.0 GB free');
		expect(gpuText({ name: 'Intel', usage: 4 })).toBe('4% busy');
		expect(gpuText({ name: 'AMD', usage: 0, asleep: true })).toBe('asleep');
		expect(gpuText({ name: 'NVIDIA', temp: 42 })).toBe('');
	});
});

describe('gpusText', () => {
	test('leaves out GPUs that say nothing', () => {
		expect(gpusText([nvidia, { name: 'NVIDIA', temp: 42 }, { name: 'Intel', usage: 4 }])).toBe(
			'NVIDIA A2: 35% busy, 12.0 GB of 16.0 GB free · Intel: 4% busy'
		);
		expect(gpusText([{ name: 'NVIDIA' }])).toBeUndefined();
		expect(gpusText(undefined)).toBeUndefined();
	});
});

describe('busiest', () => {
	test('picks the first of the busiest', () => {
		expect(busiest([{ name: 'a' }, { name: 'b', usage: 0 }, nvidia])).toBe(nvidia);
		expect(busiest([{ name: 'a' }])).toBeUndefined();
		expect(busiest([])).toBeUndefined();
	});
});
