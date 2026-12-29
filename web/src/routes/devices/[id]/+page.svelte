<script lang="ts">
	import BatteryCharging from '@lucide/svelte/icons/battery-charging';
	import BatteryMedium from '@lucide/svelte/icons/battery-medium';
	import Bot from '@lucide/svelte/icons/bot';
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import Monitor from '@lucide/svelte/icons/monitor';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { agentRuns } from '#lib/agent.js';
	import { activeAlerts, onDevice, onHub } from '#lib/alerts.js';
	import AlertActions from '#lib/alerts/AlertActions.svelte';
	import {
		NetworkNetBird,
		type Alert,
		type Device,
		type DeviceDesktop,
		type DeviceEditor
	} from '#lib/api/types.js';
	import AIUsageLink from '#lib/coding/AIUsageLink.svelte';
	import type { Glance } from '#lib/coding/coding.js';
	import DeviceCoding from '#lib/coding/DeviceCoding.svelte';
	import { levelText, limitsOf } from '#lib/device.js';
	import { arrayKind, arrayState } from '#lib/devices/arrays.js';
	import { knowsUsage, takesExporter } from '#lib/devices/exporter.js';
	import { busiest, gpuText } from '#lib/devices/gpus.js';
	import { driveAsOf, driveState } from '#lib/devices/health.js';
	import { featuresOf } from '#lib/features.js';
	import { Persisted } from '#lib/files/persisted.svelte.js';
	import AddAgent from '#lib/devices/AddAgent.svelte';
	import DeviceActions from '#lib/devices/DeviceActions.svelte';
	import DeviceHistory from '#lib/devices/DeviceHistory.svelte';
	import DeviceSettingsDialog from '#lib/devices/DeviceSettingsDialog.svelte';
	import DesktopCard from '#lib/devices/DesktopCard.svelte';
	import DiskCard from '#lib/devices/DiskCard.svelte';
	import EditorCard from '#lib/devices/EditorCard.svelte';
	import RunningNow from '#lib/devices/RunningNow.svelte';
	import { sshReady } from '#lib/devices/control.js';
	import ServicesCard from '#lib/devices/ServicesCard.svelte';
	import SSHCard from '#lib/devices/SSHCard.svelte';
	import TagChips from '#lib/devices/TagChips.svelte';
	import { tileGrid } from '#lib/devices/tiles.js';
	import UsagePanel from '#lib/devices/UsagePanel.svelte';
	import {
		ago,
		bytes,
		dateTime,
		latency,
		osLabel,
		percent,
		rate,
		ratio,
		shortDate,
		shortDuration
	} from '#lib/format.js';
	import {
		defaultHistoryRange,
		historyRangeKey,
		keptHistoryRange,
		type HistoryRange
	} from '#lib/history.js';
	import { live } from '#lib/live.svelte.js';
	import { relayName } from '#lib/relays.js';
	import { statusMeta, type Status } from '#lib/status.js';
	import { networkName, networkPlace, routeName, tailnetIP } from '#lib/tailnet.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import type { UsageMetric } from '#lib/usage.js';

	const device = $derived(live.snapshot?.devices.find((d) => d.id === page.params.id));
	/** What an admin left on: VS Code, the desktop, AI usage and the stats each go with theirs. */
	const show = $derived(featuresOf(live.snapshot));
	const now = $derived(live.snapshot ? Date.parse(live.snapshot.generatedAt) : Date.now());
	const devices = $derived(live.snapshot?.devices ?? []);
	const network = $derived(live.snapshot?.hub.network);
	const onNetBird = $derived(network === NetworkNetBird);
	// On the machine Bield runs on, which can be two nodes, either's alerts
	// and services count.
	const alerts = $derived(
		device ? activeAlerts(onDevice(live.snapshot?.alerts ?? [], device, devices)) : []
	);
	const units = $derived(device ? onDevice(live.snapshot?.units ?? [], device, devices) : []);
	const containers = $derived(
		device ? onDevice(live.snapshot?.containers ?? [], device, devices) : []
	);

	/** The node Bield itself has on this machine, which the lists leave out. */
	const bieldNode = $derived(
		device && !device.self && onHub(device) ? devices.find((d) => d.self) : undefined
	);
	const hasServices = $derived(
		device?.measuredBy === 'hub' &&
			(live.snapshot?.collectors ?? []).some((c) => c.name === 'systemd units')
	);
	/** Whether the page has cards for getting into the machine, beside the ones about it. */
	const access = $derived(
		!!device && (!!device.ssh || (device.os === 'windows' && show.desktop && isAdmin(page.data.me)))
	);

	/** Whether System is the only card about the machine, so VS Code's goes under it to even the columns out. */
	const plain = $derived.by(() => {
		const m = show.stats ? device?.metrics : undefined;
		return !(m?.arrays || m?.health || m?.gpus || m?.sensors || m?.fans || hasServices);
	});

	/** Whether Bield knows what runs on it. */
	const usage = $derived(!!device && knowsUsage(device));

	let editing = $state(false);
	// What the AI usage card says, for the link at the top.
	let glance: Glance | null = $state(null);
	// What the VS Code and desktop cards loaded, for the actions at the top.
	let editor = $state.raw<DeviceEditor | null>(null);
	let desktop = $state.raw<DeviceDesktop | null>(null);
	const range = new Persisted<HistoryRange>(historyRangeKey, defaultHistoryRange);
	let usageOpen = $state(false);
	let usageMetric: UsageMetric = $state('cpu');
	let usageAt = $state<number | null>(null);

	/** Opens what's using the device's CPU or memory, now or at a time. */
	function showUsage(metric: UsageMetric, at: number | null = null) {
		usageMetric = metric;
		usageAt = at;
		usageOpen = true;
	}

	/** Whether the device's metrics are out of date, from an agent that stopped or a device that's off. */
	function stale(d: Device): boolean {
		switch (d.measuredBy) {
			case 'agent':
				return !d.online || !!d.agent?.stale;
			case 'node_exporter':
				return !d.online || !!d.exporter?.stale;
			default:
				return false;
		}
	}

	const alertLamps: Record<Alert['severity'], Status> = {
		critical: 'offline',
		warning: 'attention',
		info: 'online'
	};

	/** What an alert's line says after its title. */
	function alertLine(a: Alert): string {
		const seen = a.ackedAt
			? ` Acknowledged${a.ackedBy ? ` by ${a.ackedBy}` : ''}, ${ago(a.ackedAt, now)}.`
			: '';
		return `${a.detail.replace(/\.?$/, '.')}${seen}`;
	}

	function ipv6(d: Device): string | undefined {
		return d.ips.find((ip) => ip.includes(':'));
	}

	/** When a key expires, and how long until then or since. */
	function expiry(t: string): string {
		const when = ago(t, now);
		return `${shortDate(t)} (${when.startsWith('in ') ? when.slice(3) : when})`;
	}
</script>

{#snippet agentsLink(text = 'Agents')}
	<a
		href={resolve('/devices/agents')}
		class="text-fg-muted underline decoration-line-heavy underline-offset-4 hover:text-fg"
	>
		{text}
	</a>
{/snippet}

{#snippet stat(label: string, value: string, sub?: string, tone = 'text-fg', onclick?: () => void)}
	{#snippet body()}
		<span class="flex items-center justify-between gap-2 text-[12px] leading-4 text-fg-faint">
			{label}
			{#if onclick}
				<ChevronRight class="size-3.5 shrink-0 transition-colors group-hover:text-fg" />
			{/if}
		</span>
		<span class={['truncate font-mono text-[20px] leading-6.5', tone]}>{value}</span>
		{#if sub}
			<span class="truncate text-[12px] leading-4 text-fg-faint">{sub}</span>
		{/if}
	{/snippet}
	{#if onclick}
		<button
			type="button"
			{onclick}
			title="See what's using it"
			aria-label="{label}: {value}. See what's using it"
			class="group -mt-px -ml-px flex min-w-0 flex-col gap-1.5 border-t border-l border-line px-4 py-3.5 text-left transition-colors hover:bg-hover/50 focus-visible:rounded-none sm:px-6"
		>
			{@render body()}
		</button>
	{:else}
		<div
			class="-mt-px -ml-px flex min-w-0 flex-col gap-1.5 border-t border-l border-line px-4 py-3.5 sm:px-6"
		>
			{@render body()}
		</div>
	{/if}
{/snippet}

<!-- A metric that goes two ways, with neither more important than the other. -->
{#snippet twoWay(label: string, ways: [mark: string, name: string, value: string][])}
	<div
		class="-mt-px -ml-px flex min-w-0 flex-col gap-1.5 border-t border-l border-line px-4 py-3.5 sm:px-6"
	>
		<span class="text-[12px] leading-4 text-fg-faint">{label}</span>
		{#each ways as [mark, name, value] (name)}
			<span class="flex min-w-0 gap-2 font-mono text-[14px] leading-5 text-fg">
				<span class="shrink-0 text-fg-faint" aria-hidden="true">{mark}</span>
				<span class="sr-only">{name}</span>
				<span class="truncate">{value}</span>
			</span>
		{/each}
	</div>
{/snippet}

{#snippet facts(device: Device)}
	{@const m = device.metrics}
	{@const info = device.info}
	<Card title="System">
		{#snippet actions()}
			{#if device.measuredBy === 'hub'}
				<span class="font-mono text-[11px] text-fg-faint">measured by the hub</span>
			{:else if device.measuredBy === 'node_exporter'}
				<span class="font-mono text-[11px] text-fg-faint">from node_exporter</span>
			{:else if device.agent?.version}
				<span class="flex items-center gap-1 font-mono text-[11px] text-fg-faint">
					<Bot class="size-3" /> agent v{device.agent.version}
				</span>
			{/if}
		{/snippet}
		{#if info}
			<dl>
				<DataRow label="Hostname">{info.hostname || device.hostName}</DataRow>
				<DataRow label="OS">{info.osVersion || osLabel(device.os)}</DataRow>
				{#if info.kernel}
					<!-- Only admins get the kernel. -->
					<DataRow label="Kernel">{info.kernel}</DataRow>
				{/if}
				<DataRow label="Model">{info.model || '—'}</DataRow>
				<DataRow label="Arch">{info.arch || '—'}</DataRow>
				<DataRow label="Cores">{info.cores || '—'}</DataRow>
				{#if m}
					<DataRow label="Last report">{ago(m.at, now)} · {dateTime(m.at)}</DataRow>
				{/if}
				{#if device.agent && (device.agent.outdated || !device.agent.enrolledAt)}
					{@const enrolled = !!device.agent.enrolledAt}
					<DataRow label="Agent">
						<span class="flex items-center justify-end gap-2">
							<span class="text-amber">{enrolled ? 'Update available' : 'Not enrolled'}</span>
							<AdminOnly>
								<AddAgent
									{device}
									label={enrolled ? 'Update' : 'Re-enroll'}
									size="xs"
									variant="ghost"
								/>
							</AdminOnly>
						</span>
					</DataRow>
				{/if}
			</dl>
		{:else}
			<p class="px-4 py-4 text-[13px] text-fg-faint">No system details without the agent.</p>
		{/if}
	</Card>
	{#if show.stats && m?.arrays}
		<Card title="RAID and ZFS">
			<ul class={['max-h-80 divide-y divide-line overflow-y-auto', stale(device) && 'opacity-60']}>
				{#each m.arrays as a (`${a.level === 'zfs'} ${a.name}`)}
					{@const state = arrayState(a)}
					<li class="px-4 py-2.5">
						<p class="flex items-center gap-2 text-[13px] leading-5">
							<StatusDot status={state.status} filled />
							<span class="min-w-0 truncate text-fg">{a.name}</span>
							<span class="shrink-0 text-fg-faint">{arrayKind(a)}</span>
							<span class={['ml-auto shrink-0', statusMeta[state.status].text]}>
								{state.text}
							</span>
						</p>
						{#if a.detail}
							<p class="mt-0.5 pl-4 text-[12.5px] leading-4.5 break-words text-fg-subtle">
								{a.detail}
							</p>
						{/if}
					</li>
				{/each}
			</ul>
		</Card>
	{/if}
	{#if show.stats && m?.health}
		<Card title="Drive health">
			<ul class={['max-h-80 divide-y divide-line overflow-y-auto', stale(device) && 'opacity-60']}>
				{#each m.health as d (d.name)}
					{@const state = driveState(d)}
					<li class="px-4 py-2.5">
						<p class="flex items-center gap-2 text-[13px] leading-5">
							<StatusDot status={state.status} filled />
							<span class="shrink-0 text-fg">{d.name}</span>
							<span class="min-w-0 truncate text-fg-faint" title={d.model}>{d.model}</span>
							<span class={['ml-auto shrink-0', statusMeta[state.status].text]}>
								{state.text}
							</span>
						</p>
						<p class="mt-0.5 pl-4 text-[12.5px] leading-4.5 break-words text-fg-subtle">
							{[d.detail, driveAsOf(d, now)].filter(Boolean).join(', ')}
						</p>
					</li>
				{/each}
			</ul>
		</Card>
	{/if}
	{#if show.stats && m?.gpus}
		<Card title={m.gpus.length > 1 ? 'GPUs' : 'GPU'}>
			<ul class={['divide-y divide-line', stale(device) && 'opacity-60']}>
				{#each m.gpus as g (g.name)}
					<li>
						<p class="px-4 pt-2.5 pb-1 text-[13px] leading-5 text-fg">{g.name}</p>
						{#if g.asleep}
							<p class="px-4 pb-2.5 text-[13px] text-fg-faint">Asleep, to save power</p>
						{:else if gpuText(g) || g.power !== undefined || g.temp !== undefined}
							<dl>
								{#if g.usage !== undefined}
									<DataRow label="Usage">{percent(g.usage)}</DataRow>
								{/if}
								{#if g.memory}
									<DataRow label="Memory">
										{bytes(g.memory.used)} of {bytes(g.memory.total)}
									</DataRow>
								{/if}
								{#if g.power !== undefined}
									<DataRow label="Power">{g.power.toFixed(0)} W</DataRow>
								{/if}
								{#if g.temp !== undefined}
									<DataRow label="Temperature">{g.temp.toFixed(0)}°C</DataRow>
								{/if}
							</dl>
						{:else}
							<p class="px-4 pb-2.5 text-[13px] text-fg-faint">Its driver doesn't say more.</p>
						{/if}
					</li>
				{/each}
			</ul>
		</Card>
	{/if}
	{#if show.stats && (m?.sensors || m?.fans)}
		<Card title="Sensors">
			<dl class={['max-h-80 overflow-y-auto', stale(device) && 'opacity-60']}>
				{#each m.sensors ?? [] as s (s.name)}
					<DataRow label={s.name}>{s.temp.toFixed(0)}°C</DataRow>
				{/each}
				{#each m.fans ?? [] as f (f.name)}
					<DataRow label={f.name}>{f.rpm.toFixed(0)} rpm</DataRow>
				{/each}
			</dl>
		</Card>
	{/if}
	{#if hasServices}
		<ServicesCard {units} {containers} {now} />
	{/if}
	{#if plain && device.ssh && show.vsCode}
		<EditorCard {device} {now} bind:editor />
	{/if}
{/snippet}

{#snippet entry(device: Device)}
	{#if device.ssh}
		<!-- Only admins get device.ssh. -->
		<SSHCard {device} {now} />
		{#if show.vsCode && !plain}
			<EditorCard {device} {now} bind:editor />
		{/if}
		{#if show.desktop}
			<DesktopCard {device} {now} bind:desktop />
		{/if}
	{:else if device.os === 'windows' && show.desktop}
		<!-- A Windows desktop needs no SSH: Bield reaches Remote Desktop over the tailnet. -->
		<AdminOnly>
			<DesktopCard {device} {now} bind:desktop />
		</AdminOnly>
	{/if}
{/snippet}

{#if device}
	{@const m = device.metrics}
	{@const info = device.info}
	{@const limits = limitsOf(device, live.snapshot!.hub.thresholds)}
	{@const memory = ratio(m?.memory?.used, m?.memory?.total)}
	{@const disk = ratio(m?.disk?.used, m?.disk?.total)}
	{@const gpu = show.stats ? busiest(m?.gpus) : undefined}
	{@const tiles =
		(show.stats ? 5 : 2) +
		[show.stats ? m?.drives : undefined, gpu, m?.battery, m?.temp, m?.swap].filter(
			(v) => v !== undefined
		).length}
	<div class="flex flex-wrap items-end justify-between gap-x-6 gap-y-3 px-4 pt-5.5 pb-4.5 sm:px-6">
		<div class="flex min-w-0 flex-col gap-1">
			<h1 class="truncate text-[24px] leading-7.5 font-medium tracking-[-0.02em] text-fg">
				{device.name}
			</h1>
			<p class="font-mono text-[12px] leading-4 text-fg-faint">
				{[device.dnsName, info?.osVersion || osLabel(device.os), info?.model]
					.filter(Boolean)
					.join(' · ')}{device.self ? ' · this hub' : ''}
			</p>
			{#if show.aiUsage}
				<AIUsageLink {glance} />
			{/if}
		</div>
		<div class="flex flex-wrap items-center gap-1.5">
			<DeviceActions {device} {editor} {desktop} />
			<AdminOnly>
				<Button variant="ghost" onclick={() => (editing = true)}>Edit</Button>
			</AdminOnly>
		</div>
	</div>

	{#each alerts as a (a.id)}
		<div
			class="flex flex-wrap items-center gap-x-2.5 gap-y-1 border-t border-line px-4 py-1.5 sm:px-6"
		>
			<span class="flex min-w-0 items-center gap-2.5">
				<StatusDot
					status={alertLamps[a.severity]}
					breathe={a.state === 'open' && a.severity !== 'info'}
					filled
				/>
				<span class="text-[13px] leading-5 font-medium text-fg">
					{a.title.replace(/\.?$/, '.')}
				</span>
			</span>
			<span class="min-w-0 flex-1 basis-60 text-[13px] leading-5 text-fg-muted">
				{alertLine(a)}
			</span>
			<AlertActions alert={a} plain />
		</div>
	{:else}
		{#if device.status !== 'online'}
			<div class="flex flex-wrap items-center gap-x-2.5 border-t border-line px-4 py-2.5 sm:px-6">
				<StatusDot status={device.status} quiet={!device.online} />
				<span class="text-[13px] leading-5 font-medium text-fg">{device.statusReason}</span>
				{#if !device.online && device.lastSeen}
					<span class="text-[13px] leading-5 text-fg-muted">
						Last seen {ago(device.lastSeen, now)}.
					</span>
				{/if}
			</div>
		{/if}
	{/each}
	{#if stale(device) && device.measuredBy === 'agent' && device.agent}
		<p class="border-t border-line px-4 py-2.5 text-[13px] leading-5 text-fg-muted sm:px-6">
			These numbers are from {ago(device.agent.lastSeen, now)}, the agent's last report.
		</p>
	{:else if stale(device) && device.exporter}
		<p class="border-t border-line px-4 py-2.5 text-[13px] leading-5 text-fg-muted sm:px-6">
			These numbers are from {ago(device.exporter.lastSeen, now)}, when its node_exporter last
			answered.{#if device.online && device.exporter.error}
				Now {device.exporter.error}.
			{/if}
		</p>
	{/if}

	{#if m}
		<div class={['overflow-hidden border-t border-line', stale(device) && 'opacity-60']}>
			<div class={['grid', tileGrid(tiles)]}>
				{#if show.stats}
					{@render stat(
						'CPU',
						percent(m.cpu, 1),
						m.load ? `Load ${m.load[0].toFixed(2)}` : undefined,
						levelText(m.cpu, limits.cpu),
						usage ? () => showUsage('cpu') : undefined
					)}
					{@render stat(
						'Memory',
						percent(memory),
						`${bytes(m.memory?.used)} of ${bytes(m.memory?.total)}`,
						levelText(memory, limits.memory),
						usage ? () => showUsage('mem') : undefined
					)}
					{@render stat(
						'Disk',
						percent(disk),
						m.disk ? `${bytes(m.disk.total - m.disk.used)} free` : undefined,
						levelText(disk, limits.disk, limits.diskCritical)
					)}
					{#if m.drives}
						{@render twoWay('Disk I/O', [
							['R', 'Read', rate(m.drives.reduce((sum, d) => sum + d.read, 0))],
							['W', 'Write', rate(m.drives.reduce((sum, d) => sum + d.write, 0))]
						])}
					{/if}
				{/if}
				{#if gpu}
					{@render stat(
						'GPU',
						percent(gpu.usage),
						m.gpus!.length > 1
							? gpu.name
							: gpu.asleep
								? 'Asleep'
								: gpu.memory
									? `${bytes(gpu.memory.total - gpu.memory.used)} free`
									: undefined
					)}
				{/if}
				{@render twoWay('Network', [
					['↓', 'Down', rate(m.netRx)],
					['↑', 'Up', rate(m.netTx)]
				])}
				{@render stat(
					'Uptime',
					shortDuration(m.uptime),
					m.procs ? `${m.procs} processes` : undefined
				)}
				{#if m.battery}
					{@const b = m.battery}
					<div
						class="-mt-px -ml-px flex min-w-0 flex-col gap-1.5 border-t border-l border-line px-4 py-3.5 sm:px-6"
					>
						<span class="text-[12px] leading-4 text-fg-faint">Battery</span>
						<span class="flex items-center gap-2 font-mono text-[20px] leading-6.5 text-fg">
							{#if b.charging}
								<BatteryCharging class="size-5 text-fg-muted" />
							{:else}
								<BatteryMedium class="size-5 text-fg-muted" />
							{/if}
							{percent(b.percent)}
						</span>
						<span class="truncate text-[12px] leading-4 text-fg-faint">
							{b.charging ? 'Charging' : b.onAc ? 'On power' : 'On battery'}
						</span>
					</div>
				{/if}
				{#if m.temp !== undefined}
					{@render stat('Temperature', `${m.temp.toFixed(0)}°C`)}
				{/if}
				{#if m.swap}
					{@render stat(
						'Swap',
						percent(ratio(m.swap.used, m.swap.total)),
						`${bytes(m.swap.used)} of ${bytes(m.swap.total)}`
					)}
				{/if}
			</div>
		</div>
	{/if}

	{#if device.agent && !device.measuredBy}
		<div class="border-t border-line px-4 py-4 sm:px-6">
			<Card
				title="Waiting for the agent"
				description="The agent enrolled {ago(
					device.agent.enrolledAt,
					now
				)}, and its first heartbeat hasn't come yet."
			>
				{#if device.os.toLowerCase() === 'windows'}
					<p class="p-4 text-[13px] text-fg-muted">
						On {device.name}, in PowerShell as administrator,
						<code class="font-mono text-[12px]">Get-ScheduledTaskInfo bield-agent</code> shows when the
						agent's scheduled task last ran and how it ended.
					</p>
				{:else}
					<p class="p-4 text-[13px] text-fg-muted">
						On {device.name}, its log says why: on macOS,
						<code class="font-mono text-[12px]">~/Library/Logs/bield-agent.log</code>, and on Linux,
						<code class="font-mono text-[12px]">journalctl --user -u bield-agent</code>, or
						<code class="font-mono text-[12px]">journalctl -u bield-agent</code> if root installed it.
					</p>
				{/if}
			</Card>
		</div>
	{:else if !device.measuredBy && show.stats}
		<div class="border-t border-line px-4 py-4 sm:px-6">
			<Card
				title={agentRuns(device.os)
					? 'Install the agent for CPU, memory and disk'
					: 'No agent on this machine'}
				description="{networkName(
					network
				)} shows whether it's connected and how the hub reaches it. The agent adds CPU, memory, disk, battery and what's running."
			>
				<div class="space-y-3 p-4 text-[13px] text-fg-muted">
					{#if device.exporter}
						<p>
							Bield is set to read this machine's node_exporter, which hasn't answered yet{device
								.exporter.error
								? `: ${device.exporter.error}`
								: ''}.
						</p>
					{/if}
					{#if agentRuns(device.os)}
						<AdminOnly>
							{#if device.os.toLowerCase() === 'windows'}
								<p>
									Run one command on {device.name} in PowerShell as administrator, or let Bield run it
									over SSH once it can log in as an administrator. It installs a scheduled task that runs
									the agent from boot.
								</p>
							{:else}
								<p>
									Run one command on {device.name}, or let Bield run it over SSH once it can log in.
									It installs a small background service for your user, without root.
								</p>
							{/if}
							{#if takesExporter(device) && !device.exporter}
								<p>
									If it runs Prometheus's node_exporter already, choose Edit and enter its port, and
									Bield reads the basics from there.
								</p>
							{/if}
							<AddAgent {device} label="Install the agent" variant="primary" />
							{#snippet fallback()}
								<p>An admin can install the agent from the {@render agentsLink()} page.</p>
							{/snippet}
						</AdminOnly>
					{:else}
						<p>
							The agent runs on macOS, Linux and Windows. On {osLabel(device.os)}, Bield shows what
							{networkName(network)} knows.
						</p>
					{/if}
				</div>
			</Card>
		</div>
	{/if}

	<div class="flex flex-col border-t border-line xl:flex-row">
		<div class="min-w-0 flex-1 px-4 pt-3.5 pb-5 sm:px-6">
			<DeviceHistory
				{device}
				bind:range={() => keptHistoryRange(range.value), (r) => (range.value = r)}
				onSelect={usage ? (ts) => showUsage('cpu', ts) : undefined}
			/>
		</div>
		<div class="flex shrink-0 flex-col border-t border-line xl:w-72 xl:border-t-0 xl:border-l">
			{#if device.settings.notes}
				<div class="flex flex-col gap-1 border-b border-line px-4 py-3.5">
					<h2 class="text-[13px] leading-5 font-medium text-fg">Your note</h2>
					<p class="text-[13px] leading-5 whitespace-pre-wrap text-fg-muted">
						{device.settings.notes}
					</p>
				</div>
			{/if}
			<div class="flex flex-col gap-2.25 px-4 py-3.5">
				<h2 class="pb-0.75 text-[13px] leading-5 font-medium text-fg">{networkName(network)}</h2>
				<dl class="contents">
					<DataRow flat label={onNetBird ? 'NetBird IP' : 'Tailnet IP'} copy={tailnetIP(device)}>
						{tailnetIP(device) ?? '—'}
					</DataRow>
					{#if ipv6(device) && ipv6(device) !== tailnetIP(device)}
						<DataRow flat label="IPv6" copy={ipv6(device)}>{ipv6(device)}</DataRow>
					{/if}
					{#if device.tags.length}
						<div class="flex items-start justify-between gap-3">
							<dt class="shrink-0 text-[12px] leading-5 text-fg-faint">
								{onNetBird ? 'Groups' : 'Tags'}
							</dt>
							<dd class="min-w-0"><TagChips tags={device.tags} class="justify-end" /></dd>
						</div>
					{/if}
					<DataRow flat label="Route">
						{routeName(device).toLowerCase()}
						{#if live.snapshot?.relay.supported && live.snapshot.relay.derp.includes(device.id)}
							·
							<a
								href={resolve('/devices/relay')}
								class="underline decoration-line-heavy underline-offset-4 hover:text-fg"
							>
								try a peer relay
							</a>
						{/if}
					</DataRow>
					{#if device.path.endpoint}
						<DataRow flat label="Endpoint">{device.path.endpoint}</DataRow>
					{/if}
					{#if device.path.peerRelay}
						<DataRow flat label="Peer relay">{device.path.peerRelay}</DataRow>
					{/if}
					{#if device.path.relayServer}
						<DataRow flat label="Relay server">{device.path.relayServer}</DataRow>
					{/if}
					{#if device.path.directAt && device.path.kind !== 'direct' && !device.self}
						<DataRow flat label="Last direct">{ago(device.path.directAt, now)}</DataRow>
					{/if}
					{#if !onNetBird}
						<DataRow flat label="Home relay">{relayName(device.path.homeDerp) ?? '—'}</DataRow>
					{/if}
					{#if !device.self}
						<DataRow flat label="RTT">
							{device.path.unanswered ? 'no reply' : latency(device.path.rttMs)}
						</DataRow>
						<DataRow flat label="Traffic">
							↓{bytes(device.rxBytes)} ↑{bytes(device.txBytes)}
						</DataRow>
					{/if}
					{#if device.clientMetrics}
						{@const client = device.clientMetrics}
						<DataRow flat label="Tailscale client">
							{client.available ? 'reporting' : 'unavailable'}
							{#if client.lastSuccess}
								· {ago(client.lastSuccess, now)}
							{/if}
						</DataRow>
						{#if client.warnings != null}
							<DataRow flat label="Health warnings">{client.warnings}</DataRow>
						{/if}
						{#if client.drops != null}
							<DataRow flat label="Packets dropped">{client.drops.toLocaleString()}</DataRow>
						{/if}
						{#each ['direct_ipv4', 'direct_ipv6', 'derp', 'peer_relay_ipv4', 'peer_relay_ipv6'] as path (path)}
							{@const incoming = client.inbound?.[path]}
							{@const outgoing = client.outbound?.[path]}
							{#if incoming != null || outgoing != null}
								<DataRow
									flat
									label={path === 'derp' ? 'DERP' : path.replaceAll('_', ' ').replace('ipv', 'IPv')}
								>
									↓{incoming == null ? '—' : bytes(incoming)} ↑{outgoing == null
										? '—'
										: bytes(outgoing)}
								</DataRow>
							{/if}
						{/each}
					{/if}
					{#if device.exitNode}
						<DataRow flat label="Exit node">Bield's traffic</DataRow>
					{/if}
					{#if !onNetBird}
						<DataRow flat label="Key expiry">
							{device.keyExpiry ? expiry(device.keyExpiry) : 'disabled'}
						</DataRow>
					{/if}
					<DataRow flat label="Added">{shortDate(device.created)}</DataRow>
					{#if bieldNode}
						<DataRow flat label="Bield's own node">
							<a
								href={resolve('/devices/[id]', { id: bieldNode.id })}
								class="underline decoration-line-heavy underline-offset-4 hover:text-fg"
							>
								{bieldNode.name}
							</a>
						</DataRow>
					{/if}
				</dl>
			</div>
		</div>
	</div>

	{#if usage}
		<RunningNow
			deviceId={device.id}
			deviceName={device.name}
			ssh={sshReady(device.ssh)}
			sshUser={device.ssh?.user ?? ''}
			docker={device.docker}
			{units}
			{now}
			onall={() => showUsage('cpu')}
		/>
	{/if}
	{#if show.stats}
		<DiskCard {device} />
	{/if}

	<div class="space-y-4 border-t border-line p-4 sm:p-6">
		<!-- Two columns, each as long as its cards, so a tall card leaves no hole beside it. -->
		<div
			class={access
				? 'grid grid-cols-[minmax(0,1fr)] items-start gap-4 lg:grid-cols-2'
				: 'gap-4 space-y-4 lg:columns-2 [&>*]:break-inside-avoid'}
		>
			{#if access}
				<div class="space-y-4">{@render facts(device)}</div>
				<div class="space-y-4">{@render entry(device)}</div>
			{:else}
				{@render facts(device)}
			{/if}
		</div>
		{#if show.aiUsage}
			<DeviceCoding {device} {now} bind:glance />
		{/if}
	</div>
	<AdminOnly>
		<DeviceSettingsDialog {device} bind:open={editing} />
	</AdminOnly>
	{#if usage}
		<UsagePanel
			{device}
			bind:open={usageOpen}
			bind:metric={usageMetric}
			bind:at={usageAt}
			bind:range={() => keptHistoryRange(range.value), (r) => (range.value = r)}
		/>
	{/if}
{:else if live.snapshot}
	<EmptyState title="No device here" icon={Monitor}>
		It may have left {networkPlace(network)}.
		<a href={resolve('/devices')} class="text-fg underline underline-offset-4">
			See every device
		</a>.
	</EmptyState>
{:else}
	<div class="space-y-6 p-4 sm:p-6">
		<div class="space-y-2">
			<Skeleton class="h-7 w-48" />
			<Skeleton class="h-4 w-72 max-w-full" />
		</div>
		<div class="grid gap-4 xl:grid-cols-[minmax(0,1fr)_288px]">
			<Skeleton class="h-64 rounded-lg" />
			<Skeleton class="h-64 rounded-lg" />
		</div>
	</div>
{/if}
