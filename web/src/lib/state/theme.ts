export type ThemeMode = 'system' | 'light' | 'dark';
export type ResolvedTheme = 'light' | 'dark';

export const THEME_CACHE_KEY = 'osl:theme:v1';

export const THEME_CHROME = {
	light: {
		canvas: '#faf8ff',
		header: '#faf8ff',
		subtle: '#eeedf4',
		text: '#1a1b21'
	},
	dark: {
		canvas: '#0d0e13',
		header: '#0d0e13',
		subtle: '#1a1b21',
		text: '#e2e2e9'
	}
} as const;

interface WebKitThemeBridge {
	webkit?: {
		messageHandlers?: {
			oslTheme?: {
				postMessage: (payload: {
					mode: ThemeMode;
					resolved: ResolvedTheme;
					canvas: string;
					header: string;
				}) => void;
			};
		};
	};
}

export function normalizeThemeMode(value: unknown): ThemeMode {
	return value === 'light' || value === 'dark' || value === 'system' ? value : 'system';
}

export function readCachedThemeMode(): ThemeMode | null {
	if (typeof localStorage === 'undefined') return null;
	try {
		const cached = localStorage.getItem(THEME_CACHE_KEY);
		if (cached === 'system' || cached === 'light' || cached === 'dark') {
			return cached;
		}
		const raw = localStorage.getItem('osl:view:prefs:v1');
		if (raw) {
			const parsed = JSON.parse(raw) as { theme?: unknown } | null;
			if (parsed && (parsed.theme === 'system' || parsed.theme === 'light' || parsed.theme === 'dark')) {
				return parsed.theme;
			}
		}
	} catch {
		// ignore storage errors
	}
	return null;
}

export function resolveTheme(mode: ThemeMode): ResolvedTheme {
	if (mode === 'light' || mode === 'dark') return mode;
	if (typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
		return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
	}
	return 'light';
}

function syncMetaTag(name: string, content: string) {
	if (typeof document === 'undefined' || !document.head) return;
	const existing = Array.from(document.head.querySelectorAll(`meta[name="${name}"]`));
	const primary = existing[0] ?? document.createElement('meta');
	primary.setAttribute('name', name);
	primary.removeAttribute('media');
	primary.setAttribute('content', content);
	if (!primary.parentNode) {
		document.head.appendChild(primary);
	}
	for (let i = 1; i < existing.length; i++) {
		existing[i].remove();
	}
}

export function applyDocumentTheme(rawMode: ThemeMode): ResolvedTheme {
	const mode = normalizeThemeMode(rawMode);
	const resolved = resolveTheme(mode);
	const palette = THEME_CHROME[resolved];

	if (typeof document !== 'undefined') {
		const root = document.documentElement;
		if (mode === 'system') {
			root.removeAttribute('data-theme');
		} else {
			root.setAttribute('data-theme', mode);
		}
		root.style.colorScheme = resolved;
		root.style.backgroundColor = palette.canvas;
		root.style.color = palette.text;

		if (document.body) {
			document.body.style.colorScheme = resolved;
			document.body.style.backgroundColor = palette.canvas;
			document.body.style.color = palette.text;
		}

		syncMetaTag('color-scheme', mode === 'system' ? 'light dark' : mode);
		syncMetaTag('theme-color', palette.header);
	}

	if (typeof localStorage !== 'undefined') {
		try {
			localStorage.setItem(THEME_CACHE_KEY, mode);
		} catch {
			// ignore storage quota errors
		}
	}

	if (typeof window !== 'undefined') {
		try {
			(window as unknown as WebKitThemeBridge).webkit?.messageHandlers?.oslTheme?.postMessage({
				mode,
				resolved,
				canvas: palette.canvas,
				header: palette.header
			});
		} catch {
			// ignore if native bridge is unavailable
		}
	}

	return resolved;
}
