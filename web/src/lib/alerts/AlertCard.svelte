<!--
	An alert: what's wrong, since when, and on which device. Admins can
	acknowledge it, snooze it and write notes on it.
-->
<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import MoonStar from '@lucide/svelte/icons/moon-star';
	import { resolve } from '$app/paths';
	import { severityMeta } from '#lib/alerts.js';
	import type { Alert, Device } from '#lib/api/types.js';
	import { featuresOf } from '#lib/features.js';
	import { ago, dateTime } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import Badge from '#lib/ui/Badge.svelte';
	import AlertActions from './AlertActions.svelte';
	import { severityIcons } from './icons.js';

	interface Props {
		alert: Alert;
		/** The device it's on, if it's on one. */
		device?: Device;
		/** The hub's time, in Unix milliseconds, for "5m ago". */
		now: number;
	}

	let { alert, device, now }: Props = $props();

	const meta = $derived(severityMeta[alert.severity]);
	const resolved = $derived(alert.state === 'resolved');
	/** It's resolved, or someone is on it, so it doesn't ask for anyone. */
	const quiet = $derived(resolved || !!alert.ackedAt);
	const SeverityIcon = $derived(severityIcons[alert.severity]);

	const consoleName = 'Tailscale admin console';
	/** The detail, split where it names the admin console, which is linked. */
	const detail = $derived(alert.detail.split(consoleName));
</script>

<div class={['rounded-lg border p-3', quiet ? 'border-line bg-surface' : meta.box]}>
	<div class="flex items-start gap-2.5">
		<SeverityIcon
			class={['mt-0.5 size-4 shrink-0', quiet ? 'text-fg-faint' : meta.text]}
			strokeWidth={1.8}
		/>
		<div class="min-w-0 flex-1">
			<div class="flex items-start justify-between gap-2">
				<p class={['text-[13px] leading-5 font-medium', quiet ? 'text-fg-muted' : 'text-fg']}>
					<span class="sr-only">{meta.label}:</span>
					{alert.title}
				</p>
				<Badge tone={quiet ? 'gray' : meta.tone} class="mt-px">
					{resolved ? 'Resolved' : meta.label}
				</Badge>
			</div>
			{#if alert.detail}
				<p class="mt-0.5 text-[12.5px] leading-5 break-words text-fg-subtle">
					{#each detail as part, i (i)}{#if i > 0}<a
								href="https://login.tailscale.com/admin/machines"
								target="_blank"
								rel="noreferrer"
								class="text-fg-muted underline decoration-line-heavy underline-offset-4 hover:text-fg"
							>
								{consoleName}
							</a>{/if}{part}{/each}
				</p>
			{/if}
			<div
				class="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 font-mono text-[11px] text-fg-faint"
			>
				<span title={dateTime(alert.openedAt)}>Opened {ago(alert.openedAt, now)}</span>
				{#if alert.resolvedAt}
					<span title={dateTime(alert.resolvedAt)}>· Resolved {ago(alert.resolvedAt, now)}</span>
				{/if}
				{#if device}
					<span>·</span>
					<a
						href={resolve('/devices/[id]', { id: device.id })}
						class="text-fg-subtle hover:text-fg hover:underline pointer-coarse:-my-2 pointer-coarse:py-2"
					>
						{device.name}
					</a>
				{/if}
				{#if alert.checkId}
					<span>·</span>
					<a
						href="{resolve('/checks')}?check={encodeURIComponent(alert.checkId)}"
						class="text-fg-subtle hover:text-fg hover:underline"
					>
						Check
					</a>
				{/if}
				{#if alert.source === 'thread' && featuresOf(live.snapshot).threads}
					<span>·</span>
					<a href="{resolve('/')}threads" class="text-fg-subtle hover:text-fg hover:underline">
						Threads
					</a>
				{/if}
			</div>
			{#if alert.ackedAt && !resolved}
				<p class="mt-1.5 flex items-center gap-1 font-mono text-[11px] text-fg-subtle">
					<Check class="size-3" />
					Acknowledged{alert.ackedBy ? ` by ${alert.ackedBy}` : ''} · {ago(alert.ackedAt, now)}
				</p>
			{/if}
			{#if alert.state === 'snoozed' && alert.snoozedUntil}
				<p class="mt-1.5 flex items-center gap-1 font-mono text-[11px] text-fg-subtle">
					<MoonStar class="size-3" />
					Snoozed until {dateTime(alert.snoozedUntil)}{alert.snoozedBy
						? ` by ${alert.snoozedBy}`
						: ''}
				</p>
			{/if}
			<AlertActions {alert} class="mt-2.5" />
		</div>
	</div>
</div>
