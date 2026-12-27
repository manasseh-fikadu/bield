<!--
	How far an upgrade of Bield is, or going back to the version before: a line,
	and the steps once the new version turns out to convert its database, which
	can take minutes. It stays while Bield restarts, and asks it how far that is.
-->
<script lang="ts">
	import Check from '@lucide/svelte/icons/check';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import { getStartup } from '#lib/api/client.js';
	import type { HubUpgrade, Startup } from '#lib/api/types.js';
	import { duration } from '#lib/format.js';
	import { isRestarting, startupText, upgradeLines } from './update.js';

	interface Props {
		upgrade: HubUpgrade;
		/** Whether Bield answers. While it restarts, it doesn't. */
		connected: boolean;
		/** What Bield last said about its database, if this isn't to ask itself. */
		startup?: Startup | null;
	}

	let { upgrade, connected, startup: given }: Props = $props();

	let polled = $state.raw<Startup | null>(null);
	let now = $state(Date.now());
	/** Whether Bield has been out of reach for longer than a dropped stream takes. */
	let away = $state(false);
	/** Whether Bield has been converting its database for longer than a small change takes. */
	let slow = $state(false);
	const startup = $derived(given ?? polled);
	const converting = $derived(!connected && startupText(startup) !== '');
	const detailed = $derived(slow || !!given);

	const text = $derived(connected ? '' : startupText(startup));
	const restarting = $derived(isRestarting(upgrade, connected, away || text !== ''));
	const lines = $derived(upgradeLines(upgrade, restarting));
	const seconds = $derived(Math.max(0, Math.floor((now - Date.parse(upgrade.startedAt)) / 1000)));

	$effect(() => {
		const timer = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(timer);
	});

	$effect(() => {
		if (connected) {
			return;
		}
		const timer = setTimeout(() => (away = true), 5000);
		return () => {
			clearTimeout(timer);
			away = false;
		};
	});

	$effect(() => {
		if (!converting) {
			return;
		}
		const timer = setTimeout(() => (slow = true), 3000);
		return () => clearTimeout(timer);
	});

	$effect(() => {
		if (connected || given !== undefined) {
			return;
		}
		let timer: ReturnType<typeof setTimeout>;
		let stopped = false;
		async function poll() {
			const next = await getStartup();
			if (stopped) {
				return;
			}
			polled = next;
			timer = setTimeout(poll, 1500);
		}
		void poll();
		return () => {
			stopped = true;
			clearTimeout(timer);
		};
	});
</script>

{#if detailed}
	<section
		aria-label="Upgrade"
		class="border-b border-line bg-raised px-4 py-3 text-[12px] leading-4 text-fg-muted sm:px-6 lg:border-x"
	>
		<div class="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
			<h2 class="text-[13px] leading-5 font-medium text-fg">
				{#if upgrade.rollback}
					Going back to Bield {upgrade.to}
				{:else}
					Upgrading Bield to {upgrade.to}
				{/if}
			</h2>
			<span class="tabular-nums">{duration(seconds)}</span>
		</div>
		<ol class="mt-2 flex flex-wrap gap-x-5 gap-y-1.5">
			{#each lines as line (line.label)}
				<li
					class={['flex items-center gap-1.5', line.state === 'now' && 'text-fg']}
					aria-current={line.state === 'now' ? 'step' : undefined}
				>
					{#if line.state === 'done'}
						<Check class="size-3.5 shrink-0 text-healthy" aria-hidden="true" />
					{:else if line.state === 'now'}
						<LoaderCircle class="size-3.5 shrink-0 animate-spin" aria-hidden="true" />
					{:else}
						<span
							class="mx-1 size-1.5 shrink-0 rounded-full border border-fg-faint"
							aria-hidden="true"
						></span>
					{/if}
					<span>
						{line.label}{#if line.state === 'done'}<span class="sr-only">, done</span>{/if}
					</span>
				</li>
			{/each}
		</ol>
		{#if text && startup}
			<div class="mt-2.5 max-w-md">
				<span class="block h-1 overflow-hidden rounded-full bg-line-strong" aria-hidden="true">
					<span
						class="block h-full rounded-full bg-fg-muted transition-[width] duration-500"
						style:width="{(100 * (startup.done + 0.5)) / startup.total}%"
					></span>
				</span>
			</div>
		{/if}
		<p class="mt-2" role="status">
			{#if text}
				{text}. This can take a few minutes with a lot of history.
			{:else if !restarting && upgrade.step === 'start'}
				Making sure that Bield keeps running.
			{:else if !restarting}
				You can keep using Bield until it restarts.
			{:else}
				Bield is restarting. This page reconnects by itself.
			{/if}
			{#if !upgrade.rollback && restarting}
				If {upgrade.to} doesn't start, {upgrade.from} comes back.
			{/if}
		</p>
	</section>
{:else}
	<div
		role="status"
		class="flex items-center gap-2 border-b border-line bg-raised px-4 py-2.5 text-[12px] leading-4 text-fg-muted sm:px-6 lg:border-x"
	>
		<LoaderCircle class="size-3.5 shrink-0 animate-spin" aria-hidden="true" />
		<span class="min-w-0">
			<span class="text-fg">
				{upgrade.rollback ? 'Going back to' : 'Installing'} Bield {upgrade.to}…
			</span>
			{#if restarting}This page reconnects by itself.{/if}
		</span>
	</div>
{/if}
