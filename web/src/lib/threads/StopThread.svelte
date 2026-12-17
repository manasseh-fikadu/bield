<!--
	Stop for a thread, for admins: it asks first, naming the thread and its
	machine, and then has Bield send the process SIGTERM. A thread still
	running 5 seconds later gets SIGKILL from the next Stop, which then says
	Force stop.
-->
<script lang="ts">
	import type { Thread } from '#lib/api/types.js';
	import { toast } from '#lib/toast.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import { stopThread } from './api.js';

	interface Props {
		thread: Thread;
		/** The name of its machine. */
		machine: string;
	}

	let { thread: t, machine }: Props = $props();

	let open = $state(false);
	let busy = $state(false);
	let running = $state(false);
	const label = $derived(running ? 'Force stop' : 'Stop');

	async function run() {
		busy = true;
		try {
			const res = await stopThread(t.deviceId, t.id);
			running = res.running;
			toast(
				res.running
					? `${t.title} is still running. Stop it again to force it.`
					: `Stopped ${t.title} on ${machine}`
			);
			open = false;
		} catch {
			// A toast said why.
		} finally {
			busy = false;
		}
	}
</script>

<Dialog bind:open title="{label} {t.title}?" description="On {machine}" width="sm:max-w-md">
	{#snippet trigger({ props })}
		<Button {...props} size="xs">{label}</Button>
	{/snippet}
	<p class="text-[13px] text-fg-muted">
		{#if running}
			Bield sends its process SIGKILL, which ends it at once.
		{:else}
			Bield sends its process SIGTERM. If it's still running 5 seconds later, Stop again forces it.
		{/if}
		Whatever the thread was doing is cut short.
	</p>
	{#snippet footer()}
		<Button variant="ghost" disabled={busy} onclick={() => (open = false)}>Cancel</Button>
		<Button variant="danger" loading={busy} onclick={run}>{label}</Button>
	{/snippet}
</Dialog>
