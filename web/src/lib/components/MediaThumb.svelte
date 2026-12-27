<script lang="ts">
	import type { ItemMediaPreview } from '../item-preview';
	import { formatMediaDuration } from '../timeline/media-view';
	import Icon from './Icon.svelte';

	interface Props {
		media: ItemMediaPreview;
		variant?: 'card' | 'compact';
	}

	let { media, variant = 'card' }: Props = $props();

	let hostEl: HTMLElement | undefined = $state();
	let inView = $state(typeof IntersectionObserver === 'undefined');
	let videoReady = $state(false);
	let loadError = $state(false);
	let durationText = $state('');

	$effect(() => {
		// Reset preview state when attachment changes
		void media.attachment.id;
		void media.url;
		videoReady = false;
		loadError = false;
		durationText = '';
	});

	$effect(() => {
		if (media.kind !== 'video' || inView || !hostEl) return;
		if (typeof IntersectionObserver === 'undefined' || hostEl.getBoundingClientRect().height === 0) {
			inView = true;
			return;
		}
		const observer = new IntersectionObserver(
			(entries) => {
				if (entries.some((entry) => entry.isIntersecting)) {
					inView = true;
					observer.disconnect();
				}
			},
			{ rootMargin: '240px' }
		);
		observer.observe(hostEl);
		return () => observer.disconnect();
	});

	function handleVideoMetadata(event: Event) {
		const el = event.currentTarget as HTMLVideoElement;
		if (Number.isFinite(el.duration) && el.duration > 0) {
			durationText = formatMediaDuration(el.duration);
			if (el.currentTime === 0) {
				try {
					el.currentTime = Math.min(0.25, el.duration * 0.05);
				} catch {
					// Keep initial decoded frame if seeking before range fetch fails
				}
			}
		}
		if (el.readyState >= 2) {
			videoReady = true;
		}
	}

	function handleVideoReady() {
		videoReady = true;
	}

	const videoSrc = $derived(media.url.includes('#') ? media.url : `${media.url}#t=0.1`);
</script>

{#if media.kind === 'image' || media.kind === 'video'}
	<div
		bind:this={hostEl}
		class="media-thumb"
		class:is-compact={variant === 'compact'}
		class:is-video={media.kind === 'video'}
		class:is-ready={videoReady}
		aria-hidden="true"
	>
		<div class="thumb-placeholder">
			{#if media.kind === 'image' || !media.available || loadError}
				<Icon name={media.kind === 'video' ? 'video' : 'eye'} size={variant === 'compact' ? 18 : 22} />
				{#if !media.available && variant === 'card'}
					<span class="thumb-offline">Offline</span>
				{/if}
			{/if}
		</div>

		{#if media.available && !loadError}
			{#if media.kind === 'image'}
				<img
					src={media.url}
					alt=""
					loading="lazy"
					decoding="async"
					class="thumb-media"
					onerror={() => (loadError = true)}
				/>
			{:else if inView}
				<video
					src={videoSrc}
					muted
					playsinline
					preload="metadata"
					disablepictureinpicture
					class="thumb-media thumb-video"
					class:is-visible={videoReady}
					onloadedmetadata={handleVideoMetadata}
					onloadeddata={handleVideoReady}
					onseeked={handleVideoReady}
					onerror={() => (loadError = true)}
				></video>
			{/if}
		{/if}

		{#if media.kind === 'video' && (videoReady || (media.available && !loadError))}
			<span class="thumb-play" class:is-centered={!videoReady && variant === 'card'}>
				<Icon name="play" size={variant === 'compact' ? 12 : 16} />
			</span>
		{/if}

		{#if durationText && variant === 'card'}
			<span class="thumb-badge thumb-duration tabular">{durationText}</span>
		{/if}

		{#if media.extraCount > 0}
			<span class="thumb-badge thumb-count tabular">+{media.extraCount}</span>
		{/if}
	</div>
{:else if media.kind === 'audio'}
	<div class="media-strip is-audio" class:is-card={variant === 'card'} class:is-compact={variant === 'compact'} aria-hidden="true">
		<span class="strip-icon">
			<Icon name="mic" size={variant === 'card' ? 18 : 16} />
		</span>
		<svg class="audio-bars" viewBox="0 0 96 24" preserveAspectRatio="none">
			{#each [6, 12, 18, 10, 20, 14, 8, 16, 22, 12, 15, 9, 19, 13, 7, 16, 11, 18, 9, 14] as h, i}
				<rect x={i * 4.8 + 1} y={(24 - h) / 2} width="2.4" height={h} rx="1.2" fill="currentColor" />
			{/each}
		</svg>
		{#if !media.available}
			<span class="strip-meta">Offline</span>
		{:else if media.sizeLabel}
			<span class="strip-meta tabular">{media.sizeLabel}</span>
		{/if}
	</div>
{:else}
	<div class="media-strip is-file" class:is-compact={variant === 'compact'} aria-hidden="true">
		<span class="strip-icon">
			<Icon name="paperclip" size={15} />
		</span>
		<span class="strip-name">{media.attachment.name || 'Attachment'}</span>
		{#if media.extraCount > 0}
			<span class="strip-meta tabular">+{media.extraCount}</span>
		{:else if media.sizeLabel}
			<span class="strip-meta tabular">{media.sizeLabel}</span>
		{/if}
	</div>
{/if}

<style>
	.media-thumb {
		position: relative;
		width: 100%;
		aspect-ratio: 16 / 9;
		overflow: hidden;
		border-radius: var(--radius-sm);
		background: var(--bg-elevated);
		color: var(--text-faint);
		flex-shrink: 0;
	}
	.media-thumb.is-compact {
		width: 76px;
		height: 54px;
		aspect-ratio: auto;
		border-radius: var(--radius-xs);
	}
	.thumb-placeholder {
		position: absolute;
		inset: 0;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 4px;
		color: var(--text-faint);
	}
	.thumb-offline {
		font-size: 11px;
		font-weight: 500;
		color: var(--text-faint);
	}
	.thumb-media {
		position: absolute;
		inset: 0;
		width: 100%;
		height: 100%;
		object-fit: cover;
		display: block;
	}
	.thumb-video {
		opacity: 0;
		transition: opacity var(--motion-effect-fast);
	}
	.thumb-video.is-visible {
		opacity: 1;
	}
	.thumb-play {
		position: absolute;
		left: 10px;
		bottom: 10px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		border-radius: var(--radius-pill);
		background: rgba(14, 19, 25, 0.78);
		color: #ffffff;
	}
	.thumb-play.is-centered {
		left: 50%;
		bottom: auto;
		top: 50%;
		width: 40px;
		height: 40px;
		transform: translate(-50%, -50%);
	}
	.thumb-play :global(svg) {
		transform: translateX(1px);
	}
	.media-thumb.is-compact .thumb-play {
		left: 50%;
		bottom: auto;
		top: 50%;
		width: 24px;
		height: 24px;
		transform: translate(-50%, -50%);
	}
	.thumb-badge {
		position: absolute;
		padding: 2px 7px;
		border-radius: var(--radius-pill);
		background: rgba(14, 19, 25, 0.78);
		color: #ffffff;
		font-size: 11px;
		font-weight: 600;
		line-height: 1.4;
	}
	.thumb-duration {
		right: 10px;
		bottom: 10px;
	}
	.thumb-count {
		top: 8px;
		right: 8px;
	}
	.media-thumb.is-compact .thumb-count {
		top: 4px;
		right: 4px;
		padding: 1px 5px;
		font-size: 10px;
	}

	.media-strip {
		position: relative;
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-width: 0;
		padding: 10px 12px;
		border-radius: var(--radius-sm);
		background: var(--bg-elevated);
		color: var(--text-secondary);
	}
	.media-strip.is-audio.is-card {
		aspect-ratio: 16 / 9;
		flex-direction: column;
		justify-content: center;
		gap: 12px;
		padding: 16px 20px;
	}
	.media-strip.is-audio.is-card .strip-icon {
		width: 36px;
		height: 36px;
	}
	.media-strip.is-audio.is-card .audio-bars {
		flex: 0 0 auto;
		width: 100%;
		max-width: 200px;
		height: 28px;
	}
	.media-strip.is-audio.is-card .strip-meta {
		position: absolute;
		right: 10px;
		bottom: 8px;
	}
	.media-strip.is-compact {
		padding: 6px 10px;
		gap: 8px;
	}
	.strip-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border-radius: var(--radius-pill);
		background: var(--tone-accent-bg);
		color: var(--tone-accent-on-container);
		flex-shrink: 0;
	}
	.media-strip.is-compact .strip-icon {
		width: 24px;
		height: 24px;
	}
	.audio-bars {
		flex: 1;
		min-width: 0;
		height: 22px;
		color: var(--md-sys-color-primary);
		opacity: 0.78;
	}
	.strip-name {
		flex: 1;
		min-width: 0;
		font-size: var(--type-label);
		font-weight: 500;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.strip-meta {
		flex-shrink: 0;
		font-size: 11px;
		color: var(--text-faint);
		white-space: nowrap;
	}

	@media (prefers-reduced-motion: reduce) {
		.thumb-video {
			transition: none;
		}
	}
</style>
