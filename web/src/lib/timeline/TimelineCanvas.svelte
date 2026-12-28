<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import type { OverviewBucket, TimelineRecord } from '../api/types';
	import { appStore } from '../state/store.svelte';
	import { TimelineController } from './controller';
	import { resolutionForZoom } from './geometry';
	import { DEFAULT_COLUMN_WIDTH_SCALE } from './layout';
	import WeekHypothesisBanner from './WeekHypothesisBanner.svelte';
	import Icon from '../components/Icon.svelte';
	import SegmentedControl from '../components/SegmentedControl.svelte';
	import Skeleton from '../components/Skeleton.svelte';

	const WEEK_ZOOM_PRESETS = [
		{ value: 'week', label: 'Week', zoom: 0.08 },
		{ value: 'day', label: 'Day', zoom: 0.45 },
		{ value: 'hour', label: 'Hour', zoom: 1.8 }
	];

	let { active = true }: { active?: boolean } = $props();
	let containerEl: HTMLDivElement | undefined = $state();
	let controller = $state.raw<TimelineController | null>(null);
	let rendered = $state(false);
	let resumeViewport = false;
	let lastWeekId = '';
	const hiddenColumns = $derived.by(() => {
		const hidden = new Set(appStore.timelinePreferences.hiddenColumns);
		for (const [id, source] of appStore.timelineView.parents) {
			if (hidden.has(source)) hidden.add(id);
		}
		return [...hidden];
	});
	const liveNowMs = $derived(appStore.timeTracker.isRunning ? appStore.timeTracker.nowMs : undefined);
	const weekRecords = $derived.by(() => {
		const { startMs, endMs } = appStore.selectedWeekRange;
		const now = liveNowMs ?? Date.now();
		return appStore.timelineView.records.filter((r) => {
			const s = r.event_time ? Date.parse(r.event_time) : NaN;
			if (!Number.isFinite(s)) return false;
			const fields =
				r.payload.fields && typeof r.payload.fields === 'object' && !Array.isArray(r.payload.fields)
					? (r.payload.fields as Record<string, unknown>)
					: undefined;
			const rawEnd = r.end_time || (typeof fields?.end_time === 'string' ? fields.end_time : '');
			const isRunning = !rawEnd && (r.payload.status === 'running' || r.stream_id === 'time_entries');
			const e = rawEnd ? Date.parse(rawEnd) : isRunning ? Math.max(s, now) : s;
			const endTime = Number.isFinite(e) && e >= s ? e : s;
			return s < endMs && endTime >= startMs;
		});
	});
	const weekOverview = $derived.by(() => {
		const { startMs, endMs } = appStore.selectedWeekRange;
		return appStore.timelineView.overview.filter((b) => {
			const s = Date.parse(b.start);
			const e = Date.parse(b.end);
			if (!Number.isFinite(s) || !Number.isFinite(e)) return false;
			return s < endMs && e > startMs;
		});
	});
	const empty = $derived(!weekRecords.length && !weekOverview.length);
	const showWeekHypothesis = $derived(!['month', 'year', 'decade'].includes(resolutionForZoom(appStore.zoom)));
	const activeZoomPreset = $derived(
		appStore.zoom < 0.2 ? 'week' : appStore.zoom < 1.0 ? 'day' : 'hour'
	);

	onMount(() => {
		if (!containerEl) return;

		controller = new TimelineController(containerEl, {
			onInteraction: () => { if (active) appStore.deferTimelinePublication(); },
			onRangeNeeded: (startMs, endMs) => {
				if (active) appStore.loadTimelineRange(startMs, endMs);
			},
			onSelectRecord: (record: TimelineRecord) => {
				appStore.openRecordFromTimeline(record);
			},
			onSelectBucket: (bucket: OverviewBucket) => {
				const start = Date.parse(bucket.start);
				const end = Date.parse(bucket.end);
				if (!Number.isNaN(start) && !Number.isNaN(end)) {
					const mid = (start + end) / 2;
					const nextZoom = Math.min(3, Math.max(appStore.zoom * 3.5, 0.35));
					appStore.jumpTo(mid, nextZoom, 'columns');
				}
			},
			onTogglePin: (streamId: string) => {
				appStore.togglePinColumn(streamId);
			},
			onReorderColumns: (newOrder: string[]) => {
				appStore.reorderColumns(newOrder);
			},
			onSendColumnToEnd: (streamId: string) => {
				appStore.sendColumnToEnd(streamId);
			},
			onViewportChange: (centerMs: number, zoom: number) => {
				if (active) appStore.handleViewportChange(centerMs, zoom);
			},
			onColumnWidthScaleChange: (scale: number) => {
				appStore.setColumnWidthScale(scale);
			},
			onResizeColumn: (streamId: string, widthPx: number) => {
				appStore.setColumnWidth(streamId, widthPx);
			},
			onResetColumnWidth: (streamId: string) => {
				appStore.resetColumnWidth(streamId);
			}
		});

		return () => {
			if (active) appStore.registerTimelineJumpHandler(null);
			controller?.destroy();
			controller = null;
		};
	});

	$effect(() => {
		if (!active || !controller) return;
		appStore.registerTimelineJumpHandler((ms, zoom) => {
			if (active) controller?.scrollToTimestamp(ms, zoom);
		});
	});

	// Reactive push to the single mounted imperative controller (never remounts Timeline!)
	$effect(() => {
		if (!active) { resumeViewport = true; return; }
		if (!controller || !appStore.ready || appStore.bootstrapError) return;
		const { startMs, endMs, weekId } = appStore.selectedWeekRange;
		const zoom = appStore.zoom;
		const streams = appStore.timelineView.streams;
		const records = weekRecords;
		const overview = weekOverview;
		const columnOrder = appStore.timelinePreferences.columnOrder;
		const pinnedColumns = appStore.timelinePreferences.pinnedColumns;
		const hidden = hiddenColumns;
		const columnWidthScale = appStore.preferences.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE;
		const columnWidths = appStore.timelinePreferences.columnWidths ?? {};
		const loading = appStore.timelineLoading;
		const selectedId = appStore.selectedTimelineId;
		const nowMs = liveNowMs;
		untrack(() => {
			// Skip redundant full re-renders triggered only by our own scroll settle.
			const weekChanged = lastWeekId !== weekId;
			const clampedCenter = Math.max(startMs, Math.min(endMs - 1, appStore.centerMs));
			const input = {
				streams,
				records,
				overview,
				bounds: { startMs, endMs },
				columnOrder,
				pinnedColumns,
				hiddenColumns: hidden,
				columnWidthScale,
				columnWidths,
				centerMs: clampedCenter,
				zoom,
				loading,
				selectedId,
				nowMs,
				mediaUrl: (id: string) => appStore.api.mediaUrl(id)
			};
			lastWeekId = weekId;
			controller?.update(input);
			if (rendered && resumeViewport && !weekChanged) {
				controller?.scrollToTimestamp(input.centerMs, input.zoom);
			}
			rendered = true;
			resumeViewport = false;
		});
	});
</script>

<div class="osl-tl-shell">
	<div class="columns-bar">
		<SegmentedControl
			items={WEEK_ZOOM_PRESETS}
			value={activeZoomPreset}
			label="Columns zoom"
			onchange={(value) => {
				const preset = WEEK_ZOOM_PRESETS.find((p) => p.value === value);
				if (preset) appStore.jumpTo(appStore.centerMs, preset.zoom, 'columns');
			}}
		/>
		<button
			type="button"
			class="btn btn-subtle columns-btn"
			class:is-active={appStore.sidebar.kind === 'streams'}
			aria-label="Columns settings"
			onclick={() =>
				appStore.sidebar.kind === 'streams'
					? appStore.closeSidebar()
					: appStore.openSidebar({ kind: 'streams' })}
		>
			<Icon name="sliders" size={16} />
			<span>Columns</span>
		</button>
	</div>
	{#if showWeekHypothesis}
		<WeekHypothesisBanner timestampMs={appStore.centerMs} {active} variant="columns" />
	{/if}
	<div class="osl-tl-host" bind:this={containerEl}>
		{#if active && appStore.timelineError && !appStore.timelineLoading}
			<div class="tl-empty-hint tone-danger tone-surface" role="alert">
				<span>{appStore.timelineError}</span>
				<button
					type="button"
					class="btn btn-sm btn-danger"
					onclick={() => appStore.loadMoreTimeline()}
				>
					Retry
				</button>
			</div>
		{:else if !appStore.ready || !rendered || (active && appStore.timelineLoading && empty)}
			<div class="tl-startup">
				<Skeleton variant="columns" count={8} label="Loading columns" />
			</div>
		{:else if active && empty && !appStore.bootstrapError}
			<div class="tl-empty-hint" role="status">No entries</div>
		{/if}
	</div>
</div>

<style>
	.osl-tl-shell {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		background: var(--bg-surface);
	}
	.columns-bar {
		flex-shrink: 0;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 8px max(12px, var(--safe-right)) 8px max(12px, var(--safe-left));
		background: var(--bg-canvas);
	}
	.columns-btn {
		height: var(--btn-h-sm);
		padding: 0 16px;
		gap: 8px;
		border-radius: var(--radius-pill);
	}
	.columns-btn.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}
	.tl-startup {
		position: absolute;
		inset: 0;
		display: flex;
		pointer-events: none;
		overflow: hidden;
		background: var(--bg-surface);
		z-index: 25;
	}
	.osl-tl-host {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		background: var(--bg-canvas);
	}
	.osl-tl-host:has(> :global(.osl-tl-viewport:focus-visible))::after {
		content: '';
		position: absolute;
		inset: 0;
		z-index: 30;
		box-shadow: inset 0 0 0 var(--focus-ring-width) var(--focus-ring);
		pointer-events: none;
	}
	.tl-empty-hint {
		position: absolute;
		top: 68px;
		left: 50%;
		transform: translateX(-50%);
		z-index: 12;
		display: inline-flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: center;
		gap: 10px;
		width: max-content;
		max-width: calc(100% - 24px);
		overflow-wrap: anywhere;
		padding: 12px 20px;
		border-radius: var(--radius-xl);
		background: var(--t-surface, var(--bg-elevated));
		font-size: 13.5px;
		text-align: center;
		color: var(--t-fg, var(--text-secondary));
	}
	.tl-empty-hint[role="status"] { pointer-events: none; }
	@media (min-width: 640px) {
		.tl-empty-hint {
			top: 84px;
			padding: 12px 22px;
			border-radius: var(--radius-pill);
		}
	}
</style>
