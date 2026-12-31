<!--
	Bield Cloud, an optional add-on that tells people when Bield itself goes down.
	Admins link this Bield to it with a one-time code, and unlink it.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { getCloudLink, linkCloud, unlinkCloud } from '#lib/api/client.js';
	import type { CloudLink } from '#lib/api/types.js';
	import { ago, dateTime } from '#lib/format.js';
	import { toast } from '#lib/toast.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import ErrorState from '#lib/ui/ErrorState.svelte';
	import Field from '#lib/ui/Field.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';

	const docs = 'https://manasseh-fikadu.github.io/bield/docs/cloud/';

	let link = $state.raw<CloudLink | null>(null);
	let failure = $state('');
	let code = $state('');
	let working = $state(false);
	let unlinkOpen = $state(false);

	async function load() {
		try {
			link = await getCloudLink();
			failure = '';
		} catch (err) {
			failure = err instanceof Error ? err.message : String(err);
		}
	}

	onMount(() => {
		void load();
		const timer = setInterval(() => {
			if (link?.linked) void load();
		}, 30_000);
		return () => clearInterval(timer);
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		working = true;
		try {
			link = await linkCloud(code.trim());
			code = '';
			// The first heartbeat goes out right after.
			setTimeout(() => void load(), 2000);
		} catch {
			// linkCloud showed the error.
		} finally {
			working = false;
		}
	}

	async function unlink() {
		working = true;
		try {
			const { warning } = await unlinkCloud();
			if (warning) toast(warning, 'error');
			unlinkOpen = false;
		} catch {
			// unlinkCloud showed the error.
		} finally {
			working = false;
		}
		await load();
	}
</script>

{#snippet site(text: string)}
	<a
		href={link?.url}
		class="text-fg underline hover:text-fg-muted"
		target="_blank"
		rel="noreferrer"
	>
		{text}
	</a>
{/snippet}

<Card
	title="Bield Cloud"
	description="An optional add-on that tells you when Bield itself goes down. Everything else in Bield works without it."
>
	{#if link === null && failure}
		<ErrorState title="Couldn't load the link" message={failure} onretry={() => void load()} />
	{:else if link === null}
		<div class="p-4" aria-busy="true"><Skeleton class="h-14" /></div>
	{:else if link.linked}
		<div class="flex flex-wrap items-center justify-between gap-3 p-4">
			<div class="min-w-0 space-y-0.5 text-[12.5px] text-fg-subtle">
				<p class="text-[13px] text-fg">
					Linked to {link.organization} as {link.name}
				</p>
				<p>
					By {link.linkedBy} on
					{dateTime(link.linkedAt)}. Rename it or set who gets told in {@render site(
						'Bield Cloud'
					)}.
				</p>
				<p role="status">
					{#if link.error}
						<span class="text-red-fg">
							The last heartbeat didn't get there: {link.error}. Bield keeps trying.
						</span>
					{:else if link.sentAt}
						Last heartbeat <span title={dateTime(link.sentAt)}>{ago(link.sentAt)}</span>
					{:else}
						Sending the first heartbeat
					{/if}
				</p>
				{#if failure}
					<p role="status" class="text-amber-fg">
						Couldn't refresh this, so it may be out of date: {failure}
					</p>
				{/if}
			</div>
			<Button onclick={() => (unlinkOpen = true)}>Unlink</Button>
		</div>
	{:else}
		<form class="max-w-xl space-y-4 p-4" onsubmit={submit}>
			{#if link.endedAt}
				<p class="text-[13px] text-amber-fg">
					Someone unlinked this Bield in Bield Cloud, which Bield learned {ago(link.endedAt)}.
				</p>
			{/if}
			<p class="text-[13px] text-fg-muted">
				Once linked, Bield sends its version and the time every 2 minutes, and nothing about your
				tailnet. Until then, it sends nothing.
				<a
					href={docs}
					class="text-fg underline hover:text-fg-muted"
					target="_blank"
					rel="noreferrer"
				>
					What it does
				</a>
			</p>
			<Field label="Code">
				<Input
					bind:value={code}
					placeholder="ABCDE-FGHJK"
					class="font-mono"
					maxlength={200}
					autocomplete="off"
					autocapitalize="characters"
					spellcheck={false}
				/>
			</Field>
			<div class="flex flex-wrap items-center gap-3">
				<Button type="submit" loading={working} disabled={code.trim() === ''}>Link</Button>
				<span class="text-[12.5px] text-fg-subtle">
					Make a code in {@render site('Bield Cloud')}. It works once, for 10 minutes.
				</span>
			</div>
		</form>
	{/if}
</Card>

<Dialog bind:open={unlinkOpen} title="Unlink from Bield Cloud?">
	<p class="text-[13px] text-fg-muted">
		Bield stops the heartbeats and deletes its token, and nobody is told when this Bield goes down.
		Linking again takes a new code.
	</p>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (unlinkOpen = false)}>Cancel</Button>
		<Button variant="danger" loading={working} onclick={() => void unlink()}>Unlink</Button>
	{/snippet}
</Dialog>
