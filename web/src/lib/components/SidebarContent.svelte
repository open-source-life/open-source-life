<script lang="ts">
	import CollectionView from './CollectionView.svelte';
	import SearchView from './SearchView.svelte';
	import TimeTrackerView from './TimeTrackerView.svelte';
	import Skeleton from './Skeleton.svelte';
	import ViewLoadError from './ViewLoadError.svelte';
	import { lazyView } from '../lazy-view.svelte';
	import StreamsPanel from './StreamsPanel.svelte';
	import NodesSettingsView from './NodesSettingsView.svelte';
	import type { SidebarRoute } from '../state/url';

	let { route }: { route: SidebarRoute } = $props();

	const detail = lazyView(() => import('./ItemDetailView.svelte'));
	$effect(() => {
		if (route.kind === 'item' || route.kind === 'record') void detail.load();
	});
</script>

{#if route.kind === 'collection' && route.streamId === 'time_entries'}
	<TimeTrackerView initialTab={route.tab} />
{:else if route.kind === 'collection'}
	<CollectionView
		streamId={route.streamId}
		initialStatusFilter={route.status}
		initialQuery={route.q}
		initialShowDeleted={route.showDeleted}
	/>
{:else if route.kind === 'search'}
	<SearchView
		initialQuery={route.q}
		initialScope={route.scope}
		initialStreamId={route.streamId}
	/>
{:else if route.kind === 'item' || route.kind === 'record'}
	{#if detail.failed}
		<ViewLoadError name="details" retry={detail.retry} />
	{:else if !detail.component}
		<Skeleton variant="detail" label="Loading details" />
	{:else if route.kind === 'item'}
		<detail.component
			mode="item"
			id={route.itemId}
			revision={route.revision}
			initialEdit={route.edit}
		/>
	{:else}
		<detail.component
			mode="record"
			id={route.recordId}
			revision={route.revision}
			streamIdHint={route.streamId}
			itemIdHint={route.itemId}
		/>
	{/if}
{:else if route.kind === 'streams'}
	<StreamsPanel />
{:else if route.kind === 'sync'}
	<NodesSettingsView />
{/if}
