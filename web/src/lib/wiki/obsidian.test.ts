import { describe, expect, it } from 'vitest';
import type { WikiEntry } from '../api/types';
import {
	buildObsidianUri,
	extractMarkdownSection,
	parseFrontmatter,
	parseObsidianCanvas,
	renderObsidianMarkdown,
	slugifyHeading
} from './obsidian';

const VAULT: WikiEntry[] = [
	{ path: 'Notes/Daily.md', name: 'Daily.md', is_dir: false, size: 120, mime: 'text/markdown' },
	{ path: 'Notes/Project Plan.md', name: 'Project Plan.md', is_dir: false, size: 220, mime: 'text/markdown' },
	{ path: 'Assets/diagram.png', name: 'diagram.png', is_dir: false, size: 4096, mime: 'image/png' },
	{ path: 'Assets/memo.m4a', name: 'memo.m4a', is_dir: false, size: 2048, mime: 'audio/mp4' }
];

const fileUrl = (p: string) => `/api/v1/wiki/file?path=${encodeURIComponent(p)}`;

describe('Obsidian vault markdown compatibility', () => {
	it('parses YAML frontmatter properties, tags, and aliases without leaking into body', () => {
		const raw = [
			'---',
			'title: Weekly Review',
			'tags:',
			'  - research',
			'  - "#daily/notes"',
			'aliases: [Review, WR]',
			'status: active',
			'---',
			'',
			'# Heading',
			'Body text.'
		].join('\n');

		const parsed = parseFrontmatter(raw);
		expect(parsed.tags).toEqual(['research', 'daily/notes']);
		expect(parsed.aliases).toEqual(['Review', 'WR']);
		expect(parsed.properties.find((p) => p.key === 'status')?.values).toEqual(['active']);
		expect(parsed.body).toBe('# Heading\nBody text.');
	});

	it('renders callouts, highlights, inline tags, wikilinks, relative links, and sized embeds', () => {
		const raw = [
			'---',
			'tags: [demo]',
			'---',
			'',
			'# Overview',
			'See [[Daily|Today]], [[Missing Note]], and [Plan](./Project%20Plan.md#Goals).',
			'Highlight ==important== and %%secret comment%% with #project/alpha and hex #0056d2.',
			'',
			'![[diagram.png|320]]',
			'![Chart](../Assets/diagram.png)',
			'![[memo.m4a]]',
			'![[Daily#Summary]]',
			'',
			'> [!tip]- Quick Tip',
			'> Use Obsidian to edit notes.'
		].join('\n');

		const html = renderObsidianMarkdown(raw, {
			entries: VAULT,
			currentPath: 'Notes/Index.md',
			fileUrl
		});

		expect(html).not.toContain('tags: [demo]');
		expect(html).not.toContain('secret comment');
		expect(html).toContain('<h1 id="overview">Overview</h1>');
		expect(html).toContain('data-wikilink="Notes/Daily.md"');
		expect(html).toContain('Today');
		expect(html).toContain('is-unresolved');
		expect(html).toContain('data-wikilink="Notes/Project Plan.md"');
		expect(html).toContain('data-subpath="Goals"');
		expect(html).toContain('<mark class="obs-mark">important</mark>');
		expect(html).toContain('data-obs-tag="project/alpha"');
		expect(html).not.toContain('data-obs-tag="0056d2"');
		expect(html).toContain('width="320"');
		expect(html).toContain('/api/v1/wiki/file?path=Assets%2Fdiagram.png');
		expect(html).toContain('<audio class="wiki-embed-audio" controls');
		expect(html).toContain('data-embed-path="Notes/Daily.md"');
		expect(html).toContain('obs-callout-success');
		expect(html).toContain('<details class="obs-callout');
		expect(html).toContain('Quick Tip');
	});

	it('extracts heading sections cleanly for note transclusion', () => {
		const md = '# Top\nIntro\n\n## Summary\nLine A\n### Nested\nLine B\n\n## Next\nOther';
		expect(extractMarkdownSection(md, 'Summary')).toBe('## Summary\nLine A\n### Nested\nLine B');
		expect(slugifyHeading('Phase 1: Launch!')).toBe('phase-1-launch');
	});

	it('parses Obsidian JSON Canvas files safely', () => {
		const canvas = parseObsidianCanvas(
			JSON.stringify({
				nodes: [
					{ id: '1', type: 'text', text: '# Card\nHello' },
					{ id: '2', type: 'file', file: 'Notes/Daily.md' }
				],
				edges: [{ id: 'e1', fromNode: '1', toNode: '2' }]
			})
		);
		expect(canvas?.nodes).toHaveLength(2);
		expect(canvas?.edgeCount).toBe(1);
		expect(parseObsidianCanvas('not json')).toBeNull();
	});

	it('builds official Obsidian URIs with proper encoding across desktop, mobile, and fallback cases', () => {
		expect(
			buildObsidianUri({
				directory: '/Users/orest/My Vault/',
				filePath: 'Notes/Daily #1.md',
				preferPath: true
			})
		).toBe('obsidian://open?path=%2FUsers%2Forest%2FMy%20Vault%2FNotes%2FDaily%20%231.md');

		expect(
			buildObsidianUri({
				directory: 'C:\\Users\\orest\\My Vault\\',
				filePath: 'Notes/Daily.md',
				preferPath: true
			})
		).toBe('obsidian://open?path=C%3A%5CUsers%5Corest%5CMy%20Vault%5CNotes%5CDaily.md');

		expect(
			buildObsidianUri({
				directory: '/Users/orest/My Vault',
				filePath: 'Notes/Daily.md',
				preferPath: false
			})
		).toBe('obsidian://open?vault=My%20Vault&file=Notes%2FDaily.md');

		expect(
			buildObsidianUri({
				directory: '/Users/orest/My Vault/'
			})
		).toBe('obsidian://open?vault=My%20Vault');

		expect(buildObsidianUri({})).toBe('obsidian://choose-vault');
	});

	it('preserves obsidian:// links inside rendered Markdown without rewriting them as vault files', () => {
		const html = renderObsidianMarkdown('[Open in Obsidian](obsidian://open?vault=My%20Vault)', {
			entries: VAULT,
			currentPath: 'Notes/Daily.md',
			fileUrl
		});
		expect(html).toContain('href="obsidian://open?vault=My%20Vault"');
		expect(html).not.toContain('data-wikilink');
	});
});
