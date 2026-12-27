import type { AuthoredItem, MediaAttachment, StreamDefinition } from './api/types';
import { formatBytes, formatExactTimestamp } from './registry/formatting';
import { stripDuplicateLeadingHeading } from './registry/markdown';
import { extractItemTitle } from './registry/stream';

export type PreviewMediaKind = 'image' | 'video' | 'audio' | 'file';

export interface ItemMediaPreview {
	attachment: MediaAttachment;
	kind: PreviewMediaKind;
	url: string;
	available: boolean;
	sizeLabel: string;
	extraCount: number;
}

export interface ItemPreview {
	rawTitle: string;
	displayTitle: string;
	excerpt: string;
	timestamp: string | null;
	media: ItemMediaPreview | null;
}

const AUTO_MEDIA_TITLE = /^(video|audio)\s*·\s*(.+)$/i;
const MAX_EXCERPT_LEN = 150;

export function classifyMediaAttachment(media: MediaAttachment): PreviewMediaKind {
	const mime = (media.mime || '').toLowerCase();
	if (mime.startsWith('image/')) return 'image';
	if (mime.startsWith('video/')) return 'video';
	if (mime.startsWith('audio/')) return 'audio';
	return 'file';
}

const MEDIA_PRIORITY: Record<PreviewMediaKind, number> = {
	image: 0,
	video: 1,
	audio: 2,
	file: 3
};

export function selectPrimaryMedia(
	_item: AuthoredItem,
	_mediaUrl?: (id: string) => string
): ItemMediaPreview | null {
	return null;
}

function cleanPlainText(markdown: string, title: string): string {
	if (!markdown) return '';
	const withoutHeading = stripDuplicateLeadingHeading(markdown, title);
	if (!withoutHeading.trim()) return '';

	const text = withoutHeading
		// Strip fenced code delimiters but keep inner lines readable
		.replace(/```[^\n]*\n?/g, '')
		.replace(/~~~~[^\n]*\n?/g, '')
		// Strip embedded/linked internal media references so raw filenames don't leak as prose
		.replace(/!?\[[^\]]*\]\(\/api\/v1\/media\/[^)\s]+(?:\s+"[^"]*")?\)/g, '')
		// Strip standalone /api/v1/media/... URLs
		.replace(/\/api\/v1\/media\/[^\s)]+/g, '')
		// Unwrap markdown images and links to readable labels
		.replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
		.replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
		// Unwrap wikilinks
		.replace(/!?\[\[([^\]|]+)\|([^\]]+)\]\]/g, '$2')
		.replace(/!?\[\[([^\]]+)\]\]/g, '$1')
		// Strip HTML tags
		.replace(/<[^>]+>/g, ' ')
		// Strip heading, blockquote, and list markers per line
		.replace(/^[ \t]*#{1,6}[ \t]+/gm, '')
		.replace(/^[ \t]*>[ \t]?/gm, '')
		.replace(/^[ \t]*[-*+][ \t]+\[[ xX]\][ \t]+/gm, '')
		.replace(/^[ \t]*[-*+][ \t]+/gm, '')
		.replace(/^[ \t]*\d+\.[ \t]+/gm, '')
		// Strip inline emphasis and code ticks
		.replace(/[*_`~]+/g, '')
		// Collapse whitespace
		.replace(/\s+/g, ' ')
		.trim();

	if (!text) return '';
	if (text.toLowerCase() === title.trim().toLowerCase()) return '';
	if (text.length > MAX_EXCERPT_LEN) {
		return `${text.slice(0, MAX_EXCERPT_LEN - 1).trimEnd()}…`;
	}
	return text;
}

function stringField(item: AuthoredItem, key: string): string {
	const value = item.fields?.[key];
	return typeof value === 'string' ? value.trim() : '';
}

function formatScheduleSummary(schedule: unknown): string {
	if (!schedule || typeof schedule !== 'object' || Array.isArray(schedule)) return '';
	const obj = schedule as Record<string, unknown>;
	const freq = typeof obj.frequency === 'string' ? obj.frequency.trim().toLowerCase() : '';
	if (!freq) return '';
	if (freq === 'daily') return 'Every day';
	if (freq === 'weekly') return 'Weekly';
	if (freq === 'monthly') return 'Monthly';
	return freq.charAt(0).toUpperCase() + freq.slice(1);
}

function extractStructuredExcerpt(item: AuthoredItem, title: string): string {
	const action = stringField(item, 'action');
	const metric = stringField(item, 'metric');
	if (action || metric) {
		return [action, metric].filter(Boolean).join(' · ');
	}

	const kind = stringField(item, 'kind');
	const schedule = formatScheduleSummary(item.fields?.schedule);
	if (kind || schedule) {
		const prettyKind = kind ? kind.charAt(0).toUpperCase() + kind.slice(1) : '';
		return [prettyKind, schedule].filter(Boolean).join(' · ');
	}

	const summary = stringField(item, 'summary') || stringField(item, 'description');
	if (summary && summary.toLowerCase() !== title.trim().toLowerCase()) {
		return summary.length > MAX_EXCERPT_LEN ? `${summary.slice(0, MAX_EXCERPT_LEN - 1).trimEnd()}…` : summary;
	}
	return '';
}

function knownIso(iso: string | null | undefined): string | null {
	if (!iso) return null;
	const ms = Date.parse(iso);
	return Number.isFinite(ms) ? iso : null;
}

/**
 * Extracts a deduplicated title, media preview, plain-text/field excerpt, and
 * non-redundant timestamp for Wiki base and collection cards.
 */
export function buildItemPreview(
	item: AuthoredItem,
	stream: StreamDefinition | undefined,
	options?: {
		mediaUrl?: (id: string) => string;
		referenceDate?: Date;
	}
): ItemPreview {
	const rawTitle = extractItemTitle(item, stream);
	const media = selectPrimaryMedia(item, options?.mediaUrl);
	const updatedIso = knownIso(item.updated_at);
	const formattedUpdated = updatedIso
		? formatExactTimestamp(updatedIso, undefined, options?.referenceDate)
		: null;

	let displayTitle = rawTitle;
	let timestamp = formattedUpdated;

	const autoMatch = rawTitle.match(AUTO_MEDIA_TITLE);
	if (autoMatch) {
		const prefix = autoMatch[1].toLowerCase();
		const dateText = autoMatch[2].trim();
		const parsedDateMs = Date.parse(dateText);
		const matchingMedia = (prefix === 'video' && media?.kind === 'video') || (prefix === 'audio' && media?.kind === 'audio');
		if (Number.isFinite(parsedDateMs)) {
			const cleanDate = formatExactTimestamp(new Date(parsedDateMs).toISOString(), undefined, options?.referenceDate);
			// When a video/audio preview frame is already rendered, omit the redundant "Video · " prefix;
			// either way, never repeat the timestamp a second time in the footer.
			displayTitle = matchingMedia ? cleanDate : `${prefix === 'video' ? 'Video' : 'Audio'} · ${cleanDate}`;
			timestamp = null;
		} else if (matchingMedia) {
			displayTitle = dateText || rawTitle;
			timestamp = null;
		}
	}

	const bodyExcerpt = cleanPlainText(item.body || '', rawTitle);
	const excerpt = bodyExcerpt || extractStructuredExcerpt(item, rawTitle);

	return {
		rawTitle,
		displayTitle,
		excerpt,
		timestamp,
		media
	};
}
