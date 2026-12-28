import { TimeRail } from './time-rail';
import { canHandleKey, consumeKey, plainKey } from '../keyboard';
import { VERTICAL_OVERSCAN, groupByStream, ViewportIndex } from './viewport';
import { timelineEdges } from './load';
import type { OverviewBucket, StreamDefinition, TimelineRecord } from '../api/types';
import { resolveRenderer, streamColor } from '../registry/stream';
import { displayUnit } from '../registry/currency';
import { formatDateHeading, formatDurationMs, formatExactTimestamp, formatShortTime } from '../registry/formatting';
import { populateRecordCard } from './card-view';
import { TimelineMapView } from './map-view';
import { TimelineMediaView } from './media-view';
import {

	clampZoom,
	COMPACT_TIME_RAIL_WIDTH,
	computeTimelineCanvas,
	computeTimelineWindow,
	DEFAULT_ZOOM,
	domScrollTopToVirtualScrollTop,
	HEADER_HEIGHT,
	MINUTE_MS,
	resolveTimelineCanvasBounds,
	TIME_RAIL_WIDTH,
	virtualScrollTopToDomScrollTop,
	type TimelineBoundsMs,
	type TimelineCanvasLayout
} from './geometry';
import {
	baseWidthForRenderedColumnWidth,
	captureHorizontalScrollAnchor,
	clampColumnWidthPx,
	clampColumnWidthScale,
	columnWidthForStream,
	COMPACT_VIEWPORT_BREAKPOINT_PX,
	computeAutoFitColumnWidth,
	computeStickyPinnedCount,
	effectiveColumnWidth,
	aggregateMetricValues,
	formatMetricValue,
	layoutMetricPoints,
	metricAggregateFor,
	layoutOverviewBuckets,
	layoutStreamCards,
	MAX_COLUMN_WIDTH_PX,
	MIN_COLUMN_WIDTH_PX,
	remapHorizontalScrollPosition,
	resolveHorizontalScrollAnchor,
	resolveOrderedStreams,
	resolveWheelPinchIntent,
	type HorizontalScrollAnchor,
	type MetricPoint,
	type PositionedBucket,
	type PositionedCard
} from './layout';

export interface TimelineRenderInput {
	streams: StreamDefinition[];
	records: TimelineRecord[];
	overview: OverviewBucket[];
	bounds?: TimelineBoundsMs | null;
	columnOrder: string[];
	pinnedColumns: string[];
	hiddenColumns: string[];
	columnWidthScale: number;
	columnWidths: Record<string, number>;
	centerMs: number;
	zoom: number;
	loading: boolean;
	selectedId?: string;
	nowMs?: number;
	mediaUrl: (id: string) => string;
}

export interface TimelineCallbacks {
	onInteraction?: () => void;
	onRangeNeeded: (startMs: number, endMs: number, centerMs: number, zoom: number) => void;
	onSelectRecord: (record: TimelineRecord) => void;
	onSelectBucket: (bucket: OverviewBucket) => void;
	onTogglePin: (streamId: string) => void;
	onReorderColumns: (newOrder: string[]) => void;
	onSendColumnToEnd: (streamId: string) => void;
	onViewportChange: (centerMs: number, zoom: number) => void;
	onColumnWidthScaleChange: (scale: number) => void;
	onResizeColumn: (streamId: string, renderedWidthPx: number) => void;
	onResetColumnWidth: (streamId: string) => void;
}

type WebKitGestureEvent = UIEvent & {
	scale?: number;
	clientX?: number;
	clientY?: number;
	shiftKey?: boolean;
};

const SVG_NS = 'http://www.w3.org/2000/svg';

const EMPTY_RECORDS: TimelineRecord[] = [];
const EMPTY_BUCKETS: OverviewBucket[] = [];

const HORIZONTAL_OVERSCAN = 240;

type ColumnContent =
	| { kind: 'cards'; index: ViewportIndex<PositionedCard> }
	| { kind: 'buckets'; index: ViewportIndex<PositionedBucket> }
	| { kind: 'metric'; index: ViewportIndex<MetricPoint>; min: number; max: number; unit: string };
type ColumnCache = {
	records: TimelineRecord[]; buckets: OverviewBucket[]; stream: StreamDefinition;
	width: number; start: number; zoom: number; content: ColumnContent; paintKey?: string;
	liveNowMs?: number;
	svgRange?: [number, number];
	lastCoordShift?: number;
	lastWidth?: number;
};

/**
 * Imperative DOM/SVG Timeline controller mounted ONCE inside TimelineCanvas.svelte.
 * Preserves scroll position, column drag state, and active HTMLMediaElement playback across updates.
 */
export class TimelineController {
	private root: HTMLElement;
	private viewport: HTMLElement;
	private grid: HTMLElement;
	private tooltip: HTMLElement;
	private callbacks: TimelineCallbacks;

	private canvas: TimelineCanvasLayout = computeTimelineCanvas(0, MINUTE_MS * 60, DEFAULT_ZOOM);
	private fetchStartMs = 0;
	private fetchEndMs = 0;
	private domScrollTop = 0;
	private virtualScrollTop = 0;
	private coordShift = 0;
	private currentInput: TimelineRenderInput | null = null;
	private renderFrame: number | null = null;
	private suppressFrame: number | null = null;
	private layoutPending = false;
	private destroyed = false;
	private groupedStreams: StreamDefinition[] | null = null;
	private streamsById = new Map<string, StreamDefinition>();
	private groupedRecords: TimelineRecord[] | null = null;
	private groupedBuckets: OverviewBucket[] | null = null;
	private columnCache = new Map<string, ColumnCache>();
	private cardData = new WeakMap<HTMLElement, PositionedCard>();
	private expandedAllDayGroups = new Set<string>();
	private readonly rail = new TimeRail();
	private loadingTimer: ReturnType<typeof setTimeout> | null = null;
	private virtualPaintTop = HEADER_HEIGHT;
	private virtualPaintBottom = HEADER_HEIGHT;

	// Interactive preview controllers (live video/audio/image and Leaflet maps)
	private mediaView: TimelineMediaView;
	private mapView: TimelineMapView;
	private columnElements = new Map<string, HTMLElement>();
	private timeRailEl: HTMLElement;
	private visibleTimeEl: HTMLElement;
	private hourLinesEl: HTMLElement;
	private nowLineEl: HTMLElement;
	private loadingBarEl: HTMLElement;

	private lastEmittedCenter = 0;
	private lastRangeRequestAt = 0;
	private lastInteractionAt = 0;
	private scrollDebounce: ReturnType<typeof setTimeout> | null = null;
	private rangeDebounce: ReturnType<typeof setTimeout> | null = null;
	private wheelRangeDebounce: ReturnType<typeof setTimeout> | null = null;
	private nowTimer: ReturnType<typeof setInterval> | null = null;
	private lastNowDomY: number | null = null;
	private suppressScrollSync = false;
	private initialScrolled = false;
	private resizeObserver: ResizeObserver | null = null;
	private lastViewportWidth = 0;
	private lastViewportHeight = 0;
	private lastScrollLeft = 0;
	private anchoredCenterMs: number | null = null;
	private horizontalAnchor: HorizontalScrollAnchor | null = null;
	private pendingHorizontalRestore = false;
	private pendingResizeRangeCheck = false;
	private lastInputLayoutSig = '';
	private lastInputBounds: TimelineBoundsMs | null = null;
	private lastRenderedRailWidth = TIME_RAIL_WIDTH;

	// Pinch & modifier state (wheel, WebKit GestureEvent, and 2-finger touch)
	private pinchDistance = 0;
	private shiftKeyPressed = false;
	private gestureActive = false;
	private gestureLastScale = 1;

	// Google Sheets-style pointer column drag state (zero HTML5 DnD lag/freeze)
	private dragState: {
		streamId: string;
		label: string;
		color: string;
		pointerId: number;
		startX: number;
		startY: number;
		currentX: number;
		grabOffsetX: number;
		colWidth: number;
		isTouch: boolean;
		armed: boolean;
		holdTimer: ReturnType<typeof setTimeout> | null;
		headerEl: HTMLElement | null;
		active: boolean;
		targetIndex: number;
		orderedIds: string[];
		ghostEl: HTMLElement | null;
		guideEl: HTMLElement | null;
		rafId: number | null;
	} | null = null;
	private lastRenderedOrder: string[] = [];
	private lastRenderedStreams: StreamDefinition[] = [];
	private lastRenderedWidths: number[] = [];
	private lastRenderedPinnedCount = 0;
	private lastRenderedStickyPinnedCount = 0;
	private lastRecordsByStream = new Map<string, TimelineRecord[]>();
	private lastBucketsByStream = new Map<string, OverviewBucket[]>();
	private textMeasureCtx: CanvasRenderingContext2D | null | undefined = undefined;

	// Google Sheets-style pointer column resize state
	private resizeState: {
		streamId: string;
		pointerId: number;
		startX: number;
		startScrollLeft: number;
		startWidth: number;
		currentWidth: number;
		colIndex: number;
		isPinned: boolean;
		guideEl: HTMLElement;
	} | null = null;

	constructor(root: HTMLElement, callbacks: TimelineCallbacks) {
		this.root = root;
		this.callbacks = callbacks;

		this.viewport = document.createElement('div');
		this.viewport.className = 'osl-tl-viewport';
		this.viewport.tabIndex = 0;
		this.viewport.setAttribute('role', 'region');
		this.viewport.setAttribute('aria-label', 'Timeline grid');

		this.loadingBarEl = document.createElement('div');
		this.loadingBarEl.className = 'osl-tl-loading-bar';
		this.loadingBarEl.setAttribute('aria-hidden', 'true');

		this.grid = document.createElement('div');
		this.grid.className = 'osl-tl-grid';

		this.hourLinesEl = document.createElement('div');
		this.hourLinesEl.className = 'osl-tl-lines';

		this.timeRailEl = document.createElement('div');
		this.timeRailEl.className = 'osl-tl-rail';

		const railHead = document.createElement('div');
		railHead.className = 'osl-tl-rail-head';
		this.visibleTimeEl = document.createElement('span');
		this.visibleTimeEl.className = 'osl-tl-visible-time';
		railHead.append(this.visibleTimeEl);

		this.nowLineEl = document.createElement('div');
		this.nowLineEl.className = 'osl-tl-now';
		this.nowLineEl.style.display = 'none';

		// Keep both sticky axes in the same grid. Nesting headers inside the tall,
		// horizontally sticky columns makes WebKit repaint them during scrolling.
		this.grid.append(this.hourLinesEl, this.timeRailEl, railHead, this.nowLineEl);
		this.viewport.append(this.grid);

		this.tooltip = document.createElement('div');
		this.tooltip.className = 'osl-tl-tooltip';
		this.tooltip.hidden = true;

		this.root.append(this.loadingBarEl, this.viewport, this.tooltip);

		this.mediaView = new TimelineMediaView({
			viewport: this.viewport,
			mediaUrl: (id) => (this.currentInput ? this.currentInput.mediaUrl(id) : `/api/v1/media/${encodeURIComponent(id)}`),
			onSelectRecord: (record) => this.callbacks.onSelectRecord(record),
			onHoverStart: (e, record, title) => {
				const srcId = typeof record.provenance?.timeline_source_stream === 'string' ? record.provenance.timeline_source_stream : '';
				const srcLabel = srcId ? this.streamsById.get(srcId)?.label || (typeof record.provenance?.source === 'string' ? record.provenance.source : '') : '';
				const timeLine = [srcLabel, formatExactTimestamp(record.event_time)].filter(Boolean).join(' · ');
				const lines = [title, timeLine];
				this.showRawTooltip(e, lines.join('\n'));
			},
			onHoverMove: (e) => this.moveTooltip(e),
			onHoverEnd: () => this.hideTooltip()
		});

		this.mapView = new TimelineMapView({
			viewport: this.viewport,
			onSelectRecord: (record) => this.callbacks.onSelectRecord(record)
		});

		this.bindEvents();

		this.nowTimer = setInterval(() => this.updateNowLine(), 30_000);
	}

	private bindEvents() {
		this.grid.addEventListener('click', this.handleCardEvent);
		this.grid.addEventListener('mouseenter', this.handleCardEvent, true);
		this.grid.addEventListener('mousemove', this.handleCardEvent);
		this.grid.addEventListener('mouseleave', this.handleCardEvent, true);
		this.viewport.addEventListener('scroll', this.handleScroll, { passive: true });
		this.viewport.addEventListener('wheel', this.handleWheel, { passive: false });
		this.viewport.addEventListener('gesturestart', this.handleGestureStart, { passive: false });
		this.viewport.addEventListener('gesturechange', this.handleGestureChange, { passive: false });
		this.viewport.addEventListener('gestureend', this.handleGestureEnd, { passive: false });
		this.viewport.addEventListener('pointerdown', this.handleViewportPointerDown, { passive: true });
		this.viewport.addEventListener('mouseleave', this.handleViewportMouseLeave, { passive: true });
		this.viewport.addEventListener('touchstart', this.handleTouchStart, { passive: true });
		this.viewport.addEventListener('touchmove', this.handleTouchMove, { passive: false });
		this.viewport.addEventListener('touchend', this.handleTouchEnd, { passive: true });
		window.addEventListener('keydown', this.handleModifierKeyDown, true);
		window.addEventListener('keyup', this.handleModifierKeyUp, true);
		window.addEventListener('blur', this.handleWindowBlur);
		window.addEventListener('resize', this.handleWindowResize);
		document.addEventListener('visibilitychange', this.handleVisibilityChange);

		if (typeof ResizeObserver !== 'undefined') {
			this.resizeObserver = new ResizeObserver(() => {
				// Resizing columns can add a scrollbar. Writing layout inside this
				// callback would resize the observed element again in WebKit.
				const { clientWidth, clientHeight } = this.viewport;
				if (clientWidth && clientHeight &&
					(clientWidth !== this.lastViewportWidth || clientHeight !== this.lastViewportHeight)) {
					this.scheduleRender(false);
				}
			});
			this.resizeObserver.observe(this.viewport);
		}
	}

	update(input: TimelineRenderInput) {
		this.currentInput = input;
		this.viewport.setAttribute('aria-busy', String(input.loading));
		if (!input.loading) {
			if (this.loadingTimer) clearTimeout(this.loadingTimer);
			this.loadingTimer = null;
			this.loadingBarEl.classList.remove('is-active');
		} else if (!this.loadingTimer && !this.loadingBarEl.classList.contains('is-active')) {
			this.loadingTimer = setTimeout(() => {
				this.loadingTimer = null;
				if (!this.destroyed && this.currentInput?.loading) this.loadingBarEl.classList.add('is-active');
			}, 180);
		}

		// Initialize fixed known canvas height once; chunk loads & scrolling NEVER alter canvas height or scrollTop.
		if (!this.initialScrolled) {
			this.initializeCanvas(input.centerMs, input.zoom, input.bounds);
		} else {
			this.syncViewportSize();
			const nextZoom = clampZoom(input.zoom);
			const hasBounds = Boolean(
				input.bounds &&
				Number.isFinite(input.bounds.startMs) &&
				Number.isFinite(input.bounds.endMs) &&
				input.bounds.endMs > input.bounds.startMs
			);
			const boundsChanged = hasBounds && (
				!this.lastInputBounds ||
				input.bounds!.startMs !== this.lastInputBounds.startMs ||
				input.bounds!.endMs !== this.lastInputBounds.endMs
			);
			if (boundsChanged && input.bounds) {
				this.lastInputBounds = { startMs: input.bounds.startMs, endMs: input.bounds.endMs };
				const resolved = this.resolveBounds(input.bounds, input.centerMs);
				this.applyCanvasGeometry(resolved.startMs, resolved.endMs, nextZoom);
				this.anchoredCenterMs = input.centerMs;
				this.scrollToCenterMs(input.centerMs);
				this.requestChunkForCenter(input.centerMs, nextZoom);
			} else if (Math.abs(nextZoom - this.canvas.zoom) > 1e-9) {
				this.syncScrollMetrics();
				const centerMs = this.anchoredCenterMs ?? this.getViewportCenterMs();
				this.applyCanvasGeometryForZoom(nextZoom);
				this.anchoredCenterMs = centerMs;
				this.scrollToCenterMs(centerMs);
				this.requestChunkForCenter(centerMs, nextZoom);
			}
		}
		this.scheduleRender();
	}

	/** Explicit programmatic jump (e.g. "Now", Date picker, Zoom preset/step, URL navigation). */
	scrollToTimestamp(targetMs: number, zoom?: number) {
		if (!this.currentInput) return;
		const nextZoom = clampZoom(zoom ?? this.currentInput.zoom);
		this.currentInput = { ...this.currentInput, centerMs: targetMs, zoom: nextZoom };

		if (!this.initialScrolled) {
			this.initializeCanvas(targetMs, nextZoom, this.currentInput.bounds);
			this.scheduleRender();
			return;
		}

		this.syncViewportSize();

		// Only expand fixed canvas bounds if an explicit jump targets a date outside the known span.
		let startMs = this.canvas.startMs;
		let endMs = this.canvas.endMs;
		let boundsExpanded = false;
		if (targetMs < startMs || targetMs > endMs) {
			const expanded = resolveTimelineCanvasBounds(
				{ startMs: Math.min(startMs, targetMs), endMs: Math.max(endMs, targetMs) },
				targetMs
			);
			startMs = Math.min(startMs, expanded.startMs);
			endMs = Math.max(endMs, expanded.endMs);
			boundsExpanded = startMs !== this.canvas.startMs || endMs !== this.canvas.endMs;
		}

		if (boundsExpanded || Math.abs(nextZoom - this.canvas.zoom) > 1e-9) {
			this.applyCanvasGeometry(startMs, endMs, nextZoom);
		}

		this.anchoredCenterMs = targetMs;
		this.scrollToCenterMs(targetMs);
		this.requestChunkForCenter(targetMs, nextZoom);
		this.scheduleRender();
	}

	private resolveBounds(bounds: TimelineBoundsMs | null | undefined, centerMs: number): TimelineBoundsMs {
		// Keep explicit single-week (<= 8 day) canvas bounds exact instead of padding out to a full year,
		// so the scrollbar matches the selected week and the entire week loads immediately in one shot.
		if (
			bounds &&
			Number.isFinite(bounds.startMs) &&
			Number.isFinite(bounds.endMs) &&
			bounds.endMs > bounds.startMs &&
			bounds.endMs - bounds.startMs <= 8 * 24 * 60 * MINUTE_MS
		) {
			return { startMs: bounds.startMs, endMs: bounds.endMs };
		}
		return resolveTimelineCanvasBounds(bounds, centerMs);
	}

	private initializeCanvas(centerMs: number, zoom: number, bounds?: TimelineBoundsMs | null) {
		this.lastInputBounds =
			bounds && Number.isFinite(bounds.startMs) && Number.isFinite(bounds.endMs) && bounds.endMs > bounds.startMs
				? { startMs: bounds.startMs, endMs: bounds.endMs }
				: null;
		const resolved = this.resolveBounds(bounds, centerMs);
		this.applyCanvasGeometry(resolved.startMs, resolved.endMs, zoom);
		this.lastViewportWidth = this.viewport.clientWidth;
		this.lastViewportHeight = this.viewport.clientHeight;
		this.lastScrollLeft = this.viewport.scrollLeft;
		this.anchoredCenterMs = centerMs;
		this.horizontalAnchor = this.lastScrollLeft <= 0.5 ? { kind: 'start' } : null;
		this.initialScrolled = true;
		this.scrollToCenterMs(centerMs);
		this.requestChunkForCenter(centerMs, this.canvas.zoom);
	}

	private applyCanvasGeometryForZoom(zoom: number) {
		this.applyCanvasGeometry(this.canvas.startMs, this.canvas.endMs, zoom);
	}

	private applyCanvasGeometry(startMs: number, endMs: number, zoom: number) {
		const next = computeTimelineCanvas(startMs, endMs, zoom);
		const heightChanged = next.domHeight !== this.canvas.domHeight || !this.grid.style.height;
		this.canvas = next;
		if (heightChanged) {
			this.grid.style.height = `${this.canvas.domHeight}px`;
		}
	}

	private msToVirtualY(ms: number): number {
		return HEADER_HEIGHT + ((ms - this.canvas.startMs) / MINUTE_MS) * this.canvas.zoom;
	}

	private virtualYToMs(virtualY: number): number {
		return this.canvas.startMs + ((virtualY - HEADER_HEIGHT) / this.canvas.zoom) * MINUTE_MS;
	}

	private armSuppressScrollSync() {
		this.suppressScrollSync = true;
		if (this.suppressFrame !== null) cancelAnimationFrame(this.suppressFrame);
		this.suppressFrame = requestAnimationFrame(() => {
			this.suppressFrame = null;
			this.suppressScrollSync = false;
			if (this.pendingResizeRangeCheck) {
				this.pendingResizeRangeCheck = false;
				if (this.currentInput && !this.destroyed && this.initialScrolled && !this.wheelRangeDebounce) {
					this.syncScrollMetrics();
					this.maybeFetchChunkForViewport(this.getViewportCenterMs(), this.currentInput.zoom);
				}
			}
		});
	}

	private syncScrollMetrics() {
		const vh = this.viewport.clientHeight || 760;
		const nextDom = this.viewport.scrollTop;
		if (this.suppressScrollSync && Math.abs(nextDom - this.domScrollTop) <= 0.5) {
			return;
		}
		this.domScrollTop = nextDom;
		this.virtualScrollTop = domScrollTopToVirtualScrollTop(this.domScrollTop, this.canvas, vh);
		this.coordShift = this.canvas.compressed ? this.virtualScrollTop - this.domScrollTop : 0;
	}

	private scrollToVirtualTop(desiredVirtualScrollTop: number) {
		const vh = this.viewport.clientHeight || 760;
		const maxVirtual = Math.max(0, this.canvas.virtualHeight - vh);
		const clampedVirtual = Math.max(0, Math.min(maxVirtual, desiredVirtualScrollTop));
		const desiredDom = virtualScrollTopToDomScrollTop(clampedVirtual, this.canvas, vh);
		this.armSuppressScrollSync();
		this.viewport.scrollTop = desiredDom;
		const actualDom = this.viewport.scrollTop;
		this.domScrollTop = actualDom;
		this.virtualScrollTop = clampedVirtual;
		this.coordShift = this.canvas.compressed ? clampedVirtual - actualDom : 0;
	}

	private applyHorizontalScrollLeft(targetScrollLeft: number) {
		const next = Math.max(0, targetScrollLeft);
		if (Math.abs(next - this.viewport.scrollLeft) > 0.5) {
			this.armSuppressScrollSync();
			this.viewport.scrollLeft = next;
		}
		this.lastScrollLeft = this.viewport.scrollLeft;
	}

	private scrollToCenterMs(centerMs: number, updateLastEmitted = true) {
		const vh = this.viewport.clientHeight || 760;
		const targetVirtualY = this.msToVirtualY(centerMs);
		const desiredVirtualScrollTop = targetVirtualY - HEADER_HEIGHT - (vh - HEADER_HEIGHT) * 0.5;
		this.scrollToVirtualTop(desiredVirtualScrollTop);
		if (updateLastEmitted) {
			this.lastEmittedCenter = centerMs;
		}
	}

	private syncViewportSize(): { resized: boolean; widthChanged: boolean; heightChanged: boolean } {
		if (!this.initialScrolled) {
			return { resized: false, widthChanged: false, heightChanged: false };
		}
		const vw = this.viewport.clientWidth;
		const vh = this.viewport.clientHeight;
		// Ignore transient 0x0 measurements (e.g. hidden/minimized window) so saved position is never lost.
		if (vw <= 0 || vh <= 0) {
			return { resized: false, widthChanged: false, heightChanged: false };
		}

		const widthChanged = vw !== this.lastViewportWidth;
		const heightChanged = vh !== this.lastViewportHeight;
		if (!widthChanged && !heightChanged) {
			return { resized: false, widthChanged: false, heightChanged: false };
		}

		if (this.anchoredCenterMs === null) {
			const prevVh = this.lastViewportHeight > 0 ? this.lastViewportHeight : vh;
			const centerVirtualY = this.virtualScrollTop + HEADER_HEIGHT + (prevVh - HEADER_HEIGHT) * 0.5;
			this.anchoredCenterMs = Math.max(
				this.canvas.startMs,
				Math.min(this.canvas.endMs, this.virtualYToMs(centerVirtualY))
			);
		}
		if (this.horizontalAnchor === null && this.lastRenderedOrder.length > 0) {
			this.horizontalAnchor = captureHorizontalScrollAnchor(
				this.lastScrollLeft,
				this.lastRenderedOrder,
				this.lastRenderedWidths,
				this.lastRenderedStickyPinnedCount,
				this.lastRenderedRailWidth || this.getRailWidth()
			);
		}

		this.lastViewportWidth = vw;
		this.lastViewportHeight = vh;

		if (heightChanged) {
			// If a genuine user scroll happened just before resizing, flush its saved center before cancelling the debounce.
			if (this.scrollDebounce) {
				clearTimeout(this.scrollDebounce);
				this.scrollDebounce = null;
				if (
					this.currentInput &&
					this.anchoredCenterMs !== null &&
					Math.abs(this.anchoredCenterMs - this.lastEmittedCenter) > 1
				) {
					this.lastEmittedCenter = this.anchoredCenterMs;
					this.callbacks.onViewportChange(this.anchoredCenterMs, this.currentInput.zoom);
				}
			}
			this.scrollToCenterMs(this.anchoredCenterMs, false);
			this.pendingResizeRangeCheck = true;
		}
		if (widthChanged) {
			this.pendingHorizontalRestore = true;
		}
		return { resized: true, widthChanged, heightChanged };
	}

	private handleWindowResize = () => {
		this.handleViewportResize();
	};

	private handleViewportResize() {
		if (!this.currentInput || this.destroyed || !this.initialScrolled) return;
		const { resized, widthChanged } = this.syncViewportSize();
		if (!resized) return;
		this.applyResizeRender(widthChanged);
	}

	private applyResizeRender(widthChanged: boolean) {
		if (!this.currentInput || this.destroyed || !this.initialScrolled) return;
		const doFullLayout = widthChanged || this.layoutPending || this.lastRenderedStreams.length === 0;
		if (this.renderFrame !== null) {
			cancelAnimationFrame(this.renderFrame);
			this.renderFrame = null;
		}
		this.layoutPending = false;
		this.syncScrollMetrics();
		if (doFullLayout) {
			this.render(this.currentInput, false);
		} else {
			this.rail.render(this.canvas, this.coordShift, this.virtualScrollTop, this.viewport.clientHeight, this.timeRailEl, this.hourLinesEl, (y) => this.virtualYToMs(y));
			this.updateNowLine();
			this.renderVisibleColumns(this.currentInput);
		}
		this.updateVisibleTimeIndicator(this.getViewportCenterMs());
	}

	private getViewportCenterMs(): number {
		if (!this.currentInput || !this.initialScrolled) return this.currentInput?.centerMs ?? Date.now();
		const vh = this.viewport.clientHeight || 760;
		const centerVirtualY = this.virtualScrollTop + HEADER_HEIGHT + (vh - HEADER_HEIGHT) * 0.5;
		const ms = this.virtualYToMs(centerVirtualY);
		return Math.max(this.canvas.startMs, Math.min(this.canvas.endMs, ms));
	}

	private getVisibleTimeRange(): { startMs: number; endMs: number } {
		const vh = this.viewport.clientHeight || 760;
		const topVirtualY = this.virtualScrollTop + HEADER_HEIGHT;
		const bottomVirtualY = this.virtualScrollTop + vh;
		return {
			startMs: Math.max(this.canvas.startMs, this.virtualYToMs(topVirtualY)),
			endMs: Math.min(this.canvas.endMs, this.virtualYToMs(bottomVirtualY))
		};
	}

	private maybeFetchChunkForViewport(centerMs: number, zoom: number) {
		const { startMs: visStart, endMs: visEnd } = this.getVisibleTimeRange();
		const visSpan = Math.max(MINUTE_MS * 30, visEnd - visStart);
		const margin = visSpan * 0.65;
		const edges = timelineEdges(visStart, visEnd, this.fetchStartMs, this.fetchEndMs, margin);
		const needEarlier = edges.before && this.fetchStartMs > this.canvas.startMs;
		const needLater = edges.after && this.fetchEndMs < this.canvas.endMs;
		if (!needEarlier && !needLater) return;

		const completelyOutside = visEnd < this.fetchStartMs || visStart > this.fetchEndMs;
		const now = performance.now();
		const recentlyFetched = now - this.lastRangeRequestAt < 90;

		if (completelyOutside || recentlyFetched) {
			if (this.rangeDebounce) clearTimeout(this.rangeDebounce);
			this.rangeDebounce = setTimeout(() => {
				this.rangeDebounce = null;
				if (!this.currentInput || this.destroyed) return;
				this.syncScrollMetrics();
				this.requestChunkForCenter(this.getViewportCenterMs(), this.currentInput.zoom);
			}, 90);
		} else {
			this.requestChunkForCenter(centerMs, zoom);
		}
	}

	private requestChunkForCenter(centerMs: number, zoom: number) {
		if (this.rangeDebounce) {
			clearTimeout(this.rangeDebounce);
			this.rangeDebounce = null;
		}
		// When the canvas is bounded to a single week (<= 8 days), load the entire week
		// immediately in one shot so scrolling inside the week never stalls to fetch chunks.
		const fullSpan = this.canvas.endMs - this.canvas.startMs;
		let startMs: number;
		let endMs: number;
		if (fullSpan > 0 && fullSpan <= 8 * 24 * 60 * MINUTE_MS) {
			startMs = this.canvas.startMs;
			endMs = this.canvas.endMs;
		} else {
			const vh = this.viewport.clientHeight || 760;
			const win = computeTimelineWindow(centerMs, zoom, vh);
			startMs = Math.max(this.canvas.startMs, win.startMs);
			endMs = Math.min(this.canvas.endMs, win.endMs);
		}
		if (endMs <= startMs) return;
		this.fetchStartMs = startMs;
		this.fetchEndMs = endMs;
		this.lastRangeRequestAt = performance.now();
		this.callbacks.onRangeNeeded(startMs, endMs, centerMs, zoom);
	}

	private handleModifierKeyDown = (e: KeyboardEvent) => {
		if (e.key === 'Shift') {
			this.shiftKeyPressed = true;
		}
	};

	private handleModifierKeyUp = (e: KeyboardEvent) => {
		if (e.key === 'Shift') {
			this.shiftKeyPressed = false;
		}
	};

	private handleWindowBlur = () => {
		this.shiftKeyPressed = false;
		this.gestureActive = false;
		this.gestureLastScale = 1;
	};

	private handleVisibilityChange = () => {
		if (document.hidden) {
			this.shiftKeyPressed = false;
			this.gestureActive = false;
			this.gestureLastScale = 1;
		}
	};

	// One set of listeners serves all visible text cards. Enter and leave do
	// not bubble, so capture them only on the card itself, ignoring its children.
	private handleCardEvent = (e: MouseEvent) => {
		if (!(e.target instanceof Element)) return;
		const direct = e.type === 'mouseenter' || e.type === 'mouseleave';
		const button = direct ? e.target : e.target.closest('button.osl-tl-card');
		if (!(button instanceof HTMLButtonElement) || !button.classList.contains('osl-tl-card')) return;
		const card = this.cardData.get(button);
		if (!card) return;
		switch (e.type) {
			case 'click': this.callbacks.onSelectRecord(card.record); break;
			case 'mouseenter': this.showTooltip(e, card); break;
			case 'mousemove': this.moveTooltip(e); break;
			case 'mouseleave': this.hideTooltip(); break;
		}
	};

	private handleViewportPointerDown = (e: PointerEvent) => {
		this.shiftKeyPressed = e.shiftKey;
		this.hideTooltip();
	};

	private handleViewportMouseLeave = () => {
		this.hideTooltip();
	};

	private notifyInteraction() {
		const now = performance.now();
		if (now - this.lastInteractionAt < 80) return;
		this.lastInteractionAt = now;
		this.callbacks.onInteraction?.();
	}

	private handleScroll = () => {
		if (!this.tooltip.hidden) this.hideTooltip();
		this.notifyInteraction();
		if (!this.currentInput || !this.initialScrolled) return;

		// If the viewport resized (e.g. browser clamped scrollTop/scrollLeft before ResizeObserver fired),
		// restore the anchored timeline position instead of treating the clamp as user scroll.
		const resize = this.syncViewportSize();
		if (resize.resized) {
			this.applyResizeRender(resize.widthChanged);
			return;
		}

		// Native scrolling remains immediate; reconcile only nearby content once per frame.
		this.scheduleRender(false);
		if (this.suppressScrollSync) return;

		const nextDomTop = this.viewport.scrollTop;
		const nextScrollLeft = this.viewport.scrollLeft;
		const verticalMoved = Math.abs(nextDomTop - this.domScrollTop) > 0.5;
		const horizontalMoved = Math.abs(nextScrollLeft - this.lastScrollLeft) > 0.5;

		if (horizontalMoved) {
			this.lastScrollLeft = nextScrollLeft;
			this.horizontalAnchor = captureHorizontalScrollAnchor(
				nextScrollLeft,
				this.lastRenderedOrder,
				this.lastRenderedWidths,
				this.lastRenderedStickyPinnedCount,
				this.lastRenderedRailWidth || this.getRailWidth()
			);
		}
		if (verticalMoved) {
			this.syncScrollMetrics();
			this.anchoredCenterMs = this.getViewportCenterMs();
		}

		if (!verticalMoved) return;

		if (this.scrollDebounce) clearTimeout(this.scrollDebounce);
		this.scrollDebounce = setTimeout(() => {
			this.scrollDebounce = null;
			if (!this.currentInput || this.destroyed) return;
			const resizeInTimer = this.syncViewportSize();
			if (resizeInTimer.resized) {
				this.applyResizeRender(resizeInTimer.widthChanged);
				return;
			}
			this.syncScrollMetrics();
			const center = this.getViewportCenterMs();
			this.anchoredCenterMs = center;
			this.lastEmittedCenter = center;
			this.callbacks.onViewportChange(center, this.currentInput.zoom);
		}, 140);
	};

	private scheduleRender(layout = true) {
		if (this.destroyed) return;
		this.layoutPending ||= layout;
		if (this.renderFrame !== null) return;
		this.renderFrame = requestAnimationFrame(() => {
			this.renderFrame = null;
			if (!this.currentInput || this.destroyed || !this.initialScrolled) return;
			const resize = this.syncViewportSize();
			if (resize.widthChanged) this.layoutPending = true;
			this.syncScrollMetrics();
			const centerMs = this.getViewportCenterMs();
			// Fetch new data chunks as the viewport approaches the edge of loaded data
			// WITHOUT modifying canvas height or teleporting scrollTop.
			if (!this.suppressScrollSync && !this.wheelRangeDebounce) {
				this.maybeFetchChunkForViewport(centerMs, this.currentInput.zoom);
			}
			if (this.layoutPending) {
				this.layoutPending = false;
				this.render(this.currentInput, false);
			} else {
				this.rail.render(this.canvas, this.coordShift, this.virtualScrollTop, this.viewport.clientHeight, this.timeRailEl, this.hourLinesEl, (y) => this.virtualYToMs(y));
				this.updateNowLine();
				this.renderVisibleColumns(this.currentInput);
			}
			this.updateVisibleTimeIndicator(centerMs);
		});
	}

	private applyVerticalZoomFactor(factor: number, clientY: number) {
		if (!this.currentInput || !this.initialScrolled || !Number.isFinite(factor) || factor <= 0) return;

		this.syncViewportSize();
		this.syncScrollMetrics();
		const rect = this.viewport.getBoundingClientRect();
		const pointerOffsetY = Math.max(HEADER_HEIGHT, clientY - rect.top);
		const pointerVirtualY = this.virtualScrollTop + pointerOffsetY;
		const anchorMs = Math.max(
			this.canvas.startMs,
			Math.min(this.canvas.endMs, this.virtualYToMs(pointerVirtualY))
		);

		const nextZoom = clampZoom(this.currentInput.zoom * factor);
		if (Math.abs(nextZoom - this.currentInput.zoom) < 1e-9) return;

		this.currentInput = { ...this.currentInput, zoom: nextZoom };
		// Zoom is the ONLY operation that changes canvas/scrollbar height.
		this.applyCanvasGeometryForZoom(nextZoom);

		const newAnchorVirtualY = this.msToVirtualY(anchorMs);
		this.scrollToVirtualTop(newAnchorVirtualY - pointerOffsetY);
		const newCenter = this.getViewportCenterMs();
		this.anchoredCenterMs = newCenter;
		this.lastEmittedCenter = newCenter;

		this.scheduleRender(true);
		this.callbacks.onViewportChange(newCenter, nextZoom);
		if (this.wheelRangeDebounce) clearTimeout(this.wheelRangeDebounce);
		this.wheelRangeDebounce = setTimeout(() => {
			this.wheelRangeDebounce = null;
			if (!this.currentInput || this.destroyed) return;
			this.syncScrollMetrics();
			this.requestChunkForCenter(this.getViewportCenterMs(), this.currentInput.zoom);
		}, 140);
	}

	private getRailWidth(): number {
		if (typeof window !== 'undefined' && typeof window.getComputedStyle === 'function') {
			const raw = window.getComputedStyle(this.viewport).getPropertyValue('--tl-rail-w').trim();
			const parsed = parseFloat(raw);
			if (Number.isFinite(parsed) && parsed > 0) return Math.round(parsed);
		}
		const measured = this.timeRailEl?.offsetWidth;
		if (measured && measured > 0) return Math.round(measured);
		const vw = this.viewport.clientWidth;
		if (vw > 0 && vw < COMPACT_VIEWPORT_BREAKPOINT_PX) return COMPACT_TIME_RAIL_WIDTH;
		return TIME_RAIL_WIDTH;
	}

	private supportsHoverTooltip(): boolean {
		if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return true;
		if (window.matchMedia('(hover: none)').matches) return false;
		return true;
	}

	private applyColumnWidthFactor(factor: number, clientX: number) {
		if (!this.currentInput || !Number.isFinite(factor) || factor <= 0) return;

		const prevScale = clampColumnWidthScale(this.currentInput.columnWidthScale);
		const nextScale = clampColumnWidthScale(prevScale * factor);
		if (Math.abs(nextScale - prevScale) < 1e-6) return;

		const railWidth = this.getRailWidth();
		const viewportWidth = this.viewport.clientWidth || 0;
		const oldWidths = [...this.lastRenderedWidths];
		const pinnedCount = this.lastRenderedStickyPinnedCount;
		const newWidths = this.lastRenderedStreams.map((stream) =>
			effectiveColumnWidth(
				columnWidthForStream(stream, nextScale, this.currentInput?.columnWidths),
				viewportWidth,
				railWidth
			)
		);
		const rect = this.viewport.getBoundingClientRect();
		const pointerOffsetX = clientX - rect.left;
		const prevScrollLeft = this.viewport.scrollLeft;

		this.currentInput = { ...this.currentInput, columnWidthScale: nextScale };
		this.scheduleRender();

		if (oldWidths.length > 0 && oldWidths.length === newWidths.length) {
			const nextScrollLeft = remapHorizontalScrollPosition(
				prevScrollLeft,
				pointerOffsetX,
				oldWidths,
				newWidths,
				pinnedCount,
				railWidth
			);
			this.applyHorizontalScrollLeft(nextScrollLeft);
			this.horizontalAnchor = null;
		}

		this.callbacks.onColumnWidthScaleChange(nextScale);
	}

	private handleWheel = (e: WheelEvent) => {
		if (!this.tooltip.hidden) this.hideTooltip();
		this.notifyInteraction();
		if (!this.currentInput) return;
		// Pinch-to-zoom (ctrlKey on macOS trackpad) or Cmd/Ctrl + wheel
		if (!e.ctrlKey && !e.metaKey) return;
		e.preventDefault();
		// On Safari/WKWebView, native GestureEvent already drives active trackpad pinches
		if (this.gestureActive) return;

		const intent = resolveWheelPinchIntent(e, this.shiftKeyPressed);
		if (!intent) return;

		if (intent.mode === 'columns') {
			this.applyColumnWidthFactor(intent.factor, e.clientX);
		} else {
			this.applyVerticalZoomFactor(intent.factor, e.clientY);
		}
	};

	private handleGestureStart = (e: Event) => {
		const ge = e as WebKitGestureEvent;
		if (!this.currentInput) return;
		ge.preventDefault();
		this.hideTooltip();
		this.gestureActive = true;
		this.gestureLastScale =
			typeof ge.scale === 'number' && Number.isFinite(ge.scale) && ge.scale > 0 ? ge.scale : 1;
	};

	private handleGestureChange = (e: Event) => {
		const ge = e as WebKitGestureEvent;
		if (!this.currentInput || !this.gestureActive) return;
		ge.preventDefault();

		const scale =
			typeof ge.scale === 'number' && Number.isFinite(ge.scale) && ge.scale > 0
				? ge.scale
				: this.gestureLastScale;
		const factor = scale / this.gestureLastScale;
		this.gestureLastScale = scale;
		if (!Number.isFinite(factor) || Math.abs(factor - 1) < 1e-6) return;

		const rect = this.viewport.getBoundingClientRect();
		const clientX =
			typeof ge.clientX === 'number' && Number.isFinite(ge.clientX)
				? ge.clientX
				: rect.left + rect.width * 0.5;
		const clientY =
			typeof ge.clientY === 'number' && Number.isFinite(ge.clientY)
				? ge.clientY
				: rect.top + rect.height * 0.5;
		const isShift = Boolean(ge.shiftKey) || this.shiftKeyPressed;

		if (isShift) {
			this.applyColumnWidthFactor(factor, clientX);
		} else {
			this.applyVerticalZoomFactor(factor, clientY);
		}
	};

	private handleGestureEnd = (e: Event) => {
		if (this.gestureActive) {
			e.preventDefault();
		}
		this.gestureActive = false;
		this.gestureLastScale = 1;
	};

	private handleTouchStart = (e: TouchEvent) => {
		if (e.touches.length === 2 && this.currentInput) {
			this.pinchDistance = Math.hypot(
				e.touches[0].clientX - e.touches[1].clientX,
				e.touches[0].clientY - e.touches[1].clientY
			);
		}
	};

	private handleTouchMove = (e: TouchEvent) => {
		if (this.gestureActive) return;
		if (e.touches.length === 2 && this.pinchDistance > 0 && this.currentInput) {
			e.preventDefault();
			const dist = Math.hypot(
				e.touches[0].clientX - e.touches[1].clientX,
				e.touches[0].clientY - e.touches[1].clientY
			);
			if (dist <= 0) return;
			const factor = dist / this.pinchDistance;
			this.pinchDistance = dist;

			const midX = (e.touches[0].clientX + e.touches[1].clientX) * 0.5;
			const midY = (e.touches[0].clientY + e.touches[1].clientY) * 0.5;
			const isShift = Boolean(e.shiftKey) || this.shiftKeyPressed;

			if (isShift) {
				this.applyColumnWidthFactor(factor, midX);
			} else {
				this.applyVerticalZoomFactor(factor, midY);
			}
		}
	};

	private handleTouchEnd = () => {
		this.pinchDistance = 0;
	};

	private updateVisibleTimeIndicator(centerMs: number) {
		const text = formatShortTime(new Date(centerMs).toISOString());
		if (this.visibleTimeEl.textContent !== text) this.visibleTimeEl.textContent = text;
	}

	private updateNowLine(nowMs = Date.now()) {
		if (!this.currentInput || !this.initialScrolled) return;
		if (nowMs < this.canvas.startMs || nowMs > this.canvas.endMs) {
			if (this.lastNowDomY !== null) {
				this.lastNowDomY = null;
				this.nowLineEl.style.display = 'none';
				this.grid.classList.remove('has-now');
				this.grid.style.removeProperty('--tl-now-y');
			}
			return;
		}
		const domY = this.msToVirtualY(nowMs) - this.coordShift;
		if (domY < HEADER_HEIGHT || domY > this.canvas.domHeight) {
			if (this.lastNowDomY !== null) {
				this.lastNowDomY = null;
				this.nowLineEl.style.display = 'none';
				this.grid.classList.remove('has-now');
				this.grid.style.removeProperty('--tl-now-y');
			}
			return;
		}
		const snappedY = Math.round(domY * 2) / 2;
		if (snappedY === this.lastNowDomY) return;
		this.lastNowDomY = snappedY;
		this.nowLineEl.style.display = 'block';
		this.nowLineEl.style.top = `${snappedY}px`;
		this.grid.style.setProperty('--tl-now-y', `${snappedY}px`);
		this.grid.classList.add('has-now');
	}

	private render(input: TimelineRenderInput, _force: boolean) {
		const streamsChanged = this.groupedStreams !== input.streams;
		if (streamsChanged) {
			this.streamsById = new Map(input.streams.map((s) => [s.id, s]));
			this.groupedStreams = input.streams;
		}
		if (this.groupedRecords !== input.records) {
			this.lastRecordsByStream = groupByStream(input.records, this.lastRecordsByStream);
			this.groupedRecords = input.records;
		}
		if (this.groupedBuckets !== input.overview) {
			this.lastBucketsByStream = groupByStream(input.overview, this.lastBucketsByStream);
			this.groupedBuckets = input.overview;
		}
		const recordsByStream = this.lastRecordsByStream;
		const bucketsByStream = this.lastBucketsByStream;

		const ordered = resolveOrderedStreams(
			input.streams,
			input.columnOrder,
			input.pinnedColumns,
			input.hiddenColumns
		);

		// Every batch of readings produces a fresh array of metric definitions.
		// Only a visible header change should rewrite the sticky grid.
		const headersChanged = streamsChanged && ordered.some(({ stream }, index) => {
			const previous = this.lastRenderedStreams[index];
			return !previous || previous.label !== stream.label || streamColor(previous) !== streamColor(stream);
		});
		this.lastRenderedOrder = ordered.map((o) => o.stream.id);
		this.lastRenderedStreams = ordered.map((o) => o.stream);
		this.lastRenderedPinnedCount = ordered.filter((o) => o.pinned).length;
		this.lastRecordsByStream = recordsByStream;
		this.lastBucketsByStream = bucketsByStream;

		// Compute grid template columns: time rail + each stream column
		const railWidth = this.getRailWidth();
		const viewportWidth = this.viewport.clientWidth || 0;
		const colWidths: number[] = ordered.map(({ stream }) => {
			if (this.resizeState && this.resizeState.streamId === stream.id) {
				return this.resizeState.currentWidth;
			}
			const base = columnWidthForStream(stream, input.columnWidthScale, input.columnWidths);
			return effectiveColumnWidth(base, viewportWidth, railWidth);
		});
		const stickyPinnedCount = computeStickyPinnedCount(
			colWidths,
			this.lastRenderedPinnedCount,
			viewportWidth,
			railWidth
		);
		const layoutSig = `${input.columnWidthScale}|${ordered
			.map((o) => `${o.stream.id}:${o.pinned ? 1 : 0}:${input.columnWidths[o.stream.id] ?? ''}`)
			.join(',')}`;
		const inputLayoutChanged = this.lastInputLayoutSig !== '' && this.lastInputLayoutSig !== layoutSig;
		const columnLayoutChanged = headersChanged || this.lastInputLayoutSig !== layoutSig ||
			railWidth !== this.lastRenderedRailWidth || stickyPinnedCount !== this.lastRenderedStickyPinnedCount ||
			colWidths.some((width, i) => width !== this.lastRenderedWidths[i]);
		this.lastInputLayoutSig = layoutSig;
		if (inputLayoutChanged && !this.pendingHorizontalRestore) {
			this.horizontalAnchor = null;
		}

		this.lastRenderedRailWidth = railWidth;
		this.lastRenderedStickyPinnedCount = stickyPinnedCount;
		this.lastRenderedWidths = colWidths;
		const templateCols = [
			`${railWidth}px`,
			...colWidths.map((w) => `${w}px`)
		].join(' ');
		if (columnLayoutChanged) this.grid.style.gridTemplateColumns = templateCols;

		if (this.pendingHorizontalRestore) {
			this.pendingHorizontalRestore = false;
			if (this.horizontalAnchor) {
				const targetScrollLeft = resolveHorizontalScrollAnchor(
					this.horizontalAnchor,
					this.lastRenderedOrder,
					colWidths,
					stickyPinnedCount,
					railWidth
				);
				if (targetScrollLeft !== null) {
					this.applyHorizontalScrollLeft(targetScrollLeft);
				}
			}
		} else if (this.horizontalAnchor === null) {
			this.lastScrollLeft = this.viewport.scrollLeft;
			this.horizontalAnchor = captureHorizontalScrollAnchor(
				this.lastScrollLeft,
				this.lastRenderedOrder,
				colWidths,
				stickyPinnedCount,
				railWidth
			);
		}

		// Render vertical time ticks & subtle horizontal guide lines
		this.rail.render(this.canvas, this.coordShift, this.virtualScrollTop, this.viewport.clientHeight, this.timeRailEl, this.hourLinesEl, (y) => this.virtualYToMs(y));
		this.updateNowLine(input.nowMs);

		// Sync column DOM nodes in-place (preserving active media playback!)
		const activeStreamIds = new Set(ordered.map((o) => o.stream.id));
		for (const [id, el] of this.columnElements) {
			if (!activeStreamIds.has(id)) {
				el.remove();
				this.columnElements.delete(id);
				this.columnCache.delete(id);
			}
		}

		let stickyLeftOffset = railWidth;
		ordered.forEach(({ stream, pinned }, idx) => {
			// Scroll/date persistence and arriving records do not invalidate header layout.
			if (!columnLayoutChanged) return;
			const width = colWidths[idx];
			let colEl = this.columnElements.get(stream.id);
			if (!colEl) {
				colEl = this.createColumnElement(stream);
				this.columnElements.set(stream.id, colEl);
				this.grid.append(colEl);
			}

			const isStickyPinned = pinned && idx < stickyPinnedCount;
			const isOverflowPinned = pinned && idx >= stickyPinnedCount;
			colEl.style.gridColumn = String(idx + 2);
			colEl.classList.toggle('is-pinned', isStickyPinned);
			colEl.classList.toggle('is-pinned-overflow', isOverflowPinned);
			colEl.classList.toggle('is-narrow', width < 120);
			if (isStickyPinned) {
				colEl.style.left = `${stickyLeftOffset}px`;
				stickyLeftOffset += width;
			} else {
				colEl.style.left = '';
			}

			const color = streamColor(stream);
			colEl.style.setProperty('--stream-color', color);

			// Update header title, pin state & resize ARIA metadata
			const titleEl = colEl.querySelector('.osl-tl-col-title') as HTMLElement | null;
			const pinBtn = colEl.querySelector('.osl-tl-pin') as HTMLButtonElement | null;
			const resizeEl = colEl.querySelector('.osl-tl-col-resize') as HTMLElement | null;

			if (titleEl && titleEl.textContent !== stream.label) {
				titleEl.textContent = stream.label;
				colEl.setAttribute('aria-label', stream.label);
				pinBtn?.setAttribute('aria-label', `Pin ${stream.label}`);
				pinBtn?.nextElementSibling?.setAttribute('aria-label', `Move ${stream.label} to end`);
			}
			if (pinBtn) {
				pinBtn.setAttribute('aria-pressed', String(pinned));
				pinBtn.title = pinned ? 'Unpin column' : 'Pin column';
			}
			if (resizeEl) {
				resizeEl.setAttribute('aria-label', `Resize ${stream.label} column`);
				resizeEl.setAttribute('aria-valuenow', String(width));
			}


		});

		this.renderVisibleColumns(input);

		if (this.resizeState) {
			const activeIdx = this.lastRenderedOrder.indexOf(this.resizeState.streamId);
			if (activeIdx === -1) {
				this.cancelColumnResize(false);
			} else {
				this.resizeState.colIndex = activeIdx;
				this.updateResizeVisuals();
			}
		}
	}

	private renderVisibleColumns(input: TimelineRenderInput) {
		// Read all viewport geometry before writing any DOM.
		const vh = this.viewport.clientHeight || 760;
		const left = this.viewport.scrollLeft - HORIZONTAL_OVERSCAN;
		const right = this.viewport.scrollLeft + this.viewport.clientWidth + HORIZONTAL_OVERSCAN;
		this.virtualPaintTop = Math.max(HEADER_HEIGHT, this.virtualScrollTop - VERTICAL_OVERSCAN);
		this.virtualPaintBottom = Math.min(this.canvas.virtualHeight, this.virtualScrollTop + vh + VERTICAL_OVERSCAN);
		let x = this.lastRenderedRailWidth || this.getRailWidth();
		for (let i = 0; i < this.lastRenderedStreams.length; i++) {
			const stream = this.lastRenderedStreams[i];
			const width = this.lastRenderedWidths[i];
			const visible = i < this.lastRenderedStickyPinnedCount || (x + width >= left && x <= right);
			x += width;
			// Each column has a fixed header/body pair. Avoid walking every offscreen
			// column's subtree and allocating empty arrays on each scroll frame.
			const body = this.columnElements.get(stream.id)?.lastElementChild as HTMLElement | null;
			if (!body) continue;
			if (!visible) {
				if (!body.childElementCount) continue;
				for (const child of Array.from(body.children)) {
					if (!this.keepMediaOrFocus(child as HTMLElement)) child.remove();
				}
				const cached = this.columnCache.get(stream.id);
				if (cached) {
					cached.paintKey = undefined;
					cached.svgRange = undefined;
				}
				continue;
			}
			this.renderColumnBody(body, stream, this.lastRecordsByStream.get(stream.id) || EMPTY_RECORDS,
				this.lastBucketsByStream.get(stream.id) || EMPTY_BUCKETS, width, input);
		}
		// Release detached, paused players and offscreen maps. Playing/focused cards stay mounted.
		this.mediaView.releaseDetached();
		this.mapView.releaseDetached();
	}

	private keepMediaOrFocus(el: HTMLElement) {
		if (el.contains(document.activeElement)) return true;
		if (!el.classList.contains('osl-tl-media-card')) return false;
		const media = el.querySelector('audio, video') as HTMLMediaElement | null;
		return Boolean(media && (!media.paused || media.seeking));
	}

	private createColumnElement(stream: StreamDefinition): HTMLElement {
		const col = document.createElement('section');
		col.className = 'osl-tl-col';
		col.dataset.streamId = stream.id;
		col.setAttribute('aria-label', stream.label);

		const header = document.createElement('header');
		header.className = 'osl-tl-col-head';
		header.dataset.streamId = stream.id;
		header.tabIndex = 0;

		const dot = document.createElement('span');
		dot.className = 'osl-tl-col-dot';

		const title = document.createElement('strong');
		title.className = 'osl-tl-col-title';
		title.textContent = stream.label;

		const actions = document.createElement('div');
		actions.className = 'osl-tl-col-actions';

		const pinBtn = document.createElement('button');
		pinBtn.type = 'button';
		pinBtn.className = 'osl-tl-col-btn osl-tl-pin';
		pinBtn.setAttribute('aria-label', `Pin ${stream.label}`);
		pinBtn.innerHTML =
			'<svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1z"/></svg>';
		pinBtn.addEventListener('click', (e) => {
			e.stopPropagation();
			this.callbacks.onTogglePin(stream.id);
		});

		const headerContent = document.createElement('div');
		headerContent.className = 'osl-tl-col-head-content';

		const endBtn = document.createElement('button');
		endBtn.type = 'button';
		endBtn.className = 'osl-tl-col-btn';
		endBtn.title = 'Move column to end';
		endBtn.setAttribute('aria-label', `Move ${stream.label} to end`);
		endBtn.innerHTML =
			'<svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M17 12H3"/><path d="m11 18 6-6-6-6"/><path d="M21 5v14"/></svg>';
		endBtn.addEventListener('click', (e) => {
			e.stopPropagation();
			this.callbacks.onSendColumnToEnd(stream.id);
		});
		actions.append(pinBtn, endBtn);
		headerContent.append(dot, title, actions);

		// Google Sheets-style right-border column resize handle
		const resizeHandle = document.createElement('div');
		resizeHandle.className = 'osl-tl-col-resize';
		resizeHandle.setAttribute('role', 'separator');
		resizeHandle.setAttribute('aria-orientation', 'vertical');
		resizeHandle.setAttribute('aria-label', `Resize ${stream.label} column`);
		resizeHandle.setAttribute('aria-valuemin', String(MIN_COLUMN_WIDTH_PX));
		resizeHandle.setAttribute('aria-valuemax', String(MAX_COLUMN_WIDTH_PX));
		resizeHandle.tabIndex = 0;
		resizeHandle.title = 'Drag to resize column (double-click to auto-fit)';
		resizeHandle.addEventListener('pointerdown', (e) => {
			if (e.button !== 0) return;
			e.stopPropagation();
			e.preventDefault();
			this.beginColumnResize(e, stream.id, col);
		});
		resizeHandle.addEventListener('dblclick', (e) => {
			e.stopPropagation();
			e.preventDefault();
			this.autoFitColumn(stream.id);
		});
		resizeHandle.addEventListener('keydown', (e) => {
			if (!canHandleKey(e) || e.metaKey || e.ctrlKey || e.altKey) return;
			const idx = this.lastRenderedOrder.indexOf(stream.id);
			if (idx === -1) return;
			const cur = this.lastRenderedWidths[idx] ?? MIN_COLUMN_WIDTH_PX;
			const step = e.shiftKey ? 48 : 16;
			if (e.key === 'ArrowLeft') {
				e.preventDefault();
				e.stopPropagation();
				const next = clampColumnWidthPx(cur - step);
				this.applyLiveColumnWidth(idx, stream.id, next);
				this.commitColumnWidth(stream.id, next);
			} else if (e.key === 'ArrowRight') {
				e.preventDefault();
				e.stopPropagation();
				const next = clampColumnWidthPx(cur + step);
				this.applyLiveColumnWidth(idx, stream.id, next);
				this.commitColumnWidth(stream.id, next);
			} else if (e.key === 'Home' || e.key === '0') {
				e.preventDefault();
				e.stopPropagation();
				this.callbacks.onResetColumnWidth(stream.id);
			}
		});

		header.append(headerContent, resizeHandle);

		// Google Sheets-style smooth pointer drag-to-reorder
		header.addEventListener('pointerdown', (e) => {
			if (e.button !== 0) return;
			if ((e.target as HTMLElement | null)?.closest('button, .osl-tl-col-resize')) return;
			if (e.pointerType === 'touch') {
				header.focus({ preventScroll: true });
			}
			this.beginColumnDrag(e, stream.id, col);
		});

		const body = document.createElement('div');
		body.className = 'osl-tl-col-body';

		col.append(header, body);
		return col;
	}

	private beginColumnDrag(e: PointerEvent, streamId: string, colEl: HTMLElement) {
		this.cancelColumnDrag();
		const titleEl = colEl.querySelector('.osl-tl-col-title');
		const headerEl = colEl.querySelector('.osl-tl-col-head') as HTMLElement;
		const rect = headerEl.getBoundingClientRect();
		const label = titleEl?.textContent || streamId;
		const color = colEl.style.getPropertyValue('--stream-color') || 'var(--text-muted)';
		const isTouch = e.pointerType === 'touch';

		const st = {
			streamId,
			label,
			color,
			pointerId: e.pointerId,
			startX: e.clientX,
			startY: e.clientY,
			currentX: e.clientX,
			grabOffsetX: e.clientX - rect.left,
			colWidth: rect.width,
			isTouch,
			armed: !isTouch,
			holdTimer: null as ReturnType<typeof setTimeout> | null,
			headerEl,
			active: false,
			targetIndex: this.lastRenderedOrder.indexOf(streamId),
			orderedIds: [...this.lastRenderedOrder],
			ghostEl: null as HTMLElement | null,
			guideEl: null as HTMLElement | null,
			rafId: null as number | null
		};
		this.dragState = st;

		if (isTouch) {
			st.holdTimer = setTimeout(() => {
				st.holdTimer = null;
				if (this.dragState !== st || this.destroyed) return;
				st.armed = true;
				st.headerEl?.classList.add('is-drag-armed');
				this.activateColumnDrag(st);
				this.updateDragVisuals();
			}, 280);
		}

		window.addEventListener('pointermove', this.handleDragMove, { passive: false });
		window.addEventListener('pointerup', this.handleDragEnd);
		window.addEventListener('pointercancel', this.handleDragCancel);
		window.addEventListener('keydown', this.handleDragKeyDown, true);
	}

	private activateColumnDrag(st: NonNullable<TimelineController['dragState']>) {
		if (st.active) return;
		st.active = true;
		this.hideTooltip();
		this.viewport.classList.add('is-reordering');
		this.columnElements.get(st.streamId)?.classList.add('is-drag-source');

		// Floating translucent column highlight (Google Sheets style)
		const ghost = document.createElement('div');
		ghost.className = 'osl-tl-drag-ghost';
		ghost.style.width = `${st.colWidth}px`;
		ghost.style.setProperty('--stream-color', st.color);
		const ghostHead = document.createElement('div');
		ghostHead.className = 'osl-tl-drag-ghost-head';
		const gDot = document.createElement('span');
		gDot.className = 'osl-tl-col-dot';
		const gTitle = document.createElement('strong');
		gTitle.textContent = st.label;
		ghostHead.append(gDot, gTitle);
		ghost.append(ghostHead);
		this.root.append(ghost);
		st.ghostEl = ghost;

		// Crisp vertical drop insertion bar
		const guide = document.createElement('div');
		guide.className = 'osl-tl-drop-guide';
		this.root.append(guide);
		st.guideEl = guide;

		this.runDragAutoScroll();
	}

	private handleDragKeyDown = (e: KeyboardEvent) => {
		if (plainKey(e, 'Escape')) {
			consumeKey(e);
			this.cancelColumnDrag();
		}
	};

	private handleDragMove = (e: PointerEvent) => {
		const st = this.dragState;
		if (!st || e.pointerId !== st.pointerId) return;
		st.currentX = e.clientX;

		if (st.isTouch && !st.armed) {
			if (Math.hypot(e.clientX - st.startX, e.clientY - st.startY) > 8) {
				this.cancelColumnDrag();
			}
			return;
		}

		if (!st.active) {
			if (Math.abs(e.clientX - st.startX) < 5) return;
			this.activateColumnDrag(st);
		}

		e.preventDefault();
		this.updateDragVisuals();
	};

	private updateDragVisuals() {
		const st = this.dragState;
		if (!st || !st.active || !st.ghostEl || !st.guideEl) return;

		const railWidth = this.getRailWidth();
		const rootRect = this.root.getBoundingClientRect();
		const ghostX = Math.max(
			railWidth,
			Math.min(rootRect.width - st.colWidth, st.currentX - rootRect.left - st.grabOffsetX)
		);
		st.ghostEl.style.transform = `translate3d(${ghostX.toFixed(1)}px, 0, 0)`;

		// Measure visible rendered columns to snap the Google Sheets drop line cleanly
		const colRects: Array<{ id: string; rect: DOMRect }> = [];
		for (const id of st.orderedIds) {
			const el = this.columnElements.get(id)?.querySelector('.osl-tl-col-head');
			if (el) colRects.push({ id, rect: el.getBoundingClientRect() });
		}
		if (colRects.length === 0) return;

		const minIdx = 0;
		let targetIdx = colRects.length;
		for (let i = minIdx; i < colRects.length; i++) {
			const midX = colRects[i].rect.left + colRects[i].rect.width * 0.5;
			if (st.currentX < midX) {
				targetIdx = i;
				break;
			}
		}
		targetIdx = Math.max(minIdx, targetIdx);
		st.targetIndex = targetIdx;

		const guideClientX =
			targetIdx < colRects.length
				? colRects[targetIdx].rect.left
				: colRects[colRects.length - 1].rect.right;
		const guideX = Math.max(railWidth, Math.min(rootRect.width - 3, guideClientX - rootRect.left));
		st.guideEl.style.transform = `translate3d(${guideX.toFixed(1)}px, 0, 0)`;
	}

	private runDragAutoScroll = () => {
		const st = this.dragState;
		if (!st || !st.active) return;

		const railWidth = this.getRailWidth();
		const vpRect = this.viewport.getBoundingClientRect();
		const leftZone = vpRect.left + railWidth + 56;
		const rightZone = vpRect.right - 56;
		let scrollDelta = 0;

		if (st.currentX < leftZone) {
			const ratio = Math.min(1, (leftZone - st.currentX) / 56);
			scrollDelta = -Math.round(14 * ratio);
		} else if (st.currentX > rightZone) {
			const ratio = Math.min(1, (st.currentX - rightZone) / 56);
			scrollDelta = Math.round(14 * ratio);
		}

		if (scrollDelta !== 0) {
			this.viewport.scrollLeft += scrollDelta;
			this.updateDragVisuals();
		}

		st.rafId = requestAnimationFrame(this.runDragAutoScroll);
	};

	private handleDragEnd = (e: PointerEvent) => {
		const st = this.dragState;
		if (!st || e.pointerId !== st.pointerId) return;

		const shouldCommit = st.active;
		const fromId = st.streamId;
		const orderedIds = st.orderedIds;
		const targetIndex = st.targetIndex;

		this.cancelColumnDrag();

		if (!shouldCommit || !this.currentInput) return;
		const fromIdx = orderedIds.indexOf(fromId);
		if (fromIdx === -1) return;

		// Adjust target index after removing dragged item from its original slot
		const minIdx = 0;
		const adjustedTarget = Math.max(minIdx, targetIndex > fromIdx ? targetIndex - 1 : targetIndex);
		if (adjustedTarget === fromIdx) return;

		const nextVisible = orderedIds.filter((id) => id !== fromId);
		nextVisible.splice(Math.max(0, Math.min(nextVisible.length, adjustedTarget)), 0, fromId);

		// Preserve any other streams not currently visible in the range
		const visibleSet = new Set(nextVisible);
		const existingRemainder = this.currentInput.columnOrder.filter((id) => !visibleSet.has(id));
		this.callbacks.onReorderColumns([...nextVisible, ...existingRemainder]);
	};

	private handleDragCancel = () => {
		this.cancelColumnDrag();
	};

	private cancelColumnDrag() {
		const st = this.dragState;
		if (!st) return;
		if (st.holdTimer !== null) clearTimeout(st.holdTimer);
		if (st.rafId !== null) cancelAnimationFrame(st.rafId);
		st.headerEl?.classList.remove('is-drag-armed');
		st.ghostEl?.remove();
		st.guideEl?.remove();
		this.columnElements.get(st.streamId)?.classList.remove('is-drag-source');
		this.viewport.classList.remove('is-reordering');
		window.removeEventListener('pointermove', this.handleDragMove);
		window.removeEventListener('pointerup', this.handleDragEnd);
		window.removeEventListener('pointercancel', this.handleDragCancel);
		window.removeEventListener('keydown', this.handleDragKeyDown, true);
		this.dragState = null;
	}

	private beginColumnResize(e: PointerEvent, streamId: string, colEl: HTMLElement) {
		this.cancelColumnDrag();
		this.cancelColumnResize(false);
		this.hideTooltip();

		const colIndex = this.lastRenderedOrder.indexOf(streamId);
		if (colIndex === -1) return;

		const startWidth =
			this.lastRenderedWidths[colIndex] ?? Math.round(colEl.querySelector('.osl-tl-col-head')!.getBoundingClientRect().width);
		const isPinned = colEl.classList.contains('is-pinned');

		const guideEl = document.createElement('div');
		guideEl.className = 'osl-tl-resize-guide';
		this.root.append(guideEl);

		this.viewport.classList.add('is-resizing');
		colEl.classList.add('is-resizing');
		document.documentElement.classList.add('osl-col-resizing');

		this.resizeState = {
			streamId,
			pointerId: e.pointerId,
			startX: e.clientX,
			startScrollLeft: this.viewport.scrollLeft,
			startWidth,
			currentWidth: startWidth,
			colIndex,
			isPinned,
			guideEl
		};

		this.updateResizeVisuals();

		window.addEventListener('pointermove', this.handleResizeMove, { passive: false });
		window.addEventListener('pointerup', this.handleResizeEnd);
		window.addEventListener('pointercancel', this.handleResizeCancel);
		window.addEventListener('keydown', this.handleResizeKeyDown, true);
	}

	private handleResizeMove = (e: PointerEvent) => {
		const st = this.resizeState;
		if (!st || e.pointerId !== st.pointerId) return;
		e.preventDefault();

		const scrollDelta = st.isPinned ? 0 : this.viewport.scrollLeft - st.startScrollLeft;
		const nextWidth = clampColumnWidthPx(st.startWidth + (e.clientX - st.startX) + scrollDelta);
		if (nextWidth !== st.currentWidth) {
			st.currentWidth = nextWidth;
			this.applyLiveColumnWidth(st.colIndex, st.streamId, nextWidth);
		}
		this.updateResizeVisuals();
	};

	private handleResizeKeyDown = (e: KeyboardEvent) => {
		if (plainKey(e, 'Escape')) {
			consumeKey(e);
			this.cancelColumnResize(true);
		}
	};

	private handleResizeEnd = (e: PointerEvent) => {
		const st = this.resizeState;
		if (!st || e.pointerId !== st.pointerId) return;
		const { streamId, startWidth, currentWidth } = st;
		this.cancelColumnResize(false);
		if (currentWidth !== startWidth) {
			this.commitColumnWidth(streamId, currentWidth);
		}
	};

	private handleResizeCancel = () => {
		this.cancelColumnResize(true);
	};

	private cancelColumnResize(restoreOriginal: boolean) {
		const st = this.resizeState;
		if (!st) return;
		if (restoreOriginal && st.currentWidth !== st.startWidth) {
			this.applyLiveColumnWidth(st.colIndex, st.streamId, st.startWidth);
		}
		st.guideEl.remove();
		this.columnElements.get(st.streamId)?.classList.remove('is-resizing');
		this.viewport.classList.remove('is-resizing');
		document.documentElement.classList.remove('osl-col-resizing');
		window.removeEventListener('pointermove', this.handleResizeMove);
		window.removeEventListener('pointerup', this.handleResizeEnd);
		window.removeEventListener('pointercancel', this.handleResizeCancel);
		window.removeEventListener('keydown', this.handleResizeKeyDown, true);
		this.resizeState = null;
	}

	private applyLiveColumnWidth(colIndex: number, streamId: string, widthPx: number) {
		if (colIndex < 0 || colIndex >= this.lastRenderedWidths.length) return;

		this.lastRenderedWidths[colIndex] = widthPx;
		this.horizontalAnchor = null;
		const railWidth = this.getRailWidth();

		const templateCols = [
			`${railWidth}px`,
			...this.lastRenderedWidths.map((w) => `${w}px`)
		].join(' ');
		this.grid.style.gridTemplateColumns = templateCols;

		// Recompute sticky left offsets for all sticky pinned columns
		let stickyLeftOffset = railWidth;
		for (let i = 0; i < this.lastRenderedOrder.length; i++) {
			const id = this.lastRenderedOrder[i];
			const el = this.columnElements.get(id);
			if (!el) continue;
			if (el.classList.contains('is-pinned')) {
				el.style.left = `${stickyLeftOffset}px`;
				stickyLeftOffset += this.lastRenderedWidths[i];
			}
		}

		const colEl = this.columnElements.get(streamId);
		const stream = this.lastRenderedStreams[colIndex];
		if (colEl && stream && this.currentInput) {
			colEl.classList.toggle('is-narrow', widthPx < 120);
			const resizeEl = colEl.querySelector('.osl-tl-col-resize');
			if (resizeEl) resizeEl.setAttribute('aria-valuenow', String(widthPx));
			const bodyEl = colEl.querySelector('.osl-tl-col-body') as HTMLElement | null;
			if (bodyEl) {
				const streamRecs = this.lastRecordsByStream.get(streamId) || [];
				const streamBuckets = this.lastBucketsByStream.get(streamId) || [];
				this.renderColumnBody(bodyEl, stream, streamRecs, streamBuckets, widthPx, this.currentInput);
			}
		}
	}

	private updateResizeVisuals() {
		const st = this.resizeState;
		if (!st) return;
		const colEl = this.columnElements.get(st.streamId);
		if (!colEl) return;
		const railWidth = this.getRailWidth();
		const rootRect = this.root.getBoundingClientRect();
		const colRect = colEl.querySelector('.osl-tl-col-head')!.getBoundingClientRect();
		const x = Math.max(railWidth, Math.min(rootRect.width - 2, colRect.right - rootRect.left));
		st.guideEl.style.transform = `translate3d(${x.toFixed(1)}px, 0, 0)`;
	}

	private commitColumnWidth(streamId: string, renderedWidthPx: number) {
		if (this.currentInput) {
			const base = baseWidthForRenderedColumnWidth(
				renderedWidthPx,
				this.currentInput.columnWidthScale
			);
			this.currentInput = {
				...this.currentInput,
				columnWidths: { ...this.currentInput.columnWidths, [streamId]: base }
			};
		}
		this.callbacks.onResizeColumn(streamId, renderedWidthPx);
	}

	private measureTextWidth = (text: string, font: string): number => {
		if (this.textMeasureCtx === undefined) {
			try {
				const canvas = document.createElement('canvas');
				this.textMeasureCtx = canvas.getContext('2d');
			} catch {
				this.textMeasureCtx = null;
			}
		}
		if (this.textMeasureCtx) {
			this.textMeasureCtx.font = font;
			return this.textMeasureCtx.measureText(text).width;
		}
		return text.length * (font.includes('600') ? 7.4 : 6.5);
	};

	private autoFitColumn(streamId: string) {
		if (!this.currentInput) return;
		const colIndex = this.lastRenderedOrder.indexOf(streamId);
		if (colIndex === -1) return;
		const stream = this.lastRenderedStreams[colIndex];
		if (!stream) return;

		const recs = this.lastRecordsByStream.get(streamId) || [];
		const buckets = this.lastBucketsByStream.get(streamId) || [];
		const fitWidth = computeAutoFitColumnWidth(stream, recs, buckets, this.measureTextWidth, this.streamsById);
		const currentWidth = this.lastRenderedWidths[colIndex] ?? fitWidth;
		const hasCustom = this.currentInput.columnWidths?.[streamId] !== undefined;

		if (hasCustom && Math.abs(currentWidth - fitWidth) <= 4) {
			this.callbacks.onResetColumnWidth(streamId);
		} else {
			this.applyLiveColumnWidth(colIndex, streamId, fitWidth);
			this.commitColumnWidth(streamId, fitWidth);
		}
	}

	private renderColumnBody(
		bodyEl: HTMLElement,
		stream: StreamDefinition,
		records: TimelineRecord[],
		buckets: OverviewBucket[],
		width: number,
		input: TimelineRenderInput
	) {
		const originMs = this.canvas.startMs;
		const zoom = this.canvas.zoom;
		const hasRunningInterval = records.some((r) => {
			const fields =
				r.payload.fields && typeof r.payload.fields === 'object' && !Array.isArray(r.payload.fields)
					? (r.payload.fields as Record<string, unknown>)
					: undefined;
			const rawEnd = r.end_time || (typeof fields?.end_time === 'string' ? fields.end_time : '');
			return (
				!rawEnd &&
				(r.payload.status === 'running' || (stream.id === 'time_entries' && Boolean(fields && !fields.end_time)))
			);
		});
		const liveNowMs = hasRunningInterval ? (input.nowMs ?? Date.now()) : undefined;
		let cache = this.columnCache.get(stream.id);
		if (!cache || cache.records !== records || cache.buckets !== buckets || cache.stream !== stream ||
			cache.width !== width || cache.start !== originMs || cache.zoom !== zoom || cache.liveNowMs !== liveNowMs) {
			let content: ColumnContent;
			if (buckets.length && !records.length) {
				content = { kind: 'buckets', index: new ViewportIndex(layoutOverviewBuckets(buckets, originMs, zoom), b => b.top, b => b.height) };
			} else if (resolveRenderer(stream) === 'metric') {
				const { points, min, max, unit } = layoutMetricPoints(records, stream, originMs, zoom);
				content = { kind: 'metric', index: new ViewportIndex(points, p => p.y, () => 0), min, max, unit };
			} else {
				content = { kind: 'cards', index: new ViewportIndex(layoutStreamCards(records, stream, originMs, zoom, width, this.streamsById, this.expandedAllDayGroups, liveNowMs), c => c.top, c => c.height) };
			}
			cache = { records, buckets, stream, width, start: originMs, zoom, content, liveNowMs };
			this.columnCache.set(stream.id, cache);
		}
		const { content } = cache;
		const [start, end] = content.index.range(this.virtualPaintTop, this.virtualPaintBottom, content.kind === 'metric' ? 1 : 0);
		const shiftKey = this.canvas.compressed ? Math.round(this.coordShift) : 0;
		const key = `${start}:${end}:${input.selectedId || ''}:${shiftKey}:${liveNowMs ?? ''}`;
		const svgCoversPaint =
			!cache.svgRange ||
			(this.virtualPaintTop >= cache.svgRange[0] && this.virtualPaintBottom <= cache.svgRange[1]);
		if (cache.paintKey === key && svgCoversPaint) return;
		cache.paintKey = key;

		if (content.kind === 'buckets') {
			cache.svgRange = undefined;
			const fragment = document.createDocumentFragment();
			for (const b of content.index.items.slice(start, end)) fragment.append(this.buildBucketNode(b));
			bodyEl.replaceChildren(fragment);
			return;
		}
		if (content.kind === 'metric') {
			cache.svgRange = this.renderMetricColumn(bodyEl, stream, width, input, {
				points: content.index.items.slice(start, end), min: content.min, max: content.max, unit: content.unit
			});
			return;
		}

		cache.svgRange = undefined;
		const cards = content.index.items.slice(start, end).filter(c => c.top + c.height >= this.virtualPaintTop);
		const nextIds = new Set(cards.map(c => c.id));
		const existingById = new Map<string, HTMLElement>();
		const shiftChanged = cache.lastCoordShift !== this.coordShift;
		const widthChanged = cache.lastWidth !== width;
		cache.lastCoordShift = this.coordShift;
		cache.lastWidth = width;
		for (const child of Array.from(bodyEl.children)) {
			const el = child as HTMLElement;
			const id = el.dataset.recordId;
			if (id && nextIds.has(id)) existingById.set(id, el);
			else if (!this.keepMediaOrFocus(el)) el.remove();
			else {
				const retained = content.index.items.find(card => card.id === id);
				if (retained) this.positionCardNode(el, retained, width, input.selectedId === retained.record.id);
			}
		}
		let newNodes: DocumentFragment | null = null;
		for (const card of cards) {
			let node = existingById.get(card.id);
			const old = node && this.cardData.get(node);
			const isSelected = input.selectedId === card.record.id;
			const wantsMedia = Boolean(card.mediaKind);
			const wantsMap = Boolean(card.mapPoints?.length);
			const kindChanged =
				Boolean(node) &&
				(node!.classList.contains('osl-tl-media-card') !== wantsMedia ||
					node!.classList.contains('osl-tl-map-card') !== wantsMap ||
					node!.classList.contains('osl-tl-all-day-group') !== Boolean(card.allDayGroup));

			// Fast path: card already mounted with identical layout & coordinate shift — skip all DOM style writes.
			if (node && !kindChanged && old === card && !shiftChanged && !widthChanged) {
				if (node.classList.contains('is-selected') !== isSelected) {
					node.classList.toggle('is-selected', isSelected);
				}
				if (card.allDayGroup) {
					this.updateAllDayGroupNode(node, card, old, width);
				}
				continue;
			}

			// Player and map views reconcile edits by key. Avoid re-inserting an
			// unchanged element, which can interrupt playback in WebKit.
			if (node && (kindChanged || (!card.allDayGroup && old !== card && (wantsMedia || wantsMap)))) {
				const replacement = this.buildCardNode(card, stream, width);
				if (node !== replacement) node.replaceWith(replacement);
				node = replacement;
			} else if (node && old !== card && !card.allDayGroup &&
				(this.cardViewMode(old?.density) !== this.cardViewMode(card.density) ||
				 JSON.stringify(old?.presentation) !== JSON.stringify(card.presentation))) {
				node.replaceChildren();
				this.populateTextCard(node, card);
			}
			if (!node) {
				node = this.buildCardNode(card, stream, width);
				if (!newNodes) newNodes = document.createDocumentFragment();
				newNodes.append(node);
			}
			this.positionCardNode(node, card, width, isSelected);
		}
		if (newNodes) bodyEl.append(newNodes);
	}

	private positionCardNode(el: HTMLElement, card: PositionedCard, colWidth: number, isSelected: boolean) {
		const previous = this.cardData.get(el);
		this.cardData.set(el, card);
		el.style.top = `${card.top - this.coordShift}px`;
		el.style.height = `${card.height}px`;
		el.style.left = `calc(${card.leftPct}% + 4px)`;
		const availableWidth = `calc(${card.widthPct}% - 8px)`;
		el.style.width = availableWidth;
		el.dataset.density = card.density;
		el.classList.toggle('is-selected', isSelected);
		el.classList.toggle('is-deleted', !card.allDayGroup && Boolean(card.record.deleted));
		if (card.sourceColor) el.style.setProperty('--stream-color', card.sourceColor);
		else el.style.removeProperty('--stream-color');
		const effWidth = Math.max(24, (colWidth * card.widthPct) / 100 - 8);
		if (card.allDayGroup) {
			this.updateAllDayGroupNode(el, card, previous, colWidth);
			return;
		}

		const isPlainCard = !card.mediaKind && !el.dataset.mapKey;
		el.classList.toggle('is-interval', isPlainCard && card.isInterval);
		el.classList.toggle('is-tight', isPlainCard && card.height < 22);
		el.classList.toggle('is-tall', isPlainCard && card.height >= 52);
		el.classList.toggle('is-narrow', isPlainCard && effWidth < 110);

		if (card.mediaKind) {
			this.mediaView.updateSize(el.dataset.mediaKey || card.record.id, effWidth, card.height);
		} else if (el.dataset.mapKey) {
			this.mapView.updateSize(el.dataset.mapKey, card.height);
		}
	}

	private buildCardNode(
		card: PositionedCard,
		stream: StreamDefinition,
		colWidth: number
	): HTMLElement {
		const effWidth = Math.max(24, (colWidth * card.widthPct) / 100 - 8);
		if (card.allDayGroup) {
			const group = document.createElement('div');
			group.className = 'osl-tl-all-day-group';
			group.dataset.recordId = card.id;
			const toggle = document.createElement('button');
			toggle.type = 'button';
			toggle.className = 'osl-tl-all-day-toggle';
			toggle.addEventListener('click', () => {
				const current = this.cardData.get(group)?.allDayGroup;
				if (!current) return;
				if (current.expanded) this.expandedAllDayGroups.delete(current.key);
				else this.expandedAllDayGroups.add(current.key);
				this.columnCache.delete(stream.id);
				this.hideTooltip();
				this.scheduleRender(false);
			});
			const list = document.createElement('div');
			list.className = 'osl-tl-all-day-items';
			list.id = `all-day-items-${encodeURIComponent(card.id)}`;
			toggle.setAttribute('aria-controls', list.id);
			group.append(toggle, list);
			return group;
		}

		// Live interactive media card (video, audio + waveform, image)
		if (card.mediaKind) {
			const mediaKey = `${stream.id}\0${card.id}`;
			const el = this.mediaView.getOrCreate(mediaKey, card.record, card.title, effWidth, card.height);
			el.dataset.recordId = card.id;
			return el;
		}

		// Live interactive Leaflet map card (single point or grouped route)
		if (card.mapPoints?.length) {
			const mapKey = `${stream.id}\0${card.id}`;
			const el = this.mapView.getOrCreate(
				mapKey,
				card.record,
				card.mapPoints,
				effWidth,
				card.height,
				card.presentation.preview?.approximate
			);
			el.dataset.recordId = card.id;
			return el;
		}

		// Clean, type-aware record card (transactions, music, web, messages, tasks, notes, etc.)
		const btn = document.createElement('button');
		btn.type = 'button';
		btn.className = 'osl-tl-card';
		btn.dataset.recordId = card.id;
		this.populateTextCard(btn, card);

		return btn;
	}

	private cardViewMode(density?: PositionedCard['density']): 'columns' | 'mark' | 'sliver' {
		if (density === 'sliver') return 'sliver';
		if (density === 'mark') return 'mark';
		return 'columns';
	}

	private populateTextCard(button: HTMLElement, card: PositionedCard) {
		button.setAttribute('aria-label', [card.sourceLabel, card.title, card.subtitle].filter(Boolean).join(' · '));
		populateRecordCard(button, card.presentation, this.cardViewMode(card.density));
	}

	private updateAllDayGroupNode(el: HTMLElement, card: PositionedCard, previous: PositionedCard | undefined, width: number) {
		const group = card.allDayGroup!;
		const toggle = el.firstElementChild as HTMLButtonElement;
		const list = el.lastElementChild as HTMLElement;
		toggle.textContent = `${group.expanded ? '▾' : '▸'} All day · ${group.cards.length}`;
		toggle.setAttribute('aria-expanded', String(group.expanded));
		toggle.setAttribute('aria-label', `All day · ${group.cards.length} entries · ${formatDateHeading(card.startMs)}`);
		list.hidden = !group.expanded;
		if (!group.expanded) { list.replaceChildren(); return; }
		if (previous?.allDayGroup !== group) {
			const existing = new Map([...list.children].map(node => [(node as HTMLElement).dataset.recordId, node as HTMLElement]));
			for (const [index, child] of group.cards.entries()) {
				let node = existing.get(child.id);
				if (!node || this.cardData.get(node)?.record !== child.record) {
					const oldNode = node;
					node = this.buildCardNode(child, this.streamsById.get(child.record.stream_id)!, width);
					oldNode?.replaceWith(node);
				}
				this.cardData.set(node, child);
				node.dataset.density = 'compact';
				if (list.children[index] !== node) list.insertBefore(node, list.children[index] || null);
				existing.delete(child.id);
			}
			for (const node of existing.values()) node.remove();
		}
		for (const node of list.children) {
			const child = this.cardData.get(node as HTMLElement)!;
			node.classList.toggle('is-selected', this.currentInput?.selectedId === child.record.id);
			node.classList.toggle('is-deleted', Boolean(child.record.deleted));
		}
	}

	private renderMetricColumn(
		bodyEl: HTMLElement,
		stream: StreamDefinition,
		width: number,
		input: TimelineRenderInput,
		{ points, min, max, unit }: { points: MetricPoint[]; min: number; max: number; unit: string }
	): [number, number] | undefined {
		if (points.length === 0) { bodyEl.replaceChildren(); return undefined; }
		const fragment = document.createDocumentFragment();

		const unitLabel = unit ? displayUnit(unit) : '';
		const svg = document.createElementNS(SVG_NS, 'svg');
		svg.setAttribute('class', 'osl-tl-metric-svg');
		svg.setAttribute('width', String(width));
		const svgTop = Math.max(HEADER_HEIGHT, Math.floor((this.virtualPaintTop - 1000) / 500) * 500);
		const svgBottom = Math.min(
			this.canvas.virtualHeight,
			Math.max(svgTop + 1, Math.ceil((this.virtualPaintBottom + 1000) / 500) * 500)
		);
		const svgHeight = Math.max(1, svgBottom - svgTop);
		svg.style.top = `${svgTop - this.coordShift}px`;
		svg.setAttribute('height', String(svgHeight));
		svg.setAttribute('viewBox', `0 0 ${width} ${svgHeight}`);
		svg.setAttribute('role', 'group');
		svg.setAttribute('aria-label', `${stream.label}: ${formatMetricValue(min, points)}–${formatMetricValue(max, points)}${unitLabel ? ` ${unitLabel}` : ''}`);

		// Break polylines at missing (null) values — never silently interpolate across missingness!
		let segment: string[] = [];
		const flushSegment = () => {
			if (segment.length >= 2) {
				const poly = document.createElementNS(SVG_NS, 'polyline');
				poly.setAttribute('fill', 'none');
				poly.setAttribute('stroke', 'var(--stream-color)');
				poly.setAttribute('stroke-width', '1.75');
				poly.setAttribute('stroke-linecap', 'round');
				poly.setAttribute('stroke-linejoin', 'round');
				poly.setAttribute('points', segment.join(' '));
				svg.append(poly);
			}
			segment = [];
		};

		const labelBuckets = new Map<number, MetricPoint[]>();
		const labelWidth = Math.min(56, Math.max(36, width * 0.25));
		const graphWidth = Math.max(8, width - labelWidth - 16);
		for (const pt of points) {
			const x = 8 + ((pt.xPct - 12) / 76) * graphWidth;
			const localY = pt.y - svgTop;
			if (pt.value !== null) {
				const bucket = Math.floor(pt.y / 18);
				const values = labelBuckets.get(bucket) ?? [];
				values.push(pt);
				labelBuckets.set(bucket, values);
			}
			if (pt.value === null) {
				flushSegment();
				// Explicit missing value marker (hollow dashed circle)
				const miss = document.createElementNS(SVG_NS, 'circle');
				miss.setAttribute('cx', String(width * 0.5));
				miss.setAttribute('cy', String(localY));
				miss.setAttribute('r', '4');
				miss.setAttribute('class', 'osl-tl-metric-missing');
				miss.addEventListener('click', () => this.callbacks.onSelectRecord(pt.record));
				miss.addEventListener('mouseenter', (e) =>
					this.showRawTooltip(
						e,
						`${stream.label}: Missing\n${formatExactTimestamp(pt.record.event_time)}`
					)
				);
				miss.addEventListener('mouseleave', () => this.hideTooltip());
				svg.append(miss);
				continue;
			}

			segment.push(`${x.toFixed(1)},${localY.toFixed(1)}`);
			const dot = document.createElementNS(SVG_NS, 'circle');
			dot.setAttribute('cx', x.toFixed(1));
			dot.setAttribute('cy', localY.toFixed(1));
			dot.setAttribute('r', input.selectedId === pt.record.id ? '5' : '3.2');
			dot.setAttribute(
				'class',
				input.selectedId === pt.record.id ? 'osl-tl-metric-dot is-selected' : 'osl-tl-metric-dot'
			);
			dot.addEventListener('click', () => this.callbacks.onSelectRecord(pt.record));
			dot.addEventListener('mouseenter', (e) => {
				const ptUnit = pt.unit ? displayUnit(pt.unit) : '';
				const valText = pt.value !== null ? pt.value.toLocaleString('en-GB', { maximumFractionDigits: 2 }) : '';
				this.showRawTooltip(
					e,
					`${stream.label}: ${valText}${ptUnit ? ` ${ptUnit}` : ''}\n${formatExactTimestamp(pt.record.event_time)}`
				);
			});
			dot.addEventListener('mousemove', (e) => this.moveTooltip(e));
			dot.addEventListener('mouseleave', () => this.hideTooltip());
			svg.append(dot);
		}
		flushSegment();

		const aggregate = metricAggregateFor(stream);
		let previousLabelY = -Infinity;
		for (const [bucket, values] of labelBuckets) {
			const value = aggregateMetricValues(values, aggregate);
			const text = formatMetricValue(value, values);
			const labelY = bucket * 18 - svgTop + 12;
			if (labelY < previousLabelY + 14) continue;
			const anchor = values[values.length - 1];
			const label = document.createElementNS(SVG_NS, 'text');
			label.setAttribute('x', String(width - 8));
			label.setAttribute('y', labelY.toFixed(1));
			label.setAttribute('text-anchor', 'end');
			label.setAttribute('class', 'osl-tl-metric-value');
			label.setAttribute('role', 'button');
			label.setAttribute('tabindex', '0');
			const count = values.reduce((total, point) => total + point.sampleCount, 0);
			const summary = `${stream.label}: ${text}${unitLabel ? ` ${unitLabel}` : ''}${count > 1 ? ` · ${aggregate} of ${count} readings` : ''}`;
			label.setAttribute('aria-label', summary);
			label.textContent = text;
			label.addEventListener('click', () => this.callbacks.onSelectRecord(anchor.record));
			label.addEventListener('keydown', (event) => {
				if (event.key === 'Enter' || event.key === ' ') {
					event.preventDefault();
					this.callbacks.onSelectRecord(anchor.record);
				}
			});
			label.addEventListener('mouseenter', (event) => this.showRawTooltip(event, `${summary}\n${formatExactTimestamp(new Date(anchor.timeMs).toISOString())}`));
			label.addEventListener('mousemove', (event) => this.moveTooltip(event));
			label.addEventListener('mouseleave', () => this.hideTooltip());
			svg.append(label);
			previousLabelY = labelY;
		}

		fragment.append(svg);
		bodyEl.replaceChildren(fragment);
		return [svgTop, svgBottom];
	}

	private buildBucketNode(b: PositionedBucket): HTMLElement {
		if (b.isPlaceholder) {
			const el = document.createElement('div');
			el.className = 'osl-tl-card osl-tl-placeholder';
			el.setAttribute('aria-hidden', 'true');
			el.style.top = `${b.top - this.coordShift}px`;
			el.style.height = `${b.height}px`;
			el.style.left = `calc(${b.leftPct ?? 0}% + 4px)`;
			const availableWidth = `calc(${b.widthPct ?? 100}% - 8px)`;
			el.style.width = availableWidth;
			return el;
		}

		const btn = document.createElement('button');
		btn.type = 'button';
		btn.className = 'osl-tl-card osl-tl-bucket';
		btn.style.top = `${b.top - this.coordShift}px`;
		btn.style.height = `${b.height}px`;
		btn.style.left = '4px';
		btn.style.width = 'calc(100% - 8px)';
		btn.setAttribute('aria-label', [b.label, b.sublabel].filter(Boolean).join(' · '));

		const title = document.createElement('span');
		title.className = 'osl-tl-card-title';
		title.textContent = b.label;
		btn.append(title);
		if (b.sublabel) {
			const sub = document.createElement('span');
			sub.className = 'osl-tl-card-meta';
			sub.textContent = b.sublabel;
			btn.append(sub);
		}
		btn.addEventListener('click', () => this.callbacks.onSelectBucket(b.bucket));
		btn.addEventListener('mouseenter', (e) =>
			this.showRawTooltip(
				e,
				`${b.label}${b.sublabel ? ` (${b.sublabel})` : ''}\n${formatExactTimestamp(b.bucket.start)} → ${formatExactTimestamp(b.bucket.end)}\nClick to zoom in`
			)
		);
		btn.addEventListener('mousemove', (e) => this.moveTooltip(e));
		btn.addEventListener('mouseleave', () => this.hideTooltip());
		return btn;
	}

	private showTooltip(e: MouseEvent, card: PositionedCard) {
		const lines = [card.title];
		if (card.subtitle) lines.push(card.subtitle);
		const timePart = card.isAllDay
			? `${formatDateHeading(card.startMs)} · All day`
			: formatExactTimestamp(card.record.event_time);
		const durPart = card.isInterval ? ` · ${formatDurationMs(card.endMs - card.startMs)}` : '';
		const metaLine = [card.sourceLabel, `${timePart}${durPart}`].filter(Boolean).join(' · ');
		lines.push(metaLine);
		this.showRawTooltip(e, lines.join('\n'));
	}

	private showRawTooltip(e: MouseEvent, text: string) {
		if (!this.supportsHoverTooltip()) return;
		this.tooltip.textContent = text;
		this.tooltip.hidden = false;
		this.moveTooltip(e);
	}

	private moveTooltip(e: MouseEvent) {
		if (this.tooltip.hidden) return;
		const pad = 12;
		const margin = 8;
		const hostRect = this.root.getBoundingClientRect();
		const hostW = hostRect.width || this.root.clientWidth || window.innerWidth;
		const hostH = hostRect.height || this.root.clientHeight || window.innerHeight;
		const localX = e.clientX - hostRect.left;
		const localY = e.clientY - hostRect.top;
		const maxW = Math.min(280, Math.max(160, hostW - margin * 2));
		const tipW = Math.min(this.tooltip.offsetWidth || 240, maxW);
		const tipH = this.tooltip.offsetHeight || 72;

		let x = localX + pad;
		if (x + tipW > hostW - margin) {
			x = localX - pad - tipW;
		}
		x = Math.max(margin, Math.min(hostW - tipW - margin, x));

		let y = localY + pad;
		if (y + tipH > hostH - margin) {
			y = localY - pad - tipH;
		}
		y = Math.max(margin, Math.min(hostH - tipH - margin, y));

		this.tooltip.style.transform = `translate(${Math.round(x)}px, ${Math.round(y)}px)`;
	}

	private hideTooltip() {
		if (!this.tooltip.hidden) {
			this.tooltip.hidden = true;
		}
	}

	destroy() {
		this.destroyed = true;
		if (this.renderFrame !== null) cancelAnimationFrame(this.renderFrame);
		if (this.suppressFrame !== null) cancelAnimationFrame(this.suppressFrame);
		if (this.loadingTimer) clearTimeout(this.loadingTimer);
		this.columnCache.clear();
		this.rail.clear();
		this.cancelColumnDrag();
		this.cancelColumnResize(false);
		if (this.scrollDebounce) clearTimeout(this.scrollDebounce);
		if (this.rangeDebounce) clearTimeout(this.rangeDebounce);
		if (this.wheelRangeDebounce) clearTimeout(this.wheelRangeDebounce);
		if (this.nowTimer) clearInterval(this.nowTimer);
		this.resizeObserver?.disconnect();
		this.grid.removeEventListener('click', this.handleCardEvent);
		this.grid.removeEventListener('mouseenter', this.handleCardEvent, true);
		this.grid.removeEventListener('mousemove', this.handleCardEvent);
		this.grid.removeEventListener('mouseleave', this.handleCardEvent, true);
		this.viewport.removeEventListener('scroll', this.handleScroll);
		this.viewport.removeEventListener('wheel', this.handleWheel);
		this.viewport.removeEventListener('gesturestart', this.handleGestureStart);
		this.viewport.removeEventListener('gesturechange', this.handleGestureChange);
		this.viewport.removeEventListener('gestureend', this.handleGestureEnd);
		this.viewport.removeEventListener('pointerdown', this.handleViewportPointerDown);
		this.viewport.removeEventListener('mouseleave', this.handleViewportMouseLeave);
		this.viewport.removeEventListener('touchstart', this.handleTouchStart);
		this.viewport.removeEventListener('touchmove', this.handleTouchMove);
		this.viewport.removeEventListener('touchend', this.handleTouchEnd);
		window.removeEventListener('keydown', this.handleModifierKeyDown, true);
		window.removeEventListener('keyup', this.handleModifierKeyUp, true);
		window.removeEventListener('blur', this.handleWindowBlur);
		window.removeEventListener('resize', this.handleWindowResize);
		document.removeEventListener('visibilitychange', this.handleVisibilityChange);
		this.mediaView.destroy();
		this.mapView.destroy();
		this.columnElements.clear();
		this.root.innerHTML = '';
	}
}
