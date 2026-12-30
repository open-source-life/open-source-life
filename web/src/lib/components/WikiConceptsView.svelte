<script lang="ts">
	import type { ConceptsDrawing } from '../api/types';
	import Icon from './Icon.svelte';

	interface Props {
		drawing: ConceptsDrawing;
		embedded?: boolean;
		resourceUrl: (resource: string) => string;
	}

	let { drawing, embedded = false, resourceUrl }: Props = $props();

	let hasVector = $derived(
		(drawing.strokes?.length ?? 0) > 0 ||
			(drawing.images?.length ?? 0) > 0 ||
			(drawing.texts?.length ?? 0) > 0
	);
	let hasThumbnail = $derived(Boolean(drawing.thumbnail));
	let mode = $state<'canvas' | 'preview'>('canvas');

	let canvasEl: HTMLCanvasElement | undefined = $state();
	let stageEl: HTMLDivElement | undefined = $state();
	let zoom = $state(1);
	let panX = $state(0);
	let panY = $state(0);
	let fitZoom = $state(1);
	let dragging = $state(false);
	let dragOrigin = { x: 0, y: 0, panX: 0, panY: 0 };
	let loadedImages = $state<Record<string, HTMLImageElement>>({});

	let summaryText = $derived.by(() => {
		const parts: string[] = [];
		const strokes = drawing.strokes?.length ?? 0;
		const images = drawing.images?.length ?? 0;
		if (strokes > 0) parts.push(`${strokes.toLocaleString()} ${strokes === 1 ? 'stroke' : 'strokes'}`);
		if (images > 0) parts.push(`${images} ${images === 1 ? 'image' : 'images'}`);
		if ((drawing.layer_count ?? 0) > 1) parts.push(`${drawing.layer_count} layers`);
		return parts.join(' · ') || 'Preview';
	});

	$effect(() => {
		void drawing;
		mode = hasVector ? 'canvas' : 'preview';
	});

	$effect(() => {
		const imgs = drawing.images ?? [];
		if (imgs.length === 0 || typeof Image === 'undefined') {
			loadedImages = {};
			return;
		}
		let cancelled = false;
		const next: Record<string, HTMLImageElement> = {};
		for (const item of imgs) {
			if (!item.resource || next[item.resource]) continue;
			const el = new Image();
			el.onload = () => {
				if (cancelled) return;
				loadedImages = { ...loadedImages, [item.resource]: el };
			};
			el.src = resourceUrl(item.resource);
		}
		return () => {
			cancelled = true;
		};
	});

	function applyAffine(x: number, y: number, t?: number[]): [number, number] {
		if (!t || t.length < 6) return [x, y];
		return [t[0] * x + t[2] * y + t[4], t[1] * x + t[3] * y + t[5]];
	}

	function computeBounds(d: ConceptsDrawing): { minX: number; minY: number; maxX: number; maxY: number } | null {
		let minX = Infinity;
		let minY = Infinity;
		let maxX = -Infinity;
		let maxY = -Infinity;
		const expand = (x: number, y: number, pad = 0) => {
			if (!Number.isFinite(x) || !Number.isFinite(y)) return;
			if (x - pad < minX) minX = x - pad;
			if (y - pad < minY) minY = y - pad;
			if (x + pad > maxX) maxX = x + pad;
			if (y + pad > maxY) maxY = y + pad;
		};

		for (const s of d.strokes ?? []) {
			const pad = Math.max(1, (s.width || 2) * 0.5);
			const pts = s.points ?? [];
			for (let i = 0; i + 1 < pts.length; i += 2) {
				const [tx, ty] = applyAffine(pts[i], pts[i + 1], s.transform);
				expand(tx, ty, pad);
			}
		}
		for (const img of d.images ?? []) {
			const hw = (img.width || 100) / 2;
			const hh = (img.height || 100) / 2;
			const corners: [number, number][] = [
				[-hw, -hh],
				[hw, -hh],
				[hw, hh],
				[-hw, hh]
			];
			for (const [cx, cy] of corners) {
				const [tx, ty] = img.transform
					? applyAffine(cx, cy, img.transform)
					: [img.x + cx, img.y + cy];
				expand(tx, ty);
			}
		}
		for (const t of d.texts ?? []) {
			const [tx, ty] = t.transform ? applyAffine(0, 0, t.transform) : [t.x, t.y];
			expand(tx, ty, 24);
		}
		if (!Number.isFinite(minX) || !Number.isFinite(minY)) return null;
		return { minX, minY, maxX, maxY };
	}

	function fitToViewport() {
		if (!stageEl) return;
		const rect = stageEl.getBoundingClientRect();
		const width = rect.width || 720;
		const height = rect.height || 460;
		const bounds = computeBounds(drawing);
		if (!bounds) {
			zoom = 1;
			fitZoom = 1;
			panX = width / 2;
			panY = height / 2;
			return;
		}
		const bw = Math.max(20, bounds.maxX - bounds.minX);
		const bh = Math.max(20, bounds.maxY - bounds.minY);
		const pad = 32;
		const scale = Math.min((width - pad * 2) / bw, (height - pad * 2) / bh);
		const clamped = Math.max(0.05, Math.min(8, Number.isFinite(scale) ? scale : 1));
		const cx = bounds.minX + bw / 2;
		const cy = bounds.minY + bh / 2;
		fitZoom = clamped;
		zoom = clamped;
		panX = width / 2 - cx * clamped;
		panY = height / 2 - (height - cy) * clamped;
	}

	function renderCanvas() {
		if (!canvasEl || !stageEl || mode !== 'canvas') return;
		const ctx = canvasEl.getContext('2d');
		if (!ctx) return;
		const rect = stageEl.getBoundingClientRect();
		const logicalW = Math.max(1, Math.floor(rect.width || 720));
		const logicalH = Math.max(1, Math.floor(rect.height || 460));
		const dpr = typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1;

		const targetW = Math.round(logicalW * dpr);
		const targetH = Math.round(logicalH * dpr);
		if (canvasEl.width !== targetW || canvasEl.height !== targetH) {
			canvasEl.width = targetW;
			canvasEl.height = targetH;
		}

		ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
		ctx.fillStyle = drawing.background || '#f9f9f9';
		ctx.fillRect(0, 0, logicalW, logicalH);

		ctx.save();
		ctx.translate(panX, panY);
		ctx.scale(zoom, zoom);
		// Concepts uses a bottom-left origin; flip Y-axis to match Canvas top-left.
		ctx.translate(0, logicalH);
		ctx.scale(1, -1);

		for (const item of drawing.images ?? []) {
			const img = loadedImages[item.resource];
			if (!img) continue;
			ctx.save();
			if (item.transform && item.transform.length >= 6) {
				const [a, b, c, d, tx, ty] = item.transform;
				ctx.transform(a, b, c, d, tx, ty);
			} else {
				ctx.translate(item.x, item.y);
			}
			ctx.scale(1, -1);
			ctx.drawImage(img, -item.width / 2, -item.height / 2, item.width, item.height);
			ctx.restore();
		}

		ctx.lineCap = 'round';
		ctx.lineJoin = 'round';
		for (const stroke of drawing.strokes ?? []) {
			const pts = stroke.points ?? [];
			if (pts.length < 2) continue;
			ctx.save();
			if (stroke.transform && stroke.transform.length >= 6) {
				const [a, b, c, d, tx, ty] = stroke.transform;
				ctx.transform(a, b, c, d, tx, ty);
			}
			ctx.lineWidth = stroke.width || 2;
			ctx.strokeStyle = stroke.color || '#000000';
			ctx.beginPath();
			ctx.moveTo(pts[0], pts[1]);
			if (pts.length === 2) {
				ctx.lineTo(pts[0] + 0.01, pts[1]);
			} else {
				for (let i = 2; i + 1 < pts.length; i += 2) {
					ctx.lineTo(pts[i], pts[i + 1]);
				}
			}
			if (stroke.closed) ctx.closePath();
			ctx.stroke();
			ctx.restore();
		}

		for (const t of drawing.texts ?? []) {
			if (!t.text) continue;
			ctx.save();
			if (t.transform && t.transform.length >= 6) {
				const [a, b, c, d, tx, ty] = t.transform;
				ctx.transform(a, b, c, d, tx, ty);
			} else {
				ctx.translate(t.x, t.y);
			}
			ctx.scale(1, -1);
			ctx.fillStyle = t.color || '#111111';
			ctx.font = `${t.font_size || 16}px sans-serif`;
			ctx.fillText(t.text, 0, 0);
			ctx.restore();
		}

		ctx.restore();
	}

	$effect(() => {
		void drawing;
		if (mode !== 'canvas' || !stageEl) return;
		fitToViewport();
		renderCanvas();
		if (typeof ResizeObserver === 'undefined') return;
		const ro = new ResizeObserver(() => {
			renderCanvas();
		});
		ro.observe(stageEl);
		return () => ro.disconnect();
	});

	$effect(() => {
		void zoom;
		void panX;
		void panY;
		void loadedImages;
		void mode;
		renderCanvas();
	});

	function zoomBy(factor: number, cx?: number, cy?: number) {
		if (!stageEl) return;
		const rect = stageEl.getBoundingClientRect();
		const anchorX = cx ?? (rect.width || 720) / 2;
		const anchorY = cy ?? (rect.height || 460) / 2;
		const nextZoom = Math.max(0.05, Math.min(20, zoom * factor));
		const ratio = nextZoom / zoom;
		panX = anchorX - (anchorX - panX) * ratio;
		panY = anchorY - (anchorY - panY) * ratio;
		zoom = nextZoom;
	}

	function handlePointerDown(e: PointerEvent) {
		if (e.button !== 0 || mode !== 'canvas') return;
		dragging = true;
		dragOrigin = { x: e.clientX, y: e.clientY, panX, panY };
		(e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
	}

	function handlePointerMove(e: PointerEvent) {
		if (!dragging) return;
		panX = dragOrigin.panX + (e.clientX - dragOrigin.x);
		panY = dragOrigin.panY + (e.clientY - dragOrigin.y);
	}

	function handlePointerUp(e: PointerEvent) {
		if (!dragging) return;
		dragging = false;
		try {
			(e.currentTarget as HTMLElement).releasePointerCapture(e.pointerId);
		} catch {
			// Ignore if pointer capture already released.
		}
	}

	function handleWheel(e: WheelEvent) {
		if (mode !== 'canvas' || !stageEl) return;
		if (!e.ctrlKey && !e.metaKey && embedded) return;
		e.preventDefault();
		const rect = stageEl.getBoundingClientRect();
		zoomBy(e.deltaY < 0 ? 1.15 : 1 / 1.15, e.clientX - rect.left, e.clientY - rect.top);
	}

	let relativeZoomPct = $derived(Math.round((zoom / (fitZoom || 1)) * 100));
</script>

<div class="concepts-shell" class:is-embedded={embedded}>
	<div class="concepts-bar">
		<span class="concepts-meta tabular">{summaryText}</span>

		<div class="concepts-controls">
			{#if mode === 'canvas' && hasVector}
				<div class="concepts-zoom" role="group" aria-label="Zoom controls">
					<button
						type="button"
						class="btn btn-sm btn-icon"
						aria-label="Zoom out"
						onclick={() => zoomBy(1 / 1.25)}
					>
						<Icon name="minus" size={14} />
					</button>
					<button
						type="button"
						class="btn btn-sm concepts-zoom-pct tabular"
						aria-label="Fit drawing"
						title="Fit drawing to view"
						onclick={fitToViewport}
					>
						{relativeZoomPct}%
					</button>
					<button
						type="button"
						class="btn btn-sm btn-icon"
						aria-label="Zoom in"
						onclick={() => zoomBy(1.25)}
					>
						<Icon name="plus" size={14} />
					</button>
				</div>
			{/if}

			{#if hasVector && hasThumbnail}
				<div class="concepts-mode" role="tablist" aria-label="Concepts view mode">
					<button
						type="button"
						role="tab"
						class="concepts-tab"
						class:is-active={mode === 'canvas'}
						aria-selected={mode === 'canvas'}
						onclick={() => (mode = 'canvas')}
					>
						Canvas
					</button>
					<button
						type="button"
						role="tab"
						class="concepts-tab"
						class:is-active={mode === 'preview'}
						aria-selected={mode === 'preview'}
						onclick={() => (mode = 'preview')}
					>
						Preview
					</button>
				</div>
			{/if}
		</div>
	</div>

	{#if mode === 'canvas' && hasVector}
		<div
			bind:this={stageEl}
			class="concepts-viewport"
			class:is-dragging={dragging}
			role="region"
			aria-label="Concepts infinite canvas"
			onpointerdown={handlePointerDown}
			onpointermove={handlePointerMove}
			onpointerup={handlePointerUp}
			onpointercancel={handlePointerUp}
			onwheel={handleWheel}
			ondblclick={fitToViewport}
		>
			<canvas bind:this={canvasEl} class="concepts-canvas"></canvas>
		</div>
	{:else if hasThumbnail && drawing.thumbnail}
		<div class="concepts-preview-stage">
			<img
				class="concepts-preview-img"
				src={resourceUrl(drawing.thumbnail)}
				alt="Concepts drawing preview"
			/>
		</div>
	{:else}
		<div class="concepts-empty">Empty Concepts drawing</div>
	{/if}
</div>

<style>
	.concepts-shell {
		display: flex;
		flex-direction: column;
		gap: 12px;
		width: 100%;
		min-width: 0;
	}

	.concepts-shell.is-embedded {
		margin: 16px 0;
		padding: 14px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
	}

	.concepts-bar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		flex-wrap: wrap;
	}

	.concepts-meta {
		font-size: 12px;
		font-weight: 600;
		padding: 4px 12px;
		border-radius: var(--radius-pill);
		background: var(--surface-container);
		color: var(--text-muted);
	}

	.concepts-controls,
	.concepts-mode,
	.concepts-zoom {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-wrap: wrap;
	}

	.concepts-mode,
	.concepts-zoom {
		padding: 2px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-low);
	}

	.concepts-zoom-pct {
		min-width: 52px;
		padding-inline: 8px;
		font-size: 12px;
	}

	.concepts-tab {
		height: var(--btn-h-sm);
		padding: 0 14px;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		font-size: 13.5px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.concepts-tab:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.concepts-tab:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.concepts-tab.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}

	.concepts-viewport {
		position: relative;
		width: 100%;
		height: min(68vh, 680px);
		min-height: 360px;
		border-radius: var(--radius-xl);
		overflow: hidden;
		background: var(--surface-container-low);
		cursor: grab;
		touch-action: none;
	}

	.concepts-shell.is-embedded .concepts-viewport {
		height: 400px;
		min-height: 280px;
	}

	.concepts-viewport.is-dragging {
		cursor: grabbing;
		user-select: none;
	}

	.concepts-canvas {
		display: block;
		width: 100%;
		height: 100%;
	}

	.concepts-preview-stage {
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 16px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
	}

	.concepts-preview-img {
		max-width: 100%;
		max-height: 74vh;
		border-radius: var(--radius-lg);
		object-fit: contain;
	}

	.concepts-empty {
		padding: 28px 16px;
		text-align: center;
		font-size: 13px;
		color: var(--text-muted);
	}

	@media (prefers-reduced-motion: reduce) {
		.concepts-tab {
			transition: none;
		}
	}
</style>
