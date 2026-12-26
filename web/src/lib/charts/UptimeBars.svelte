<!--
	A status page's bars: one for each part of a time, oldest on the left, grey
	if every result passed, amber if some failed and red if most did. A time
	with no results is only an outline. Pointing at a bar says when it was and
	how much passed.
-->
<script lang="ts">
	import type { UptimeBar } from '#lib/checks.js';
	import { dateTime, percent, timeOfDay } from '#lib/format.js';

	interface Props {
		bars: UptimeBar[];
		/** What the bars are of, for screen readers, such as "Uptime over the last day". */
		label: string;
		class?: string;
	}

	let { bars, label, class: className }: Props = $props();

	const known = $derived(bars.filter((b) => b.uptime !== null));
	const failed = $derived(known.filter((b) => (b.uptime ?? 100) < 100).length);

	function title(b: UptimeBar): string {
		const when = `${dateTime(b.from)} to ${timeOfDay(b.to)}`;
		if (b.uptime === null) {
			return `${when}: no results`;
		}
		return `${when}: ${b.uptime === 100 ? 'all passed' : `${percent(b.uptime, 1)} passed`}`;
	}

	function color(uptime: number | null): string {
		if (uptime === null) {
			return 'border border-line-strong';
		}
		return uptime === 100 ? 'bg-track' : uptime >= 50 ? 'bg-amber' : 'bg-red-fg';
	}
</script>

<div
	class={['flex h-5 items-stretch gap-[2px]', className]}
	role="img"
	aria-label={known.length
		? `${label}: ${failed ? `failures in ${failed} of ${known.length} bars` : 'no failures'}`
		: `${label}: no results yet`}
>
	{#each bars as b (b.from)}
		<span title={title(b)} class={['flex-1 rounded-[2px]', color(b.uptime)]}></span>
	{/each}
</div>
