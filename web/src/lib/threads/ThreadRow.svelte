<!--
	One live thread of a coding tool, as a row in its machine's card: its
	title, tool and state, with "waiting on you" standing out, and when it
	started and last did anything. The project and the tmux pane are only
	there for admins, since the hub sends them to no one else, and so is Open,
	which opens the browser terminal at the thread's pane, and is off for a
	thread that isn't in tmux. A stale thread,
	whose machine stopped reporting, is greyed and says when it was last seen.
	Admins get Stop on a thread whose process the hub can signal.
-->
<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import type { Thread, ThreadDevice } from '#lib/api/types.js';
	import { toolName } from '#lib/coding/coding.js';
	import ToolMark from '#lib/coding/ToolMark.svelte';
	import { featuresOf } from '#lib/features.js';
	import { ago } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import Badge from '#lib/ui/Badge.svelte';
	import Tooltip from '#lib/ui/Tooltip.svelte';
	import { buttonClass } from '#lib/ui/button.js';
	import type { Tone } from '#lib/status.js';
	import StopThread from './StopThread.svelte';
	import {
		canStopThread,
		quietMinutes,
		stateLabels,
		tmuxPane,
		type ThreadState
	} from './threads.js';

	interface Props {
		thread: Thread;
		/** When its machine last reported, for a stale thread. */
		seenAt?: string;
		now?: number;
		/** Its machine, for Stop. */
		machine?: ThreadDevice;
	}

	let { thread: t, seenAt, now = Date.now(), machine }: Props = $props();

	const tones: Record<ThreadState, Tone> = { waiting: 'amber', working: 'blue', idle: 'gray' };
	const tone = $derived(tones[t.state as ThreadState] ?? 'gray');
	const label = $derived(stateLabels[t.state as ThreadState] ?? t.state);
	const quiet = $derived(quietMinutes(t, now));
	// With Terminal hidden, there's no pane to open.
	const canOpen = $derived(isAdmin(page.data.me) && featuresOf(live.snapshot).terminal);
	const at = $derived(canOpen ? tmuxPane(t) : null);
	const openHref = $derived(
		at && `${resolve('/terminal')}?${new URLSearchParams({ device: t.deviceId, ...at })}`
	);
</script>

<li
	class={['flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5', t.stale && 'opacity-55']}
	data-state={t.state}
	data-stale={t.stale || undefined}
>
	<span class="flex min-w-0 flex-1 basis-56 flex-col">
		<span class="flex min-w-0 items-center gap-2">
			<ToolMark tool={t.tool} />
			<span class="truncate text-[13px] text-fg">{t.title}</span>
		</span>
		<span
			class="flex min-w-0 flex-wrap items-center gap-x-2 pl-4 text-[12px] leading-5 text-fg-faint"
		>
			<span>{toolName(t.tool)}</span>
			{#if t.project}
				<span class="truncate font-mono text-fg-muted">{t.project}</span>
			{/if}
			{#if t.tmux}
				<Badge mono>tmux {t.tmux}</Badge>
			{/if}
			{#if t.startedAt}
				<span>started {ago(t.startedAt, now)}</span>
			{/if}
		</span>
	</span>
	<span
		class="flex items-center gap-2 pl-4 max-sm:w-full max-sm:flex-wrap sm:shrink-0 sm:gap-3 sm:pl-0"
	>
		{#if quiet}
			<span class="text-[12px] text-fg-subtle">quiet {quiet} min</span>
		{/if}
		{#if openHref}
			<a href={openHref} class={buttonClass('secondary', 'xs')}>Open</a>
		{:else if canOpen}
			<Tooltip content="It isn't running in tmux, so there's no terminal to open.">
				{#snippet trigger({ props })}
					<button
						{...props}
						type="button"
						aria-disabled="true"
						class={[buttonClass('secondary', 'xs'), 'cursor-default opacity-50']}
					>
						Open
					</button>
				{/snippet}
			</Tooltip>
		{/if}
		{#if machine && isAdmin(page.data.me) && canStopThread(t, machine)}
			<StopThread thread={t} machine={machine.name} />
		{/if}
		<span class="flex justify-end sm:w-25">
			<Badge {tone} class={t.state === 'waiting' ? 'font-semibold' : undefined}>{label}</Badge>
		</span>
		<span class="ml-auto text-right text-[12px] whitespace-nowrap text-fg-faint sm:w-28">
			{#if t.stale}
				last seen {ago(seenAt ?? t.lastActivityAt, now)}
			{:else}
				active {ago(t.lastActivityAt, now)}
			{/if}
		</span>
	</span>
</li>
