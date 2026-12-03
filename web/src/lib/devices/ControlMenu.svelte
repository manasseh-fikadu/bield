<!--
	The menu on a usage row, for admins: what they can do to its container,
	service or process. Services and processes go over SSH, so without it the
	items show disabled, with a link to set it up.
-->
<script lang="ts">
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import OctagonX from '@lucide/svelte/icons/octagon-x';
	import RotateCw from '@lucide/svelte/icons/rotate-cw';
	import Square from '@lucide/svelte/icons/square';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import type { Icon } from '#lib/icon.js';
	import IconButton from '#lib/ui/IconButton.svelte';
	import Menu from '#lib/ui/Menu.svelte';
	import MenuItem from '#lib/ui/MenuItem.svelte';
	import MenuLabel from '#lib/ui/MenuLabel.svelte';
	import MenuSeparator from '#lib/ui/MenuSeparator.svelte';
	import {
		actionsFor,
		controlCopy,
		needsSSH,
		type ControlAction,
		type ControlTarget,
		type PendingControl
	} from './control.js';
	import { termSent } from './signalled.svelte.js';

	interface Props {
		deviceId: string;
		target: ControlTarget;
		/** Whether Bield can log in to the device over SSH. */
		ssh: boolean;
		onpick: (pending: PendingControl) => void;
		/** Called as the link to SSH setup is followed, such as to close a dialog. */
		onsetup?: () => void;
	}

	let { deviceId, target, ssh, onpick, onsetup }: Props = $props();

	const icons: Record<ControlAction, Icon> = {
		stop: Square,
		restart: RotateCw,
		'force-stop': OctagonX
	};

	const sent = $derived(target.kind === 'process' && termSent.has(`${deviceId}:${target.pid}`));
	const blocked = $derived(needsSSH(target) && !ssh);
</script>

<AdminOnly>
	<Menu>
		{#snippet trigger({ props })}
			<IconButton {...props} size="sm" label="Actions for {target.name}">
				<Ellipsis class="size-4" />
			</IconButton>
		{/snippet}
		{#each actionsFor(target, sent) as action (action)}
			<MenuItem
				icon={icons[action]}
				danger={action !== 'restart'}
				disabled={blocked}
				onSelect={() => onpick({ target, action })}
			>
				{controlCopy({ target, action }).label}…
			</MenuItem>
		{/each}
		{#if blocked}
			<MenuSeparator />
			<MenuLabel>Bield stops services and processes over SSH.</MenuLabel>
			<MenuItem icon={KeyRound} href="#ssh" onSelect={onsetup}>Set up SSH access</MenuItem>
		{/if}
	</Menu>
</AdminOnly>
