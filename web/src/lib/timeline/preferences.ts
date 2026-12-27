import type { TimelinePreferences } from '../api/types';
import {
	clampColumnWidthScale,
	clampSidebarWidth,
	DEFAULT_COLUMN_WIDTH_SCALE,
	DEFAULT_SIDEBAR_WIDTH_PX,
	sanitizeColumnWidths
} from './layout';

export function defaultPreferences(): TimelinePreferences {
	return {
		columnOrder: [],
		pinnedColumns: [],
		hiddenColumns: [],
		columnWidthScale: DEFAULT_COLUMN_WIDTH_SCALE,
		columnWidths: {},
		sidebarWidth: DEFAULT_SIDEBAR_WIDTH_PX,
		view: 'main',
		theme: 'system'
	};
}

function stringList(value: unknown, fallback: string[]): string[] {
	if (!Array.isArray(value)) return [...fallback];
	return value.filter((item): item is string => typeof item === 'string' && item.length > 0);
}

export function normalizePreferences(
	raw?: Partial<TimelinePreferences> | Record<string, unknown>,
	base: TimelinePreferences = defaultPreferences()
): TimelinePreferences {
	const src = (raw ?? {}) as Record<string, unknown>;
	const rawScale =
		typeof src.columnWidthScale === 'number'
			? src.columnWidthScale
			: (base.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE);
	const rawSidebar =
		typeof src.sidebarWidth === 'number'
			? src.sidebarWidth
			: (base.sidebarWidth ?? DEFAULT_SIDEBAR_WIDTH_PX);
	const rawWidths =
		src.columnWidths !== undefined ? src.columnWidths : (base.columnWidths ?? {});
	const rawTheme = src.theme;

	return {
		columnOrder: stringList(src.columnOrder, base.columnOrder),
		pinnedColumns: stringList(src.pinnedColumns, base.pinnedColumns),
		hiddenColumns: stringList(src.hiddenColumns, base.hiddenColumns),
		columnWidthScale: Number(clampColumnWidthScale(rawScale).toFixed(4)),
		columnWidths: sanitizeColumnWidths(rawWidths),
		view:
			src.view === 'main' || src.view === 'columns' || src.view === 'timeline' || src.view === 'wiki'
				? src.view
				: (base.view ?? 'main'),
		sidebarWidth: clampSidebarWidth(rawSidebar),
		theme:
			rawTheme === 'system' || rawTheme === 'light' || rawTheme === 'dark'
				? rawTheme
				: (base.theme ?? 'system')
	};
}

export function extractSavedPreferences(bootPrefs?: Record<string, unknown>): {
	revision: string;
	value: TimelinePreferences;
} {
	const rawServer = (bootPrefs || {}) as Record<string, unknown>;
	const nested =
		rawServer.timeline &&
		typeof rawServer.timeline === 'object' &&
		!Array.isArray(rawServer.timeline)
			? (rawServer.timeline as Record<string, unknown>)
			: rawServer;
	const revision = typeof nested.revision === 'string' ? nested.revision : '';
	const rawValue =
		nested.value && typeof nested.value === 'object' && !Array.isArray(nested.value)
			? (nested.value as Record<string, unknown>)
			: nested;
	return { revision, value: normalizePreferences(rawValue) };
}

function arraysEqual(a: string[], b: string[]): boolean {
	return a.length === b.length && a.every((v, i) => v === b[i]);
}

function columnWidthsEqual(
	a?: Record<string, number>,
	b?: Record<string, number>
): boolean {
	const mapA = a ?? {};
	const mapB = b ?? {};
	const keysA = Object.keys(mapA);
	const keysB = Object.keys(mapB);
	if (keysA.length !== keysB.length) return false;
	return keysA.every((k) => k in mapB && Math.abs(mapA[k] - mapB[k]) < 1e-4);
}

export function preferencesEqual(a: TimelinePreferences, b: TimelinePreferences): boolean {
	return (
		arraysEqual(a.columnOrder, b.columnOrder) &&
		arraysEqual(a.pinnedColumns, b.pinnedColumns) &&
		arraysEqual(a.hiddenColumns, b.hiddenColumns) &&
		Math.abs(
			(a.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE) -
				(b.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE)
		) < 1e-4 &&
		(a.sidebarWidth ?? DEFAULT_SIDEBAR_WIDTH_PX) ===
			(b.sidebarWidth ?? DEFAULT_SIDEBAR_WIDTH_PX) &&
		(a.view ?? 'main') === (b.view ?? 'main') &&
		(a.theme ?? 'system') === (b.theme ?? 'system') &&
		columnWidthsEqual(a.columnWidths, b.columnWidths)
	);
}
