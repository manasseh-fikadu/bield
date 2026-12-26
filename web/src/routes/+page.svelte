<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import { alertedDevices, machinesOf, openAlerts, troubleFirst } from '#lib/alerts.js';
	import NeedsYou from '#lib/alerts/NeedsYou.svelte';
	import { scoreClass } from '#lib/checks.js';
	import HealthPanel from '#lib/checks/HealthPanel.svelte';
	import DevicesTable from '#lib/devices/DevicesTable.svelte';
	import { ContainerCounts } from '#lib/docker/fleet.svelte.js';
	import { featuresOf } from '#lib/features.js';
	import { latency, plural } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import NetworkMap from '#lib/map/NetworkMap.svelte';
	import { markSetupSent, setupSent, shouldOpenSetup } from '#lib/setup-sent.js';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	/** How many machines the table shows until someone asks for the rest. */
	const firstRows = 6;

	// An admin of a Bield that nobody has set up lands in the setup, once per
	// browser tab, so leaving it doesn't bring them back every time.
	$effect(() => {
		if (shouldOpenSetup(isAdmin(page.data.me), live.snapshot?.hub, setupSent())) {
			markSetupSent();
			void goto(resolve('/setup'), { replace: true });
		}
	});

	const snapshot = $derived(live.snapshot);
	const nodes = $derived(snapshot?.devices ?? []);
	const devices = $derived(machinesOf(nodes));
	const online = $derived(devices.filter((d) => d.online).length);
	const now = $derived(snapshot ? Date.parse(snapshot.generatedAt) : Date.now());
	const needs = $derived(snapshot ? openAlerts(snapshot.alerts).length : 0);
	const failing = $derived((snapshot?.collectors ?? []).filter((c) => c.state === 'failing'));
	const alerted = $derived(alertedDevices(snapshot?.alerts ?? [], nodes));
	const sorted = $derived(troubleFirst(devices, alerted));

	let showAll = $state(false);
	const rows = $derived(showAll ? sorted : sorted.slice(0, firstRows));

	// With Docker hidden, the overview counts none.
	const dockerDevices = $derived(
		featuresOf(snapshot).docker ? devices.filter((d) => d.docker) : []
	);
	const dockerIds = $derived(dockerDevices.map((d) => d.id).join(' '));
	const counts = new ContainerCounts();
	$effect(() => {
		const ids = dockerIds;
		return ids ? counts.start(ids.split(' ')) : undefined;
	});
	const containers = $derived(counts.total(dockerDevices));
	/** The machine to open Docker on: the one with the most containers that aren't running. */
	const dockerHref = $derived.by(() => {
		const down = (id: string) => {
			const c = counts.byDevice.get(id);
			return c ? c.total - c.running : 0;
		};
		const most = dockerDevices.toSorted((a, b) => down(b.id) - down(a.id))[0];
		return `${resolve('/docker')}${most ? `?device=${encodeURIComponent(most.id)}` : ''}`;
	});

	const health = $derived(snapshot?.health);
	const derp = $derived(snapshot?.uplink.derp);
</script>

{#snippet stat(label: string, value: string, tone = 'text-fg', href?: string, note?: string)}
	<div class="group relative flex flex-col gap-0.5">
		<dt class="text-[12px] leading-4 whitespace-nowrap text-fg-faint">{label}</dt>
		<dd class="text-[12px] leading-5 whitespace-nowrap text-fg-faint">
			{#if href}
				<a
					{href}
					aria-label="{label}: {value}{note ? `, ${note}` : ''}"
					class={[
						'font-mono text-[15px] decoration-line-heavy underline-offset-4 group-hover:underline after:absolute after:inset-0',
						tone
					]}
				>
					{value}
				</a>
			{:else}
				<span class={['font-mono text-[15px]', tone]}>{value}</span>
			{/if}
			{note}
		</dd>
	</div>
{/snippet}

<div class="flex flex-wrap items-end justify-between gap-x-8 gap-y-4 px-4 pt-6.5 pb-5.5 sm:px-6">
	<h1 class="text-[24px] leading-7.5 font-medium tracking-[-0.02em] text-fg">
		{#if snapshot}
			{online} of {plural(devices.length, 'machine')} online.
			{#if needs > 0}
				<a
					href={resolve('/alerts')}
					class="text-amber decoration-amber/40 underline-offset-4 hover:underline"
				>
					{needs}
					{needs === 1 ? 'thing needs' : 'things need'} you.
				</a>
			{:else}
				<span class="text-fg-muted">Nothing needs you.</span>
			{/if}
		{:else}
			Connecting to the hub…
		{/if}
	</h1>
	{#if snapshot}
		<dl class="flex flex-wrap gap-x-8 gap-y-3">
			{@render stat(
				'Health',
				String(health?.score ?? '—'),
				scoreClass(health?.score ?? null),
				resolve('/checks')
			)}
			{#if health && health.total > 0}
				{@render stat(
					'Checks passing',
					`${health.passing}/${health.total}`,
					health.failing > 0 ? 'text-red-fg' : 'text-fg',
					`${resolve('/checks')}${health.failing > 0 ? '?state=failing' : health.unavailable > 0 ? '?state=unavailable' : ''}`,
					health.unavailable > 0 ? `${health.unavailable} unavailable` : undefined
				)}
			{/if}
			{#if containers}
				{@render stat(
					'Containers up',
					`${containers.running}/${containers.total}`,
					'text-fg',
					dockerHref
				)}
			{/if}
			{#if derp}
				{@render stat('Home relay', `${derp.name || derp.code} ${latency(derp.latencyMs)}`)}
			{:else if snapshot.uplink.relays}
				{@const relays = snapshot.uplink.relays}
				{@render stat('Relays up', `${relays.up}/${relays.total}`)}
			{/if}
		</dl>
	{/if}
</div>

{#each failing as c (c.name)}
	<a
		href={resolve('/activity')}
		class="flex items-center gap-2.5 border-t border-line px-4 py-2.5 transition-colors hover:bg-hover/50 focus-visible:rounded-none sm:px-6"
	>
		<StatusDot status="attention" />
		<span class="text-[13px] leading-5 font-medium text-fg">{c.name} is failing.</span>
		{#if c.error}
			<span class="min-w-0 truncate text-[13px] leading-5 text-fg-muted">{c.error}</span>
		{/if}
	</a>
{/each}

<!-- On a narrow screen, what needs someone comes before the map, which is long there. -->
<div
	class="grid grid-cols-[minmax(0,1fr)] border-t border-line xl:grid-cols-[minmax(0,1fr)_18rem] xl:grid-rows-[1fr_auto]"
>
	<div
		class={[
			'min-w-0 px-4 pt-3.5 pb-5.5 max-xl:border-line sm:px-6 xl:row-span-2',
			needs > 0 && 'max-xl:order-1 max-xl:border-t'
		]}
	>
		{#if snapshot}
			<NetworkMap {snapshot} />
		{:else}
			<Skeleton class="h-130 rounded-lg" />
		{/if}
	</div>
	<div class={['border-line xl:border-l', needs === 0 && 'max-xl:border-t']}>
		<NeedsYou alerts={snapshot?.alerts ?? null} devices={nodes} {now} />
	</div>
	<div class="border-line max-xl:order-2 xl:border-l">
		<HealthPanel health={health ?? null} />
	</div>
</div>

<section class="border-t border-line" aria-label="Machines">
	<header class="flex h-12 shrink-0 items-center justify-between px-4 sm:px-6">
		<h2 class="text-[13px] leading-5 font-medium text-fg">Machines</h2>
		<span class="text-[12px] leading-4 text-fg-faint">Trouble first</span>
	</header>
	<div class="border-t border-line">
		{#if snapshot}
			<DevicesTable
				devices={rows}
				{now}
				thresholds={snapshot.hub.thresholds}
				network={snapshot.hub.network}
				alerts={snapshot.alerts}
				{nodes}
				containers={featuresOf(snapshot).docker ? counts.byDevice : undefined}
			/>
			{#if sorted.length > firstRows}
				<button
					type="button"
					class="flex h-10 w-full items-center border-t border-line px-4 text-left text-[12px] leading-4 text-fg-muted transition-colors hover:bg-hover/50 hover:text-fg focus-visible:rounded-none sm:px-6 md:pl-11"
					onclick={() => (showAll = !showAll)}
				>
					{showAll ? 'Show fewer' : `Show ${sorted.length - firstRows} more`}
				</button>
			{/if}
		{:else}
			<Skeleton class="m-4 h-24" />
		{/if}
	</div>
</section>
