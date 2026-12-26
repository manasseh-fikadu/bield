<script lang="ts">
	import ActivityIcon from '@lucide/svelte/icons/activity';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import ActivityRow from '#lib/ActivityRow.svelte';
	import { adminEventKinds, eventKindLabels, mergeById } from '#lib/alerts.js';
	import { getEvents } from '#lib/api/client.js';
	import type { CollectorState, Event, EventKind } from '#lib/api/types.js';
	import { dayText, eventDays } from '#lib/events.js';
	import { ago } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import type { Status } from '#lib/status.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import PageHeader from '#lib/ui/PageHeader.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import ErrorState from '#lib/ui/ErrorState.svelte';

	type Filter = EventKind | 'all';

	const admin = $derived(isAdmin(page.data.me));
	const devices = $derived(live.snapshot?.devices ?? []);
	const now = $derived(live.snapshot ? Date.parse(live.snapshot.generatedAt) : Date.now());
	const lastEventId = $derived(live.snapshot?.lastEventId ?? 0);

	// Viewers don't get the events that only admins see.
	const kinds = $derived(
		(Object.keys(eventKindLabels) as EventKind[]).filter(
			(k) => admin || !adminEventKinds.includes(k)
		)
	);
	const filters = $derived<{ value: Filter; label: string }[]>([
		{ value: 'all', label: 'Everything' },
		...kinds.map((k) => ({ value: k, label: eventKindLabels[k] }))
	]);
	const kind = $derived.by((): Filter => {
		const k = page.url.searchParams.get('kind');
		return kinds.find((x) => x === k) ?? 'all';
	});

	function setKind(k: Filter) {
		const url = new URL(page.url.href);
		if (k === 'all') {
			url.searchParams.delete('kind');
		} else {
			url.searchParams.set('kind', k);
		}
		goto(url, { replace: true, reset: false });
	}

	let events = $state.raw<Event[] | null>(null);
	const days = $derived(eventDays(events ?? []));
	let more = $state(false);
	let loading = $state(false);
	let failed = $state(false);
	/** Counts the tries to load again, which start the effect over. */
	let attempt = $state(0);

	function query(k: Filter) {
		return k === 'all' ? {} : { kind: k };
	}

	// The first page loads for each filter.
	$effect(() => {
		const k = kind;
		void attempt;
		let current = true;
		events = null;
		failed = false;
		getEvents(query(k))
			.then((list) => {
				if (current) {
					events = list.events;
					more = list.more;
				}
			})
			.catch(() => {
				if (current) {
					failed = true;
				}
			});
		return () => {
			current = false;
		};
	});

	// Newer events load as the snapshots say there are some.
	$effect(() => {
		const newest = events?.[0]?.id;
		const k = kind;
		if (newest === undefined || lastEventId <= newest) {
			return;
		}
		let current = true;
		getEvents({ ...query(k), after: newest })
			.then((list) => {
				if (!current || !events) {
					return;
				}
				// Over a page of newer events are the first page, and there are
				// more since the ones loaded, so they start the list again.
				if (list.more) {
					events = list.events;
					more = true;
				} else {
					events = mergeById(events, list.events);
				}
			})
			.catch(() => {
				// The next snapshot tries again.
			});
		return () => {
			current = false;
		};
	});

	async function loadOlder() {
		const last = events?.at(-1);
		if (!last) {
			return;
		}
		loading = true;
		try {
			const list = await getEvents({ ...query(kind), before: last.id });
			events = [...(events ?? []), ...list.events];
			more = list.more;
		} catch {
			// The button stays, to try again.
		} finally {
			loading = false;
		}
	}

	function deviceName(id: string | undefined): string | undefined {
		return id ? devices.find((d) => d.id === id)?.name : undefined;
	}

	const collectorStatus: Record<CollectorState, Status> = {
		ok: 'online',
		failing: 'offline',
		waiting: 'unknown'
	};
</script>

<PageHeader
	title="Activity"
	description="Devices coming and going, alerts opening and resolving, and what people did in Bield."
>
	{#snippet actions()}
		<Select
			bind:value={() => kind, setKind}
			class="h-7.5! w-auto min-w-36 text-[13px]!"
			aria-label="Show events"
		>
			{#each filters as f (f.value)}
				<option value={f.value}>{f.label}</option>
			{/each}
		</Select>
	{/snippet}
</PageHeader>

<div class="grid grid-cols-[minmax(0,1fr)] items-start gap-4 xl:grid-cols-[minmax(0,1fr)_320px]">
	<div class="min-w-0">
		<Card>
			{#if failed}
				<ErrorState title="Couldn't load the activity log" onretry={() => attempt++} />
			{:else if events === null}
				<div class="space-y-2 p-4">
					{#each [1, 2, 3, 4] as i (i)}
						<Skeleton class="h-9" />
					{/each}
				</div>
			{:else if events.length === 0}
				<EmptyState title="Nothing yet" icon={ActivityIcon}>
					Nothing of this kind has happened in the last 30 days.
				</EmptyState>
			{:else}
				{#each days as day (day.at)}
					<section class="border-t border-line first:border-t-0">
						<h2 class="border-b border-line bg-canvas/50 px-4 py-1.5 text-[12px] text-fg-subtle">
							{dayText(day.at, now)}
						</h2>
						<ul class="divide-y divide-line">
							<!-- By its oldest event, which stays the same as newer ones join the row. -->
							{#each day.rows as row ((row.earlier.at(-1) ?? row.event).id)}
								<ActivityRow {row} {deviceName} {now} />
							{/each}
						</ul>
					</section>
				{/each}
			{/if}
		</Card>
		{#if more && events && events.length > 0}
			<div class="mt-3 flex justify-center">
				<Button onclick={loadOlder} {loading}>Load older</Button>
			</div>
		{/if}
	</div>

	<Card title="Collectors" description="The jobs that gather what Bield knows.">
		{#each live.snapshot?.collectors ?? [] as c (c.name)}
			<div class="border-b border-line px-4 py-2.5 last:border-0">
				<div class="flex items-center justify-between gap-2">
					<span class="flex items-center gap-2 text-[13px] font-medium text-fg">
						<StatusDot status={collectorStatus[c.state]} />
						{c.name}
					</span>
					<span class="font-mono text-[11px] text-fg-subtle">{c.state}</span>
				</div>
				<p class="mt-0.5 font-mono text-[11px] text-fg-faint">
					{c.lastOk ? `worked ${ago(c.lastOk, now)}` : 'hasn’t worked yet'}
				</p>
				{#if c.error}
					<p class="mt-1 font-mono text-[11px] break-words text-red-fg/90">{c.error}</p>
				{/if}
			</div>
		{:else}
			<Skeleton class="m-4 h-16" />
		{/each}
	</Card>
</div>
