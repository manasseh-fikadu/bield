<!--
	A button for admins that acknowledges several alerts, one after another. It
	isn't there when nobody has to.
-->
<script lang="ts">
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { ackAlert } from '#lib/api/client.js';
	import type { Alert } from '#lib/api/types.js';
	import Button from '#lib/ui/Button.svelte';

	interface Props {
		alerts: Alert[];
		class?: string;
	}

	let { alerts, class: className }: Props = $props();

	let busy = $state(false);
	const waiting = $derived(alerts.filter((a) => !a.ackedAt));

	async function acknowledge() {
		busy = true;
		try {
			for (const a of waiting) {
				await ackAlert(a.id, true);
			}
		} catch {
			// The client showed the error. The rest stay as they are, to try again.
		} finally {
			busy = false;
		}
	}
</script>

{#if waiting.length > 1 || busy}
	<AdminOnly>
		<Button size="xs" loading={busy} class={className} onclick={acknowledge}>
			Acknowledge all {waiting.length}
		</Button>
	</AdminOnly>
{/if}
