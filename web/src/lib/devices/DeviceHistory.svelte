<!--
	A device's history over a range: its CPU and memory, and under them its
	network, its round trip from the hub, and its disks, disk I/O, load,
	temperatures, fans, GPUs and battery if it reports them. The temperature,
	fan and GPU charts show one sensor or GPU at a time. Pointing at the first chart says
	what was running then, if Bield measures the machine. It loads again
	every minute.
-->
<script lang="ts">
	import { getDeviceHistory, getDeviceUsage } from '#lib/api/client.js';
	import type { Device, DeviceHistory, GPUHistory, UsageSample } from '#lib/api/types.js';
	import AreaChart from '#lib/charts/AreaChart.svelte';
	import type { Point } from '#lib/charts/path.js';
	import { percent, rateShort } from '#lib/format.js';
	import { historyRanges, rangeName, type HistoryRange } from '#lib/history.js';
	import { cpuText } from '#lib/usage.js';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';

	/** One of the two lines of a chart of bytes per second. */
	interface Rate {
		key: string;
		label: string;
		points: Point[];
	}

	/** A sensor, fan or GPU that a chart can show. */
	interface Choice {
		name: string;
		points: Point[];
	}

	interface Props {
		device: Device;
		range: HistoryRange;
		/**
		 * Makes the CPU and memory chart clickable. It's called with the
		 * middle of the step that was clicked, in Unix milliseconds.
		 */
		onSelect?: (ts: number) => void;
	}

	let { device, range = $bindable(), onSelect }: Props = $props();

	let history = $state.raw<DeviceHistory | null>(null);
	let failed = $state(false);
	// Every snapshot passes in a new `device`, so the effect reads only its
	// ID, and loads again only for another device or range.
	const deviceId = $derived(device.id);
	const measured = $derived(!!device.measuredBy);

	$effect(() => {
		const id = deviceId;
		const r = range;
		let current = true;
		history = null;
		failed = false;
		async function load() {
			try {
				const h = await getDeviceHistory(id, r);
				if (current) {
					history = h;
					failed = false;
				}
			} catch {
				if (current) {
					failed = true;
				}
			}
		}
		load();
		const timer = setInterval(load, 60_000);
		return () => {
			current = false;
			clearInterval(timer);
		};
	});

	/** The sensor, the fan and the GPU that the charts show, if they were chosen. */
	let sensor = $state('');
	let fan = $state('');
	let gpu = $state('');

	/** The GPU charts, which all show the same GPU. */
	const gpuCharts = [
		{ title: 'GPU', of: (g: GPUHistory) => g.usage, format: percent, yMax: 100 },
		{ title: 'GPU memory', of: (g: GPUHistory) => g.memory, format: percent, yMax: 100 },
		{
			title: 'GPU power',
			of: (g: GPUHistory) => g.power,
			format: (v: number) => `${v.toFixed(0)} W`
		},
		{
			title: 'GPU temperature',
			of: (g: GPUHistory) => g.temp,
			format: (v: number) => `${v.toFixed(0)}°C`
		}
	];

	/** The GPUs that say something, and the one to show: the chosen one, or the one that says most. */
	function gpusOf(h: DeviceHistory) {
		const says = (g: GPUHistory) => gpuCharts.filter((c) => hasData(c.of(g))).length;
		const all = h.gpus.filter((g) => says(g) > 0);
		const most = Math.max(...all.map(says));
		return { all, shown: all.find((g) => g.name === gpu) ?? all.find((g) => says(g) === most) };
	}

	/** What the temperature chart can show: the Temperature tile's sensor, and each of the others. */
	function temperatures(h: DeviceHistory): Choice[] {
		const main = h.sensors.some((s) => s.name.startsWith('CPU')) ? 'CPU' : 'Main';
		return [
			{ name: main, points: h.temp },
			...h.sensors.filter((s) => s.name !== main).map((s) => ({ name: s.name, points: s.temp }))
		].filter((c) => hasData(c.points));
	}

	function hasData(...series: Point[][]): boolean {
		return series.some((points) => points.some((p) => p.v !== null));
	}

	const cpuColor = 'var(--color-lamp)';
	const memoryColor = 'var(--color-blue)';

	const from = $derived(history ? Date.parse(history.from) : undefined);
	const to = $derived(history ? Date.parse(history.to) : undefined);
	const nothing = $derived(`Nothing measured in the last ${rangeName(range)}.`);

	/** What was running at the time being pointed at, once it has loaded. */
	let running = $state.raw<{ ts: number; sample: UsageSample | null } | null>(null);
	const loaded = new Map<string, UsageSample | null>();
	let waiting: ReturnType<typeof setTimeout> | undefined;

	function pointAt(ts: number | null) {
		clearTimeout(waiting);
		if (ts === null || !measured || !history) {
			return;
		}
		const at = ts + history.step / 2;
		const key = `${deviceId}:${ts}`;
		if (loaded.has(key)) {
			running = { ts, sample: loaded.get(key) ?? null };
			return;
		}
		// Sweeping across the chart shouldn't ask about every minute it passes.
		waiting = setTimeout(async () => {
			try {
				const { sample } = await getDeviceUsage(deviceId, at);
				loaded.set(key, sample ?? null);
				running = { ts, sample: sample ?? null };
			} catch {
				// The tooltip keeps to the chart's own values.
			}
		}, 150);
	}

	function moment(ts: number): string {
		return new Date(ts).toLocaleString(undefined, {
			weekday: 'short',
			hour: 'numeric',
			minute: '2-digit'
		});
	}

	function valueAt(points: Point[], ts: number): number | null {
		return points.find((p) => p.ts === ts)?.v ?? null;
	}
</script>

{#snippet tooltip(ts: number)}
	{@const h = history}
	{@const sample = running?.ts === ts ? running.sample : null}
	{@const cpu = h ? valueAt(h.cpu, ts) : null}
	{@const memory = h ? valueAt(h.memory, ts) : null}
	<div class="flex w-56 flex-col gap-2">
		<div class="flex justify-between gap-3">
			<span class="text-[12px] leading-4 font-medium text-fg">
				{measured ? 'What was running' : 'At this time'}
			</span>
			<span class="shrink-0 font-mono text-[12px] leading-4 text-fg-faint">{moment(ts)}</span>
		</div>
		<div class="flex flex-col gap-0.75">
			{#each (sample?.groups ?? []).toSorted((a, b) => b.cpu - a.cpu).slice(0, 3) as g, i (g.key)}
				<div class="flex justify-between gap-3">
					<span class={['truncate text-[12px] leading-4.25', i ? 'text-fg-muted' : 'text-fg']}>
						{g.name}
					</span>
					<span class={['font-mono text-[12px] leading-4.25', i ? 'text-fg-muted' : 'text-fg']}>
						{cpuText(g.cpu)}
					</span>
				</div>
			{/each}
			<div class={['flex justify-between gap-3', sample && 'border-t border-line-strong pt-1.25']}>
				<span class="text-[12px] leading-4.25 text-fg-faint">Total CPU</span>
				<span class="font-mono text-[12px] leading-4.25 text-fg">{percent(cpu)}</span>
			</div>
			<div class="flex justify-between gap-3">
				<span class="text-[12px] leading-4.25 text-fg-faint">Memory</span>
				<span class="font-mono text-[12px] leading-4.25 text-fg">{percent(memory)}</span>
			</div>
		</div>
	</div>
{/snippet}

{#snippet small(
	title: string,
	name: string,
	points: Point[],
	format: (v: number) => string,
	yMax?: number
)}
	{#if hasData(points)}
		<div class="flex min-w-0 flex-col gap-2">
			<h3 class="text-[12px] leading-4 font-normal text-fg-muted">{title}</h3>
			<AreaChart
				label="{name} over the last {rangeName(range)}"
				series={[{ key: 'value', label: name, color: 'var(--color-lamp)', points }]}
				{from}
				{to}
				{yMax}
				{format}
				height={64}
				fill={false}
				compact
			/>
		</div>
	{/if}
{/snippet}

{#snippet pick(
	title: string,
	choices: Choice[],
	chosen: string,
	choose: (name: string) => void,
	format: (v: number) => string,
	yMax?: number
)}
	{@const shown = choices.find((c) => c.name === chosen) ?? choices[0]}
	{#if shown}
		<div class="flex min-w-0 flex-col gap-2">
			<!-- As tall as the other charts' titles, so that the charts line up. -->
			<div class="flex h-4 items-center justify-between gap-3">
				<h3 class="shrink-0 text-[12px] leading-4 font-normal text-fg-muted">{title}</h3>
				{#if choices.length > 1}
					<Select
						size="sm"
						aria-label="{title} to show"
						class="max-w-52 truncate"
						bind:value={() => shown.name, choose}
					>
						{#each choices as c (c.name)}
							<option value={c.name}>{c.name}</option>
						{/each}
					</Select>
				{/if}
			</div>
			<AreaChart
				label="{title}{choices.length > 1 ? `, ${shown.name},` : ''} over the last {rangeName(
					range
				)}"
				series={[
					{ key: 'value', label: shown.name, color: 'var(--color-lamp)', points: shown.points }
				]}
				{from}
				{to}
				{yMax}
				{format}
				height={64}
				fill={false}
				compact
			/>
		</div>
	{/if}
{/snippet}

{#snippet rates(title: string, name: string, first: Rate, second: Rate)}
	<div class="flex min-w-0 flex-col gap-2">
		<div class="flex justify-between gap-3">
			<h3 class="truncate text-[12px] leading-4 font-normal text-fg-muted">{title}</h3>
			<span class="flex shrink-0 items-center gap-3 text-[12px] leading-4 text-fg-faint">
				<span class="flex items-center gap-1.5">
					<span class="h-0.5 w-3 shrink-0 bg-lamp"></span>{first.label}
				</span>
				<span class="flex items-center gap-1.5">
					<span class="h-0.5 w-3 shrink-0 bg-fg-faint"></span>{second.label}
				</span>
			</span>
		</div>
		<div class="relative">
			<AreaChart
				label="{name} over the last {rangeName(range)}"
				series={[
					{ ...second, color: 'var(--color-fg-faint)' },
					{ ...first, color: 'var(--color-lamp)' }
				]}
				{from}
				{to}
				height={64}
				fill={false}
				compact
				format={(v) => `${rateShort(v)}/s`}
			/>
			{#if !hasData(first.points, second.points)}
				<p class="absolute inset-0 grid place-items-center text-[12px] text-fg-faint">
					{nothing}
				</p>
			{/if}
		</div>
	</div>
{/snippet}

<div class="flex flex-col gap-3.5">
	<div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
		<div class="flex items-center gap-4">
			<h2 class="text-[13px] leading-5 font-medium text-fg">History</h2>
			<span class="flex items-center gap-1.5 text-[12px] leading-4 text-fg-faint">
				<span class="h-0.5 w-3 shrink-0" style:background={cpuColor}></span>CPU
			</span>
			<span class="flex items-center gap-1.5 text-[12px] leading-4 text-fg-faint">
				<span class="h-0.5 w-3 shrink-0" style:background={memoryColor}></span>Memory
			</span>
		</div>
		<Segmented bind:value={range} options={historyRanges} label="Time range" />
	</div>

	{#if history}
		{@const h = history}
		{#if measured || hasData(h.cpu, h.memory, h.netRx, h.netTx)}
			<div class="relative">
				<AreaChart
					label="CPU and memory over the last {rangeName(range)}"
					series={[
						{ key: 'mem', label: 'Memory', color: memoryColor, points: h.memory },
						{ key: 'cpu', label: 'CPU', color: cpuColor, points: h.cpu }
					]}
					{from}
					{to}
					height={154}
					yMax={100}
					format={(v) => `${v.toFixed(0)}%`}
					onSelect={onSelect && ((ts) => onSelect(ts + h.step / 2))}
					onHover={pointAt}
					{tooltip}
				/>
				{#if !hasData(h.cpu, h.memory)}
					<p class="absolute inset-0 grid place-items-center pb-6 pl-10 text-[13px] text-fg-faint">
						{nothing}
					</p>
				{/if}
			</div>
		{/if}
		<div class="grid gap-6 md:grid-cols-2">
			{#if measured || hasData(h.netRx, h.netTx)}
				{@render rates(
					'Network',
					'Network traffic',
					{ key: 'rx', label: 'Down', points: h.netRx },
					{ key: 'tx', label: 'Up', points: h.netTx }
				)}
			{/if}
			{#if !device.self}
				<div class="flex min-w-0 flex-col gap-2">
					<div class="flex justify-between gap-3">
						<h3 class="text-[12px] leading-4 font-normal text-fg-muted">Round trip from the hub</h3>
					</div>
					<div class="relative">
						<AreaChart
							label="Round-trip time from the hub over the last {rangeName(range)}"
							series={[{ key: 'rtt', label: 'RTT', color: 'var(--color-lamp)', points: h.rtt }]}
							{from}
							{to}
							height={64}
							fill={false}
							compact
							format={(v) => `${v.toFixed(0)} ms`}
						/>
						{#if !hasData(h.rtt)}
							<p class="absolute inset-0 grid place-items-center text-[12px] text-fg-faint">
								{h.rtt.length ? 'No ping got a reply' : 'No pings yet'} in the last {rangeName(
									range
								)}.
							</p>
						{/if}
					</div>
				</div>
			{/if}
			{@render small('Disk', 'Disk', h.disk, percent, 100)}
			{#each h.disks as d (d.mount)}
				{@render small(`Disk ${d.mount}`, `Disk ${d.mount}`, d.used, percent, 100)}
			{/each}
			{#each h.drives as d (d.name)}
				{@const name = h.drives.length > 1 ? ` ${d.name}` : ''}
				{@render rates(
					`Disk I/O${name}`,
					`Disk${name} reads and writes`,
					{ key: 'read', label: 'Read', points: d.read },
					{ key: 'write', label: 'Write', points: d.write }
				)}
			{/each}
			{@render small('Load, 1 minute', 'Load', h.load, (v) => v.toFixed(2))}
			{@render pick(
				'Temperature',
				temperatures(h),
				sensor,
				(name) => (sensor = name),
				(v) => `${v.toFixed(0)}°C`
			)}
			{@render pick(
				'Fan',
				h.fans.map((f) => ({ name: f.name, points: f.rpm })),
				fan,
				(name) => (fan = name),
				(v) => `${v.toFixed(0)} rpm`
			)}
			{#each gpuCharts as c (c.title)}
				{@const gpus = gpusOf(h)}
				{#if gpus.shown && hasData(c.of(gpus.shown))}
					{@render pick(
						c.title,
						gpus.all.map((g) => ({ name: g.name, points: c.of(g) })),
						gpus.shown.name,
						(name) => (gpu = name),
						c.format,
						c.yMax
					)}
				{/if}
			{/each}
			{@render small('Battery', 'Battery', h.battery, percent, 100)}
		</div>
	{:else if failed}
		<p class="grid h-40 place-items-center text-[13px] text-fg-faint">
			Couldn't load the history. Bield tries again in a minute.
		</p>
	{:else}
		<Skeleton class="h-40" />
	{/if}
</div>
