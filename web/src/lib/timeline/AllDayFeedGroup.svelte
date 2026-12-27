<script lang="ts">
	import { tick } from 'svelte';
	import Disclosure from '../components/Disclosure.svelte';
	import FeedCard from './FeedCard.svelte';
	import type { FeedCard as Card } from './feed';
	import type { AllDayGroup } from './all-day';
	import type { TimelineMediaView } from './media-view';
	import type { TimelineMapView } from './map-view';

	let { group, mediaView, mapView }: {
		group: AllDayGroup<Card>; mediaView: TimelineMediaView; mapView: TimelineMapView;
	} = $props();
	let open = $state(false);
	$effect(() => {
		if (!open) void tick().then(() => { mediaView.releaseDetached(); mapView.releaseDetached(); });
	});
</script>

<div class="feed-all-day" data-feed-key={group.key} data-time={group.startMs}>
	<Disclosure title="All day" count={group.entries.length} bind:open>
		{#if open}
			<div class="all-day-entries">
				{#each group.entries as card (card.key)}
					<FeedCard {card} {mediaView} {mapView} grouped />
				{/each}
			</div>
		{/if}
	</Disclosure>
</div>

<style>
	.feed-all-day { min-width: 0; }
	.all-day-entries { display: grid; gap: 12px; padding: 10px 4px 4px; }
</style>
