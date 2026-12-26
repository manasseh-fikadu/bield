<!--
	A time-series chart of one or more lines, each with a faint area under it.
	Pointing at it, or focusing it and pressing the arrow keys, shows every
	series' value at that time. Charts next to each other can share the time
	that's pointed at. The lines draw in from the left once.
-->
<script lang="ts" module>
	import type { Point } from './path.js';

	export interface ChartSeries {
		key: string;
		label: string;
		/** A CSS color. */
		color: string;
		/** The series' points, oldest first. */
		points: Point[];
	}
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import {
		areaPath,
		linePath,
		nearest,
		niceMax,
		niceMin,
		runs,
		timeTicks,
		typicalStep
	} from './path.js';

	interface Props {
		series: ChartSeries[];
		/** What the chart shows, for screen readers, such as "CPU over the last hour". */
		label: string;
		height?: number;
		/** The value at the top of the axis. A round number above the largest value if it's not given. */
		yMax?: number;
		/** Formats a value for the axis and the tooltip. */
		format?: (v: number) => string;
		/** The time at the left edge, in Unix milliseconds. The first point's if it's not given. */
		from?: number;
		/** The time at the right edge. The last point's if it's not given. */
		to?: number;
		/** Makes points selectable, with a click or Enter. */
		onSelect?: (ts: number) => void;
		/** Areas under the lines. Turn them off when several series overlap. */
		fill?: boolean;
		/**
		 * A small chart among others: the axis only says its top and bottom, and
		 * there's no tooltip, so whatever holds the chart shows the values.
		 */
		small?: boolean;
		/** Draws the tooltip's body for a time, in place of each series' value. */
		tooltip?: Snippet<[number]>;
		/** Called with the time being pointed at, or null when it stops. */
		onHover?: (ts: number | null) => void;
		/** A time that's pointed at on another chart, to mark on this one. */
		cursor?: number | null;
	}

	let {
		series,
		label,
		height = 160,
		yMax,
		format = (v: number) => v.toFixed(0),
		from,
		to,
		onSelect,
		fill = true,
		small = false,
		tooltip,
		onHover,
		cursor = null
	}: Props = $props();

	let width = $state(0);
	/** The time being pointed at, or null. */
	let hoverAt: number | null = $state(null);
	const hover = $derived(hoverAt ?? cursor);
	let tooltipWidth = $state(0);

	function setHover(ts: number | null) {
		if (ts !== hoverAt) {
			hoverAt = ts;
			onHover?.(ts);
		}
	}

	const all = $derived(series.flatMap((s) => s.points));
	const t0 = $derived(
		from ?? (all.length ? Math.min(...all.map((p) => p.ts)) : Date.now() - 3_600_000)
	);
	const t1 = $derived(to ?? (all.length ? Math.max(...all.map((p) => p.ts)) : Date.now()));
	const top = $derived(
		yMax !== undefined && yMax > 0 ? yMax : niceMax(Math.max(0, ...all.map((p) => p.v ?? 0)) * 1.1)
	);
	const bottom = $derived(niceMin(Math.min(0, ...all.map((p) => p.v ?? 0)) * 1.1));
	/** The values the axis labels. */
	const yTicks = $derived((small ? [0, 1] : [0, 0.5, 1]).map((f) => bottom + f * (top - bottom)));
	/** The width of a character of the axis' labels. */
	const charWidth = 7;
	/** Room for the labels. Small charts keep the same, so that charts above each other line up. */
	const pad = $derived({
		left: Math.max(
			small ? 58 : 40,
			Math.ceil(Math.max(...yTicks.map((t) => format(t).length)) * charWidth) + 8
		),
		right: 4,
		top: 6,
		bottom: 22
	});
	const innerW = $derived(Math.max(0, width - pad.left - pad.right));
	const innerH = $derived(height - pad.top - pad.bottom);
	const baseline = $derived(pad.top + innerH);
	const step = $derived(typicalStep(series[0]?.points ?? []));
	const times = $derived([...new Set(all.map((p) => p.ts))].sort((a, b) => a - b));

	function x(ts: number): number {
		return pad.left + (t1 > t0 ? ((ts - t0) / (t1 - t0)) * innerW : innerW / 2);
	}

	function y(v: number): number {
		return pad.top + innerH - ((Math.min(v, top) - bottom) / (top - bottom)) * innerH;
	}

	const xTicks = $derived(width > 0 ? timeTicks(t0, t1, Math.max(2, Math.floor(innerW / 84))) : []);

	/** Where a label goes: under its time, but never past the chart's edges. */
	function labelX(ts: number, label: string): number {
		const half = (label.length * charWidth) / 2;
		return Math.min(Math.max(x(ts), half), width - half);
	}

	function valueAt(s: ChartSeries, ts: number): number | null {
		return s.points.find((p) => p.ts === ts)?.v ?? null;
	}

	function when(ts: number): string {
		return new Date(ts).toLocaleString(undefined, {
			month: 'short',
			day: 'numeric',
			hour: 'numeric',
			minute: '2-digit'
		});
	}

	/** The time of the point nearest the pointer. */
	function timeAt(e: MouseEvent): number | null {
		if (!times.length || innerW <= 0) {
			return null;
		}
		const rect = (e.currentTarget as Element).getBoundingClientRect();
		const ts = t0 + ((e.clientX - rect.left - pad.left) / innerW) * (t1 - t0);
		return times[nearest(times, ts)];
	}

	function onkeydown(e: KeyboardEvent) {
		if (!times.length) {
			return;
		}
		const i = hover === null ? times.length - 1 : nearest(times, hover);
		switch (e.key) {
			case 'ArrowLeft':
				setHover(times[Math.max(0, i - 1)]);
				break;
			case 'ArrowRight':
				setHover(times[Math.min(times.length - 1, i + 1)]);
				break;
			case 'Home':
				setHover(times[0]);
				break;
			case 'End':
				setHover(times[times.length - 1]);
				break;
			case 'Enter':
			case ' ':
				if (hover !== null && onSelect) {
					onSelect(hover);
				}
				break;
			default:
				return;
		}
		e.preventDefault();
	}

	/** The tooltip's text, for screen readers. */
	const valueText = $derived(
		hover === null
			? undefined
			: `${when(hover)}: ${series
					.map((s) => {
						const v = valueAt(s, hover!);
						return `${s.label} ${v === null ? 'no data' : format(v)}`;
					})
					.join(', ')}`
	);
</script>

<div bind:clientWidth={width} class="relative w-full select-none" style:height="{height}px">
	{#if width > 0}
		<svg
			{width}
			{height}
			class={['block touch-pan-y rounded-sm', onSelect && 'cursor-pointer']}
			role="slider"
			tabindex="0"
			aria-label={label}
			aria-valuemin={times[0]}
			aria-valuemax={times[times.length - 1]}
			aria-valuenow={hover ?? undefined}
			aria-valuetext={valueText}
			onpointermove={(e) => setHover(timeAt(e))}
			onpointerleave={() => setHover(null)}
			onfocus={() => setHover(hoverAt ?? times[times.length - 1] ?? null)}
			onblur={() => setHover(null)}
			{onkeydown}
			onclick={(e) => {
				// From the click itself: on touch screens, pointerleave clears the
				// hover before the click arrives.
				const ts = timeAt(e);
				if (ts !== null && onSelect) {
					onSelect(ts);
				}
			}}
		>
			{#each yTicks as t, i (i)}
				<line x1={pad.left} x2={width - pad.right} y1={y(t)} y2={y(t)} stroke="var(--color-line)" />
				<text
					x={pad.left - 8}
					y={y(t) + 4}
					text-anchor="end"
					class="fill-fg-faint font-mono text-[11px]"
				>
					{format(t)}
				</text>
			{/each}
			{#each xTicks as t (t.ts)}
				<text
					x={labelX(t.ts, t.label)}
					y={height - 6}
					text-anchor="middle"
					class="fill-fg-faint font-mono text-[11px]"
				>
					{t.label}
				</text>
			{/each}
			<g class="animate-wipe">
				{#each series as s (s.key)}
					{#each runs(s.points, x, y, step * 3) as run, j (j)}
						{@const end = run[run.length - 1]}
						{#if end[0] - run[0][0] < 3}
							<!-- A point between two gaps has no line, and a machine's first few on a long chart have one too short to see. -->
							<circle cx={end[0]} cy={end[1]} r="2" fill={s.color} />
						{:else}
							{#if fill}
								<path d={areaPath(run, baseline)} fill={s.color} fill-opacity="0.1" />
							{/if}
							<path
								d={linePath(run)}
								fill="none"
								stroke={s.color}
								stroke-width="1.5"
								stroke-linejoin="round"
							/>
						{/if}
					{/each}
				{/each}
			</g>
			{#if hover !== null && hover >= t0 && hover <= t1}
				<line
					x1={x(hover)}
					x2={x(hover)}
					y1={pad.top}
					y2={baseline}
					stroke="var(--color-fg-faint)"
				/>
				{#each series as s (s.key)}
					{@const v = valueAt(s, hover)}
					{#if v !== null}
						<circle
							cx={x(hover)}
							cy={y(v)}
							r="3"
							fill={s.color}
							stroke="var(--color-surface)"
							stroke-width="2"
						/>
					{/if}
				{/each}
			{/if}
		</svg>
		{#if hoverAt !== null && hover !== null && !small}
			{@const at = x(hover)}
			<div
				bind:clientWidth={tooltipWidth}
				class="pointer-events-none absolute -top-0.5 z-10 flex min-w-36 flex-col gap-1 rounded-lg border border-line-strong bg-raised p-3 shadow-popover"
				style:left="{at <= width / 2
					? Math.max(0, Math.min(at + 12, width - tooltipWidth - 2))
					: Math.max(0, at - 14 - tooltipWidth)}px"
				aria-hidden="true"
			>
				{#if tooltip}
					{@render tooltip(hover)}
				{:else}
					<div class="font-mono text-[11px] leading-4 text-fg-faint">{when(hover)}</div>
					{#each series as s (s.key)}
						{@const v = valueAt(s, hover)}
						<div class="flex items-center justify-between gap-4 text-[12px] leading-4.25">
							<span class="flex items-center gap-1.5 text-fg-muted">
								<span class="h-0.5 w-3" style:background={s.color}></span>
								{s.label}
							</span>
							<span class="font-mono text-fg">{v === null ? '—' : format(v)}</span>
						</div>
					{/each}
				{/if}
			</div>
		{/if}
	{/if}
</div>
