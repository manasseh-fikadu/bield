<!--
	A device's desktop in the browser: whether admins may open it, whether it
	can open, what installs x11vnc on Linux, wayvnc or KRdp on Wayland, or a
	virtual desktop on a machine no one is logged in to, whether that runs, and who has it open. A
	Windows machine opens through Remote Desktop, or through its VNC server once an admin saves that
	server's password here. The desktop opens on a page of its own. Only admins see it.
-->
<script lang="ts">
	import CircleAlert from '@lucide/svelte/icons/circle-alert';
	import Monitor from '@lucide/svelte/icons/monitor';
	import { resolve } from '$app/paths';
	import {
		getDesktop,
		installDesktop,
		installDesktopVideo,
		removeDesktopVideo,
		removeDesktopVNC,
		removeVirtualDesktop,
		setDesktop,
		setDesktopVNC,
		stopDesktop
	} from '#lib/api/client.js';
	import type {
		Device,
		DesktopInstall,
		DesktopRemove,
		DesktopVideoInstall,
		DeviceDesktop
	} from '#lib/api/types.js';
	import { ago, bytes } from '#lib/format.js';
	import { buttonClass } from '#lib/ui/button.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import CodeLine from '#lib/ui/CodeLine.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Field from '#lib/ui/Field.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import Switch from '#lib/ui/Switch.svelte';

	interface Props {
		/** A device Bield has SSH access to set up for, or a Windows machine. */
		device: Device;
		/** The hub's clock. */
		now: number;
		/** What the device said about its desktop, for the page's action row. */
		desktop?: DeviceDesktop | null;
	}

	let { device, now, desktop = $bindable(null) }: Props = $props();

	// A prop's device is a new object with each snapshot, so effects read its
	// ID, which isn't. Each answer is an SSH round trip to the device.
	const deviceId = $derived(device.id);

	let loadError = $state<string | null>(null);
	let busy = $state<'toggle' | 'install' | 'stop' | 'remove' | 'vnc' | 'video' | null>(null);
	let confirmOff = $state(false);
	let installOpen = $state(false);
	let installed = $state.raw<DesktopInstall | null>(null);
	let stopOpen = $state(false);
	let removeOpen = $state(false);
	let removed = $state.raw<DesktopRemove | null>(null);
	let videoOpen = $state(false);
	let videoInstalled = $state.raw<DesktopVideoInstall | null>(null);
	let removeVideoOpen = $state(false);
	let vncOpen = $state(false);
	let forgetVNCOpen = $state(false);
	/** The VNC password being typed, which is cleared once it's sent. */
	let vncPassword = $state('');

	const openBy = $derived(desktop?.openBy.join(', ') ?? '');
	const virtual = $derived(desktop?.session === 'virtual' ? desktop.virtual : undefined);
	/** What serves the desktop, which is what an install installs. */
	const server = $derived(desktop?.server || 'x11vnc');
	const windows = $derived(desktop?.session === 'windows');
	/** A Windows machine whose desktop opens through its VNC server, as on Windows Home. */
	const windowsVNC = $derived(windows && desktop?.vnc !== undefined);
	const video = $derived(desktop?.video);
	const through = $derived(
		video?.state === 'ready'
			? `Video, or ${server} over VNC`
			: windowsVNC
				? 'Its VNC server, over SSH'
				: desktop?.protocol === 'guacamole'
					? `${server} over RDP, through guacd`
					: `${server} over ${desktop?.protocol === 'rdp' ? 'RDP' : 'VNC'}`
	);
	const vncGuide = 'https://manasseh-fikadu.github.io/bield/docs/desktop/#windows-home-tightvnc';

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

	async function stop() {
		const id = deviceId;
		busy = 'stop';
		try {
			await stopDesktop(id);
			stopOpen = false;
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function remove() {
		const id = deviceId;
		busy = 'remove';
		removed = null;
		try {
			removed = await removeVirtualDesktop(id);
			if (removed.ok && !removed.manual) {
				removeOpen = false;
			}
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function saveVNC(e: SubmitEvent) {
		e.preventDefault();
		const id = deviceId;
		if (!vncPassword) {
			return;
		}
		busy = 'vnc';
		try {
			await setDesktopVNC(id, vncPassword);
			vncPassword = '';
			vncOpen = false;
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function forgetVNC() {
		const id = deviceId;
		busy = 'vnc';
		try {
			await removeDesktopVNC(id);
			forgetVNCOpen = false;
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function installVideo() {
		const id = deviceId;
		busy = 'video';
		videoInstalled = null;
		try {
			videoInstalled = await installDesktopVideo(id);
			if (videoInstalled.ok) {
				videoOpen = false;
			}
		} catch {
			// The client showed the error as a toast.
		} finally {
			busy = null;
		}
		void load(id);
	}

	async function removeVideo() {
		const id = deviceId;
		busy = 'video';
		try {
			await removeDesktopVideo(id);
			removeVideoOpen = false;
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
									: desktop.session === 'virtual'
										? 'Virtual desktop'
										: desktop.session === 'windows'
											? 'Windows'
											: desktop.session === 'wayland'
												? `Wayland${desktop.desktop ? ` (${desktop.desktop})` : ''}`
												: desktop.session}{desktop.display
								? ` on ${desktop.display}`
								: ''}{desktop.owner ? `, ${desktop.owner}'s` : ''}
						</span>
					</DataRow>
				{/if}
				{#if desktop.server && desktop.session !== 'macos'}
					<DataRow label="Through">
						{through}
					</DataRow>
				{/if}
				{#if desktop.vnc}
					<DataRow label="VNC password">
						<span class="whitespace-normal">
							Saved{desktop.vnc.setBy ? ` by ${desktop.vnc.setBy}` : ''}
							{ago(desktop.vnc.setAt, now)}
						</span>
					</DataRow>
				{/if}
				{#if virtual && desktop.state === 'ready'}
					<DataRow label="Running">
						{#if virtual.running}
							<span class="whitespace-normal">
								Yes{virtual.since ? `, since ${ago(virtual.since, now)}` : ''}{virtual.memoryBytes
									? `, using ${bytes(virtual.memoryBytes)}`
									: ''}
							</span>
						{:else}
							<span class="text-fg-subtle">No: it starts when you open it</span>
						{/if}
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
						<span class="min-w-0 break-words">
							{desktop.reason ?? "This device's desktop can't open."}
						</span>
					</p>
				{:else if desktop.state === 'not-installed' && virtual}
					<p>
						No one is logged in to a desktop here. Bield can install a virtual desktop: a screen in
						memory with a terminal and a browser, which keeps running between visits until you stop
						it.
					</p>
					{#if desktop.install}
						<Button
							variant={desktop.enabled ? 'primary' : 'secondary'}
							onclick={() => ((installed = null), (installOpen = true))}
						>
							Install virtual desktop
						</Button>
					{/if}
				{:else if desktop.state === 'not-installed'}
					<p>
						{#if server === 'KRdp'}
							KDE's Wayland desktop needs KRdp on the device. Bield starts it over SSH when you open
							the desktop, listening only on the device itself with a one-time password, and stops
							it when you close it.
						{:else}
							The desktop needs {server} on the device. Bield starts it over SSH when you open the desktop,
							and stops it when you close it.
						{/if}
					</p>
					{#if desktop.install}
						<Button
							variant={desktop.enabled ? 'primary' : 'secondary'}
							onclick={() => ((installed = null), (installOpen = true))}
						>
							Install {server}
						</Button>
					{/if}
				{:else if !desktop.enabled}
					<p class="text-fg-subtle">Ready. Allow it above to open it.</p>
				{/if}
				{#if desktop.state === 'ready' && (desktop.enabled || virtual)}
					<div class="flex flex-wrap gap-2">
						{#if desktop.enabled}
							<a
								href="{resolve('/desktop')}?device={encodeURIComponent(device.id)}"
								class={buttonClass('primary', 'sm')}
							>
								<Monitor class="size-3.5" />
								Open desktop
							</a>
						{/if}
						{#if virtual}
							{#if virtual.running}
								<Button onclick={() => (stopOpen = true)}>Stop</Button>
							{/if}
							<Button variant="ghost" onclick={() => ((removed = null), (removeOpen = true))}>
								Remove
							</Button>
						{/if}
					</div>
				{/if}
				{#if video?.state === 'ready'}
					<p class="text-[12px] text-fg-subtle">
						It comes as video from bield-desktop {video.installed}, straight from the device if this
						browser reaches it over UDP.
						<button
							type="button"
							class="underline underline-offset-4 hover:text-fg-muted"
							onclick={() => (removeVideoOpen = true)}
						>
							Remove bield-desktop
						</button>
					</p>
				{:else if video}
					<p>
						{video.state === 'outdated'
							? `This Bield needs bield-desktop ${video.version}, and the device has ${video.installed}, so the desktop comes through VNC until it's updated.`
							: 'The desktop can come as video, which is faster than VNC, with a small program on the device.'}
					</p>
					<Button onclick={() => ((videoInstalled = null), (videoOpen = true))}>
						{video.state === 'outdated' ? 'Update bield-desktop' : 'Make it faster'}
					</Button>
				{/if}
				{#if desktop.server === 'GNOME Remote Desktop' && desktop.state === 'ready'}
					<p class="text-[12px] text-fg-subtle">
						Opening it signs in with the user name and password set in GNOME's Desktop Sharing,
						which Bield reads on the device and doesn't keep. GNOME shows that the screen is shared.
					</p>
				{/if}
				{#if windows && !windowsVNC && desktop.state === 'ready'}
					<!-- Bield can't tell the edition. When Remote Desktop doesn't answer, the reason says the same. -->
					<p class="text-[12px] text-fg-subtle">
						Windows Home can't host Remote Desktop: it needs Windows Pro, Enterprise, Education or
						Server.
					</p>
					<p class="text-[12px] text-fg-subtle">
						Opening it asks for the name and password of an account on the machine, which Windows
						checks. Bield doesn't keep them. Windows locks the machine's own screen while it's open.
					</p>
				{/if}
				{#if windowsVNC && desktop.state === 'ready'}
					<p class="text-[12px] text-fg-subtle">
						Bield signs in to the VNC server with the password saved for it, and never shows it. The
						VNC server shares the screen as it is, so whoever is at the machine sees what you do.
					</p>
				{/if}
				{#if windowsVNC}
					<div class="flex flex-wrap gap-2">
						<Button onclick={() => ((vncPassword = ''), (vncOpen = true))}>
							Change VNC password
						</Button>
						<Button variant="ghost" onclick={() => (forgetVNCOpen = true)}>Forget it</Button>
					</div>
				{:else if windows}
					<p class="text-[12px] text-fg-subtle">
						On Windows Home, Bield can open the desktop through a VNC server, such as TightVNC, that
						listens only on the machine and that Bield reaches over SSH. <a
							href={vncGuide}
							target="_blank"
							rel="noreferrer"
							class="underline underline-offset-4 hover:text-fg-muted"
						>
							Set one up
						</a>, then save its password here.
					</p>
					<Button onclick={() => ((vncPassword = ''), (vncOpen = true))}>Use a VNC server</Button>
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
		<Button variant="danger" loading={busy === 'toggle'} onclick={() => apply(false)}>
			Turn off
		</Button>
	{/snippet}
	<p class="text-[13px] text-fg-muted">
		Admins can't open it again until someone turns it back on.
	</p>
</Dialog>

<Dialog
	bind:open={vncOpen}
	title={windowsVNC
		? `Change the VNC password of ${device.name}?`
		: `Open the desktop of ${device.name} through its VNC server?`}
>
	<form id="desktop-vnc" class="space-y-3 text-[13px] text-fg-muted" onsubmit={saveVNC}>
		<p>
			Type the password set in the VNC server on {device.name}, such as TightVNC's password for
			remote access. Bield keeps it to sign in with and never shows it again.
		</p>
		<p class="text-[12px] text-fg-subtle">
			Bield reaches the server over SSH, so {device.name} needs OpenSSH Server and SSH access set up,
			and it opens the desktop only while the server listens on nothing but the machine itself. VNC passwords
			are at most 8 characters, in plain ASCII.
		</p>
		<Field label="VNC password">
			<Input
				type="password"
				bind:value={vncPassword}
				maxlength={8}
				autocomplete="off"
				spellcheck="false"
				required
			/>
		</Field>
	</form>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (vncOpen = false)}>Cancel</Button>
		<Button
			variant="primary"
			type="submit"
			form="desktop-vnc"
			loading={busy === 'vnc'}
			disabled={!vncPassword}
		>
			Save
		</Button>
	{/snippet}
</Dialog>

<Dialog bind:open={forgetVNCOpen} title="Forget the VNC password of {device.name}?">
	<p class="text-[13px] text-fg-muted">
		Its desktop opens through Remote Desktop again, which Windows Home can't host. Desktops open now
		stay open.
	</p>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (forgetVNCOpen = false)}>Cancel</Button>
		<Button variant="danger" loading={busy === 'vnc'} onclick={forgetVNC}>Forget</Button>
	{/snippet}
</Dialog>

<Dialog
	bind:open={stopOpen}
	title="Stop the virtual desktop of {device.name}?"
	description={openBy ? `It closes for everyone who has it open now: ${openBy}.` : undefined}
>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (stopOpen = false)}>Cancel</Button>
		<Button variant="danger" loading={busy === 'stop'} onclick={stop}>Stop</Button>
	{/snippet}
	<p class="text-[13px] text-fg-muted">
		Every program open on it closes, and what isn't saved is lost. It starts again the next time
		someone opens the desktop.
	</p>
</Dialog>

<Dialog
	bind:open={videoOpen}
	title="{video?.state === 'outdated' ? 'Update' : 'Install'} bield-desktop on {device.name}?"
>
	<div class="space-y-3 text-[13px] text-fg-muted">
		<p>
			The device downloads bield-desktop {video?.version} from Bield's releases on GitHub, checks its
			SHA-256, and keeps it in the home folder of the user Bield logs in as. It needs no root, and only
			runs while a desktop is open.
		</p>
		<p class="text-[12px] text-fg-subtle">
			The video uses UDP. Where that's blocked, the desktop still opens through VNC.
		</p>
		{#if videoInstalled && !videoInstalled.ok}
			<p class="text-red-fg" role="alert">The install failed.</p>
		{/if}
		{#if videoInstalled?.output}
			<pre
				class="max-h-48 overflow-auto rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[11.5px] whitespace-pre-wrap text-fg-muted">{videoInstalled.output}</pre>
		{/if}
	</div>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (videoOpen = false)}>Cancel</Button>
		<Button variant="primary" loading={busy === 'video'} onclick={installVideo}>
			{videoInstalled && !videoInstalled.ok
				? 'Try again'
				: video?.state === 'outdated'
					? 'Update'
					: 'Install'}
		</Button>
	{/snippet}
</Dialog>

<Dialog bind:open={removeVideoOpen} title="Remove bield-desktop from {device.name}?">
	<p class="text-[13px] text-fg-muted">
		Its desktop comes through VNC again. Desktops open now stay open.
	</p>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (removeVideoOpen = false)}>Cancel</Button>
		<Button variant="danger" loading={busy === 'video'} onclick={removeVideo}>Remove</Button>
	{/snippet}
</Dialog>

<Dialog bind:open={removeOpen} title="Remove the virtual desktop of {device.name}?">
	<div class="space-y-3 text-[13px] text-fg-muted">
		{#if removed?.manual}
			<p>
				Bield removed it, but sudo wants a password on this device, so it can't uninstall the
				packages. Run this on the device:
			</p>
			<CodeLine command={removed.command ?? ''} />
		{:else}
			<p>
				Bield stops it, closing every program on it, and deletes its files, with the browser's
				profile.
				{#if virtual?.packages.length}
					It uninstalls the packages it installed for it: {virtual.packages.join(', ')}.
				{:else}
					Bield didn't install its packages, so they stay.
				{/if}
			</p>
			{#if removed && !removed.ok}
				<p class="text-red-fg" role="alert">Uninstalling the packages failed.</p>
			{/if}
		{/if}
		{#if removed?.output}
			<pre
				class="max-h-48 overflow-auto rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[11.5px] whitespace-pre-wrap text-fg-muted">{removed.output}</pre>
		{/if}
	</div>
	{#snippet footer()}
		{#if removed?.manual}
			<Button variant="primary" onclick={() => (removeOpen = false)}>Done</Button>
		{:else}
			<Button variant="ghost" onclick={() => (removeOpen = false)}>Cancel</Button>
			<Button variant="danger" loading={busy === 'remove'} onclick={remove}>
				{removed && !removed.ok ? 'Try again' : 'Remove'}
			</Button>
		{/if}
	{/snippet}
</Dialog>

<Dialog
	bind:open={installOpen}
	title={virtual
		? `Install a virtual desktop on ${device.name}?`
		: `Install ${server} on ${device.name}?`}
>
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
			{#if virtual}
				<p class="text-[12px] text-fg-subtle">
					That's TigerVNC's Xvnc, the IceWM window manager, xterm and a browser, about 200 MB to
					download. The desktop uses about 30 MB of memory with a terminal, and Firefox with a page
					open adds about 700 MB. Removing it uninstalls what Bield installed.
				</p>
			{/if}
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
