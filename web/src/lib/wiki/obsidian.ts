import { marked } from 'marked';
import DOMPurify from 'dompurify';
import type { WikiEntry } from '../api/types';
import { classifyWikiFile, resolveWikiTarget } from './tree';

export interface ObsidianProperty {
	key: string;
	values: string[];
}

export interface ParsedFrontmatter {
	properties: ObsidianProperty[];
	tags: string[];
	aliases: string[];
	body: string;
	rawFrontmatter: string;
}

export interface ObsidianRenderContext {
	entries: WikiEntry[];
	currentPath: string;
	fileUrl: (path: string) => string;
	aliases?: ReadonlyMap<string, string>;
}

export interface ObsidianCanvasNode {
	id: string;
	type: 'text' | 'file' | 'link' | 'group' | string;
	text?: string;
	file?: string;
	subpath?: string;
	url?: string;
	label?: string;
	color?: string;
	x?: number;
	y?: number;
	width?: number;
	height?: number;
}

export interface ObsidianCanvas {
	nodes: ObsidianCanvasNode[];
	edgeCount: number;
}

export type MarkdownSegment =
	| { kind: 'markdown'; content: string }
	| { kind: 'base-inline'; source: string }
	| { kind: 'base-embed'; path: string; viewName?: string }
	| { kind: 'xmind-embed'; path: string; sheetName?: string }
	| { kind: 'concepts-embed'; path: string };

/**
 * Splits a Markdown body into ordinary Markdown chunks, inline ```base code blocks,
 * and ![[File.base]] / ![[File.base#View]] embeds so bases render natively with full interactivity.
 */
export function splitMarkdownBaseSegments(
	body: string,
	entries: WikiEntry[],
	currentPath: string
): MarkdownSegment[] {
	const segments: MarkdownSegment[] = [];
	const lines = body.replace(/\r\n/g, '\n').split('\n');
	let mdBuf: string[] = [];

	const flushMd = () => {
		const content = mdBuf.join('\n');
		mdBuf = [];
		if (content.trim()) segments.push({ kind: 'markdown', content });
	};

	for (let i = 0; i < lines.length; i++) {
		const line = lines[i];
		const fence = line.match(/^\s{0,3}(```+|~~~+)\s*base\s*$/i);
		if (fence) {
			flushMd();
			const marker = fence[1][0];
			const code: string[] = [];
			i++;
			while (i < lines.length && !lines[i].match(new RegExp(`^\\s{0,3}${marker}{3,}\\s*$`))) {
				code.push(lines[i]);
				i++;
			}
			segments.push({ kind: 'base-inline', source: code.join('\n') });
			continue;
		}
		const embed = line.match(/^\s*!\[\[([^\]|\n]+\.(?:base|xmind|concepts?))(?:#([^\]|\n]+))?(?:\|[^\]]*)?\]\]\s*$/i);
		if (embed) {
			const target = embed[1].trim();
			const hit = resolveWikiTarget(target, entries, currentPath);
			if (hit) {
				flushMd();
				if (/\.xmind$/i.test(hit.path)) {
					segments.push({ kind: 'xmind-embed', path: hit.path, sheetName: embed[2]?.trim() });
				} else if (/\.concepts?$/i.test(hit.path)) {
					segments.push({ kind: 'concepts-embed', path: hit.path });
				} else {
					segments.push({ kind: 'base-embed', path: hit.path, viewName: embed[2]?.trim() });
				}
				continue;
			}
		}
		mdBuf.push(line);
	}
	flushMd();
	return segments;
}

const WIKI_PATTERN = /(!)?\[\[([^\]\n]+)\]\]/g;
const INLINE_TAG_PATTERN = /(^|[\s(])#([\p{L}\p{N}_][\p{L}\p{N}_/-]*)/gu;
const HIGHLIGHT_PATTERN = /==([^\n=](?:[^\n]*?[^\n=])?)==/g;
const CODE_SEGMENT_PATTERN = /(```[\s\S]*?```|~~~[\s\S]*?~~~|`[^`\n]+`)/g;

const CALLOUT_TONE: Record<string, string> = {
	note: 'accent',
	info: 'accent',
	todo: 'accent',
	abstract: 'info',
	summary: 'info',
	tldr: 'info',
	tip: 'success',
	hint: 'success',
	important: 'success',
	success: 'success',
	check: 'success',
	done: 'success',
	question: 'warning',
	help: 'warning',
	faq: 'warning',
	warning: 'warning',
	caution: 'warning',
	attention: 'warning',
	failure: 'danger',
	fail: 'danger',
	missing: 'danger',
	danger: 'danger',
	error: 'danger',
	bug: 'danger',
	example: 'info',
	quote: 'info',
	cite: 'info'
};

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

function unquoteYaml(raw: string): string {
	const s = raw.trim();
	if (s.length >= 2 && ((s.startsWith('"') && s.endsWith('"')) || (s.startsWith("'") && s.endsWith("'")))) {
		return s.slice(1, -1).replace(/\\(["'\\])/g, '$1');
	}
	return s;
}

function parseInlineYamlList(raw: string): string[] {
	const inner = raw.trim().slice(1, -1).trim();
	if (!inner) return [];
	const items: string[] = [];
	let cur = '';
	let quote: '"' | "'" | null = null;
	for (let i = 0; i < inner.length; i++) {
		const ch = inner[i];
		if (quote) {
			if (ch === '\\' && i + 1 < inner.length) {
				cur += inner[++i];
			} else if (ch === quote) {
				quote = null;
			} else {
				cur += ch;
			}
		} else if (ch === '"' || ch === "'") {
			quote = ch;
		} else if (ch === ',') {
			const val = unquoteYaml(cur);
			if (val) items.push(val);
			cur = '';
		} else {
			cur += ch;
		}
	}
	const last = unquoteYaml(cur);
	if (last) items.push(last);
	return items;
}

function normalizeTag(raw: string): string {
	return raw.trim().replace(/^#+/, '').replace(/\/+$/, '');
}

/**
 * Parses Obsidian YAML frontmatter (`--- ... ---`) at the start of a Markdown note.
 * Preserves the raw frontmatter block separately so editing never loses formatting.
 */
export function parseFrontmatter(markdown: string): ParsedFrontmatter {
	const empty: ParsedFrontmatter = {
		properties: [],
		tags: [],
		aliases: [],
		body: markdown,
		rawFrontmatter: ''
	};
	if (!markdown) return empty;
	const normalized = markdown.replace(/\r\n/g, '\n');
	if (!normalized.startsWith('---\n') && normalized !== '---') return empty;

	const lines = normalized.split('\n');
	let endIdx = -1;
	for (let i = 1; i < lines.length; i++) {
		const trimmed = lines[i].trim();
		if (trimmed === '---' || trimmed === '...') {
			endIdx = i;
			break;
		}
	}
	if (endIdx === -1) return empty;

	const yamlLines = lines.slice(1, endIdx);
	const properties: ObsidianProperty[] = [];
	const tags: string[] = [];
	const aliases: string[] = [];
	let currentProp: ObsidianProperty | null = null;

	for (const line of yamlLines) {
		const trimmed = line.trim();
		if (!trimmed || trimmed.startsWith('#')) continue;

		// Block list item: `  - value`
		const listMatch = line.match(/^\s*-\s+(.*)$/);
		if (listMatch && currentProp) {
			const val = unquoteYaml(listMatch[1]);
			if (val) currentProp.values.push(val);
			continue;
		}

		// Key: value pair
		const kvMatch = line.match(/^([A-Za-z0-9_.\-\s]+?)\s*:\s*(.*)$/);
		if (kvMatch) {
			const key = kvMatch[1].trim();
			const rawVal = kvMatch[2].trim();
			let values: string[] = [];
			if (rawVal.startsWith('[') && rawVal.endsWith(']')) {
				values = parseInlineYamlList(rawVal);
			} else if (rawVal) {
				values = [unquoteYaml(rawVal)];
			}
			currentProp = { key, values };
			properties.push(currentProp);
		}
	}

	for (const prop of properties) {
		const lower = prop.key.toLowerCase();
		if (lower === 'tags' || lower === 'tag') {
			for (const v of prop.values) {
				for (const part of v.split(/[\s,]+/)) {
					const clean = normalizeTag(part);
					if (clean && !tags.includes(clean)) tags.push(clean);
				}
			}
		} else if (lower === 'aliases' || lower === 'alias') {
			for (const v of prop.values) {
				const clean = v.trim();
				if (clean && !aliases.includes(clean)) aliases.push(clean);
			}
		}
	}

	const rawFrontmatter = lines.slice(0, endIdx + 1).join('\n');
	let bodyStart = endIdx + 1;
	while (bodyStart < lines.length && lines[bodyStart].trim() === '') {
		bodyStart++;
	}
	return {
		properties,
		tags,
		aliases,
		body: lines.slice(bodyStart).join('\n'),
		rawFrontmatter
	};
}

/**
 * Generates a deterministic heading anchor slug compatible with Obsidian `[[#Heading]]` links.
 */
export function slugifyHeading(text: string): string {
	return text
		.replace(/<[^>]+>/g, '')
		.trim()
		.toLowerCase()
		.replace(/[^\p{L}\p{N}\s-]/gu, '')
		.replace(/\s+/g, '-')
		.replace(/-+/g, '-');
}

function parseEmbedSize(alias?: string): { width?: number; height?: number; label?: string } {
	if (!alias) return {};
	const trimmed = alias.trim();
	const wh = trimmed.match(/^(\d+)(?:x(\d+))?$/i);
	if (wh) {
		const width = Number(wh[1]);
		const height = wh[2] ? Number(wh[2]) : undefined;
		if (width > 0 && width <= 4096) {
			return { width, height: height && height > 0 && height <= 4096 ? height : undefined };
		}
	}
	return { label: trimmed };
}

function transformObsidianSyntax(markdown: string, ctx: ObsidianRenderContext): string {
	// Strip Obsidian comments %%...%% outside code blocks first.
	const withoutComments = markdown
		.split(CODE_SEGMENT_PATTERN)
		.map((seg, i) => (i % 2 === 1 ? seg : seg.replace(/%%[\s\S]*?%%/g, '')))
		.join('');

	return withoutComments
		.split(CODE_SEGMENT_PATTERN)
		.map((seg, i) => {
			if (i % 2 === 1) return seg;

			// 1. Wikilinks & embeds
			let out = seg.replace(WIKI_PATTERN, (_full, embedFlag: string | undefined, inner: string) => {
				const pipeIdx = inner.indexOf('|');
				const targetPart = pipeIdx >= 0 ? inner.slice(0, pipeIdx) : inner;
				const alias = pipeIdx >= 0 ? inner.slice(pipeIdx + 1).trim() : '';
				const hashIdx = targetPart.indexOf('#');
				const target = (hashIdx >= 0 ? targetPart.slice(0, hashIdx) : targetPart).trim();
				const subpath = (hashIdx >= 0 ? targetPart.slice(hashIdx + 1) : '').trim();

				// Same-note heading link: [[#Heading]]
				if (!target && subpath) {
					const label = alias || subpath;
					const slug = slugifyHeading(subpath);
					return `<a href="#${escapeAttr(slug)}" class="osl-wikilink" data-wikilink="" data-subpath="${escapeAttr(subpath)}">${escapeHtml(label)}</a>`;
				}

				const hit = resolveWikiTarget(target, ctx.entries, ctx.currentPath, ctx.aliases);

				if (embedFlag) {
					if (!hit) {
						return `<span class="wiki-embed-missing">${escapeHtml(alias || target)}</span>`;
					}
					const kind = classifyWikiFile(hit);
					const url = ctx.fileUrl(hit.path);
					const size = parseEmbedSize(alias);
					const alt = size.label || hit.name;

					if (kind === 'image') {
						const wAttr = size.width ? ` width="${size.width}"` : '';
						const hAttr = size.height ? ` height="${size.height}"` : '';
						return `<img class="wiki-embed-img" src="${escapeAttr(url)}" alt="${escapeAttr(alt)}"${wAttr}${hAttr} />`;
					}
					if (kind === 'audio') {
						return `<audio class="wiki-embed-audio" controls src="${escapeAttr(url)}"></audio>`;
					}
					if (kind === 'video') {
						return `<video class="wiki-embed-video" controls src="${escapeAttr(url)}"></video>`;
					}
					if (kind === 'markdown') {
						const label = size.label || (subpath ? `${target} › ${subpath}` : target);
						return `<div class="obs-transclude" data-embed-path="${escapeAttr(hit.path)}" data-embed-subpath="${escapeAttr(subpath)}"><a href="#wiki:${escapeAttr(encodeURIComponent(hit.path))}" class="obs-transclude-title" data-wikilink="${escapeAttr(hit.path)}" data-subpath="${escapeAttr(subpath)}">${escapeHtml(label)}</a></div>`;
					}
					return `<a href="#wiki:${escapeAttr(encodeURIComponent(hit.path))}" class="osl-wikilink" data-wikilink="${escapeAttr(hit.path)}" data-subpath="${escapeAttr(subpath)}">${escapeHtml(size.label || hit.name)}</a>`;
				}

				const label = alias || (subpath ? `${target} › ${subpath}` : target);
				const resolvedTarget = hit ? hit.path : target;
				const cls = hit ? 'osl-wikilink' : 'osl-wikilink is-unresolved';
				return `<a href="#wiki:${escapeAttr(encodeURIComponent(resolvedTarget))}" class="${cls}" data-wikilink="${escapeAttr(resolvedTarget)}" data-subpath="${escapeAttr(subpath)}">${escapeHtml(label)}</a>`;
			});

			// 2. Obsidian highlights ==text==
			out = out.replace(HIGHLIGHT_PATTERN, '<mark class="obs-mark">$1</mark>');

			// 3. Inline Obsidian tags (#tag, #nested/tag) — skip markdown headings, HTML entities, and pure hex colors
			out = out
				.split('\n')
				.map((line) => {
					if (/^\s{0,3}#{1,6}\s/.test(line)) return line;
					return line.replace(INLINE_TAG_PATTERN, (full, prefix: string, tag: string) => {
						// Ignore 3/6/8-digit hex color literals like #fff, #0056d2
						if (/^(?:[0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i.test(tag)) return full;
						// Ignore pure numbers like #123
						if (/^\d+$/.test(tag)) return full;
						return `${prefix}<a href="#tag:${escapeAttr(encodeURIComponent(tag))}" class="obs-tag" data-obs-tag="${escapeAttr(tag)}">#${escapeHtml(tag)}</a>`;
					});
				})
				.join('\n');

			return out;
		})
		.join('');
}

function isExternalOrSpecialHref(href: string): boolean {
	return /^(?:https?:|mailto:|tel:|obsidian:|data:|blob:|#|\/api\/)/i.test(href.trim());
}

function rewriteRelativeVaultLinks(html: string, ctx: ObsidianRenderContext): string {
	const getAttr = (attrs: string, name: string): string | undefined => {
		const m = attrs.match(new RegExp(`\\s${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, 'i'));
		return m ? (m[1] ?? m[2] ?? m[3]) : undefined;
	};

	const withImages = html.replace(/<img\b([^>]*)>/gi, (full, attrs: string) => {
		const src = getAttr(attrs, 'src');
		if (!src || isExternalOrSpecialHref(src)) return full;
		const hit = resolveWikiTarget(src.replace(/[?#].*$/, ''), ctx.entries, ctx.currentPath, ctx.aliases);
		if (!hit) return full;
		const alt = getAttr(attrs, 'alt') || hit.name;
		return `<img class="wiki-embed-img" src="${escapeAttr(ctx.fileUrl(hit.path))}" alt="${escapeAttr(alt)}" />`;
	});

	return withImages.replace(/<a\b([^>]*)>([\s\S]*?)<\/a>/gi, (full, attrs: string, inner: string) => {
		if (/\bdata-wikilink\b|\bdata-obs-tag\b/i.test(attrs)) return full;
		const href = getAttr(attrs, 'href');
		if (!href || isExternalOrSpecialHref(href)) return full;
		const hashIdx = href.indexOf('#');
		const rawPath = hashIdx >= 0 ? href.slice(0, hashIdx) : href;
		const subpath = hashIdx >= 0 ? href.slice(hashIdx + 1) : '';
		const hit = resolveWikiTarget(rawPath, ctx.entries, ctx.currentPath, ctx.aliases);
		if (!hit) return full;
		return `<a href="#wiki:${escapeAttr(encodeURIComponent(hit.path))}" class="osl-wikilink" data-wikilink="${escapeAttr(hit.path)}" data-subpath="${escapeAttr(subpath)}">${inner}</a>`;
	});
}

function transformCallouts(html: string): string {
	return html.replace(
		/<blockquote>\s*<p>\[!([a-zA-Z0-9_-]+)\]([+-])?(?:[ \t]+([^\n<]*))?(?:<br\s*\/?>|\n)?([\s\S]*?)<\/p>([\s\S]*?)<\/blockquote>/gi,
		(_full, rawType: string, fold: string | undefined, rawTitle: string | undefined, firstBody: string, rest: string) => {
			const type = rawType.toLowerCase();
			const tone = CALLOUT_TONE[type] || 'info';
			const title = (rawTitle?.trim() || (type.charAt(0).toUpperCase() + type.slice(1)));
			const bodyFirst = firstBody.trim() ? `<p>${firstBody.trim()}</p>` : '';
			const bodyHtml = `${bodyFirst}${rest.trim()}`;

			if (fold === '-' || fold === '+') {
				const openAttr = fold === '+' ? ' open' : '';
				return `<details class="obs-callout obs-callout-${escapeAttr(tone)}"${openAttr}><summary class="obs-callout-title">${escapeHtml(title)}</summary><div class="obs-callout-body">${bodyHtml}</div></details>`;
			}
			return `<div class="obs-callout obs-callout-${escapeAttr(tone)}"><div class="obs-callout-title">${escapeHtml(title)}</div>${bodyHtml ? `<div class="obs-callout-body">${bodyHtml}</div>` : ''}</div>`;
		}
	);
}

function decorateHeadingsAndTasks(html: string): string {
	const withHeadings = html.replace(/<(h[1-6])>([\s\S]*?)<\/\1>/gi, (_full, tag: string, inner: string) => {
		const slug = slugifyHeading(inner);
		return slug ? `<${tag} id="${escapeAttr(slug)}">${inner}</${tag}>` : `<${tag}>${inner}</${tag}>`;
	});

	return withHeadings.replace(/<input\b([^>]*type="checkbox"[^>]*)>/gi, (_full, attrs: string) => {
		const checked = /\bchecked\b/i.test(attrs) ? ' checked' : '';
		return `<input type="checkbox" class="obs-task-check"${checked} disabled />`;
	});
}

/**
 * Extracts a single heading section (for Obsidian `![[Note#Heading]]` transclusions).
 */
export function extractMarkdownSection(markdown: string, heading: string): string {
	const target = slugifyHeading(heading);
	if (!target) return parseFrontmatter(markdown).body;
	const lines = parseFrontmatter(markdown).body.replace(/\r\n/g, '\n').split('\n');
	let start = -1;
	let level = 0;
	for (let i = 0; i < lines.length; i++) {
		const m = lines[i].match(/^\s{0,3}(#{1,6})\s+(.+?)(?:\s+#+)?\s*$/);
		if (!m) continue;
		if (start === -1) {
			if (slugifyHeading(m[2]) === target) {
				start = i;
				level = m[1].length;
			}
		} else if (m[1].length <= level) {
			return lines.slice(start, i).join('\n').trim();
		}
	}
	return start === -1 ? '' : lines.slice(start).join('\n').trim();
}

/**
 * Renders full Obsidian-flavored Markdown (frontmatter stripped, callouts, wikilinks,
 * relative vault links/images, embeds with resize, highlights, comments, inline tags,
 * heading anchors, GFM tasks) into sanitized read-only HTML.
 */
export function renderObsidianMarkdown(markdown: string, ctx: ObsidianRenderContext): string {
	const { body } = parseFrontmatter(markdown);
	if (!body.trim()) return '';

	const transformed = transformObsidianSyntax(body, ctx);
	let html = marked.parse(transformed, { async: false, gfm: true, breaks: true }) as string;
	html = transformCallouts(html);
	html = rewriteRelativeVaultLinks(html, ctx);
	html = decorateHeadingsAndTasks(html);

	if (typeof window !== 'undefined' && typeof DOMPurify.sanitize === 'function') {
		return DOMPurify.sanitize(html, {
			ADD_TAGS: ['details', 'summary', 'mark', 'audio', 'video', 'source'],
			ADD_ATTR: [
				'id',
				'open',
				'controls',
				'width',
				'height',
				'checked',
				'disabled',
				'type',
				'data-wikilink',
				'data-subpath',
				'data-embed-path',
				'data-embed-subpath',
				'data-obs-tag'
			],
			FORBID_TAGS: ['script', 'style', 'iframe', 'object', 'embed', 'form'],
			FORBID_ATTR: ['onerror', 'onload', 'onclick', 'onmouseover', 'onfocus']
		});
	}
	return html
		.replace(/<script[\s\S]*?<\/script>/gi, '')
		.replace(/\son\w+="[^"]*"/gi, '')
		.replace(/javascript:/gi, '');
}

export interface ObsidianUriOptions {
	directory?: string;
	filePath?: string;
	/** Prefer `path=` (absolute local path) over `vault=&file=` when opening a file on desktop. */
	preferPath?: boolean;
}

/**
 * Builds an official Obsidian URI (`obsidian://open?...` or `obsidian://choose-vault`)
 * per https://help.obsidian.md/uri.
 *
 * - On desktop local nodes with a selected file, uses `path=<encoded absolute path>` so
 *   Obsidian resolves the most specific registered vault containing that file.
 * - On mobile or remote nodes with a selected file, uses `vault=<name>&file=<relPath>`.
 * - With a vault directory but no file, uses `vault=<name>` to open or focus the vault.
 * - Without a vault directory, falls back to `obsidian://choose-vault` to avoid a
 *   "Vault not found" error dialog.
 */
export function buildObsidianUri(options: ObsidianUriOptions = {}): string {
	const rawDir = (options.directory ?? '').trim();
	const rawFile = (options.filePath ?? '').trim().replace(/^[/\\]+/, '');
	const preferPath = options.preferPath ?? true;

	const isWindowsDir = rawDir.includes('\\') && !rawDir.includes('/');
	const cleanDir = rawDir.replace(/[/\\]+$/, '');
	const dirParts = cleanDir.split(/[/\\]+/).filter(Boolean);
	const vaultName = dirParts.at(-1) ?? '';

	if (cleanDir && rawFile && preferPath) {
		const sep = isWindowsDir ? '\\' : '/';
		const normalizedFile = isWindowsDir ? rawFile.replace(/\//g, '\\') : rawFile.replace(/\\/g, '/');
		const fullPath = `${cleanDir}${sep}${normalizedFile}`;
		return `obsidian://open?path=${encodeURIComponent(fullPath)}`;
	}

	if (vaultName && rawFile) {
		const normalizedFile = rawFile.replace(/\\/g, '/');
		return `obsidian://open?vault=${encodeURIComponent(vaultName)}&file=${encodeURIComponent(normalizedFile)}`;
	}

	if (vaultName) {
		return `obsidian://open?vault=${encodeURIComponent(vaultName)}`;
	}

	return 'obsidian://choose-vault';
}

/**
 * Parses an Obsidian JSON Canvas (`.canvas`) file into a safe structured representation.
 */
export function parseObsidianCanvas(raw: string): ObsidianCanvas | null {
	try {
		const parsed = JSON.parse(raw) as { nodes?: unknown[]; edges?: unknown[] };
		if (!parsed || typeof parsed !== 'object' || !Array.isArray(parsed.nodes)) return null;
		const nodes: ObsidianCanvasNode[] = parsed.nodes
			.filter((n): n is Record<string, unknown> => Boolean(n && typeof n === 'object'))
			.map((n, idx) => ({
				id: typeof n.id === 'string' ? n.id : String(idx),
				type: typeof n.type === 'string' ? n.type : 'text',
				text: typeof n.text === 'string' ? n.text : undefined,
				file: typeof n.file === 'string' ? n.file : undefined,
				subpath: typeof n.subpath === 'string' ? n.subpath : undefined,
				url: typeof n.url === 'string' ? n.url : undefined,
				label: typeof n.label === 'string' ? n.label : undefined,
				color: typeof n.color === 'string' ? n.color : undefined,
				x: typeof n.x === 'number' ? n.x : undefined,
				y: typeof n.y === 'number' ? n.y : undefined,
				width: typeof n.width === 'number' ? n.width : undefined,
				height: typeof n.height === 'number' ? n.height : undefined
			}));
		return {
			nodes,
			edgeCount: Array.isArray(parsed.edges) ? parsed.edges.length : 0
		};
	} catch {
		return null;
	}
}
