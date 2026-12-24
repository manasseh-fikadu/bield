<!--
	Which parts of the dashboard Bield shows, for everyone. A hidden feature
	leaves the sidebar, the command palette, the `g` shortcuts and the device
	pages, and its routes still answer the command line and scripts.
-->
<script lang="ts">
	import { changeSettings } from '#lib/api/client.js';
	import type { FeatureSettings, SettingsView } from '#lib/api/types.js';
	import { featureNames, type Feature } from '#lib/features.js';
	import { changedFields } from '#lib/settings.js';
	import { Draft } from '#lib/settings/draft.svelte.js';
	import FormCard from '#lib/settings/FormCard.svelte';
	import Switch from '#lib/ui/Switch.svelte';

	interface Props {
		view: SettingsView;
		onsaved: (view: SettingsView) => void;
	}

	let { view, onsaved }: Props = $props();

	const id = $props.id();

	const descriptions: Record<Feature, string> = {
		docker: "The Docker page, and the Docker button on a device's page.",
		terminal: "The Terminal page, and the Terminal button on a device's page.",
		files: "The Files page, and the Files button on a device's page.",
		vsCode: "The VS Code card and button on a device's page.",
		desktop: "The remote desktop, and its card and button on a device's page.",
		aiUsage: "The AI usage page, and the AI usage card and link on a device's page.",
		threads: 'The Threads page.',
		inference: 'The Inference page. Finding model runners is on the Inference tab.',
		stats:
			"CPU, memory and disk on a device's page, the card for its file systems, and the card and button that install the agent for them."
	};
	const features = Object.keys(featureNames) as Feature[];

	const draft = new Draft<FeatureSettings>(() => view.settings.features);
	let saving = $state(false);

	async function save() {
		saving = true;
		try {
			// Only the switches this admin flipped, so a save doesn't undo another admin's.
			const saved = await changeSettings({
				features: changedFields($state.snapshot(draft.value), draft.base)
			});
			draft.adopt(saved.settings.features);
			onsaved(saved);
		} catch {
			// changeSettings showed the error.
		} finally {
			saving = false;
		}
	}
</script>

<FormCard
	title="Features"
	description="The parts of the dashboard Bield shows, for everyone who opens it. Hiding one takes it out of the sidebar, the search and the device pages. Its API still answers, so the command line and scripts keep working."
	dirty={draft.dirty}
	{saving}
	onsave={save}
	onreset={() => draft.reset()}
>
	<ul class="divide-y divide-line">
		{#each features as f (f)}
			<li class="flex max-w-xl items-center justify-between gap-4 py-3 first:pt-0 last:pb-0">
				<label for="{id}-{f}" class="min-w-0">
					<span class="block text-[13px] font-medium text-fg">{featureNames[f]}</span>
					<span class="block text-[12px] text-fg-subtle">{descriptions[f]}</span>
				</label>
				<Switch id="{id}-{f}" bind:checked={draft.value[f]} />
			</li>
		{/each}
	</ul>
</FormCard>
