import type { WikiEntry } from '../api/types';

export interface WikiTreeNode {
	path: string;
	name: string;
	isDir: boolean;
	entry?: WikiEntry;
	children: WikiTreeNode[];
}

export type WikiFileKind =
	| 'markdown'
	| 'base'
	| 'canvas'
	| 'xmind'
	| 'concepts'
	| 'text'
	| 'image'
	| 'audio'
	| 'video'
	| 'pdf'
	| 'binary';

const TEXT_EXTS = new Set([
	'txt', 'log', 'csv', 'tsv', 'json', 'jsonl', 'yaml', 'yml', 'toml', 'ini', 'cfg', 'conf',
	'base', 'xml', 'html', 'htm', 'css', 'scss', 'js', 'mjs', 'cjs', 'ts', 'tsx', 'jsx', 'svelte',
	'go', 'py', 'rb', 'rs', 'sh', 'bash', 'zsh', 'sql', 'c', 'h', 'cpp', 'java', 'kt', 'swift'
]);

const MD_EXTS = new Set(['md', 'markdown', 'mdown', 'mkd', 'mdx']);
const IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg', 'avif', 'bmp', 'heic']);
const AUDIO_EXTS = new Set(['mp3', 'wav', 'm4a', 'ogg', 'oga', 'opus', 'flac']);
const VIDEO_EXTS = new Set(['mp4', 'm4v', 'mov', 'webm', 'mkv', 'ogv', '3gp']);

export function fileExtension(name: string): string {
	const dot = name.lastIndexOf('.');
	return dot > 0 ? name.slice(dot + 1).toLowerCase() : '';
}

export function classifyWikiFile(entry: Pick<WikiEntry, 'name' | 'mime'>): WikiFileKind {
	const name = entry.name || '';
	const ext = fileExtension(name);
	const mime = (entry.mime || '').toLowerCase().split(';')[0].trim();

	if (ext === 'base') return 'base';
	if (ext === 'canvas') return 'canvas';
	if (ext === 'xmind' || mime === 'application/vnd.xmind.workbook' || mime === 'application/x-xmind') return 'xmind';
	if (ext === 'concepts' || ext === 'concept' || mime === 'application/vnd.tophatch.concepts' || mime === 'application/x-concepts') return 'concepts';
	if (MD_EXTS.has(ext) || mime === 'text/markdown' || mime === 'text/x-markdown') return 'markdown';
	if (mime.startsWith('image/') || IMAGE_EXTS.has(ext)) return 'image';
	if (mime.startsWith('audio/') || AUDIO_EXTS.has(ext)) return 'audio';
	if (mime.startsWith('video/') || VIDEO_EXTS.has(ext)) return 'video';
	if (mime === 'application/pdf' || ext === 'pdf') return 'pdf';
	if (TEXT_EXTS.has(ext) || mime.startsWith('text/') || mime === 'application/json') return 'text';
	return 'binary';
}

/**
 * Obsidian-style display name: hides `.md` / `.canvas` suffix for clean note/canvas titles,
 * while preserving filenames for attachments and code files.
 */
export function displayWikiName(entry: Pick<WikiEntry, 'name' | 'mime'>): string {
	const name = entry.name || '';
	if (/\.md$/i.test(name)) return name.slice(0, -3);
	if (/\.canvas$/i.test(name)) return name.slice(0, -7);
	if (/\.base$/i.test(name)) return name.slice(0, -5);
	if (/\.xmind$/i.test(name)) return name.slice(0, -6);
	if (/\.concepts$/i.test(name)) return name.slice(0, -9);
	if (/\.concept$/i.test(name)) return name.slice(0, -8);
	return name;
}

/**
 * Short uppercase badge for non-markdown files (Obsidian explorer style).
 */
export function fileExtensionBadge(entry?: Pick<WikiEntry, 'name' | 'mime'>): string {
	if (!entry) return '';
	const ext = fileExtension(entry.name || '');
	if (!ext || ext === 'md') return '';
	return ext.length <= 8 ? ext.toUpperCase() : ext.slice(0, 8).toUpperCase();
}

export function buildWikiTree(entries: WikiEntry[], filter = ''): WikiTreeNode[] {
	const query = filter.trim().toLowerCase();
	const filtered = query
		? entries.filter((e) => !e.is_dir && e.path.toLowerCase().includes(query))
		: entries;

	const root: WikiTreeNode = { path: '', name: '', isDir: true, children: [] };
	const byPath = new Map<string, WikiTreeNode>([['', root]]);

	const ensureFolder = (dirPath: string, entry?: WikiEntry): WikiTreeNode => {
		const existing = byPath.get(dirPath);
		if (existing) {
			if (entry && !existing.entry) existing.entry = entry;
			return existing;
		}
		const slash = dirPath.lastIndexOf('/');
		const parentPath = slash > 0 ? dirPath.slice(0, slash) : '';
		const name = slash > 0 ? dirPath.slice(slash + 1) : dirPath;
		const parent = ensureFolder(parentPath);
		const node: WikiTreeNode = { path: dirPath, name, isDir: true, entry, children: [] };
		parent.children.push(node);
		byPath.set(dirPath, node);
		return node;
	};

	for (const entry of filtered) {
		if (entry.is_dir) {
			ensureFolder(entry.path, entry);
			continue;
		}
		const slash = entry.path.lastIndexOf('/');
		const parentPath = slash > 0 ? entry.path.slice(0, slash) : '';
		const parent = ensureFolder(parentPath);
		const node: WikiTreeNode = {
			path: entry.path,
			name: entry.name,
			isDir: false,
			entry,
			children: []
		};
		parent.children.push(node);
		byPath.set(entry.path, node);
	}

	const sortNodes = (nodes: WikiTreeNode[]) => {
		nodes.sort((a, b) => {
			if (a.isDir !== b.isDir) return a.isDir ? -1 : 1;
			return a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true });
		});
		for (const n of nodes) {
			if (n.children.length > 0) sortNodes(n.children);
		}
	};
	sortNodes(root.children);
	return root.children;
}

function normalizeRelativeVaultPath(target: string, currentPath?: string): string {
	const raw = target.replace(/\\/g, '/').trim();
	if (!raw) return '';
	if (raw.startsWith('/')) return raw.replace(/^\/+/, '');
	if (!currentPath || (!raw.startsWith('./') && !raw.startsWith('../'))) {
		return raw;
	}
	const slash = currentPath.lastIndexOf('/');
	const baseParts = slash > 0 ? currentPath.slice(0, slash).split('/') : [];
	for (const part of raw.split('/')) {
		if (!part || part === '.') continue;
		if (part === '..') baseParts.pop();
		else baseParts.push(part);
	}
	return baseParts.join('/');
}

/**
 * Resolves an Obsidian-style [[wikilink]], relative path, or alias against the files in the vault.
 */
export function resolveWikiTarget(
	target: string,
	entries: WikiEntry[],
	currentPath?: string,
	aliases?: ReadonlyMap<string, string>
): WikiEntry | undefined {
	let clean = target.trim().replace(/\\/g, '/');
	try {
		if (clean.includes('%')) clean = decodeURIComponent(clean);
	} catch {
		// Keep literal spelling when percent-encoding is malformed.
	}
	if (!clean) return undefined;

	const files = entries.filter((e) => !e.is_dir);
	const findExact = (candidate: string): WikiEntry | undefined => {
		const lower = candidate.replace(/^\/+/, '').toLowerCase();
		if (!lower) return undefined;
		const lowerMd = lower.endsWith('.md') ? lower : `${lower}.md`;
		return files.find((f) => f.path.toLowerCase() === lower || f.path.toLowerCase() === lowerMd);
	};

	// 1. Relative to current note's folder (e.g. ./pic.png, ../Other.md, or sibling file)
	if (currentPath) {
		const normalizedRel = normalizeRelativeVaultPath(clean, currentPath);
		const relHit = findExact(normalizedRel);
		if (relHit) return relHit;
		if (!clean.startsWith('/') && !clean.startsWith('./') && !clean.startsWith('../')) {
			const slash = currentPath.lastIndexOf('/');
			if (slash > 0) {
				const siblingHit = findExact(`${currentPath.slice(0, slash)}/${clean}`);
				if (siblingHit) return siblingHit;
			}
		}
	}

	// 2. Exact vault-root path
	const rootHit = findExact(clean);
	if (rootHit) return rootHit;

	// 3. Basename / stem match anywhere in the vault (Obsidian shortest-path resolution)
	const lower = clean.replace(/^\/+/, '').toLowerCase();
	const lowerMd = lower.endsWith('.md') ? lower : `${lower}.md`;
	const nameHit =
		files.find((f) => f.name.toLowerCase() === lower || f.name.toLowerCase() === lowerMd) ||
		files.find((f) => f.name.replace(/\.md$/i, '').toLowerCase() === lower);
	if (nameHit) return nameHit;

	// 4. Frontmatter alias match
	if (aliases) {
		const aliasPath = aliases.get(lower);
		if (aliasPath) {
			return files.find((f) => f.path === aliasPath);
		}
	}
	return undefined;
}

export function formatBytes(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
	return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function toLocalDateTimeInput(iso?: string): string {
	if (!iso) return '';
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return '';
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** Single Obsidian vault folder for all fast-created notes, recordings, and quick uploads. */
export const WIKI_INBOX_DIR = 'Inbox';

/** Canonical Obsidian vault folder for binary attachments pasted/dropped into Markdown editors. */
export const WIKI_ATTACHMENTS_DIR = 'Attachments';

/**
 * Formats a local timestamp as a universal, cross-platform & Obsidian-safe filename stem:
 * `YYYY-MM-DD-HH-mm-ss` (e.g. `2026-12-28-23-35-27`).
 */
export function formatWikiTimestamp(date: Date | number | string = new Date()): string {
	const d = date instanceof Date ? date : new Date(date);
	const valid = Number.isNaN(d.getTime()) ? new Date() : d;
	const pad = (n: number) => String(n).padStart(2, '0');
	return `${valid.getFullYear()}-${pad(valid.getMonth() + 1)}-${pad(valid.getDate())}-${pad(valid.getHours())}-${pad(valid.getMinutes())}-${pad(valid.getSeconds())}`;
}
