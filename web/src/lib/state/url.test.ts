import { describe, expect, it } from 'vitest';
import type { WorkspaceView } from '../api/types';
import { parseUrlState, serializeUrlState } from './url';

describe('workspace URLs', () => {
	it('leaves missing and unknown workspaces unspecified so saved preferences can apply', () => {
		expect(parseUrlState('').workspace).toBeUndefined();
		expect(parseUrlState('?workspace=unknown').workspace).toBeUndefined();
	});

	it.each(['main', 'timeline', 'columns', 'wiki'] satisfies WorkspaceView[])(
		'round-trips the %s workspace',
		(workspace) => {
			const search = serializeUrlState({ workspace, sidebar: { kind: 'closed' } });
			expect(search).toBe(`?workspace=${workspace}`);
			expect(parseUrlState(search).workspace).toBe(workspace);
		}
	);

	it('keeps workspace and record deep-link state together', () => {
		const parsed = parseUrlState('?workspace=main&view=record&record=observation-1&stream=observations');
		expect(parsed.workspace).toBe('main');
		expect(parsed.sidebar).toEqual({
			kind: 'record',
			recordId: 'observation-1',
			streamId: 'observations',
			revision: undefined,
			itemId: undefined
		});
		expect(serializeUrlState(parsed)).toContain('workspace=main');
		expect(serializeUrlState(parsed)).toContain('view=record');
	});

	it('ignores and drops legacy section routes', () => {
		const parsed = parseUrlState('?section=notebook');
		expect(parsed.workspace).toBeUndefined();
		expect(serializeUrlState(parsed)).toBe('');
	});

	it('defaults ISO-week paths to the main workspace unless overridden', () => {
		expect(parseUrlState('', '/2026-w51/').workspace).toBe('main');
		expect(parseUrlState('?workspace=timeline', '/2026-w51/').workspace).toBe('timeline');
	});

	it('parses transient focus=title on time_entries without persisting it on serialize', () => {
		const parsed = parseUrlState('?view=collection&stream=time_entries&focus=title');
		expect(parsed.sidebar).toEqual({
			kind: 'collection',
			streamId: 'time_entries',
			status: undefined,
			q: undefined,
			showDeleted: false,
			focus: 'title'
		});
		expect(serializeUrlState(parsed)).toBe('?view=collection&stream=time_entries');
	});
});
