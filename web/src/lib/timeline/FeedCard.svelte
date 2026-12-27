<script lang="ts">
	import type { FeedCard } from './feed';
	import type { TimelineMediaView } from './media-view';
	import type { TimelineMapView } from './map-view';
	import { populateRecordCard } from './card-view';
	import { streamColor } from '../registry/stream';
	import { formatShortTime } from '../registry/formatting';
	import { appStore } from '../state/store.svelte';

	let { card, mediaView, mapView, grouped = false }: {
		card: FeedCard; mediaView: TimelineMediaView; mapView: TimelineMapView; grouped?: boolean;
	} = $props();
	const time = (ms: number) => formatShortTime(new Date(ms).toISOString());

	function render(host: HTMLElement, value: FeedCard) {
		let current = value;
		let textSignature = '';
		function update(next: FeedCard) {
			current = next;
			let element: HTMLElement;
			if (next.mediaKind) {
				textSignature = '';
				const height = next.mediaKind === 'audio' ? 80 : 280;
				element = mediaView.getOrCreate(next.key, next.record, next.presentation.primary, host.clientWidth || 560, height);
				element.style.height = `${height}px`;
			} else if (next.mapPoints?.length) {
				textSignature = '';
				element = mapView.getOrCreate(next.key, next.record, next.mapPoints, host.clientWidth || 560, 260, next.presentation.preview?.approximate);
				element.style.height = '260px';
			} else {
				const signature = JSON.stringify([next.stream.label, next.presentation]);
				if (textSignature === signature) return;
				textSignature = signature;
				let button = host.querySelector<HTMLButtonElement>(':scope > button.osl-tl-card');
				if (!button) {
					button = document.createElement('button');
					button.type = 'button';
					button.className = 'osl-tl-card';
					button.addEventListener('click', () => appStore.openRecordFromTimeline(current.record));
				}
				button.setAttribute('aria-label', [next.stream.label, next.presentation.primary, next.presentation.secondary].filter(Boolean).join(' · '));
				button.replaceChildren();
				populateRecordCard(button, next.presentation, 'feed');
				element = button;
			}
			if (host.firstChild !== element) host.replaceChildren(element);
		}
		update(value);
		return { update };
	}
</script>

<article class="feed-entry" data-feed-key={grouped ? undefined : card.key} data-time={grouped ? undefined : card.startMs}
	style:--stream-color={streamColor(card.stream)}
	class:has-artwork={Boolean(card.presentation.preview?.artwork)}
	class:selected={appStore.selectedTimelineId === card.record.id}
	class:is-planned={card.presentation.status === 'planned' || card.presentation.primary.startsWith('Planned · ') || card.presentation.secondary?.startsWith('Planned') === true}>
	<button type="button" class="feed-meta" onclick={() => appStore.openRecordFromTimeline(card.record)}>
		{#if !grouped}<time class="pill time-badge" datetime={card.record.event_time || undefined}>
			{card.isAllDay ? 'All day' : time(card.startMs)}{#if !card.isAllDay && card.endMs > card.startMs}–{time(card.endMs)}{/if}
		</time>{/if}
		<span class="feed-source"><span class="status-dot source-dot"></span>{card.stream.label}</span>
	</button>
	<div class="feed-body" use:render={card}></div>
</article>

<style>
	.feed-entry { width: 100%; min-width: 0; padding: 20px 22px; background: var(--bg-card); border: 0; border-radius: var(--radius-xl); contain: layout style; transition: background var(--motion-effect-fast); }
	.feed-entry:hover, .feed-entry:focus-within { background: var(--bg-card-hover); }
	.feed-meta { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; max-width: 100%; min-height: 32px; margin-bottom: 12px; padding: 0; border-radius: var(--radius-md); color: var(--text-secondary); font-size: 12.5px; text-align: left; overflow-wrap: anywhere; transition: background var(--motion-effect-fast), color var(--motion-effect-fast); }
	.feed-meta:hover { color: var(--text-primary); }
	.feed-meta:active { background: var(--state-pressed); }
	.feed-source { display: inline-flex; align-items: center; gap: 6px; min-width: 0; }
	.source-dot { margin-left: 3px; background: var(--stream-color); }
	.time-badge { font-variant-numeric: tabular-nums; background: var(--bg-surface); }
	.feed-body :global(.osl-tl-card) { position: relative; width: 100%; min-height: 24px; padding: 0; border: 0; border-radius: var(--radius-md); overflow: visible; background: transparent; box-shadow: none; transition: background var(--motion-effect-fast); }
	.feed-body :global(.osl-tl-card:focus-visible) { outline-offset: var(--focus-ring-offset); }
	.feed-body :global(.osl-tl-card:active) { background: var(--state-pressed); }
	.feed-body :global(.osl-tl-card-title) { display: block; font-size: 16px; font-weight: 600; line-height: 1.4; white-space: pre-wrap; }
	.feed-body :global(.osl-tl-card-sub) { display: block; font-size: 13.5px; line-height: 1.5; white-space: pre-wrap; margin-top: 6px; color: var(--text-muted); }
	.feed-body :global(.osl-tl-card-row) { align-items: flex-start; gap: 14px; }
	.has-artwork .feed-body :global(.osl-tl-art) { order: 2; width: 64px; height: 64px; border-radius: var(--radius-sm); }
	.feed-body :global(.osl-tl-media-card), .feed-body :global(.osl-tl-map-card) { border-radius: var(--radius-md); overflow: hidden; background: var(--bg-subtle); }
	.feed-entry.is-planned { background: var(--tone-info-bg); color: var(--tone-info-on-container); }
	.feed-entry.is-planned:hover, .feed-entry.is-planned:focus-within { background: var(--tone-info-bg-hover); }
	.feed-entry.is-planned .feed-meta,
	.feed-entry.is-planned .feed-meta:hover { color: var(--tone-info-on-container); }
	.feed-entry.is-planned .time-badge { background: color-mix(in srgb, var(--tone-info-on-container) 12%, transparent); color: var(--tone-info-on-container); }
	.feed-entry.is-planned .feed-body :global(.osl-tl-card-title) { color: var(--tone-info-on-container); }
	.feed-entry.is-planned .feed-body :global(.osl-tl-card-sub),
	.feed-entry.is-planned .feed-body :global(.osl-tl-card-meta),
	.feed-entry.is-planned .feed-body :global(.osl-tl-type-icon) { color: var(--tone-info-muted); }
	.feed-entry.selected { background: var(--tone-accent-surface); color: var(--tone-accent-on-container); }
	.feed-entry.selected:hover, .feed-entry.selected:focus-within { background: var(--tone-accent-bg-hover); }
	.feed-entry.selected .feed-meta,
	.feed-entry.selected .feed-meta:hover { color: var(--tone-accent-on-container); }
	.feed-entry.selected .time-badge { background: color-mix(in srgb, var(--tone-accent-on-container) 12%, transparent); color: var(--tone-accent-on-container); }
	.feed-entry.selected .feed-body :global(.osl-tl-card-title) { color: var(--tone-accent-on-container); }
	.feed-entry.selected .feed-body :global(.osl-tl-card-sub),
	.feed-entry.selected .feed-body :global(.osl-tl-card-meta),
	.feed-entry.selected .feed-body :global(.osl-tl-type-icon) { color: var(--tone-accent-muted); }
	@media (min-width: 640px) {
		.feed-entry { padding: 24px 28px; }
		.feed-meta { font-size: 13px; gap: 8px; margin-bottom: 14px; }
		.feed-body :global(.osl-tl-card-title) { font-size: 17px; }
		.feed-body :global(.osl-tl-card-sub) { font-size: 14px; }
		.feed-body :global(.osl-tl-card-row) { gap: 18px; }
		.has-artwork .feed-body :global(.osl-tl-art) { width: 92px; height: 92px; }
	}
</style>
