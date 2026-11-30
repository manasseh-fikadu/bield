<script lang="ts">
	import ClipboardPaste from '@lucide/svelte/icons/clipboard-paste';
	import Keyboard from '@lucide/svelte/icons/keyboard';
	import Maximize from '@lucide/svelte/icons/maximize';
	import Minimize from '@lucide/svelte/icons/minimize';
	import Monitor from '@lucide/svelte/icons/monitor';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Unplug from '@lucide/svelte/icons/unplug';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { extraKeys, type DesktopStatus } from '#lib/desktop.js';
	import DesktopView from '#lib/desktop/DesktopView.svelte';
	import { live } from '#lib/live.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import PageHeader from '#lib/ui/PageHeader.svelte';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import Textarea from '#lib/ui/Textarea.svelte';

	const deviceId = $derived(page.url.searchParams.get('device'));
	const device = $derived(live.snapshot?.devices.find((d) => d.id === deviceId));
	const devicePage = $derived(
		deviceId ? `${resolve('/devices/[id]', { id: deviceId })}#desktop` : resolve('/devices')
	);

	let view = $state<DesktopView>();
	let status = $state<DesktopStatus>({ state: 'connecting' });
	let fit = $state<'fit' | 'actual'>('fit');

	let pasteOpen = $state(false);
	let pasteText = $state('');

	/** The part of the page that goes full screen: the toolbar and the screen. */
	let frame = $state<HTMLElement>();
	let full = $state(false);
	let height = $state(520);

	$effect(() => {
		const el = frame;
		if (!el) {
			return;
		}
		const measure = () => {
			height = Math.max(
				320,
				window.innerHeight - el.getBoundingClientRect().top - window.scrollY - 24
			);
		};
		const onfull = () => {
			full = document.fullscreenElement === el;
			measure();
		};
		measure();
		window.addEventListener('resize', measure);
		document.addEventListener('fullscreenchange', onfull);
		return () => {
			window.removeEventListener('resize', measure);
			document.removeEventListener('fullscreenchange', onfull);
		};
	});

	async function toggleFull() {
		if (document.fullscreenElement) {
			await document.exitFullscreen();
		} else {
			await frame?.requestFullscreen().catch(() => {});
		}
	}

	function sendPaste(how: 'clipboard' | 'type') {
		if (how === 'clipboard') {
			view?.paste(pasteText);
		} else {
			view?.type(pasteText);
		}
		pasteOpen = false;
		pasteText = '';
	}

	const dot = $derived(
		status.state === 'open' ? 'online' : status.state === 'connecting' ? 'unknown' : 'offline'
	);
	const open = $derived(status.state === 'open');
</script>

{#snippet refreshIcon()}<RefreshCw class="size-3.5" />{/snippet}

<AdminOnly>
	<PageHeader
		title={device ? `Desktop of ${device.name}` : 'Desktop'}
		description="The screen of the desktop someone is logged in to, through x11vnc over SSH."
	>
		{#snippet actions()}
			<a href={devicePage} class="text-[13px] text-fg-muted underline-offset-4 hover:underline">
				{device ? `Back to ${device.name}` : 'Devices'}
			</a>
		{/snippet}
	</PageHeader>

	{#if !live.snapshot}
		<Skeleton class="h-96 rounded-xl" />
	{:else if !deviceId || !device}
		<Card>
			<EmptyState title="No such device" icon={Monitor}>
				Open a desktop from its device's page.
			</EmptyState>
		</Card>
	{:else}
		<section
			bind:this={frame}
			class="flex flex-col overflow-hidden card bg-surface"
			style:height={full ? '100%' : `${height}px`}
		>
			<div class="flex flex-wrap items-center gap-2 border-b border-line bg-canvas/40 px-2 py-1.5">
				<span class="mr-auto flex min-w-0 items-center gap-2 px-1 text-[13px] text-fg-muted">
					<StatusDot status={dot} />
					<span class="truncate">{device.name}</span>
				</span>
				<Segmented
					label="Size"
					bind:value={fit}
					options={[
						{ value: 'fit', label: 'Fit' },
						{ value: 'actual', label: '1:1' }
					]}
				/>
				<Button size="sm" variant="ghost" disabled={!open} onclick={() => (pasteOpen = true)}>
					<ClipboardPaste class="size-3.5" />
					<span class="max-sm:sr-only">Paste</span>
				</Button>
				<Button size="sm" variant="ghost" disabled={!open} onclick={() => view?.ctrlAltDel()}>
					Ctrl+Alt+Del
				</Button>
				<Button size="sm" variant="ghost" disabled={!open} onclick={() => view?.showKeyboard()}>
					<Keyboard class="size-3.5" />
					<span class="max-sm:sr-only">Keyboard</span>
				</Button>
				<Button size="sm" variant="ghost" onclick={toggleFull}>
					{#if full}<Minimize class="size-3.5" />{:else}<Maximize class="size-3.5" />{/if}
					<span class="max-sm:sr-only">{full ? 'Exit full screen' : 'Full screen'}</span>
				</Button>
				<Button size="sm" variant="ghost" disabled={!open} onclick={() => view?.disconnect()}>
					<Unplug class="size-3.5" />
					<span class="max-sm:sr-only">Disconnect</span>
				</Button>
			</div>

			<div class="relative min-h-0 flex-1 bg-canvas">
				<DesktopView
					bind:this={view}
					deviceId={device.id}
					scale={fit === 'fit'}
					onstatus={(s) => (status = s)}
				/>
				{#if status.state !== 'open'}
					<div
						class="absolute inset-0 z-10 flex items-center justify-center bg-canvas/85 p-6"
						role="status"
					>
						<div class="max-w-md space-y-3 text-center">
							{#if status.state === 'connecting'}
								<p class="flex items-center justify-center gap-2 text-[13px] text-fg-muted">
									<span
										class="size-3.5 animate-spin rounded-full border-2 border-current border-t-transparent"
										aria-hidden="true"
									></span>
									Starting x11vnc on {device.name}…
								</p>
							{:else}
								<p
									class={[
										'text-[13px]',
										status.state === 'failed' ? 'text-red-fg' : 'text-fg-muted'
									]}
								>
									{status.message}
								</p>
								<div class="flex justify-center gap-2">
									<Button size="sm" icon={refreshIcon} onclick={() => view?.reconnect()}>
										Reconnect
									</Button>
									<a
										href={devicePage}
										class="inline-flex items-center px-2 text-[13px] text-fg-muted hover:text-fg"
									>
										Device page
									</a>
								</div>
							{/if}
						</div>
					</div>
				{/if}
			</div>

			<div class="flex gap-1 overflow-x-auto border-t border-line bg-canvas/40 p-1.5 md:hidden">
				{#each extraKeys as k (k.label)}
					<button
						type="button"
						class="h-8 min-w-10 shrink-0 rounded-md border border-line-strong bg-surface px-2 font-mono text-[12px] text-fg-muted active:bg-hover disabled:opacity-50"
						disabled={!open}
						onpointerdown={(e) => e.preventDefault()}
						onclick={() => view?.key(k.keysym)}
					>
						{k.label}
					</button>
				{/each}
			</div>
		</section>
	{/if}

	{#snippet fallback()}
		<PageHeader title="Desktop" />
		<Card>
			<EmptyState title="Only admins can open desktops" icon={Monitor} />
		</Card>
	{/snippet}
</AdminOnly>

<Dialog
	bind:open={pasteOpen}
	title="Paste on {device?.name ?? 'the desktop'}"
	description="Put text on the desktop's clipboard, then paste it there with Ctrl+V. Or type it, for apps that don't read the clipboard."
>
	<Textarea bind:value={pasteText} rows={5} aria-label="Text to paste" />
	{#snippet footer()}
		<Button variant="ghost" disabled={!pasteText} onclick={() => sendPaste('type')}>Type it</Button>
		<Button variant="primary" disabled={!pasteText} onclick={() => sendPaste('clipboard')}>
			Send to clipboard
		</Button>
	{/snippet}
</Dialog>
