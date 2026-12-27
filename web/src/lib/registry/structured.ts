/**
 * Single DRY source of truth for human-friendly structured data rendering.
 * Used by StructuredValue, StructuredContent, ItemDetailView, provenance, manifests, and conflicts.
 */

import { parseISODate } from './formatting';

export const INTERNAL_NOISE_KEYS = new Set([
	'dbKey',
	'block',
	'canonical',
	'entity',
	'id',
	'revision'
]);

export type SemanticTone = 'neutral' | 'accent' | 'success' | 'warning' | 'danger' | 'info';

export interface BadgePresentation {
	label: string;
	tone: SemanticTone;
	icon?: 'check' | 'minus' | 'x' | 'clock' | 'alert' | 'zap' | 'tag';
}

export interface FactEntry {
	label: string;
	value: unknown;
}

export function humanizeKey(key: string): string {
	return key
		.replace(/[_-]+/g, ' ')
		.replace(/([a-z0-9])([A-Z])/g, '$1 $2')
		.replace(/\s+/g, ' ')
		.trim()
		.toLowerCase()
		.replace(/^./, (c) => c.toUpperCase());
}

export function isEmptyValue(v: unknown): boolean {
	if (v === null || v === undefined) return true;
	if (typeof v === 'string') return v.trim() === '';
	if (Array.isArray(v)) return v.length === 0 || v.every(isEmptyValue);
	if (typeof v === 'object') {
		return Object.entries(v as Record<string, unknown>).every(
			([k, val]) => INTERNAL_NOISE_KEYS.has(k) || isEmptyValue(val)
		);
	}
	return false;
}

export function isFactList(v: unknown): v is FactEntry[] {
	if (!Array.isArray(v) || v.length === 0) return false;
	return v.every((item) => {
		if (!item || typeof item !== 'object' || Array.isArray(item)) return false;
		const keys = Object.keys(item as Record<string, unknown>);
		const o = item as Record<string, unknown>;
		return typeof o.label === 'string' && 'value' in o && keys.length <= 3;
	});
}

export function isIsoDate(v: string): boolean {
	return parseISODate(v) !== null;
}

export function isIsoDateTime(v: string): boolean {
	return /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(v);
}

export function isTimezone(v: string): boolean {
	const t = v.trim();
	return /^(?:UTC|GMT|(?:Africa|America|Antarctica|Arctic|Asia|Atlantic|Australia|Europe|Indian|Pacific)\/[A-Za-z0-9_+-]+(?:\/[A-Za-z0-9_+-]+)?)$/.test(
		t
	);
}

export function isHttpUrl(v: string): boolean {
	return /^https?:\/\/\S+$/i.test(v.trim());
}

export function isEmail(v: string): boolean {
	return /^[^\s@]+@[^\s@]+\.[^\s@]{2,}$/.test(v.trim());
}

export function isHandle(v: string): boolean {
	return /^@[A-Za-z0-9_.-]{2,40}$/.test(v.trim());
}

const CODE_KEY_PATTERN =
	/(?:^|_)(?:id|hash|checksum|checksums|rev|revision|commit|path|field|schema|ref|key|uid|uuid|token|digest|fingerprint|firmware|source_id|source_ref|operation_id)$/i;

export function isCodeLike(v: string, keyHint?: string): boolean {
	const trimmed = v.trim();
	if (!trimmed || /\s/.test(trimmed) || trimmed.length > 160) return false;
	if (isHttpUrl(trimmed) || isEmail(trimmed) || isIsoDate(trimmed) || isIsoDateTime(trimmed) || isTimezone(trimmed)) {
		return false;
	}
	// Dotted technical path like fields.source_json.created_at
	if (/^[a-zA-Z_][a-zA-Z0-9_-]*(?:\.[a-zA-Z0-9_-]+){2,}$/.test(trimmed)) return true;
	// Long hex hash / digest
	if (/^[a-f0-9]{16,}$/i.test(trimmed)) return true;
	// UUID
	if (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(trimmed)) return true;
	// Prefixed technical IDs like rev-note-1, exp-20261124-01, record:abc
	if (/^(?:rev|exp|occ|op|rec|note|item|record|message|event|archive|media)[:._-][a-zA-Z0-9._-]{3,}$/i.test(trimmed)) {
		return true;
	}
	// File names with extensions inside hash/checksum maps or explicit path keys
	if (keyHint && CODE_KEY_PATTERN.test(keyHint)) return true;
	return false;
}

export function truncateCode(v: string, maxLen = 30): string {
	const t = v.trim();
	if (t.length <= maxLen) return t;
	if (/^[a-f0-9]{20,}$/i.test(t)) {
		return `${t.slice(0, 10)}…${t.slice(-6)}`;
	}
	return `${t.slice(0, maxLen - 1)}…`;
}

export function shortUrl(v: string): string {
	try {
		const u = new URL(v.trim());
		const host = u.hostname.replace(/^www\./i, '');
		const path = u.pathname === '/' ? '' : u.pathname;
		const full = `${host}${path}`;
		return full.length > 48 ? `${full.slice(0, 45)}…` : full;
	} catch {
		return v;
	}
}

const CATEGORICAL_KEYS = new Set([
	'kind',
	'type',
	'status',
	'state',
	'outcome',
	'result',
	'quality',
	'mode',
	'category',
	'source',
	'origin',
	'trend',
	'precision',
	'role',
	'priority',
	'severity',
	'post_type',
	'sync_status',
	'device',
	'room',
	'calendar',
	'project',
	'store'
]);

export function statusTone(status: string | undefined): SemanticTone {
	const s = (status || '').trim().toLowerCase();
	switch (s) {
		case '+':
		case 'done':
		case 'completed':
		case 'complete':
		case 'ready':
		case 'synced':
		case 'active':
		case 'measured':
		case 'ok':
		case 'passed':
		case 'playing':
		case 'connected':
		case 'enabled':
			return 'success';
		case 'running':
		case 'syncing':
		case 'in_progress':
		case 'in progress':
		case 'planned':
		case 'tracked':
		case 'steady':
		case 'authored':
		case 'derived':
			return 'info';
		case 'automatic':
		case 'auto':
			return 'accent';
		case 'skipped':
		case 'pending':
		case 'partial':
		case 'estimated':
		case 'paused':
		case 'saved-locally':
		case 'warning':
			return 'warning';
		case '-':
		case 'failed':
		case 'error':
		case 'cancelled':
		case 'conflict':
		case 'missing':
		case 'deleted':
		case 'disabled':
		case 'offline':
			return 'danger';
		default:
			return 'neutral';
	}
}

function formatBadgeLabel(raw: string): string {
	const t = raw.trim();
	// Keep short acronyms or already-capitalized single words intact
	if (/^[A-Z0-9]{1,5}$/.test(t)) return t;
	if (/^[A-Z]/.test(t) && !t.includes('_')) return t;
	return humanizeKey(t);
}

export function resolveSemanticBadge(
	value: string,
	keyHint?: string,
	enumValues?: string[]
): BadgePresentation | null {
	const trimmed = value.trim();
	if (!trimmed || trimmed.length > 36 || trimmed.includes('\n')) return null;
	if (isHttpUrl(trimmed) || isEmail(trimmed) || isIsoDate(trimmed) || isIsoDateTime(trimmed)) {
		return null;
	}

	const lower = trimmed.toLowerCase();
	const tone = statusTone(lower);

	// Always style well-known semantic states with a tone & optional icon
	if (tone !== 'neutral') {
		const icon: BadgePresentation['icon'] =
			lower === '+' ||
			lower === 'done' ||
			lower === 'completed' ||
			lower === 'kept' ||
			lower === 'replacement' ||
			lower === 'ready' ||
			lower === 'synced'
				? 'check'
				: lower === '-'
					? 'minus'
					: lower === 'missed' ||
						  lower === 'lapse' ||
						  lower === 'failed' ||
						  lower === 'error' ||
						  lower === 'cancelled'
						? 'x'
						: lower === 'pending' || lower === 'running' || lower === 'paused' || lower === 'planned'
							? 'clock'
							: lower === 'automatic' || lower === 'auto'
								? 'zap'
								: undefined;
		return {
			label: lower === '+' ? '+' : lower === '-' ? '−' : formatBadgeLabel(trimmed),
			tone,
			icon
		};
	}

	// Render declared enum values or known categorical fields as neutral smart chips
	if (enumValues?.includes(trimmed) || (keyHint && CATEGORICAL_KEYS.has(keyHint.toLowerCase()))) {
		return {
			label: formatBadgeLabel(trimmed),
			tone: 'neutral'
		};
	}

	return null;
}

export function formatHistoryEventKind(kind: string): { label: string; tone: SemanticTone } {
	switch (kind) {
		case 'item.create':
			return { label: 'Created', tone: 'success' };
		case 'item.update':
			return { label: 'Edited', tone: 'info' };
		case 'status.change':
			return { label: 'Status', tone: 'accent' };
		case 'item.delete':
			return { label: 'Deleted', tone: 'danger' };
		default: {
			const tone = statusTone(kind);
			return { label: humanizeKey(kind.replace(/\./g, ' ')), tone };
		}
	}
}

export function visibleEntries(obj: Record<string, unknown>): Array<[string, unknown]> {
	return Object.entries(obj).filter(
		([k, val]) => !INTERNAL_NOISE_KEYS.has(k) && !isEmptyValue(val)
	);
}

export function isPrimitiveArray(arr: unknown[]): boolean {
	return arr.every(
		(x) =>
			x === null ||
			x === undefined ||
			typeof x === 'string' ||
			typeof x === 'number' ||
			typeof x === 'boolean'
	);
}

/**
 * Determines whether a structured value should span full width (rich widget / card)
 * rather than being squeezed into a narrow right-hand key/value column.
 */
export function isBlockObject(v: unknown): boolean {
	if (!v || typeof v !== 'object') return false;
	if (isFactList(v)) return true;
	if (Array.isArray(v)) {
		const nonEmpty = v.filter((item) => !isEmptyValue(item));
		return nonEmpty.length > 0 && !isPrimitiveArray(nonEmpty);
	}
	return visibleEntries(v as Record<string, unknown>).length > 0;
}
