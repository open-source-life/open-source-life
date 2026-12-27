<script lang="ts">
	import { appStore } from '../state/store.svelte';
	import { streamColor } from '../registry/stream';
	import { formatExactTimestamp } from '../registry/formatting';
	import {
		clampColumnWidthScale,
		DEFAULT_COLUMN_WIDTH_SCALE,
		MAX_COLUMN_WIDTH_SCALE,
		MIN_COLUMN_WIDTH_SCALE
	} from '../timeline/layout';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import ProcessingPanel from './ProcessingPanel.svelte';
	import Switch from './Switch.svelte';

	let pinnedSet = $derived(new Set(appStore.timelinePreferences.pinnedColumns));
	let hiddenSet = $derived(new Set(appStore.timelinePreferences.hiddenColumns));
	let columnsOpen = $state(appStore.preferences.view === 'columns');
	let sourcesOpen = $state(false);
	let streamQuery = $state('');
	let widthScale = $derived(
		clampColumnWidthScale(appStore.preferences.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE)
	);
	let widthPct = $derived(Math.round(widthScale * 100));

	function stepColumnWidth(delta: number) {
		const next = clampColumnWidthScale(Math.round((widthScale + delta) * 10) / 10);
		appStore.setColumnWidthScale(next);
	}

	let filteredStreams = $derived.by(() => {
		const q = streamQuery.trim().toLowerCase();
		if (!q) return appStore.timelineView.streams;
		return appStore.timelineView.streams.filter(
			(s) => s.label.toLowerCase().includes(q) || s.id.toLowerCase().includes(q) ||
				(s.origin === 'derived' && s.description?.toLowerCase().includes(q))
		);
	});

	function resetLayout() {
		appStore.updatePreferences({
			columnOrder: [],
			pinnedColumns: [],
			hiddenColumns: [],
			columnWidthScale: DEFAULT_COLUMN_WIDTH_SCALE,
			columnWidths: {}
		});
	}
</script>

<div class="streams-panel">
	{#if appStore.hasUnsavedViewChanges}
		<div class="view-save-actions">
			<button type="button" class="btn btn-subtle" disabled={appStore.savingView} onclick={() => appStore.revertViewToSaved()}>
				<Icon name="rotate-ccw" size={18} /><span>Restore</span>
			</button>
			{#if appStore.canEdit}
				<button type="button" class="btn btn-primary" disabled={appStore.savingView} title="Save view to all devices" onclick={() => appStore.saveViewToAllDevices()}>
					<Icon name="cloud" size={18} /><span>{appStore.savingView ? 'Saving…' : 'Save view'}</span>
				</button>
			{/if}
		</div>
	{/if}

	<Disclosure title="Timeline columns" bind:open={columnsOpen}>
		{#if columnsOpen}
			<div class="column-settings">
				<section class="sp-section">
					<div class="width-row">
						<span class="section-label">Column width</span>
						<div class="btn-group" role="group" aria-label="Column width">
							<button
								type="button"
								class="btn btn-sm btn-subtle btn-icon"
								aria-label="Narrower columns"
								title="Narrower columns"
								disabled={widthScale <= MIN_COLUMN_WIDTH_SCALE + 1e-4}
								onclick={() => stepColumnWidth(-0.2)}
							>
								<Icon name="minus" size={13} />
							</button>
							<button
								type="button"
								class="btn btn-sm btn-subtle width-pct tabular"
								title="Reset column width"
								onclick={() => appStore.setColumnWidthScale(DEFAULT_COLUMN_WIDTH_SCALE)}
							>
								{widthPct}%
							</button>
							<button
								type="button"
								class="btn btn-sm btn-subtle btn-icon"
								aria-label="Wider columns"
								title="Wider columns"
								disabled={widthScale >= MAX_COLUMN_WIDTH_SCALE - 1e-4}
								onclick={() => stepColumnWidth(0.2)}
							>
								<Icon name="plus" size={13} />
							</button>
						</div>
					</div>
				</section>
				<div class="control-row">
					<div class="search-field">
						<Icon name="search" size={14} />
						<input type="search" placeholder="Find a column" aria-label="Filter columns" bind:value={streamQuery} />
					</div>
					<button
						type="button"
						class="btn btn-subtle btn-icon"
						aria-label="Reset layout"
						title="Reset layout"
						onclick={resetLayout}
					>
						<Icon name="rotate-ccw" size={14} />
					</button>
				</div>
				<ul class="list-reset list-box">
					{#each filteredStreams as s (s.id)}
						{@const parent = appStore.timelineView.parents.get(s.id)}
						{@const inherited = !!parent && hiddenSet.has(parent)}
						{@const hidden = inherited || hiddenSet.has(s.id)}
						{@const pinned = pinnedSet.has(s.id)}
						<li class="stream-row" title={s.label}>
							<Switch
								checked={!hidden}
								disabled={inherited}
								ariaLabel={`Show ${s.label}`}
								onchange={() => appStore.toggleHideColumn(s.id)}
								class="stream-check"
							>
								{#snippet leading()}
									<span class="dot" style:background={streamColor(s)}></span>
									<span class="stream-label">
										<span>{s.label}</span>
										{#if parent}<small>{appStore.streamsById.get(parent)?.label || parent}{inherited ? ' · Hidden' : ''}</small>{/if}
									</span>
								{/snippet}
							</Switch>

							<button
								type="button"
								class="btn btn-icon btn-sm"
								class:is-active={pinned}
								aria-pressed={pinned}
								aria-label={`Pin ${s.label}`}
								disabled={inherited}
								title={pinned ? 'Unpin column' : 'Pin column'}
								onclick={() => appStore.togglePinColumn(s.id)}
							>
								<Icon name="pin" size={13} />
							</button>
						</li>
					{:else}
						<li class="empty-state"><span role="status">No matching columns</span></li>
					{/each}
				</ul>
			</div>
		{/if}
	</Disclosure>

	<button
		type="button"
		class="btn btn-subtle full-btn"
		onclick={() => appStore.openSidebar({ kind: 'search', scope: 'undated' })}
	>
		<Icon name="clock" size={14} />
		<span>Undated</span>
	</button>

	{#if appStore.isOwner}
		<ProcessingPanel />
	{/if}

	{#if appStore.bootstrap?.coverage?.length}
		<Disclosure title="Sources" count={appStore.bootstrap.coverage.length} bind:open={sourcesOpen}>
			{#if sourcesOpen}
				<ul class="list-reset cov-list">
					{#each appStore.bootstrap.coverage as cov}
						<li class="cov-row">
							<div class="cov-top">
								<strong>{appStore.streamsById.get(cov.source_id)?.label || cov.source_id}</strong>
								<span class="pill" class:pill-success={cov.complete} class:pill-warning={!cov.complete}>
									{cov.complete ? 'Complete' : 'Partial'}
								</span>
							</div>
							<div class="cov-meta tabular">
								<span>{cov.records} records</span>
								{#if cov.collected_at}
									<span>· {formatExactTimestamp(cov.collected_at)}</span>
								{/if}
							</div>
							{#if cov.missing.length > 0}
								<div class="cov-missing text-warning">{cov.missing.join(' · ')}</div>
							{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</Disclosure>
	{/if}
</div>

<style>
	.streams-panel,
	.column-settings {
		display: flex;
		flex-direction: column;
		gap: 14px;
	}
	.column-settings {
		padding: 4px 16px 16px;
	}
	.view-save-actions {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
		gap: 12px;
	}
	.sp-section {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.width-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}
	.width-pct {
		min-width: 54px;
	}
	.stream-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 6px 12px 6px 16px;
		transition: background var(--motion-effect-fast);
	}
	@media (min-width: 768px) and (pointer: fine) {
		.stream-row {
			padding-block: 0;
		}
	}
	.stream-row:hover {
		background: var(--bg-card-hover);
	}
	.stream-row :global(.stream-check) {
		min-width: 0;
		min-height: 48px;
		flex: 1;
		gap: 10px;
	}
	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		flex-shrink: 0;
	}
	.stream-label {
		min-width: 0;
		font-size: 13px;
		font-weight: 500;
		color: var(--text-primary);
	}
	.stream-label > span {
		display: -webkit-box;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		overflow: hidden;
		overflow-wrap: anywhere;
	}
	.stream-label small {
		display: block;
		white-space: nowrap;
		font-size: 12px;
		color: var(--text-secondary);
		text-overflow: ellipsis;
		overflow: hidden;
	}
	.cov-list {
		overflow-wrap: anywhere;
		display: flex;
		flex-direction: column;
	}
	.cov-row {
		padding: 12px 16px;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}
	.cov-top {
		display: flex;
		gap: 8px;
		align-items: center;
		justify-content: space-between;
		font-size: 12.5px;
	}
	.cov-meta {
		font-size: 11.5px;
		color: var(--text-muted);
	}
	.cov-missing {
		font-size: 11.5px;
	}
</style>
