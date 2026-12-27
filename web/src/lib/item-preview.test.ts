import { describe, expect, it } from 'vitest';
import type { AuthoredItem } from './api/types';
import { buildItemPreview } from './item-preview';

function makeItem(overrides: Partial<AuthoredItem> = {}): AuthoredItem {
	return {
		id: 'item-1',
		stream_id: 'hypotheses',
		definition_version: 1,
		revision: 'rev-1',
		fields: { title: 'Sample item', status: 'Draft' },
		body: '',
		updated_at: '2026-12-06T09:47:17Z',
		deleted: false,
		sync_status: 'synced',
		source_owned: false,
		protected: false,
		...overrides
	};
}

describe('buildItemPreview', () => {
	const refDate = new Date('2026-12-13T12:00:00Z');

	it('strips duplicate headings, markdown formatting, and internal media links from excerpts', () => {
		const item = makeItem({
			fields: { title: 'Whiteboard sketch', status: 'Draft' },
			body: '# Whiteboard sketch\n\n![sketch.png](/api/v1/media/img-1)\nKey **ideas** for [[Weekly Review|weekly review]].'
		});

		const preview = buildItemPreview(item, undefined, { referenceDate: refDate });
		expect(preview.displayTitle).toBe('Whiteboard sketch');
		expect(preview.excerpt).toBe('Key ideas for weekly review.');
		expect(preview.media).toBeNull();
		expect(preview.timestamp).toContain('6 Dec');
	});

	it('falls back to structured action/metric when body is empty', () => {
		const hypothesis = makeItem({
			stream_id: 'hypotheses',
			fields: {
				title: 'Run open-source-life',
				status: 'Action',
				action: 'All data stored and published in X',
				metric: '6h edu / day'
			}
		});

		expect(buildItemPreview(hypothesis, undefined, { referenceDate: refDate }).excerpt).toBe(
			'All data stored and published in X · 6h edu / day'
		);
	});
});
