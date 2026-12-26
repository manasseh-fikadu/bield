<!--
	A row of the activity log: what happened, to which device and who did it.
	If it follows on from events before it, such as an alert that resolved, a
	button shows those.
-->
<script lang="ts">
	import ChevronDown from '@lucide/svelte/icons/chevron-down';
	import { resolve } from '$app/paths';
	import { eventActor, eventKindLabels, eventLevelStatus } from '#lib/alerts.js';
	import type { Event } from '#lib/api/types.js';
	import type { EventRow } from '#lib/events.js';
	import { ago, dateTime, timeOfDay } from '#lib/format.js';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	interface Props {
		row: EventRow;
		/** The name of the device with an ID, if there's still one. */
		deviceName: (id: string | undefined) => string | undefined;
		now: number;
	}

	let { row, deviceName, now }: Props = $props();

	let open = $state(false);
	const e = $derived(row.event);
	const device = $derived(deviceName(e.deviceId));
</script>

{#snippet time(e: Event)}
	<span class="shrink-0 num text-[11px] text-fg-faint" title="{dateTime(e.at)}, {ago(e.at, now)}">
		{timeOfDay(e.at)}
	</span>
{/snippet}

<li class="px-4 py-2.5">
	<div class="flex items-start gap-3">
		<StatusDot status={eventLevelStatus[e.level]} class="mt-1.5" />
		<div class="min-w-0 flex-1">
			<p class="text-[13px] leading-5 break-words text-fg">{e.message}</p>
			<p class="font-mono text-[11px] text-fg-faint">
				{eventKindLabels[e.kind] ?? e.kind}
				{#if device && e.deviceId}
					·
					<a
						href={resolve('/devices/[id]', { id: e.deviceId })}
						class="text-fg-subtle hover:text-fg hover:underline"
					>
						{device}
					</a>
				{/if}
				{#if e.actor}
					· {eventActor(e)}
				{/if}
				{#if row.earlier.length}
					·
					<button
						type="button"
						class="inline-flex items-center gap-0.5 text-fg-subtle hover:text-fg pointer-coarse:py-1"
						aria-expanded={open}
						onclick={() => (open = !open)}
					>
						{row.earlier.length} before it
						<ChevronDown class={['size-3 transition-transform', open && 'rotate-180']} />
					</button>
				{/if}
			</p>
		</div>
		{@render time(e)}
	</div>
	{#if open}
		<ul class="mt-2 ml-0.75 space-y-1.5 border-l border-line-strong pl-4.5">
			{#each row.earlier as p (p.id)}
				<li class="flex items-start gap-2.5">
					<StatusDot status={eventLevelStatus[p.level]} class="mt-1.5" small />
					<span class="min-w-0 flex-1 text-[12.5px] leading-5 break-words text-fg-muted">
						{p.message}
					</span>
					{@render time(p)}
				</li>
			{/each}
		</ul>
	{/if}
</li>
