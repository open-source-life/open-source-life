import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';
import { THEME_CHROME } from './theme';

const here = dirname(fileURLToPath(import.meta.url));
const webDir = resolve(here, '../../..');
const repoRoot = resolve(webDir, '..');

function relativeLuminance(hex: string): number {
	const raw = hex.replace(/^#/, '');
	const [r, g, b] = [0, 2, 4].map((i) => {
		const v = parseInt(raw.slice(i, i + 2), 16) / 255;
		return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
	});
	return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function contrastRatio(a: string, b: string): number {
	const l1 = relativeLuminance(a);
	const l2 = relativeLuminance(b);
	const [hi, lo] = l1 >= l2 ? [l1, l2] : [l2, l1];
	return (hi + 0.05) / (lo + 0.05);
}

function extractThemeBlock(scss: string, name: '$theme-light' | '$theme-dark'): string {
	const start = scss.indexOf(`${name}: (`);
	expect(start, `missing ${name} in app.scss`).toBeGreaterThanOrEqual(0);
	let depth = 0;
	for (let i = scss.indexOf('(', start); i < scss.length; i++) {
		if (scss[i] === '(') depth++;
		else if (scss[i] === ')') {
			depth--;
			if (depth === 0) return scss.slice(start, i + 1);
		}
	}
	throw new Error(`unterminated ${name} block`);
}

function parseTopColors(block: string): Record<string, string> {
	const beforeTones = block.split('tones:')[0];
	const colors: Record<string, string> = {};
	for (const match of beforeTones.matchAll(/^\s*([a-z-]+):\s*(#[0-9a-fA-F]{6})\b/gm)) {
		colors[match[1]] = match[2].toLowerCase();
	}
	return colors;
}

function parseTones(block: string): Record<string, Record<string, string>> {
	const tonesPart = block.split('tones:')[1] ?? '';
	const tones: Record<string, Record<string, string>> = {};
	for (const match of tonesPart.matchAll(/([a-z]+):\s*\(([^()]+)\)/g)) {
		const map: Record<string, string> = {};
		for (const kv of match[2].matchAll(/([a-z-]+):\s*(#[0-9a-fA-F]{6})\b/g)) {
			map[kv[1]] = kv[2].toLowerCase();
		}
		tones[match[1]] = map;
	}
	return tones;
}

function walkSources(dir: string): string[] {
	const out: string[] = [];
	for (const entry of readdirSync(dir, { withFileTypes: true })) {
		const full = join(dir, entry.name);
		if (entry.isDirectory()) out.push(...walkSources(full));
		else if (entry.name.endsWith('.svelte') || entry.name.endsWith('.scss')) out.push(full);
	}
	return out;
}

describe('Material 3 Expressive color system', () => {
	const scss = readFileSync(join(webDir, 'src/app.scss'), 'utf8');
	const lightBlock = extractThemeBlock(scss, '$theme-light');
	const darkBlock = extractThemeBlock(scss, '$theme-dark');
	const light = parseTopColors(lightBlock);
	const dark = parseTopColors(darkBlock);
	const lightTones = parseTones(lightBlock);
	const darkTones = parseTones(darkBlock);

	it('satisfies WCAG AA (>= 4.5:1) contrast for every M3 role pair in light and dark themes', () => {
		const rolePairs: Array<[string, string]> = [
			['on-primary', 'primary'],
			['on-primary-container', 'primary-container'],
			['on-secondary', 'secondary'],
			['on-secondary-container', 'secondary-container'],
			['on-tertiary', 'tertiary'],
			['on-tertiary-container', 'tertiary-container'],
			['on-error', 'error'],
			['on-error-container', 'error-container'],
			['on-surface', 'surface'],
			['on-surface', 'surface-container-lowest'],
			['on-surface', 'surface-container-low'],
			['on-surface', 'surface-container'],
			['on-surface', 'surface-container-high'],
			['on-surface', 'surface-container-highest'],
			['on-surface-variant', 'surface'],
			['on-surface-variant', 'surface-container-high'],
			['inverse-on-surface', 'inverse-surface'],
			['on-teal', 'teal'],
			['on-teal-container', 'teal-container']
		];

		for (const [mode, palette, tones] of [
			['light', light, lightTones],
			['dark', dark, darkTones]
		] as const) {
			for (const [fg, bg] of rolePairs) {
				expect(palette[fg], `${mode} missing ${fg}`).toBeDefined();
				expect(palette[bg], `${mode} missing ${bg}`).toBeDefined();
				expect(
					contrastRatio(palette[fg], palette[bg]),
					`${mode}: ${fg} (${palette[fg]}) on ${bg} (${palette[bg]})`
				).toBeGreaterThanOrEqual(4.5);
			}

			for (const [toneName, t] of Object.entries(tones)) {
				expect(
					contrastRatio(t.on, t.fg),
					`${mode} tone ${toneName}: on (${t.on}) on fg (${t.fg})`
				).toBeGreaterThanOrEqual(4.5);
				expect(
					contrastRatio(t['on-container'], t.container),
					`${mode} tone ${toneName}: on-container (${t['on-container']}) on container (${t.container})`
				).toBeGreaterThanOrEqual(4.5);
			}
		}
	});

	it('maintains monotonic M3 surface container ladders without dark/light inversion', () => {
		const lightLadder = [
			'surface-container-lowest',
			'surface',
			'surface-container-low',
			'surface-container',
			'surface-container-high',
			'surface-container-highest'
		].map((k) => relativeLuminance(light[k]));

		for (let i = 1; i < lightLadder.length; i++) {
			expect(lightLadder[i - 1], `light step ${i} must decrease in luminance`).toBeGreaterThan(
				lightLadder[i]
			);
		}

		const darkLadder = [
			'surface-container-lowest',
			'surface',
			'surface-container-low',
			'surface-container',
			'surface-container-high',
			'surface-container-highest'
		].map((k) => relativeLuminance(dark[k]));

		for (let i = 1; i < darkLadder.length; i++) {
			expect(darkLadder[i], `dark step ${i} must increase in luminance`).toBeGreaterThan(
				darkLadder[i - 1]
			);
		}
	});

	it('keeps pre-hydration HTML, THEME_CHROME, manifest, desktop, and Android themes in sync with app.scss', () => {
		expect(THEME_CHROME.light.canvas).toBe(light.surface);
		expect(THEME_CHROME.light.text).toBe(light['on-surface']);
		expect(THEME_CHROME.dark.canvas).toBe(dark['surface-container-lowest']);
		expect(THEME_CHROME.dark.text).toBe(dark['on-surface']);

		const appHtml = readFileSync(join(webDir, 'src/app.html'), 'utf8').toLowerCase();
		expect(appHtml).toContain(`content="${light.surface}"`);
		expect(appHtml).toContain(`content="${dark['surface-container-lowest']}"`);
		expect(appHtml).toContain(light['on-surface']);
		expect(appHtml).toContain(dark['on-surface']);

		const manifest = JSON.parse(
			readFileSync(join(webDir, 'static/manifest.webmanifest'), 'utf8')
		) as { background_color: string; theme_color: string };
		expect(manifest.background_color.toLowerCase()).toBe(light.surface);
		expect(manifest.theme_color.toLowerCase()).toBe(light.surface);

		const androidLight = readFileSync(
			join(repoRoot, 'mobile-app/app/src/main/res/values/colors.xml'),
			'utf8'
		).toLowerCase();
		const androidDark = readFileSync(
			join(repoRoot, 'mobile-app/app/src/main/res/values-night/colors.xml'),
			'utf8'
		).toLowerCase();
		expect(androidLight).toContain(`name="primary">${light.primary}<`);
		expect(androidLight).toContain(`name="primary_container">${light['primary-container']}<`);
		expect(androidLight).toContain(`name="surface">${light.surface}<`);
		expect(androidDark).toContain(`name="primary">${dark.primary}<`);
		expect(androidDark).toContain(`name="primary_container">${dark['primary-container']}<`);
		expect(androidDark).toContain(`name="surface">${dark['surface-container-lowest']}<`);

		const darwinTheme = readFileSync(
			join(repoRoot, 'cmd/open-source-life-desktop/theme_darwin.m'),
			'utf8'
		);
		const hexToRgb = (h: string) => [
			parseInt(h.slice(1, 3), 16),
			parseInt(h.slice(3, 5), 16),
			parseInt(h.slice(5, 7), 16)
		];
		const [dr, dg, db] = hexToRgb(dark['surface-container-lowest']);
		const [lr, lg, lb] = hexToRgb(light.surface);
		expect(darwinTheme).toContain(`isDark ? ${dr} : ${lr}`);
		expect(darwinTheme).toContain(`isDark ? ${dg} : ${lg}`);
		expect(darwinTheme).toContain(`isDark ? ${db} : ${lb}`);
	});

	it('never pairs neutral gray foregrounds with colored M3 containers in any component stylesheet', () => {
		const coloredBg =
			/background(?:-color)?\s*:\s*[^;]*(?:--md-sys-color-(?:primary|secondary|tertiary|error)(?:-container)?|--md-ext-teal(?:-container)?|--tone-(?:accent|success|warning|danger|info)-(?:bg|surface|solid)|--tonal-bg|--osl-(?:primary|tint|violet|lilac|teal|mint)|--btn-primary-bg|--accent\b)/;
		const badFg =
			/(?<!-)(?:color|border-color)\s*:\s*[^;]*(?:--text-(?:primary|secondary|muted|faint)|--tone-(?:accent|success|warning|danger|info)\b(?![-a-z])|--osl-primary\b|--border-)/;

		const violations: string[] = [];
		for (const file of walkSources(join(webDir, 'src'))) {
			const src = readFileSync(file, 'utf8');
			for (const match of src.matchAll(/([^{};]+)\{([^{}]+)\}/g)) {
				const [, sel, body] = match;
				if (coloredBg.test(body) && badFg.test(body)) {
					const line = src.slice(0, match.index ?? 0).split('\n').length;
					violations.push(`${file.slice(repoRoot.length + 1)}:${line} (${sel.trim().split('\n').pop()?.trim()})`);
				}
			}
		}
		expect(violations).toEqual([]);
	});

	it('styles running timer input placeholder and tinted project pill with on-primary-container', () => {
		const timerSvelte = readFileSync(join(webDir, 'src/lib/components/TimeTrackerView.svelte'), 'utf8');
		expect(timerSvelte).toMatch(
			/\.timer-card\.is-running\s+\.timer-desc-input::placeholder\s*\{[^}]*--md-sys-color-on-primary-container/
		);
		expect(timerSvelte).toMatch(
			/\.timer-card\.is-running\s+\.timer-desc-input\s*\{[^}]*--md-sys-color-on-primary-container/
		);

		const projectPicker = readFileSync(join(webDir, 'src/lib/components/ProjectPicker.svelte'), 'utf8');
		expect(projectPicker).toMatch(
			/\.project-pill\.on-tinted\s*\{[^}]*--md-sys-color-on-primary-container/
		);
	});
});
