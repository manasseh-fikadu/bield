<!--
	What's under the header when Bield's version changes: for admins, that a
	newer release is out and how to install it, how the last upgrade went and
	the way back from it, and for everyone, how far one under way is.
-->
<script lang="ts">
	import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
	import CircleCheck from '@lucide/svelte/icons/circle-check';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import X from '@lucide/svelte/icons/x';
	import { upgrade as askUpgrade } from '#lib/api/client.js';
	import type { Hub, HubUpgrade } from '#lib/api/types.js';
	import Button from '#lib/ui/Button.svelte';
	import CopyButton from '#lib/ui/CopyButton.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import GoBack from './GoBack.svelte';
	import UpgradeProgress from './UpgradeProgress.svelte';
	import {
		dockerUpgrade,
		hiddenRelease,
		hiddenUpgrade,
		hideRelease,
		hideUpgrade,
		isNewsSince,
		latestUpgrade,
		releasePage,
		shownUpdate,
		upgradeDocs,
		upgradeState
	} from './update.js';

	interface Props {
		hub: Pick<Hub, 'version' | 'update' | 'upgrade' | 'previous'>;
		admin: boolean;
		/** Whether Bield answers. */
		connected: boolean;
		/** Whether this tab still runs the app of the version before. */
		stale?: boolean;
	}

	let { hub, admin, connected, stale = false }: Props = $props();

	let hidden = $state(hiddenRelease());
	let hiddenOutcome = $state(hiddenUpgrade());
	let asked: HubUpgrade | undefined = $state.raw();
	let confirming = $state(false);
	let sending = $state(false);

	const current = $derived(hub.version);
	const upgrade = $derived(latestUpgrade(hub.upgrade, asked));
	const phase = $derived(upgrade && upgradeState(upgrade, current));
	const update = $derived(admin ? shownUpdate(hub.update, hidden) : undefined);
	const outcome = $derived(
		admin &&
			upgrade &&
			phase !== 'running' &&
			(stale || (upgrade.startedAt !== hiddenOutcome && !isNewsSince(update, upgrade)))
			? { ...upgrade, phase }
			: undefined
	);

	const link = 'text-fg underline decoration-line-heavy underline-offset-2 hover:decoration-fg';
	const bar =
		'flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b py-1.5 pr-2 pl-4 text-[12px] leading-4 sm:pl-6 lg:border-x lg:border-x-line';

	async function install() {
		sending = true;
		try {
			const { version, requestedAt } = await askUpgrade();
			const at = requestedAt ?? new Date().toISOString();
			asked = { from: current, to: version, step: 'requested', startedAt: at, updatedAt: at };
			confirming = false;
		} catch {
			// upgrade showed the error.
		} finally {
			sending = false;
		}
	}

	function hide(version: string) {
		hidden = version;
		hideRelease(version);
	}

	function hideOutcome(startedAt: string) {
		hiddenOutcome = startedAt;
		hideUpgrade(startedAt);
	}
</script>

{#if upgrade && phase === 'running'}
	<UpgradeProgress {upgrade} {connected} />
{:else if outcome}
	{@const good = outcome.phase === 'done'}
	<div
		role="status"
		class={[
			bar,
			good ? 'border-line bg-raised text-fg-muted' : 'border-amber/25 bg-amber/5 text-amber'
		]}
	>
		<span class={['flex min-w-0 items-center gap-2', !good && 'flex-1 basis-64']}>
			{#if good}
				<CircleCheck class="size-3.5 shrink-0 text-healthy" aria-hidden="true" />
			{:else}
				<TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
			{/if}
			<span class="min-w-0 break-words">
				{#if good && outcome.rollback}
					Bield is back on {outcome.to}.
				{:else if good}
					Bield was upgraded from {outcome.from} to {outcome.to}.
				{:else if outcome.phase === 'reverted'}
					Bield {outcome.to} didn't start, so {outcome.from} is back.
				{:else if outcome.rollback}
					Going back to {outcome.to} didn't work.
				{:else}
					The upgrade to {outcome.to} didn't work, and {outcome.from} still runs.
				{/if}
				{#if !good}
					{#if outcome.error}It said: {outcome.error}.{/if}
					The rest is in
					<code class="font-mono text-[11.5px]">
						journalctl -u {outcome.rollback ? 'bield-rollback' : 'bield-upgrade'}
					</code> on Bield's machine.
				{/if}
			</span>
		</span>
		{#if stale}
			<Button variant="primary" size="xs" onclick={() => location.reload()}>Reload the page</Button>
		{/if}
		{#if good && !outcome.rollback}
			<a href={releasePage(outcome.to)} class={link} target="_blank" rel="noreferrer">What's new</a>
			{#if hub.previous}
				<GoBack previous={hub.previous} {current} onasked={(u) => (asked = u)} />
			{/if}
		{:else if !good && !outcome.rollback && hub.update?.install === 'service'}
			<Button size="xs" loading={sending} onclick={install}>Try again</Button>
		{/if}
		{#if !stale}
			<IconButton
				label="Hide"
				size="sm"
				class="ml-auto"
				onclick={() => hideOutcome(outcome.startedAt)}
			>
				<X class="size-3.5" />
			</IconButton>
		{/if}
	</div>
{:else if update}
	{@const version = update.version}
	<div role="note" class={[bar, 'border-line bg-raised text-fg-muted']}>
		<span class="flex min-w-0 items-center gap-2">
			<CircleArrowUp class="size-3.5 shrink-0" aria-hidden="true" />
			<span>Bield {version} is out. You're on {current}.</span>
		</span>
		<a href={update.url} class={link} target="_blank" rel="noreferrer">What's new</a>
		{#if update.install === 'service'}
			<Button variant="primary" size="xs" onclick={() => (confirming = true)}>
				Install {version}
			</Button>
		{:else if update.install === 'docker'}
			<span
				class="flex max-w-full min-w-0 items-center gap-1 rounded-md border border-line bg-canvas py-0.5 pr-0.5 pl-2"
			>
				<code class="min-w-0 font-mono text-[11.5px] break-words text-fg">{dockerUpgrade}</code>
				<CopyButton value={dockerUpgrade} label="Copy command" />
			</span>
			<a href={upgradeDocs} class={link} target="_blank" rel="noreferrer">How to upgrade</a>
		{:else}
			<a href={upgradeDocs} class={link} target="_blank" rel="noreferrer">How to upgrade</a>
		{/if}
		<IconButton
			label="Hide until the next release"
			size="sm"
			class="ml-auto"
			onclick={() => hide(version)}
		>
			<X class="size-3.5" />
		</IconButton>
	</div>

	<Dialog bind:open={confirming} title="Install Bield {version}?">
		<div class="space-y-3 text-[13px] text-fg-muted">
			<p>
				Bield saves a backup, installs the release and restarts, usually within a minute. If the
				release changes the database, that can take a few minutes more with a lot of history. You
				see how far it is here.
			</p>
			<p>
				If {version} doesn't start, {current} comes back by itself. If you don't like it, you can go back
				from here or from Settings.
			</p>
		</div>
		{#snippet footer()}
			<Button variant="ghost" onclick={() => (confirming = false)}>Cancel</Button>
			<Button variant="primary" loading={sending} onclick={install}>Install</Button>
		{/snippet}
	</Dialog>
{/if}
