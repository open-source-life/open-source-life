<script lang="ts">
	import type { AuthoredItem } from '../api/types';
	import { buildItemPreview } from '../item-preview';
	import { getBehavior, hasCapability, singularStreamLabel } from '../registry/stream';
	import { statusTone } from '../registry/structured';
	import { appStore } from '../state/store.svelte';
	import { pagedList } from '../paged-list.svelte';
	import ListActions from './ListActions.svelte';
	import Icon from './Icon.svelte';
	import Chip from './Chip.svelte';
	import MediaThumb from './MediaThumb.svelte';
	import MoodSheet from './MoodSheet.svelte';
	import Skeleton from './Skeleton.svelte';
	import Switch from './Switch.svelte';

	interface Props {
		streamId: string;
		initialStatusFilter?: string;
		initialQuery?: string;
		initialShowDeleted?: boolean;
	}

	let {
		streamId,
		initialStatusFilter = '',
		initialQuery = '',
		initialShowDeleted = false
	}: Props = $props();

	let def = $derived(appStore.streamsById.get(streamId));
	let statusBehavior = $derived(getBehavior(def, 'status'));
	let canCreate = $derived(appStore.canEdit && hasCapability(def, 'create'));

	let queryText = $state('');
	let selectedStatus = $state('');
	let showDeleted = $state(false);

	let errorMsg = $state<string | null>(null);
	let creating = $state(false);
	let moodSheetOpen = $state(false);

	$effect(() => {
		const _s = streamId;
		void _s;
		queryText = initialQuery;
		selectedStatus = initialStatusFilter;
		showDeleted = initialShowDeleted;
	});

	const list = pagedList<AuthoredItem>(50, (limit) => {
		const id = streamId;
		const query = {
			q: queryText.trim() || undefined,
			status: selectedStatus || undefined,
			deleted: showDeleted,
			limit
		};
		return (cursor, signal) => appStore.api.getCollectionItems(id, { ...query, cursor }, signal);
	});

	$effect(() => {
		void appStore.refreshSignal;
		list.update([streamId, selectedStatus, showDeleted], queryText.trim());
	});

	async function handleQuickCreate() {
		if (!def || !canCreate || creating) return;
		if (def.id === 'mood') {
			moodSheetOpen = true;
			return;
		}
		creating = true;
		errorMsg = null;
		try {
			await appStore.createAndOpenItem(def.id);
		} catch (err) {
			errorMsg = appStore.describeError(err);
		} finally {
			creating = false;
		}
	}
</script>

<div class="col-view">
	{#if canCreate}
		<div class="create-actions" role="group" aria-label={`Create in ${def?.label ?? 'collection'}`}>
			<button
				type="button"
				class="create-action is-primary"
				disabled={creating}
				onclick={handleQuickCreate}
			>
				<Icon name={streamId === 'mood' ? 'smile' : 'plus'} size={20} />
				<span>{streamId === 'mood' ? 'Log mood' : `New ${singularStreamLabel(def?.label, 'item').toLowerCase()}`}</span>
			</button>
		</div>
	{/if}
	{#if streamId === 'mood'}
		<MoodSheet open={moodSheetOpen} onClose={() => (moodSheetOpen = false)} />
	{/if}
	<div class="control-row">
		<div class="search-field">
			<Icon name="search" size={18} />
			<input
				type="search"
				aria-label={`Filter ${def?.label.toLowerCase() ?? 'items'}`}
				placeholder={`Filter ${def?.label.toLowerCase() ?? 'items'}…`}
				bind:value={queryText}
			/>
		</div>
	</div>

	{#if statusBehavior?.values?.length}
		<div class="chip-row" role="group" aria-label="Filter by status">
			<Chip label="All" selected={selectedStatus === ''} pressed={selectedStatus === ''} onclick={() => (selectedStatus = '')} />
			{#each statusBehavior.values as st}
				<Chip label={st} selected={selectedStatus === st} pressed={selectedStatus === st} onclick={() => (selectedStatus = selectedStatus === st ? '' : st)} />
			{/each}
		</div>
	{/if}

	{#if errorMsg}
		<div class="notice-error" role="alert">{errorMsg}</div>
	{/if}

	{#if list.loading && list.items.length === 0}
		<div class="list-box">
			<Skeleton variant="collection-rows" count={5} label="Loading items" />
		</div>
	{:else if list.items.length === 0 && !list.error}
		<div class="empty-state empty-state-illustrated">
			<span class="empty-icon"><Icon name="filter" size={28} /></span>
			<p class="empty-text">No items.</p>
		</div>
	{:else if list.items.length}
		<ul class="list-reset list-box">
			{#each list.items as item (item.id)}
				{@const preview = buildItemPreview(item, def, { mediaUrl: (id) => appStore.api.mediaUrl(id) })}
				{@const statusVal = statusBehavior ? item.fields?.[statusBehavior.field || 'status'] : undefined}
				{@const statusStr = statusVal ? String(statusVal) : ''}
				{@const stTone = statusStr ? statusTone(statusStr) : 'neutral'}
				{@const kindVal = typeof item.fields?.kind === 'string' ? item.fields.kind : ''}
				{@const hasMeta = Boolean(statusStr || kindVal)}
				{@const isVisualMedia = Boolean(preview.media && (preview.media.kind === 'image' || preview.media.kind === 'video'))}
				{@const excerptText = kindVal && preview.excerpt.toLowerCase().startsWith(kindVal.toLowerCase()) ? preview.excerpt.replace(new RegExp(`^${kindVal.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}\\s*·?\\s*`, 'i'), '') : preview.excerpt}
				{@const footText = [preview.timestamp, isVisualMedia ? preview.media?.sizeLabel : ''].filter(Boolean).join(' · ')}
				<li>
					<button
						type="button"
						class="item-row"
						class:is-deleted={item.deleted}
						class:has-thumb={isVisualMedia}
						aria-label={`Open ${singularStreamLabel(def?.label, 'item').toLowerCase()} ${preview.rawTitle}`}
						onclick={() => appStore.openSidebar({ kind: 'item', itemId: item.id })}
					>
						{#if isVisualMedia && preview.media}
							<MediaThumb media={preview.media} variant="compact" />
						{/if}
						<div class="row-content">
							<div class="row-main">
								<span class="row-title">{preview.displayTitle}</span>
							</div>
							{#if excerptText}
								<p class="row-excerpt">{excerptText}</p>
							{/if}
							{#if preview.media && !isVisualMedia}
								<MediaThumb media={preview.media} variant="compact" />
							{/if}
							{#if hasMeta}
								<div class="row-meta">
									{#if statusStr}
										<Chip label={statusStr} tone={stTone === 'neutral' ? undefined : stTone} size="small" />
									{/if}
									{#if kindVal}
										<Chip label={kindVal} size="small" />
									{/if}
								</div>
							{/if}
							{#if footText}
								<span class="meta-time tabular">{footText}</span>
							{/if}
						</div>
					</button>
				</li>
			{/each}
		</ul>
	{/if}
	<ListActions {list} variant="collection-rows" label="Loading more items" />

	<div class="footer-row">
		<Switch bind:checked={showDeleted} label="Show deleted" class="deleted-toggle" />
	</div>
</div>

<style>
	.col-view {
		display: flex;
		flex-direction: column;
		gap: 16px;
	}
	.create-actions {
		container-type: inline-size;
		display: flex;
		gap: 6px;
		padding: 8px 8px 0;
	}
	.create-action {
		display: flex;
		align-items: center;
		justify-content: center;
		flex: 1;
		gap: 8px;
		min-width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		padding: 0 16px;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 500;
		line-height: 20px;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}
	.create-action.is-primary {
		flex: 1.25;
		background: var(--accent);
		color: var(--on-accent, #fff);
	}
	.col-view :global(.dz-bar) {
		min-height: 48px;
		padding: 0 12px;
		background: transparent;
	}
	.col-view :global(.dz-link) {
		min-height: 48px;
		margin: 0;
		padding: 0 2px;
	}
	.create-action:hover:not(:disabled) {
		background: var(--tonal-bg-hover);
		color: var(--tonal-fg);
	}
	.create-action:active:not(:disabled) {
		background: var(--tonal-bg-active);
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}
	.search-field {
		gap: 10px;
	}
	.chip-row {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.item-row {
		width: 100%;
		display: flex;
		align-items: flex-start;
		gap: 14px;
		padding: 18px 20px;
		min-height: 64px;
		border-radius: var(--radius-xs);
		background: transparent;
		text-align: left;
		transition:
			background var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}
	.list-box > li:first-child .item-row {
		border-top-left-radius: var(--radius-xl);
		border-top-right-radius: var(--radius-xl);
	}
	.list-box > li:last-child .item-row {
		border-bottom-left-radius: var(--radius-xl);
		border-bottom-right-radius: var(--radius-xl);
	}
	.item-row:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}
	.item-row:hover {
		background: var(--bg-card-hover);
	}
	.item-row:active {
		background: var(--bg-card-active);
		transform: scale(0.99);
	}
	.item-row.is-deleted {
		opacity: 0.55;
	}
	.row-content {
		display: flex;
		flex-direction: column;
		justify-content: center;
		flex: 1;
		min-width: 0;
		gap: 6px;
	}
	.row-main {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
	}
	.row-title {
		font-size: 14.5px;
		font-weight: 600;
		color: var(--text-primary);
		overflow-wrap: anywhere;
	}
	.row-excerpt {
		margin: 0;
		font-size: 13px;
		line-height: 1.45;
		color: var(--text-secondary);
		overflow-wrap: anywhere;
		display: -webkit-box;
		overflow: hidden;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
	}
	.row-meta {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		font-size: 12.5px;
		color: var(--text-muted);
	}
	.meta-time {
		margin: 0;
		font-size: 12px;
		color: var(--text-faint);
	}
	.footer-row {
		display: flex;
		justify-content: flex-end;
	}
	.footer-row :global(.deleted-toggle) {
		width: auto;
		min-height: var(--btn-h-sm);
		padding: 4px 12px 4px 14px;
		border-radius: var(--radius-pill);
	}
	.footer-row :global(.deleted-toggle:hover) {
		background: var(--bg-ghost-hover);
	}
	.footer-row :global(.deleted-toggle .m3-switch-label) {
		font-size: 13px;
		color: var(--text-secondary);
	}
</style>
