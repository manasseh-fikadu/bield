// How the Activity page reads the log: by day, with events that are about the
// same thing, such as a container that crashed, its alert, and the alert
// resolving, in one row.

import type { Event } from './api/types.js';

/** A row of the log: an event, and the ones before it that it follows on from. */
export interface EventRow {
	event: Event;
	/** The newest first. */
	earlier: Event[];
}

/** The rows of a day, in the browser's time zone. */
export interface EventDay {
	/** When the day starts, in Unix milliseconds. */
	at: number;
	rows: EventRow[];
}

/** The longest time between two events in a row. */
const foldWithin = 3_600_000;

/**
 * What an event is about, or null if it stands on its own. What a person did
 * always does. The hub writes the same few sentences for each kind, so they
 * say which machine, agent or container it was.
 */
function subject(e: Event): string | null {
	if (e.actor) {
		return null;
	}
	const text = e.message.replace(/^Resolved: /, '');
	const on = e.deviceId ?? '';
	const container = /^Container (\S+) /.exec(text);
	if (container && (e.kind === 'container' || e.kind === 'alert')) {
		return `container:${on}:${container[1]}`;
	}
	if (/ (is offline|came online|went offline)$/.test(text)) {
		return `online:${on}`;
	}
	if (/^(The agent|Agent) on .+ (stopped reporting|is reporting again)$/.test(text)) {
		return `agent:${on}`;
	}
	if (e.kind !== 'alert') {
		return null;
	}
	// A disk that was 91% full when its alert opened can be 88% full when it resolves.
	const title = text
		.replace(/ \d+% full on /, ' full on ')
		.replace(/ expires in \d+ ?\w+$/, ' expires');
	return `alert:${on}:${title}`;
}

function startOfDay(at: string): number {
	const d = new Date(at);
	return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/** Events, the newest first, as days of rows. */
export function eventDays(events: Event[]): EventDay[] {
	const days: EventDay[] = [];
	let open = new Map<string, EventRow>();
	for (const e of events) {
		const at = startOfDay(e.at);
		let day = days.at(-1);
		if (day?.at !== at) {
			day = { at, rows: [] };
			days.push(day);
			open = new Map();
		}
		const about = subject(e);
		const row = about === null ? undefined : open.get(about);
		const next = row && (row.earlier.at(-1) ?? row.event);
		if (row && next && Date.parse(next.at) - Date.parse(e.at) <= foldWithin) {
			row.earlier.push(e);
			continue;
		}
		const fresh: EventRow = { event: e, earlier: [] };
		day.rows.push(fresh);
		if (about !== null) {
			open.set(about, fresh);
		}
	}
	return days;
}

/** A day's heading: Today, Yesterday, or a date such as Thu, Dec 24. */
export function dayText(at: number, now: number): string {
	const today = startOfDay(new Date(now).toISOString());
	if (at === today) {
		return 'Today';
	}
	const d = new Date(today);
	if (at === new Date(d.getFullYear(), d.getMonth(), d.getDate() - 1).getTime()) {
		return 'Yesterday';
	}
	return new Date(at).toLocaleDateString(undefined, {
		weekday: 'short',
		month: 'short',
		day: 'numeric'
	});
}
