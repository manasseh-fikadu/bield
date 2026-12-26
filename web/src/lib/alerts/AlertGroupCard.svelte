<!--
	Alerts of one kind under one heading, with what they're about in a line.
	Opening it shows each alert, with what can be done about it on its own.
-->
<script lang="ts">
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import { slide } from 'svelte/transition';
	import { severityMeta } from '#lib/alerts.js';
	import type { Alert, Device } from '#lib/api/types.js';
	import { ago } from '#lib/format.js';
	import AckAll from './AckAll.svelte';
	import AlertCard from './AlertCard.svelte';
	import { severityIcons } from './icons.js';

	interface Props {
		title: string;
		alerts: Alert[];
		deviceOf: (a: Alert) => Device | undefined;
		now: number;
	}

	let { title, alerts, deviceOf, now }: Props = $props();

	const uid = $props.id();
	let open = $state(false);

	const order = ['critical', 'warning', 'info'] as const;
	const severity = $derived(order.find((s) => alerts.some((a) => a.severity === s)) ?? 'info');
	const meta = $derived(severityMeta[severity]);
	const acked = $derived(alerts.every((a) => a.ackedAt));
	const SeverityIcon = $derived(severityIcons[severity]);
	const about = $derived([...new Set(alerts.map((a) => deviceOf(a)?.name ?? a.title))]);
	const latest = $derived(Math.max(...alerts.map((a) => Date.parse(a.openedAt))));
</script>

<div class={['rounded-lg border p-3', acked ? 'border-line bg-surface' : meta.box]}>
	<div class="flex flex-wrap items-start gap-x-2.5 gap-y-2">
		<SeverityIcon
			class={['mt-0.5 size-4 shrink-0', acked ? 'text-fg-faint' : meta.text]}
			strokeWidth={1.8}
		/>
		<div class="min-w-0 flex-1 basis-52">
			<h3 class={['text-[13px] leading-5 font-medium', acked ? 'text-fg-muted' : 'text-fg']}>
				<span class="sr-only">{meta.label}:</span>
				{title}
			</h3>
			<p class="mt-0.5 text-[12.5px] leading-5 break-words text-fg-subtle">{about.join(', ')}</p>
			<p class="mt-1 font-mono text-[11px] text-fg-faint">
				{acked ? 'All acknowledged' : `Latest ${ago(latest, now)}`}
			</p>
		</div>
		<div class="flex shrink-0 items-center gap-1.5">
			<AckAll {alerts} />
			<button
				type="button"
				class="flex h-6.5 items-center gap-1 rounded-[5px] px-1.5 text-[12px] leading-4 text-fg-muted transition-colors hover:text-fg pointer-coarse:h-8"
				aria-expanded={open}
				aria-controls="{uid}-alerts"
				onclick={() => (open = !open)}
			>
				{open ? 'Hide' : 'Show'} each
				<ChevronDown class={['size-3.5 transition-transform', open && 'rotate-180']} />
			</button>
		</div>
	</div>
	<div id="{uid}-alerts">
		{#if open}
			<div class="grid gap-2 pt-3" transition:slide={{ duration: 160 }}>
				{#each alerts as a (a.id)}
					<AlertCard alert={a} device={deviceOf(a)} {now} />
				{/each}
			</div>
		{/if}
	</div>
</div>
