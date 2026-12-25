import { afterEach, beforeEach, expect, jest, test } from 'bun:test';
import { proxyError, STALL_MS, watchStall } from './stall.js';

beforeEach(() => {
	jest.useFakeTimers();
});
afterEach(() => {
	jest.useRealTimers();
});

const wait = (ms: number) => jest.advanceTimersByTime(ms);

test.each<[string, (w: ReturnType<typeof watchStall>) => void, number]>([
	['nothing is ever sent', () => wait(STALL_MS), 1],
	['it is not over yet', () => wait(STALL_MS - 1), 0],
	[
		'it goes on slowly',
		(w) => {
			for (let sent = 1; sent < 10; sent++) {
				wait(STALL_MS - 1);
				w.progress(sent);
			}
		},
		0
	],
	[
		'it stops partway',
		(w) => {
			w.progress(50);
			wait(STALL_MS);
		},
		1
	],
	[
		'the same progress is reported again',
		(w) => {
			w.progress(50);
			wait(STALL_MS - 1);
			w.progress(50);
			wait(1);
		},
		1
	],
	[
		'everything is sent, and Bield is still writing it',
		(w) => {
			w.progress(100);
			wait(STALL_MS * 10);
		},
		0
	],
	[
		'it ended',
		(w) => {
			w.progress(50);
			w.stop();
			wait(STALL_MS);
		},
		0
	]
])('counts stalls when %s', (_, run, want) => {
	const onStall = jest.fn();
	run(watchStall(100, onStall));
	expect(onStall).toHaveBeenCalledTimes(want);
});

test('an empty file has nothing to send', () => {
	const onStall = jest.fn();
	watchStall(0, onStall);
	wait(STALL_MS);
	expect(onStall).not.toHaveBeenCalled();
});

test.each([
	[413, 'Payload Too Large', "The proxy in front of Bield doesn't take files this big"],
	[413, '', "The proxy in front of Bield doesn't take files this big"],
	[502, 'Bad Gateway', '502 Bad Gateway'],
	[530, '', '530']
])('explains a %d from a proxy', (status, text, want) => {
	expect(proxyError(status, text)).toBe(want);
});
