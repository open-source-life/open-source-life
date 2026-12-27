import type { TimelinePreferences } from '../api/types';
import { normalizePreferences, preferencesEqual } from '../timeline/preferences';
import { readCachedThemeMode } from './theme';

const LOCAL_VIEW_PREFS_KEY = 'osl:view:prefs:v1';

export function readLocalPreferences(): Partial<TimelinePreferences> | null {
	if (typeof localStorage === 'undefined') return null;
	try {
		const raw = localStorage.getItem(LOCAL_VIEW_PREFS_KEY);
		if (!raw) return null;
		const parsed = JSON.parse(raw);
		return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
			? (parsed as Partial<TimelinePreferences>)
			: null;
	} catch {
		return null;
	}
}

export function syncLocalPreferences(preferences: TimelinePreferences, savedPreferences: TimelinePreferences) {
	if (typeof localStorage === 'undefined') return;
	try {
		if (preferencesEqual(preferences, savedPreferences)) {
			localStorage.removeItem(LOCAL_VIEW_PREFS_KEY);
		} else {
			localStorage.setItem(LOCAL_VIEW_PREFS_KEY, JSON.stringify(preferences));
		}
	} catch {
		// ignore quota errors
	}
}

export function prehydrateLocalLayout(preferences: TimelinePreferences) {
	const saved = readLocalPreferences();
	const cachedTheme = readCachedThemeMode();
	if (!saved && !cachedTheme) return preferences;
	return normalizePreferences(
		{
			view: saved?.view,
			columnWidthScale: saved?.columnWidthScale,
			columnWidths: saved?.columnWidths,
			sidebarWidth: saved?.sidebarWidth,
			theme: saved?.theme ?? cachedTheme ?? undefined
		},
		preferences
	);
}

