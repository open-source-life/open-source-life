<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import type {
		AuthoredItem,
		HistoricalUnavailableInfo,
		HistoryEvent,
		MediaAttachment,
		TimelineRecord
	} from '../api/types';
	import { ApiClientError, extractHistoricalUnavailable } from '../api/client';
	import {
		allowedStatusTransitions,
		definitionForReference,
		extractCoordinates,
		extractItemTitle,
		extractRecordNumericValue,
		extractRecordUnit,
		getBehavior,
		hasCapability,
		isAuthoredStream,
		resolveRenderer
	} from '../registry/stream';
	import { currencyText, formatMoneyAmount } from '../registry/currency';
	import { recordPresentation } from '../registry/presentation';
	import { renderSafeMarkdown } from '../registry/markdown';
	import {
		formatBytes,
		formatDurationMs,
		formatExactTimestamp,
		formatScientificValue,
		originLabel
	} from '../registry/formatting';
	import { formatTimerClock } from '../time-tracking';
	import {
		formatHistoryEventKind,
		statusTone,
		truncateCode,
		type SemanticTone
	} from '../registry/structured';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import Chip from './Chip.svelte';
	import CopyChip from './CopyChip.svelte';
	import ItemEditorView from './ItemEditorView.svelte';
	import PanelActions from './PanelActions.svelte';
	import LocationMap from './LocationMap.svelte';
	import StructuredContent from './StructuredContent.svelte';
	import StructuredValue from './StructuredValue.svelte';
	import Skeleton from './Skeleton.svelte';

	interface Props {
		mode: 'item' | 'record';
		id: string;
		revision?: string;
		streamIdHint?: string;
		itemIdHint?: string;
		initialEdit?: boolean;
	}

	let {
		mode,
		id,
		revision,
		streamIdHint,
		itemIdHint,
		initialEdit = false
	}: Props = $props();

	let item = $state<AuthoredItem | null>(null);
	let record = $state<TimelineRecord | null>(null);
	let exactDef = $state<import('../api/types').StreamDefinition | undefined>(undefined);
	let definitionLoading = $state(false);
	let history = $state<HistoryEvent[]>([]);
	let historyNextCursor = $state<string | null>(null);
	let loadingMoreHistory = $state(false);
	let recordHistory = $state<TimelineRecord[]>([]);
	let recordHistoryNextCursor = $state<string | null>(null);
	let loading = $state(false);
	let errorMsg = $state<string | null>(null);
	let historicalMissing = $state<HistoricalUnavailableInfo | null>(null);

	let editing = $state(false);
	let initialEditPending = $state(false);
	let showHistory = $state(false);
	let showInfo = $state(false);
	let transitioning = $state(false);
	let confirmDeleteOpen = $state(false);
	let deleting = $state(false);

	let abortCtrl: AbortController | null = null;
	let loadedKey: string | null = null;
	let activeKey: string | null = null;
	let inFlight = false;
	let pendingRefresh = false;

	onDestroy(() => {
		abortCtrl?.abort();
		abortCtrl = null;
		activeKey = null;
		inFlight = false;
		pendingRefresh = false;
	});

	let isLatestRevision = $derived(
		Boolean(
			revision &&
				((mode === 'item' && history.length > 0 && history[0].revision === revision) ||
					(mode === 'record' && recordHistory.length > 0 && recordHistory[0].revision === revision))
		)
	);
	let isHistoricalView = $derived(Boolean(revision && !isLatestRevision));
	let resolvedStreamId = $derived(item?.stream_id || record?.stream_id || streamIdHint || '');
	let definitionRevision = $derived(item?.definition_revision || record?.definition_revision);
	let def = $derived(definitionForReference(appStore.streamsById.get(resolvedStreamId), definitionRevision, exactDef));
	let definitionUnavailable = $derived(Boolean(definitionRevision && !definitionLoading && !def));
	let renderer = $derived(resolveRenderer(def));
	let statusBehavior = $derived(getBehavior(def, 'status'));

	let liveNow = $derived(appStore.timeTracker.isRunning ? appStore.timeTracker.nowMs : undefined);
	let presentation = $derived(record ? recordPresentation(record, def, liveNow) : null);

	let title = $derived(
		item ? extractItemTitle(item, def) : presentation ? presentation.primary : ''
	);

	let presentationSecondary = $derived.by(() => {
		const sec = presentation?.secondary?.trim() || '';
		if (!sec || sec.toLowerCase() === title.trim().toLowerCase()) return '';
		return sec;
	});

	let recordDuration = $derived.by(() => {
		if (!record?.event_time) return '';
		const startMs = Date.parse(record.event_time);
		if (Number.isNaN(startMs)) return '';
		if (record.end_time) {
			const endMs = Date.parse(record.end_time);
			if (Number.isNaN(endMs) || endMs <= startMs) return '';
			return formatDurationMs(endMs - startMs);
		}
		if (record.stream_id === 'time_entries') {
			const elapsed = Math.max(0, (liveNow ?? Date.now()) - startMs);
			return `Running · ${formatTimerClock(elapsed)}`;
		}
		return '';
	});

	let itemLiveDuration = $derived.by(() => {
		if (!item || item.stream_id !== 'time_entries') return '';
		const startRaw = typeof item.fields?.start_time === 'string' ? item.fields.start_time : '';
		const endRaw = typeof item.fields?.end_time === 'string' ? item.fields.end_time : '';
		const startMs = Date.parse(startRaw);
		if (Number.isNaN(startMs)) return '';
		if (endRaw) {
			const endMs = Date.parse(endRaw);
			if (Number.isNaN(endMs) || endMs <= startMs) return '';
			return formatDurationMs(endMs - startMs);
		}
		const elapsed = Math.max(0, (liveNow ?? Date.now()) - startMs);
		return `Running · ${formatTimerClock(elapsed)}`;
	});

	let canEditCurrent = $derived(
		Boolean(
			!isHistoricalView &&
				item &&
				!item.deleted &&
				!item.source_owned &&
				appStore.canEdit &&
				hasCapability(def, 'update')
		)
	);

	// Owners can always delete an authored item, even if they opened an older revision.
	let canDeleteItem = $derived(
		Boolean(
			item &&
				!item.deleted &&
				!item.source_owned &&
				appStore.canEdit &&
				hasCapability(def, 'delete')
		)
	);

	let hasDirtyDraft = $derived(Boolean(item && canEditCurrent && appStore.drafts[item.id]?.dirty));
	let historyCountLabel = $derived(
		mode === 'item'
			? `${history.length}${historyNextCursor ? '+' : ''}`
			: `${recordHistory.length}${recordHistoryNextCursor ? '+' : ''}`
	);
	let hasHistory = $derived(mode === 'item' ? history.length > 0 : recordHistory.length > 0);

	let attachments = $derived.by((): MediaAttachment[] => {
		if (record?.media?.length) return record.media;
		return [];
	});

	let rawMarkdown = $derived(
		item?.body ??
			(typeof record?.payload?.body === 'string'
				? record.payload.body
				: typeof record?.payload?.text === 'string'
					? record.payload.text
					: '')
	);

	let renderedMarkdown = $derived(
		renderSafeMarkdown(rawMarkdown, attachments, { omitLeadingHeading: title })
	);

	function isImageRenderedInMarkdown(src: string): boolean {
		return Boolean(renderedMarkdown && renderedMarkdown.includes(`<img `) && renderedMarkdown.includes(`src="${src}"`));
	}

	let coords = $derived(record ? extractCoordinates(record, def) : null);

	let recordOmitKeys = $derived.by(() => {
		const keys = new Set<string>(['title', 'presentation', 'original', 'media']);
		if (def?.display?.title_field) keys.add(def.display.title_field);
		if (rawMarkdown.trim()) {
			keys.add('body');
			keys.add('text');
		}
		if (record?.payload) {
			const normalizedTitle = title.trim().toLowerCase();
			for (const candidate of ['name', 'summary', 'subject', 'room', 'location', 'place']) {
				const v = record.payload[candidate];
				if (typeof v === 'string' && v.trim().toLowerCase() === normalizedTitle) {
					keys.add(candidate);
				}
			}
		}
		if (presentation?.kind === 'transaction' && presentation.money) {
			keys.add('money');
		}
		if (record && renderer === 'metric') {
			keys.add(def?.display?.value_field || 'value');
			keys.add('unit');
			keys.add('quality');
		}
		if (coords) {
			keys.add(def?.display?.latitude_field || 'latitude');
			keys.add(def?.display?.longitude_field || 'longitude');
			keys.add('lat');
			keys.add('lon');
			keys.add('lng');
			keys.add('accuracy');
			if (coords.label) {
				keys.add('location');
				keys.add('place');
			}
		}
		return [...keys];
	});

	let itemOmitKeys = $derived.by(() => {
		const keys = new Set<string>(['title', 'protected']);
		if (def?.display?.title_field) keys.add(def.display.title_field);
		if (statusBehavior) keys.add(statusBehavior.field || 'status');
		return [...keys];
	});

	function chipTone(tone: SemanticTone) {
		return tone === 'neutral' ? undefined : tone;
	}

	function openStreamView() {
		if (!resolvedStreamId) return;
		if (resolvedStreamId === 'hypotheses') {
			appStore.closeSidebar();
			void appStore.updatePreferences({ view: 'main' });
			return;
		}
		if (isAuthoredStream(def)) {
			appStore.openSidebar({ kind: 'collection', streamId: resolvedStreamId });
		} else {
			appStore.openSidebar({ kind: 'search', streamId: resolvedStreamId });
		}
	}

	function jumpToRecordTime() {
		if (!record?.event_time) return;
		const ms = Date.parse(record.event_time);
		if (!Number.isNaN(ms)) {
			appStore.jumpTo(ms, Math.max(appStore.zoom, 1.2));
			if (typeof window !== 'undefined' && window.innerWidth < 1024) {
				appStore.closeSidebar();
			}
		}
	}

	// Refresh every page already on screen before replacing a list, so expanded
	// history/check-ins do not shrink back to their first page on live updates.
	async function loadVisiblePages<T>(
		fetchPage: (cursor?: string) => Promise<{ items: T[]; next_cursor?: string | null }>,
		visibleCount: number,
		signal: AbortSignal
	) {
		const items: T[] = [];
		let cursor: string | undefined;
		do {
			signal.throwIfAborted();
			const page = await fetchPage(cursor);
			signal.throwIfAborted();
			items.push(...page.items);
			const next = page.next_cursor || undefined;
			if (!page.items.length || next === cursor) return { items, next_cursor: next ?? null };
			cursor = next;
		} while (cursor && items.length < visibleCount);
		return { items, next_cursor: cursor ?? null };
	}

	async function load() {
		abortCtrl?.abort();
		const ctrl = new AbortController();
		abortCtrl = ctrl;
		const requestMode = mode;
		const requestId = id;
		const requestRevision = revision;
		const requestKey = JSON.stringify([requestMode, requestId, requestRevision ?? null]);
		const refreshing = loadedKey === requestKey;
		activeKey = requestKey;
		inFlight = true;
		pendingRefresh = false;

		loading = true;
		errorMsg = null;
		historicalMissing = null;
		definitionLoading = false;
		loadingMoreHistory = false;
		// Only navigation clears the view. Clearing it on SSE refresh collapses
		// the sidebar's scroll height and destroys disclosure/media state.
		if (!refreshing) {
			loadedKey = null;
			exactDef = undefined;
			history = [];
			historyNextCursor = null;
			recordHistory = [];
			recordHistoryNextCursor = null;
			if (requestMode === 'item') {
				const cached = appStore.findCachedItem(requestId, requestRevision);
				const cachedDef = cached
					? definitionForReference(appStore.streamsById.get(cached.stream_id), cached.definition_revision, undefined)
					: undefined;
				item = cached && (!cached.definition_revision || cachedDef) ? cached : null;
				record = null;
			} else {
				const cached = appStore.findCachedRecord(requestId, requestRevision);
				const cachedDef = cached
					? definitionForReference(appStore.streamsById.get(cached.stream_id), cached.definition_revision, undefined)
					: undefined;
				record = cached && (!cached.definition_revision || cachedDef) ? cached : null;
				item = null;
			}
		}
		const historyCount = history.length;
		const recordHistoryCount = recordHistory.length;

		try {
			if (requestMode === 'item') {
				const fetched = await appStore.api.getItem(requestId, requestRevision, ctrl.signal);
				if (ctrl.signal.aborted) return;
				const defRev = fetched.definition_revision;
				definitionLoading = !refreshing && !item && Boolean(defRev);
				const resolved = defRev ? await appStore.resolveStreamDefinition(fetched.stream_id, defRev) : undefined;
				if (ctrl.signal.aborted) return;
				// Publish the content and its renderer together, without a temporary fallback.
				exactDef = resolved;
				item = fetched;
				loadedKey = requestKey;
				definitionLoading = false;
				loading = false;
				const itemDef = definitionForReference(appStore.streamsById.get(fetched.stream_id), defRev, exactDef);
				if (initialEditPending && !requestRevision && appStore.canEdit && hasCapability(itemDef, 'update')) {
					initialEditPending = false;
					editing = true;
				}
				try {
					const hist = await loadVisiblePages(
						(cursor) => appStore.api.getItemHistory(requestId, cursor, 40, ctrl.signal),
						historyCount,
						ctrl.signal
					);
					if (!ctrl.signal.aborted) {
						history = hist.items;
						historyNextCursor = hist.next_cursor ?? null;
					}
				} catch {
					// history optional
				}
			} else {
				const fetched = await appStore.api.getRecord(requestId, requestRevision, ctrl.signal);
				if (ctrl.signal.aborted) return;
				const defRev = fetched.definition_revision;
				definitionLoading = !refreshing && !record && Boolean(defRev);
				const resolved = defRev ? await appStore.resolveStreamDefinition(fetched.stream_id, defRev) : undefined;
				if (ctrl.signal.aborted) return;
				exactDef = resolved;
				record = fetched;
				loadedKey = requestKey;
				definitionLoading = false;
				loading = false;
				try {
					const hist = await loadVisiblePages((cursor) => appStore.api.getRecordHistory(requestId, cursor, 40, ctrl.signal), recordHistoryCount, ctrl.signal);
					if (!ctrl.signal.aborted) {
						recordHistory = hist.items;
						recordHistoryNextCursor = hist.next_cursor ?? null;
					}
				} catch {
					// history optional for some imported sources
				}
			}
		} catch (err) {
			if (ctrl.signal.aborted) return;
			const unavail = requestRevision ? extractHistoricalUnavailable(err, requestId, requestRevision) : null;
			if (unavail) {
				if (!unavail.currentItemId && itemIdHint) {
					unavail.currentItemId = itemIdHint;
				}
				historicalMissing = unavail;
			} else {
				errorMsg = appStore.describeError(err);
			}
		} finally {
			if (abortCtrl === ctrl) {
				inFlight = false;
				if (!ctrl.signal.aborted) {
					loading = false;
					definitionLoading = false;
					if (pendingRefresh && !editing && activeKey === requestKey) {
						pendingRefresh = false;
						void load();
					}
				}
			}
		}
	}

	// Reset disclosures & edit mode cleanly whenever navigating to a different item, record, or revision
	$effect(() => {
		const _navKey = `${mode}:${id}:${revision || ''}`;
		void _navKey;
		showHistory = false;
		showInfo = false;
		editing = false;
		confirmDeleteOpen = false;
		initialEditPending = initialEdit;
	});

	$effect(() => {
		const requestMode = mode;
		const requestId = id;
		const requestRevision = revision;
		const _signal = requestMode === 'record' ? appStore.recordRefreshSignal : appStore.refreshSignal;
		void _signal;
		const requestKey = JSON.stringify([requestMode, requestId, requestRevision ?? null]);
		if (editing) {
			if (inFlight && abortCtrl) {
				abortCtrl.abort();
				inFlight = false;
				pendingRefresh = false;
			}
			return;
		}
		untrack(() => {
			if (inFlight && abortCtrl && !abortCtrl.signal.aborted && activeKey === requestKey) {
				// Never cancel an in-flight load for the same item/record on a background
				// SSE invalidation burst; coalesce into one quiet refresh after it completes.
				pendingRefresh = true;
				return;
			}
			void load();
		});
	});

	async function handleStatusTransition(nextStatus: string) {
		if (!item || !canEditCurrent || transitioning) return;
		transitioning = true;
		try {
			const res = await appStore.submitOperation({
				kind: 'status.change',
				item_id: item.id,
				base_revision: item.revision,
				payload: { status: nextStatus }
			});
			if (res.item) item = res.item;
		} catch (err) {
			errorMsg = appStore.describeError(err);
		} finally {
			transitioning = false;
		}
	}

	function handleMarkdownClick(e: MouseEvent) {
		const target = e.target as HTMLElement | null;
		const link = target?.closest<HTMLElement>('[data-wikilink]');
		if (link) {
			e.preventDefault();
			const dest = link.dataset.wikilink;
			if (dest) appStore.resolveWikiLink(dest);
			return;
		}
		const anchor = target?.closest<HTMLAnchorElement>('a[href]');
		if (anchor && /^https?:\/\//i.test(anchor.href) && appStore.api.isDesktopApp()) {
			e.preventDefault();
			appStore.api.openExternal(anchor.href);
		}
	}

	function markdownLinks(node: HTMLElement) {
		node.addEventListener('click', handleMarkdownClick);
		return {
			destroy() {
				node.removeEventListener('click', handleMarkdownClick);
			}
		};
	}

	function handleMediaDownload(e: MouseEvent, url: string) {
		if (appStore.api.isDesktopApp()) {
			e.preventDefault();
			appStore.api.openExternal(url);
		}
	}

	async function loadMoreHistory() {
		if (loading || inFlight || loadingMoreHistory) return;
		const ctrl = abortCtrl;
		if (!ctrl || ctrl.signal.aborted) return;
		const requestId = id;
		const requestMode = mode;
		const requestRevision = revision;
		const isCurrent = () => abortCtrl === ctrl && !ctrl.signal.aborted && id === requestId && mode === requestMode && revision === requestRevision;
		const cursor = requestMode === 'item' ? historyNextCursor : recordHistoryNextCursor;
		if (!cursor) return;
		loadingMoreHistory = true;
		errorMsg = null;
		try {
			if (requestMode === 'item') {
				const page = await appStore.api.getItemHistory(requestId, cursor, 40, ctrl.signal);
				if (!isCurrent()) return;
				const seen = new Set(history.map((e) => e.id));
				history = [...history, ...page.items.filter((e) => !seen.has(e.id))];
				historyNextCursor = page.next_cursor ?? null;
			} else {
				const page = await appStore.api.getRecordHistory(requestId, cursor, 40, ctrl.signal);
				if (!isCurrent()) return;
				const seen = new Set(recordHistory.map((r) => `${r.id}:${r.revision}`));
				recordHistory = [...recordHistory, ...page.items.filter((r) => !seen.has(`${r.id}:${r.revision}`))];
				recordHistoryNextCursor = page.next_cursor ?? null;
			}
		} catch (err) {
			if (!isCurrent()) return;
			if (err instanceof ApiClientError && err.code === 'cursor_expired') {
				try {
					if (requestMode === 'item') {
						const page = await appStore.api.getItemHistory(requestId, undefined, 40, ctrl.signal);
						if (!isCurrent()) return;
						history = page.items;
						historyNextCursor = page.next_cursor ?? null;
					} else {
						const page = await appStore.api.getRecordHistory(requestId, undefined, 40, ctrl.signal);
						if (!isCurrent()) return;
						recordHistory = page.items;
						recordHistoryNextCursor = page.next_cursor ?? null;
					}
				} catch (refreshError) {
					if (isCurrent()) errorMsg = appStore.describeError(refreshError);
				}
			} else {
				errorMsg = appStore.describeError(err);
			}
		} finally {
			if (isCurrent()) loadingMoreHistory = false;
		}
	}

	function openCurrentItem() {
		const targetItemId =
			item?.id || record?.item_id || historicalMissing?.currentItemId || itemIdHint || (mode === 'item' ? id : '');
		if (targetItemId) {
			appStore.openSidebar({ kind: 'item', itemId: targetItemId });
		}
	}

	async function copyText(text: string, successMessage: string) {
		try {
			await navigator.clipboard.writeText(text);
			appStore.notify(successMessage, 'success');
		} catch {
			appStore.notify('Copy failed', 'error');
		}
	}

	async function handleConfirmDelete() {
		if (!item || deleting || !canDeleteItem) return;
		deleting = true;
		errorMsg = null;
		try {
			// When viewing a past revision, fetch the latest revision so deletion succeeds cleanly.
			let baseRevision = item.revision;
			if (revision) {
				const latest = await appStore.api.getItem(item.id);
				if (latest.deleted) {
					appStore.clearDraft(item.id);
					confirmDeleteOpen = false;
					appStore.goBackSidebar();
					return;
				}
				baseRevision = latest.revision;
			}
			await appStore.submitOperation({
				kind: 'item.delete',
				item_id: item.id,
				base_revision: baseRevision,
				payload: { confirmed: true }
			});
			appStore.clearDraft(item.id);
			confirmDeleteOpen = false;
			appStore.goBackSidebar();
		} catch (err) {
			errorMsg = appStore.describeError(err);
		} finally {
			deleting = false;
		}
	}
</script>

<div class="detail-view">
	{#if loading && !item && !record && !historicalMissing}
		<div class="empty detail-loading">
			<Skeleton variant="detail" label="Loading details" />
		</div>
	{:else if historicalMissing}
		<div class="hist-unavailable">
			<div class="hu-head">
				<Icon name="history" size={16} />
				<h3>Version unavailable</h3>
			</div>
			<p class="hu-msg">
				Revision <code class="mono">{historicalMissing.requestedRevision}</code> unavailable.
			</p>
			{#if historicalMissing.eventMetadata && Object.keys(historicalMissing.eventMetadata).length > 0}
				<StructuredContent payload={historicalMissing.eventMetadata} />
			{/if}
			{#if historicalMissing.currentItemId}
				<button type="button" class="btn btn-primary btn-sm" onclick={openCurrentItem}>
					Open latest
				</button>
			{/if}
		</div>
	{:else if errorMsg && !item && !record}
		<div class="notice-error" role="alert">
			<span>{errorMsg}</span>
			<button type="button" class="btn btn-subtle" onclick={load}>Retry</button>
		</div>
	{:else if editing && item && canEditCurrent}
		<ItemEditorView
			{item}
			{def}
			onSaved={(updated) => {
				item = updated;
				editing = false;
			}}
			onCancel={() => {
				editing = false;
			}}
			onDeleted={() => {
				editing = false;
				appStore.goBackSidebar();
			}}
		/>
	{:else if item || record}
		{@const origin = originLabel(item ? 'authored' : record?.origin)}

		{#if isHistoricalView}
			<div class="notice notice-warning notice-between" role="status">
				<div class="hb-text">
					<Icon name="history" size={14} />
					<span>
						<strong>Older version</strong> · read-only
						{#if revision}
							(<code class="mono">{revision.slice(0, 10)}</code>)
						{/if}
					</span>
				</div>
				{#if item?.id || record?.item_id || itemIdHint || mode === 'item'}
					<button type="button" class="btn btn-sm btn-warning" onclick={openCurrentItem}>
						Latest
					</button>
				{/if}
			</div>
		{/if}

		{#if item?.deleted || record?.deleted}
			<div class="notice notice-danger notice-row">
				<Icon name="trash" size={14} />
				<span>Deleted</span>
			</div>
		{/if}

		<PanelActions>
			<div class="dv-actions">
				<Chip label={def?.label ?? resolvedStreamId} title={`View ${def?.label ?? resolvedStreamId}`} onclick={openStreamView} />
				<div class="dv-title-actions">
					{#if canEditCurrent}
						<button
							type="button"
							class="btn btn-subtle btn-sm"
							aria-label="Edit"
							title="Edit"
							onclick={() => (editing = true)}
						>
							<Icon name="edit" size={14} />
							<span>Edit</span>
						</button>
					{:else if record?.item_id}
						<button
							type="button"
							class="btn btn-subtle btn-sm"
							title="Open editable item"
							onclick={openCurrentItem}
						>
							<Icon name="external" size={14} />
							<span>Open</span>
						</button>
					{/if}
					{#if canDeleteItem}
						<button
							type="button"
							class="btn btn-icon btn-sm dv-delete-btn"
							class:is-active={confirmDeleteOpen}
							aria-label="Delete"
							title="Delete"
							onclick={() => (confirmDeleteOpen = !confirmDeleteOpen)}
						>
							<Icon name="trash" size={15} />
						</button>
					{/if}
				</div>
			</div>
		</PanelActions>

		<div class="dv-header">
			<div class="dv-title-row">
				<h2>{title}</h2>
			</div>

			{#if presentationSecondary}
				<p class="dv-subtitle">{presentationSecondary}</p>
			{/if}

			{#if record || item?.updated_at}
				<div class="dv-meta-chips tabular">
					{#if record}
						{#if record.event_time}
							<Chip label={formatExactTimestamp(record.event_time)} icon="clock" size="small" title="Jump to this moment on Timeline" onclick={jumpToRecordTime} />
							{#if recordDuration}
								<Chip label={recordDuration} size="small" title="Duration" />
							{/if}
						{:else}
							<Chip label="Undated" icon="clock" size="small" />
						{/if}
					{:else if item?.updated_at}
						<Chip label={`Updated ${formatExactTimestamp(item.updated_at)}`} icon="clock" size="small" title={item.updated_at} />
						{#if itemLiveDuration}
							<Chip label={itemLiveDuration} size="small" title="Duration" />
						{/if}
					{/if}
				</div>
			{/if}
		</div>

		{#if confirmDeleteOpen && item}
			<div class="notice notice-danger notice-stack" role="alertdialog" aria-label="Confirm deletion">
				<p>Delete this item?</p>
				<div class="notice-actions">
					<button type="button" class="btn btn-sm" onclick={() => (confirmDeleteOpen = false)}>
						Cancel
					</button>
					<button
						type="button"
						class="btn btn-sm btn-danger"
						disabled={deleting}
						onclick={handleConfirmDelete}
					>
						{deleting ? 'Deleting…' : 'Delete'}
					</button>
				</div>
			</div>
		{/if}

		{#if hasDirtyDraft && item}
			<div class="notice notice-warning notice-between" role="status">
				<span>Unsaved draft</span>
				<div class="notice-actions">
					<button
						type="button"
						class="btn btn-sm"
						onclick={() => {
							appStore.clearDraft(item!.id);
							appStore.notify('Draft discarded');
						}}
					>
						Discard
					</button>
					<button type="button" class="btn btn-sm btn-warning" onclick={() => (editing = true)}>
						Resume
					</button>
				</div>
			</div>
		{/if}

		{#if errorMsg}
			<div class="notice-error">{errorMsg}</div>
		{/if}
		{#if definitionLoading}
			<div class="def-loading">
				<Skeleton variant="rows" count={1} label="Loading definition" />
			</div>
		{:else if definitionUnavailable}
			<div class="notice-warn" role="status">Read-only version.</div>
		{/if}

		<!-- Quick Status Transition Bar (configured purely by stream status behavior) -->
		{#if item && statusBehavior}
			{@const currentSt = String(item.fields?.[statusBehavior.field || 'status'] ?? '')}
			{@const currentTone = statusTone(currentSt)}
			{@const nextAllowed = allowedStatusTransitions(def, currentSt)}
			<div class="status-strip">
				<span class="status-label">Status</span>
				<Chip label={currentSt} icon={currentTone === 'success' ? 'check' : undefined} tone={chipTone(currentTone)} />
				{#if canEditCurrent && nextAllowed.length > 0}
					<span class="arrow" aria-hidden="true">
						<Icon name="arrow-right" size={12} />
					</span>
					<div class="status-actions">
						{#each nextAllowed as nextSt}
							<Chip label={nextSt} size="small" disabled={transitioning} onclick={() => handleStatusTransition(nextSt)} />
						{/each}
					</div>
				{/if}
			</div>
		{/if}

			<!-- Rich type-aware hero (transactions, artwork/profiles, chips) -->
			{#if presentation}
				{@const preview = presentation.preview}
				{#if presentation.kind === 'transaction' && presentation.money}
					<div class="dv-amount-hero" data-flow={presentation.flow || 'neutral'}>
						<span class="dv-amount-dir">
							{presentation.money.amount < 0
								? 'Outgoing'
								: presentation.money.amount > 0
									? 'Incoming'
									: 'Transaction'}
						</span>
						<strong class="tabular">
							{formatMoneyAmount(presentation.money.amount, presentation.money.currency)}
						</strong>
					</div>
				{/if}

				{#if preview?.artwork || preview?.profiles?.length || preview?.url}
					<div class="dv-visual-hero">
						{#if preview.artwork}
							<img
								src={preview.artwork}
								alt=""
								class="dv-hero-art"
								class:is-avatar={presentation.kind === 'person' || presentation.kind === 'message'}
								referrerpolicy="no-referrer"
							/>
						{:else if preview.profiles?.[0]}
							<span class="dv-hero-art is-avatar">
								{#if preview.profiles[0].artwork}
									<img src={preview.profiles[0].artwork} alt="" referrerpolicy="no-referrer" />
								{:else}
									<span class="dv-hero-initials">{preview.profiles[0].initials || '?'}</span>
								{/if}
							</span>
						{/if}
						<div class="dv-hero-caption">
							{#if preview.profiles?.length}
								<strong>{preview.profiles.map((p) => p.name).join(' · ')}</strong>
							{/if}
							{#if preview.status}
								<Chip label={preview.status} size="small" />
							{/if}
							{#if preview.url}
								<a
									href={preview.url}
									target="_blank"
									rel="noopener noreferrer"
									class="btn btn-subtle btn-sm dv-open-link"
									onclick={(e) => {
										if (appStore.api.isDesktopApp()) {
											e.preventDefault();
											appStore.api.openExternal(preview.url!);
										}
									}}
								>
									<Icon name="external" size={12} />
									<span>{preview.domain ? `Open ${preview.domain}` : 'Open link'}</span>
								</a>
							{/if}
						</div>
					</div>
				{/if}

				{#if preview?.chips?.length}
					<div class="dv-preview-chips">
						{#each preview.chips as chip}
							<div class="dv-preview-chip">
								<small>{chip.label}</small>
								<strong class="tabular">{currencyText(chip.value)}</strong>
							</div>
						{/each}
					</div>
				{/if}
			{/if}

			<!-- Metric highlight when renderer is metric -->
			{#if record && renderer === 'metric'}
				{@const numVal = extractRecordNumericValue(record, def)}
				{@const unit = extractRecordUnit(record, def)}
				{@const quality = typeof record.payload?.quality === 'string' ? record.payload.quality : undefined}
				{@const formatted = formatScientificValue(numVal, unit, quality)}
				<div class="metric-hero">
					<div class="metric-primary">
						{#if formatted.state === 'missing'}
							<span class="metric-value is-missing">No data</span>
						{:else}
							<span class="metric-value tabular">{numVal ?? formatted.exactText}</span>
							{#if unit}
								<span class="metric-unit-tag">{unit}</span>
							{/if}
						{/if}
					</div>
					{#if quality}
						<Chip label={quality} tone={chipTone(statusTone(quality))} size="small" />
					{/if}
				</div>
			{/if}

			<!-- Location map when coordinates exist -->
			{#if coords}
				<LocationMap
					latitude={coords.lat}
					longitude={coords.lon}
					accuracy={coords.accuracy}
					label={coords.label && coords.label.trim().toLowerCase() !== title.trim().toLowerCase()
						? coords.label
						: undefined}
					offline={appStore.bootstrap?.sync?.state === 'offline'}
				/>
			{/if}

			<!-- Markdown content with safe wikilinks & embeds (never duplicating the page heading) -->
			{#if renderedMarkdown}
				<div class="osl-markdown content-box" use:markdownLinks>
					{@html renderedMarkdown}
				</div>
			{/if}

			<!-- Media attachments (Range-seekable audio/video, images, downloadable files, offline-unavailable state) -->
			{#if attachments.length}
				<div class="media-section">
					<div class="section-label">Attachments</div>
					{#each attachments as media (media.id)}
						{@const available = media.local || media.remote}
						{@const src = media.url || appStore.api.mediaUrl(media.id)}
						<div class="media-item">
							<div class="media-head">
								<div class="media-meta">
									<div class="media-name-row">
										<Icon
											name={media.mime.startsWith('video/')
												? 'video'
												: media.mime.startsWith('audio/')
													? 'mic'
													: 'file-text'}
											size={13}
										/>
										<strong>{media.name || media.id}</strong>
									</div>
									<div class="media-chips tabular">
										<Chip label={media.mime} size="small" />
										{#if media.size !== undefined && media.size !== ''}
											<Chip label={formatBytes(media.size)} size="small" />
										{/if}
									</div>
								</div>
								{#if available}
									<a
										href={src}
										download={media.name || media.id}
										class="btn btn-subtle btn-icon btn-sm"
										aria-label="Download"
										title="Download"
										onclick={(e) => handleMediaDownload(e, src)}
									>
										<Icon name="download" size={14} />
									</a>
								{/if}
							</div>

							{#if !available}
								<div class="notice notice-warning notice-row">
									<Icon name="alert" size={14} />
									<span>Unavailable offline</span>
								</div>
							{:else if media.mime.startsWith('image/')}
								{#if !isImageRenderedInMarkdown(src)}
									<img {src} alt={media.name || 'Attachment'} class="media-el" />
								{/if}
							{:else if media.mime.startsWith('video/')}
								<video {src} controls playsinline preload="metadata" class="media-el">
									<track kind="captions" />
								</video>
							{:else if media.mime.startsWith('audio/')}
								<audio {src} controls preload="metadata" class="media-audio"></audio>
							{/if}
						</div>
					{/each}
				</div>
			{/if}

			<!-- Structured fields & unknown-hint fallback (omitting already-rendered hero fields) -->
			{#if record}
				<StructuredContent
					payload={record.payload || {}}
					fields={def?.fields || []}
					omitKeys={recordOmitKeys}
					showRawToggle={true}
					unknownRendererHint={renderer === 'structured' && def?.display?.renderer && def.display.renderer !== 'structured'
						? def.display.renderer
						: undefined}
				/>
			{:else if item && Object.keys(item.fields || {}).length > 0}
				<StructuredContent
					payload={item.fields || {}}
					fields={def?.fields || []}
					omitKeys={itemOmitKeys}
					showRawToggle={false}
				/>
			{/if}

			<!-- Revision History disclosure (collapsed by default) -->
			{#if hasHistory}
				<Disclosure title="History" count={historyCountLabel} bind:open={showHistory} padded>
					{#if mode === 'record'}
						<ul class="hist-list">
							{#each recordHistory as snap (snap.id + ':' + snap.revision)}
								{@const isActive = snap.revision === revision}
								<li>
									<button
										type="button"
										class="hist-row"
										class:tone-accent={isActive}
										class:is-current={isActive}
										onclick={() =>
											appStore.openSidebar({
												kind: 'record',
												recordId: snap.id || id,
												revision: snap.revision,
												streamId: snap.stream_id
											})}
									>
										<div class="hr-top">
											<div class="hr-badges">
												<Chip label={originLabel(snap.origin).label} tone={chipTone(statusTone(snap.origin))} size="small" />
												{#if isActive}
													<Chip label="Viewing" tone="accent" size="small" />
												{/if}
											</div>
											<span class="tabular hr-time">
												{snap.event_time ? formatExactTimestamp(snap.event_time) : 'Undated'}
											</span>
										</div>
										<div class="hr-meta">
											<code class="mono">{snap.revision.slice(0, 12)}</code>
											{#if snap.collected_at}
												<span class="tabular">· collected {formatExactTimestamp(snap.collected_at)}</span>
											{/if}
										</div>
									</button>
								</li>
							{/each}
						</ul>
						{#if loadingMoreHistory}
							<div class="hist-list">
								<Skeleton variant="history-rows" count={2} label="Loading more history" />
							</div>
						{:else if recordHistoryNextCursor}
							<button
								type="button"
								class="btn btn-sm btn-subtle"
								disabled={loading}
								onclick={loadMoreHistory}
							>
								Load more
							</button>
						{/if}
					{:else}
						<ul class="hist-list">
							{#each history as ev, idx (ev.id)}
								{@const evMeta = formatHistoryEventKind(ev.kind)}
								{@const isActive = isHistoricalView ? ev.revision === revision : idx === 0}
								<li>
									<button
										type="button"
										class="hist-row"
										class:tone-accent={isActive}
										class:is-current={isActive}
										onclick={() =>
											appStore.openSidebar({
												kind: 'item',
												itemId: ev.item_id || id,
												revision: idx === 0 ? undefined : ev.revision
											})}
									>
										<div class="hr-top">
											<div class="hr-badges">
												<Chip label={evMeta.label} tone={chipTone(evMeta.tone)} size="small" />
												{#if isActive}
													<Chip label={idx === 0 ? 'Latest' : 'Viewing'} tone="accent" size="small" />
												{/if}
											</div>
											<span class="tabular hr-time">{formatExactTimestamp(ev.event_time)}</span>
										</div>
										<div class="hr-meta">
											<code class="mono">{ev.revision.slice(0, 12)}</code>
											{#if ev.accepted_at}
												<span class="tabular">· synced {formatExactTimestamp(ev.accepted_at)}</span>
											{:else}
												<span>· local only</span>
											{/if}
										</div>
									</button>
								</li>
							{/each}
						</ul>
						{#if loadingMoreHistory}
							<div class="hist-list">
								<Skeleton variant="history-rows" count={2} label="Loading more history" />
							</div>
						{:else if historyNextCursor}
							<button
								type="button"
								class="btn btn-sm btn-subtle"
								disabled={loading}
								onclick={loadMoreHistory}
							>
								Load more
							</button>
						{/if}
					{/if}
				</Disclosure>
			{/if}

			<!-- Extra metadata disclosure -->
			<Disclosure title="Info" bind:open={showInfo} padded>
				<dl class="info-dl">
					{#if item?.id || record?.id}
						{@const currentId = item?.id ?? record?.id ?? ''}
						<div class="info-row">
							<dt>ID</dt>
							<dd>
								<CopyChip
									text={currentId}
									label={truncateCode(currentId, 24)}
									title={`Copy ID: ${currentId}`}
									successMessage="Copied ID"
									surface="surface"
								/>
							</dd>
						</div>
					{/if}
					{#if !appStore.api.isDesktopApp() && typeof window !== 'undefined'}
						<div class="info-row">
							<dt>Link</dt>
							<dd>
								<button
									type="button"
									class="btn btn-subtle btn-sm"
									onclick={() => copyText(window.location.href, 'Copied link')}
								>
									<Icon name="link" size={13} />
									<span>Copy link</span>
								</button>
							</dd>
						</div>
					{/if}
					<div class="info-row">
						<dt>Stream</dt>
						<dd>{resolvedStreamId} · v{item?.definition_version ?? record?.definition_version ?? '?'}</dd>
					</div>
					{#if def?.schema_ref}
						<div class="info-row">
							<dt>Schema</dt>
							<dd>{def.schema_ref}{record ? ` · v${record.schema_version}` : ''}</dd>
						</div>
					{/if}
					{#if item?.revision || record?.revision}
						{@const revVal = item?.revision ?? record?.revision ?? ''}
						<div class="info-row">
							<dt>Revision</dt>
							<dd>
								<CopyChip
									text={revVal}
									label={truncateCode(revVal, 24)}
									title={`Copy revision: ${revVal}`}
									successMessage="Copied revision"
									surface="surface"
								/>
							</dd>
						</div>
					{/if}
					<div class="info-row">
						<dt>Source</dt>
						<dd title={origin.description}>{origin.label}</dd>
					</div>
					{#if record}
						<div class="info-row">
							<dt>Time</dt>
							<dd>
								<span class="tabular">{record.event_time ? formatExactTimestamp(record.event_time) : 'Unknown'}</span>
							</dd>
						</div>
						{#if record.end_time}
							<div class="info-row">
								<dt>End</dt>
								<dd>
									<span class="tabular">{formatExactTimestamp(record.end_time)}</span>
								</dd>
							</div>
						{/if}
						<div class="info-row">
							<dt>Collected</dt>
							<dd>
								<span class="tabular">{record.collected_at ? formatExactTimestamp(record.collected_at) : 'Unknown'}</span>
							</dd>
						</div>
						{#if record.source_ref}
							<div class="info-row">
								<dt>Source ID</dt>
								<dd>
									<CopyChip
										text={record.source_ref}
										label={truncateCode(record.source_ref, 24)}
										title={`Copy source ID: ${record.source_ref}`}
										successMessage="Copied source ID"
										surface="surface"
									/>
								</dd>
							</div>
						{/if}
						{#if record.provenance && Object.keys(record.provenance).length > 0}
							<div class="info-row is-block">
								<dt>Source details</dt>
								<dd><StructuredValue value={record.provenance} /></dd>
							</div>
						{/if}
					{:else if item}
						{#if item.created_at}
							<div class="info-row">
								<dt>Created</dt>
								<dd>
									<span class="tabular">{formatExactTimestamp(item.created_at)}</span>
								</dd>
							</div>
						{/if}
						{#if item.updated_at}
							<div class="info-row">
								<dt>Updated</dt>
								<dd>
									<span class="tabular">{formatExactTimestamp(item.updated_at)}</span>
								</dd>
							</div>
						{/if}
					{/if}
				</dl>
			</Disclosure>
	{/if}
</div>

<style>
	.detail-view {
		display: flex;
		flex-direction: column;
		min-width: 0;
		gap: 16px;
		overflow-wrap: anywhere;
	}
	.hb-text {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}
	.hist-unavailable {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 20px;
		border-radius: var(--radius-lg);
		background: var(--bg-subtle);
	}
	.hu-head {
		display: flex;
		align-items: center;
		gap: 10px;
		color: var(--text-primary);
	}
	.hu-head h3 {
		margin: 0;
		font-size: 16px;
		font-weight: 600;
	}
	.hu-msg {
		margin: 0;
		font-size: 14px;
		line-height: 1.5;
		color: var(--text-secondary);
	}
	.dv-header {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.dv-actions {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 4px;
	}
	.dv-actions :global(.chip) {
		min-width: 0;
		min-height: 40px;
		padding-inline: 10px;
	}
	.dv-actions :global(.chip span) {
		overflow: hidden;
		text-overflow: ellipsis;
	}
	.dv-title-actions {
		display: flex;
		flex-shrink: 0;
		align-items: center;
		gap: 4px;
		margin-left: auto;
	}
	.dv-title-actions :global(.btn) {
		border-radius: var(--radius-pill);
	}
	.dv-delete-btn {
		color: var(--text-muted);
	}
	.dv-delete-btn:hover,
	.dv-delete-btn.is-active {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}
	@media (max-width: 375px) {
		.dv-title-actions .btn {
			padding-inline: 10px;
		}
	}
	.dv-title-row h2 {
		margin: 0;
		min-width: 0;
		font-size: 20px;
		font-weight: 600;
		letter-spacing: -0.015em;
		line-height: 1.25;
		overflow-wrap: anywhere;
	}
	@media (min-width: 640px) {
		.dv-title-row h2 {
			font-size: 22px;
		}
	}
	.dv-subtitle {
		margin: -2px 0 0;
		font-size: 14px;
		color: var(--text-secondary);
		line-height: 1.5;
		overflow-wrap: anywhere;
	}
	.dv-meta-chips {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.dv-meta-chips :global(button.chip),
	.status-actions :global(button.chip) {
		min-height: 40px;
	}
	.status-strip {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		padding: 12px 16px;
		border-radius: var(--radius-xl);
		background: var(--bg-subtle);
	}
	.status-label {
		font-size: 13px;
		font-weight: 600;
		color: var(--text-secondary);
	}
	.status-actions {
		display: inline-flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.arrow {
		display: inline-flex;
		align-items: center;
		color: var(--text-faint);
	}
	.metric-hero {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 20px 24px;
		border-radius: var(--radius-lg);
		background: var(--bg-subtle);
	}
	.metric-primary {
		display: inline-flex;
		align-items: baseline;
		gap: 8px;
	}
	.metric-value {
		font-size: 30px;
		font-weight: 600;
		letter-spacing: -0.02em;
		line-height: 1.15;
	}
	.metric-value.is-missing {
		font-size: 16px;
		font-weight: 500;
		color: var(--text-muted);
		font-style: italic;
	}
	.metric-unit-tag {
		font-size: 14px;
		font-weight: 500;
		color: var(--text-muted);
	}
	.content-box {
		padding: 4px 2px;
	}
	.media-section {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}
	.media-item {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 20px;
		border-radius: var(--radius-xl);
		background: var(--bg-surface);
	}
	.media-head {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 10px;
	}
	.media-meta {
		display: flex;
		flex-direction: column;
		gap: 6px;
		font-size: 13px;
		min-width: 0;
	}
	.media-name-row {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		color: var(--text-primary);
	}
	.media-name-row strong {
		overflow-wrap: anywhere;
	}
	.media-chips {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}
	.media-el {
		width: 100%;
		max-height: min(280px, 45dvh);
		border-radius: var(--radius-md);
		object-fit: contain;
		background: var(--bg-inset);
	}
	.media-audio {
		width: 100%;
	}
	.info-dl {
		container-type: inline-size;
		margin: 0;
		padding: 4px 0;
		display: flex;
		flex-direction: column;
		font-size: 13px;
		border-radius: var(--radius-lg);
		background: var(--bg-subtle);
		overflow: hidden;
	}
	.info-row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: 4px;
		align-items: start;
		min-height: 52px;
		padding: 14px 20px;
	}
	.info-row:not(:last-child) {
		border-bottom: 0;
	}
	@container (min-width: 360px) {
		.info-row {
			grid-template-columns: minmax(84px, 108px) minmax(0, 1fr);
			gap: 10px;
			align-items: center;
		}
	}
	.info-row.is-block {
		grid-template-columns: minmax(0, 1fr);
		gap: 8px;
		align-items: start;
	}
	.info-dl dt {
		color: var(--text-muted);
		font-size: 12px;
		font-weight: 600;
	}
	.info-dl dd {
		margin: 0;
		color: var(--text-primary);
		overflow-wrap: anywhere;
		min-width: 0;
	}
	.hist-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-surface);
		overflow: hidden;
	}
	.hist-list > li:not(:last-child) .hist-row {
		border-bottom: 0;
	}
	.hist-row {
		width: 100%;
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 14px 16px;
		border-radius: var(--radius-xs);
		background: var(--t-bg, transparent);
		color: var(--t-fg, inherit);
		text-align: left;
		transition: background 80ms ease, color 80ms ease;
	}
	.hist-list > li:first-child .hist-row {
		border-top-left-radius: var(--radius-md);
		border-top-right-radius: var(--radius-md);
	}
	.hist-list > li:last-child .hist-row {
		border-bottom-left-radius: var(--radius-md);
		border-bottom-right-radius: var(--radius-md);
	}
	.hist-row:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}
	.hist-row:hover {
		background: var(--t-bg-hover, var(--bg-card-hover));
	}
	.hist-row.is-current {
		box-shadow: inset 3px 0 0 var(--t-solid);
	}
	.hr-top {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 4px 8px;
	}
	.hr-badges {
		display: inline-flex;
		align-items: center;
		gap: 5px;
	}
	.hr-time {
		font-size: 11.5px;
		color: var(--t-fg, var(--text-muted));
	}
	.hr-meta {
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 5px;
		font-size: 11px;
		color: var(--t-muted, var(--text-faint));
	}
	.hr-meta code {
		font-size: 10.5px;
		padding: 2px 8px;
		border-radius: var(--radius-pill);
		background: var(--bg-subtle);
		border: 0;
		color: var(--text-secondary);
	}
	.empty {
		padding: 28px 14px;
		text-align: center;
		color: var(--text-muted);
		font-size: 13px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-subtle);
	}
	.empty.detail-loading {
		padding: 0;
		text-align: left;
		background: transparent;
	}
	.def-loading {
		border-radius: var(--radius-md);
		background: var(--bg-subtle);
	}
	.dv-amount-hero {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 18px 20px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-subtle);
	}
	.dv-amount-dir {
		font-size: 11px;
		color: var(--text-muted);
	}
	.dv-amount-hero strong {
		font-size: 24px;
		font-weight: 600;
		line-height: 1.2;
		color: var(--text-primary);
	}
	.dv-amount-hero[data-flow='in'] strong {
		color: var(--tone-success);
	}
	.dv-visual-hero {
		display: flex;
		align-items: center;
		gap: 14px;
		padding: 16px 18px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-subtle);
	}
	.dv-hero-art {
		width: 60px;
		height: 60px;
		flex-shrink: 0;
		border-radius: var(--radius-md);
		object-fit: cover;
		overflow: hidden;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		background: var(--bg-surface);
		border: 0;
	}
	.dv-hero-art.is-avatar {
		border-radius: 50%;
	}
	.dv-hero-art img {
		width: 100%;
		height: 100%;
		object-fit: cover;
	}
	.dv-hero-initials {
		font-size: 20px;
		font-weight: 600;
		color: var(--text-secondary);
	}
	.dv-hero-caption {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 6px;
		min-width: 0;
		font-size: 12.5px;
	}
	.dv-open-link {
		margin-top: 2px;
	}
	.dv-preview-chips {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(100px, 1fr));
		gap: 8px;
	}
	.dv-preview-chip {
		display: flex;
		flex-direction: column;
		gap: 3px;
		padding: 8px 10px;
		border: 0;
		border-radius: var(--radius-sm);
		background: var(--bg-surface);
	}
	.dv-preview-chip small {
		font-size: 10.5px;
		color: var(--text-muted);
	}
	.dv-preview-chip strong {
		font-size: 13px;
		font-weight: 600;
	}
</style>
