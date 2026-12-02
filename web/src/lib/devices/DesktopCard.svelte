<!--
	A device's desktop in the browser: whether admins may open it, whether it
	can open, what installs x11vnc on Linux, and who has it open. The desktop opens on
	a page of its own. Only admins see it.
-->
<script lang="ts">
	import CircleAlert from '@lucide/svelte/icons/circle-alert';
	import Monitor from '@lucide/svelte/icons/monitor';
	import { resolve } from '$app/paths';
	import { getDesktop, installDesktop, setDesktop } from '#lib/api/client.js';
	import type { Device, DesktopInstall, DeviceDesktop } from '#lib/api/types.js';
	import { ago } from '#lib/format.js';
	import { buttonClass } from '#lib/ui/button.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import CodeLine from '#lib/ui/CodeLine.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import Switch from '#lib/ui/Switch.svelte';

	interface Props {
		/** A device Bield has SSH access to set up for. */
		device: Device;
		/** The hub's clock. */
		now: number;
	}

	let { device, now }: Props = $props();

	// A prop's device is a new object with each snapshot, so effects read its
	// ID, which isn't. Each answer is an SSH round trip to the device.
	const deviceId = $derived(device.id);

	let desktop = $state.raw<DeviceDesktop | null>(null);
	let loadError = $state<string | null>(null);
	let busy = $state<'toggle' | 'install' | null>(null);
	let confirmOff = $state(false);
	let installOpen = $state(false);
	let installed = $state.raw<DesktopInstall | null>(null);

	const openBy = $derived(desktop?.openBy.join(', ') ?? '');

	/** Counts the requests for an answer, so one that a newer request overtook is dropped. */
	let seq = 0;

	async function load(id: string) {
		const mine = ++seq;
		try {
			const next = await getDesktop(id);
			if (mine === seq && id === deviceId) {
				desktop = next;
				loadError = null;
			}
		} catch (err) {
			if (mine === seq && id === deviceId) {
				loadError = err instanceof Error ? err.message : String(err);
			}
		}
	}

	$effect(() => {
		const id = deviceId;
		desktop = null;
		loadError = null;
		void load(id);
		return () => {
			seq++;
		};
	});

	async function turn(on: boolean) {
		if (!on && desktop?.openBy.length) {
			confirmOff = true;
			return;
		}
		await apply(on);
	}

	async function apply(on: boolean) {
		const id = deviceId;
		busy = 'toggle';
		try {
			await setDesktop(id, on);
			confirmOff = false;
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function install() {
		const id = deviceId;
		busy = 'install';
		installed = null;
		try {
			installed = await installDesktop(id);
			if (installed.ok) {
				installOpen = false;
			}
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}
</script>

<div id="desktop" class="scroll-mt-24">
	<Card title="Desktop">
		{#snippet actions()}
			{#if desktop}
				<label class="flex items-center gap-2 text-[13px] text-fg-muted">
					Allow
					<Switch
						label="Let admins open the desktop of {device.name}"
						bind:checked={() => desktop?.enabled ?? false, (v) => void turn(v)}
						disabled={busy !== null}
					/>
				</label>
			{/if}
		{/snippet}

		{#if !desktop}
			{#if loadError}
				<p class="px-4 py-4 text-[13px] text-fg-subtle">{loadError}</p>
			{:else}
				<div class="space-y-3 p-4" aria-busy="true">
					<Skeleton class="h-4 w-3/4" />
					<Skeleton class="h-7.5 w-32" />
				</div>
			{/if}
		{:else}
			<dl>
				<DataRow label="Allowed">
					{#if desktop.enabled}
						<span class="whitespace-normal">
							Yes{desktop.enabledBy ? `, by ${desktop.enabledBy}` : ''}{desktop.enabledAt
								? ` ${ago(desktop.enabledAt, now)}`
								: ''}
						</span>
					{:else}
						<span class="text-fg-subtle">No: turn it on to open it</span>
					{/if}
				</DataRow>
				{#if desktop.session}
					<DataRow label="Session">
						<span class="whitespace-normal">
							{desktop.session === 'x11'
								? 'X11'
								: desktop.session === 'macos'
									? 'macOS Screen Sharing'
									: desktop.session}{desktop.display ? ` on ${desktop.display}` : ''}{desktop.owner
								? `, ${desktop.owner}'s`
								: ''}
						</span>
					</DataRow>
				{/if}
				{#if openBy}
					<DataRow label="Open by">
						<span class="flex items-center justify-end gap-2 whitespace-normal">
							<StatusDot status="online" />
							{openBy}
						</span>
					</DataRow>
				{/if}
			</dl>
			<div class="space-y-3 border-t border-line p-3 text-[13px] text-fg-muted">
				{#if desktop.state === 'unavailable'}
					<p class="flex items-start gap-2 text-fg-subtle">
						<CircleAlert class="mt-0.5 size-3.5 shrink-0" />
						<span class="min-w-0 break-words"
							>{desktop.reason ?? "This device's desktop can't open."}</span
						>
					</p>
				{:else if desktop.state === 'not-installed'}
					<p>
						The desktop needs x11vnc on the device. Bield starts it over SSH when you open the
						desktop, and stops it when you close it.
					</p>
					{#if desktop.install}
						<Button
							variant={desktop.enabled ? 'primary' : 'secondary'}
							onclick={() => ((installed = null), (installOpen = true))}
						>
							Install x11vnc
						</Button>
					{/if}
				{:else if desktop.enabled}
					<a
						href="{resolve('/desktop')}?device={encodeURIComponent(device.id)}"
						class={buttonClass('primary', 'sm')}
					>
						<Monitor class="size-3.5" />
						Open desktop
					</a>
				{:else}
					<p class="text-fg-subtle">Ready. Allow it above to open it.</p>
				{/if}
				{#if desktop.session === 'macos' && desktop.state === 'ready'}
					<p class="text-[12px] text-fg-subtle">
						Opening it asks for the name and password of an account on the Mac, which the Mac
						checks. Bield doesn't keep them.
					</p>
				{/if}
				<p class="text-[12px] text-fg-subtle">
					Whoever opens it sees everything on the screen, and each open and close is in Activity. At
					most {desktop.maxPerDevice} at once here, and it closes after {desktop.idleMinutes} minutes
					with no key or mouse.
				</p>
			</div>
		{/if}
	</Card>
</div>

<Dialog
	bind:open={confirmOff}
	title="Turn off the desktop of {device.name}?"
	description="It closes for everyone who has it open now: {openBy}."
>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (confirmOff = false)}>Cancel</Button>
		<Button variant="danger" loading={busy === 'toggle'} onclick={() => apply(false)}
			>Turn off</Button
		>
	{/snippet}
	<p class="text-[13px] text-fg-muted">
		Admins can't open it again until someone turns it back on.
	</p>
</Dialog>

<Dialog bind:open={installOpen} title="Install x11vnc on {device.name}?">
	{#if desktop?.install}
		<div class="space-y-3 text-[13px] text-fg-muted">
			{#if desktop.canInstall}
				<p>Bield runs this on the device, as root:</p>
			{:else}
				<p>
					sudo wants a password on this device, so Bield can't install it. Run this on the device,
					then check again:
				</p>
			{/if}
			<CodeLine command={desktop.install} />
			{#if installed && !installed.ok && !installed.manual}
				<p class="text-red-fg" role="alert">The install failed.</p>
			{/if}
			{#if installed?.output}
				<pre
					class="max-h-48 overflow-auto rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[11.5px] whitespace-pre-wrap text-fg-muted">{installed.output}</pre>
			{/if}
		</div>
	{/if}
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (installOpen = false)}>Cancel</Button>
		{#if desktop?.canInstall}
			<Button variant="primary" loading={busy === 'install'} onclick={install}>
				{installed && !installed.ok ? 'Try again' : 'Install'}
			</Button>
		{:else}
			<Button variant="primary" onclick={() => ((installOpen = false), load(deviceId))}>
				Check again
			</Button>
		{/if}
	{/snippet}
</Dialog>
