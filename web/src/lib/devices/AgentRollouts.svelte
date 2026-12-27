<!--
	Updates the agents of many machines, or takes them back a version. Bield
	does it over SSH by itself, so this only asks which machines, and then shows
	how far it is, on the first load too.
-->
<script lang="ts">
	import X from '@lucide/svelte/icons/x';
	import { getAgentRollout, startAgentRollout, stopAgentRollout } from '#lib/api/client.js';
	import type { AgentRollout, AgentRolloutAction, Device } from '#lib/api/types.js';
	import { plural } from '#lib/format.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import {
		machineState,
		rolloutNote,
		rolloutPicks,
		rolloutTitle,
		waits,
		type Pick
	} from './rollout.js';

	interface Props {
		devices: Device[];
		/** A rollout to show, if this isn't to ask Bield for it. */
		rollout?: AgentRollout;
	}

	let { devices, rollout: given }: Props = $props();

	let asked = $state.raw<AgentRollout>();
	const rollout = $derived(given ?? asked);

	let open = $state(false);
	let sending = $state(false);
	let action = $state<AgentRolloutAction>('update');
	/** As they were when the dialog opened, since an updated agent isn't old anymore. */
	let picks = $state.raw<Pick[]>([]);
	let byHand = $state.raw<string[]>([]);
	/** The machines an admin unticked. */
	let left = $state<string[]>([]);
	const picked = $derived(picks.filter((p) => !left.includes(p.id)));
	const undoable = $derived(
		rollout?.action === 'update' && !rollout.running
			? rollout.machines
					.filter(
						(m) => m.state === 'done' && devices.some((d) => d.id === m.id && d.agent?.previous)
					)
					.map((m) => m.id)
			: []
	);

	/** Whether Bield is at it, so another one can't start. */
	export const busy = () => !!rollout?.running;

	/** Asks which machines, of those in ids if it's given. */
	export function ask(what: AgentRolloutAction, ids?: string[]) {
		const all = rolloutPicks(devices, what);
		action = what;
		picks = ids ? all.picks.filter((p) => ids.includes(p.id)) : all.picks;
		byHand = ids ? [] : all.byHand;
		left = [];
		open = true;
	}

	async function start() {
		sending = true;
		try {
			asked = await startAgentRollout({ action, devices: picked.map((p) => p.id) });
			open = false;
		} catch {
			// startAgentRollout showed the error as a toast.
		} finally {
			sending = false;
		}
	}

	async function stop() {
		if (given) {
			return;
		}
		try {
			await stopAgentRollout();
			asked = await getAgentRollout();
		} catch {
			// stopAgentRollout showed the error as a toast.
		}
	}

	const every = $derived(!rollout ? 0 : rollout.running ? 1500 : waits(rollout) ? 15_000 : 0);

	$effect(() => {
		if (given) {
			return;
		}
		let stopped = false;
		const load = () =>
			getAgentRollout().then(
				(r) => {
					if (!stopped) {
						asked = r;
					}
				},
				() => {
					// Bield may be restarting. The next round asks again.
				}
			);
		if (!every) {
			void load();
			return () => (stopped = true);
		}
		const timer = setInterval(load, every);
		return () => {
			stopped = true;
			clearInterval(timer);
		};
	});
</script>

{#if rollout}
	{@const note = rolloutNote(rollout)}
	<section
		aria-label={rollout.action === 'update' ? 'Agent update' : 'Agents going back'}
		class="border-b border-line bg-raised px-4 py-3"
	>
		<div class="flex items-center gap-3">
			<div class="min-w-0 flex-1" role="status">
				<h3 class="text-[13px] leading-5 font-medium text-fg">{rolloutTitle(rollout)}</h3>
				{#if note}
					<p class={['text-[12px] leading-4', rollout.halted ? 'text-amber-fg' : 'text-fg-muted']}>
						{note}
					</p>
				{/if}
			</div>
			{#if rollout.running && rollout.machines.some((m) => m.state === 'waiting')}
				<Button size="xs" onclick={stop}>Stop after this</Button>
			{:else if waits(rollout)}
				<Button size="xs" onclick={stop}>Stop waiting</Button>
			{:else if !rollout.running}
				{#if undoable.length}
					<Button size="xs" onclick={() => ask('rollback', undoable)}>Roll back</Button>
				{/if}
				<IconButton label="Hide" size="sm" onclick={stop}><X class="size-3.5" /></IconButton>
			{/if}
		</div>
		<ul class="mt-2 max-h-72 divide-y divide-line overflow-y-auto border-t border-line">
			{#each rollout.machines as m (m.id)}
				{@const state = machineState(m, rollout.action)}
				<li class="py-1.5 text-[12px]">
					<span class="flex items-center justify-between gap-3">
						<span class="truncate text-fg">{m.name}</span>
						<span class="flex shrink-0 items-center gap-1.5 text-fg-muted">
							<StatusDot status={state.status} />
							{state.label}
						</span>
					</span>
					{#if m.error}
						<p class="mt-1 max-h-32 overflow-y-auto break-words whitespace-pre-wrap text-fg-muted">
							{m.error}
						</p>
					{/if}
				</li>
			{/each}
		</ul>
	</section>
{/if}

<Dialog
	bind:open
	title={action === 'update' ? 'Update agents' : 'Roll back agents'}
	description={action === 'update'
		? 'Bield installs the new version over SSH. One machine goes first, and the others follow once its agent reports.'
		: 'Bield puts back the version from before the last update over SSH. You keep everything the agents reported.'}
>
	<ul class="divide-y divide-line rounded-lg border border-line text-[13px]">
		{#if picks.length > 2}
			<li>
				<label class="flex cursor-pointer items-center gap-3 px-3 py-2 text-fg-muted">
					<input
						type="checkbox"
						class="size-4 shrink-0 cursor-pointer accent-blue"
						checked={picked.length === picks.length}
						indeterminate={picked.length > 0 && picked.length < picks.length}
						onchange={() => (left = picked.length === picks.length ? picks.map((p) => p.id) : [])}
					/>
					All machines
				</label>
			</li>
		{/if}
		{#each picks as p (p.id)}
			<li>
				<label class="flex cursor-pointer items-center gap-3 px-3 py-2">
					<input
						type="checkbox"
						class="size-4 shrink-0 cursor-pointer accent-blue"
						checked={!left.includes(p.id)}
						onchange={() =>
							(left = left.includes(p.id) ? left.filter((id) => id !== p.id) : [...left, p.id])}
					/>
					<span class="min-w-0 flex-1 truncate text-fg">{p.name}</span>
					<span class="shrink-0 text-right text-[12px] text-fg-muted">
						{p.versions}
						{#if p.offline}<span class="text-fg-subtle">· offline, when it's back</span>{/if}
					</span>
				</label>
			</li>
		{/each}
	</ul>
	{#if byHand.length}
		<p class="mt-3 text-[13px] text-fg-muted">
			Bield can't log in to {byHand.join(', ')} now.
			{#if action === 'update'}
				Use Update in {byHand.length === 1 ? 'its row' : 'their rows'} for a command to run there.
			{:else}
				The docs have
				<a
					href="https://manasseh-fikadu.github.io/bield/docs/agent/#updating-many-agents"
					class="text-fg underline decoration-line-heavy underline-offset-2 hover:decoration-fg"
					target="_blank"
					rel="noreferrer"
				>
					the command to run there
				</a>.
			{/if}
		</p>
	{/if}
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (open = false)}>Cancel</Button>
		<Button variant="primary" loading={sending} disabled={!picked.length} onclick={start}>
			{action === 'update' ? 'Update' : 'Roll back'}
			{plural(picked.length, 'agent')}
		</Button>
	{/snippet}
</Dialog>
