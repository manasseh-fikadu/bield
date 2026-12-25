<script lang="ts">
	import Compass from '@lucide/svelte/icons/compass';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import Button from '#lib/ui/Button.svelte';
	import EmptyState from '#lib/ui/EmptyState.svelte';
</script>

<EmptyState title={page.status === 404 ? 'No page here' : 'Something went wrong'} icon={Compass}>
	{#if page.status !== 404 && page.error?.message}
		<span class="block">{page.error.message}</span>
	{/if}
	<a href={resolve('/')} class="text-fg underline underline-offset-4">Go to the overview</a>
	{#if page.status !== 404}
		<!-- A reload also shows the sign-in page of a proxy in front of Bield, which fetches can't. -->
		<Button class="mx-auto mt-4" onclick={() => location.reload()}>Reload the page</Button>
	{/if}
</EmptyState>
