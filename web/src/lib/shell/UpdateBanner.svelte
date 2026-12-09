<!--
	What admins see under the header when a newer release of Bield is out: how
	to install it, or how the upgrade they asked for is going.
-->
<script lang="ts">
	import CircleArrowUp from '@lucide/svelte/icons/circle-arrow-up';
	import LoaderCircle from '@lucide/svelte/icons/loader-circle';
	import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
	import X from '@lucide/svelte/icons/x';
	import { upgrade } from '#lib/api/client.js';
	import type { HubUpdate } from '#lib/api/types.js';
	import Button from '#lib/ui/Button.svelte';
	import CopyButton from '#lib/ui/CopyButton.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import {
		dockerUpgrade,
		hiddenRelease,
		hideRelease,
		latestUpdate,
		updateState,
		upgradeDocs
	} from './update.js';

	interface Props {
		update: HubUpdate | undefined;
		/** The version Bield runs now. */
		current: string;
	}

	let { update, current }: Props = $props();

	let hidden = $state(hiddenRelease());
	let asked: HubUpdate | undefined = $state();
	let confirming = $state(false);
	let sending = $state(false);

	const shown = $derived(latestUpdate(update, asked));
	const phase = $derived(updateState(shown, hidden));

	const link = 'text-fg underline decoration-line-heavy underline-offset-2 hover:decoration-fg';

	async function install() {
		sending = true;
		try {
			asked = await upgrade();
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
</script>

{#if shown && phase === 'available'}
	{@const version = shown.version}
	<div
		role="note"
		class="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-line bg-raised py-1.5 pr-2 pl-4 text-[12px] leading-4 text-fg-muted sm:pl-6 lg:border-x"
	>
		<span class="flex min-w-0 items-center gap-2">
			<CircleArrowUp class="size-3.5 shrink-0" aria-hidden="true" />
			<span>Bield {version} is out. You're on {current}.</span>
		</span>
		<a href={shown.url} class={link} target="_blank" rel="noreferrer">What's new</a>
		{#if shown.install === 'service'}
			<Button variant="primary" size="xs" onclick={() => (confirming = true)}>
				Install {version}
			</Button>
		{:else if shown.install === 'docker'}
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
		<p class="text-[13px] text-fg-muted">
			Bield saves a backup, installs the release and restarts. This page reconnects by itself,
			usually within a minute.
		</p>
		{#snippet footer()}
			<Button variant="ghost" onclick={() => (confirming = false)}>Cancel</Button>
			<Button variant="primary" loading={sending} onclick={install}>Install</Button>
		{/snippet}
	</Dialog>
{:else if shown && phase === 'installing'}
	<p
		role="status"
		class="flex flex-wrap items-center gap-x-2 gap-y-0.5 border-b border-line bg-raised px-4 py-2 text-[12px] leading-4 text-fg-muted sm:px-6 lg:border-x"
	>
		<LoaderCircle class="size-3.5 shrink-0 animate-spin" aria-hidden="true" />
		<span>
			Installing {shown.version}. Bield restarts when it's done, and this page reconnects.
		</span>
	</p>
{:else if shown && phase === 'failed'}
	<div
		role="status"
		class="flex flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-amber/25 bg-amber/5 px-4 py-1.5 text-[12px] leading-4 text-amber sm:px-6 lg:border-x lg:border-x-line"
	>
		<span class="flex min-w-0 items-center gap-2">
			<TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
			<span>
				The upgrade to {shown.version} didn't finish.
				<code class="font-mono text-[11.5px]">journalctl -u bield-upgrade</code> on Bield's machine says
				why.
			</span>
		</span>
		<Button size="xs" loading={sending} onclick={install}>Try again</Button>
	</div>
{/if}
