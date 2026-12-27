import { describe, expect, it } from 'vitest';
import {
	defaultPreferences,
	extractSavedPreferences,
	normalizePreferences,
	preferencesEqual
} from './preferences';
import {
	DEFAULT_COLUMN_WIDTH_SCALE,
	DEFAULT_SIDEBAR_WIDTH_PX,
	MAX_COLUMN_WIDTH_SCALE,
	MIN_SIDEBAR_WIDTH_PX
} from './layout';

describe('timeline preferences helpers', () => {
	it('defaults to Main page and accepts all workspace views', () => {
		expect(defaultPreferences().view).toBe('main');
		for (const view of ['main', 'timeline', 'columns'] as const) {
			expect(normalizePreferences({ view }).view).toBe(view);
		}
		expect(normalizePreferences({ view: 'invalid' }).view).toBe('main');
		expect(normalizePreferences({ view: 'invalid' }, { ...defaultPreferences(), view: 'columns' }).view).toBe('columns');
	});

	it('remembers the view and column layout cleanly', () => {
		const prefs = normalizePreferences({ view: 'columns', columnOrder: ['notes'], pinnedColumns: ['notes'], hiddenColumns: [], columnWidths: { notes: 220 } });
		expect(prefs.view).toBe('columns');
		expect(prefs.columnOrder).toEqual(['notes']);
		expect(prefs.pinnedColumns).toEqual(['notes']);
		expect(prefs.hiddenColumns).toEqual([]);
		expect(prefs.columnWidths).toEqual({ notes: 220 });
		expect(normalizePreferences({}, prefs).view).toBe('columns');
		expect(preferencesEqual(prefs, { ...prefs, view: 'timeline' })).toBe(false);
	});
	it('normalizes clamping, defaults, and column widths consistently', () => {
		const normalized = normalizePreferences({
			sidebarWidth: 10,
			columnWidthScale: 99,
			columnWidths: { notes: 310, broken: -5 },
			theme: 'dark'
		});
		expect(normalized).toEqual({
			columnOrder: [],
			pinnedColumns: [],
			hiddenColumns: [],
			columnWidthScale: MAX_COLUMN_WIDTH_SCALE,
			columnWidths: { notes: 310 },
			sidebarWidth: MIN_SIDEBAR_WIDTH_PX,
			view: 'main',
			theme: 'dark'
		});
	});

	it('extracts nested revision and normalized value from bootstrap preferences', () => {
		const { revision, value } = extractSavedPreferences({
			timeline: {
				revision: 'rev-42',
				value: {
					columnOrder: ['notes', 'hypotheses'],
					sidebarWidth: 540
				}
			}
		});
		expect(revision).toBe('rev-42');
		expect(value.columnOrder).toEqual(['notes', 'hypotheses']);
		expect(value.sidebarWidth).toBe(540);
		expect(value.columnWidthScale).toBe(DEFAULT_COLUMN_WIDTH_SCALE);
	});

	it('compares preferences cleanly regardless of columnWidths key order', () => {
		const a = normalizePreferences({
			columnWidths: { notes: 240, hypotheses: 300 },
			sidebarWidth: DEFAULT_SIDEBAR_WIDTH_PX
		});
		const b = normalizePreferences({
			columnWidths: { hypotheses: 300, notes: 240 },
			sidebarWidth: DEFAULT_SIDEBAR_WIDTH_PX
		});
		expect(preferencesEqual(a, b)).toBe(true);
		expect(preferencesEqual(a, defaultPreferences())).toBe(false);
	});
});
