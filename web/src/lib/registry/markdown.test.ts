import { describe, expect, it } from 'vitest';
import { renderSafeMarkdown, stripDuplicateLeadingHeading } from './markdown';

describe('plain markdown rendering without YAML frontmatter parsing', () => {
	it('treats document body literally without stripping YAML-looking lines', () => {
		const raw = '---\nstatus: Done\n---\nLiteral body text.';
		const html = renderSafeMarkdown(raw);
		expect(html).toContain('status: Done');
		expect(html).toContain('Literal body text.');
	});

	it('sanitizes dangerous HTML while preserving safe wikilinks and embeds', () => {
		const raw =
			'Safe [[My Note]] and ![[photo.jpg]] <script>alert(1)</script><img src="x" onerror="alert(2)">';
		const html = renderSafeMarkdown(raw);
		expect(html).toContain('data-wikilink="My Note"');
		expect(html).toContain('data-embed-target="photo.jpg"');
		expect(html).not.toContain('<script');
		expect(html).not.toContain('onerror=');
	});

	it('routes local recording links through a unique stable media identity', () => {
		const html = renderSafeMarkdown('[Recording](/Users/example/Recordings/Movie%20one.MOV)', [
			{ id: 'recording:one', name: 'Movie one.MOV', mime: 'video/quicktime', local: true, remote: false }
		]);
		expect(html).toContain('href="/api/v1/media/recording%3Aone"');
		expect(html).toContain('Movie one.MOV');
		expect(html).not.toContain('/Users/');
	});

	it('shows unmatched and ambiguous filesystem links as filenames only', () => {
		for (const path of ['/Users/example/Private/Movie.mov', 'file:///home/user/Movie.mov', '/Volumes/Drive/Movie.mov']) {
			const html = renderSafeMarkdown(`[${path}](${path})`);
			expect(html).toContain('<span class="local-file">Movie.mov</span>');
			expect(html).not.toContain('<a ');
		}
		const duplicates = ['first', 'second'].map((id) => ({ id, name: 'Movie.mov', mime: 'video/quicktime', local: true, remote: false }));
		expect(renderSafeMarkdown('[Recording](/Users/example/Movie.mov)', duplicates)).not.toContain('<a ');
	});

	it('also handles raw HTML paths and leaves ordinary website and media links intact', () => {
		const html = renderSafeMarkdown('<a href="/Users/example/Private/Movie.mov">Local recording</a>\n\n[Website](https://example.com/docs) [Media](/api/v1/media/one)');
		expect(html).toContain('<span class="local-file">Movie.mov</span>');
		expect(html).toContain('href="https://example.com/docs"');
		expect(html).toContain('href="/api/v1/media/one"');
	});

	it('strips duplicate leading ATX, Setext, and lone identical headings without removing distinct content', () => {
		expect(stripDuplicateLeadingHeading('# Post in X\n', 'Post in X')).toBe('');
		expect(stripDuplicateLeadingHeading('\n\n## post in x\n\nReal body text.', 'Post in X')).toBe(
			'Real body text.'
		);
		expect(stripDuplicateLeadingHeading('Post in X\n=========\n\nDetails here.', 'Post in X')).toBe(
			'Details here.'
		);
		expect(stripDuplicateLeadingHeading('Post in X', 'Post in X')).toBe('');
		expect(stripDuplicateLeadingHeading('# Different heading\n\nBody', 'Post in X')).toBe(
			'# Different heading\n\nBody'
		);

		expect(renderSafeMarkdown('# Post in X', [], { omitLeadingHeading: 'Post in X' })).toBe('');
		const html = renderSafeMarkdown('# Post in X\n\nKeep this paragraph.', [], {
			omitLeadingHeading: 'Post in X'
		});
		expect(html).not.toContain('<h1');
		expect(html).toContain('Keep this paragraph.');
	});
});
