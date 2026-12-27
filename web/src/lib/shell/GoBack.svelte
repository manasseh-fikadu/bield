<!-- The button that puts back the version of Bield from before the last upgrade, after a dialog that says what's lost. -->
<script lang="ts">
	import { rollback } from '#lib/api/client.js';
	import type { HubPrevious, HubUpgrade } from '#lib/api/types.js';
	import { dateTime } from '#lib/format.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';

	interface Props {
		previous: HubPrevious;
		/** The version Bield runs now. */
		current: string;
		onasked?: (upgrade: HubUpgrade) => void;
	}

	let { previous, current, onasked }: Props = $props();

	let confirming = $state(false);
	let sending = $state(false);

	async function goBack() {
		sending = true;
		try {
			const upgrade = await rollback();
			confirming = false;
			onasked?.(upgrade);
		} catch {
			// rollback showed the error.
		} finally {
			sending = false;
		}
	}
</script>

<Button size="xs" onclick={() => (confirming = true)}>Go back to {previous.version}</Button>

<Dialog bind:open={confirming} title="Go back to Bield {previous.version}?">
	<div class="space-y-3 text-[13px] text-fg-muted">
		{#if previous.losesData}
			<p>
				{current} changed the database in a way that {previous.version} can't read. So the database from
				before the upgrade, on {dateTime(previous.upgradedAt)}, comes back too.
			</p>
			<p class="text-amber-fg">
				You lose what came after it: history, alerts, and changes to settings, checks, access and
				tokens. Machines you added since have to be added again.
			</p>
			<p>
				Bield doesn't delete the newer database. It stays on Bield's machine, in
				<code class="font-mono text-[12px] text-fg">/var/lib/bield/backups</code>.
			</p>
		{:else}
			<p>
				{previous.version} can read the database as it is, so you keep your history and settings.
			</p>
		{/if}
		<p>Bield restarts, and this page reconnects by itself.</p>
	</div>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (confirming = false)}>Cancel</Button>
		<Button variant={previous.losesData ? 'danger' : 'primary'} loading={sending} onclick={goBack}>
			Go back
		</Button>
	{/snippet}
</Dialog>
