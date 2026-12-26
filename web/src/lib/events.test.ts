import { describe, expect, test } from 'bun:test';
import type { Event, EventKind } from './api/types.js';
import { dayText, eventDays } from './events.js';

const noon = new Date(2026, 11, 24, 12).getTime();

/** An event some minutes before noon. */
function event(
	minutes: number,
	kind: EventKind,
	message: string,
	over: Partial<Event> = {}
): Event {
	return {
		id: 10_000 - minutes,
		at: new Date(noon - minutes * 60_000).toISOString(),
		level: 'info',
		kind,
		message,
		deviceId: 'nas',
		...over
	};
}

function read(events: Event[]) {
	return eventDays(events).map((d) =>
		d.rows.map((r) => [r.event.message, ...r.earlier.map((e) => e.message)])
	);
}

describe('eventDays', () => {
	test('puts a container, its alert and the alert resolving in one row', () => {
		expect(
			read([
				event(1, 'alert', 'Resolved: Container web crashed (exit 1)'),
				event(2, 'container', 'Container web started'),
				event(3, 'container', 'Container db started'),
				event(4, 'alert', 'Container web crashed (exit 1)'),
				event(5, 'container', 'Container web crashed (exit 1)')
			])
		).toEqual([
			[
				[
					'Resolved: Container web crashed (exit 1)',
					'Container web started',
					'Container web crashed (exit 1)',
					'Container web crashed (exit 1)'
				],
				['Container db started']
			]
		]);
	});

	test.each([
		{
			name: 'a machine that came back',
			events: [
				event(1, 'alert', 'Resolved: NAS is offline'),
				event(2, 'device', 'NAS came online'),
				event(9, 'alert', 'NAS is offline'),
				event(12, 'device', 'NAS went offline')
			],
			rows: 1
		},
		{
			name: 'an alert whose number changed',
			events: [
				event(1, 'alert', 'Resolved: Disk 88% full on NAS'),
				event(30, 'alert', 'Disk 91% full on NAS')
			],
			rows: 1
		},
		{
			name: 'a key that expires sooner',
			events: [
				event(1, 'alert', 'Tailscale key of NAS expires in 23h'),
				event(30, 'alert', 'Tailscale key of NAS expires in 1 day')
			],
			rows: 1
		},
		{
			name: 'two disks whose names have numbers',
			events: [
				event(1, 'alert', 'Disk /mnt/disk1 91% full on NAS'),
				event(2, 'alert', 'Disk /mnt/disk2 91% full on NAS')
			],
			rows: 2
		},
		{
			name: 'the same on two machines',
			events: [
				event(1, 'device', 'NAS went offline'),
				event(2, 'device', 'Pi went offline', { deviceId: 'pi' })
			],
			rows: 2
		},
		{
			name: 'hours apart',
			events: [event(1, 'device', 'NAS came online'), event(90, 'device', 'NAS went offline')],
			rows: 2
		},
		{
			name: 'what a person did',
			events: [
				event(1, 'container', 'Container web started', { actor: 'alex@example.com' }),
				event(2, 'container', 'Container web stopped')
			],
			rows: 2
		},
		{
			name: 'events with no subject',
			events: [event(1, 'settings', 'Changed it'), event(2, 'settings', 'Changed it')],
			rows: 2
		}
	])('$name: $rows', ({ events, rows }) => {
		expect(read([...events])[0]).toHaveLength(rows);
	});

	test('starts over each day', () => {
		const days = eventDays([
			event(12 * 60 - 5, 'device', 'NAS came online'),
			event(12 * 60 + 5, 'device', 'NAS went offline')
		]);
		expect(days.map((d) => dayText(d.at, noon))).toEqual(['Today', 'Yesterday']);
	});
});

test('dayText names an older day by its date', () => {
	const at = new Date(2026, 11, 20).getTime();
	expect(dayText(at, noon)).toBe(
		new Date(at).toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })
	);
});
