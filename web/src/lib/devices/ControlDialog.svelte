<!--
	Asks an admin to confirm stopping or restarting a container, service or
	process from a device's usage, and does it. Set `pending` to open it.
	Bield itself, tailscaled and sshd take a second yes, since stopping them
	can cut Bield off from the machine. If it fails, a toast says why and the
	dialog stays open.
-->
<script lang="ts">
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import { toast } from '#lib/toast.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import { controlCopy, type PendingControl } from './control.js';
	import { runControl } from './controlApi.js';
	import { termSent } from './signalled.svelte.js';

	interface Props {
		deviceId: string;
		deviceName: string;
		/** What to confirm, or null. It is set back to null when the dialog closes. */
		pending: PendingControl | null;
		/** Called after it worked, to load what changed. */
		ondone?: () => void;
	}

	let { deviceId, deviceName, pending = $bindable(), ondone }: Props = $props();

	let busy = $state(false);
	let open = $state(false);
	let confirmed = $state(false);
	// The dialog keeps what it asked while it fades out.
	let shown = $state<PendingControl | null>(null);

	$effect(() => {
		if (pending) {
			shown = pending;
			confirmed = false;
			open = true;
		}
	});

	$effect(() => {
		if (!open) {
			pending = null;
		}
	});

	const copy = $derived(shown ? controlCopy(shown) : null);
	const guarded = $derived(!!shown?.target.protected);

	async function run() {
		// A slow stop can outlast the dialog, which may be open for another
		// target by the time it's done, so this answer is about this one.
		const target = shown;
		if (!target) {
			return;
		}
		busy = true;
		try {
			toast(await runControl(deviceId, target, confirmed));
			if (target.target.kind === 'process' && target.action === 'stop') {
				termSent.add(`${deviceId}:${target.target.pid}`);
			}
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
	title={shown && copy ? `${copy.label} ${shown.target.name}?` : ''}
	description="On {deviceName}"
	width="sm:max-w-md"
>
	{#if copy}
		<p class="text-[13px] text-fg-muted">{copy.body}</p>
		{#if guarded}
			<div class="mt-3 rounded-lg border border-amber/40 bg-amber/10 p-3">
				<p class="flex gap-2 text-[13px] text-fg">
					<TriangleAlert class="mt-0.5 size-4 shrink-0 text-amber-fg" />
					<span>
						This runs Bield, Tailscale, NetBird or SSH. Stopping it can cut Bield off from {deviceName},
						and you may need another way in to start it again.
					</span>
				</p>
				<label class="mt-3 flex items-center gap-2.5 text-[13px] text-fg-muted">
					<Switch bind:checked={confirmed} />
					I understand, {copy.label.toLowerCase()} it anyway
				</label>
			</div>
		{/if}
	{/if}
	{#snippet footer()}
		<Button variant="ghost" disabled={busy} onclick={() => (open = false)}>Cancel</Button>
		{#if copy}
			<Button
				variant={shown?.action === 'restart' ? 'primary' : 'danger'}
				loading={busy}
				disabled={guarded && !confirmed}
				onclick={run}
			>
				{copy.label}
			</Button>
		{/if}
	{/snippet}
</Dialog>
