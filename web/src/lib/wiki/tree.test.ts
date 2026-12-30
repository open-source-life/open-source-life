import { describe, expect, it } from 'vitest';
import type { WikiEntry } from '../api/types';
import {
	buildWikiTree,
	classifyWikiFile,
	displayWikiName,
	fileExtensionBadge,
	formatBytes,
	formatWikiTimestamp,
	resolveWikiTarget,
	WIKI_ATTACHMENTS_DIR,
	WIKI_INBOX_DIR
} from './tree';

const SAMPLE: WikiEntry[] = [
	{ path: 'notes', name: 'notes', is_dir: true, size: 0 },
	{ path: 'notes/idea.md', name: 'idea.md', is_dir: false, size: 120, mime: 'text/markdown' },
	{ path: 'media/voice.m4a', name: 'voice.m4a', is_dir: false, size: 2048, mime: 'audio/mp4' },
	{ path: 'README.md', name: 'README.md', is_dir: false, size: 64, mime: 'text/markdown' }
];

describe('wiki tree helpers', () => {
	it('builds nested Obsidian tree with folders before files', () => {
		const tree = buildWikiTree(SAMPLE);
		expect(tree.map((n) => n.name)).toEqual(['media', 'notes', 'README.md']);
		expect(tree[0].isDir).toBe(true);
		expect(tree[0].children.map((n) => n.name)).toEqual(['voice.m4a']);
		expect(tree[1].children.map((n) => n.name)).toEqual(['idea.md']);
	});

	it('filters files and keeps only matching branches', () => {
		const tree = buildWikiTree(SAMPLE, 'voice');
		expect(tree.map((n) => n.name)).toEqual(['media']);
		expect(tree[0].children.map((n) => n.name)).toEqual(['voice.m4a']);
	});

	it('resolves wikilinks by path, filename, or stem', () => {
		expect(resolveWikiTarget('idea', SAMPLE)?.path).toBe('notes/idea.md');
		expect(resolveWikiTarget('notes/idea.md', SAMPLE)?.path).toBe('notes/idea.md');
		expect(resolveWikiTarget('voice.m4a', SAMPLE)?.path).toBe('media/voice.m4a');
		expect(resolveWikiTarget('missing', SAMPLE)).toBeUndefined();
	});

	it('classifies markdown, canvas, audio, video, image, pdf, and text files', () => {
		expect(classifyWikiFile({ name: 'a.md', mime: 'text/markdown' })).toBe('markdown');
		expect(classifyWikiFile({ name: 'board.canvas', mime: 'application/json' })).toBe('canvas');
		expect(classifyWikiFile({ name: 'a.mp3', mime: 'audio/mpeg' })).toBe('audio');
		expect(classifyWikiFile({ name: 'a.mp4', mime: 'video/mp4' })).toBe('video');
		expect(classifyWikiFile({ name: 'a.png', mime: 'image/png' })).toBe('image');
		expect(classifyWikiFile({ name: 'a.pdf', mime: 'application/pdf' })).toBe('pdf');
		expect(classifyWikiFile({ name: 'a.base', mime: 'text/plain' })).toBe('base');
		expect(classifyWikiFile({ name: 'roadmap.xmind', mime: 'application/vnd.xmind.workbook' })).toBe('xmind');
		expect(classifyWikiFile({ name: 'sketch.concepts', mime: 'application/vnd.tophatch.concepts' })).toBe('concepts');
		expect(classifyWikiFile({ name: 'ipad.concept', mime: 'application/octet-stream' })).toBe('concepts');
		expect(classifyWikiFile({ name: 'a.ts', mime: 'text/plain' })).toBe('text');
		expect(classifyWikiFile({ name: 'a.bin', mime: 'application/octet-stream' })).toBe('binary');
	});

	it('formats Obsidian display names and non-markdown extension badges', () => {
		expect(displayWikiName({ name: 'Daily Note.md' })).toBe('Daily Note');
		expect(displayWikiName({ name: 'Architecture.canvas' })).toBe('Architecture');
		expect(displayWikiName({ name: 'Roadmap.xmind' })).toBe('Roadmap');
		expect(displayWikiName({ name: 'Sketch.concepts' })).toBe('Sketch');
		expect(displayWikiName({ name: 'Pad.concept' })).toBe('Pad');
		expect(displayWikiName({ name: 'memo.m4a' })).toBe('memo.m4a');
		expect(fileExtensionBadge({ name: 'Daily Note.md' })).toBe('');
		expect(fileExtensionBadge({ name: 'Architecture.canvas' })).toBe('CANVAS');
		expect(fileExtensionBadge({ name: 'Roadmap.xmind' })).toBe('XMIND');
		expect(fileExtensionBadge({ name: 'Sketch.concepts' })).toBe('CONCEPTS');
		expect(fileExtensionBadge({ name: 'spec.pdf' })).toBe('PDF');
	});

	it('resolves relative paths and aliases like Obsidian', () => {
		const aliases = new Map([['daily idea', 'notes/idea.md']]);
		expect(resolveWikiTarget('../media/voice.m4a', SAMPLE, 'notes/idea.md')?.path).toBe('media/voice.m4a');
		expect(resolveWikiTarget('Daily Idea', SAMPLE, 'README.md', aliases)?.path).toBe('notes/idea.md');
	});

	it('formats byte sizes cleanly', () => {
		expect(formatBytes(512)).toBe('512 B');
		expect(formatBytes(2048)).toBe('2.0 KB');
		expect(formatBytes(3 * 1024 * 1024)).toBe('3.0 MB');
	});

	it('defines organized Obsidian folders and formats cross-platform YYYY-MM-DD-HH-mm-ss timestamps', () => {
		expect(WIKI_INBOX_DIR).toBe('Inbox');
		expect(WIKI_ATTACHMENTS_DIR).toBe('Attachments');
		expect(formatWikiTimestamp(new Date(2026, 11, 28, 9, 5, 3))).toBe('2026-12-28-09-05-03');
		expect(formatWikiTimestamp(new Date(2026, 0, 2, 23, 45, 59))).toBe('2026-01-02-23-45-59');
	});
});
