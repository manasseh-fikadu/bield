<!--
	A device's file systems and how full they are, read with df over SSH.
	Admins can open one to see which folders fill it. For a machine Bield can't
	read, it shows the disks the machine reports, if there's more than one, and
	tells an admin to set up SSH.
-->
<script lang="ts">
	import ChevronRight from '@lucide/svelte/icons/chevron-right';
	import { page } from '$app/state';
	import { isAdmin } from '#lib/access.js';
	import type { Device, DiskFileSystem, DiskOverview } from '#lib/api/types.js';
	import { getDisk } from '#lib/disk/api.js';
	import { usedPercent } from '#lib/disk/disk.js';
	import { bytes, percent } from '#lib/format.js';
	import { live } from '#lib/live.svelte.js';
	import Meter from '#lib/ui/Meter.svelte';
	import { sshReady } from './control.js';
	import DiskPanel from './DiskPanel.svelte';

	interface Props {
		device: Device;
	}

	let { device }: Props = $props();

	let data = $state.raw<DiskOverview | null>(null);
	let open = $state(false);
	let picked = $state('/');

	const deviceId = $derived(device.id);
	const admin = $derived(isAdmin(page.data.me));
	// Only admins get device.ssh, so viewers ask, and see nothing if Bield
	// can't read the machine. A demo has no disks to read, and Bield reads
	// them with sh scripts, which Windows doesn't run.
	const windows = $derived(device.os.toLowerCase() === 'windows');
	const ask = $derived(!live.demo && !windows && (!admin || sshReady(device.ssh)));

	const fileSystems = $derived(data?.fileSystems.length ? data.fileSystems : reported(device));
	/** Whether an admin can open a disk, which takes SSH too. */
	const opens = $derived(admin && !!data?.fileSystems.length);

	$effect(() => {
		const id = deviceId;
		if (!ask) {
			data = null;
			return;
		}
		let current = true;
		async function load() {
			try {
				const d = await getDisk(id);
				if (current) {
					data = d;
				}
			} catch {
				// It keeps what it had, and tries again.
			}
		}
		load();
		const timer = setInterval(load, 60_000);
		return () => {
			current = false;
			clearInterval(timer);
		};
	});

	/** The disks in a device's metrics, or none if it only has the one its Disk tile shows. */
	function reported(d: Device): DiskFileSystem[] {
		const m = d.metrics;
		if (!m?.disks?.length) {
			return [];
		}
		const main = m.disk ? [{ mount: windows ? 'System drive' : '/', ...m.disk }] : [];
		return [...main, ...m.disks].map(({ mount, used, total }) => ({
			mount,
			device: '',
			type: '',
			size: total,
			used,
			free: total - used,
			inodes: 0,
			inodesUsed: 0
		}));
	}

	function show(fs: DiskFileSystem) {
		picked = fs.mount;
		open = true;
	}
</script>

{#snippet row(fs: DiskFileSystem)}
	{@const used = usedPercent(fs.used, fs.size)}
	{@const inodes = fs.inodes > 0 ? usedPercent(fs.inodesUsed, fs.inodes) : null}
	<span class="min-w-0">
		<span class="flex min-w-0 items-baseline gap-2">
			<span class="truncate font-mono text-[13px] leading-5 text-fg" title={fs.mount}>
				{fs.mount}
			</span>
			<span class="shrink-0 text-[12px] leading-5 text-fg-faint">{fs.type}</span>
		</span>
		<Meter value={used} class="mt-1.5" />
	</span>
	<span class="text-right font-mono text-[12px] leading-5 whitespace-nowrap text-fg">
		{percent(used)}
	</span>
	<span
		class="text-right font-mono text-[12px] leading-5 whitespace-nowrap text-fg-muted max-sm:hidden"
	>
		{bytes(fs.used)} / {bytes(fs.size)}
	</span>
	<span class="text-right font-mono text-[12px] leading-5 whitespace-nowrap text-fg-muted">
		{bytes(fs.free)}
	</span>
	<span
		class="text-right font-mono text-[12px] leading-5 whitespace-nowrap text-fg-faint max-sm:hidden"
		title="Inodes used"
	>
		{inodes === null ? '—' : percent(inodes)}
	</span>
	<span class="flex justify-end text-fg-faint">
		{#if opens}<ChevronRight class="size-4" />{/if}
	</span>
{/snippet}

{#if fileSystems.length > 0}
	{@const grid =
		'grid grid-cols-[minmax(0,1fr)_48px_72px_20px] items-center gap-x-3 sm:grid-cols-[minmax(0,1fr)_48px_150px_80px_56px_20px]'}
	<section class="border-t border-line" aria-label="Disks">
		<header class="flex h-12 items-center justify-between px-4 sm:px-6">
			<h2 class="text-[13px] leading-5 font-medium text-fg">Disks</h2>
			{#if opens}
				<span class="text-[12px] leading-4 text-fg-faint">Open one to see what fills it</span>
			{:else if admin && device.ssh && !windows && !live.demo && !sshReady(device.ssh)}
				<span class="text-[12px] leading-4 text-fg-faint">
					<a href="#ssh" class="text-fg-muted underline underline-offset-4 hover:text-fg">
						Set up SSH access
					</a> to see what fills them
				</span>
			{/if}
		</header>
		<div
			class={[grid, 'h-7.5 border-t border-line px-4 text-[12px] leading-4 text-fg-faint sm:px-6']}
		>
			<span>Mount</span>
			<span class="text-right">Used</span>
			<span class="text-right max-sm:hidden">Space</span>
			<span class="text-right">Free</span>
			<span class="text-right max-sm:hidden">Inodes</span>
			<span></span>
		</div>
		{#each fileSystems as fs (fs.mount)}
			{#if opens}
				<button
					type="button"
					class={[
						grid,
						'w-full border-t border-line px-4 py-2 text-left transition-colors hover:bg-raised sm:px-6'
					]}
					onclick={() => show(fs)}
					aria-label="What's using {fs.mount}"
				>
					{@render row(fs)}
				</button>
			{:else}
				<div class={[grid, 'border-t border-line px-4 py-2 sm:px-6']}>
					{@render row(fs)}
				</div>
			{/if}
		{/each}
	</section>
{:else if admin && !windows && !sshReady(device.ssh) && device.ssh}
	<section class="border-t border-line px-4 py-3 sm:px-6" aria-label="Disks">
		<p class="text-[12.5px] text-fg-subtle">
			<span class="font-medium text-fg">Disks</span> · Bield reads a machine's disks over SSH.
			<a href="#ssh" class="text-fg underline underline-offset-4">Set up SSH access</a> to see how full
			they are and which folders fill them.
		</p>
	</section>
{/if}

{#if admin && data}
	<DiskPanel {device} fileSystems={data.fileSystems} bind:open bind:path={picked} />
{/if}
