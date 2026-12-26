<!--
	A check's last 24 hours as bars, an hour each, which is the time its uptime
	percentage is over. It loads while it's on screen, and again every five
	minutes.
-->
<script lang="ts">
	import { getCheckHistory } from '#lib/api/client.js';
	import type { CheckHistory } from '#lib/api/types.js';
	import UptimeBars from '#lib/charts/UptimeBars.svelte';
	import { whileVisible } from '#lib/charts/visible.js';
	import { uptimeBars } from '#lib/checks.js';

	interface Props {
		checkId: string;
		class?: string;
	}

	let { checkId, class: className }: Props = $props();

	let el = $state<HTMLElement>();
	let history = $state.raw<CheckHistory | null>(null);
	const day = 86_400_000;

	const bars = $derived(
		history
			? uptimeBars(
					Date.parse(history.from),
					Date.parse(history.to),
					history.uptime,
					history.runs,
					24
				)
			: uptimeBars(Date.now() - day, Date.now(), [], [], 24)
	);

	$effect(() => {
		const id = checkId;
		if (!el) {
			return;
		}
		let current = true;
		async function load() {
			try {
				const h = await getCheckHistory(id, '24h');
				if (current) {
					history = h;
				}
			} catch {
				// The bars stay as they were, and load again in five minutes.
			}
		}
		const stop = whileVisible(el, load, 300_000);
		return () => {
			current = false;
			stop();
		};
	});
</script>

<div bind:this={el} class={className}>
	<UptimeBars {bars} label="Uptime over the last 24 hours" />
</div>
