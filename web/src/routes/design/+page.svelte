<script lang="ts">
	import type { ComponentProps } from 'svelte';
	import Inbox from '@lucide/svelte/icons/inbox';
	import Pencil from '@lucide/svelte/icons/pencil';
	import Plus from '@lucide/svelte/icons/plus';
	import RefreshCw from '@lucide/svelte/icons/refresh-cw';
	import Trash2 from '@lucide/svelte/icons/trash-2';
	import { mutate } from '#lib/api/client.js';
	import type { AgentRollout, HubPrevious, HubUpdate, HubUpgrade, Thread } from '#lib/api/types.js';
	import AreaChart from '#lib/charts/AreaChart.svelte';
	import Sparkline from '#lib/charts/Sparkline.svelte';
	import UptimeBars from '#lib/charts/UptimeBars.svelte';
	import type { Point } from '#lib/charts/path.js';
	import { uptimeBars } from '#lib/checks.js';
	import AgentRollouts from '#lib/devices/AgentRollouts.svelte';
	import GoBack from '#lib/shell/GoBack.svelte';
	import UpdateBanner from '#lib/shell/UpdateBanner.svelte';
	import UpgradeProgress from '#lib/shell/UpgradeProgress.svelte';
	import ThreadRow from '#lib/threads/ThreadRow.svelte';
	import type { Status, Tone } from '#lib/status.js';
	import { toast } from '#lib/toast.svelte.js';
	import Badge from '#lib/ui/Badge.svelte';
	import Button from '#lib/ui/Button.svelte';
	import Card from '#lib/ui/Card.svelte';
	import CodeLine from '#lib/ui/CodeLine.svelte';
	import DataRow from '#lib/ui/DataRow.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
	import Field from '#lib/ui/Field.svelte';
	import IconButton from '#lib/ui/IconButton.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Kbd from '#lib/ui/Kbd.svelte';
	import Menu from '#lib/ui/Menu.svelte';
	import MenuItem from '#lib/ui/MenuItem.svelte';
	import MenuSeparator from '#lib/ui/MenuSeparator.svelte';
	import Meter from '#lib/ui/Meter.svelte';
	import PageHeader from '#lib/ui/PageHeader.svelte';
	import Segmented from '#lib/ui/Segmented.svelte';
	import Select from '#lib/ui/Select.svelte';
	import ShareBar from '#lib/ui/ShareBar.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';
	import StatusDot from '#lib/ui/StatusDot.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import TabPanel from '#lib/ui/TabPanel.svelte';
	import Tabs from '#lib/ui/Tabs.svelte';
	import Textarea from '#lib/ui/Textarea.svelte';
	import Tooltip from '#lib/ui/Tooltip.svelte';
	import { buttonClass } from '#lib/ui/button.js';

	const statuses: Status[] = ['online', 'attention', 'offline', 'unknown'];
	const tones: Tone[] = ['green', 'amber', 'red', 'blue', 'purple', 'gray'];

	// An hour of made-up CPU and memory, a point a minute, with a gap where
	// the agent was quiet but for one reading.
	const now = Math.floor(Date.now() / 60_000) * 60_000;
	const minutes = Array.from({ length: 60 }, (_, i) => i);
	const quiet = (i: number) => i >= 37 && i < 44 && i !== 40;
	const cpu: Point[] = minutes.map((i) => ({
		ts: now - (59 - i) * 60_000,
		v: quiet(i) ? null : 22 + 14 * Math.sin(i / 6) + 6 * Math.sin(i / 1.7)
	}));
	const memory: Point[] = minutes.map((i) => ({
		ts: now - (59 - i) * 60_000,
		v: quiet(i) ? null : 48 + 4 * Math.sin(i / 11)
	}));

	// A made-up day of a check's uptime, an hour a point, with one bad hour,
	// one worse and two with no results.
	const uptime: Point[] = Array.from({ length: 24 }, (_, i) => ({
		ts: now - (24 - i) * 3_600_000,
		v: i < 2 ? null : i === 12 ? 85 : i === 19 ? 20 : 100
	}));
	const dayBars = uptimeBars(
		now - 86_400_000,
		now,
		uptime,
		uptime.map(() => 1),
		24
	);

	const minutesAgo = (m: number) => new Date(now - m * 60_000).toISOString();
	const release: HubUpdate = {
		version: 'v0.10.0',
		url: 'https://github.com/manasseh-fikadu/bield/releases/tag/v0.10.0',
		install: 'service'
	};
	const upgrade: HubUpgrade = {
		from: 'v0.9.0',
		to: 'v0.10.0',
		step: 'backup',
		startedAt: minutesAgo(1),
		updatedAt: minutesAgo(1)
	};
	const previous: HubPrevious = {
		version: 'v0.9.0',
		upgradedAt: minutesAgo(180),
		losesData: true
	};
	const error = 'open /var/lib/bield/bield.db: migration 0033_smaller_metrics.sql: disk I/O error';
	// Each upgrade starts at another time, so hiding one leaves the others.
	const hubs: ComponentProps<typeof UpdateBanner>['hub'][] = [
		{ version: 'v0.9.0', update: release },
		{ version: 'v0.9.0', update: { ...release, install: 'docker' } },
		{ version: 'v0.9.0', update: { ...release, install: 'manual' } },
		{ version: 'v0.9.0', update: release, upgrade },
		{
			version: 'v0.10.0',
			upgrade: { ...upgrade, step: 'done', startedAt: minutesAgo(181) },
			previous
		},
		{
			version: 'v0.9.0',
			update: release,
			upgrade: { ...upgrade, step: 'failed', startedAt: minutesAgo(20), error: 'no space left' }
		},
		{
			version: 'v0.9.0',
			update: release,
			upgrade: { ...upgrade, step: 'reverted', startedAt: minutesAgo(30), error }
		},
		{
			version: 'v0.9.0',
			upgrade: {
				...upgrade,
				rollback: true,
				from: 'v0.10.0',
				to: 'v0.9.0',
				step: 'done',
				startedAt: minutesAgo(40)
			}
		}
	];

	const machine = (name: string, more: Partial<AgentRollout['machines'][number]>) => ({
		id: name,
		name,
		state: 'waiting' as const,
		from: '1.8.1',
		to: '1.9.1',
		...more
	});
	const rollouts: AgentRollout[] = [
		{
			action: 'update',
			by: 'alex@example.com',
			startedAt: minutesAgo(1),
			running: true,
			machines: [
				machine('NAS', { state: 'done' }),
				machine('Raspberry Pi', { state: 'running' }),
				machine('Desktop', {}),
				machine('Work laptop', { state: 'offline' })
			]
		},
		{
			action: 'update',
			by: 'alex@example.com',
			startedAt: minutesAgo(20),
			running: false,
			halted: true,
			machines: [
				machine('NAS', {
					state: 'failed',
					error: "The heartbeat failed, so version 1.8.1 is back.\ncurl: (7) Couldn't connect"
				}),
				machine('Raspberry Pi', { state: 'skipped' })
			]
		}
	];

	// Threads in each state: one quiet for a quarter of an hour, one as a
	// viewer sees it, and one whose machine stopped reporting.
	const thread: Thread = {
		deviceId: 'd1',
		id: '7c1a3f20-5b8e-4d21',
		tool: 'claude',
		state: 'waiting',
		startedAt: minutesAgo(50),
		lastActivityAt: minutesAgo(3),
		stale: false,
		title: 'Fix flaky login test',
		project: 'bield',
		tmux: 'main:1.0'
	};
	const threads: Thread[] = [
		thread,
		{
			...thread,
			id: 'a1',
			tool: 'codex',
			state: 'working',
			title: 'Add retries',
			lastActivityAt: minutesAgo(0)
		},
		{
			...thread,
			id: 'a2',
			tool: 'opencode',
			state: 'working',
			title: 'Speed up resize',
			tmux: undefined,
			lastActivityAt: minutesAgo(15)
		},
		{
			...thread,
			id: 'a3',
			tool: 'pi',
			state: 'idle',
			title: 'pi · 019c2b13',
			project: '',
			tmux: undefined
		},
		{
			...thread,
			id: 'a4',
			state: 'working',
			title: 'Review the plan',
			stale: true,
			lastActivityAt: minutesAgo(8)
		}
	];

	let name = $state('');
	let kind = $state('');
	let span = $state('24h');
	let notes = $state('');
	let alerts = $state(true);
	let range = $state('24h');
	let dialogOpen = $state(false);
	let tab = $state('cpu');
	let saving = $state(false);
	let picked: number | null = $state(null);

	async function failingWrite() {
		saving = true;
		try {
			await mutate('POST', 'design/nothing-here');
		} catch {
			// mutate showed the error as a toast.
		} finally {
			saving = false;
		}
	}
</script>

<PageHeader
	title="Design system"
	description="Every component, for working on them. Only make dev serves this page."
>
	{#snippet actions()}
		<Button variant="primary" onclick={() => toast('Saved')}>
			{#snippet icon()}<Plus class="size-3.5" />{/snippet}
			Primary action
		</Button>
	{/snippet}
</PageHeader>

<div class="grid gap-4 xl:grid-cols-2">
	<Card
		title="Buttons"
		description="Four variants in three sizes, a loading state, and icon buttons."
	>
		<div class="space-y-3 p-4">
			{#each ['md', 'sm', 'xs'] as const as size (size)}
				<div class="flex flex-wrap items-center gap-2">
					<Button variant="primary" {size}>Primary</Button>
					<Button {size}>Secondary</Button>
					<Button variant="ghost" {size}>Ghost</Button>
					<Button variant="danger" {size}>Danger</Button>
				</div>
			{/each}
			<div class="flex flex-wrap items-center gap-2">
				<Button loading>Saving</Button>
				<Button disabled>Disabled</Button>
				<a href="/" class={buttonClass('secondary', 'sm')}>A link</a>
				<IconButton label="Refresh"><RefreshCw class="size-4" /></IconButton>
				<IconButton label="Edit" size="sm"><Pencil class="size-3.5" /></IconButton>
			</div>
		</div>
	</Card>

	<Card title="Status" description="Lamps and badges.">
		<div class="space-y-4 p-4">
			<div class="flex flex-wrap items-center gap-4">
				{#each statuses as s (s)}
					<span class="inline-flex items-center gap-2 text-[13px]">
						<StatusDot status={s} />
						{s}
					</span>
				{/each}
			</div>
			<div class="flex flex-wrap items-center gap-4 text-[13px]">
				<span class="inline-flex items-center gap-2">
					<StatusDot status="offline" quiet /> offline, quiet
				</span>
				<span class="inline-flex items-center gap-2">
					<StatusDot status="attention" breathe /> breathing
				</span>
				<span class="inline-flex items-center gap-2">
					<StatusDot status="offline" filled /> filled
				</span>
			</div>
			<div class="flex flex-wrap gap-2">
				{#each tones as tone (tone)}
					<Badge {tone}>{tone}</Badge>
				{/each}
			</div>
		</div>
	</Card>

	<Card title="Inputs">
		<div class="space-y-4 p-4">
			<Field label="Display name" hint="Shown in place of the hostname.">
				<Input bind:value={name} placeholder="MacBook Pro" />
			</Field>
			<Field label="Type">
				<Select bind:value={kind}>
					<option value="">Detect automatically</option>
					<option value="laptop">Laptop</option>
					<option value="server">Server</option>
				</Select>
			</Field>
			<Field label="Small, for a card's header">
				<Select size="sm" bind:value={span}>
					<option value="24h">24h</option>
					<option value="7d">7 days</option>
					<option value="30d">30 days</option>
				</Select>
			</Field>
			<Field label="Notes">
				<Textarea bind:value={notes} placeholder="Where it lives, what runs on it…" />
			</Field>
			<div class="flex flex-wrap items-center gap-4">
				<Switch bind:checked={alerts} label="Alert when offline" />
				<Segmented
					bind:value={range}
					label="Time range"
					options={['1h', '6h', '24h', '7d'].map((r) => ({ value: r, label: r }))}
				/>
			</div>
			<CodeLine command="bield admin add-viewer bob@example.com" />
			<p class="text-[13px] text-fg-subtle">
				Keys: <Kbd>⌘</Kbd>
				<Kbd>K</Kbd> opens the palette, <Kbd>esc</Kbd> closes it.
			</p>
		</div>
	</Card>

	<Card title="Overlays" description="Dialog, menu, tooltip and toasts.">
		<div class="flex flex-wrap items-center gap-2 p-4">
			<Dialog
				bind:open={dialogOpen}
				title="Edit device"
				description="Change how this device shows up in Bield."
			>
				{#snippet trigger({ props })}
					<Button {...props}>Open dialog</Button>
				{/snippet}
				<Field label="Display name">
					<Input bind:value={name} placeholder="MacBook Pro" />
				</Field>
				{#snippet footer()}
					<Button variant="ghost" onclick={() => (dialogOpen = false)}>Cancel</Button>
					<Button
						variant="primary"
						onclick={() => {
							dialogOpen = false;
							toast('Device updated');
						}}
					>
						Save
					</Button>
				{/snippet}
			</Dialog>
			<Menu align="start">
				{#snippet trigger({ props })}
					<Button {...props}>Open menu</Button>
				{/snippet}
				<MenuItem icon={Pencil} onSelect={() => toast('Edit')}>Edit</MenuItem>
				<MenuItem icon={RefreshCw} onSelect={() => toast('Restarted')}>Restart</MenuItem>
				<MenuSeparator />
				<MenuItem icon={Trash2} danger onSelect={() => toast('Removed')}>Remove</MenuItem>
			</Menu>
			<Tooltip content="A tooltip">
				{#snippet trigger({ props })}
					<Button {...props} variant="ghost">Hover me</Button>
				{/snippet}
			</Tooltip>
			<Button onclick={() => toast('Check saved')}>Toast</Button>
			<Button loading={saving} onclick={failingWrite}>Failing request</Button>
		</div>
	</Card>

	<Card title="Charts" class="xl:col-span-2">
		<div class="p-4">
			<Tabs
				bind:value={tab}
				tabs={[
					{ value: 'cpu', label: 'CPU and memory' },
					{ value: 'small', label: 'Sparklines, bars and rings', count: 4 }
				]}
			>
				<TabPanel value="cpu">
					<AreaChart
						label="CPU and memory over the last hour"
						series={[
							{ key: 'cpu', label: 'CPU', color: 'var(--color-blue-fg)', points: cpu },
							{ key: 'mem', label: 'Memory', color: 'var(--color-purple-fg)', points: memory }
						]}
						yMax={100}
						format={(v) => `${v.toFixed(0)}%`}
						onSelect={(ts) => (picked = ts)}
						fill={false}
					/>
					<p class="mt-2 text-[12px] text-fg-subtle">
						{picked === null
							? 'Click the chart, or focus it and press Enter, to pick a time.'
							: `Picked ${new Date(picked).toLocaleTimeString()}.`}
					</p>
				</TabPanel>
				<TabPanel value="small">
					<div class="grid gap-6 sm:grid-cols-[1fr_auto]">
						<div class="space-y-4">
							<Sparkline values={cpu.map((p) => p.v)} />
							<Sparkline
								values={memory.map((p) => p.v)}
								color="var(--color-purple-fg)"
								fill={false}
							/>
							<UptimeBars bars={dayBars} label="Uptime over the last day" class="w-56" />
						</div>
					</div>
				</TabPanel>
			</Tabs>
		</div>
	</Card>

	<Card title="Facts and meters" description="Rows in a card's list, and how full something is.">
		<dl>
			<DataRow label="Tailnet IP" copy="100.64.0.2">100.64.0.2</DataRow>
			<DataRow label="Path">direct</DataRow>
		</dl>
		<div class="space-y-3 p-4">
			{#each [42, 86, 97, null] as value, i (i)}
				<Meter {value} warn={85} crit={95} />
			{/each}
		</div>
	</Card>

	<Card
		title="Parts of a whole"
		description="A bar split by value, with a key that says what each part is worth."
	>
		<div class="space-y-6 p-4">
			<ShareBar
				label="Cost by type"
				segments={[
					{ key: 'input', label: 'Input', value: 107.04, color: '#3987e5', text: '$107.04' },
					{ key: 'read', label: 'Cache read', value: 1748.72, color: '#9085e9', text: '$1,748.72' },
					{ key: 'write', label: 'Cache write', value: 754.02, color: '#c98500', text: '$754.02' },
					{ key: 'out', label: 'Output', value: 636.59, color: '#d55181', text: '$636.59' }
				]}
			/>
			<ShareBar
				label="Cost by speed"
				segments={[
					{
						key: 'standard',
						label: 'Standard',
						value: 3231.29,
						color: '#7d8085',
						text: '$3,231.29'
					},
					{ key: 'fast', label: 'Fast', value: 15.08, color: '#f5b544', text: '$15.08' }
				]}
			/>
		</div>
	</Card>

	<Card
		title="Upgrading Bield"
		description="A newer release for each way Bield is installed, an upgrade under way, the ways it can end, and what shows while Bield restarts and updates its database. Hiding one hides it until local storage is cleared."
		class="xl:col-span-2"
	>
		<div class="space-y-3 p-4">
			{#each hubs as hub, i (i)}
				<UpdateBanner {hub} admin connected />
			{/each}
			<UpgradeProgress
				upgrade={{ ...upgrade, step: 'start' }}
				connected={false}
				startup={{
					label: 'Converting the history of metrics',
					done: 2,
					total: 5,
					startedAt: minutesAgo(1)
				}}
			/>
			<UpgradeProgress
				upgrade={{ ...upgrade, rollback: true, from: 'v0.10.0', to: 'v0.9.0', step: 'install' }}
				connected={false}
				startup={null}
			/>
			<GoBack {previous} current="v0.10.0" />
			<GoBack previous={{ ...previous, losesData: false }} current="v0.10.0" />
		</div>
	</Card>

	<Card
		title="Updating many agents"
		description="How far Bield is with the machines an admin picked, and one that stopped at the first."
		class="xl:col-span-2"
	>
		{#each rollouts as rollout (rollout.startedAt)}
			<AgentRollouts devices={[]} {rollout} />
		{/each}
	</Card>

	<Card title="Threads" description="Live sessions of coding tools, as rows in a machine's card.">
		<ul class="divide-y divide-line">
			{#each threads as t (t.id)}
				<ThreadRow thread={t} seenAt={minutesAgo(6)} {now} />
			{/each}
		</ul>
	</Card>

	<Card title="Loading and empty">
		<div class="space-y-2 p-4">
			<Skeleton class="h-6 w-40" />
			<Skeleton class="h-4 w-72" />
			<Skeleton class="h-24 rounded-xl" />
		</div>
	</Card>

	<Card>
		<EmptyState title="No containers" icon={Inbox}>
			Containers on this machine show up here when Docker is running.
		</EmptyState>
	</Card>
</div>
