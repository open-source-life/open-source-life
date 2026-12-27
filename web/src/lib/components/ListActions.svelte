<script lang="ts">
	import type { pagedList } from '../paged-list.svelte';
	import Skeleton, { type SkeletonVariant } from './Skeleton.svelte';

	let {
		list,
		variant = 'rows',
		count = 3,
		label = 'Loading more'
	}: {
		list: ReturnType<typeof pagedList>;
		variant?: SkeletonVariant;
		count?: number;
		label?: string;
	} = $props();
</script>

{#if list.error}
	<div class="notice-error" role="alert">
		<span>{list.error}</span>
		<button class="btn btn-sm" onclick={list.retry}>Retry</button>
	</div>
{/if}
{#if list.loadingMore}
	<div class="list-box">
		<Skeleton {variant} {count} {label} />
	</div>
{:else if list.canLoadMore}
	<button type="button" class="btn btn-subtle btn-pill load-more" disabled={list.loading} onclick={list.more}>
		Load more
	</button>
{/if}

<style>
	.load-more {
		width: 100%;
	}
</style>
