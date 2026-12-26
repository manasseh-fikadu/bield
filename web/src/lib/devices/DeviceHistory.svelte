<!--
	A device's history over a range: its CPU and memory, and under them its
	network, its round trip from the hub, and its disks, disk I/O, load,
	temperatures, fans, GPUs and battery if it reports them. The temperature,
	fan and GPU charts show one sensor or GPU at a time. Each chart says what it
	is now and how high it got. Pointing at one marks the time on all of them,
	and they say what they were then. The first chart also says what was running
	then, if Bield measures the machine. It loads again every minute.
-->
<script lang="ts">
	import { getDeviceHistory, getDeviceUsage } from '#lib/api/client.js';
	import type { Device, DeviceHistory, GPUHistory, UsageSample } from '#lib/api/types.js';
	import AreaChart from '#lib/charts/AreaChart.svelte';
	import { reading, startsLate, type Point } from '#lib/charts/path.js';
	import { rateAxisMax, valuesOf } from '#lib/docker/charts.js';
	import { bytes, dateTime, percent } from '#lib/format.js';
	import { historyRanges, rangeName, type HistoryRange } from '#lib/history.js';
	import { cpuText } from '#lib/usage.js';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';

	/** A line of a chart. */
	interface Line {
		key: string;
		label: string;
		points: Point[];
	}

	interface Axis {
		format: (v: number) => string;
		yMax?: number;
		/** Says the lowest value and not the highest, for what's worst when it's low. */
		low?: boolean;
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
	/** The time that's pointed at on any of the charts. */
	let at = $state<number | null>(null);
	/** When the data starts, if part of the range is from before it. */
	const since = $derived.by(() => {
		if (!history || from === undefined || to === undefined) {
			return null;
		}
		const h = history;
		return startsLate([h.cpu, h.memory, h.netRx, h.netTx, h.rtt], from, to);
	});
	const lineColors = [cpuColor, memoryColor];
	const rateText = (v: number) => `${bytes(v, 0)}/s`;
	const nothing = $derived(`Nothing measured in the last ${rangeName(range)}.`);

	/** What was running at the time being pointed at, once it has loaded. */
	let running = $state.raw<{ ts: number; sample: UsageSample | null } | null>(null);
	const loaded = new Map<string, UsageSample | null>();
	let waiting: ReturnType<typeof setTimeout> | undefined;

	function pointAt(ts: number | null) {
		at = ts;
		clearTimeout(waiting);
		if (ts === null || !measured || !history) {
			return;
		}
		const middle = ts + history.step / 2;
		const key = `${deviceId}:${ts}`;
		if (loaded.has(key)) {
			running = { ts, sample: loaded.get(key) ?? null };
			return;
		}
		// Sweeping across the chart shouldn't ask about every minute it passes.
		waiting = setTimeout(async () => {
			try {
				const { sample } = await getDeviceUsage(deviceId, middle);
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

<!-- What each line is now, or was at the time that's pointed at. -->
{#snippet values(lines: Line[], axis: Axis, colors: string[], limits: boolean)}
	{#each lines as line, i (line.key)}
		{@const r = reading(line.points, to ?? 0, history?.step ?? 0)}
		{@const v = at === null ? r.now : valueAt(line.points, at)}
		{@const limit = axis.low ? r.low : r.high}
		<span class="flex items-baseline gap-1.5 whitespace-nowrap">
			{#if lines.length > 1}
				<span class="h-0.5 w-3 shrink-0 self-center" style:background={colors[i]}></span>
				<span class="text-fg-muted">{line.label}</span>
			{/if}
			<span class="font-mono text-fg">{v === null ? '—' : axis.format(v)}</span>
			{#if limits && at === null && limit !== null}
				<span class="text-fg-faint">
					{axis.low ? 'low' : 'peak'} <span class="font-mono">{axis.format(limit)}</span>
				</span>
			{/if}
		</span>
	{/each}
	{#if at !== null}
		<span class="ml-auto font-mono whitespace-nowrap text-fg-faint">{moment(at)}</span>
	{/if}
{/snippet}

{#snippet chart(
	title: string,
	name: string,
	lines: Line[],
	axis: Axis,
	picker?: { names: string[]; shown: string; choose: (name: string) => void },
	none = nothing
)}
	{@const empty = !hasData(...lines.map((l) => l.points))}
	<div class="flex min-w-0 flex-col">
		<!-- As tall with a picker as without, so that the charts line up. -->
		<div class="flex h-6 items-center justify-between gap-3">
			<h3 class="truncate text-[13px] leading-5 font-medium text-fg">{title}</h3>
			{#if picker && picker.names.length > 1}
				<Select
					size="sm"
					aria-label="{title} to show"
					class="max-w-52 truncate"
					bind:value={() => picker.shown, picker.choose}
				>
					{#each picker.names as option (option)}
						<option value={option}>{option}</option>
					{/each}
				</Select>
			{/if}
		</div>
		<div class="mb-2 flex min-h-5 flex-wrap items-center gap-x-4 text-[12px] leading-5">
			{@render values(lines, axis, lineColors, true)}
		</div>
		<div class="relative">
			<AreaChart
				label="{name} over the last {rangeName(range)}"
				series={lines.map((l, i) => ({ ...l, color: lineColors[i] }))}
				{from}
				{to}
				yMax={axis.yMax}
				format={axis.format}
				height={104}
				fill={lines.length === 1}
				small
				cursor={at}
				onHover={(ts) => (at = ts)}
			/>
			{#if empty}
				<p class="absolute inset-0 grid place-items-center pb-5 pl-14 text-[12px] text-fg-faint">
					{none}
				</p>
			{/if}
		</div>
	</div>
{/snippet}

{#snippet small(title: string, name: string, points: Point[], axis: Axis)}
	{#if hasData(points)}
		{@render chart(title, name, [{ key: 'value', label: name, points }], axis)}
	{/if}
{/snippet}

{#snippet pick(
	title: string,
	choices: Choice[],
	chosen: string,
	choose: (name: string) => void,
	axis: Axis
)}
	{@const shown = choices.find((c) => c.name === chosen) ?? choices[0]}
	{#if shown}
		{@render chart(
			title,
			choices.length > 1 ? `${title}, ${shown.name},` : title,
			[{ key: 'value', label: shown.name, points: shown.points }],
			axis,
			{ names: choices.map((c) => c.name), shown: shown.name, choose }
		)}
	{/if}
{/snippet}

{#snippet rates(title: string, name: string, first: Line, second: Line)}
	{@render chart(title, name, [first, second], {
		format: rateText,
		yMax: rateAxisMax(valuesOf(first.points, second.points))
	})}
{/snippet}

<div class="flex flex-col gap-3.5">
	<div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
		<div class="flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px] leading-5">
			<h2 class="text-[13px] font-medium text-fg">History</h2>
			{#if history}
				{@render values(
					[
						{ key: 'cpu', label: 'CPU', points: history.cpu },
						{ key: 'memory', label: 'Memory', points: history.memory }
					],
					{ format: percent },
					[cpuColor, memoryColor],
					false
				)}
			{/if}
			{#if since !== null && at === null}
				<span class="text-fg-faint">No data before {dateTime(since)}</span>
			{/if}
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
						{ key: 'cpu', label: 'CPU', color: cpuColor, points: h.cpu },
						{ key: 'mem', label: 'Memory', color: memoryColor, points: h.memory }
					]}
					{from}
					{to}
					height={154}
					yMax={100}
					format={(v) => `${v.toFixed(0)}%`}
					onSelect={onSelect && ((ts) => onSelect(ts + h.step / 2))}
					cursor={at}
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
		<div class="grid gap-x-8 gap-y-6 md:grid-cols-2">
			{#if measured || hasData(h.netRx, h.netTx)}
				{@render rates(
					'Network',
					'Network traffic',
					{ key: 'rx', label: 'Down', points: h.netRx },
					{ key: 'tx', label: 'Up', points: h.netTx }
				)}
			{/if}
			{#if !device.self}
				{@render chart(
					'Round trip from the hub',
					'Round-trip time from the hub',
					[{ key: 'rtt', label: 'RTT', points: h.rtt }],
					{ format: (v) => `${v.toFixed(0)} ms` },
					undefined,
					`${h.rtt.length ? 'No ping got a reply' : 'No pings yet'} in the last ${rangeName(range)}.`
				)}
			{/if}
			{@render small('Disk', 'Disk', h.disk, { format: percent, yMax: 100 })}
			{#each h.disks as d (d.mount)}
				{@render small(`Disk ${d.mount}`, `Disk ${d.mount}`, d.used, {
					format: percent,
					yMax: 100
				})}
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
			{@render small('Load, 1 minute', 'Load', h.load, { format: (v) => v.toFixed(2) })}
			{@render pick('Temperature', temperatures(h), sensor, (name) => (sensor = name), {
				format: (v) => `${v.toFixed(0)}°C`
			})}
			{@render pick(
				'Fan',
				h.fans.map((f) => ({ name: f.name, points: f.rpm })),
				fan,
				(name) => (fan = name),
				{ format: (v) => `${v.toFixed(0)} rpm` }
			)}
			{#each gpuCharts as c (c.title)}
				{@const gpus = gpusOf(h)}
				{#if gpus.shown && hasData(c.of(gpus.shown))}
					{@render pick(
						c.title,
						gpus.all.map((g) => ({ name: g.name, points: c.of(g) })),
						gpus.shown.name,
						(name) => (gpu = name),
						{ format: c.format, yMax: c.yMax }
					)}
				{/if}
			{/each}
			{@render small('Battery', 'Battery', h.battery, { format: percent, yMax: 100, low: true })}
		</div>
	{:else if failed}
		<p class="grid h-40 place-items-center text-[13px] text-fg-faint">
			Couldn't load the history. Bield tries again in a minute.
		</p>
	{:else}
		<Skeleton class="h-40" />
	{/if}
</div>
