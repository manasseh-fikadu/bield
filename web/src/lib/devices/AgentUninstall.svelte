<!--
	How to update the agent, and the commands that set up drive health and
	remove the agent, which only admins can load.
-->
<script lang="ts">
	import { getAgentSetup } from '#lib/api/client.js';
	import CodeLine from '#lib/ui/CodeLine.svelte';
	import Skeleton from '#lib/ui/Skeleton.svelte';

	const setup = getAgentSetup();
</script>

{#await setup}
	<Skeleton class="h-10" />
{:then s}
	<p>
		Bield updates agents to version {s.version} over SSH. On a machine it can't log in to, run a new install
		command, from Update in its row.
	</p>
	<div class="mt-4 mb-2 font-medium text-fg-muted">Drive health on Linux</div>
	<p class="mb-1.5 text-[12px] text-fg-subtle">
		Only root can ask a drive how healthy it is. This has root do that once an hour, and the agent
		stays without root. It needs smartmontools 7 or newer.
	</p>
	<CodeLine command={s.smartCommand} />
	<p class="mt-3 mb-1.5 text-[12px] text-fg-subtle">To undo it:</p>
	<CodeLine command={s.smartRemoveCommand} />
	<div class="mt-4 mb-2 font-medium text-fg-muted">Uninstall</div>
	<p class="mb-1.5 text-[12px] text-fg-subtle">On macOS or Linux:</p>
	<CodeLine command={s.uninstallCommand} />
	<p class="mt-3 mb-1.5 text-[12px] text-fg-subtle">On Windows, in PowerShell as administrator:</p>
	<CodeLine command={s.windowsUninstallCommand} />
	<p class="mt-2 text-[12px] text-fg-subtle">
		Run it on the machine. It also tells Bield to forget the agent.
	</p>
{:catch err}
	<p class="text-fg-subtle">
		Couldn't load the uninstall command: {err instanceof Error ? err.message : String(err)}
	</p>
{/await}
