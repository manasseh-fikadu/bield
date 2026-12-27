<!--
	The app around every page: the sidebar (a drawer on small screens) and the
	sheet the page sits on, under a header with the breadcrumb, the live
	status and search, and the command palette and the toasts. It keeps the
	live stream connected while it's shown.
-->
<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { Dialog } from 'bits-ui';
	import LockKeyhole from '@lucide/svelte/icons/lock-keyhole';
	import MenuIcon from '@lucide/svelte/icons/menu';
	import Search from '@lucide/svelte/icons/search';
	import { afterNavigate } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import { featuresOf, hiddenFeature } from '#lib/features.js';
	import { connect, live } from '#lib/live.svelte.js';
	import { toast } from '#lib/toast.svelte.js';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import Toaster from '#lib/ui/Toaster.svelte';
	import { iconButtonClass } from '#lib/ui/button.js';
	import DemoBanner from './DemoBanner.svelte';
	import DemoOff from './DemoOff.svelte';
	import FeatureOff from './FeatureOff.svelte';
	import LiveIndicator from './LiveIndicator.svelte';
	import Shortcuts from './Shortcuts.svelte';
	import Sidebar from './Sidebar.svelte';
	import Unreachable from './Unreachable.svelte';
	import UpdateBanner from './UpdateBanner.svelte';
	import { header } from './header.svelte.js';
	import { navItemFor } from './nav.js';
	import { checkRole } from './session.js';
	import { restartedOn, upgradeState } from './update.js';

	interface Props {
		children: Snippet;
	}

	let { children }: Props = $props();

	/** Macs say ⌘ for the palette's shortcut, and everything else Ctrl. */
	const modKey = /Mac|iPhone|iPad/.test(navigator.userAgent) ? '⌘' : 'Ctrl';

	let drawerOpen = $state(false);
	let paletteOpen = $state(false);
	/** Most visits don't search, so the palette loads when someone is about to. */
	let Palette = $state.raw<typeof import('./CommandPalette.svelte').default>();
	let loadingPalette = false;
	/** What's typed while the palette loads. */
	let typed = $state('');
	let shortcutsOpen = $state(false);

	const item = $derived(navItemFor(page.route.id ?? ''));
	/** A device's page is named after the device, which only the live data knows. */
	const deviceName = $derived(
		page.route.id === '/devices/[id]'
			? live.snapshot?.devices.find((d) => d.id === page.params.id)?.name
			: undefined
	);
	const title = $derived(
		page.data.title ??
			deviceName ??
			(page.error ? (page.status === 404 ? 'Not found' : 'Error') : item?.label) ??
			live.name
	);
	/** What the breadcrumb says after the page's name, such as the device a page is about. */
	const detail = $derived(header.detail ?? (title !== item?.label ? title : undefined));
	/** The browser tab's title, with the narrowest name first: tabs cut off the end. */
	const tabTitle = $derived([...new Set([detail, title, live.name])].filter(Boolean).join(' · '));

	/**
	 * The pages drawn edge to edge on the sheet, in sections split by lines,
	 * as the Paper redesign has them. The rest sit in cards with room around.
	 */
	const flushRoutes = new Set(['/', '/devices/[id]', '/docker', '/files']);
	const flush = $derived(page.route.id !== null && flushRoutes.has(page.route.id) && !page.error);

	const admin = $derived(isAdmin(page.data.me));
	/** The page is for admins, and the caller isn't one. */
	const forbidden = $derived(item?.adminOnly === true && !admin);
	/** The feature an admin hid, if this is a page of it. */
	const hidden = $derived(hiddenFeature(page.route.id ?? '', featuresOf(live.snapshot)));
	/** What a demo doesn't have, if this is the page for it. */
	const demoOff = $derived(
		live.demo
			? ({ '/terminal': 'Terminals', '/files': 'Files' } as const)[item?.href as never]
			: undefined
	);

	/**
	 * After Bield restarts on another version, as after an upgrade, this tab
	 * still runs the old version's app until it reloads.
	 */
	const hubVersion = $derived(live.snapshot?.hub.version);
	let seenVersion: string | undefined;
	let stale = $state(false);
	const upgrade = $derived(live.snapshot?.hub.upgrade);
	/** Bield is away because it's upgrading, which the banner says better than Unreachable. */
	const upgrading = $derived(
		upgrade !== undefined && upgradeState(upgrade, hubVersion ?? '') === 'running'
	);
	$effect(() => {
		const now = restartedOn(seenVersion, hubVersion);
		if (now) {
			stale = true;
		}
		// The banner tells admins about an upgrade, with the same button.
		if (now && !(admin && untrack(() => upgrade)?.to === now)) {
			untrack(() =>
				toast(`Bield is now ${now}. Reload the page to use it.`, 'default', {
					action: { label: 'Reload', run: () => location.reload() },
					duration: 60_000
				})
			);
		}
		seenVersion = hubVersion ?? seenVersion;
	});

	afterNavigate(() => {
		drawerOpen = false;
	});

	async function loadPalette() {
		if (Palette || loadingPalette) {
			return;
		}
		loadingPalette = true;
		try {
			Palette = (await import('./CommandPalette.svelte')).default;
		} catch {
			if (paletteOpen) {
				paletteOpen = false;
				toast('Search didn’t load. Reload the page to try again.', 'error');
			}
		} finally {
			loadingPalette = false;
		}
	}

	function openPalette(open: boolean) {
		typed = '';
		paletteOpen = open;
		void loadPalette();
	}

	function onkeydown(e: KeyboardEvent) {
		if (e.key === 'Meta' || e.key === 'Control') {
			void loadPalette();
		} else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
			e.preventDefault();
			openPalette(!paletteOpen);
		}
	}

	/** Keeps what's typed for the palette while it loads, so it isn't taken for shortcuts. */
	function onkeydowncapture(e: KeyboardEvent) {
		if (!paletteOpen || Palette || e.metaKey || e.ctrlKey || e.altKey) {
			return;
		}
		if (e.key.length === 1) {
			typed += e.key;
		} else if (e.key === 'Backspace') {
			typed = typed.slice(0, -1);
		} else if (e.key === 'Escape') {
			paletteOpen = false;
		}
		e.preventDefault();
		e.stopPropagation();
	}

	$effect(() => connect({ onDrop: checkRole }));
</script>

<svelte:head>
	<title>{tabTitle}</title>
</svelte:head>

<svelte:window {onkeydown} {onkeydowncapture} />

<div class="min-h-dvh">
	<aside class="fixed inset-y-0 left-0 z-30 hidden w-55 bg-canvas lg:block">
		<Sidebar onshortcuts={() => (shortcutsOpen = true)} />
	</aside>

	<Dialog.Root bind:open={drawerOpen}>
		<Dialog.Portal>
			<Dialog.Overlay class="fixed inset-0 z-40 bg-black/70 fade lg:hidden" />
			<Dialog.Content
				class="fixed inset-y-0 left-0 z-40 w-64 border-r border-line bg-canvas transition-[translate] duration-200 ease-entrance outline-none data-[ending-style]:-translate-x-full data-[starting-style]:-translate-x-full lg:hidden"
			>
				<Dialog.Title class="sr-only">Pages</Dialog.Title>
				<Sidebar onshortcuts={() => (shortcutsOpen = true)} />
			</Dialog.Content>
		</Dialog.Portal>
	</Dialog.Root>

	<!--
		On a big screen the page is a sheet with rounded corners. The header
		sticks to the top of the window, over a strip of the canvas, so what
		scrolls under it never shows above the sheet's corners.
	-->
	<div class="lg:pr-2 lg:pb-2 lg:pl-55">
		<div class="sticky top-0 z-20 lg:bg-canvas lg:pt-2">
			<header
				class="flex h-13 items-center gap-4 border-b border-line bg-surface/90 px-4 backdrop-blur-md sm:px-5 lg:rounded-t-[10px] lg:border-x lg:border-t lg:bg-surface lg:backdrop-blur-none"
			>
				<button
					type="button"
					class={[iconButtonClass(), '-ml-1.5 lg:hidden']}
					onclick={() => (drawerOpen = true)}
					aria-label="Open the page list"
				>
					<MenuIcon class="size-4" />
				</button>
				<nav
					class="flex min-w-0 flex-1 items-center gap-2 text-[13px] leading-5"
					aria-label="Breadcrumb"
				>
					{#if detail && item}
						<a
							href={resolve(item.href)}
							class="hidden shrink-0 text-fg-faint transition-colors hover:text-fg-muted sm:inline"
						>
							{item.label}
						</a>
						<span class="hidden text-fg-faint sm:inline" aria-hidden="true">/</span>
						<span class="truncate font-medium text-fg" aria-current="page">{detail}</span>
					{:else}
						<span class="truncate font-medium text-fg" aria-current="page">{title}</span>
					{/if}
				</nav>
				<LiveIndicator />
				<button
					type="button"
					onclick={() => openPalette(true)}
					onpointerenter={loadPalette}
					onfocus={loadPalette}
					class="flex h-7.5 shrink-0 items-center gap-2 rounded-md border border-line-strong pr-1.5 pl-2.5 text-[13px] leading-5 text-fg-faint transition-colors hover:border-line-heavy hover:text-fg-muted max-sm:w-7.5 max-sm:justify-center max-sm:px-0 sm:w-52"
					aria-label="Search pages and devices"
					aria-keyshortcuts="Meta+K Control+K"
				>
					<Search class="size-3.5 shrink-0" strokeWidth={2} />
					<span class="hidden flex-1 text-left sm:inline">Search</span>
					<span
						class="hidden rounded-[4px] bg-raised px-1.25 py-0.5 font-mono text-[11px] leading-3.5 sm:inline"
						aria-hidden="true"
					>
						{modKey === '⌘' ? '⌘K' : 'Ctrl K'}
					</span>
				</button>
			</header>
		</div>
		{#if !upgrading}
			<Unreachable class="border-b sm:px-6 lg:border-x lg:border-x-line" />
		{/if}
		{#if live.demo}
			<DemoBanner />
		{/if}
		{#if live.snapshot}
			<UpdateBanner
				hub={live.snapshot.hub}
				{admin}
				connected={live.connection !== 'reconnecting'}
				{stale}
			/>
		{/if}
		<main
			class={[
				'min-h-[calc(100dvh-3.25rem)] bg-surface max-lg:pb-[env(safe-area-inset-bottom)] lg:min-h-[calc(100dvh-4.25rem)] lg:rounded-b-[10px] lg:border-x lg:border-b lg:border-line',
				!flush && 'px-4 py-6 sm:px-6 lg:py-8'
			]}
		>
			<div class={[!flush && 'mx-auto max-w-[1400px]']}>
				{#if forbidden}
					<EmptyState title="Only admins can open {title}" icon={LockKeyhole}>
						An admin can make you one with <code class="font-mono text-fg-muted">
							bield admin add
						</code>.
					</EmptyState>
				{:else if hidden}
					<FeatureOff feature={hidden} />
				{:else if demoOff}
					<DemoOff what={demoOff} />
				{:else}
					{@render children()}
				{/if}
			</div>
		</main>
	</div>

	{#if Palette}
		<Palette bind:open={paletteOpen} {typed} onshortcuts={() => (shortcutsOpen = true)} />
	{/if}
	<Shortcuts bind:open={shortcutsOpen} mod={modKey} />
	<Toaster />
</div>
