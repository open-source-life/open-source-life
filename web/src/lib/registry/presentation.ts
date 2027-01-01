import type { StreamDefinition, TimelineRecord } from '../api/types';
import {
	currencyText,
	displayAmounts,
	displayUnit,
	formatTransactionPrimary
} from './currency';
import { stripDuplicateLeadingHeading } from './markdown';
import { formatCompactDuration, formatTimerClock } from '../time-tracking';

export type PresentationKind =
	| 'text'
	| 'message'
	| 'task'
	| 'event'
	| 'transaction'
	| 'location'
	| 'music'
	| 'activity'
	| 'measurement'
	| 'purchase'
	| 'web'
	| 'code'
	| 'person'
	| 'file';

export interface PreviewProfile {
	id?: string;
	name: string;
	artwork?: string;
	initials?: string;
}

export interface RecordPreview {
	artwork?: string;
	favicon?: string;
	url?: string;
	status?: string;
	initials?: string;
	domain?: string;
	profiles?: PreviewProfile[];
	accuracy?: number;
	approximate?: boolean;
	chips?: Array<{ label: string; value: string }>;
}

export interface MoneyValue {
	amount: number;
	currency: string;
}

export interface RecordPresentation {
	kind: PresentationKind;
	primary: string;
	secondary?: string;
	flow?: 'in' | 'out' | 'neutral';
	money?: MoneyValue;
	status?: string;
	preview?: RecordPreview;
}

export const PRESENTATION_KINDS = new Set<PresentationKind>([
	'text',
	'message',
	'task',
	'event',
	'transaction',
	'location',
	'music',
	'activity',
	'measurement',
	'purchase',
	'web',
	'code',
	'person',
	'file'
]);

export function safeWebUrl(value: unknown): string | undefined {
	if (typeof value !== 'string') return undefined;
	try {
		const url = new URL(value);
		if ((url.protocol === 'https:' || url.protocol === 'http:') && !url.username && !url.password) {
			return url.href;
		}
	} catch {
		// Invalid URL
	}
	return undefined;
}

export function profileInitials(name: string): string {
	return name
		.split(/\s+/)
		.filter(Boolean)
		.slice(0, 2)
		.map((word) => Array.from(word)[0])
		.join('')
		.toLocaleUpperCase();
}

function savedImage(value: unknown): string | undefined {
	if (Array.isArray(value)) {
		for (const item of value) {
			const found = savedImage(item);
			if (found) return found;
		}
		return undefined;
	}
	if (value && typeof value === 'object') {
		const obj = value as Record<string, unknown>;
		return savedImage(
			obj.url || obj.src || obj.publicUrl || obj.image_url || obj.image || obj.images || obj.photo
		);
	}
	return safeWebUrl(value);
}

function asObj(value: unknown): Record<string, unknown> {
	return value && typeof value === 'object' && !Array.isArray(value)
		? (value as Record<string, unknown>)
		: {};
}

function cleanText(value: unknown): string | undefined {
	if (typeof value !== 'string') return undefined;
	const collapsed = value.replace(/[ \t]{2,}/g, ' ').trim();
	return collapsed || undefined;
}

function finiteNumber(value: unknown): number | undefined {
	return typeof value === 'number' && Number.isFinite(value) ? value : undefined;
}

export function extractMoney(payload: Record<string, unknown>): MoneyValue | undefined {
	const m = asObj(payload.money);
	const amount = finiteNumber(m.amount);
	const currency = cleanText(m.currency);
	if (amount !== undefined && currency && /^[A-Z]{3}$/i.test(currency)) {
		return { amount, currency: currency.toUpperCase() };
	}
	return undefined;
}

function inferFlow(money?: MoneyValue, primary?: string): 'in' | 'out' | 'neutral' | undefined {
	if (money) {
		return money.amount > 0 ? 'in' : money.amount < 0 ? 'out' : 'neutral';
	}
	const text = primary?.trim() || '';
	if (text.startsWith('+')) return 'in';
	if (text.startsWith('−') || text.startsWith('-')) return 'out';
	return undefined;
}

function cleanLocationName(value: string): string {
	return value.replace(/\s*·\s*-?\d+(?:\.\d+)?,\s*-?\d+(?:\.\d+)?$/, '').trim();
}

function fallbackTitleFromPayload(record: TimelineRecord, def?: StreamDefinition): string {
	const payload = record.payload || {};
	const fields = asObj(payload.fields);

	const titleField = def?.display?.title_field;
	if (titleField) {
		const v = payload[titleField] ?? fields[titleField];
		if (v != null && String(v).trim() !== '') return String(v).trim();
	}

	for (const candidate of ['title', 'name', 'summary', 'subject']) {
		const v = payload[candidate] ?? fields[candidate];
		if (typeof v === 'string' && v.trim()) {
			return v.trim().split('\n')[0].slice(0, 140);
		}
	}

	for (const candidate of ['text', 'body', 'message']) {
		const v = payload[candidate];
		if (typeof v === 'string' && v.trim()) {
			const first = v.replace(/^#+\s*/, '').trim().split('\n')[0];
			if (first) return first.slice(0, 140);
		}
	}

	const valField = def?.display?.value_field;
	if (valField) {
		const v = payload[valField];
		const rawUnit = typeof payload.unit === 'string' ? payload.unit : def?.unit || '';
		const unit = rawUnit ? displayUnit(rawUnit) : '';
		if (v === null) return 'Missing';
		if (v !== undefined) return unit ? `${v} ${unit}` : String(v);
	}

	const firstMediaName = cleanText(record.media?.[0]?.name);
	if (firstMediaName) return firstMediaName;

	return `${def?.label ?? record.stream_id} · ${record.id.slice(0, 8)}`;
}

function enrichPreviewFromOriginal(
	kind: PresentationKind,
	payload: Record<string, unknown>,
	basePreview?: RecordPreview
): RecordPreview | undefined {
	const preview: RecordPreview = basePreview ? { ...basePreview } : {};
	const original = asObj(payload.original);
	const origFields = asObj(original.fields);
	const data = asObj(origFields.source_json);

	if (kind === 'web') {
		if (!preview.url) preview.url = safeWebUrl(data.url ?? payload.url);
		if (preview.url && !preview.domain) {
			try {
				preview.domain = new URL(preview.url).hostname.replace(/^www\./, '');
			} catch {
				// ignore
			}
		}
		if (!preview.artwork) {
			preview.artwork = savedImage(data.thumbnail_url || data.thumbnail || data.image);
		}
		if (!preview.favicon) {
			preview.favicon = savedImage(data.favicon_url || data.favicon || data.icon_url);
		}
	}

	const acc = finiteNumber(payload.accuracy ?? data.acc ?? data.accuracy);
	if (preview.accuracy === undefined && acc !== undefined && acc >= 0) {
		preview.accuracy = acc;
	}

	if (Object.values(preview).some((v) => v !== undefined)) {
		return preview;
	}
	return undefined;
}

/**
 * Resolves the canonical, type-aware display presentation for any TimelineRecord
 * purely from generic payload.presentation, stream renderer hints, and standard fields.
 */
export function recordPresentation(
	record: TimelineRecord,
	def?: StreamDefinition,
	nowMs?: number
): RecordPresentation {
	const payload = record.payload || {};
	const fields = asObj(payload.fields);
	const money = extractMoney(payload);
	const rawPres = asObj(payload.presentation);

	// 1. Determine semantic kind from generic hints only
	let kind: PresentationKind = 'text';
	if (typeof rawPres.kind === 'string' && PRESENTATION_KINDS.has(rawPres.kind as PresentationKind)) {
		kind = rawPres.kind as PresentationKind;
	} else if (record.stream_id === 'geo' || def?.display?.renderer === 'location') {
		kind = 'location';
	} else if (def?.display?.renderer === 'metric') {
		kind = 'measurement';
	} else if ((payload.message && typeof payload.message === 'object') || payload.messageRole) {
		kind = 'message';
	} else if (money) {
		kind = 'transaction';
	} else if (record.stream_id === 'time_entries') {
		kind = 'activity';
	} else if (record.media?.length) {
		kind = 'file';
	}

	// 2. Extract status
	const rawStatus = cleanText(
		payload.status ?? fields.status ?? payload.result ?? asObj(rawPres.preview).status
	);
	const normalizedStatus =
		rawStatus && /^(completed|done)$/i.test(rawStatus)
			? 'completed'
			: rawStatus?.toLowerCase();

	// 3. Extract primary, secondary, and preview
	let primary = cleanText(rawPres.primary) || '';
	let secondary = cleanText(rawPres.secondary);
	let preview: RecordPreview | undefined =
		rawPres.preview && typeof rawPres.preview === 'object'
			? (rawPres.preview as RecordPreview)
			: undefined;

	if (record.stream_id === 'time_entries' && !rawPres.primary) {
		const desc = cleanText(payload.title ?? fields.title);
		const proj = cleanText(payload.project ?? fields.project);
		primary = desc || proj || 'Untitled timer';
		const parts: string[] = [];
		if (proj && proj.toLowerCase() !== primary.toLowerCase()) parts.push(proj);
		const startMs = Date.parse(record.event_time || String(fields.start_time || ''));
		const endRaw = record.end_time || (typeof fields.end_time === 'string' ? fields.end_time : '');
		const endMs = endRaw ? Date.parse(endRaw) : NaN;
		if (Number.isFinite(startMs) && Number.isFinite(endMs) && endMs >= startMs) {
			parts.push(formatCompactDuration(endMs - startMs));
		} else if (normalizedStatus === 'running' || !endRaw) {
			if (Number.isFinite(startMs)) {
				const elapsed = Math.max(0, (nowMs ?? Date.now()) - startMs);
				parts.push(`Running · ${formatTimerClock(elapsed)}`);
			} else {
				parts.push('Running');
			}
		}
		if (parts.length > 0) secondary = parts.join(' · ');
	}

	if (record.stream_id === 'mood' && !rawPres.primary) {
		const moodTitle = cleanText(payload.title ?? fields.title);
		const emotionKey = cleanText(payload.emotion ?? fields.emotion);
		const fallbackLabel = emotionKey
			? emotionKey.charAt(0).toUpperCase() + emotionKey.slice(1)
			: 'Mood';
		primary = moodTitle || fallbackLabel;
		const note = cleanText(payload.body);
		if (note) {
			secondary = note.slice(0, 140);
		} else {
			const core = cleanText(payload.core ?? fields.core);
			const sec = cleanText(payload.secondary ?? fields.secondary);
			const meta = [core, sec]
				.filter((s): s is string => Boolean(s))
				.map((s) => s.charAt(0).toUpperCase() + s.slice(1))
				.filter((s) => s.toLowerCase() !== primary.toLowerCase())
				.join(' › ');
			if (meta) secondary = meta;
		}
	}

	if (!primary) {
		if (kind === 'location') {
			const loc = cleanText(payload.location) || cleanText(payload.place);
			const lat = finiteNumber(payload.latitude ?? payload.lat);
			const lon = finiteNumber(payload.longitude ?? payload.lon ?? payload.lng);
			primary = loc
				? cleanLocationName(loc)
				: lat !== undefined && lon !== undefined
					? `${lat}, ${lon}`
					: fallbackTitleFromPayload(record, def);
		} else {
			primary = fallbackTitleFromPayload(record, def);
		}
	}

	if (record.stream_id === 'geo' || kind === 'location') {
		const loc = cleanText(payload.location) || cleanText(payload.place);
		if (loc && record.stream_id === 'geo') {
			primary = cleanLocationName(loc);
			if (rawPres.kind !== 'location') {
				secondary = undefined;
			}
		}
	}

	if (secondary) {
		const pNorm = primary.toLowerCase();
		const sNorm = secondary.toLowerCase();
		if (sNorm === pNorm) {
			secondary = undefined;
		} else if (sNorm.startsWith(pNorm + ' · ')) {
			secondary = secondary.slice(primary.length + 3).trim() || undefined;
		}
	}

	if (!secondary && !rawPres.primary) {
		const sameAsPrimary = (t: string) =>
			t.trim().replace(/\s+/g, ' ').toLowerCase() === primary.trim().replace(/\s+/g, ' ').toLowerCase();
		const bodyField = def?.display?.body_field;
		if (bodyField) {
			const v = payload[bodyField] ?? fields[bodyField];
			if (typeof v === 'string' && v.trim()) {
				const cleaned = stripDuplicateLeadingHeading(v, primary).trim();
				if (cleaned && !sameAsPrimary(cleaned)) secondary = cleaned.slice(0, 140);
			}
		}
		if (!secondary) {
			const parts: string[] = [];
			for (const candidate of [
				payload.result,
				payload.status ?? fields.status,
				payload.category,
				payload.location,
				payload.quality,
				payload.sender
			]) {
				const c = cleanText(candidate);
				if (c && !sameAsPrimary(c)) parts.push(c);
			}
			if (parts.length === 0 && typeof payload.body === 'string' && payload.body.trim()) {
				const cleaned = stripDuplicateLeadingHeading(payload.body, primary).trim();
				if (cleaned && !sameAsPrimary(cleaned)) parts.push(cleaned.slice(0, 110));
			}
			if (parts.length > 0) secondary = parts.join(' · ');
		}
	}

	preview = enrichPreviewFromOriginal(kind, payload, preview);

	const isFinancial = kind === 'transaction' || kind === 'purchase';
	if (kind === 'transaction') {
		primary = formatTransactionPrimary(primary, money);
		if (secondary) secondary = currencyText(secondary);
	} else if (isFinancial) {
		primary = currencyText(primary);
		if (secondary) secondary = currencyText(secondary);
	} else {
		primary = displayAmounts(primary);
		if (secondary) secondary = displayAmounts(secondary);
	}

	const flow = kind === 'transaction' ? inferFlow(money, primary) : undefined;

	return {
		kind,
		primary,
		...(secondary ? { secondary } : {}),
		...(flow ? { flow } : {}),
		...(money ? { money } : {}),
		...(normalizedStatus ? { status: normalizedStatus } : {}),
		...(preview ? { preview } : {})
	};
}
