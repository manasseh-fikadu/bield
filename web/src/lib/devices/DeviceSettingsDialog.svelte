<!--
	Where admins change a device's display name, kind, alerts, its own alert
	thresholds, the extra ports for its model runners, the port of its
	node_exporter and notes.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import { putDeviceSettings } from '#lib/api/client.js';
	import type { Device, DeviceKind, DeviceSettings } from '#lib/api/types.js';
	import { deviceKinds, kindLabel, relayedByDefault } from '#lib/device.js';
	import { plural } from '#lib/format.js';
	import Button from '#lib/ui/Button.svelte';
	import Dialog from '#lib/ui/Dialog.svelte';
	import Field from '#lib/ui/Field.svelte';
	import Input from '#lib/ui/Input.svelte';
	import Select from '#lib/ui/Select.svelte';
	import Switch from '#lib/ui/Switch.svelte';
	import Textarea from '#lib/ui/Textarea.svelte';
	import { live } from '#lib/live.svelte.js';
	import NumberInput from '#lib/settings/NumberInput.svelte';
	import { parseExporterPort, takesExporter } from './exporter.js';
	import { agentIgnoresPorts, parsePorts, runnerPortsSince } from './runnerPorts.js';
	import { draftOf, thresholdsOf, thresholdsProblem } from './thresholds.js';

	interface Props {
		device: Device;
		open?: boolean;
	}

	let { device, open = $bindable(false) }: Props = $props();

	const id = $props.id();

	// The form starts from the device's settings each time the dialog opens,
	// and stays put while it's open, even as new snapshots come, and while it
	// fades out.
	let opened: DeviceSettings | null = null;
	// The device's kind when the dialog opened.
	let openedKind: DeviceKind = 'other';
	const settings = $derived.by(() => {
		if (open) {
			// A copy, so that opening again starts afresh even if no new
			// snapshot came in between.
			opened = { ...untrack(() => device.settings) };
			openedKind = untrack(() => device.kind);
		}
		return opened;
	});
	let name = $derived(settings?.displayName ?? '');
	let kind: DeviceKind | '' = $derived(settings?.kind ?? '');
	let alertOffline = $derived(settings?.alertOffline ?? true);
	let alertPings = $derived(settings?.alertPings ?? true);
	// A relay alert that isn't the default for the device's kind was set by
	// an admin, and stays. One that is follows the type picked here.
	let alertRelayed = $derived(
		settings && settings.alertRelayed !== relayedByDefault(openedKind)
			? settings.alertRelayed
			: relayedByDefault(kind || openedKind)
	);
	let notes = $derived(settings?.notes ?? '');
	let ports = $derived(settings?.runnerPorts?.join(', ') ?? '');
	const runnerPorts = $derived(parsePorts(ports));
	let exporter = $derived(settings?.exporterPort ? String(settings.exporterPort) : '');
	const exporterPort = $derived(parseExporterPort(exporter));
	// A threshold that is NaN, an empty field, is the setting's.
	let diskWarn = $derived(draftOf(settings?.thresholds).diskWarn);
	let diskCritical = $derived(draftOf(settings?.thresholds).diskCritical);
	let memoryWarn = $derived(draftOf(settings?.thresholds).memoryWarn);
	let cpuWarn = $derived(draftOf(settings?.thresholds).cpuWarn);
	let offlineAfter = $derived(draftOf(settings?.thresholds).offlineMinutes);
	const own = $derived({
		diskWarn,
		diskCritical,
		memoryWarn,
		cpuWarn,
		offlineMinutes: offlineAfter
	});
	let saving = $state(false);

	const global = $derived(live.snapshot?.hub.thresholds);
	const problem = $derived(thresholdsProblem(own));
	/** How long the device can be offline before the alert, by its own threshold or the setting's. */
	const offlineMinutes = $derived(
		Number.isNaN(own.offlineMinutes) ? global?.offlineMinutes : own.offlineMinutes
	);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		saving = true;
		try {
			await putDeviceSettings(device.id, {
				displayName: name.trim(),
				...(kind ? { kind } : {}),
				alertOffline,
				alertRelayed,
				alertPings,
				thresholds: thresholdsOf(own),
				notes,
				runnerPorts: runnerPorts.ports,
				...(exporterPort.port ? { exporterPort: exporterPort.port } : {})
			});
			open = false;
		} catch {
			// putDeviceSettings showed the error.
		} finally {
			saving = false;
		}
	}
</script>

<Dialog
	bind:open
	title="Device settings"
	description="{device.hostName || device.name} · {device.dnsName}"
>
	<form id="{id}-form" class="space-y-4" onsubmit={save} novalidate>
		<Field label="Display name" hint="Leave it empty to use the name the machine reports.">
			<Input bind:value={name} placeholder={device.hostName} maxlength={64} />
		</Field>
		<Field label="Type">
			<Select bind:value={kind}>
				<option value="">Detect automatically</option>
				{#each deviceKinds as k (k)}
					<option value={k}>{kindLabel(k)}</option>
				{/each}
			</Select>
		</Field>
		<div
			class="flex items-center justify-between gap-4 rounded-lg border border-line bg-canvas px-3 py-2.5"
		>
			<label for="{id}-alert">
				<span class="block text-[13px] font-medium text-fg">Alert when offline</span>
				<span class="block text-[12px] text-fg-subtle">
					{#if offlineMinutes}
						Bield raises an alert once it's been offline for {plural(offlineMinutes, 'minute')}.
					{:else}
						Bield raises an alert once it's been offline for a while.
					{/if}
				</span>
			</label>
			<Switch id="{id}-alert" bind:checked={alertOffline} />
		</div>
		<div
			class="flex items-center justify-between gap-4 rounded-lg border border-line bg-canvas px-3 py-2.5"
		>
			<label for="{id}-relayed">
				<span class="block text-[13px] font-medium text-fg">Alert when relayed</span>
				<span class="block text-[12px] text-fg-subtle">
					Bield raises an alert when it was direct and five pings in a row go through a relay.
				</span>
			</label>
			<Switch id="{id}-relayed" bind:checked={alertRelayed} />
		</div>
		<div
			class="flex items-center justify-between gap-4 rounded-lg border border-line bg-canvas px-3 py-2.5"
		>
			<label for="{id}-pings">
				<span class="block text-[13px] font-medium text-fg">Alert on missed pings</span>
				<span class="block text-[12px] text-fg-subtle">
					{#if global}
						Bield raises an alert when it's online but misses {plural(global.checkFailures, 'ping')} in
						a row.
					{:else}
						Bield raises an alert when it's online but stops answering pings.
					{/if}
				</span>
			</label>
			<Switch id="{id}-pings" bind:checked={alertPings} />
		</div>
		<fieldset class="space-y-3 rounded-lg border border-line bg-canvas px-3 py-3">
			<legend class="px-1 text-[13px] font-medium text-fg-muted">Alert thresholds</legend>
			<p class="text-[12px] text-fg-subtle">
				Leave a field empty to use the value from Settings, which it shows in grey.
			</p>
			<div class="grid gap-3 sm:grid-cols-2">
				<Field label="Disk warning">
					<NumberInput
						bind:value={diskWarn}
						unit="%"
						min={0.1}
						max={100}
						step={0.1}
						placeholder={global ? String(global.diskWarn) : ''}
					/>
				</Field>
				<Field label="Disk critical">
					<NumberInput
						bind:value={diskCritical}
						unit="%"
						min={0.1}
						max={100}
						step={0.1}
						placeholder={global ? String(global.diskCritical) : ''}
					/>
				</Field>
				<Field label="Memory">
					<NumberInput
						bind:value={memoryWarn}
						unit="%"
						min={0.1}
						max={100}
						step={0.1}
						placeholder={global ? String(global.memoryWarn) : ''}
					/>
				</Field>
				<Field label="CPU">
					<NumberInput
						bind:value={cpuWarn}
						unit="%"
						min={0.1}
						max={100}
						step={0.1}
						placeholder={global ? String(global.cpuWarn) : ''}
					/>
				</Field>
				<Field label="Offline after">
					<NumberInput
						bind:value={offlineAfter}
						unit="minutes"
						min={1}
						max={10080}
						placeholder={global ? String(global.offlineMinutes) : ''}
					/>
				</Field>
			</div>
			{#if problem}
				<p class="text-[12.5px] text-red-fg" role="alert">{problem}</p>
			{/if}
		</fieldset>
		{#if device.agent || settings?.runnerPorts?.length}
			<Field
				label="Extra ports for model runners"
				hint="Its agent looks for runners at these ports too, besides the usual ones. Put commas between them."
			>
				<Input bind:value={ports} placeholder="9000, 9001" />
			</Field>
			{#if runnerPorts.problem}
				<p class="text-[12.5px] text-red-fg" role="alert">{runnerPorts.problem}</p>
			{:else if ports.trim() && agentIgnoresPorts(device)}
				<p class="text-[12.5px] text-amber-fg">
					Its agent is version {device.agent?.version}, which ignores these. Update it to {runnerPortsSince}
					or newer.
				</p>
			{/if}
		{/if}
		{#if takesExporter(device) || settings?.exporterPort}
			<Field
				label="node_exporter port"
				hint="If the machine runs Prometheus's node_exporter, usually on port 9100, Bield reads its CPU, memory, disks and network from there while no agent reports. Leave it empty to turn that off."
			>
				<Input bind:value={exporter} inputmode="numeric" placeholder="Off" />
			</Field>
			{#if exporterPort.problem}
				<p class="text-[12.5px] text-red-fg" role="alert">{exporterPort.problem}</p>
			{:else if device.exporter?.error}
				<p class="text-[12.5px] text-amber-fg">
					Bield's last try failed: {device.exporter.error}.
				</p>
			{/if}
		{/if}
		<Field label="Notes" hint="Viewers can read these too.">
			<Textarea
				bind:value={notes}
				placeholder="Where it lives, what runs on it…"
				maxlength={4000}
			/>
		</Field>
	</form>
	{#snippet footer()}
		<Button variant="ghost" onclick={() => (open = false)}>Cancel</Button>
		<Button
			variant="primary"
			type="submit"
			form="{id}-form"
			loading={saving}
			disabled={!!problem || !!runnerPorts.problem || !!exporterPort.problem}
		>
			Save
		</Button>
	{/snippet}
</Dialog>
