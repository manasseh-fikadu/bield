import { describe, expect, test } from 'bun:test';
import type { Device } from '#lib/api/types.js';
import { agentIgnoresPorts, parsePorts } from './runnerPorts.js';

describe('parsePorts', () => {
	test('reads ports with commas or spaces between them, each once', () => {
		expect(parsePorts('')).toEqual({ ports: [], problem: '' });
		expect(parsePorts(' 9000, 9001 9000,')).toEqual({ ports: [9000, 9001], problem: '' });
	});

	test('says what is wrong', () => {
		for (const text of ['0', '65536', '9000-9005', '1e3', 'all']) {
			expect(parsePorts(text).problem).toContain('from 1 to 65535');
		}
		expect(parsePorts('1 2 3 4 5 6 7 8 9 10').problem).toBe('');
		expect(parsePorts('1 2 3 4 5 6 7 8 9 10 11').problem).toContain('at most 10');
	});
});

test('agents before 1.8.0 ignore the ports', () => {
	const device = (version?: string) =>
		({ agent: version === undefined ? undefined : { version } }) as Pick<Device, 'agent'>;
	expect(agentIgnoresPorts(device('1.7.1'))).toBe(true);
	expect(agentIgnoresPorts(device('1.8.0'))).toBe(false);
	expect(agentIgnoresPorts(device(''))).toBe(false);
	expect(agentIgnoresPorts(device())).toBe(false);
});
