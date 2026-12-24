<!--
	What you can do on a device, one click away: its terminal, its files, VS
	Code, its desktop, its Docker and its agent. Without SSH access the tools
	that need it give way to a button that goes to the SSH card, which sets it
	up, and VS Code and the desktop link to their cards until they're set up.
	All but Docker are for admins, and so is the SSH state they depend on. A
	feature an admin hid loses its button, and stats hidden take the agent's
	install button with them.
-->
<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import { agentRuns } from '#lib/agent.js';
	import type { Device, DeviceDesktop, DeviceEditor } from '#lib/api/types.js';
	import { openEditor } from '#lib/editor/open.js';
	import { featuresOf } from '#lib/features.js';
	import { live } from '#lib/live.svelte.js';
	import { canOpen } from '#lib/terminal.js';
	import Button from '#lib/ui/Button.svelte';
	import { buttonClass } from '#lib/ui/button.js';
	import AddAgent from './AddAgent.svelte';
	import { desktopAction, editorAction } from './tools.js';

	interface Props {
		device: Device;
		/** What the VS Code card loaded, or null before it did. */
		editor?: DeviceEditor | null;
		/** What the desktop card loaded, or null before it did. */
		desktop?: DeviceDesktop | null;
	}

	let { device, editor = null, desktop = null }: Props = $props();

	const show = $derived(featuresOf(live.snapshot));
	const query = $derived(`?device=${encodeURIComponent(device.id)}`);
	const ssh = $derived(device.ssh);
	const open = $derived(canOpen(device));
	/** Whether any of the tools that need SSH access is shown. */
	const sshTools = $derived(show.terminal || show.files || show.vsCode || show.desktop);
	/** The machine could have SSH access, and needs it set up or fixed. */
	const needsSSH = $derived(
		sshTools && !!ssh && !open && (ssh.state === 'not-set-up' || ssh.state === 'host-key-changed')
	);
	// An agent to install, or to update. A machine Bield runs on has its own measuring.
	const agent = $derived.by(() => {
		const a = device.agent;
		if (!isAdmin(page.data.me) || device.measuredBy === 'hub' || !agentRuns(device.os)) {
			return null;
		}
		if (!a) {
			return show.stats ? 'Install agent' : null;
		}
		return a.outdated || !a.enrolledAt ? (a.enrolledAt ? 'Update agent' : 'Re-enroll agent') : null;
	});
	const code = $derived(show.vsCode ? editorAction(editor) : 'hidden');
	const screen = $derived(show.desktop ? desktopAction(desktop) : 'hidden');
	const docker = $derived(show.docker && device.docker);
	const any = $derived(
		(open && (show.terminal || show.files || code !== 'hidden' || screen !== 'hidden')) ||
			needsSSH ||
			docker ||
			agent !== null
	);
	let starting = $state(false);

	async function startEditor() {
		starting = true;
		try {
			await openEditor(device.id);
		} finally {
			starting = false;
		}
	}
</script>

{#if any}
	<div
		class="flex flex-wrap items-center gap-1.5"
		role="group"
		aria-label="Actions for {device.name}"
	>
		{#if open}
			{#if show.terminal}
				<a href="{resolve('/terminal')}{query}" class={buttonClass('secondary', 'sm')}>Terminal</a>
			{/if}
			{#if show.files}
				<a href="{resolve('/files')}{query}" class={buttonClass('secondary', 'sm')}>Files</a>
			{/if}
			{#if code === 'open'}
				<Button loading={starting} onclick={startEditor}>VS Code</Button>
			{:else if code !== 'hidden'}
				<a href="#editor" class={buttonClass('secondary', 'sm')}>
					{code === 'setup' ? 'Set up VS Code' : 'VS Code'}
				</a>
			{/if}
			{#if screen === 'open'}
				<a href="{resolve('/desktop')}{query}" class={buttonClass('secondary', 'sm')}>Desktop</a>
			{:else if screen !== 'hidden'}
				<a href="#desktop" class={buttonClass('secondary', 'sm')}>
					{screen === 'setup' ? 'Set up desktop' : 'Desktop'}
				</a>
			{/if}
		{:else if needsSSH}
			<a href="#ssh" class={buttonClass('secondary', 'sm')}>
				{ssh?.state === 'host-key-changed' ? 'Fix SSH' : 'Set up SSH'}
			</a>
		{/if}
		{#if docker}
			<a href="{resolve('/docker')}{query}" class={buttonClass('secondary', 'sm')}>Docker</a>
		{/if}
		{#if agent}
			<AddAgent {device} label={agent} />
		{/if}
	</div>
{/if}
