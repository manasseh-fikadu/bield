<!--
	How Bield logs in to a device over SSH, for terminals, files and Docker:
	how to set it up, and once it is, whether it works and what the machine
	offers. Only admins see it.
-->
<script lang="ts">
	import Ellipsis from '@lucide/svelte/icons/ellipsis';
	import FolderOpen from '@lucide/svelte/icons/folder-open';
	import KeyRound from '@lucide/svelte/icons/key-round';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import ShieldAlert from '@lucide/svelte/icons/shield-alert';
	import SquareTerminal from '@lucide/svelte/icons/square-terminal';
	import Waypoints from '@lucide/svelte/icons/waypoints';
	import { resolve } from '$app/paths';
	import {
		authorizeSSH,
		checkSSH,
		getSSHSetup,
		putSSH,
		removeSSH,
		resetHostKey,
		trustHostKey
	} from '#lib/api/client.js';
	import type { Device, DeviceSSH, SSHSetup } from '#lib/api/types.js';
	import { ago } from '#lib/format.js';
	import { featuresOf } from '#lib/features.js';
	import { live } from '#lib/live.svelte.js';
	import type { Status } from '#lib/status.js';
	import { tailnetIP } from '#lib/tailnet.js';
	import { canOpen, commonSSHUser, parsePort, refusalText, sshStateLabel } from '#lib/terminal.js';
	import Badge from '#lib/ui/Badge.svelte';
	import Button from '#lib/ui/Button.svelte';
	import { buttonClass } from '#lib/ui/button.js';
	import Card from '#lib/ui/Card.svelte';
	import CodeLine from '#lib/ui/CodeLine.svelte';
	import CopyButton from '#lib/ui/CopyButton.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Field from '#lib/ui/Field.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Menu from '#lib/ui/Menu.svelte';
	import MenuItem from '#lib/ui/MenuItem.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';

	interface Props {
		device: Device;
		/** The hub's clock. */
		now: number;
	}

	let { device, now }: Props = $props();

	// A prop's device is a new object with each snapshot, so effects read
	// its ID, which isn't.
	const deviceId = $derived(device.id);
	const ssh = $derived<DeviceSSH>(device.ssh ?? { state: 'not-set-up' });
	const setUp = $derived(ssh.state !== 'not-set-up');

	let editing = $state(false);
	let setup = $state<SSHSetup | null>(null);
	let setupError = $state<string | null>(null);
	/** Whether the card offers to authorize the user Bield runs as. */
	const authorizable = $derived(ssh.hub && !!setup?.hubUser && !setup.hubUserNoShell && !editing);
	/** What the admin typed in the User field, or null until they do. */
	let typedUser = $state<string | null>(null);
	// Until then, the user most machines use is likely the one for this one.
	const suggestedUser = $derived(commonSSHUser(live.snapshot?.devices ?? []));
	const windows = $derived(device.os === 'windows');
	// Other machines' user names say nothing about a Windows account's.
	const user = $derived(typedUser ?? (setUp || windows ? '' : suggestedUser));
	let port = $state('22');
	let portError = $state<string | null>(null);
	let busy = $state<string | null>(null);
	/** What the admin is asked to confirm, while confirmOpen. */
	let confirm = $state<'remove' | 'reset' | 'trust'>('remove');
	/**
	 * The fingerprint of the host key the admin is asked to trust, as it was
	 * when they clicked, and what they're shown. Bield pins that key, and
	 * refuses if the machine offers another by the time they confirm.
	 */
	let trusting = $state('');
	let confirmOpen = $state(false);

	function ask(what: 'remove' | 'reset' | 'trust') {
		confirm = what;
		trusting = what === 'trust' ? (ssh.offeredKey ?? '') : '';
		confirmOpen = true;
	}

	// The setup command, while it's shown.
	$effect(() => {
		const id = deviceId;
		if (setUp && !editing) {
			return;
		}
		let current = true;
		setupError = null;
		getSSHSetup(id)
			.then((s) => {
				if (current) {
					setup = s;
				}
			})
			.catch((err: unknown) => {
				if (current) {
					setupError = err instanceof Error ? err.message : String(err);
				}
			});
		return () => {
			current = false;
		};
	});

	/** Runs an action, showing `name` as busy until it's done. */
	async function run(name: string, action: () => Promise<unknown>): Promise<boolean> {
		busy = name;
		try {
			await action();
			return true;
		} catch {
			// The client showed the error as a toast.
			return false;
		} finally {
			busy = null;
		}
	}

	function startEditing() {
		typedUser = ssh.user ?? '';
		port = String(ssh.port ?? 22);
		portError = null;
		editing = true;
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		const p = parsePort(port);
		if (p === null) {
			portError = 'The port must be a whole number from 1 to 65535.';
			return;
		}
		portError = null;
		if (await run('save', () => putSSH(deviceId, { user: user.trim(), port: p }))) {
			editing = false;
		}
	}

	async function confirmed() {
		const action = {
			remove: () => removeSSH(deviceId),
			reset: () => resetHostKey(deviceId),
			trust: () => trustHostKey(deviceId, trusting)
		}[confirm];
		if (await run('confirm', action)) {
			confirmOpen = false;
		}
	}

	const stateStatus: Record<DeviceSSH['state'], Status> = {
		'not-set-up': 'unknown',
		unchecked: 'unknown',
		ok: 'online',
		failing: 'offline',
		'host-key-changed': 'offline'
	};

	const address = $derived(ssh.hub ? '127.0.0.1' : (tailnetIP(device) ?? device.dnsName));
	const mac = $derived(device.os === 'macOS');
</script>

{#snippet setupForm(submit: string, showPort = true)}
	<form class="flex flex-wrap items-end gap-2" onsubmit={save} novalidate>
		<Field label="User">
			<Input
				bind:value={() => user, (v) => (typedUser = v)}
				placeholder="alice"
				class="w-40"
				autocomplete="off"
				autocapitalize="off"
				spellcheck="false"
				required
			/>
		</Field>
		{#if showPort}
			<Field label="Port">
				<Input
					bind:value={port}
					class="w-20"
					inputmode="numeric"
					placeholder="22"
					aria-invalid={portError ? true : undefined}
					oninput={() => (portError = null)}
				/>
			</Field>
		{/if}
		<Button type="submit" variant="primary" size="md" class="h-9" loading={busy === 'save'}>
			{submit}
		</Button>
		{#if editing}
			<Button size="md" class="h-9" variant="ghost" onclick={() => (editing = false)}>
				Cancel
			</Button>
		{/if}
	</form>
	{#if portError}
		<p role="alert" class="mt-2 text-[12px] text-red-fg">{portError}</p>
	{/if}
{/snippet}

{#snippet windowsSteps(setup: SSHSetup)}
	<ol class="space-y-4 text-[13px] text-fg-muted">
		<li class="space-y-1.5">
			<p>
				<span class="mr-1.5 font-mono text-fg-faint">1</span>
				Turn on OpenSSH Server on {device.name}, in PowerShell run as an administrator:
			</p>
			<CodeLine command={setup.openSshCommand ?? ''} />
		</li>
		<li class="space-y-1.5">
			<p>
				<span class="mr-1.5 font-mono text-fg-faint">2</span>
				Add Bield's key. If the account Bield should log in as is an administrator, run this in PowerShell
				run as an administrator:
			</p>
			<CodeLine command={setup.adminCommand ?? ''} />
			<p>For any other account, run this in PowerShell, as that account:</p>
			<CodeLine command={setup.command} />
			<p class="text-[12px] text-fg-subtle">
				Windows ignores an administrator's own authorized_keys. On Windows Server 2025, any other
				account also has to be in the OpenSSH Users group. The key only works from Bield's own
				addresses, without agent or X11 forwarding.
			</p>
		</li>
		<li class="space-y-2">
			<p>
				<span class="mr-1.5 font-mono text-fg-faint">3</span>
				Then tell Bield which account that was.
			</p>
			{@render setupForm(editing ? 'Save' : 'Connect')}
		</li>
	</ol>
{/snippet}

{#snippet steps()}
	{#if setupError}
		<p class="text-[13px] text-red-fg">Couldn't get Bield's key: {setupError}</p>
	{:else if !setup}
		<Skeleton class="h-24" />
	{:else if setup.windows}
		{@render windowsSteps(setup)}
	{:else}
		<ol class="space-y-4 text-[13px] text-fg-muted">
			{#if authorizable}
				<li class="space-y-2">
					<p>
						Bield logs in to this machine on its loopback address. It can add its key to the
						authorized_keys of <span class="font-mono text-fg">{setup.hubUser}</span>, the user it
						runs as.
					</p>
					<Button
						variant="primary"
						loading={busy === 'authorize'}
						onclick={() => run('authorize', () => authorizeSSH(deviceId))}
					>
						{#snippet icon()}<KeyRound class="size-3.5" />{/snippet}
						Authorize Bield as {setup.hubUser}
					</Button>
				</li>
				<li class="border-t border-line pt-4">To log in as another user, run this as that user:</li>
			{:else}
				{#if ssh.hub && setup.hubUser && setup.hubUserNoShell && !editing}
					<li class="text-[12px] text-fg-subtle">
						Bield runs as <span class="font-mono text-fg">{setup.hubUser}</span>, an account with no
						login shell, so sshd won't run its commands as that user. Log in as your own user
						instead.
					</li>
				{/if}
				<li>
					<span class="mr-1.5 font-mono text-fg-faint">1</span>
					Run this on {device.name}, as the user Bield should log in as:
				</li>
			{/if}
			<li class="space-y-1.5">
				<CodeLine command={setup.command} />
				<p class="text-[12px] text-fg-subtle">
					The key only works from Bield's own addresses, without agent or X11 forwarding.
					{#if mac}
						On a Mac, turn on Remote Login first, in System Settings → General → Sharing.
					{/if}
				</p>
			</li>
			<li class="space-y-2">
				<p>
					{#if !authorizable}
						<span class="mr-1.5 font-mono text-fg-faint">2</span>
					{/if}
					Then tell Bield which user that was.
				</p>
				{@render setupForm(editing ? 'Save' : 'Connect')}
			</li>
		</ol>
	{/if}
{/snippet}

{#snippet tailscaleSetup()}
	<div class="space-y-4 text-[13px] text-fg-muted">
		<p class="flex items-start gap-2.5">
			<Waypoints class="mt-0.5 size-4 shrink-0 text-fg-faint" />
			<span>
				{device.name} runs Tailscale SSH, so Bield needs no key there. If your tailnet policy lets Bield
				in, tell it which user to log in as.
			</span>
		</p>
		{@render setupForm('Connect with Tailscale SSH', false)}
		<details class="border-t border-line pt-3">
			<summary class="cursor-pointer text-fg-subtle hover:text-fg">Use Bield's key instead</summary>
			<div class="mt-3 space-y-3">
				<p class="text-[12px] text-fg-subtle">
					Tailscale SSH answers on port 22 of the tailnet address, so a key only works with an sshd
					on another port. Set that port below.
				</p>
				{@render steps()}
			</div>
		</details>
	</div>
{/snippet}

<div id="ssh" class="scroll-mt-24">
	<Card
		title="SSH access"
		description={windows
			? setUp
				? "Terminals and files on this machine go over SSH, with Bield's own key."
				: 'Set up access for terminal and files on this machine.'
			: setUp
				? "Terminals, files and Docker on this machine go over SSH, with Tailscale SSH or Bield's own key."
				: 'Set up access for terminal, files and Docker on this machine.'}
	>
		{#snippet actions()}
			{#if setUp && !editing}
				<Menu>
					{#snippet trigger({ props })}
						<IconButton label="SSH access options" size="sm" {...props}>
							<Ellipsis class="size-4" />
						</IconButton>
					{/snippet}
					<MenuItem onSelect={startEditing}>Change user or port</MenuItem>
					<!-- A changed key has its own button, which pins the key that was offered. -->
					{#if ssh.hostKey && ssh.state !== 'host-key-changed'}
						<MenuItem onSelect={() => ask('reset')}>Forget the host key</MenuItem>
					{/if}
					<MenuItem danger onSelect={() => ask('remove')}>Remove access</MenuItem>
				</Menu>
			{/if}
		{/snippet}

		{#if !setUp || editing}
			<div class="p-4">
				{#if device.tailscaleSsh && !ssh.hub && !setUp}
					{@render tailscaleSetup()}
				{:else}
					{@render steps()}
				{/if}
			</div>
		{:else}
			{#if ssh.state === 'host-key-changed'}
				<div class="space-y-2 border-b border-red/30 bg-red/5 px-4 py-3 text-[13px]">
					<p class="flex items-center gap-2 font-medium text-red-fg">
						<ShieldAlert class="size-4" /> The host key changed
					</p>
					<p class="text-fg-muted">
						Bield won't log in until you trust the new key. If {device.name} wasn't reinstalled, another
						machine may be answering for it.
					</p>
					<dl class="space-y-0.5 font-mono text-[11.5px] break-all">
						<div>
							<dt class="inline text-fg-subtle">Pinned</dt>
							<dd class="inline text-fg">{ssh.hostKey}</dd>
						</div>
						<div>
							<dt class="inline text-fg-subtle">Offered</dt>
							<dd class="inline text-fg">{ssh.offeredKey}</dd>
						</div>
					</dl>
					<Button size="xs" disabled={!ssh.offeredKey} onclick={() => ask('trust')}>
						Trust the new key
					</Button>
				</div>
			{/if}
			{#if ssh.state === 'failing' && ssh.policy}
				{@const text = refusalText(ssh.policy.refusal, device.name, ssh.user ?? '')}
				<div class="space-y-2 border-b border-amber/25 bg-amber/5 px-4 py-3 text-[13px]">
					<p class="flex items-center gap-2 font-medium text-amber-fg">
						<ShieldAlert class="size-4" />
						{text.title}
					</p>
					<p class="text-fg-muted">{text.detail}</p>
					<div
						class="flex items-start gap-2 rounded-lg border border-line bg-canvas py-1.5 pr-1.5 pl-3"
					>
						<pre class="min-w-0 flex-1 overflow-x-auto font-mono text-[12px] text-fg">{ssh.policy
								.snippet}</pre>
						<CopyButton value={ssh.policy.snippet} label="Copy rule" />
					</div>
					<p class="text-[12px] text-fg-subtle">
						{#if live.snapshot?.hub.controlUrl}
							Add it to the "ssh" section of your Headscale policy file, above any broader rule, and
							reload Headscale. Then press Check.
						{:else}
							Add it to the "ssh" section of your tailnet policy, above any broader rule, under
							Access controls in the Tailscale admin console. Then press Check.
						{/if}
					</p>
				</div>
			{/if}
			<dl>
				<DataRow label="Status">
					<span class="flex min-w-0 items-center gap-2" title={ssh.error}>
						<StatusDot status={stateStatus[ssh.state]} />
						<span class={['truncate', ssh.state === 'failing' && 'text-red-fg']}>
							{ssh.state === 'failing' && ssh.error ? ssh.error : sshStateLabel(ssh)}
						</span>
					</span>
				</DataRow>
				<DataRow label="Login" copy="{ssh.user}@{address}">{ssh.user}@{address}:{ssh.port}</DataRow>
				<DataRow label="Host key" copy={ssh.hostKey}>
					{ssh.hostKey ? `${ssh.hostKey.slice(0, 22)}…` : 'pinned at the first login'}
				</DataRow>
				{#if !windows}
					<DataRow label="tmux">
						{#if ssh.tmux === undefined}
							<span class="text-fg-faint">unknown</span>
						{:else if ssh.tmux}
							<Badge tone="green">sessions survive a closed tab</Badge>
						{:else}
							<span class="text-fg-subtle">not installed</span>
						{/if}
					</DataRow>
					<DataRow label="Docker">
						{#if ssh.docker === undefined}
							<span class="text-fg-faint">unknown</span>
						{:else if ssh.docker}
							<Badge tone="green">reachable</Badge>
						{:else}
							<span class="text-fg-subtle">
								{ssh.dockerError ? 'not reachable' : 'no socket found'}
							</span>
						{/if}
					</DataRow>
				{/if}
				<DataRow label="Checked">{ssh.checkedAt ? ago(ssh.checkedAt, now) : 'not yet'}</DataRow>
			</dl>
			{#if ssh.docker === false && ssh.dockerError}
				<p class="border-t border-line px-4 py-2.5 text-[12px] wrap-anywhere text-fg-subtle">
					Docker: {ssh.dockerError}
				</p>
			{/if}
			<div class="flex flex-wrap items-center gap-2 border-t border-line p-3">
				{#if canOpen(device) && featuresOf(live.snapshot).terminal}
					<a
						href="{resolve('/terminal')}?device={encodeURIComponent(device.id)}"
						class={buttonClass('secondary', 'sm')}
					>
						<SquareTerminal class="size-3.5" /> Terminal
					</a>
				{/if}
				{#if canOpen(device) && featuresOf(live.snapshot).files}
					<a
						href="{resolve('/files')}?device={encodeURIComponent(device.id)}"
						class={buttonClass('secondary', 'sm')}
					>
						<FolderOpen class="size-3.5" /> Files
					</a>
				{/if}
				<Button
					variant="ghost"
					class="ml-auto"
					loading={busy === 'check'}
					onclick={() => run('check', () => checkSSH(deviceId))}
				>
					{#snippet icon()}<RefreshCw class="size-3.5" />{/snippet}
					Check
				</Button>
			</div>
		{/if}
	</Card>
</div>

<Dialog
	bind:open={confirmOpen}
	title={{
		remove: `Remove SSH access to ${device.name}?`,
		reset: 'Forget the host key?',
		trust: 'Trust this host key?'
	}[confirm]}
>
	{#if confirm === 'remove'}
		<p class="text-[13px] text-fg-muted">
			Bield closes its connections and terminals there. Its key stays in the machine's
			authorized_keys until you take it out.
		</p>
	{:else if confirm === 'reset'}
		<p class="text-[13px] text-fg-muted">
			Bield forgets the key it pinned for {device.name}, and pins whichever key the machine offers
			at its next login. Only do this if you know the machine's key was meant to change.
		</p>
	{:else}
		<div class="space-y-3 text-[13px] text-fg-muted">
			<p>Bield will pin the key {device.name} offered, and nothing else:</p>
			<p
				class="rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[12px] break-all text-fg"
			>
				{trusting}
			</p>
			<p>
				Compare it with the machine's own, which
				<code class="font-mono text-[12px] text-fg">
					{windows
						? 'ssh-keygen -lf $env:ProgramData\\ssh\\ssh_host_ed25519_key.pub'
						: 'ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub'}
				</code>
				shows there. If the machine offers another key by the time you confirm, Bield refuses and shows
				you the new one.
			</p>
		</div>
	{/if}
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (confirmOpen = false)}>Cancel</Button>
		<Button
			variant={confirm === 'remove' ? 'danger' : 'primary'}
			loading={busy === 'confirm'}
			disabled={confirm === 'trust' && !trusting}
			onclick={confirmed}
		>
			{{ remove: 'Remove', reset: 'Forget the host key', trust: 'Trust this key' }[confirm]}
		</Button>
	{/snippet}
</Dialog>
