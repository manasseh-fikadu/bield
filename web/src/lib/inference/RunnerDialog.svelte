<!--
	Asks an admin to confirm starting or stopping a model runner, and does it.
	Set `pending` to open it. The server logs what was done in the activity log;
	if it fails, a toast says why and the dialog stays open.
-->
<script lang="ts">
	import { mutate } from '#lib/api/client.js';
	import type { InferenceAction, InferenceActionResult } from '#lib/api/types.js';
	import { toast } from '#lib/toast.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import { actionCopy, type PendingRunner } from './inference.js';

	interface Props {
		/** What to confirm, or null. It is set back to null when the dialog closes. */
		pending: PendingRunner | null;
		/** Called after it worked, to load what changed. */
		ondone?: () => void;
	}

	let { pending = $bindable(), ondone }: Props = $props();

	let busy = $state(false);
	let open = $state(false);
	// The dialog keeps what it asked while it fades out.
	let shown = $state<PendingRunner | null>(null);

	$effect(() => {
		if (pending) {
			shown = pending;
			open = true;
		}
	});

	$effect(() => {
		if (!open) {
			pending = null;
		}
	});

	const copy = $derived(shown ? actionCopy(shown) : null);

	async function run() {
		// A slow stop can outlast the dialog, which may be open for another
		// runner by the time it's done, so this answer is about this one.
		const target = shown;
		if (!target) {
			return;
		}
		busy = true;
		try {
			const { runner: r, action } = target;
			const res = await mutate<InferenceActionResult>(
				'POST',
				`devices/${encodeURIComponent(r.device)}/inference/${r.port}/${action}`,
				{ unit: r.unit, unitUser: r.unitUser, container: r.container } satisfies InferenceAction
			);
			toast(`${action === 'start' ? 'Started' : 'Stopped'} ${res.name} on ${r.deviceName}`);
			if (shown === target) {
				open = false;
			}
			ondone?.();
		} catch {
			// A toast said why.
		} finally {
			busy = false;
		}
	}
</script>

<Dialog
	bind:open
	title={copy?.title ?? ''}
	description={shown ? `On ${shown.runner.deviceName}` : ''}
	width="sm:max-w-md"
>
	{#if copy}
		<p class="text-[13px] text-fg-muted">{copy.body}</p>
	{/if}
	{#snippet footer()}
		<Button variant="ghost" disabled={busy} onclick={() => (open = false)}>Cancel</Button>
		{#if copy}
			<Button
				variant={shown?.action === 'start' ? 'primary' : 'danger'}
				loading={busy}
				onclick={run}
			>
				{copy.label}
			</Button>
		{/if}
	{/snippet}
</Dialog>
