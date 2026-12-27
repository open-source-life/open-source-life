import { canHandleKey, consumeKey, plainKey } from '../keyboard';
import type { MediaAttachment, TimelineRecord } from '../api/types';

export type MediaKind = 'img' | 'audio' | 'video';

export function mediaKindFor(media: MediaAttachment): MediaKind | null {
	const mime = (media.mime || '').toLowerCase();
	if (mime.startsWith('image/')) return 'img';
	if (mime.startsWith('video/')) return 'video';
	if (mime.startsWith('audio/')) return 'audio';
	return null;
}

export function previewableMedia(record: TimelineRecord): MediaAttachment[] {
	return (record.media || []).filter((m) => mediaKindFor(m) !== null);
}

export function formatMediaDuration(seconds?: number): string {
	if (seconds === undefined || !Number.isFinite(seconds) || seconds < 0) return '';
	const total = Math.floor(seconds);
	if (total >= 3600) {
		return `${Math.floor(total / 3600)}:${String(Math.floor(total / 60) % 60).padStart(2, '0')}:${String(total % 60).padStart(2, '0')}`;
	}
	return `${Math.floor(total / 60)}:${String(total % 60).padStart(2, '0')}`;
}

const ICONS = {
	play: '<svg viewBox="0 0 24 24" width="24" height="24" fill="currentColor" stroke="none"><polygon points="7 4 20 12 7 20 7 4"/></svg>',
	pause: '<svg viewBox="0 0 24 24" width="24" height="24" fill="currentColor" stroke="none"><rect x="6" y="4" width="4" height="16" rx="2"/><rect x="14" y="4" width="4" height="16" rx="2"/></svg>',
	maximize: '<svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="15 3 21 3 21 9"/><polyline points="9 21 3 21 3 15"/><line x1="21" y1="3" x2="14" y2="10"/><line x1="3" y1="21" x2="10" y2="14"/></svg>',
	info: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4"/><path d="M12 8h.01"/></svg>',
	next: '<svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>'
} as const;

const SVG_NS = 'http://www.w3.org/2000/svg';
const MAX_WAVEFORM_BYTES = 16 * 1024 * 1024;
const WAVEFORM_BINS = 96;

// Bounded decoded waveform cache shared across scroll cycles
const waveformCache = new Map<string, number[]>();
const waveformPending = new Map<string, Promise<number[] | null>>();

export function clearWaveformCache() {
	waveformCache.clear();
	waveformPending.clear();
}
let waveformActive = 0;
const waveformQueue: Array<() => void> = [];

async function decodeAudioWaveform(url: string, cacheKey: string, sizeBytes?: number): Promise<number[] | null> {
	if (waveformCache.has(cacheKey)) return waveformCache.get(cacheKey)!;
	if (sizeBytes !== undefined && sizeBytes > MAX_WAVEFORM_BYTES) return null;
	if (typeof window === 'undefined' || typeof fetch !== 'function') return null;
	const AudioCtx =
		window.AudioContext ||
		(window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
	if (!AudioCtx) return null;

	const existing = waveformPending.get(cacheKey);
	if (existing) return existing;

	const task = (async () => {
		if (waveformActive >= 2) {
			await new Promise<void>((resolve) => waveformQueue.push(resolve));
		}
		waveformActive++;
		let ctx: AudioContext | null = null;
		try {
			const res = await fetch(url, { credentials: 'same-origin' });
			if (!res.ok) return null;
			const lenHeader = Number(res.headers.get('content-length') || 0);
			if (lenHeader > MAX_WAVEFORM_BYTES) return null;
			const buf = await res.arrayBuffer();
			if (buf.byteLength === 0 || buf.byteLength > MAX_WAVEFORM_BYTES) return null;
			ctx = new AudioCtx();
			const decoded = await ctx.decodeAudioData(buf.slice(0));
			const channel = decoded.getChannelData(0);
			if (!channel || channel.length === 0) return null;
			const peaks = new Array<number>(WAVEFORM_BINS).fill(0);
			const step = Math.max(1, Math.floor(channel.length / WAVEFORM_BINS));
			for (let b = 0; b < WAVEFORM_BINS; b++) {
				const start = b * step;
				const end = Math.min(channel.length, start + step);
				let maxVal = 0;
				// Subsample stride keeps decoding sub-millisecond on long recordings
				const stride = Math.max(1, Math.floor((end - start) / 64));
				for (let i = start; i < end; i += stride) {
					const v = Math.abs(channel[i]);
					if (v > maxVal) maxVal = v;
				}
				peaks[b] = maxVal;
			}
			const globalMax = Math.max(...peaks);
			const normalized = peaks.map((v) => (globalMax > 0 ? Math.round((v / globalMax) * 1000) / 1000 : 0));
			waveformCache.set(cacheKey, normalized);
			if (waveformCache.size > 128) {
				waveformCache.delete(waveformCache.keys().next().value!);
			}
			return normalized;
		} catch {
			return null;
		} finally {
			if (ctx) void ctx.close().catch(() => {});
			waveformActive--;
			waveformQueue.shift()?.();
			waveformPending.delete(cacheKey);
		}
	})();

	waveformPending.set(cacheKey, task);
	return task;
}

export function renderWaveformSvg(
	parent: HTMLElement,
	peaks: number[],
	onSeek?: (fraction: number) => void
): HTMLElement {
	parent.querySelector('.osl-tl-waveform')?.remove();
	const host = document.createElement('div');
	host.className = 'osl-tl-waveform';

	const svg = document.createElementNS(SVG_NS, 'svg');
	svg.setAttribute('viewBox', `0 0 ${peaks.length * 3} 64`);
	svg.setAttribute('preserveAspectRatio', 'none');
	svg.setAttribute('role', 'img');
	svg.setAttribute('aria-label', 'Audio waveform');

	const path = document.createElementNS(SVG_NS, 'path');
	path.setAttribute(
		'd',
		peaks
			.map((v, i) => {
				const h = Math.max(2, Math.min(1, Math.max(0, v)) * 58);
				return `M${i * 3 + 1} ${(64 - h) / 2}v${h}`;
			})
			.join('')
	);
	path.setAttribute('fill', 'none');
	path.setAttribute('stroke', 'currentColor');
	path.setAttribute('stroke-width', '1.8');
	path.setAttribute('stroke-linecap', 'round');

	svg.append(path);
	host.append(svg);

	if (onSeek) {
		host.addEventListener('click', (e) => {
			e.stopPropagation();
			const rect = host.getBoundingClientRect();
			if (rect.width > 0) {
				onSeek(Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width)));
			}
		});
	}

	parent.append(host);
	return host;
}

interface MediaNode {
	key: string;
	record: TimelineRecord;
	items: MediaAttachment[];
	index: number;
	title: string;
	element: HTMLElement;
	visual: HTMLElement;
	status: HTMLElement;
	duration: HTMLElement;
	playBtn: HTMLButtonElement;
	countEl?: HTMLElement;
	player?: HTMLMediaElement;
	seek?: HTMLInputElement;
	loaded: boolean;
	generation: number;
}

function positionKey(node: MediaNode) {
	const media = node.items[node.index];
	return `${node.key}\0${media.sha256 || media.id}`;
}

export interface TimelineMediaViewOptions {
	viewport: HTMLElement;
	mediaUrl: (id: string) => string;
	onSelectRecord: (record: TimelineRecord) => void;
	onHoverStart?: (e: MouseEvent, record: TimelineRecord, title: string) => void;
	onHoverMove?: (e: MouseEvent) => void;
	onHoverEnd?: () => void;
}

/**
 * Live interactive media preview cards for Timeline (image, video, audio).
 * Mirrors Open Source Life's TimelineMediaView: full-bleed visuals, in-place video/audio
 * playback with seek & waveform, multi-attachment cycling, and preserved players.
 */
export class TimelineMediaView {
	private nodes = new Map<string, MediaNode>();
	private positions = new Map<string, number>();
	private observer: IntersectionObserver | null = null;
	private active: MediaNode | null = null;
	private closed = false;
	private options: TimelineMediaViewOptions;

	constructor(options: TimelineMediaViewOptions) {
		this.options = options;
		if (typeof IntersectionObserver !== 'undefined') {
			this.observer = new IntersectionObserver(
				(entries) => {
					for (const entry of entries) {
						if (!entry.isIntersecting) continue;
						const key = (entry.target as HTMLElement).dataset.mediaKey || (entry.target as HTMLElement).dataset.recordId;
						const node = key ? this.nodes.get(key) : undefined;
						if (node && !node.loaded) {
							this.loadPreview(node);
						}
					}
				},
				{ root: options.viewport, rootMargin: '240px' }
			);
		}
	}

	getOrCreate(
		key: string,
		record: TimelineRecord,
		title: string,
		widthPx: number,
		heightPx: number
	): HTMLElement {
		const items = previewableMedia(record);
		let node = this.nodes.get(key);
		if (node) {
			// A record may be edited while its player is mounted. Keep playback
			// across reordering, but never show an old file in a new attachment's place.
			const current = node.items[node.index];
			const index = items.findIndex(item => current && item.id === current.id && item.mime === current.mime &&
				item.sha256 === current.sha256 && (item.local || item.remote) === (current.local || current.remote));
			if (index < 0) {
				this.observer?.unobserve(node.element);
				node.generation++;
				this.releasePlayer(node);
				node = undefined;
			} else {
				const updateCount = items.length !== node.items.length || index !== node.index;
				node.index = index;
				node.items = items;
				node.record = record;
				if (updateCount) this.updateAttachmentCount(node);
				if (node.title !== title) {
					node.title = title;
					node.element.setAttribute('aria-label', title);
					node.player?.setAttribute('aria-label', title);
					const image = node.visual.querySelector('img');
					if (image) image.alt = title;
				}
			}
		}
		if (!node) {
			node = this.createNode(key, record, items, title);
			this.nodes.set(key, node);
		}
		this.updateSizeClasses(node, widthPx, heightPx);
		if (!node.loaded) {
			if (this.observer) {
				this.observer.observe(node.element);
			} else {
				this.loadPreview(node);
			}
		}
		return node.element;
	}

	updateSize(key: string, widthPx: number, heightPx: number) {
		const node = this.nodes.get(key);
		if (node) this.updateSizeClasses(node, widthPx, heightPx);
	}

	isPlaying(key: string): boolean {
		const node = this.nodes.get(key);
		return Boolean(node?.player && (!node.player.paused || node.player.seeking));
	}

	releaseDetached() {
		for (const [id, node] of this.nodes) {
			if (!node.element.isConnected) {
				if (node.player && !node.player.paused) continue;
				this.observer?.unobserve(node.element);
				this.releasePlayer(node);
				this.nodes.delete(id);
			}
		}
	}

	destroy() {
		this.closed = true;
		this.observer?.disconnect();
		this.observer = null;
		for (const node of this.nodes.values()) {
			this.releasePlayer(node);
			node.element.remove();
		}
		this.nodes.clear();
		this.positions.clear();
		this.active = null;
	}

	private updateSizeClasses(node: MediaNode, widthPx: number, heightPx: number) {
		node.element.classList.toggle('is-tiny', widthPx < 64 || heightPx < 24);
		node.element.classList.toggle('is-short', heightPx < 64);
	}

	private createButton(
		parent: HTMLElement,
		iconHtml: string,
		label: string,
		cls: string,
		action: () => void
	): HTMLButtonElement {
		const btn = document.createElement('button');
		btn.type = 'button';
		btn.className = cls;
		btn.setAttribute('aria-label', label);
		btn.title = label;
		const iconWrap = document.createElement('span');
		iconWrap.className = 'osl-tl-media-icon';
		iconWrap.setAttribute('aria-hidden', 'true');
		iconWrap.innerHTML = iconHtml;
		btn.append(iconWrap);
		btn.addEventListener('click', (e) => {
			e.stopPropagation();
			action();
		});
		parent.append(btn);
		return btn;
	}

	private setButtonIcon(btn: HTMLButtonElement, iconHtml: string, label: string) {
		btn.setAttribute('aria-label', label);
		btn.title = label;
		const iconWrap = btn.querySelector('.osl-tl-media-icon');
		if (iconWrap) iconWrap.innerHTML = iconHtml;
	}

	private createNode(
		key: string,
		record: TimelineRecord,
		items: MediaAttachment[],
		title: string
	): MediaNode {
		const first = items[0];
		const kind = first ? mediaKindFor(first) || 'img' : 'img';

		const element = document.createElement('div');
		element.className = 'osl-tl-card osl-tl-media-card';
		element.dataset.mediaKey = key;
		element.dataset.recordId = record.id;
		element.dataset.mediaType = kind;
		element.setAttribute('role', 'group');
		element.setAttribute('aria-label', title);
		element.tabIndex = 0;

		const visual = document.createElement('div');
		visual.className = 'osl-tl-media-visual';
		const status = document.createElement('span');
		status.className = 'osl-tl-media-status';
		visual.append(status);
		element.append(visual);

		const duration = document.createElement('span');
		duration.className = 'osl-tl-media-duration';
		element.append(duration);

		const node: MediaNode = {
			key,
			record,
			items,
			index: 0,
			title,
			element,
			visual,
			status,
			duration,
			playBtn: null as unknown as HTMLButtonElement,
			loaded: false,
			generation: 0
		};

		// Info button opens full details in sidebar
		this.createButton(element, ICONS.info, 'Record details', 'osl-tl-media-btn osl-tl-media-info', () => {
			this.options.onSelectRecord(node.record);
		});

		if (items.length > 1) this.updateAttachmentCount(node);

		// Centered play/expand button
		node.playBtn = this.createButton(
			element,
			kind === 'img' ? ICONS.maximize : ICONS.play,
			kind === 'img' ? 'Open image' : `Play ${kind}`,
			'osl-tl-media-btn osl-tl-media-play',
			() => {
				const cur = node.items[node.index];
				const curKind = cur ? mediaKindFor(cur) : 'img';
				if (curKind === 'img') {
					this.options.onSelectRecord(node.record);
				} else {
					void this.togglePlay(node);
				}
			}
		);

		// Mount an initial lightweight <audio preload="none"> element immediately for audio records
		// so audio controls/playback preservation work immediately even before IntersectionObserver fires.
		if (kind === 'audio' && first && (first.local || first.remote)) {
			this.ensureAudioElement(node, first);
		}

		element.addEventListener('click', (e) => {
			const target = e.target as HTMLElement | null;
			if (target?.closest('button, input, audio, .osl-tl-waveform')) return;
			if (target?.closest('video')) {
				void this.togglePlay(node);
				return;
			}
			this.options.onSelectRecord(node.record);
		});
		element.addEventListener('keydown', (e) => {
			if (!canHandleKey(e)) return;
			if (e.target === element && (plainKey(e, 'Enter') || plainKey(e, ' '))) {
				e.preventDefault();
				this.options.onSelectRecord(node.record);
			}
			if (plainKey(e, 'Escape') && node.player && !node.player.paused) {
				consumeKey(e);
				node.player.pause();
				node.playBtn.focus();
			}
		});
		element.addEventListener('mouseenter', (e) => {
			this.options.onHoverStart?.(e, node.record, node.title);
		});
		element.addEventListener('mousemove', (e) => {
			this.options.onHoverMove?.(e);
		});
		element.addEventListener('mouseleave', () => {
			this.options.onHoverEnd?.();
		});

		return node;
	}

	private mediaSrc(media: MediaAttachment): string {
		return media.url || this.options.mediaUrl(media.id);
	}

	private updateAttachmentCount(node: MediaNode) {
		node.countEl?.remove();
		node.element.querySelector('.osl-tl-media-next')?.remove();
		if (node.items.length < 2) {
			node.countEl = undefined;
			return;
		}
		node.countEl = document.createElement('span');
		node.countEl.className = 'osl-tl-media-count';
		node.countEl.textContent = `${node.index + 1} / ${node.items.length}`;
		node.element.append(node.countEl);
		this.createButton(node.element, ICONS.next, `Next attachment (${node.items.length})`,
			'osl-tl-media-btn osl-tl-media-next', () => this.cycleAttachment(node));
	}

	private cycleAttachment(node: MediaNode) {
		if (node.items.length <= 1) return;
		this.releasePlayer(node);
		node.generation++;
		node.index = (node.index + 1) % node.items.length;
		node.loaded = false;
		node.visual.querySelector('img')?.remove();
		node.visual.querySelector('.osl-tl-waveform')?.remove();
		node.duration.textContent = '';
		node.status.textContent = '';
		if (node.countEl) {
			node.countEl.textContent = `${node.index + 1} / ${node.items.length}`;
		}
		this.loadPreview(node);
	}

	private loadPreview(node: MediaNode) {
		if (this.closed || node.loaded) return;
		node.loaded = true;
		const generation = node.generation;
		const media = node.items[node.index];
		if (!media) return;
		const kind = mediaKindFor(media) || 'img';

		node.element.dataset.mediaType = kind;
		node.element.classList.toggle('is-image', kind === 'img');
		this.setButtonIcon(
			node.playBtn,
			kind === 'img' ? ICONS.maximize : ICONS.play,
			kind === 'img' ? 'Open image' : `Play ${kind}`
		);

		const available = media.local || media.remote;
		if (!available) {
			node.status.textContent = 'Unavailable offline';
			node.element.classList.add('has-error');
			return;
		}
		node.element.classList.remove('has-error');
		const src = this.mediaSrc(media);

		if (kind === 'img') {
			node.visual.querySelector('img')?.remove();
			const img = document.createElement('img');
			img.src = src;
			img.alt = node.title;
			img.loading = 'lazy';
			img.decoding = 'async';
			img.addEventListener('load', () => {
				if (generation !== node.generation) return;
				node.status.textContent = '';
				node.element.classList.remove('has-error');
			});
			img.addEventListener('error', () => {
				if (generation !== node.generation) return;
				img.remove();
				node.status.textContent = 'Preview unavailable';
				node.element.classList.add('has-error');
			});
			node.visual.append(img);
			return;
		}

		if (kind === 'video') {
			this.ensureVideoElement(node, media, generation);
			return;
		}

		if (kind === 'audio') {
			this.ensureAudioElement(node, media);
			// Show compact title/filename hint if waveform isn't decoded yet
			if (!node.visual.querySelector('.osl-tl-waveform')) {
				const sizeBytes = media.size ? Number(media.size) : undefined;
				void decodeAudioWaveform(
					src,
					media.sha256 || media.id,
					Number.isFinite(sizeBytes) ? sizeBytes : undefined
				).then((peaks) => {
					if (this.closed || generation !== node.generation || !peaks) return;
					renderWaveformSvg(node.visual, peaks, (fraction) => {
						void this.seekAndPlay(node, fraction);
					});
				});
			}
		}
	}

	private ensureVideoElement(node: MediaNode, media: MediaAttachment, generation: number) {
		if (node.player && node.player.tagName === 'VIDEO') return node.player;
		const video = document.createElement('video');
		video.preload = 'auto';
		video.playsInline = true;
		video.setAttribute('playsinline', '');
		video.setAttribute('aria-label', node.title);
		video.src = this.mediaSrc(media);
		node.player = video;
		node.element.classList.add('is-preview-loading');
		node.visual.append(video);

		this.bindPlayerEvents(node, video, 'video', generation);
		video.load();
		return video;
	}

	private ensureAudioElement(node: MediaNode, media: MediaAttachment) {
		if (node.player && node.player.tagName === 'AUDIO') return node.player;
		const src = this.mediaSrc(media);
		const audio = document.createElement('audio');
		audio.preload = 'none';
		audio.setAttribute('aria-label', node.title);
		audio.src = src;
		node.player = audio;
		node.visual.append(audio);

		this.bindPlayerEvents(node, audio, 'audio', node.generation);
		return audio;
	}

	private bindPlayerEvents(
		node: MediaNode,
		player: HTMLMediaElement,
		kind: 'audio' | 'video',
		generation: number
	) {
		const posKey = positionKey(node);
		let previewSeeking = kind === 'video';
		const markPreviewReady = () => {
			if (kind !== 'video' || this.closed || generation !== node.generation) return;
			previewSeeking = false;
			node.element.classList.remove('is-preview-loading');
			node.element.classList.add('is-preview-ready');
			node.status.textContent = '';
		};

		player.addEventListener('loadedmetadata', () => {
			if (this.closed || generation !== node.generation) return;
			const saved = this.positions.get(posKey);
			if (saved && Number.isFinite(player.duration) && saved < player.duration) {
				player.currentTime = saved;
			} else if (kind === 'video' && player.paused && player.currentTime === 0 && Number.isFinite(player.duration) && player.duration > 0) {
				try {
					player.currentTime = Math.min(0.25, player.duration * 0.05);
				} catch {
					previewSeeking = false;
				}
			} else if (kind === 'video') previewSeeking = false;
			node.duration.textContent = formatMediaDuration(player.duration);
			if (kind === 'video' && player.readyState >= 2 && !previewSeeking) markPreviewReady();
		});

		player.addEventListener('loadeddata', () => {
			if (kind === 'video' && (!previewSeeking || player.currentTime > 0)) markPreviewReady();
		});
		player.addEventListener('seeked', markPreviewReady);
		player.addEventListener('playing', markPreviewReady);

		const ensureSeekBar = () => {
			if (node.seek) return node.seek;
			const seek = document.createElement('input');
			seek.type = 'range';
			seek.className = 'osl-tl-media-seek';
			seek.min = '0';
			seek.max = '1000';
			seek.step = '1';
			seek.value = '0';
			seek.setAttribute('aria-label', 'Seek');
			seek.addEventListener('click', (e) => e.stopPropagation());
			seek.addEventListener('input', (e) => {
				e.stopPropagation();
				if (Number.isFinite(player.duration) && player.duration > 0) {
					player.currentTime = (Number(seek.value) / 1000) * player.duration;
				}
			});
			node.element.append(seek);
			node.seek = seek;
			return seek;
		};

		player.addEventListener('timeupdate', () => {
			if (this.closed || generation !== node.generation) return;
			const dur = player.duration;
			if (Number.isFinite(dur) && dur > 0) {
				const seek = ensureSeekBar();
				seek.value = String(Math.round((player.currentTime / dur) * 1000));
				node.duration.textContent = `${formatMediaDuration(player.currentTime)} / ${formatMediaDuration(dur)}`;
				const wf = node.visual.querySelector<HTMLElement>('.osl-tl-waveform');
				if (wf) {
					wf.style.setProperty('--osl-wf-progress', `${(player.currentTime / dur) * 100}%`);
				}
			}
		});

		const syncState = () => {
			if (this.closed || generation !== node.generation) return;
			const playing = !player.paused && !player.ended;
			node.element.classList.toggle('is-playing', playing);
			if (playing) ensureSeekBar();
			this.setButtonIcon(
				node.playBtn,
				playing ? ICONS.pause : ICONS.play,
				`${playing ? 'Pause' : 'Play'} ${kind}`
			);
		};

		player.addEventListener('play', syncState);
		player.addEventListener('pause', syncState);
		player.addEventListener('ended', syncState);
		player.addEventListener('error', () => {
			if (this.closed || generation !== node.generation) return;
			node.status.textContent = 'Preview unavailable';
			node.element.classList.remove('is-preview-loading');
			node.element.classList.add('has-error');
			player.pause();
		});
	}

	private async togglePlay(node: MediaNode) {
		const media = node.items[node.index];
		if (!media) return;
		const available = media.local || media.remote;
		if (!available) {
			node.status.textContent = 'Unavailable offline';
			node.element.classList.add('has-error');
			return;
		}
		const kind = mediaKindFor(media);
		if (kind !== 'audio' && kind !== 'video') return;

		if (node.player && !node.player.paused) {
			node.player.pause();
			return;
		}

		if (this.active && this.active !== node) {
			this.active.player?.pause();
		}
		this.active = node;

		const player =
			kind === 'video'
				? this.ensureVideoElement(node, media, node.generation)
				: this.ensureAudioElement(node, media);

		// Start from the beginning when the player is paused on its initial preview frame.
		const posKey = positionKey(node);
		if (kind === 'video' && !this.positions.has(posKey) && player.currentTime > 0 && player.currentTime <= 0.6) {
			try {
				player.currentTime = 0;
			} catch {
				// ignore
			}
		}

		try {
			await player.play();
			node.status.textContent = '';
			node.element.classList.remove('has-error');
		} catch {
			node.status.textContent = 'Cannot play this format';
			node.element.classList.add('has-error');
		}
	}

	private async seekAndPlay(node: MediaNode, fraction: number) {
		if (!node.player || node.player.paused) {
			await this.togglePlay(node);
		}
		const player = node.player;
		if (!player) return;
		const applySeek = () => {
			if (Number.isFinite(player.duration) && player.duration > 0) {
				player.currentTime = fraction * player.duration;
			}
		};
		if (player.readyState >= 1) applySeek();
		else player.addEventListener('loadedmetadata', applySeek, { once: true });
	}

	private releasePlayer(node: MediaNode) {
		if (node.player) {
			const posKey = positionKey(node);
			if (Number.isFinite(node.player.currentTime) && node.player.currentTime > 0) {
				this.positions.set(posKey, node.player.currentTime);
				if (this.positions.size > 200) {
					this.positions.delete(this.positions.keys().next().value!);
				}
			}
			node.player.pause();
			node.player.removeAttribute('src');
			node.player.load();
			node.player.remove();
			node.player = undefined;
		}
		node.seek?.remove();
		node.seek = undefined;
		node.element.classList.remove('is-playing', 'is-preview-loading', 'is-preview-ready');
		if (this.active === node) this.active = null;
	}
}
