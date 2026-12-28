<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import { appStore } from '../state/store.svelte';
	import { buildFeedEntries, feedDateLabel, nearestFeedIndex, type FeedEntry } from './feed';
	import { timelineEdges } from './load';
	import { TimelineMediaView } from './media-view';
	import { TimelineMapView } from './map-view';
	import FeedCard from './FeedCard.svelte';
	import AllDayFeedGroup from './AllDayFeedGroup.svelte';
	import WeekHypothesisBanner from './WeekHypothesisBanner.svelte';
	import Skeleton from '../components/Skeleton.svelte';

	let { active = true }: { active?: boolean } = $props();
	let viewport: HTMLDivElement;
	let mediaView = $state.raw<TimelineMediaView>();
	let mapView = $state.raw<TimelineMapView>();
	let start = $state(0), end = $state(0), target = $state(0);
	let viewedMs = $state(appStore.centerMs);
	let before = $state(50), after = $state(50);
	let focusKey = $state('');
	let paging = $state(false);
	let lastCenter: number | undefined;
	let disposed = false;
	let pendingJump: number | null = null;
	let scrollTimer: ReturnType<typeof setTimeout> | undefined;
	let edgeTimer: ReturnType<typeof setTimeout> | undefined;
	let readingFrame: number | null = null;
	let lastReadingAt = 0;
	let lastScrollTop = 0;
	let edgeIntent: -1 | 1 | null = null;
	let intentVersion = 0, consumedIntent = 0;
	let lastWeekId = '';
	let lastLoadedKey = '';
	let lastEpoch = appStore.vaultEpoch;
	// Columns shares the record store. Keep the mounted feed (including any player)
	// untouched while Columns loads its own records, slots or aggregates.
	let cards = $state.raw<FeedEntry[]>([]);
	$effect.pre(() => {
		const epoch = appStore.vaultEpoch;
		if (epoch !== lastEpoch) {
			untrack(() => {
				lastEpoch = epoch;
				lastWeekId = '';
				lastLoadedKey = '';
				focusKey = '';
				cards = [];
			});
		}
		if (!active || !appStore.ready) return;
		const { weekId, startMs, endMs } = appStore.selectedWeekRange;
		const rangeKey = `${epoch}:${startMs}:${endMs}`;
		untrack(() => {
			if (lastWeekId !== weekId || lastCenter !== appStore.centerMs || start !== startMs || end !== endMs) {
				lastWeekId = weekId;
				const clamped = Math.max(startMs, Math.min(endMs - 1, appStore.centerMs));
				jump(clamped, true);
			} else if (lastLoadedKey !== rangeKey) {
				lastLoadedKey = rangeKey;
				void appStore.loadTimelineRange(start, end);
			}
		});
		return () => {
			clearTimeout(scrollTimer);
			edgeIntent = null;
		};
	});

	$effect.pre(() => {
		if (!active || end <= start) return;
		const liveNow = appStore.timeTracker.isRunning ? appStore.timeTracker.nowMs : undefined;
		const next = buildFeedEntries(appStore.streams, appStore.records, start, end, liveNow);
		// When resuming the same date, empty pages from other sources can
		// arrive first. Only the completed request can confirm an empty feed.
		if (next.length || pendingJump !== null || (!appStore.timelineLoading && !appStore.timelineError)) cards = next;
	});
	const loading = $derived(!appStore.ready || end <= start || (active && appStore.timelineLoading));
	const error = $derived(active && !loading && appStore.timelineError);
	const targetIndex = $derived.by(() => {
		const focused = focusKey ? cards.findIndex(card => card.key === focusKey) : -1;
		if (focused >= 0) return focused;
		return nearestFeedIndex(cards, target);
	});
	const first = $derived(Math.max(0, targetIndex - before));
	const last = $derived(Math.min(cards.length, targetIndex + after));
	const visible = $derived(cards.slice(first, last));
	const dayKey = (ms: number) => new Date(ms).toDateString();

	function jump(ms: number, resume = false) {
		if (!active) return;
		clearTimeout(scrollTimer);
		const { startMs, endMs, weekId } = appStore.selectedWeekRange;
		const clamped = Math.max(startMs, Math.min(endMs - 1, ms));
		viewedMs = lastCenter = target = clamped;
		lastWeekId = weekId;
		focusKey = '';
		edgeIntent = null;
		consumedIntent = intentVersion;
		before = after = 50;
		pendingJump = clamped;
		const rangeKey = `${appStore.vaultEpoch}:${startMs}:${endMs}`;
		if (resume || start !== startMs || end !== endMs) {
			start = startMs;
			end = endMs;
			if (lastLoadedKey !== rangeKey) {
				lastLoadedKey = rangeKey;
				void appStore.loadTimelineRange(start, end);
			} else {
				void tick().then(scrollToTarget);
			}
		} else void tick().then(scrollToTarget);
	}

	function scrollToTarget() {
		if (!active || pendingJump === null || !viewport?.isConnected) return;
		const node = viewport.querySelectorAll<HTMLElement>('[data-time]')[targetIndex - first];
		if (!node) return;
		viewport.scrollTop += node.getBoundingClientRect().top - viewport.getBoundingClientRect().top - 56;
		lastScrollTop = viewport.scrollTop;
		if (!appStore.timelineLoading) pendingJump = null;
	}

	function interact(event: WheelEvent | KeyboardEvent | PointerEvent) {
		pendingJump = null;
		appStore.deferTimelinePublication();
		const delta = event instanceof WheelEvent ? event.deltaY
			: event instanceof KeyboardEvent ? ({ ArrowUp: -1, PageUp: -1, Home: -1, ArrowDown: 1, PageDown: 1, End: 1, ' ': event.shiftKey ? -1 : 1 }[event.key] || 0) : 0;
		if (delta) { edgeIntent = delta < 0 ? -1 : 1; intentVersion++; }
		scheduleEdgeCheck();
	}

	function scheduleEdgeCheck() {
		if (!active || disposed || edgeTimer) return;
		edgeTimer = setTimeout(() => {
			edgeTimer = undefined;
			if (!active || disposed || pendingJump !== null || paging || loading || error || !edgeIntent || consumedIntent === intentVersion) return;
			const height = viewport.clientHeight;
			const edges = timelineEdges(viewport.scrollTop, viewport.scrollTop + height, 0, viewport.scrollHeight, Math.max(240, height * .65));
			const canLoad = edgeIntent < 0 ? first > 0 : last < cards.length;
			if (!canLoad || !(edgeIntent < 0 ? edges.before : edges.after)) return;
			consumedIntent = intentVersion;
			void more(edgeIntent);
		}, 40);
	}

	function readingCard() {
		const nodes = viewport.querySelectorAll<HTMLElement>('[data-feed-key]');
		if (!nodes.length) return undefined;
		const top = viewport.getBoundingClientRect().top + 60;
		const firstBottom = nodes[0].getBoundingClientRect().bottom;
		if (firstBottom > top) return nodes[0];
		const lastBottom = nodes[nodes.length - 1].getBoundingClientRect().bottom;
		if (lastBottom > firstBottom) {
			if (lastBottom <= top) return undefined;
			let lo = 1;
			let hi = nodes.length;
			while (lo < hi) {
				const mid = (lo + hi) >>> 1;
				if (nodes[mid].getBoundingClientRect().bottom > top) hi = mid;
				else lo = mid + 1;
			}
			return lo < nodes.length ? nodes[lo] : undefined;
		}
		for (let i = 1; i < nodes.length; i++) {
			if (nodes[i].getBoundingClientRect().bottom > top) return nodes[i];
		}
		return undefined;
	}

	function updateViewedFromScroll() {
		readingFrame = null;
		if (!active || disposed || pendingJump !== null || !viewport?.isConnected) return;
		lastReadingAt = performance.now();
		const current = readingCard();
		if (current) {
			const time = Number(current.dataset.time);
			if (Number.isFinite(time)) viewedMs = time;
		}
	}

	function scrolled() {
		if (!active) return;
		const delta = viewport.scrollTop - lastScrollTop;
		lastScrollTop = viewport.scrollTop;
		// Scroll events also fire after restoring a card anchor or jumping to a date.
		// Only user movement should change the date the toolbar and next view receive.
		if (paging || pendingJump !== null || Math.abs(delta) <= 1) return;
		edgeIntent = delta < 0 ? -1 : 1;
		intentVersion++;
		if (readingFrame === null && performance.now() - lastReadingAt >= 90) {
			readingFrame = requestAnimationFrame(updateViewedFromScroll);
		}
		scheduleEdgeCheck();
		if (scrollTimer) clearTimeout(scrollTimer);
		scrollTimer = setTimeout(() => {
			if (!active || pendingJump !== null || !viewport?.isConnected) return;
			const node = readingCard();
			if (node) {
				const time = Number(node.dataset.time);
				if (Number.isFinite(time)) {
					viewedMs = lastCenter = time;
					appStore.handleViewportChange(lastCenter, appStore.zoom);
				}
			}
		}, 150);
	}

	async function more(direction: -1 | 1) {
		paging = true;
		const firstCard = visible[0], lastCard = visible.at(-1);
		const focus = direction < 0 ? firstCard : lastCard;
		if (focus) { focusKey = focus.key; target = focus.startMs; }
		// Slide a bounded card window within the selected week.
		before = direction < 0 ? 125 : 25;
		after = direction < 0 ? 25 : 125;
		try {
			await tick();
		} finally {
			paging = false;
			lastScrollTop = viewport.scrollTop;
			// Only another scroll intent can request another chunk, including across empty days.
			if (!disposed) scheduleEdgeCheck();
		}
	}

	onMount(() => {
		const options = { viewport, onSelectRecord: (record: Parameters<typeof appStore.openRecordFromTimeline>[0]) => appStore.openRecordFromTimeline(record) };
		mediaView = new TimelineMediaView({ ...options, mediaUrl: id => appStore.api.mediaUrl(id) });
		mapView = new TimelineMapView(options);
		viewport.addEventListener('wheel', interact, { passive: true });
		viewport.addEventListener('pointerdown', interact, { passive: true });
		return () => {
			disposed = true;
			viewport?.removeEventListener('wheel', interact);
			viewport?.removeEventListener('pointerdown', interact);
			if (active) appStore.registerTimelineJumpHandler(null);
			if (scrollTimer) clearTimeout(scrollTimer);
			if (edgeTimer) clearTimeout(edgeTimer);
			if (readingFrame !== null) cancelAnimationFrame(readingFrame);
			mediaView?.destroy();
			mapView?.destroy();
		};
	});

	$effect(() => {
		if (active) appStore.registerTimelineJumpHandler(ms => jump(ms));
	});

	$effect.pre(() => {
		if (!active) return;
		visible;
		untrack(() => {
			if (!viewport || pendingJump !== null) return;
			const anchor = readingCard();
			if (!anchor) return;
			// A backfill can move this card outside the original window. Recenter
			// only when it would be unmounted, leaving ordinary scrolls untouched.
			const key = anchor.dataset.feedKey;
			if (!paging && key && !visible.some(card => card.key === key) && cards.some(card => card.key === key)) {
				focusKey = key;
				target = Number(anchor.dataset.time);
				return;
			}
			const offset = anchor.getBoundingClientRect().top;
			void tick().then(() => {
				if (active && !disposed && pendingJump === null && anchor.isConnected) {
					viewport.scrollTop += anchor.getBoundingClientRect().top - offset;
					lastScrollTop = viewport.scrollTop;
				}
			});
		});
	});
	$effect(() => {
		if (!active) return;
		visible; loading;
		void tick().then(() => {
			if (!active || disposed) return;
			scrollToTarget();
			mediaView?.releaseDetached();
			mapView?.releaseDetached();
			scheduleEdgeCheck();
		});
	});
</script>

<div class="timeline-feed">
	<div class="feed-frame">
		{#if error}
			<div class="feed-error notice-row notice-danger" role="alert">
				<span>{error}</span>
				<button type="button" class="btn btn-sm" onclick={() => appStore.loadMoreTimeline()}>Retry</button>
			</div>
		{/if}
		<WeekHypothesisBanner timestampMs={viewedMs} {active} variant="feed" />
		<!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_noninteractive_element_interactions (The scroll region is keyboard-focusable; input only preserves the reader's scroll position.) -->
		<div class="feed-scroll" bind:this={viewport} role="region" aria-label="Timeline messages" tabindex="0"
			onkeydown={interact} onscroll={scrolled}>
			<div class="feed-list" class:has-entries={visible.length > 0 || loading} aria-busy={loading || paging}>
					{#if mediaView && mapView}
						{#each visible as card, i (card.key)}
							{#if i === 0 || dayKey(card.startMs) !== dayKey(visible[i - 1].startMs)}
								{@const label = feedDateLabel(card.startMs)}
								<h2 class="feed-date"><span class="date-badge">{label.date}</span><span class="weekday">{label.weekday}</span></h2>
							{/if}
							{#if 'entries' in card}
								<AllDayFeedGroup group={card} {mediaView} {mapView} />
							{:else}
								<FeedCard {card} {mediaView} {mapView} />
							{/if}
						{/each}
					{/if}
				{#if !visible.length && loading}
					<Skeleton variant="feed" count={4} label="Loading timeline" />
				{:else if !visible.length && !error}
					<div class="empty-state" role="status">No entries in {appStore.selectedWeekRange.weekId}</div>
				{/if}
			</div>
		</div>
		{#if loading && visible.length}<div class="osl-tl-loading-bar is-active" aria-hidden="true"></div>{/if}
	</div>
</div>

<style>
	.timeline-feed { --feed-bg: var(--bg-surface); position: relative; display: flex; flex: 1; flex-direction: column; min-width: 0; min-height: 0; overflow: hidden; background: var(--feed-bg); }
	.feed-frame { position: relative; isolation: isolate; flex: 1; display: flex; flex-direction: column; min-width: 0; min-height: 0; overflow: hidden; border-radius: var(--radius-xl); background: var(--feed-bg); }
	.feed-frame:has(> .feed-scroll:focus-visible)::after { content: ''; position: absolute; inset: 0; z-index: 30; border-radius: inherit; box-shadow: inset 0 0 0 var(--focus-ring-width) var(--focus-ring); pointer-events: none; }
	.feed-scroll { position: relative; flex: 1; min-width: 0; min-height: 0; overflow-x: hidden; overflow-y: auto; overflow-anchor: none; overscroll-behavior: contain; overscroll-behavior-x: none; touch-action: pan-y; -webkit-overflow-scrolling: touch; scroll-padding-block: 16px var(--dock-clearance, 48px); }
	.feed-scroll:focus-visible { outline: none; }
	.feed-list { --rail-x: 18px; --rail-gap: 20px; position: relative; display: flex; flex-direction: column; gap: 18px; max-width: 880px; margin: 0 auto; padding: 16px 16px max(48px, var(--dock-clearance, 48px)) calc(var(--rail-x) + var(--rail-gap)); }
	.feed-list.has-entries::before { content: ''; position: absolute; top: 38px; bottom: 28px; left: var(--rail-x); width: 2px; border-radius: var(--radius-pill); background: var(--bg-control); }
	.feed-date { position: relative; display: flex; align-items: baseline; gap: 10px; width: 100%; margin: 0; padding: 14px 0 6px; font-size: 18px; font-weight: 650; letter-spacing: -0.025em; }
	.feed-date::before { content: ''; position: absolute; top: 50%; left: calc(-1 * var(--rail-gap) - 4px); width: 10px; height: 10px; border-radius: 50%; background: var(--accent); transform: translateY(-50%); }
	.weekday { color: var(--text-muted); font-size: 13.5px; font-weight: 500; }
	.feed-error { width: min(856px, 100% - 32px); margin: 16px auto 0; justify-content: space-between; }
	.feed-error span { min-width: 0; overflow-wrap: anywhere; }
	.osl-tl-loading-bar.is-active::after { animation-delay: 180ms; transform: translateX(-100%); }
	@media (min-width: 640px) {
		.feed-list { --rail-x: 24px; --rail-gap: 28px; gap: 22px; padding: 20px 28px max(48px, var(--dock-clearance, 48px)) calc(var(--rail-x) + var(--rail-gap)); }
		.feed-list.has-entries::before { top: 42px; }
	}
</style>
