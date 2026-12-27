// @vitest-environment happy-dom
import { readdirSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { springIn } from './motion';

function collectStyleSources(dir: string): string[] {
	const files: string[] = [];
	for (const entry of readdirSync(dir, { withFileTypes: true })) {
		const full = join(dir, entry.name);
		if (entry.isDirectory()) {
			files.push(...collectStyleSources(full));
		} else if (/\.(svelte|scss|css)$/.test(entry.name)) {
			files.push(full);
		}
	}
	return files;
}

beforeEach(() => {
	vi.stubGlobal('matchMedia', vi.fn().mockReturnValue({ matches: false }));
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe('opening transitions', () => {
	it('finishes the spring entrance fully visible at rest', () => {
		const transition = springIn(document.createElement('div'));

		expect(transition.css?.(0, 1)).toContain('opacity: 0;');
		expect(transition.css?.(1, 0)).toBe('opacity: 1; translate: 0 0px; scale: 1;');
	});
});

describe('border-radius shape motion invariants', () => {
	const srcRoot = resolve(process.cwd(), 'src');
	const appScss = readFileSync(join(srcRoot, 'app.scss'), 'utf8');

	it('keeps --radius-pill finite and --motion-shape critically damped so clicks never overshoot to 0px', () => {
		const pillMatch = appScss.match(/--radius-pill:\s*(\d+)px;/);
		expect(pillMatch).not.toBeNull();
		const pillPx = Number(pillMatch![1]);
		expect(pillPx).toBeGreaterThanOrEqual(24);
		expect(pillPx).toBeLessThanOrEqual(32);

		expect(appScss).toMatch(/--radius-control:\s*var\(--radius-pill\);/);

		const shapeMatch = appScss.match(/--motion-shape:\s*([^;]+);/);
		expect(shapeMatch).not.toBeNull();
		expect(shapeMatch![1]).not.toContain('linear(');
		expect(shapeMatch![1]).not.toContain('--motion-spatial');
	});

	it('uses var(--motion-shape) for every border-radius transition and avoids 999px pills everywhere', () => {
		const violations: string[] = [];
		for (const file of collectStyleSources(srcRoot)) {
			const lines = readFileSync(file, 'utf8').split('\n');
			lines.forEach((line, idx) => {
				if (/border-radius\s+(?:var\(--motion-spatial|[\d.]+m?s)/.test(line)) {
					violations.push(`${file}:${idx + 1}: ${line.trim()}`);
				}
				if (/border-radius:[^;]*999px/.test(line)) {
					violations.push(`${file}:${idx + 1}: ${line.trim()}`);
				}
			});
		}
		expect(violations).toEqual([]);
	});
});
