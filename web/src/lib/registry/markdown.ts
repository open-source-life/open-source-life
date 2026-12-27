import { marked } from 'marked';
import DOMPurify from 'dompurify';
import type { MediaAttachment } from '../api/types';

const WIKI_PATTERN = /(!)?\[\[([^\]\n]+)\]\]/g;

function escapeAttr(value: string): string {
	return value
		.replace(/&/g, '&amp;')
		.replace(/"/g, '&quot;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;');
}

function escapeHtml(value: string): string {
	return value
		.replace(/&/g, '&amp;')
		.replace(/</g, '&lt;')
		.replace(/>/g, '&gt;');
}

function localFilename(href: string): string | undefined {
	let path = href.trim().replace(/&amp;/g, '&');
	try { path = decodeURIComponent(path); } catch { /* Keep malformed legacy spelling readable. */ }
	if (!/^(?:file:|[a-z]:[\\/]|\\\\|~\/|\/(?:Users|Volumes|home|private|var|tmp|mnt|media)\/)/i.test(path)) return undefined;
	path = path.replace(/[?#].*$/, '').replace(/\\/g, '/');
	return path.split('/').filter(Boolean).at(-1) || 'Local file';
}

function rewriteLocalMediaLinks(html: string, media: MediaAttachment[]): string {
	const replacement = (href: string, image: boolean): string | undefined => {
		const filename = localFilename(href);
		if (!filename) return undefined;
		const matches = media.filter((attachment) => {
			const name = attachment.name?.replace(/\\/g, '/').split('/').at(-1);
			return name === filename;
		});
		// A duplicate basename does not identify an original reliably.
		const attachment = matches.length === 1 ? matches[0] : undefined;
		if (!attachment) return `<span class="local-file">${escapeHtml(filename)}</span>`;
		const url = `/api/v1/media/${encodeURIComponent(attachment.id)}`;
		if (image && attachment.mime.startsWith('image/')) {
			return `<img src="${escapeAttr(url)}" alt="${escapeAttr(filename)}">`;
		}
		return `<a href="${escapeAttr(url)}">${escapeHtml(filename)}</a>`;
	};
	const attribute = (attrs: string, name: string): string | undefined => {
		const match = attrs.match(new RegExp(`\\s${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, 'i'));
		return match ? match[1] ?? match[2] ?? match[3] : undefined;
	};
	return html
		.replace(/<a\b([^>]*)>[\s\S]*?<\/a>/gi, (original, attrs: string) => {
			const href = attribute(attrs, 'href');
			return href === undefined ? original : replacement(href, false) ?? original;
		})
		.replace(/<img\b([^>]*)>/gi, (original, attrs: string) => {
			const src = attribute(attrs, 'src');
			return src === undefined ? original : replacement(src, true) ?? original;
		});
}

/**
 * Pre-processes wikilinks & embeds outside fenced code blocks into safe data-attribute
 * anchors/placeholders before Markdown parsing and DOMPurify sanitization.
 */
function transformWikiLinks(markdown: string): string {
	const segments = markdown.split(/(```[\s\S]*?```|`[^`\n]+`)/g);
	return segments
		.map((seg, i) => {
			if (i % 2 === 1) return seg;
			return seg.replace(WIKI_PATTERN, (_full, embedFlag: string | undefined, inner: string) => {
				const [targetPart, alias] = inner.split('|');
				const [target, subpath] = targetPart.split('#');
				const cleanTarget = target.trim();
				const cleanSub = subpath?.trim() || '';
				const label = (alias || (cleanSub ? `${cleanTarget} › ${cleanSub}` : cleanTarget)).trim();

				if (embedFlag) {
					return `<span class="osl-embed" data-embed-target="${escapeAttr(cleanTarget)}" data-embed-subpath="${escapeAttr(cleanSub)}">${escapeHtml(label)}</span>`;
				}
				return `<a href="#wiki:${encodeURIComponent(cleanTarget)}" class="osl-wikilink" data-wikilink="${escapeAttr(cleanTarget)}" data-subpath="${escapeAttr(cleanSub)}">${escapeHtml(label)}</a>`;
			});
		})
		.join('');
}

export interface RenderMarkdownOptions {
	/** When provided, strips a leading Markdown heading (or lone identical line) matching this page title. */
	omitLeadingHeading?: string;
}

function normalizeHeadingComparison(text: string): string {
	return text
		.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
		.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
		.replace(/!?\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2')
		.replace(/!?\[\[([^\]]+)\]\]/g, '$1')
		.replace(/<[^>]+>/g, '')
		.replace(/[*_`~]/g, '')
		.replace(/\s+/g, ' ')
		.trim()
		.toLowerCase();
}

/**
 * Removes a leading Markdown heading (ATX `# ...` or Setext `===` / `---`) when it
 * duplicates the page's primary heading, or suppresses a lone plain-text line that
 * repeats the heading verbatim with no additional content.
 */
export function stripDuplicateLeadingHeading(markdown: string, heading?: string): string {
	if (!markdown || !heading) return markdown;
	const target = normalizeHeadingComparison(heading);
	if (!target) return markdown;

	const lines = markdown.replace(/\r\n/g, '\n').split('\n');
	let firstIdx = 0;
	while (firstIdx < lines.length && lines[firstIdx].trim() === '') {
		firstIdx++;
	}
	if (firstIdx >= lines.length) return '';

	const firstLine = lines[firstIdx];

	// 1. ATX heading: # Title, ## Title, etc.
	const atx = firstLine.match(/^\s{0,3}#{1,6}[ \t]+(.+?)(?:[ \t]+#+)?[ \t]*$/);
	if (atx && normalizeHeadingComparison(atx[1]) === target) {
		let next = firstIdx + 1;
		while (next < lines.length && lines[next].trim() === '') next++;
		return lines.slice(next).join('\n');
	}

	// 2. Setext heading: Title\n=== or Title\n---
	if (
		firstIdx + 1 < lines.length &&
		/^\s{0,3}(?:={3,}|-{3,})[ \t]*$/.test(lines[firstIdx + 1]) &&
		normalizeHeadingComparison(firstLine) === target
	) {
		let next = firstIdx + 2;
		while (next < lines.length && lines[next].trim() === '') next++;
		return lines.slice(next).join('\n');
	}

	// 3. Lone plain line that literally duplicates the heading with no links/embeds/extra lines
	const remaining = lines.slice(firstIdx);
	while (remaining.length > 0 && remaining[remaining.length - 1].trim() === '') {
		remaining.pop();
	}
	if (
		remaining.length === 1 &&
		!/\[\[|\]\(|https?:\/\//i.test(remaining[0]) &&
		normalizeHeadingComparison(remaining[0]) === target
	) {
		return '';
	}

	return markdown;
}

/**
 * Renders literal plain Markdown body safely to sanitized HTML, preserving wikilinks,
 * heading/block links, and embeds while stripping unsafe scripts or event handlers.
 * Never interprets YAML or frontmatter from document body text.
 */
export function renderSafeMarkdown(
	markdown: string,
	media: MediaAttachment[] = [],
	options?: RenderMarkdownOptions
): string {
	if (!markdown) return '';
	const source = options?.omitLeadingHeading
		? stripDuplicateLeadingHeading(markdown, options.omitLeadingHeading)
		: markdown;
	if (!source.trim()) return '';
	const withWiki = transformWikiLinks(source);
	const html = rewriteLocalMediaLinks(marked.parse(withWiki, { async: false, gfm: true, breaks: true }) as string, media);

	if (typeof window !== 'undefined' && typeof DOMPurify.sanitize === 'function') {
		return DOMPurify.sanitize(html, {
			ADD_ATTR: ['data-wikilink', 'data-subpath', 'data-embed-target', 'data-embed-subpath'],
			FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed', 'form'],
			FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'onfocus']
		});
	}
	return html
		.replace(/<script[\s\S]*?<\/script>/gi, '')
		.replace(/\son\w+="[^"]*"/gi, '')
		.replace(/javascript:/gi, '');
}
