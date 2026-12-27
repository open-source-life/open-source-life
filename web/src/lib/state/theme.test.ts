// @vitest-environment happy-dom
import { Storage } from 'happy-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
	applyDocumentTheme,
	readCachedThemeMode,
	THEME_CACHE_KEY,
	THEME_CHROME
} from './theme';

function mockMatchMedia(matches: boolean) {
	Object.defineProperty(window, 'matchMedia', {
		writable: true,
		configurable: true,
		value: vi.fn().mockImplementation((query: string) => ({
			matches,
			media: query,
			onchange: null,
			addEventListener: vi.fn(),
			removeEventListener: vi.fn(),
			addListener: vi.fn(),
			removeListener: vi.fn(),
			dispatchEvent: vi.fn()
		}))
	});
}

describe('document and native theme synchronization', () => {
	beforeEach(() => {
		// Node may provide an unavailable or shared localStorage without a storage file.
		vi.stubGlobal('localStorage', new Storage());
		document.head.innerHTML = `
			<meta name="color-scheme" content="light dark" />
			<meta name="theme-color" content="#f6f8fa" media="(prefers-color-scheme: light)" />
			<meta name="theme-color" content="#010409" media="(prefers-color-scheme: dark)" />
		`;
		document.documentElement.removeAttribute('data-theme');
		document.documentElement.style.cssText = '';
		document.body.style.cssText = '';
		delete (window as unknown as { webkit?: unknown }).webkit;
	});

	afterEach(() => {
		vi.unstubAllGlobals();
		delete (window as unknown as { webkit?: unknown }).webkit;
	});

	it('aligns html, body, meta tags, cache, and macOS webkit bridge for explicit dark mode even on light OS', () => {
		mockMatchMedia(false);
		const postMessage = vi.fn();
		Object.defineProperty(window, 'webkit', {
			configurable: true,
			writable: true,
			value: { messageHandlers: { oslTheme: { postMessage } } }
		});

		const resolved = applyDocumentTheme('dark');
		expect(resolved).toBe('dark');
		expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
		expect(document.documentElement.style.colorScheme).toBe('dark');
		expect(document.body.style.colorScheme).toBe('dark');
		expect(document.documentElement.style.backgroundColor).toBe(THEME_CHROME.dark.canvas);
		expect(document.body.style.backgroundColor).toBe(THEME_CHROME.dark.canvas);
		expect(document.body.style.color).toBe(THEME_CHROME.dark.text);

		const cs = document.head.querySelector('meta[name="color-scheme"]');
		expect(cs?.getAttribute('content')).toBe('dark');

		const themeMetas = document.head.querySelectorAll('meta[name="theme-color"]');
		expect(themeMetas).toHaveLength(1);
		expect(themeMetas[0].hasAttribute('media')).toBe(false);
		expect(themeMetas[0].getAttribute('content')).toBe(THEME_CHROME.dark.header);

		expect(localStorage.getItem(THEME_CACHE_KEY)).toBe('dark');
		expect(postMessage).toHaveBeenCalledWith({
			mode: 'dark',
			resolved: 'dark',
			canvas: THEME_CHROME.dark.canvas,
			header: THEME_CHROME.dark.header
		});
	});

	it('resolves system mode against prefers-color-scheme and switches cleanly between light and dark', () => {
		mockMatchMedia(true);
		expect(applyDocumentTheme('system')).toBe('dark');
		expect(document.documentElement.hasAttribute('data-theme')).toBe(false);
		expect(document.body.style.backgroundColor).toBe(THEME_CHROME.dark.canvas);
		expect(document.head.querySelector('meta[name="color-scheme"]')?.getAttribute('content')).toBe(
			'light dark'
		);
		expect(document.head.querySelector('meta[name="theme-color"]')?.getAttribute('content')).toBe(
			THEME_CHROME.dark.header
		);

		mockMatchMedia(false);
		expect(applyDocumentTheme('system')).toBe('light');
		expect(document.body.style.backgroundColor).toBe(THEME_CHROME.light.canvas);
		expect(document.head.querySelector('meta[name="theme-color"]')?.getAttribute('content')).toBe(
			THEME_CHROME.light.header
		);
	});

	it('reads cached theme mode from dedicated key or preference fallbacks', () => {
		expect(readCachedThemeMode()).toBeNull();
		localStorage.setItem('osl:view:prefs:v1', JSON.stringify({ theme: 'light' }));
		expect(readCachedThemeMode()).toBe('light');
		localStorage.setItem(THEME_CACHE_KEY, 'dark');
		expect(readCachedThemeMode()).toBe('dark');
	});
});
