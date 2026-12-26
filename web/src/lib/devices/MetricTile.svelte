<!--
	One of a container's metrics: its name, its value, or two for one that goes
	two ways, a meter if it has one, and a line under it.
-->
<script lang="ts">
	import Meter from '#lib/ui/Meter.svelte';

	interface Props {
		label: string;
		value?: string;
		/** The values of a metric that goes two ways, such as reads and writes. */
		ways?: { mark: string; name: string; value: string }[];
		sub?: string;
		/** How much is used, in percent, for a meter under the value. */
		meter?: number | null;
		warn?: number;
		crit?: number;
	}

	let { label, value, ways, sub, meter, warn, crit }: Props = $props();
</script>

<div class="min-w-0 card p-4">
	<div class="text-[12px] text-fg-subtle">{label}</div>
	{#if ways}
		<div class="mt-1.5 space-y-0.5">
			{#each ways as w (w.name)}
				<div class="flex min-w-0 gap-2 num text-[14px] leading-5 text-fg">
					<span class="shrink-0 text-fg-faint" aria-hidden="true">{w.mark}</span>
					<span class="sr-only">{w.name}</span>
					<span class="truncate">{w.value}</span>
				</div>
			{/each}
		</div>
	{:else}
		<div class="mt-1 truncate num text-[22px] font-medium tracking-[-0.02em] text-fg">{value}</div>
	{/if}
	{#if meter !== undefined}
		<Meter value={meter} {warn} {crit} class="mt-2" />
	{/if}
	{#if sub}
		<div class="mt-1.5 truncate text-[12px] text-fg-subtle">{sub}</div>
	{/if}
</div>
