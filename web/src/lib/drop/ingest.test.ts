import { describe, expect, it } from 'vitest';
import { FIXTURE_STREAMS } from '../api/fixtures';
import {
	buildDefaultItemFields,
	classifyFile,
	deriveTitleFromFilename,
	deriveTitleFromText,
	deriveTitleFromUrl,
	extractFromClipboard,
	extractFromDataTransfer,
	extractFromFiles,
	formatEntryAsMarkdown,
	MAX_INLINE_TEXT_BYTES
} from './ingest';

function makeDataTransfer(opts: {
	files?: File[];
	data?: Record<string, string>;
}): DataTransfer {
	const files = opts.files || [];
	const data = opts.data || {};
	const types: string[] = [];
	if (files.length > 0) types.push('Files');
	for (const k of Object.keys(data)) {
		if (!types.includes(k)) types.push(k);
	}
	return {
		files: files as unknown as FileList,
		items: [] as unknown as DataTransferItemList,
		types,
		getData: (type: string) => data[type] ?? ''
	} as unknown as DataTransfer;
}

describe('universal drop ingestion helpers', () => {
	it('classifies markdown, text/code, media, binary, and oversized text files accurately', () => {
		expect(classifyFile({ name: 'weekly-review.md', type: '', size: 120 })).toBe('markdown');
		expect(classifyFile({ name: 'notes.txt', type: 'text/plain', size: 64 })).toBe('text');
		expect(classifyFile({ name: 'config.json', type: 'application/json', size: 300 })).toBe('text');
		expect(classifyFile({ name: 'snippet.ts', type: '', size: 300 })).toBe('text');
		expect(classifyFile({ name: 'photo.png', type: 'image/png', size: 4096 })).toBe('image');
		expect(classifyFile({ name: 'memo.m4a', type: '', size: 4096 })).toBe('audio');
		expect(classifyFile({ name: 'clip.mp4', type: 'video/mp4', size: 4096 })).toBe('video');
		expect(classifyFile({ name: 'paper.pdf', type: 'application/pdf', size: 8192 })).toBe('file');
		expect(
			classifyFile({ name: 'huge.log', type: 'text/plain', size: MAX_INLINE_TEXT_BYTES + 1 })
		).toBe('file');
	});

	it('derives clean titles from filenames, text headings, and URLs', () => {
		expect(deriveTitleFromFilename('2026-11-24-note.md')).toBe('2026-11-24-note');
		expect(deriveTitleFromFilename('v1.2 notes.md')).toBe('v1.2 notes');
		expect(deriveTitleFromText('\n# Morning Reflection\nBody text')).toBe('Morning Reflection');
		expect(deriveTitleFromText('- [ ] Buy coffee\nMore')).toBe('Buy coffee');
		expect(deriveTitleFromUrl('https://github.com/open-source-life/open-source-life')).toBe('github.com — open-source-life');
	});

	it('extracts markdown files verbatim and keeps binary files ready for upload', async () => {
		const md = new File(['# Today\n\nFelt focused.'], 'daily.md', { type: 'text/markdown' });
		const untitledMd = new File(['# Unexpected Insight\n\nDetails'], 'Untitled.md', {
			type: 'text/markdown'
		});
		const png = new File([new Uint8Array([137, 80, 78, 71])], 'diagram.png', {
			type: 'image/png'
		});

		const payload = await extractFromFiles([md, untitledMd, png]);
		expect(payload.entries).toHaveLength(3);
		expect(payload.entries[0]).toMatchObject({
			kind: 'markdown',
			source: 'file',
			title: 'daily',
			text: '# Today\n\nFelt focused.'
		});
		expect(payload.entries[1]).toMatchObject({
			kind: 'markdown',
			title: 'Unexpected Insight'
		});
		expect(payload.entries[2]).toMatchObject({
			kind: 'image',
			source: 'file',
			title: 'diagram'
		});
		expect(payload.entries[2].text).toBeUndefined();
		expect(payload.entries[2].file).toBe(png);
	});

	it('extracts dragged text and URLs from DataTransfer', async () => {
		const dtText = makeDataTransfer({
			data: { 'text/plain': '## Quick Idea\n\nBuild universal drop zones.' }
		});
		const textPayload = await extractFromDataTransfer(dtText);
		expect(textPayload.entries).toHaveLength(1);
		expect(textPayload.entries[0]).toMatchObject({
			kind: 'markdown',
			source: 'text',
			title: 'Quick Idea',
			text: '## Quick Idea\n\nBuild universal drop zones.'
		});

		const dtUrl = makeDataTransfer({
			data: {
				'text/uri-list': '# comment\nhttps://example.com/articles/primer',
				'text/plain': 'Primer Design System'
			}
		});
		const urlPayload = await extractFromDataTransfer(dtUrl);
		expect(urlPayload.entries).toHaveLength(1);
		expect(urlPayload.entries[0]).toMatchObject({
			source: 'url',
			title: 'Primer Design System',
			url: 'https://example.com/articles/primer'
		});
		expect(formatEntryAsMarkdown(urlPayload.entries[0])).toBe(
			'[Primer Design System](https://example.com/articles/primer)'
		);
	});

	it('lets plain-text paste pass through when filesOnly is enabled, while intercepting pasted files', async () => {
		const textOnly = makeDataTransfer({ data: { 'text/plain': 'hello world' } });
		expect(await extractFromClipboard(textOnly, { filesOnly: true })).toBeNull();
		const allowText = await extractFromClipboard(textOnly, { filesOnly: false });
		expect(allowText?.entries[0]?.text).toBe('hello world');

		const img = new File([new Uint8Array([1, 2, 3])], 'shot.png', { type: 'image/png' });
		const withFile = makeDataTransfer({ files: [img] });
		const res = await extractFromClipboard(withFile, { filesOnly: true });
		expect(res?.entries).toHaveLength(1);
		expect(res?.entries[0]?.kind).toBe('image');
	});

	it('formats uploaded wiki links and code files as clean Markdown', () => {
		expect(
			formatEntryAsMarkdown(
				{
					kind: 'image',
					source: 'file',
					name: 'chart.png',
					title: 'chart',
					mime: 'image/png',
					size: 100
				},
				{
					mime: 'image/png',
					name: 'chart.png',
					url: '/api/v1/wiki/file?path=media%2Fchart.png'
				}
			)
		).toBe('![chart.png](/api/v1/wiki/file?path=media%2Fchart.png)');

		expect(
			formatEntryAsMarkdown(
				{
					kind: 'file',
					source: 'file',
					name: 'report.pdf',
					title: 'report',
					mime: 'application/pdf',
					size: 100
				},
				{
					mime: 'application/pdf',
					name: 'report.pdf',
					url: '/api/v1/wiki/file?path=media%2Freport.pdf'
				}
			)
		).toBe('[report.pdf](/api/v1/wiki/file?path=media%2Freport.pdf)');

		expect(
			formatEntryAsMarkdown({
				kind: 'text',
				source: 'file',
				name: 'data.json',
				title: 'data',
				mime: 'application/json',
				size: 10,
				text: '{"ok":true}\n'
			})
		).toBe('```json\n{"ok":true}\n```');
	});

	it('builds valid default fields for any authored stream definition', () => {
		const hypotheses = FIXTURE_STREAMS.find((s) => s.id === 'hypotheses')!;
		const fields = buildDefaultItemFields(hypotheses, 'Weekly experiment');
		expect(fields.title).toBe('Weekly experiment');
		expect(fields.status).toBe('Draft');
	});
});
