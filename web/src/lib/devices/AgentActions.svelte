<!--
	What an admin can do about a device's agent on the Agents page: update it
	when it's old, and in a menu, enroll it again, take it back a version,
	uninstall it or revoke it.
-->
<script lang="ts">
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import Undo2 from '@lucide/svelte/icons/undo-2';
	import type { Device } from '#lib/api/types.js';
	import IconButton from '#lib/ui/IconButton.svelte';
	import Menu from '#lib/ui/Menu.svelte';
	import MenuItem from '#lib/ui/MenuItem.svelte';
	import MenuSeparator from '#lib/ui/MenuSeparator.svelte';
	import AddAgent from './AddAgent.svelte';
	import { rolloutPicks } from './rollout.js';
	import UninstallAgent from './UninstallAgent.svelte';

	interface Props {
		/** A device with an agent. */
		device: Device;
		/** Asks before it revokes the agent. */
		onrevoke: () => void;
		/** Asks before it puts the version before back. */
		onrollback: () => void;
	}

	let { device, onrevoke, onrollback }: Props = $props();

	let enroll = $state<AddAgent>();
	let uninstall = $state<UninstallAgent>();
	const undoable = $derived(rolloutPicks([device], 'rollback').picks.length > 0);
	const outdated = $derived(!!device.agent?.outdated);
</script>

<AddAgent bind:this={enroll} {device} label="Update" size="xs" button={outdated} />
<Menu>
	{#snippet trigger({ props })}
		<IconButton {...props} label="More for {device.name}'s agent">
			<Ellipsis class="size-4" />
		</IconButton>
	{/snippet}
	{#if !outdated}
		<MenuItem icon={RefreshCw} onSelect={() => enroll?.start()}>Re-enroll</MenuItem>
	{/if}
	{#if undoable}
		<MenuItem icon={Undo2} onSelect={onrollback}>Roll back to v{device.agent?.previous}</MenuItem>
	{/if}
	{#if !outdated || undoable}
		<MenuSeparator />
	{/if}
	{#if device.ssh?.state === 'ok'}
		<MenuItem icon={Trash2} danger onSelect={() => uninstall?.ask()}>Uninstall</MenuItem>
	{/if}
	<MenuItem icon={KeyRound} danger onSelect={onrevoke}>Revoke</MenuItem>
</Menu>
{#if device.ssh?.state === 'ok'}
	<UninstallAgent bind:this={uninstall} {device} />
{/if}
