<script lang="ts">
	import Bot from '@lucide/svelte/icons/bot';
	import Sparkles from '@lucide/svelte/icons/sparkles';
	import Monitor from '@lucide/svelte/icons/monitor';
	import { resolve } from '$app/paths';
	import { NetworkNetBird, type Device, type PathKind, type Status } from '#lib/api/types.js';
	import { machinesOf, onHub } from '#lib/alerts.js';
	import { tagCounts, tagName } from '#lib/device.js';
	import DevicesTable from '#lib/devices/DevicesTable.svelte';
	import { featuresOf } from '#lib/features.js';
	import { plural } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import { statusMeta } from '#lib/status.js';
	import { networkPlace } from '#lib/tailnet.js';
	import Card from '#lib/ui/Card.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import PageHeader from '#lib/ui/PageHeader.svelte';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import { buttonClass } from '#lib/ui/button.js';

	type Filter = 'all' | Status;

	/** The routes the Route list picks between. The status list already picks the offline ones. */
	const tailscaleRoutes: { kind: PathKind; label: string }[] = [
		{ kind: 'direct', label: 'Direct' },
		{ kind: 'derp', label: 'DERP relay' },
		{ kind: 'peer-relay', label: 'Peer relay' }
	];
	const netbirdRoutes: { kind: PathKind; label: string }[] = [
		{ kind: 'direct', label: 'Direct' },
		{ kind: 'relay', label: 'Relay' },
		{ kind: 'none', label: 'No connection' }
	];
	const network = $derived(live.snapshot?.hub.network);
	const routes = $derived(network === NetworkNetBird ? netbirdRoutes : tailscaleRoutes);
	/** What the tags are called: on NetBird they're groups. */
	const tagWord = $derived(network === NetworkNetBird ? 'group' : 'tag');

	let filter: Filter = $state('all');
	/** The Tailscale tag or NetBird group to show, or '' for every device. */
	let tagChoice = $state('');
	/** The route to show, or '' for every device. */
	let routeChoice: PathKind | '' = $state('');

	const all = $derived(machinesOf(live.snapshot?.devices ?? []));
	const tags = $derived(tagCounts(all));
	// A tag that no device has any more shows every device again.
	const tag = $derived(tags.some((t) => t.tag === tagChoice) ? tagChoice : '');
	const tagged = $derived(tag ? all.filter((d) => d.tags.includes(tag)) : all);
	/** The devices with the chosen tag and route, which the status counts are of. */
	const devices = $derived(routeChoice ? tagged.filter((d) => onRoute(d, routeChoice)) : tagged);
	const shown = $derived(filter === 'all' ? devices : devices.filter((d) => d.status === filter));
	const now = $derived(live.snapshot ? Date.parse(live.snapshot.generatedAt) : Date.now());
	/** How many devices Bield reaches through DERP, where Bield can suggest a peer relay. */
	const onDERP = $derived(live.snapshot?.relay.supported ? live.snapshot.relay.derp.length : 0);

	/** Whether Bield reaches a device by a route. It doesn't reach the machine it runs on by any. */
	function onRoute(d: Device, kind: PathKind | '') {
		return d.path.kind === kind && !onHub(d);
	}

	function count(s: Status) {
		return devices.filter((d) => d.status === s).length;
	}

	function routeCount(kind: PathKind) {
		return tagged.filter((d) => onRoute(d, kind)).length;
	}

	const options = $derived([
		{ value: 'all' as Filter, label: `All ${devices.length}` },
		...(['online', 'attention', 'offline'] as const).map((s) => ({
			value: s as Filter,
			label: `${statusMeta[s].label}: ${count(s)}`
		}))
	]);
</script>

<PageHeader
	title="Devices"
	description={live.snapshot
		? `${plural(all.length, 'machine')} on ${networkPlace(network)}, and the path from the hub to each.`
		: 'Connecting to the hub…'}
>
	{#snippet actions()}
		{#if featuresOf(live.snapshot).aiUsage}
			<a href={resolve('/devices/coding')} class={buttonClass()}>
				<Sparkles class="size-3.5" /> AI usage
			</a>
		{/if}
		<a href={resolve('/devices/agents')} class={buttonClass()}>
			<Bot class="size-3.5" /> Agents
		</a>
		{#if live.snapshot}
			{#if tags.length}
				<Select
					bind:value={() => tag, (v) => (tagChoice = v)}
					class="h-7.5! w-auto min-w-28 text-[13px]!"
					aria-label={tagWord === 'group' ? 'Group' : 'Tag'}
				>
					<option value="">Any {tagWord}</option>
					{#each tags as t (t.tag)}
						<option value={t.tag}>{tagName(t.tag)} ({t.count})</option>
					{/each}
				</Select>
			{/if}
			<Select
				bind:value={routeChoice}
				class="h-7.5! w-auto min-w-28 text-[13px]!"
				aria-label="Route"
			>
				<option value="">Any route</option>
				{#each routes as r (r.kind)}
					<option value={r.kind}>{r.label} ({routeCount(r.kind)})</option>
				{/each}
			</Select>
			<Segmented bind:value={filter} {options} label="Show devices">
				{#snippet option(o)}
					{#if o.value === 'all'}
						{o.label}
					{:else}
						<span class="flex items-center gap-1.5">
							<StatusDot status={o.value} />
							<span class="max-sm:hidden">{statusMeta[o.value].label}</span>
							<span class="num">{count(o.value)}</span>
						</span>
					{/if}
				{/snippet}
			</Segmented>
		{/if}
	{/snippet}
</PageHeader>

<Card>
	{#if !live.snapshot}
		{#each [1, 2, 3] as i (i)}
			<div class="flex items-center gap-3 border-b border-line px-4 py-3 last:border-0">
				<Skeleton class="size-8" />
				<div class="flex-1 space-y-1.5">
					<Skeleton class="h-4 w-40" />
					<Skeleton class="h-3 w-56" />
				</div>
			</div>
		{/each}
	{:else if shown.length}
		<DevicesTable
			devices={shown}
			{now}
			thresholds={live.snapshot.hub.thresholds}
			{network}
			alerts={live.snapshot.alerts}
			nodes={live.snapshot.devices}
			detailed
			tags={tags.length > 0}
		/>
	{:else}
		<EmptyState title="No devices here" icon={Monitor}>
			{#if !all.length}
				Nothing is on {networkPlace(network)} yet.
			{:else if filter === 'all'}
				No device has this {tag && routeChoice ? `${tagWord} and route` : tag ? tagWord : 'route'} now.
			{:else}
				No device has this status now.
			{/if}
		</EmptyState>
	{/if}
</Card>
<p class="mt-4 text-[13px] text-fg-subtle">
	Bield measures the machine it runs on. Install the
	<a
		href={resolve('/devices/agents')}
		class="text-fg-muted underline decoration-line-heavy underline-offset-4 hover:text-fg"
	>
		agent
	</a> on the others to see their CPU, memory and disk.
</p>
{#if onDERP}
	<p class="mt-2 text-[13px] text-fg-subtle">
		{plural(onDERP, 'device')}
		{onDERP === 1 ? 'reaches' : 'reach'} Bield through DERP. A
		<a
			href={resolve('/devices/relay')}
			class="text-fg-muted underline decoration-line-heavy underline-offset-4 hover:text-fg"
		>
			peer relay
		</a>
		might make {onDERP === 1 ? 'it' : 'them'} faster.
	</p>
{/if}
