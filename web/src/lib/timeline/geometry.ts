import { dateTimeFormatter } from '../registry/formatting';
import type { TimelineResolution } from '../api/types';

export const HEADER_HEIGHT = 48;
export const COMPACT_TIME_RAIL_WIDTH = 52;
export const TIME_RAIL_WIDTH = 68;
export const MINUTE_MS = 60_000;
export const HOUR_MS = 60 * MINUTE_MS;
export const DAY_MS = 24 * HOUR_MS;
export const YEAR_MS = 365 * DAY_MS;
/** Safe upper bound for CSS element height across WebKit/WKWebView, Blink, and Gecko. */
export const MAX_CANVAS_HEIGHT = 15_000_000;

/** Zoom is measured in vertical pixels per minute. */
export interface ZoomPreset {
	label: string;
	resolution: TimelineResolution;
	zoom: number;
}

export const ZOOM_PRESETS: ZoomPreset[] = [
	{ label: 'Records', resolution: 'records', zoom: 3.0 },
	{ label: 'Hours', resolution: 'hour', zoom: 0.65 },
	{ label: 'Day', resolution: 'day', zoom: 0.14 },
	{ label: 'Week', resolution: 'week', zoom: 0.025 },
	{ label: 'Month', resolution: 'month', zoom: 0.005 },
	{ label: 'Year', resolution: 'year', zoom: 0.0006 },
	{ label: 'Decade', resolution: 'decade', zoom: 0.00007 }
];

export const MIN_ZOOM = 0.00004; // ~decades visible in one screen
export const MAX_ZOOM = 12;      // individual second/minute records spaciously visible
export const DEFAULT_ZOOM = 1.2; // ~72px per hour — calm day view

export function clampZoom(zoom: number): number {
	if (!Number.isFinite(zoom)) return DEFAULT_ZOOM;
	return Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, zoom));
}

/**
 * Selects the backend API resolution matching the current zoom & viewport height.
 * Aligns with the legacy Obsidian Timeline zoom spectrum (records → decade).
 */
export function resolutionForZoom(zoom: number, viewportHeight = 760): TimelineResolution {
	const visibleMinutes = Math.max(60, viewportHeight - HEADER_HEIGHT) / zoom;
	const visibleDays = visibleMinutes / 1440;
	if (visibleDays >= 5 * 365.2425) return 'decade';
	if (visibleDays >= 1.2 * 365.2425) return 'year';
	if (visibleDays >= 55) return 'month';
	if (visibleDays >= 12) return 'week';
	if (visibleDays >= 3.0) return 'day';
	if (zoom >= 0.85) return 'records';
	if (zoom >= 0.45) return 'hour';
	if (zoom >= 0.2) return '3h';
	if (zoom >= 0.1) return 'period';
	return '12h';
}

export function zoomStepLabel(zoom: number, viewportHeight = 760): string {
	const res = resolutionForZoom(zoom, viewportHeight);
	switch (res) {
		case 'record':
		case 'records':
			return 'Records';
		case 'hour':
			return 'Hour';
		case '3h':
			return '3h';
		case 'period':
			return '6h';
		case '12h':
			return '12h';
		case 'day':
			return 'Day';
		case 'week':
			return 'Week';
		case 'month':
			return 'Month';
		case 'year':
			return 'Year';
		case 'decade':
			return 'Decade';
	}
}

export interface TimeTick {
	timeMs: number;
	y: number;
	label: string;
	isMajor: boolean;
	dayBoundary?: string;
}

/**
 * Generates clean, non-overlapping vertical time ticks in the visible window [startMs, endMs].
 * In Open Source Life Timeline, time flows downward (older at top → newer at bottom, or newer at bottom near "now"),
 * matching the continuous calendar scroll of the Obsidian timeline.
 */
export function buildTimeTicks(
	windowStartMs: number,
	windowEndMs: number,
	zoom: number,
	tz?: string,
	originMs = windowStartMs
): TimeTick[] {
	const ticks: TimeTick[] = [];
	const spanMs = windowEndMs - windowStartMs;
	if (spanMs <= 0 || zoom <= 0) return ticks;

	// Choose tick spacing so labels are roughly 52-90px apart
	const targetMinutes = 64 / zoom;
	const yFor = (ms: number) => HEADER_HEIGHT + ((ms - originMs) / MINUTE_MS) * zoom;

	if (targetMinutes <= 15) {
		const stepMin = targetMinutes <= 5 ? 5 : 15;
		const stepMs = stepMin * MINUTE_MS;
		const first = Math.ceil(windowStartMs / stepMs) * stepMs;
		for (let t = first; t <= windowEndMs; t += stepMs) {
			const d = new Date(t);
			const isHour = d.getMinutes() === 0;
			const isMidnight = isHour && d.getHours() === 0;
			ticks.push({
				timeMs: t,
				y: yFor(t),
				label: formatTick(t, isMidnight ? 'day' : 'time', tz),
				isMajor: isHour,
				dayBoundary: isMidnight ? formatTick(t, 'dayLong', tz) : undefined
			});
		}
		return ticks;
	}

	if (targetMinutes <= 60 * 6) {
		const stepHours = targetMinutes <= 60 ? 1 : targetMinutes <= 180 ? 3 : 6;
		const stepMs = stepHours * HOUR_MS;
		const first = Math.ceil(windowStartMs / stepMs) * stepMs;
		for (let t = first; t <= windowEndMs; t += stepMs) {
			const d = new Date(t);
			const isMidnight = d.getHours() === 0 && d.getMinutes() === 0;
			ticks.push({
				timeMs: t,
				y: yFor(t),
				label: formatTick(t, isMidnight ? 'day' : 'time', tz),
				isMajor: isMidnight || d.getHours() % 6 === 0,
				dayBoundary: isMidnight ? formatTick(t, 'dayLong', tz) : undefined
			});
		}
		return ticks;
	}

	if (targetMinutes <= 1440 * 7) {
		const stepDays = targetMinutes <= 1440 ? 1 : targetMinutes <= 1440 * 3 ? 3 : 7;
		const stepMs = stepDays * DAY_MS;
		// Anchor multi-day ticks to UTC epoch multiples so scrolling never shifts tick phase
		const first = Math.ceil(windowStartMs / stepMs) * stepMs;
		for (let t = first; t <= windowEndMs; t += stepMs) {
			const cur = new Date(t);
			const isMonthStart = cur.getUTCDate() === 1;
			ticks.push({
				timeMs: t,
				y: yFor(t),
				label: formatTick(t, 'day', tz),
				isMajor: isMonthStart || stepDays === 1,
				dayBoundary: formatTick(t, 'dayLong', tz)
			});
		}
		return ticks;
	}

	if (targetMinutes <= 1440 * 120) {
		// Month ticks
		const d = new Date(windowStartMs);
		const cur = new Date(Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1));
		while (cur.getTime() <= windowEndMs) {
			const t = cur.getTime();
			if (t >= windowStartMs) {
				const isYear = cur.getUTCMonth() === 0;
				ticks.push({
					timeMs: t,
					y: yFor(t),
					label: formatTick(t, isYear ? 'year' : 'month', tz),
					isMajor: isYear,
					dayBoundary: isYear ? String(cur.getUTCFullYear()) : undefined
				});
			}
			cur.setUTCMonth(cur.getUTCMonth() + 1);
		}
		return ticks;
	}

	// Year or decade ticks
	const stepYears = targetMinutes > 1440 * 365 * 4 ? 5 : 1;
	const startYear = Math.floor(new Date(windowStartMs).getUTCFullYear() / stepYears) * stepYears;
	const endYear = new Date(windowEndMs).getUTCFullYear() + stepYears;
	for (let yr = startYear; yr <= endYear; yr += stepYears) {
		const t = Date.UTC(yr, 0, 1);
		if (t >= windowStartMs && t <= windowEndMs) {
			ticks.push({
				timeMs: t,
				y: yFor(t),
				label: String(yr),
				isMajor: yr % 10 === 0 || stepYears === 1,
				dayBoundary: String(yr)
			});
		}
	}
	return ticks;
}

function formatTick(
	ms: number,
	mode: 'time' | 'day' | 'dayLong' | 'month' | 'year',
	tz?: string
): string {
	try {
		switch (mode) {
			case 'time':
				return dateTimeFormatter({
					timeZone: tz,
					hour: '2-digit',
					minute: '2-digit',
					hour12: false
				}).format(ms);
			case 'day':
				return dateTimeFormatter({
					timeZone: tz,
					day: 'numeric',
					month: 'short'
				}).format(ms);
			case 'dayLong':
				return dateTimeFormatter({
					timeZone: tz,
					weekday: 'short',
					day: 'numeric',
					month: 'short',
					year: 'numeric'
				}).format(ms);
			case 'month':
				return dateTimeFormatter({
					timeZone: tz,
					month: 'short',
					year: '2-digit'
				}).format(ms);
			case 'year':
				return String(new Date(ms).getUTCFullYear());
		}
	} catch {
		return new Date(ms).toISOString().slice(0, 10);
	}
}

/** Computes a bounded fetch window [startMs, endMs] around a focus timestamp with comfortable scroll buffer. */
export function computeTimelineWindow(
	centerMs: number,
	zoom: number,
	viewportHeight = 800
): { startMs: number; endMs: number; totalHeight: number } {
	const visibleMinutes = Math.max(120, viewportHeight - HEADER_HEIGHT) / zoom;
	// Load ~3x viewport height so scrolling is butter-smooth without pulling huge archive ranges
	const halfSpanMs = Math.max(HOUR_MS * 6, visibleMinutes * MINUTE_MS * 1.75);
	const startMs = centerMs - halfSpanMs;
	const endMs = centerMs + halfSpanMs;
	const totalHeight = Math.max(
		viewportHeight,
		HEADER_HEIGHT + ((endMs - startMs) / MINUTE_MS) * zoom
	);
	return { startMs, endMs, totalHeight };
}

export interface TimelineBoundsMs {
	startMs: number;
	endMs: number;
}

export interface TimelineCanvasLayout {
	startMs: number;
	endMs: number;
	zoom: number;
	/** Exact unscaled pixel height for [startMs, endMs] at zoom. */
	virtualHeight: number;
	/** Fixed DOM height for .osl-tl-grid (<= MAX_CANVAS_HEIGHT), independent of scroll/chunks. */
	domHeight: number;
	/** True only when virtualHeight exceeds MAX_CANVAS_HEIGHT and virtual-to-DOM mapping is active. */
	compressed: boolean;
}

function floorUtcMonth(ms: number): number {
	const d = new Date(ms);
	return Date.UTC(d.getUTCFullYear(), d.getUTCMonth(), 1);
}

function ceilUtcMonth(ms: number): number {
	const d = new Date(ms);
	return Date.UTC(d.getUTCFullYear(), d.getUTCMonth() + 1, 1);
}

/**
 * Resolves fixed, known canvas time bounds [startMs, endMs] from bootstrap archive bounds
 * (or a sensible default multi-year range when absent), padded cleanly to month boundaries
 * so records and "now" sit comfortably inside without shifting on scroll or chunk loads.
 */
export function resolveTimelineCanvasBounds(
	bounds: TimelineBoundsMs | null | undefined,
	anchorMs: number,
	nowMs = Date.now()
): TimelineBoundsMs {
	const safeAnchor = Number.isFinite(anchorMs) ? anchorMs : nowMs;
	const hasStart = bounds != null && Number.isFinite(bounds.startMs);
	const hasEnd = bounds != null && Number.isFinite(bounds.endMs);

	const earliestRaw = hasStart
		? Math.min(bounds!.startMs, safeAnchor)
		: Math.min(nowMs, safeAnchor) - 5 * YEAR_MS;
	const latestRaw = Math.max(hasEnd ? bounds!.endMs : -Infinity, nowMs, safeAnchor);

	let startMs = floorUtcMonth(earliestRaw - 30 * DAY_MS);
	const endMs = ceilUtcMonth(latestRaw + 30 * DAY_MS);

	if (endMs - startMs < YEAR_MS) {
		startMs = floorUtcMonth(endMs - YEAR_MS);
	}
	return { startMs, endMs };
}

/**
 * Computes fixed canvas geometry for a known time span [startMs, endMs] at a given zoom.
 * Height depends strictly on the known time span and zoom — never on scroll position or loaded chunks.
 */
export function computeTimelineCanvas(
	startMs: number,
	endMs: number,
	zoom: number
): TimelineCanvasLayout {
	const safeZoom = clampZoom(zoom);
	const spanMs = Math.max(HOUR_MS, endMs - startMs);
	const virtualHeight = HEADER_HEIGHT + (spanMs / MINUTE_MS) * safeZoom;
	const compressed = virtualHeight > MAX_CANVAS_HEIGHT;
	const domHeight = compressed
		? MAX_CANVAS_HEIGHT
		: Math.max(HEADER_HEIGHT, Math.round(virtualHeight));
	return {
		startMs,
		endMs: startMs + spanMs,
		zoom: safeZoom,
		virtualHeight,
		domHeight,
		compressed
	};
}

export function virtualScrollTopToDomScrollTop(
	virtualScrollTop: number,
	canvas: TimelineCanvasLayout,
	viewportHeight: number
): number {
	const maxVirtual = Math.max(0, canvas.virtualHeight - viewportHeight);
	const maxDom = Math.max(0, Math.max(canvas.domHeight, viewportHeight) - viewportHeight);
	if (maxVirtual <= 0 || maxDom <= 0) return 0;
	const clamped = Math.max(0, Math.min(maxVirtual, virtualScrollTop));
	if (!canvas.compressed) return Math.min(maxDom, clamped);
	return (clamped / maxVirtual) * maxDom;
}

export function domScrollTopToVirtualScrollTop(
	domScrollTop: number,
	canvas: TimelineCanvasLayout,
	viewportHeight: number
): number {
	const maxVirtual = Math.max(0, canvas.virtualHeight - viewportHeight);
	const maxDom = Math.max(0, Math.max(canvas.domHeight, viewportHeight) - viewportHeight);
	if (maxVirtual <= 0 || maxDom <= 0) return 0;
	const clamped = Math.max(0, Math.min(maxDom, domScrollTop));
	if (!canvas.compressed) return Math.min(maxVirtual, clamped);
	return (clamped / maxDom) * maxVirtual;
}
