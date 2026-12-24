<!--
	Which folders fill one of a device's file systems, one level at a time,
	from du over SSH. An admin clicks down from the mount point to the folder
	that grew, and can open any folder in Files. On the file system that holds
	Docker's data, Docker's own share shows too.
-->
<script lang="ts">
	import FolderOpen from '@lucide/svelte/icons/folder-open';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import { resolve } from '$app/paths';
	import type { Device, DiskFileSystem, DiskFolder, DockerDisk } from '#lib/api/types.js';
	import { getDiskUsage } from '#lib/disk/api.js';
	import { childPath, crumbs, fileSystemOf, usedPercent } from '#lib/disk/disk.js';
	import { getDockerOverview } from '#lib/docker/api.js';
	import { featuresOf } from '#lib/features.js';
	import { ago, bytes, percent, plural } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Meter from '#lib/ui/Meter.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';

	interface Props {
		device: Device;
		fileSystems: DiskFileSystem[];
		open: boolean;
		/** The folder to show. */
		path: string;
	}

	let { device, fileSystems, open = $bindable(), path = $bindable() }: Props = $props();

	let data = $state.raw<DiskFolder | null>(null);
	let failed = $state('');
	let scanning = $state(false);
	/** Goes up to scan again, rather than take the scan Bield kept. */
	let fresh = $state(0);
	let dockerDisk = $state.raw<DockerDisk | null>(null);

	const deviceId = $derived(device.id);
	const fs = $derived(fileSystemOf(path, fileSystems));
	const mount = $derived(fs?.mount ?? '/');
	const dockerHere = $derived(
		device.docker && fileSystemOf('/var/lib/docker', fileSystems)?.mount === mount
	);

	$effect(() => {
		if (!open) {
			return;
		}
		const id = deviceId;
		const dir = path;
		const again = fresh > 0;
		let current = true;
		scanning = true;
		failed = '';
		getDiskUsage(id, dir, again)
			.then((d) => {
				if (current) {
					data = d;
				}
			})
			.catch((err: unknown) => {
				if (current) {
					data = null;
					failed = err instanceof Error ? err.message : String(err);
				}
			})
			.finally(() => {
				if (current) {
					scanning = false;
				}
			});
		return () => {
			current = false;
		};
	});

	$effect(() => {
		if (!open || !dockerHere) {
			return;
		}
		const id = deviceId;
		let current = true;
		getDockerOverview(id)
			.then((o) => {
				if (current) {
					dockerDisk = o.disk;
				}
			})
			.catch(() => {
				// The Docker line stays out.
			});
		return () => {
			current = false;
		};
	});

	function go(to: string) {
		fresh = 0;
		path = to;
	}

	/** Whether Files is shown, for the links that open a folder there. */
	const files = $derived(featuresOf(live.snapshot).files);

	function filesHref(dir: string): string {
		return `${resolve('/files')}?device=${encodeURIComponent(deviceId)}&path=${encodeURIComponent(dir)}`;
	}

	const shown = $derived(data && data.path === path ? data : null);
	const biggest = $derived(
		Math.max(shown?.size ?? 0, ...(shown?.folders.map((f) => f.size) ?? [0]))
	);
	const grid = 'grid grid-cols-[minmax(0,1fr)_72px_28px] items-center gap-x-3';
</script>

{#snippet bar(size: number)}
	<span
		class="mt-1.5 block h-1 w-full overflow-hidden rounded-full bg-line-strong/50"
		aria-hidden="true"
	>
		<span
			class="block h-full rounded-full bg-purple-fg transition-[width] duration-500"
			style:width="{biggest > 0 ? Math.max(size > 0 ? 1 : 0, (size / biggest) * 100) : 0}%"
		></span>
	</span>
{/snippet}

<Dialog
	bind:open
	title="What's using {mount} on {device.name}"
	description={fs ? `${bytes(fs.used)} of ${bytes(fs.size)} used, ${bytes(fs.free)} free` : ''}
	width="sm:max-w-2xl"
>
	{#if fs}
		<Meter value={usedPercent(fs.used, fs.size)} class="mb-4" />
	{/if}

	<div class="mb-3 flex flex-wrap items-center justify-between gap-2">
		<nav
			aria-label="Folder"
			class="flex min-w-0 flex-wrap items-center gap-1 font-mono text-[12.5px]"
		>
			{#each crumbs(path, mount) as c, i (c.path)}
				{#if i > 0}<span class="text-fg-faint">/</span>{/if}
				{#if c.path === path}
					<span class="text-fg" aria-current="page">{c.name}</span>
				{:else}
					<button
						type="button"
						class="text-fg-subtle underline-offset-4 hover:text-fg hover:underline"
						onclick={() => go(c.path)}
					>
						{c.name}
					</button>
				{/if}
			{/each}
		</nav>
		<div class="flex items-center gap-2">
			{#if files}
				<a
					href={filesHref(path)}
					class="flex items-center gap-1 text-[12px] text-fg-subtle hover:text-fg"
					title="Open {path} in Files"
				>
					<FolderOpen class="size-3.5" /> Files
				</a>
			{/if}
			<Button size="xs" variant="ghost" disabled={scanning} onclick={() => fresh++}>
				{#snippet icon()}<RefreshCw class={['size-3', scanning && 'animate-spin']} />{/snippet}
				Scan again
			</Button>
		</div>
	</div>

	{#if dockerHere && dockerDisk && path === mount}
		<p class="mb-3 rounded-lg border border-line bg-canvas px-3 py-2 text-[12.5px] text-fg-subtle">
			Docker uses <span class="num text-fg">{bytes(dockerDisk.total)}</span> here: images {bytes(
				dockerDisk.images.size
			)}, containers {bytes(dockerDisk.containers.size)}, volumes {bytes(dockerDisk.volumes.size)},
			build cache {bytes(dockerDisk.buildCache.size)}.
			{#if dockerDisk.images.reclaimable + dockerDisk.buildCache.reclaimable > 0}
				{bytes(dockerDisk.images.reclaimable + dockerDisk.buildCache.reclaimable)} of images and cache
				isn't in use.
			{/if}
		</p>
	{/if}

	{#if !shown && scanning}
		<Skeleton class="h-64" />
		<p class="mt-2 text-[12px] text-fg-faint">
			Running du on {path}. On a big disk that can take up to a minute.
		</p>
	{:else if !shown}
		<p
			class="rounded-lg border border-line bg-canvas px-4 py-8 text-center text-[13px] text-fg-subtle"
		>
			Couldn't size {path}: {failed}
		</p>
	{:else}
		<div class={['overflow-hidden rounded-lg border border-line', scanning && 'opacity-60']}>
			<div class={[grid, 'border-b border-line px-3 py-2 text-[12px] text-fg-subtle']}>
				<span>Folder</span>
				<span class="text-right">Size</span>
				<span class="sr-only">Open in Files</span>
			</div>
			{#each shown.folders as f (f.name)}
				{@const to = childPath(shown.path, f.name)}
				<div class={[grid, 'border-b border-line px-3 py-2 last:border-0 hover:bg-raised']}>
					<button type="button" class="min-w-0 text-left" onclick={() => go(to)}>
						<span class="block truncate font-mono text-[12.5px] text-fg" title={to}>{f.name}</span>
						{@render bar(f.size)}
					</button>
					<span class="text-right num text-[12.5px] text-fg">
						{bytes(f.size)}
						{#if shown.size > 0}
							<span class="block text-[11px] text-fg-faint">
								{percent(usedPercent(f.size, shown.size))}
							</span>
						{/if}
					</span>
					{#if files}
						<a
							href={filesHref(to)}
							class="flex justify-end text-fg-faint hover:text-fg"
							title="Open {to} in Files"
							aria-label="Open {to} in Files"
						>
							<FolderOpen class="size-3.5" />
						</a>
					{:else}
						<span></span>
					{/if}
				</div>
			{/each}
			{#if !shown.partial && shown.files > 0}
				<div class={[grid, 'px-3 py-2']}>
					<span class="min-w-0">
						<span class="block text-[12.5px] text-fg-subtle">Files in {shown.path}</span>
						{@render bar(shown.files)}
					</span>
					<span class="text-right num text-[12.5px] text-fg-subtle">{bytes(shown.files)}</span>
					<span></span>
				</div>
			{/if}
			{#if shown.folders.length === 0 && shown.files === 0}
				<p class="px-3 py-6 text-center text-[13px] text-fg-subtle">This folder is empty.</p>
			{/if}
		</div>
		<div class="mt-2 space-y-1 text-[12px] text-fg-faint">
			<p>
				{shown.partial ? 'Partly scanned' : `${bytes(shown.size)} in all`} · scanned {ago(
					shown.scannedAt
				)} in {(shown.took / 1000).toFixed(1)}s{shown.sudo ? ' with sudo' : ''}. Only this file
				system: other disks mounted under it are left out.
			</p>
			{#if shown.partial}
				<p class="text-amber-fg">
					du ran out of time, so these are the folders it finished. Open a folder to size it on its
					own.
				</p>
			{/if}
			{#if shown.unreadable > 0}
				<p class="text-amber-fg">
					du couldn't read {plural(shown.unreadable, 'folder')}, so they count as empty. Bield's SSH
					user isn't root and can't use sudo without a password.
				</p>
			{/if}
		</div>
	{/if}
</Dialog>
