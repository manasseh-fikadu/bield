/** Which way a reply to a ping came. */
export type Route = 'direct' | 'peer' | 'derp';

/** How many more pings Bield sends while the replies come through DERP. */
const DERP_RETRIES = 4;

/** The replies Bield waits for, given what each ping in turn would be answered with. */
export function heard(replies: Route[]): Route[] {
	const other = replies.findIndex((r) => r !== 'derp');
	return replies.slice(0, Math.min(other < 0 ? DERP_RETRIES : other, DERP_RETRIES) + 1);
}

/** Seconds between two heartbeats, and without one before a report is too old to trust. */
export const BEAT = 15;
export const STALE = 90;
/** Seconds that a condition has to be gone before its alert resolves. */
const RESOLVE = 60;
const WINDOW = 300;

/** An alert, as the numbers of the samples it was open for. It has no end while it's open. */
export interface Span {
	from: number;
	to?: number;
}

export interface Reading {
	average: (number | null)[];
	fresh: boolean[];
	/** The alerts Bield opens, and the ones a rule that looks at each sample would. */
	alerts: Span[];
	naive: Span[];
}

/** Runs the CPU rule over samples 15 seconds apart. null is a heartbeat that didn't come. */
export function judge(samples: (number | null)[], limit = 90): Reading {
	const out: Reading = { average: [], fresh: [], alerts: [], naive: [] };
	let last = -Infinity;
	let open: Span | null = null;
	let gone: number | null = null;
	let above: Span | null = null;
	samples.forEach((cpu, i) => {
		const now = i * BEAT;
		if (cpu !== null) {
			last = now;
		}
		const fresh = now - last <= STALE;
		let sum = 0;
		let n = 0;
		let oldest = now;
		for (let k = i; k >= 0 && now - k * BEAT <= WINDOW; k--) {
			const s = samples[k];
			if (s !== null && s !== undefined) {
				sum += s;
				n++;
				oldest = k * BEAT;
			}
		}
		// It takes three samples, that go back over most of the window.
		const average = fresh && n >= 3 && now - oldest >= WINDOW * 0.8 ? sum / n : null;
		out.average.push(average);
		out.fresh.push(fresh);

		if (average !== null && average >= limit) {
			gone = null;
			if (!open) {
				open = { from: i };
				out.alerts.push(open);
			}
		} else if (open) {
			if (!fresh) {
				gone = null;
			} else {
				gone ??= now;
				if (now - gone >= RESOLVE) {
					open.to = gone / BEAT;
					open = null;
					gone = null;
				}
			}
		}

		if (cpu !== null && cpu >= limit) {
			if (!above) {
				above = { from: i };
				out.naive.push(above);
			}
		} else if (above) {
			above.to = i;
			above = null;
		}
	});
	return out;
}

export const RANGES = ['24 hours', '7 days', '30 days', '90 days'] as const;
export type Range = (typeof RANGES)[number];

/** What a chart of one machine reads for a range, and how long that took (docs/benchmark.md). */
export function reads(range: Range) {
	const days = { '24 hours': 1, '7 days': 7, '30 days': 30, '90 days': 90 }[range];
	const fine = days <= 1;
	return {
		days,
		tier: fine ? ('5 min' as const) : ('1 hour' as const),
		rows: fine ? days * 288 : days * 24,
		raw: days * 2880,
		before: { 1: 12.7, 7: 24.5, 30: 26.3, 90: 28.5 }[days]!,
		after: { 1: 2.1, 7: 1.6, 30: 3.5, 90: 7.3 }[days]!
	};
}

/** Bytes between a program and the screen, in KiB. */
export interface Pipe {
	window: number;
	ssh: number;
	pty: number;
	/** What went through since the start, and how fast the program writes now, in KiB. */
	shown: number;
	rate: number;
}
export const FULL = { window: 1024, ssh: 2048, pty: 4 } as const;
/** KiB a second that the program would write if nothing held it up. */
export const WRITES = 1800;

/** Moves output from a program to a screen that draws so many KiB a second. */
export function flow(p: Pipe, draws: number, dt: number, writes = WRITES): Pipe {
	const n = { ...p };
	const move = (from: 'window' | 'ssh' | 'pty', most: number) => {
		const k = Math.min(n[from], most);
		n[from] -= k;
		return k;
	};
	n.shown += move('window', draws * dt);
	n.window += move('ssh', Math.min(4000 * dt, FULL.window - n.window));
	const room = FULL.ssh - n.ssh;
	const wrote = Math.min(writes * dt, room + FULL.pty - n.pty);
	const through = Math.min(room, n.pty + wrote);
	n.ssh += through;
	n.pty = Math.max(0, n.pty + wrote - through);
	n.rate = dt ? wrote / dt : 0;
	return n;
}
