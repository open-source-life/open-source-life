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

describe('Obsidian Bases (.base) parser and universal evaluator', () => {
	it('parses filters, formulas, display names, and all 4 view formats (table, kanban, cards, list)', () => {
		const base = parseObsidianBase(SAMPLE_BASE);
		expect(base.views.map((v) => v.type)).toEqual(['table', 'kanban', 'cards', 'list']);

		// Table view with formula, displayName, and sort
		const table = evaluateBaseView(base, base.views[0], ENTRIES);
		expect(table.columns.map((c) => c.label)).toEqual(['Name', 'Stage', 'Urgency', 'Done']);
		expect(table.rows.map((r) => r.entry.name)).toEqual(['Alpha.md', 'Beta.md', 'Gamma.md']);
		expect(table.rows[0].values['formula.urgency']).toBe('High');
		expect(table.rows[1].values['formula.urgency']).toBe('Normal');

		// Kanban view grouped by status
		const kanban = evaluateBaseView(base, base.views[1], ENTRIES);
		expect(kanban.groups.map((g) => g.key)).toEqual(['Backlog', 'Done', 'In Progress']);
		expect(kanban.groups[2].rows[0].entry.name).toBe('Alpha.md');

		// Cards view with `not` filter and `limit`
		const cards = evaluateBaseView(base, base.views[2], ENTRIES);
		expect(cards.rows.map((r) => r.entry.name)).toEqual(['Alpha.md', 'Beta.md']);

		// List view with string filter `file.hasTag("active")`
		const list = evaluateBaseView(base, base.views[3], ENTRIES);
		expect(list.rows.map((r) => r.entry.name)).toEqual(['Alpha.md']);
	});

	it('auto-groups any view cleanly when switched to Kanban layout', () => {
		const base = parseObsidianBase(SAMPLE_BASE);
		const asKanban = evaluateBaseView(base, base.views[0], ENTRIES, 'kanban');
		expect(asKanban.groupKey).toBe('status');
		expect(asKanban.groups).toHaveLength(3);
	});

	it('splits markdown notes with inline ```base code blocks and ![[file.base#View]] embeds', () => {
		const md = [
			'Intro text.',
			'',
			'![[Board.base#Board]]',
			'',
			'```base',
			'views:',
			'  - type: list',
			'```',
			'',
			'Outro.'
		].join('\n');

		const segs = splitMarkdownBaseSegments(md, ENTRIES, 'Welcome.md');
		expect(segs).toEqual([
			{ kind: 'markdown', content: 'Intro text.\n' },
			{ kind: 'base-embed', path: 'Projects/Board.base', viewName: 'Board' },
			{ kind: 'base-inline', source: 'views:\n  - type: list' },
			{ kind: 'markdown', content: '\nOutro.' }
		]);
	});
});
