<!--
	A button that updates every old agent on the machines Bield can log in to,
	one after another over SSH, after the admin confirms. The dialog says how
	each one went. It names the machines it can't log in to, which need the
	command.
-->
<script lang="ts">
	import { installAgentOverSSH } from '#lib/api/client.js';
	import type { Device } from '#lib/api/types.js';
	import { plural } from '#lib/format.js';
	import type { Status } from '#lib/status.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	interface Props {
		/** The devices whose agent is old. */
		devices: Device[];
	}

	let { devices }: Props = $props();

	type Step = 'waiting' | 'updating' | 'updated' | 'failed';
	interface Target {
		id: string;
		name: string;
		step: Step;
		/** What the install printed, if it failed. */
		output?: string;
	}

	const reachable = $derived(devices.filter((d) => d.online && d.ssh?.state === 'ok'));

	let open = $state(false);
	let busy = $state(false);
	/** As it was when the dialog opened: an updated agent leaves `devices`. */
	let targets = $state<Target[]>([]);
	let byHand = $state<string[]>([]);
	const left = $derived(targets.filter((t) => t.step === 'waiting' || t.step === 'failed'));

	const steps: Record<Step, { label: string; status: Status }> = {
		waiting: { label: 'Waiting', status: 'unknown' },
		updating: { label: 'Updating…', status: 'attention' },
		updated: { label: 'Updated', status: 'online' },
		failed: { label: 'Failed', status: 'offline' }
	};

	function ask() {
		if (busy) {
			open = true;
			return;
		}
		targets = reachable.map((d) => ({ id: d.id, name: d.name, step: 'waiting' }));
		byHand = devices.filter((d) => !reachable.includes(d)).map((d) => d.name);
		open = true;
	}

	/** Closing the dialog stops it once the machine it's on is done. */
	async function run() {
		busy = true;
		for (const t of left) {
			if (!open) {
				break;
			}
			t.step = 'updating';
			t.output = undefined;
			try {
				const ran = await installAgentOverSSH(t.id);
				t.step = ran.ok ? 'updated' : 'failed';
				t.output = ran.ok ? undefined : ran.output;
			} catch {
				// The client showed the error as a toast.
				t.step = 'failed';
			}
		}
		busy = false;
	}
</script>

{#if reachable.length > 1 || open}
	<Button size="xs" onclick={ask}>Update all {reachable.length}</Button>
{/if}

<Dialog
	bind:open
	title="Update {plural(targets.length, 'agent')}?"
	description="Bield logs in to each machine over SSH and runs the install there again, one after another."
>
	<ul class="divide-y divide-line rounded-lg border border-line">
		{#each targets as t (t.id)}
			<li class="px-3 py-2 text-[13px]">
				<span class="flex items-center justify-between gap-3">
					<span class="truncate text-fg">{t.name}</span>
					<span class="flex shrink-0 items-center gap-1.5 text-[12px] text-fg-muted" role="status">
						<StatusDot status={steps[t.step].status} />
						{steps[t.step].label}
					</span>
				</span>
				{#if t.output}
					<pre
						class="mt-2 max-h-32 overflow-auto rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[11.5px] whitespace-pre-wrap text-fg-muted">{t.output}</pre>
				{/if}
			</li>
		{/each}
	</ul>
	{#if byHand.length}
		<p class="mt-3 text-[13px] text-fg-muted">
			Bield can't log in to {byHand.join(', ')} now. Use Update in
			{byHand.length === 1 ? 'its row' : 'their rows'} for a command to run there.
		</p>
	{/if}
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (open = false)}>
			{busy ? 'Stop after this one' : left.length ? 'Cancel' : 'Done'}
		</Button>
		{#if left.length}
			<Button variant="primary" loading={busy} onclick={run}>
				{targets.some((t) => t.step === 'failed') ? 'Try again' : 'Update'}
			</Button>
		{/if}
	{/snippet}
</Dialog>
