<!--
	Stop for a thread, for admins: it asks first, naming the thread and its
	machine, and then has Bield send the process SIGTERM. A thread still
	running 5 seconds later gets SIGKILL from the next Stop, which then says
	Force stop, as the list does for one that a Stop elsewhere left running.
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
	// Whether the next Stop sends SIGKILL: what the list says, until a Stop
	// here says otherwise.
	let force = $derived(t.force ?? false);
	const label = $derived(force ? 'Force stop' : 'Stop');

	async function run() {
		busy = true;
		try {
			const res = await stopThread(t.deviceId, t.id);
			const kill = res.signal === 'KILL';
			force = res.running;
			toast(
				res.running
					? kill
						? `${t.title} is still running, even after SIGKILL.`
						: `${t.title} is still running after SIGTERM. Stop it again to force it.`
					: `${kill ? 'Force stopped' : 'Stopped'} ${t.title} on ${machine}`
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
		<Button {...props} size="xs" variant="ghost" aria-label="{label} {t.title}">{label}</Button>
	{/snippet}
	<p class="text-[13px] text-fg-muted">
		{#if force}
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
