<script lang="ts">
	import { tick } from 'svelte';
	import { appStore } from '$lib/state/store.svelte';
	import { compareCollections, hasCapability } from '$lib/registry/stream';
	import type { SidebarRoute } from '$lib/state/url';
	import Chip from './Chip.svelte';
	import Skeleton from './Skeleton.svelte';

	let { route }: { route: SidebarRoute } = $props();


	let collections = $derived.by(() =>
		appStore.authoredStreams
			.filter((stream) => stream.id !== 'hypotheses' && hasCapability(stream, 'list'))
			.toSorted(compareCollections)
	);
	let nav: HTMLElement;
	$effect(() => {
		void route;
		void collections;
		void tick().then(() => {
			const selected = nav?.querySelector<HTMLElement>('[aria-pressed="true"]');
			if (!selected) return;
			const start = selected.offsetLeft - nav.offsetLeft;
			if (start < nav.scrollLeft + 16 || start + selected.offsetWidth > nav.scrollLeft + nav.clientWidth - 24) {
				nav.scrollLeft = start - (nav.clientWidth - selected.offsetWidth) / 2;
			}
		});
	});
</script>

<nav bind:this={nav} class="record-nav" aria-label="Record collections">
	<Chip
		label="Recent"
		selected={route.kind === 'search'}
		pressed={route.kind === 'search'}
		onclick={() => appStore.openSidebar({ kind: 'search' })}
	/>
	{#each collections as stream (stream.id)}
		{@const active = route.kind === 'collection' && route.streamId === stream.id}
		<Chip
			label={stream.label}
			selected={active}
			pressed={active}
			onclick={() => appStore.openSidebar({ kind: 'collection', streamId: stream.id })}
		/>
	{:else}
		{#if !appStore.ready}
			<Skeleton variant="chips" count={3} label="Loading collections" />
		{/if}
	{/each}
</nav>

<style>
	.record-nav {
		display: flex;
		align-items: center;
		gap: 6px;
		flex-shrink: 0;
		overflow-x: auto;
		scrollbar-width: none;
		padding: 6px max(24px, var(--safe-right)) 12px max(16px, var(--safe-left));
		mask-image: linear-gradient(to right, #000 calc(100% - 20px), transparent);
		-webkit-mask-image: linear-gradient(to right, #000 calc(100% - 20px), transparent);
		-webkit-overflow-scrolling: touch;
	}

	.record-nav::-webkit-scrollbar {
		display: none;
	}

	@media (min-width: 768px) {
		.record-nav {
			padding: 6px 28px 12px 20px;
		}
	}
</style>
