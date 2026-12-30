import { describe, expect, it } from 'vitest';
import type { WikiEntry } from '../api/types';
import { evaluateBaseView, parseObsidianBase } from './base';
import { splitMarkdownBaseSegments } from './obsidian';

const ENTRIES: WikiEntry[] = [
	{
		path: 'Projects/Alpha.md',
		name: 'Alpha.md',
		is_dir: false,
		size: 100,
		modified_at: '2026-12-27T10:00:00Z',
		tags: ['project', 'active'],
		links: ['Beta'],
		properties: { status: 'In Progress', priority: 1, done: false, owner: 'Orest' }
	},
	{
		path: 'Projects/Beta.md',
		name: 'Beta.md',
		is_dir: false,
		size: 120,
		modified_at: '2026-12-26T10:00:00Z',
		tags: ['project'],
		links: [],
		properties: { status: 'Done', priority: 2, done: true, owner: 'Alex' }
	},
	{
		path: 'Projects/Gamma.md',
		name: 'Gamma.md',
		is_dir: false,
		size: 80,
		modified_at: '2026-12-25T10:00:00Z',
		tags: ['project'],
		links: [],
		properties: { status: 'Backlog', priority: 3, done: false }
	},
	{
		path: 'Daily/2026-12-27.md',
		name: '2026-12-27.md',
		is_dir: false,
		size: 50,
		tags: ['daily'],
		properties: { mood: 'great' }
	},
	{
		path: 'Projects/Board.base',
		name: 'Board.base',
		is_dir: false,
		size: 200
	}
];

const SAMPLE_BASE = `
filters:
  and:
    - file.inFolder("Projects")
    - file.ext == "md"
formulas:
  urgency: if(priority == 1, "High", "Normal")
properties:
  status:
    displayName: Stage
views:
  - type: table
    name: All Projects
    order:
      - file.name
      - status
      - formula.urgency
      - done
    sort:
      - property: priority
        direction: ASC
  - type: kanban
    name: Board
    groupBy:
      property: status
      direction: ASC
    order:
      - file.name
      - priority
  - type: cards
    name: Gallery
    filters:
      not:
        - status == "Backlog"
    limit: 2
  - type: list
    name: Compact
    filters: 'file.hasTag("active")'
`;

describe('Obsidian Bases (.base) parser and table evaluator', () => {
	it('parses filters, formulas, display names, sorting, grouping, and limits for views', () => {
		const base = parseObsidianBase(SAMPLE_BASE);
		expect(base.views.map((v) => v.name)).toEqual(['All Projects', 'Board', 'Gallery', 'Compact']);

		// Table view with formula, displayName, and sort
		const table = evaluateBaseView(base, base.views[0], ENTRIES);
		expect(table.columns.map((c) => c.label)).toEqual(['Name', 'Stage', 'Urgency', 'Done']);
		expect(table.rows.map((r) => r.entry.name)).toEqual(['Alpha.md', 'Beta.md', 'Gamma.md']);
		expect(table.rows[0].values['formula.urgency']).toBe('High');
		expect(table.rows[1].values['formula.urgency']).toBe('Normal');

		// Grouped table view via groupBy
		const grouped = evaluateBaseView(base, base.views[1], ENTRIES);
		expect(grouped.groups.map((g) => g.key)).toEqual(['Backlog', 'Done', 'In Progress']);
		expect(grouped.groups[2].rows[0].entry.name).toBe('Alpha.md');

		// View with `not` filter and `limit`
		const limited = evaluateBaseView(base, base.views[2], ENTRIES);
		expect(limited.rows.map((r) => r.entry.name)).toEqual(['Alpha.md', 'Beta.md']);

		// View with string filter `file.hasTag("active")`
		const tagged = evaluateBaseView(base, base.views[3], ENTRIES);
		expect(tagged.rows.map((r) => r.entry.name)).toEqual(['Alpha.md']);
	});

	it('splits markdown notes with inline ```base code blocks and ![[file.base#View]] / ![[file.xmind#Sheet]] / ![[file.concepts]] embeds', () => {
		const entriesWithEmbeds = [
			...ENTRIES,
			{ path: 'Maps/Roadmap.xmind', name: 'Roadmap.xmind', is_dir: false, size: 1024, mime: 'application/vnd.xmind.workbook' },
			{ path: 'Sketches/Wireframe.concepts', name: 'Wireframe.concepts', is_dir: false, size: 2048, mime: 'application/vnd.tophatch.concepts' }
		];
		const md = [
			'Intro text.',
			'',
			'![[Board.base#Board]]',
			'',
			'![[Roadmap.xmind#Q2]]',
			'',
			'![[Wireframe.concepts]]',
			'',
			'```base',
			'views:',
			'  - type: list',
			'```',
			'',
			'Outro.'
		].join('\n');

		const segs = splitMarkdownBaseSegments(md, entriesWithEmbeds, 'Welcome.md');
		expect(segs).toEqual([
			{ kind: 'markdown', content: 'Intro text.\n' },
			{ kind: 'base-embed', path: 'Projects/Board.base', viewName: 'Board' },
			{ kind: 'xmind-embed', path: 'Maps/Roadmap.xmind', sheetName: 'Q2' },
			{ kind: 'concepts-embed', path: 'Sketches/Wireframe.concepts' },
			{ kind: 'base-inline', source: 'views:\n  - type: list' },
			{ kind: 'markdown', content: '\nOutro.' }
		]);
	});
});
