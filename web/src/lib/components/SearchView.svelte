<script lang="ts">
	import { pagedList } from '../paged-list.svelte';
	import ListActions from './ListActions.svelte';
	import { onMount } from 'svelte';
	import type { SearchScope, TimelineRecord } from '../api/types';
	import { streamColor } from '../registry/stream';
	import { recordPresentation } from '../registry/presentation';
	import { formatExactTimestamp } from '../registry/formatting';
	import { appStore } from '../state/store.svelte';
	import Icon from './Icon.svelte';
	import Select from './Select.svelte';
	import Skeleton from './Skeleton.svelte';

	interface Props {
		initialQuery?: string;
		initialScope?: SearchScope;
		initialStreamId?: string;
	}

	let { initialQuery = '', initialScope = 'all', initialStreamId = '' }: Props = $props();

	let searchInputEl: HTMLInputElement | undefined = $state();
	let q = $state('');
	let scope = $state<SearchScope>('all');
	let streamFilter = $state('');
	let filtersOpen = $state(false);

	let hasActiveFilter = $derived(Boolean(streamFilter || scope !== 'all'));
	let browsingRecent = $derived(!q.trim() && scope !== 'undated');
	let liveNow = $derived(appStore.timeTracker.isRunning ? appStore.timeTracker.nowMs : undefined);

	onMount(() => {
		searchInputEl?.focus();
	});

	$effect(() => {
		q = initialQuery;
		scope = initialScope;
		streamFilter = initialStreamId;
		if (initialStreamId || initialScope !== 'all') filtersOpen = true;
	});

	function recentRange(bounds: { startMs: number; endMs: number } | null) {
		const now = Date.now();
		const endMs = Math.min(bounds?.endMs ?? now, now) + 1;
		const earliestMs = endMs - 366 * 24 * 60 * 60 * 1000;
		return {
			start: new Date(Math.max(Math.min(bounds?.startMs ?? earliestMs, endMs - 1), earliestMs)).toISOString(),
			end: new Date(endMs).toISOString()
		};
	}

	const list = pagedList<TimelineRecord>(40, (limit) => {
		const shared = { streams: streamFilter ? [streamFilter] : undefined, limit };
		if (browsingRecent) {
			const range = recentRange(appStore.timelineBounds);
			return (cursor, signal) =>
				appStore.api.getTimeline({ ...range, ...shared, resolution: 'records', cursor }, signal);
		}
		const query = { ...shared, q: q.trim() || undefined, scope };
		return (cursor, signal) => appStore.api.search({ ...query, cursor }, signal);
	});

	$effect(() => {
		void appStore.recordRefreshSignal;
		list.update([appStore.vaultEpoch, scope, streamFilter], q.trim());
	});

	function jumpToRecordTime(rec: TimelineRecord) {
		if (!rec.event_time) return;
		const ms = Date.parse(rec.event_time);
		if (!Number.isNaN(ms)) {
			appStore.jumpTo(ms, Math.max(appStore.zoom, 1.2));
			if (typeof window !== 'undefined' && window.innerWidth < 1024) {
				appStore.closeSidebar();
			}
		}
	}
</script>

<div class="search-view">
	<div class="sv-controls">
		<div class="control-row">
			<div class="search-field">
				<Icon name="search" size={18} />
				<input
					bind:this={searchInputEl}
					type="search" data-search-input aria-label="Search all data"
					placeholder="Search…"
					bind:value={q}
				/>
			</div>
			<button
				type="button"
				class="btn btn-icon btn-subtle filter-toggle"
				class:is-active={filtersOpen || hasActiveFilter}
				aria-label="Toggle filters"
				aria-expanded={filtersOpen}
				title="Filters"
				onclick={() => (filtersOpen = !filtersOpen)}
			>
				<Icon name="filter" size={18} />
			</button>
		</div>

		{#if filtersOpen}
			<div class="filter-group">
				<div class="filter-row">
					<Select label="Filter by stream" bind:value={streamFilter} options={[{ value: '', label: 'All streams' }, ...appStore.streams.map((stream) => ({ value: stream.id, label: stream.label }))]} />

					<Select label="Time scope" bind:value={scope} options={[{ value: 'all', label: 'All' }, { value: 'dated', label: 'Dated' }, { value: 'undated', label: 'Undated' }]} />
				</div>
			</div>
		{/if}
	</div>

	{#if list.loading && list.items.length === 0}
		<div class="section-label">
			{browsingRecent ? 'Recent' : scope === 'undated' && !q.trim() ? 'Undated' : 'Results'}
		</div>
		<div class="list-box">
			<Skeleton variant="search-rows" count={5} label={browsingRecent ? 'Loading recent records' : 'Searching'} />
		</div>
	{:else if list.items.length === 0 && !list.error}
		<div class="empty-state empty-state-illustrated">
			<span class="empty-icon"><Icon name="search" size={28} /></span>
			<p class="empty-text">
				{#if browsingRecent}
					No records yet.
				{:else if !q.trim() && scope === 'undated'}
					No undated records.
				{:else}
					No results.
				{/if}
			</p>
		</div>
	{:else if list.items.length}
		<div class="section-label">
			{browsingRecent ? 'Recent' : scope === 'undated' && !q.trim() ? 'Undated' : 'Results'}
		</div>
		<ul class="list-reset list-box">
			{#each list.items as rec (rec.id + ':' + rec.revision)}
				{@const def = appStore.streamsById.get(rec.stream_id)}
				{@const { primary, secondary } = recordPresentation(rec, def, liveNow)}
				<li class="result-card">
					<button
						type="button"
						class="row-action rc-title"
						onclick={() => appStore.openRecordFromTimeline(rec)}
					>
						{primary}
					</button>
					<div class="rc-top">
						<span class="stream-tag">
							<span class="dot" style:background={streamColor(def, rec.stream_id)}></span>
							{def?.label ?? rec.stream_id}
						</span>
						{#if rec.event_time}
							{@const timestamp = formatExactTimestamp(rec.event_time)}
							<button
								type="button"
								class="time-jump tabular"
								title="Jump to this time on Timeline"
								aria-label={`Show ${timestamp} on Timeline`}
								onclick={() => jumpToRecordTime(rec)}
							>
								{timestamp}
							</button>
						{:else}
							<span class="undated-tag">Undated</span>
						{/if}
					</div>
					{#if secondary}
						<div class="rc-sub">{secondary}</div>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
	<ListActions {list} variant="search-rows" label="Loading more results" />
</div>

<style>
	.search-view {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}
	.sv-controls {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.search-field {
		height: 48px;
		padding: 0 18px;
	}
	.filter-toggle {
		flex-shrink: 0;
	}
	.filter-group {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 20px;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
	}
	.filter-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 10px;
	}
	@media (min-width: 380px) {
		.filter-row {
			grid-template-columns: minmax(0, 1fr) 130px;
		}
	}
	.result-card {
		position: relative;
		padding: 18px 22px;
		min-height: 68px;
		border-radius: var(--radius-xs);
		background: transparent;
		cursor: pointer;
		display: flex;
		flex-direction: column;
		justify-content: center;
		gap: 6px;
		transition:
			background var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}
	.result-card:first-child {
		border-top-left-radius: var(--radius-xl);
		border-top-right-radius: var(--radius-xl);
	}
	.result-card:last-child {
		border-bottom-left-radius: var(--radius-xl);
		border-bottom-right-radius: var(--radius-xl);
	}
	.result-card:has(.rc-title:focus-visible) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}
	.result-card:hover {
		background: var(--bg-card-hover);
	}
	.result-card:active {
		background: var(--bg-card-active);
		transform: scale(0.99);
	}
	.rc-top {
		order: -1;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 4px 10px;
		font-size: 12px;
	}
	.stream-tag {
		display: inline-flex;
		align-items: center;
		gap: 7px;
		min-width: 0;
		color: var(--text-muted);
		font-weight: 500;
	}
	.dot {
		width: 9px;
		height: 9px;
		border-radius: 50%;
	}
	.time-jump {
		position: relative;
		z-index: 1;
		display: inline-flex;
		align-items: center;
		min-height: 28px;
		font-size: 12px;
		color: var(--text-faint);
		padding: 2px 10px;
		border-radius: var(--radius-pill);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}
	.time-jump:hover {
		background: var(--bg-ghost-hover);
		color: var(--accent);
	}
	.time-jump:active {
		background: var(--bg-ghost-active);
		transform: scale(0.98);
	}
	.undated-tag {
		font-size: 12px;
		color: var(--text-faint);
	}
	.rc-title {
		font-size: 14.5px;
		font-weight: 600;
		color: var(--text-primary);
		overflow-wrap: anywhere;
	}
	.rc-title:focus-visible {
		outline: none;
	}
	.rc-sub {
		font-size: 13px;
		line-height: 1.45;
		color: var(--text-secondary);
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
	}
</style>
