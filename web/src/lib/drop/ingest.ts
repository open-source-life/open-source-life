import type { StreamDefinition } from '../api/types';
import { getBehavior, initialStatus } from '../registry/stream';

export type DroppedKind = 'markdown' | 'text' | 'image' | 'audio' | 'video' | 'file';

export interface DroppedEntry {
	kind: DroppedKind;
	source: 'file' | 'text' | 'url';
	name: string;
	title: string;
	mime: string;
	size: number;
	file?: File;
	text?: string;
	url?: string;
}

export interface DropPayload {
	entries: DroppedEntry[];
}

export interface DropProgress {
	current: number;
	total: number;
	label: string;
	/** 0..1 overall completion fraction */
	fraction: number;
}

/**
 * Maximum text file size read inline into a Markdown body (1.5 MiB), staying
 * safely below the backend's 2 MiB JSON operation payload limit. Larger text
 * files are uploaded as binary media attachments instead.
 */
export const MAX_INLINE_TEXT_BYTES = 1_500_000;

const MARKDOWN_EXTS = new Set(['md', 'markdown', 'mdown', 'mkd', 'mdx']);

const TEXT_CODE_EXTS: Record<string, string> = {
	txt: '',
	text: '',
	log: '',
	json: 'json',
	jsonl: 'json',
	yaml: 'yaml',
	yml: 'yaml',
	toml: 'toml',
	ini: 'ini',
	cfg: 'ini',
	conf: '',
	csv: 'csv',
	tsv: 'tsv',
	xml: 'xml',
	html: 'html',
	htm: 'html',
	css: 'css',
	scss: 'scss',
	js: 'javascript',
	mjs: 'javascript',
	cjs: 'javascript',
	jsx: 'jsx',
	ts: 'typescript',
	mts: 'typescript',
	tsx: 'tsx',
	svelte: 'svelte',
	go: 'go',
	py: 'python',
	rb: 'ruby',
	rs: 'rust',
	sh: 'bash',
	bash: 'bash',
	zsh: 'zsh',
	sql: 'sql',
	c: 'c',
	h: 'c',
	cpp: 'cpp',
	java: 'java',
	kt: 'kotlin',
	swift: 'swift',
	diff: 'diff',
	patch: 'diff'
};

const MIME_BY_EXT: Record<string, string> = {
	md: 'text/markdown',
	markdown: 'text/markdown',
	mdx: 'text/markdown',
	txt: 'text/plain',
	csv: 'text/csv',
	json: 'application/json',
	yaml: 'application/yaml',
	yml: 'application/yaml',
	xml: 'application/xml',
	html: 'text/html',
	css: 'text/css',
	js: 'text/javascript',
	ts: 'text/typescript',
	png: 'image/png',
	jpg: 'image/jpeg',
	jpeg: 'image/jpeg',
	gif: 'image/gif',
	webp: 'image/webp',
	avif: 'image/avif',
	svg: 'image/svg+xml',
	heic: 'image/heic',
	mp3: 'audio/mpeg',
	wav: 'audio/wav',
	ogg: 'audio/ogg',
	m4a: 'audio/mp4',
	flac: 'audio/flac',
	mp4: 'video/mp4',
	webm: 'video/webm',
	mov: 'video/quicktime',
	pdf: 'application/pdf',
	xmind: 'application/vnd.xmind.workbook',
	concepts: 'application/vnd.tophatch.concepts',
	concept: 'application/vnd.tophatch.concepts',
	zip: 'application/zip'
};

export function fileExtension(name: string): string {
	const base = name.replace(/\\/g, '/').split('/').at(-1) || '';
	const dot = base.lastIndexOf('.');
	if (dot <= 0 || dot === base.length - 1) return '';
	return base.slice(dot + 1).toLowerCase();
}

export function guessMimeFromFilename(name: string): string {
	const ext = fileExtension(name);
	if (ext && MIME_BY_EXT[ext]) return MIME_BY_EXT[ext];
	if (ext && Object.prototype.hasOwnProperty.call(TEXT_CODE_EXTS, ext)) {
		return 'text/plain';
	}
	return 'application/octet-stream';
}

export function codeFenceLangForFilename(name: string): string {
	const ext = fileExtension(name);
	return ext ? (TEXT_CODE_EXTS[ext] ?? '') : '';
}

export function classifyFile(file: Pick<File, 'name' | 'type' | 'size'>): DroppedKind {
	const ext = fileExtension(file.name);
	const mime = (file.type || guessMimeFromFilename(file.name)).toLowerCase().split(';')[0].trim();

	if (file.size <= MAX_INLINE_TEXT_BYTES) {
		if (MARKDOWN_EXTS.has(ext) || mime === 'text/markdown' || mime === 'text/x-markdown') {
			return 'markdown';
		}
		if (
			Object.prototype.hasOwnProperty.call(TEXT_CODE_EXTS, ext) ||
			mime.startsWith('text/') ||
			mime === 'application/json' ||
			mime === 'application/xml' ||
			mime === 'application/yaml' ||
			mime === 'application/x-yaml'
		) {
			return 'text';
		}
	}

	if (mime.startsWith('image/')) return 'image';
	if (mime.startsWith('audio/')) return 'audio';
	if (mime.startsWith('video/')) return 'video';
	return 'file';
}

export function deriveTitleFromFilename(name: string, fallback = 'Untitled'): string {
	const base = name.replace(/\\/g, '/').split('/').at(-1)?.trim() || '';
	if (!base) return fallback;
	const dot = base.lastIndexOf('.');
	const stem = dot > 0 ? base.slice(0, dot).trim() : base;
	return (stem || base).slice(0, 120);
}

export function deriveTitleFromText(text: string, fallback = 'Untitled'): string {
	const lines = text.split(/\r?\n/);
	for (const raw of lines) {
		const cleaned = raw
			.replace(/^#{1,6}\s+/, '')
			.replace(/^[-*+]\s+\[[ xX]\]\s+/, '')
			.replace(/^[-*+>]\s+/, '')
			.trim();
		if (cleaned) {
			return cleaned.length > 100 ? `${cleaned.slice(0, 99).trimEnd()}…` : cleaned;
		}
	}
	return fallback;
}

export function deriveTitleFromUrl(rawUrl: string): string {
	try {
		const u = new URL(rawUrl);
		const segs = u.pathname.split('/').filter(Boolean);
		const last = segs.at(-1);
		if (last) {
			try {
				return `${u.hostname} — ${decodeURIComponent(last)}`.slice(0, 120);
			} catch {
				return `${u.hostname} — ${last}`.slice(0, 120);
			}
		}
		return u.hostname;
	} catch {
		return rawUrl.slice(0, 100);
	}
}

export function hasDroppableContent(dt: DataTransfer | null | undefined): boolean {
	if (!dt) return false;
	if (dt.files && dt.files.length > 0) return true;
	const types = Array.from(dt.types || []);
	return types.some(
		(t) => t === 'Files' || t === 'text/plain' || t === 'text/uri-list' || t === 'text/markdown'
	);
}

async function readFileText(file: File): Promise<string> {
	if (typeof file.text === 'function') {
		return file.text();
	}
	return new Promise<string>((resolve, reject) => {
		const reader = new FileReader();
		reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
		reader.onerror = () => reject(reader.error || new Error('Failed to read file'));
		reader.readAsText(file);
	});
}

export async function extractFromFiles(files: FileList | File[]): Promise<DropPayload> {
	const list = Array.from(files || []);
	const entries: DroppedEntry[] = [];

	for (const file of list) {
		const kind = classifyFile(file);
		const mime = file.type || guessMimeFromFilename(file.name);
		const name = file.name || 'untitled';

		if (kind === 'markdown' || kind === 'text') {
			const text = await readFileText(file);
			const isGenericName = /^untitled(\.[^.]+)?$/i.test(name);
			const title = isGenericName
				? deriveTitleFromText(text, deriveTitleFromFilename(name))
				: deriveTitleFromFilename(name);
			entries.push({
				kind,
				source: 'file',
				name,
				title,
				mime,
				size: file.size,
				file,
				text
			});
		} else {
			entries.push({
				kind,
				source: 'file',
				name,
				title: deriveTitleFromFilename(name, name),
				mime,
				size: file.size,
				file
			});
		}
	}

	return { entries };
}

function parseUriList(raw: string): string[] {
	return raw
		.split(/\r?\n/)
		.map((l) => l.trim())
		.filter((l) => l && !l.startsWith('#') && /^https?:\/\//i.test(l));
}

export async function extractFromDataTransfer(
	dt: DataTransfer | null | undefined
): Promise<DropPayload> {
	if (!dt) return { entries: [] };

	// 1. Prefer dropped files (including .md, .txt, images, audio, video, PDFs, etc.)
	if (dt.files && dt.files.length > 0) {
		return extractFromFiles(dt.files);
	}

	// Some browsers expose files via DataTransferItemList even when dt.files is empty
	if (dt.items && dt.items.length > 0) {
		const itemFiles: File[] = [];
		for (const item of Array.from(dt.items)) {
			if (item.kind === 'file') {
				const f = item.getAsFile();
				if (f) itemFiles.push(f);
			}
		}
		if (itemFiles.length > 0) {
			return extractFromFiles(itemFiles);
		}
	}

	// 2. Dropped URL(s)
	const uriListRaw = dt.getData('text/uri-list') || '';
	const urls = parseUriList(uriListRaw);
	const plainText = (dt.getData('text/markdown') || dt.getData('text/plain') || '').trim();

	if (urls.length > 0) {
		const entries: DroppedEntry[] = urls.map((url) => {
			const usePlainLabel = urls.length === 1 && plainText && plainText !== url && !plainText.includes('\n');
			const title = usePlainLabel ? plainText.slice(0, 120) : deriveTitleFromUrl(url);
			return {
				kind: 'text',
				source: 'url',
				name: title,
				title,
				mime: 'text/uri-list',
				size: url.length,
				text: url,
				url
			};
		});
		return { entries };
	}

	// 3. Dropped plain text or markdown snippet (including a single pasted/dragged URL)
	if (plainText) {
		const isSingleUrl = /^https?:\/\/\S+$/i.test(plainText);
		if (isSingleUrl) {
			const title = deriveTitleFromUrl(plainText);
			return {
				entries: [
					{
						kind: 'text',
						source: 'url',
						name: title,
						title,
						mime: 'text/uri-list',
						size: plainText.length,
						text: plainText,
						url: plainText
					}
				]
			};
		}

		const looksMarkdown = /(^|\n)\s*(#{1,6}\s|[-*+]\s|```|>\s|\[[^\]]+\]\([^)]+\))/m.test(plainText);
		const title = deriveTitleFromText(plainText);
		return {
			entries: [
				{
					kind: looksMarkdown ? 'markdown' : 'text',
					source: 'text',
					name: title,
					title,
					mime: looksMarkdown ? 'text/markdown' : 'text/plain',
					size: new TextEncoder().encode(plainText).byteLength,
					text: plainText
				}
			]
		};
	}

	return { entries: [] };
}

/**
 * Extracts dropped/pasted files from a clipboard event.
 * By default (`filesOnly: true`), plain text pastes return `null` so editors/inputs
 * handle standard text pasting natively without interference.
 */
export async function extractFromClipboard(
	dt: DataTransfer | null | undefined,
	options: { filesOnly?: boolean } = { filesOnly: true }
): Promise<DropPayload | null> {
	if (!dt) return null;
	if (dt.files && dt.files.length > 0) {
		return extractFromFiles(dt.files);
	}
	if (dt.items && dt.items.length > 0) {
		const files: File[] = [];
		for (const item of Array.from(dt.items)) {
			if (item.kind === 'file') {
				const f = item.getAsFile();
				if (f) files.push(f);
			}
		}
		if (files.length > 0) {
			return extractFromFiles(files);
		}
	}
	if (options.filesOnly !== false) {
		return null;
	}
	const payload = await extractFromDataTransfer(dt);
	return payload.entries.length > 0 ? payload : null;
}

function escapeMarkdownLabel(label: string): string {
	return label.replace(/([[\]])/g, '\\$1');
}

export interface UploadedWikiLink {
	url: string;
	name?: string;
	mime?: string;
}

/**
 * Converts a normalized DroppedEntry (and optional uploaded Wiki file)
 * into clean, literal Markdown suitable for an item body or editor insertion.
 */
export function formatEntryAsMarkdown(
	entry: DroppedEntry,
	uploaded?: UploadedWikiLink
): string {
	if (uploaded) {
		const label = escapeMarkdownLabel(uploaded.name || entry.name || 'file');
		if (entry.kind === 'image' || uploaded.mime?.startsWith('image/')) {
			return `![${label}](${uploaded.url})`;
		}
		return `[${label}](${uploaded.url})`;
	}

	if (entry.source === 'url' && entry.url) {
		if (entry.title && entry.title !== entry.url) {
			return `[${escapeMarkdownLabel(entry.title)}](${entry.url})`;
		}
		return entry.url;
	}

	const text = entry.text ?? '';
	if (entry.kind === 'text' && entry.source === 'file') {
		const lang = codeFenceLangForFilename(entry.name);
		if (lang) {
			const fence = text.includes('```') ? '~~~~' : '```';
			return `${fence}${lang}\n${text.replace(/\n$/, '')}\n${fence}`;
		}
	}

	return text;
}

/**
 * Builds valid initial structured fields for creating an item in any authored stream,
 * honoring stream definition required fields, status behavior, and schedule defaults.
 */
export function buildDefaultItemFields(
	def: StreamDefinition,
	title?: string,
	overrides?: Record<string, unknown>
): Record<string, unknown> {
	const titleFieldPath = def.display?.title_field || 'title';
	const statusBehavior = getBehavior(def, 'status');
	const fallbackTitle = `Untitled ${def.label.replace(/s$/, '')}`;

	const fields: Record<string, unknown> = {
		[titleFieldPath]: overrides?.[titleFieldPath] !== undefined ? overrides[titleFieldPath] : (title || '').trim() || fallbackTitle,
		...(overrides || {})
	};

	for (const f of def.fields || []) {
		if (fields[f.path] !== undefined) continue;
		if (f.path === statusBehavior?.field) {
			fields[f.path] = initialStatus(def) || f.enum?.[0] || '';
		} else if (f.required && f.enum?.length) {
			fields[f.path] = f.enum[0];
		} else if (f.required && f.type === 'object' && f.path === 'schedule') {
			fields[f.path] = {
				frequency: 'daily',
				timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
			};
		} else if (f.required && f.type === 'datetime') {
			fields[f.path] = new Date().toISOString();
		} else if (f.required && f.type === 'string') {
			fields[f.path] = '';
		}
	}

	return fields;
}
