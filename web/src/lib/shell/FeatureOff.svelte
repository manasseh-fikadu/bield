<!--
	What a page of a feature an admin hid shows when someone opens its URL,
	such as from a bookmark: the feature is hidden, and where to show it again.
-->
<script lang="ts">
	import EyeOff from '@lucide/svelte/icons/eye-off';
	import { resolve } from '$app/paths';
	import AdminOnly from '#lib/AdminOnly.svelte';
	import { featureNames, type Feature } from '#lib/features.js';
	import { buttonClass } from '#lib/ui/button.js';
	import EmptyState from '#lib/ui/EmptyState.svelte';

	interface Props {
		feature: Feature;
	}

	let { feature }: Props = $props();
</script>

<EmptyState title="{featureNames[feature]} is hidden" icon={EyeOff}>
	An admin turned it off in the settings, so it's left out of the sidebar and the menus.
	<AdminOnly>
		<div class="mt-4">
			<a href="{resolve('/settings')}?tab=features" class={buttonClass('secondary', 'sm')}>
				Show it in Settings
			</a>
		</div>
		{#snippet fallback()}
			An admin can show it again in Settings, under Features.
		{/snippet}
	</AdminOnly>
</EmptyState>
