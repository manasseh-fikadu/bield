<!--
	A table of devices: each one's lamp, its route from the hub and round trip,
	what it uses, and how long it has been up, with a link to its page. Phones
	get a list instead. With `tags`, it lists each one's Tailscale tags or NetBird
	groups too.
-->
<script lang="ts">
	import { resolve } from '$app/paths';
	import { alertedDevices, onHub, quietlyOffline } from '#lib/alerts.js';
	import {
		NetworkNetBird,
		type Alert,
		type Device,
		type Network,
		type Thresholds
	} from '#lib/api/types.js';
	import { getDeviceHistory } from '#lib/api/client.js';
	import LazyTrend from '#lib/charts/LazyTrend.svelte';
	import { levelText, limitsOf } from '#lib/device.js';
	import type { ContainerCount } from '#lib/docker/fleet.svelte.js';
	import { latency, osLabel, percent, ratio, shortDuration, since } from '#lib/format.js';
	import { stepValues } from '#lib/history.js';
	import { routeLabel, routeName, slowLink, tailnetIP } from '#lib/tailnet.js';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import TagChips from './TagChips.svelte';

	interface Props {
		devices: Device[];
		/** When "offline for" is measured from, in Unix milliseconds: the snapshot's time. */
		now: number;
		thresholds: Thresholds;
		/** What connects the devices. It names the address and tag columns. */
		network?: Network;
		/** The open alerts, which say whose lamp is red and whose is a quiet ring. */
		alerts: Alert[];
		/** Every device, to find the alerts on the other node of the machine Bield runs on. */
		nodes: Device[];
		/** How many containers run on each machine, if the table has a column for them. */
		containers?: Map<string, ContainerCount>;
		/** Adds each device's tailnet IP. */
		detailed?: boolean;
		/** Adds each device's Tailscale tags or NetBird groups: a column on the widest screens, and under its name on others. */
		tags?: boolean;
	}

	let {
		devices,
		now,
		thresholds,
		network,
		alerts,
		nodes,
		containers,
		detailed = false,
		tags = false
	}: Props = $props();

	const alerted = $derived(alertedDevices(alerts, nodes));
	const unseen = $derived(
		alertedDevices(
			alerts.filter((a) => a.state === 'open'),
			nodes
		)
	);

	function href(d: Device) {
		return resolve('/devices/[id]', { id: d.id });
	}

	/** A device's CPU over the last hour. */
	async function cpuTrend(id: string) {
		const h = await getDeviceHistory(id, '1h');
		return stepValues(h, h.cpu);
	}

	const th = 'h-7.5 px-0 text-[12px] leading-4 font-normal text-fg-faint';
	const num = 'text-right font-mono text-[12px] leading-5';
</script>

{#snippet lamp(d: Device)}
	<StatusDot
		status={d.status}
		quiet={quietlyOffline(d, alerted)}
		breathe={unseen.has(d.id)}
		class="block"
	/>
{/snippet}

{#snippet offline(d: Device)}
	<span class={quietlyOffline(d, alerted) ? 'text-fg-faint' : 'text-red-fg'}>
		Offline{d.lastSeen ? ` ${since(d.lastSeen, now)}` : ''}
	</span>
{/snippet}

<ul class="md:hidden">
	{#each devices as d (d.id)}
		<li class="border-t border-line first:border-0">
			<a
				href={href(d)}
				class="flex items-center gap-3 px-4 py-2.5 transition-colors hover:bg-hover/50 focus-visible:rounded-none"
			>
				<span class="w-2 shrink-0">{@render lamp(d)}</span>
				<span class="min-w-0 flex-1">
					<span class="block truncate text-[13px] leading-5 font-medium text-fg">{d.name}</span>
					<span class="block truncate text-[12px] leading-4 text-fg-faint">
						{osLabel(d.os)} · <span class="font-mono text-[11px]">{routeLabel(d)}</span>
					</span>
					{#if tags}
						<TagChips tags={d.tags} class="mt-1" />
					{/if}
				</span>
				<span class="shrink-0 text-[12px] leading-4 text-fg-muted">
					{#if !d.online}
						{@render offline(d)}
					{:else if d.status === 'attention'}
						<span class="text-amber">{d.statusReason}</span>
					{/if}
				</span>
			</a>
		</li>
	{/each}
</ul>

<div class="hidden overflow-x-auto md:block">
	<table class="w-full min-w-3xl table-fixed border-collapse text-left">
		<thead>
			<tr>
				<th class={[th, 'pr-3 pl-11']}>Name</th>
				<th class={[th, 'w-27']}>Route</th>
				{#if detailed}
					<th class={[th, 'w-32 max-xl:hidden']}>
						{network === NetworkNetBird ? 'NetBird IP' : 'Tailnet IP'}
					</th>
				{/if}
				{#if tags}
					<th class={[th, 'w-44 pr-3 max-2xl:hidden']}>
						{network === NetworkNetBird ? 'Groups' : 'Tags'}
					</th>
				{/if}
				<th class={[th, 'w-20 text-right max-xl:hidden']}>RTT</th>
				<th class={[th, 'w-36 text-right']}>CPU</th>
				<th class={[th, 'w-18 text-right xl:w-22']}>Memory</th>
				<th class={[th, 'w-18 text-right xl:w-22']}>Disk</th>
				{#if containers}
					<th class={[th, 'w-22.5 text-right max-xl:hidden']}>Containers</th>
				{/if}
				<th class={[th, 'w-26 pr-6 text-right']}>Up</th>
			</tr>
		</thead>
		<tbody>
			{#each devices as d (d.id)}
				{@const m = d.metrics}
				{@const limits = limitsOf(d, thresholds)}
				{@const memory = ratio(m?.memory?.used, m?.memory?.total)}
				{@const disk = ratio(m?.disk?.used, m?.disk?.total)}
				{@const count = containers?.get(d.id)}
				<!-- The link stretches over the whole row, so any of it opens the device. -->
				<tr class="relative h-10.5 border-t border-line transition-colors hover:bg-hover/50">
					<td class={['pr-3 pl-6', tags && d.tags.length ? 'py-1.5 2xl:py-0' : 'py-0']}>
						<span class="flex min-w-0 items-center">
							<span class="w-5 shrink-0">{@render lamp(d)}</span>
							<span class="flex min-w-0 items-baseline gap-2.5">
								<a
									href={href(d)}
									class="max-w-full shrink-0 truncate text-[13px] leading-5 font-medium text-fg after:absolute after:inset-0 focus-visible:rounded-sm"
								>
									{d.name}
								</a>
								<span class="min-w-0 truncate text-[12px] leading-5 text-fg-faint">
									{d.info?.model || osLabel(d.os)}
								</span>
							</span>
						</span>
						{#if tags}
							<TagChips tags={d.tags} class="mt-1 pl-5 2xl:hidden" />
						{/if}
					</td>
					<td class="text-[13px] leading-5 whitespace-nowrap text-fg-muted">{routeName(d)}</td>
					{#if detailed}
						<td class="font-mono text-[12px] leading-5 text-fg-muted max-xl:hidden">
							{tailnetIP(d) ?? '—'}
						</td>
					{/if}
					{#if tags}
						<td class="py-1.5 pr-3 max-2xl:hidden">
							{#if d.tags.length}
								<TagChips tags={d.tags} />
							{:else}
								<span class="text-[12px] leading-5 text-fg-faint">—</span>
							{/if}
						</td>
					{/if}
					<td
						class={[
							num,
							'whitespace-nowrap max-xl:hidden',
							slowLink(d)
								? 'text-amber'
								: d.path.rttMs === undefined || onHub(d)
									? 'text-fg-faint'
									: 'text-fg-muted'
						]}
					>
						{d.path.rttMs === undefined || onHub(d) ? '—' : latency(d.path.rttMs)}
					</td>
					<td class={[num, !d.online || m?.cpu === undefined ? 'text-fg-faint' : 'text-fg']}>
						{#if d.online && m?.cpu !== undefined}
							<div class="flex items-center justify-end gap-2.5">
								<LazyTrend id={d.id} load={cpuTrend} />
								<span class={['w-9 shrink-0', levelText(m.cpu, limits.cpu)]}>{percent(m.cpu)}</span>
							</div>
						{:else}
							—
						{/if}
					</td>
					<td class={[num, d.online ? levelText(memory, limits.memory) : 'text-fg-faint']}>
						{d.online && memory !== null ? percent(memory) : '—'}
					</td>
					<td
						class={[
							num,
							d.online
								? levelText(disk, limits.disk, limits.diskCritical)
								: disk === null
									? 'text-fg-faint'
									: 'text-fg-muted'
						]}
					>
						{disk === null ? '—' : percent(disk)}
					</td>
					{#if containers}
						<td class={[num, 'max-xl:hidden', count ? 'text-fg' : 'text-fg-faint']}>
							{count ? `${count.running}/${count.total}` : '—'}
						</td>
					{/if}
					<td class="pr-6 text-right whitespace-nowrap">
						{#if d.online}
							<span class={[num, m?.uptime ? 'text-fg-muted' : 'text-fg-faint']}>
								{m?.uptime ? shortDuration(m.uptime) : '—'}
							</span>
						{:else}
							<span class="text-[12px] leading-5">{@render offline(d)}</span>
						{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
</div>
