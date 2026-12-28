import type { OverviewBucket, StreamDefinition, TimelineRecord } from '../api/types';
import { displayUnit } from '../registry/currency';
import { recordPresentation, type RecordPresentation } from '../registry/presentation';
import {
	extractCoordinates,
	extractRecordNumericValue,
	extractRecordSubtitle,
	extractRecordTitle,
	extractRecordUnit,
	resolveRenderer
} from '../registry/stream';
import { HEADER_HEIGHT, MINUTE_MS, TIME_RAIL_WIDTH } from './geometry';
import type { MapPoint } from './map-view';
import { mediaKindFor, previewableMedia, type MediaKind } from './media-view';
import { splitAllDayEntries } from './all-day';

export type CardDensity = 'full' | 'compact' | 'mark' | 'sliver';

export const MIN_INTERVAL_HEIGHT_PX = 4;
const MAX_CARD_HEIGHT_PX = 24000;
const MAX_MAP_HEIGHT_PX = 4800;
const SAFE_HEX_COLOR = /^#(?:[0-9a-f]{3}|[0-9a-f]{4}|[0-9a-f]{6}|[0-9a-f]{8})$/i;

export function cardDensity(width: number, height: number): CardDensity {
	if (height < 13) return 'sliver';
	if (width < 44) return 'mark';
	if (width >= 110 && height >= 36) return 'full';
	return 'compact';
}

function recordFields(record: TimelineRecord): Record<string, unknown> | undefined {
	const raw = record.payload?.fields;
	return raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, unknown>) : undefined;
}

function extractRecordColor(record: TimelineRecord): string | undefined {
	const payload = record.payload || {};
	const fields = recordFields(record);
	for (const candidate of [payload.project_color, fields?.project_color, payload.color, fields?.color]) {
		if (typeof candidate === 'string') {
			const trimmed = candidate.trim();
			if (SAFE_HEX_COLOR.test(trimmed)) return trimmed;
		}
	}
	return undefined;
}

export function locationPreviewHeight(width: number): number {
	return Math.max(96, Math.min(140, Math.round((width * 9) / 16)));
}

export function mediaPreviewHeight(kind: MediaKind, width: number): number {
	if (kind === 'audio') return 72;
	return Math.max(88, Math.min(144, Math.round((width * 9) / 16)));
}

export interface PositionedCard {
	id: string;
	record: TimelineRecord;
	top: number;
	height: number;
	leftPct: number;
	widthPct: number;
	density: CardDensity;
	title: string;
	subtitle?: string;
	presentation: RecordPresentation;
	sourceLabel?: string;
	sourceColor?: string;
	mediaKind?: MediaKind | null;
	mapPoints?: MapPoint[];
	startMs: number;
	endMs: number;
	isAllDay: boolean;
	isInterval: boolean;
	allDayGroup?: { key: string; cards: PositionedCard[]; expanded: boolean };
}

export interface PositionedBucket {
	key: string;
	bucket: OverviewBucket;
	top: number;
	height: number;
	leftPct?: number;
	widthPct?: number;
	isPlaceholder?: boolean;
	label: string;
	sublabel: string;
}

export interface MetricPoint {
	record: TimelineRecord;
	records: TimelineRecord[];
	timeMs: number;
	y: number;
	value: number | null;
	unit: string;
	xPct: number;
	sampleCount: number;
}

export type MetricAggregate = 'mean' | 'sum' | 'last';

export function metricAggregateFor(stream: StreamDefinition): MetricAggregate {
	const id = stream.calculations?.[0]?.id;
	return id === 'sum' || id === 'last' ? id : 'mean';
}

export function aggregateMetricValues(points: MetricPoint[], mode: MetricAggregate): number {
	if (!points.length) return 0;
	if (mode === 'last') return points.reduce((latest, point) => point.timeMs >= latest.timeMs ? point : latest).value ?? 0;
	if (mode === 'sum') return points.reduce((total, point) => total + (point.value ?? 0), 0);
	const weight = points.reduce((total, point) => total + point.sampleCount, 0);
	return points.reduce((total, point) => total + (point.value ?? 0) * point.sampleCount, 0) / weight;
}

export function formatMetricValue(value: number, points: MetricPoint[]): string {
	const records = points.flatMap((point) => point.records);
	const whole = records.length > 0 && records.every((record) => Number.isInteger(record.payload?.value));
	return String(Number(value.toFixed(whole ? 0 : 2)));
}

export interface ColumnLayout {
	stream: StreamDefinition;
	pinned: boolean;
	width: number;
	leftStickyPx: number;
	cards: PositionedCard[];
	buckets: PositionedBucket[];
	metricPoints: MetricPoint[];
	metricMin: number;
	metricMax: number;
	metricUnit: string;
}

export const DEFAULT_COLUMN_WIDTH_SCALE = 1;
export const MIN_COLUMN_WIDTH_SCALE = 0.3;
export const MAX_COLUMN_WIDTH_SCALE = 3;
export const MIN_COLUMN_WIDTH_PX = 48;
export const MAX_COLUMN_WIDTH_PX = 960;

export const DEFAULT_SIDEBAR_WIDTH_PX = 448;
export const MIN_SIDEBAR_WIDTH_PX = 280;
export const MAX_SIDEBAR_WIDTH_PX = 1200;
export const COMPACT_VIEWPORT_BREAKPOINT_PX = 640;

/**
 * Caps rendered column width on narrow phone viewports so a single wide desktop column
 * never exceeds the available canvas width, without mutating saved user preferences.
 */
export function effectiveColumnWidth(
	renderedWidthPx: number,
	viewportWidth: number,
	railWidth = TIME_RAIL_WIDTH
): number {
	const safeWidth = clampColumnWidthPx(renderedWidthPx);
	if (!Number.isFinite(viewportWidth) || viewportWidth <= 0 || viewportWidth >= COMPACT_VIEWPORT_BREAKPOINT_PX) {
		return safeWidth;
	}
	const maxForViewport = Math.max(140, Math.floor(viewportWidth - railWidth - 16));
	return Math.min(safeWidth, maxForViewport);
}

/**
 * Determines how many leading pinned columns may remain `position: sticky` while still
 * leaving a readable horizontal scroll area for unpinned columns.
 * Never mutates the user's pinned preference; overflow pinned columns remain first in order.
 */
export function computeStickyPinnedCount(
	widths: number[],
	pinnedCount: number,
	viewportWidth: number,
	railWidth = TIME_RAIL_WIDTH
): number {
	const clampedPinned = Math.max(0, Math.min(pinnedCount, widths.length));
	if (clampedPinned === 0) return 0;
	if (!Number.isFinite(viewportWidth) || viewportWidth <= 0) return clampedPinned;
	if (clampedPinned >= widths.length) return clampedPinned;

	const minScrollRoom = Math.max(120, Math.min(180, Math.round(viewportWidth * 0.42)));
	const maxStickyTotal = viewportWidth - railWidth - minScrollRoom;
	if (maxStickyTotal <= 0) return 0;

	let used = 0;
	let count = 0;
	for (let i = 0; i < clampedPinned; i++) {
		if (used + widths[i] > maxStickyTotal) break;
		used += widths[i];
		count++;
	}
	return count;
}

const MIN_STORED_COLUMN_BASE_PX = MIN_COLUMN_WIDTH_PX / MAX_COLUMN_WIDTH_SCALE;
const MAX_STORED_COLUMN_BASE_PX = MAX_COLUMN_WIDTH_PX / MIN_COLUMN_WIDTH_SCALE;

export function clampSidebarWidth(width: number, maxViewportWidth?: number): number {
	if (!Number.isFinite(width) || width <= 0) return DEFAULT_SIDEBAR_WIDTH_PX;
	const maxAllowed =
		typeof maxViewportWidth === 'number' && Number.isFinite(maxViewportWidth) && maxViewportWidth > 0
			? Math.max(MIN_SIDEBAR_WIDTH_PX, Math.min(MAX_SIDEBAR_WIDTH_PX, Math.round(maxViewportWidth)))
			: MAX_SIDEBAR_WIDTH_PX;
	return Math.max(MIN_SIDEBAR_WIDTH_PX, Math.min(maxAllowed, Math.round(width)));
}

export function clampColumnWidthScale(scale: number): number {
	if (!Number.isFinite(scale) || scale <= 0) return DEFAULT_COLUMN_WIDTH_SCALE;
	return Math.max(MIN_COLUMN_WIDTH_SCALE, Math.min(MAX_COLUMN_WIDTH_SCALE, scale));
}

export function clampColumnWidthPx(width: number): number {
	if (!Number.isFinite(width) || width <= 0) return MIN_COLUMN_WIDTH_PX;
	return Math.max(MIN_COLUMN_WIDTH_PX, Math.min(MAX_COLUMN_WIDTH_PX, Math.round(width)));
}

export function sanitizeColumnWidths(raw: unknown): Record<string, number> {
	if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {};
	const out: Record<string, number> = {};
	for (const [id, val] of Object.entries(raw as Record<string, unknown>)) {
		if (!id || typeof val !== 'number' || !Number.isFinite(val) || val <= 0) continue;
		const clamped = Math.max(
			MIN_STORED_COLUMN_BASE_PX,
			Math.min(MAX_STORED_COLUMN_BASE_PX, val)
		);
		out[id] = Number(clamped.toFixed(2));
	}
	return out;
}

export function baseWidthForRenderedColumnWidth(
	renderedPx: number,
	scale = DEFAULT_COLUMN_WIDTH_SCALE
): number {
	const clampedPx = clampColumnWidthPx(renderedPx);
	const clampedScale = clampColumnWidthScale(scale);
	if (Math.abs(clampedScale - 1) < 1e-6) {
		return clampedPx;
	}
	const base = clampedPx / clampedScale;
	return Number(
		Math.max(MIN_STORED_COLUMN_BASE_PX, Math.min(MAX_STORED_COLUMN_BASE_PX, base)).toFixed(2)
	);
}

export function defaultColumnWidth(stream: StreamDefinition): number {
	const r = resolveRenderer(stream);
	if (r === 'metric') return 156;
	if (r === 'location') return 200;
	if (r === 'media') return 208;
	return 204;
}

export function columnWidthForStream(
	stream: StreamDefinition,
	scale = DEFAULT_COLUMN_WIDTH_SCALE,
	columnWidths?: Record<string, number>
): number {
	const custom = columnWidths?.[stream.id];
	const base =
		typeof custom === 'number' && Number.isFinite(custom) && custom > 0
			? custom
			: defaultColumnWidth(stream);
	return clampColumnWidthPx(base * clampColumnWidthScale(scale));
}

export function computeAutoFitColumnWidth(
	stream: StreamDefinition,
	records: TimelineRecord[],
	buckets: OverviewBucket[],
	measureText?: (text: string, font: string) => number,
	streamsById?: Map<string, StreamDefinition>
): number {
	const measure =
		measureText ??
		((text: string, font: string) => {
			const isTitle = font.includes('600');
			return text.length * (isTitle ? 7.4 : 6.5);
		});

	const headerFont = '600 12.5px -apple-system, BlinkMacSystemFont, sans-serif';
	const cardTitleFont = '600 12px -apple-system, BlinkMacSystemFont, sans-serif';
	const cardSubFont = '400 11px -apple-system, BlinkMacSystemFont, sans-serif';

	// Header label + dot (8px) + gap (8px) + horizontal padding (20px) + breathing room (26px)
	let maxNeeded = measure(stream.label, headerFont) + 62;
	const renderer = resolveRenderer(stream);

	if (renderer === 'metric') {
		maxNeeded = Math.max(maxNeeded, defaultColumnWidth(stream));
	} else if (buckets.length > 0 && records.length === 0) {
		for (const bucket of buckets.slice(0, 100)) {
			const { label, sublabel } = overviewBucketLabels(bucket);
			maxNeeded = Math.max(
				maxNeeded,
				measure(label, cardTitleFont) + 34,
				measure(sublabel, cardSubFont) + 34
			);
		}
	} else {
		if (renderer === 'media') {
			maxNeeded = Math.max(maxNeeded, defaultColumnWidth(stream));
		}
		for (const record of records.slice(0, 120)) {

			const title = extractRecordTitle(record, stream);
			if (title) {
				maxNeeded = Math.max(maxNeeded, measure(title, cardTitleFont) + 34);
			}
			const sub = extractRecordSubtitle(record, stream);
			if (sub) {
				maxNeeded = Math.max(maxNeeded, measure(sub, cardSubFont) + 34);
			}
		}
	}

	return clampColumnWidthPx(Math.max(112, Math.min(460, Math.ceil(maxNeeded))));
}

export interface WheelPinchEventLike {
	ctrlKey: boolean;
	metaKey: boolean;
	shiftKey: boolean;
	deltaX: number;
	deltaY: number;
}

export interface WheelPinchIntent {
	mode: 'zoom' | 'columns';
	delta: number;
	factor: number;
}

/**
 * Classifies trackpad pinch (`ctrlKey`) or Cmd/Ctrl + wheel gestures.
 * Holding Shift switches from vertical time-scale zoom to horizontal column-width scaling.
 * Uses the dominant axis because macOS may map Shift+wheel vertical deltas onto `deltaX`.
 */
export function resolveWheelPinchIntent(
	e: WheelPinchEventLike,
	shiftKeyPressed = false
): WheelPinchIntent | null {
	if (!e.ctrlKey && !e.metaKey) return null;
	const delta = Math.abs(e.deltaY) >= Math.abs(e.deltaX) ? e.deltaY : e.deltaX;
	if (!Number.isFinite(delta) || delta === 0) return null;
	const mode: 'zoom' | 'columns' = e.shiftKey || shiftKeyPressed ? 'columns' : 'zoom';
	const factor = Math.exp(-delta * 0.004);
	return { mode, delta, factor };
}

/**
 * Computes the updated horizontal scrollLeft after scaling columns so the column point
 * under the pointer (or at the pinned-column boundary) stays visually stationary.
 */
export function remapHorizontalScrollPosition(
	scrollLeft: number,
	pointerOffsetX: number,
	oldWidths: number[],
	newWidths: number[],
	pinnedCount = 0,
	timeRailWidth = TIME_RAIL_WIDTH
): number {
	if (oldWidths.length === 0 || oldWidths.length !== newWidths.length) {
		return Math.max(0, scrollLeft);
	}

	const clampedPinned = Math.max(0, Math.min(pinnedCount, oldWidths.length));
	let oldPinnedWidth = 0;
	let newPinnedWidth = 0;
	for (let i = 0; i < clampedPinned; i++) {
		oldPinnedWidth += oldWidths[i];
		newPinnedWidth += newWidths[i];
	}

	const oldStickyEdge = timeRailWidth + oldPinnedWidth;
	const newStickyEdge = timeRailWidth + newPinnedWidth;
	const overSticky = pointerOffsetX < oldStickyEdge;
	const oldAnchorOffset = overSticky ? oldStickyEdge : pointerOffsetX;
	const newAnchorOffset = overSticky ? newStickyEdge : pointerOffsetX;
	const oldGridX = scrollLeft + oldAnchorOffset;

	if (oldGridX <= timeRailWidth) {
		return Math.max(0, scrollLeft);
	}

	let oldCursor = timeRailWidth;
	let newCursor = timeRailWidth;
	for (let i = 0; i < oldWidths.length; i++) {
		const ow = oldWidths[i];
		const nw = newWidths[i];
		if (oldGridX <= oldCursor + ow) {
			const t = ow > 0 ? (oldGridX - oldCursor) / ow : 0;
			const newGridX = newCursor + t * nw;
			return Math.max(0, newGridX - newAnchorOffset);
		}
		oldCursor += ow;
		newCursor += nw;
	}

	const newGridX = newCursor + (oldGridX - oldCursor);
	return Math.max(0, newGridX - newAnchorOffset);
}

export type HorizontalScrollAnchor =
	| { kind: 'start' }
	| { kind: 'column'; streamId: string; offsetRatio: number }
	| { kind: 'tail'; offsetPx: number };

/**
 * Captures the column and fractional offset currently aligned with the left edge of the
 * scrollable (unpinned) timeline area so horizontal position survives viewport width changes
 * across rail-width, column-cap, and sticky-pinning breakpoints.
 */
export function captureHorizontalScrollAnchor(
	scrollLeft: number,
	orderedIds: string[],
	widths: number[],
	stickyPinnedCount: number,
	railWidth: number
): HorizontalScrollAnchor {
	if (
		!Number.isFinite(scrollLeft) ||
		scrollLeft <= 0.5 ||
		orderedIds.length === 0 ||
		widths.length !== orderedIds.length
	) {
		return { kind: 'start' };
	}

	const clampedSticky = Math.max(0, Math.min(stickyPinnedCount, widths.length));
	let stickyWidth = 0;
	for (let i = 0; i < clampedSticky; i++) {
		stickyWidth += widths[i];
	}
	const stickyEdge = railWidth + stickyWidth;
	const gridX = scrollLeft + stickyEdge;

	let cursor = railWidth;
	for (let i = 0; i < widths.length; i++) {
		const w = widths[i];
		if (gridX < cursor + w) {
			const offsetRatio = w > 0 ? Math.max(0, Math.min(1, (gridX - cursor) / w)) : 0;
			return { kind: 'column', streamId: orderedIds[i], offsetRatio };
		}
		cursor += w;
	}

	return { kind: 'tail', offsetPx: Math.max(0, gridX - cursor) };
}

/**
 * Resolves a captured horizontal anchor back into a `scrollLeft` pixel offset for updated
 * column widths, sticky pinned count, and time rail width.
 */
export function resolveHorizontalScrollAnchor(
	anchor: HorizontalScrollAnchor,
	orderedIds: string[],
	widths: number[],
	stickyPinnedCount: number,
	railWidth: number
): number | null {
	if (anchor.kind === 'start') return 0;
	if (orderedIds.length === 0 || widths.length !== orderedIds.length) return null;

	const clampedSticky = Math.max(0, Math.min(stickyPinnedCount, widths.length));
	let stickyWidth = 0;
	for (let i = 0; i < clampedSticky; i++) {
		stickyWidth += widths[i];
	}
	const stickyEdge = railWidth + stickyWidth;

	if (anchor.kind === 'tail') {
		let totalWidth = railWidth;
		for (const w of widths) totalWidth += w;
		return Math.max(0, totalWidth + anchor.offsetPx - stickyEdge);
	}

	const idx = orderedIds.indexOf(anchor.streamId);
	if (idx === -1) return null;

	let colLeft = railWidth;
	for (let i = 0; i < idx; i++) colLeft += widths[i];
	const gridX = colLeft + Math.max(0, Math.min(1, anchor.offsetRatio)) * widths[idx];
	return Math.max(0, gridX - stickyEdge);
}

/**
 * Resolves ordered visible columns using immutable stream IDs from preferences.
 * Renaming a stream's label never breaks column order or pinned state.
 */
export function resolveOrderedStreams(
	streams: StreamDefinition[],
	columnOrder: string[],
	pinnedColumns: string[],
	hiddenColumns: string[]
): Array<{ stream: StreamDefinition; pinned: boolean }> {
	const hiddenSet = new Set(hiddenColumns);
	const pinnedSet = new Set(pinnedColumns);
	const orderIndex = new Map<string, number>();
	columnOrder.forEach((id, idx) => orderIndex.set(id, idx));

	const visible = streams.filter((s) => !hiddenSet.has(s.id));
	visible.sort((a, b) => {
		const aPinned = pinnedSet.has(a.id) ? 0 : 1;
		const bPinned = pinnedSet.has(b.id) ? 0 : 1;
		if (aPinned !== bPinned) return aPinned - bPinned;

		const aIdx = orderIndex.has(a.id) ? orderIndex.get(a.id)! : Number.MAX_SAFE_INTEGER;
		const bIdx = orderIndex.has(b.id) ? orderIndex.get(b.id)! : Number.MAX_SAFE_INTEGER;
		if (aIdx !== bIdx) return aIdx - bIdx;
		return a.label.localeCompare(b.label);
	});

	return visible.map((stream) => ({
		stream,
		pinned: pinnedSet.has(stream.id)
	}));
}

function formatBucketNumber(value: number): string {
	const rounded = Number.isInteger(value) ? value : Number(value.toFixed(1));
	return rounded.toLocaleString('en-GB', { maximumFractionDigits: 1 });
}

function localDayKey(ms: number): string {
	const d = new Date(ms);
	return `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;
}

export type StreamCard = Omit<PositionedCard, 'leftPct' | 'widthPct' | 'density' | 'title' | 'subtitle'>;

/** Normalize each source and group routes once, before applying any column layout. */
export function projectStreamCards(
	records: TimelineRecord[],
	stream: StreamDefinition,
	windowStartMs: number,
	zoom: number,
	colWidth: number,
	expandedAllDayGroups?: ReadonlySet<string>,
	nowMs = Date.now()
): StreamCard[] {
	const renderer = resolveRenderer(stream);
	const innerWidth = Math.max(32, colWidth - 8);
	const zoomPreviewScale = Math.min(1, zoom / 0.45);
	const canShowMap = colWidth >= 140;
	const targetMapHeight = Math.max(48, Math.round(locationPreviewHeight(innerWidth) * zoomPreviewScale));

	let rawItems: StreamCard[] = [];

	for (const record of records) {
		if (!record.event_time) continue;
		const startMs = Date.parse(record.event_time);
		if (Number.isNaN(startMs)) continue;
		const fields = recordFields(record);
		const rawEndStr = record.end_time || (typeof fields?.end_time === 'string' ? fields.end_time : '');
		const rawEndMs = rawEndStr ? Date.parse(rawEndStr) : NaN;
		const isRunningInterval =
			Number.isNaN(rawEndMs) &&
			(record.payload.status === 'running' ||
				(record.stream_id === 'time_entries' && fields !== undefined && !fields.end_time));
		const isAllDay = record.payload.allDay === true;
		const effectiveEndMs = !Number.isNaN(rawEndMs) && rawEndMs > startMs
			? rawEndMs
			: isRunningInterval && nowMs > startMs
				? nowMs
				: startMs;
		const endMs = effectiveEndMs;
		const isInterval = !isAllDay && (endMs > startMs || isRunningInterval);
		const top = HEADER_HEIGHT + ((startMs - windowStartMs) / MINUTE_MS) * zoom;
		const rawH = isInterval ? Math.max(0, ((endMs - startMs) / MINUTE_MS) * zoom) : 0;


		const presentation = recordPresentation(record, stream, nowMs);
		const sourceColor = extractRecordColor(record);
		const mediaList = previewableMedia(record);
		const firstMedia = mediaList[0];
		const mediaKind = firstMedia ? mediaKindFor(firstMedia) : null;

		let mapPoints: MapPoint[] | undefined;
		const coords =
			!mediaKind &&
			canShowMap &&
			(stream.id === 'geo' || renderer === 'location' || presentation.kind === 'location')
				? extractCoordinates(record, stream)
				: null;
		if (coords) {
			mapPoints = [
				{
					lat: coords.lat,
					lon: coords.lon,
					accuracy: coords.accuracy ?? presentation.preview?.accuracy,
					label: coords.label || presentation.primary || `${coords.lat.toFixed(4)}, ${coords.lon.toFixed(4)}`,
					kind: record.payload.locationType === 'station' ? 'station' : undefined,
					timeMs: startMs
				}
			];
		}

		let height: number;
		if (mediaKind) {
			const desired = mediaPreviewHeight(mediaKind, innerWidth);
			const defaultHeight = Math.max(mediaKind === 'audio' ? 36 : 48, Math.round(desired * zoomPreviewScale));
			height = Math.max(24, Math.min(Math.max(rawH, defaultHeight), MAX_CARD_HEIGHT_PX));
		} else if (mapPoints) {
			height = Math.max(24, Math.min(Math.max(rawH, targetMapHeight), MAX_MAP_HEIGHT_PX));
		} else if (isInterval) {
			height = Math.max(MIN_INTERVAL_HEIGHT_PX, Math.min(rawH, MAX_CARD_HEIGHT_PX));
		} else {
			const defaultHeight =
				!isAllDay && (presentation.secondary || presentation.preview?.artwork || presentation.preview?.profiles?.length)
					? 42
					: 30;
			height = Math.max(24, Math.min(defaultHeight, MAX_CARD_HEIGHT_PX));
		}

		rawItems.push({
			id: record.id,
			record,
			presentation,
			...(sourceColor ? { sourceColor } : {}),
			mediaKind,
			mapPoints,
			startMs,
			endMs,
			top,
			height,
			isAllDay,
			isInterval
		});
	}

	const byPosition = (a: StreamCard, b: StreamCard) =>
		a.top - b.top || Number(b.isAllDay) - Number(a.isAllDay) ||
		(a.isAllDay ? a.id.localeCompare(b.id) : b.height - a.height);
	rawItems.sort(byPosition);
	if (expandedAllDayGroups) {
		const { timed, groups } = splitAllDayEntries(rawItems);
		rawItems = [...timed, ...groups.map(group => {
			const first = group.entries[0];
			const key = `${stream.id}:${group.key}`;
			const expanded = expandedAllDayGroups.has(key);
			return {
				...first, id: key, mediaKind: null, mapPoints: undefined,
				startMs: group.startMs, endMs: group.startMs,
				top: HEADER_HEIGHT + ((group.startMs - windowStartMs) / MINUTE_MS) * zoom,
				height: expanded ? 30 + Math.min(306, group.entries.length * 34 + 8) : 30,
				presentation: { kind: 'text' as const, primary: `All day · ${group.entries.length}` },
				allDayGroup: { key, expanded, cards: group.entries.map(item => ({
					...item, title: item.presentation.primary, subtitle: item.presentation.secondary,
					leftPct: 0, widthPct: 100, density: 'compact' as const,
					mediaKind: null, mapPoints: undefined
				})) }
			};
		})].sort(byPosition);
	}

	// Date-only entries are compact rows, not elapsed time. Stack them within their
	// date so even a busy task list stays readable instead of sharing narrow lanes.
	const allDayBottoms = new Map<string, number>();
	for (const item of rawItems) {
		if (!item.isAllDay) continue;
		const day = localDayKey(item.startMs);
		item.top = Math.max(item.top, allDayBottoms.get(day) ?? -Infinity);
		allDayBottoms.set(day, item.top + item.height + 4);
	}
	if (allDayBottoms.size > 0) rawItems.sort(byPosition);

	// Group consecutive same-day nearby location samples into a single route map (matching Open Source Life).
	// Partitioning map items from non-map items prevents interleaved records
	// from fracturing a continuous walk/route into dozens of tiny separate maps.
	let items: StreamCard[] = rawItems;
	if (canShowMap && rawItems.some((i) => i.mapPoints?.length)) {
		const nonMapItems: StreamCard[] = [];
		const groupedMaps: StreamCard[] = [];
		let pending: StreamCard[] = [];
		let lastSampleY = -Infinity;
		let lastDay = '';
		let lastPlanned = false;
		let lastStation = false;

		const flushMapGroup = () => {
			if (pending.length === 0) return;
			if (pending.length === 1) {
				groupedMaps.push(pending[0]);
			} else {
				const first = pending[0];
				const last = pending[pending.length - 1];
				const allPoints = pending.flatMap((p) => p.mapPoints || []).sort((a, b) => a.timeMs - b.timeMs);
				const spanHeight = Math.max(
					targetMapHeight,
					Math.min(MAX_MAP_HEIGHT_PX, last.top + last.height - first.top)
				);
				const label = `${allPoints.length} saved locations`;
				groupedMaps.push({
					id: `${first.id}:route:${last.id}`,
					record: last.record,
					presentation: {
						...first.presentation,
						kind: 'location',
						primary: label
					},
					sourceLabel: first.sourceLabel,
					sourceColor: first.sourceColor,
					mediaKind: null,
					mapPoints: allPoints,
					startMs: first.startMs,
					endMs: Math.max(first.endMs, last.endMs),
					top: first.top,
					height: spanHeight,
					isAllDay: false,
					isInterval: last.endMs > first.startMs
				});
			}
			pending = [];
		};

		for (const item of rawItems) {
			if (!item.mapPoints?.length || item.isAllDay) {
				nonMapItems.push(item);
				continue;
			}
			const day = localDayKey(item.startMs);
			const isPlanned = item.presentation.primary.startsWith('Planned · ');
			const isStation = item.mapPoints.every(point => point.kind === 'station');
			if (
				pending.length > 0 &&
				((!isStation && item.top - lastSampleY > targetMapHeight) || day !== lastDay ||
					isPlanned !== lastPlanned || isStation !== lastStation)
			) {
				flushMapGroup();
			}
			pending.push(item);
			lastSampleY = Math.max(item.top, item.top + (item.isInterval ? item.height : 0));
			lastDay = day;
			lastPlanned = isPlanned;
			lastStation = isStation;
		}
		flushMapGroup();
		items =
			nonMapItems.length === 0
				? groupedMaps
				: [...nonMapItems, ...groupedMaps].sort((a, b) => a.top - b.top || b.height - a.height);
	}

	return items;
}

/** Use the same four lanes for real cards and their loading placeholders.
 * Sorted items in each connected group share the width of the busiest row.
 * Intervals pack by their real time span so sequential short sessions never split into fake lanes.
 */
function packLanes<T extends { top: number; height: number }>(
	items: T[],
	place: (item: T, leftPct: number, widthPct: number) => void,
	packHeight: (item: T) => number = (item) => item.height
) {
	const ends: number[] = [];
	const lanes: number[] = [];
	let bottom = -Infinity;
	let first = 0;
	const eps = 0.01;
	for (let i = 0; i < items.length; i++) {
		const item = items[i];
		const earliest = ends.indexOf(Math.min(...ends));
		const lane = ends.length < 4 && (earliest < 0 || ends[earliest] > item.top + eps)
			? ends.length : earliest;
		const itemEnd = item.top + packHeight(item);
		ends[lane] = itemEnd;
		lanes.push(lane);
		bottom = Math.max(bottom, itemEnd);
		if (i + 1 < items.length && items[i + 1].top < bottom - eps) continue;

		const width = 100 / ends.length;
		for (const index of lanes) place(items[first++], index * width, width);
		lanes.length = ends.length = 0;
		bottom = -Infinity;
	}
}

export function layoutStreamCards(
	records: TimelineRecord[],
	stream: StreamDefinition,
	windowStartMs: number,
	zoom: number,
	colWidth: number,
	streamsById?: Map<string, StreamDefinition>,
	expandedAllDayGroups?: ReadonlySet<string>,
	nowMs = Date.now()
): PositionedCard[] {
	const items = projectStreamCards(records, stream, windowStartMs, zoom, colWidth, expandedAllDayGroups, nowMs);
	const placed: PositionedCard[] = [];
	const itemPackHeight = (item: StreamCard) =>
		item.isInterval && !item.mediaKind && !item.mapPoints
			? Math.min(Math.max(0, ((item.endMs - item.startMs) / MINUTE_MS) * zoom), MAX_CARD_HEIGHT_PX)
			: item.height;
	packLanes(items, (item, leftPct, widthPct) => {
		const width = (colWidth * widthPct) / 100;
		placed.push({
			...item, leftPct, widthPct,
			density: cardDensity(width, item.height),
			title: item.presentation.primary,
			subtitle: item.presentation.secondary,
			mapPoints: width >= 80 ? item.mapPoints : undefined
		});
	}, itemPackHeight);
	return placed;
}

export function layoutMetricPoints(
	records: TimelineRecord[],
	stream: StreamDefinition,
	windowStartMs: number,
	zoom: number
): { points: MetricPoint[]; min: number; max: number; unit: string } {
	const raw: Array<{ record: TimelineRecord; records: TimelineRecord[]; timeMs: number; y: number; value: number | null; unit: string; sampleCount: number }> = [];
	let unit = stream.unit ? displayUnit(stream.unit) : '';
	const aggregate = metricAggregateFor(stream);

	for (const record of records) {
		if (!record.event_time) continue;
		const timeMs = Date.parse(record.event_time);
		if (Number.isNaN(timeMs)) continue;
		const val = extractRecordNumericValue(record, stream);
		if (val === undefined) continue;
		const recUnit = extractRecordUnit(record, stream);
		if (!unit && recUnit) unit = recUnit;
		raw.push({
			record,
			records: [record],
			timeMs,
			y: HEADER_HEIGHT + ((timeMs - windowStartMs) / MINUTE_MS) * zoom,
			value: val,
			unit: recUnit,
			sampleCount: val === null ? 0 : 1
		});
	}

	raw.sort((a, b) => a.timeMs - b.timeMs);
	const spanMinutes = zoom >= 0.8 ? 0 : zoom >= 0.08 ? 60 : zoom >= 0.015 ? 360 : 1440;
	let displayed = raw;
	if (spanMinutes > 0) {
		const groups = new Map<number, typeof raw>();
		for (const point of raw) {
			if (point.value === null) continue;
			const date = new Date(point.timeMs);
			date.setHours(0, 0, 0, 0);
			const start = date.getTime() + Math.floor((point.timeMs - date.getTime()) / (spanMinutes * MINUTE_MS)) * spanMinutes * MINUTE_MS;
			const values = groups.get(start) ?? [];
			values.push(point);
			groups.set(start, values);
		}
		const summarized = [...groups].map(([start, values]) => {
			if (values.length === 1) return values[0];
			const asPoints = values.map((point) => ({ ...point, xPct: 0 }));
			return {
				record: values[0].record,
				records: values.flatMap((point) => point.records),
				timeMs: start,
				y: HEADER_HEIGHT + ((start - windowStartMs) / MINUTE_MS) * zoom,
				value: aggregateMetricValues(asPoints, aggregate),
				unit: values[0].unit,
				sampleCount: values.reduce((total, point) => total + point.sampleCount, 0)
			};
		});
		displayed = [...raw.filter((point) => point.value === null), ...summarized].sort((a, b) => a.timeMs - b.timeMs);
	}

	let min = Infinity;
	let max = -Infinity;
	for (const point of displayed) {
		if (point.value === null) continue;
		min = Math.min(min, point.value);
		max = Math.max(max, point.value);
	}
	if (!Number.isFinite(min) || !Number.isFinite(max)) {
		min = 0;
		max = 100;
	} else if (min === max) {
		min = min - 1;
		max = max + 1;
	}

	const span = max - min;
	const points: MetricPoint[] = displayed.map((p) => ({
		...p,
		xPct: p.value === null ? 50 : 12 + ((p.value - min) / span) * 76
	}));

	return { points, min, max, unit };
}

function overviewBucketLabels(bucket: OverviewBucket): { label: string; sublabel: string } {
	const countLabel = `${bucket.count} ${bucket.count === '1' ? 'record' : 'records'}`;
	if (bucket.calculation.id === 'count') return { label: countLabel, sublabel: '' };

	const hasValue = bucket.value !== null && bucket.value !== undefined;
	const unitLabel = bucket.unit ? displayUnit(bucket.unit) : '';
	return {
		label: hasValue
			? `${formatBucketNumber(bucket.value!)}${unitLabel ? ` ${unitLabel}` : ''}`
			: countLabel,
		sublabel: hasValue ? `${bucket.calculation.id} · ${countLabel}` : bucket.calculation.id
	};
}

export function layoutOverviewBuckets(
	buckets: OverviewBucket[],
	windowStartMs: number,
	zoom: number
): PositionedBucket[] {
	const slots: Array<{ bucket: OverviewBucket; top: number; height: number; packHeight: number }> = [];
	const out: PositionedBucket[] = [];

	for (const bucket of buckets) {
		const startMs = Date.parse(bucket.start);
		const endMs = Date.parse(bucket.end);
		if (Number.isNaN(startMs) || Number.isNaN(endMs)) continue;
		const top = HEADER_HEIGHT + ((startMs - windowStartMs) / MINUTE_MS) * zoom;

		// Real card-position placeholders match exact card geometry & horizontal lane packing.
		if (bucket.calculation.id === 'slot') {
			const isInterval = endMs > startMs;
			const rawH = isInterval ? Math.min(((endMs - startMs) / MINUTE_MS) * zoom, MAX_CARD_HEIGHT_PX) : 0;
			const height = isInterval ? Math.max(MIN_INTERVAL_HEIGHT_PX, rawH) : 30;
			const packHeight = isInterval ? rawH : height;
			slots.push({ bucket, top, height, packHeight });
			continue;
		}

		const height = Math.max(26, ((endMs - startMs) / MINUTE_MS) * zoom - 2);
		const { label, sublabel } = overviewBucketLabels(bucket);
		out.push({
			key: `${bucket.stream_id}:${bucket.start}:${bucket.end}`,
			bucket,
			top,
			height,
			label,
			sublabel
		});
	}

	slots.sort((a, b) => a.top - b.top || b.packHeight - a.packHeight || b.height - a.height);
	packLanes(
		slots,
		({ bucket, top, height }, leftPct, widthPct) => {
			out.push({
				key: `slot:${bucket.stream_id}:${bucket.start}:${bucket.end}`,
				bucket, top, height, leftPct, widthPct,
				isPlaceholder: true, label: '', sublabel: ''
			});
		},
		(slot) => slot.packHeight
	);
	return out;
}
