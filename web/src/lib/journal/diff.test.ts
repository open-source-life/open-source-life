import { describe, expect, it } from 'vitest';
import { diffText } from './diff';

describe('diffText', () => {
	it('handles identical, added, and removed strings cleanly', () => {
		expect(diffText('', '')).toEqual([]);
		expect(diffText('Same text', 'Same text')).toEqual([{ type: 'same', text: 'Same text' }]);
		expect(diffText('', 'New section')).toEqual([{ type: 'add', text: 'New section' }]);
		expect(diffText('Old section', '')).toEqual([{ type: 'del', text: 'Old section' }]);
	});

	it('computes inline word-level edits and coalesces adjacent runs', () => {
		const parts = diffText(
			'Write one sentence within 15 seconds.',
			'Write two sentences within 30 seconds.'
		);
		expect(parts).toEqual([
			{ type: 'same', text: 'Write ' },
			{ type: 'del', text: 'one sentence' },
			{ type: 'add', text: 'two sentences' },
			{ type: 'same', text: ' within ' },
			{ type: 'del', text: '15' },
			{ type: 'add', text: '30' },
			{ type: 'same', text: ' seconds.' }
		]);
	});
});
