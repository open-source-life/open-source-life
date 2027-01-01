import type {
	AuthoredItem,
	BehaviorDefinition,
	FieldDefinition,
	StreamDefinition,
	TimelineRecord
} from '../api/types';
import { displayUnit } from './currency';
import { recordPresentation } from './presentation';

export const PROTECTED_METADATA_KEYS = new Set([
	'protected',
	'source_owned'
]);

const PALETTE = [
	'#0056d2', // primary blue
	'#036c4a', // harmonized green
	'#655688', // tertiary violet
	'#964904', // harmonized amber
	'#ad528d', // harmonized rose
	'#006971', // harmonized teal
	'#ba514c', // harmonized coral
	'#ba1a1a', // error red
	'#3373c2', // harmonized sky
	'#757780'  // outline neutral
];

/** Deterministic, quiet accent color derived from definition hint or immutable stream ID. */
export function streamColor(def: StreamDefinition | undefined, fallbackId = ''): string {
	const declared = def?.display?.color || def?.color;
	if (declared && /^#[0-9a-fA-F]{3,8}$|^hsl|^rgb/.test(declared.trim())) {
		return declared.trim();
	}
	const key = def?.id || fallbackId || 'default';
	let hash = 0;
	for (let i = 0; i < key.length; i++) {
		hash = (hash * 31 + key.charCodeAt(i)) >>> 0;
	}
	return PALETTE[hash % PALETTE.length];
}

export function getBehavior(
	def: StreamDefinition | undefined,
	kind: BehaviorDefinition['kind']
): BehaviorDefinition | undefined {
	return def?.behaviors?.find((b) => b.kind === kind);
}

export function hasBehavior(
	def: StreamDefinition | undefined,
	kind: BehaviorDefinition['kind']
): boolean {
	return Boolean(getBehavior(def, kind));
}

// Keep the same collection order wherever records are browsed or created.
const collectionOrder = ['time_entries', 'mood', 'notes', 'hypotheses'];

export function compareCollections(a: StreamDefinition, b: StreamDefinition): number {
	const rank = (id: string) => {
		const index = collectionOrder.indexOf(id);
		return index < 0 ? collectionOrder.length : index;
	};
	return rank(a.id) - rank(b.id) || a.label.localeCompare(b.label);
}

export function hasCapability(def: StreamDefinition | undefined, cap: string): boolean {
	return Boolean(def?.capabilities?.includes(cap));
}

/** Current metadata is a compatibility fallback only for legacy unhashed data. */
export function definitionForReference(
	current: StreamDefinition | undefined,
	revision: string | undefined,
	exact: StreamDefinition | undefined
): StreamDefinition | undefined {
	return revision ? (exact?.revision === revision ? exact : undefined) : current;
}

export function isAuthoredStream(def: StreamDefinition | undefined): boolean {
	return def?.origin === 'authored';
}

/** Allowed next status values from the configured status behavior. */
export function allowedStatusTransitions(
	def: StreamDefinition | undefined,
	currentStatus: string | undefined
): string[] {
	const behavior = getBehavior(def, 'status');
	if (!behavior) return [];
	if (!currentStatus) {
		return behavior.values?.length ? [behavior.values[0]] : [];
	}
	const next = behavior.transitions?.[currentStatus];
	if (next && next.length > 0) return next;
	return [];
}

/** Initial status for a newly created item with status behavior. */
export function initialStatus(def: StreamDefinition | undefined): string | undefined {
	const behavior = getBehavior(def, 'status');
	return behavior?.values?.[0];
}

/** Safely traverse a dot-separated field path inside a payload/fields object. */
export function getFieldValue(obj: Record<string, unknown> | undefined | null, path: string | undefined): unknown {
	if (!obj || !path) return undefined;
	if (Object.prototype.hasOwnProperty.call(obj, path)) {
		return obj[path];
	}
	const parts = path.split('.');
	let cur: unknown = obj;
	for (const part of parts) {
		if (cur == null || typeof cur !== 'object') return undefined;
		cur = (cur as Record<string, unknown>)[part];
	}
	return cur;
}

/** Extract display title using unified type-aware presentation (with currency symbols). */
export function extractRecordTitle(
	record: TimelineRecord,
	def: StreamDefinition | undefined
): string {
	return recordPresentation(record, def).primary;
}

export function extractItemTitle(
	item: AuthoredItem,
	def: StreamDefinition | undefined
): string {
	const titleField = def?.display?.title_field || 'title';
	const v = getFieldValue(item.fields, titleField);
	if (v != null && String(v).trim() !== '') return String(v).trim();
	if (item.body) {
		const firstLine = item.body.replace(/^#+\s*/, '').trim().split('\n')[0];
		if (firstLine) return firstLine.slice(0, 120);
	}
	return `Untitled ${def?.label ?? item.stream_id}`;
}

export function extractRecordNumericValue(
	record: TimelineRecord,
	def: StreamDefinition | undefined
): number | null | undefined {
	const valField = def?.display?.value_field || 'value';
	const raw = getFieldValue(record.payload, valField);
	if (raw === null) return null;
	if (typeof raw === 'number' && Number.isFinite(raw)) return raw;
	if (typeof raw === 'string' && raw.trim() !== '' && Number.isFinite(Number(raw))) {
		return Number(raw);
	}
	return undefined;
}

export function extractRecordUnit(
	record: TimelineRecord,
	def: StreamDefinition | undefined
): string {
	const payloadUnit = record.payload?.unit;
	if (typeof payloadUnit === 'string' && payloadUnit.trim()) return displayUnit(payloadUnit);
	const valFieldPath = def?.display?.value_field || 'value';
	const fieldDef = def?.fields?.find((f) => f.path === valFieldPath);
	if (fieldDef?.unit && !fieldDef.unit.toLowerCase().includes('declared by')) {
		return displayUnit(fieldDef.unit);
	}
	if (def?.unit) return displayUnit(def.unit);
	return '';
}

export function extractCoordinates(
	record: TimelineRecord,
	def: StreamDefinition | undefined
): { lat: number; lon: number; accuracy?: number; label?: string } | null {
	const latPath = def?.display?.latitude_field || 'latitude';
	const lonPath = def?.display?.longitude_field || 'longitude';
	const lat = getFieldValue(record.payload, latPath) ?? getFieldValue(record.payload, 'lat');
	const lon = getFieldValue(record.payload, lonPath) ?? getFieldValue(record.payload, 'lon') ?? getFieldValue(record.payload, 'lng');
	if (
		typeof lat === 'number' &&
		typeof lon === 'number' &&
		Number.isFinite(lat) &&
		Number.isFinite(lon) &&
		Math.abs(lat) <= 90 &&
		Math.abs(lon) <= 180
	) {
		const acc = getFieldValue(record.payload, 'accuracy');
		const label = getFieldValue(record.payload, 'location') ?? getFieldValue(record.payload, 'place');
		return {
			lat,
			lon,
			accuracy: typeof acc === 'number' && Number.isFinite(acc) ? acc : undefined,
			label: typeof label === 'string' && label.trim() ? label.trim() : undefined
		};
	}
	return null;
}

export function extractRecordSubtitle(
	record: TimelineRecord,
	def: StreamDefinition | undefined
): string | undefined {
	return recordPresentation(record, def).secondary;
}

export type KnownRenderer = 'text' | 'markdown' | 'media' | 'metric' | 'location' | 'structured';

const KNOWN_RENDERERS = new Set<KnownRenderer>([
	'text',
	'markdown',
	'media',
	'metric',
	'location',
	'structured'
]);

/** Resolves a stream's renderer hint; unknown hints gracefully fall back to 'structured'. */
export function resolveRenderer(def: StreamDefinition | undefined): KnownRenderer {
	const hint = def?.display?.renderer as KnownRenderer | undefined;
	if (hint && KNOWN_RENDERERS.has(hint)) return hint;
	return 'structured';
}

/** Separates declared schema fields from unknown/extra payload fields so nothing is ever lost. */
export function partitionPayloadFields(
	payload: Record<string, unknown> | undefined,
	fields: FieldDefinition[] | undefined
): {
	declared: Array<{ field: FieldDefinition; value: unknown }>;
	extra: Array<{ key: string; value: unknown }>;
} {
	const safePayload = payload || {};
	const declaredPaths = new Set<string>();
	const declared: Array<{ field: FieldDefinition; value: unknown }> = [];

	for (const field of fields || []) {
		declaredPaths.add(field.path);
		declared.push({
			field,
			value: getFieldValue(safePayload, field.path)
		});
	}

	const extra: Array<{ key: string; value: unknown }> = [];
	for (const [key, value] of Object.entries(safePayload)) {
		if (!declaredPaths.has(key)) {
			extra.push({ key, value });
		}
	}
	return { declared, extra };
}

/** Editable fields for an authored item, excluding source-owned and protection metadata. */
export function editableFields(def: StreamDefinition | undefined): FieldDefinition[] {
	if (!def || def.origin !== 'authored') return [];
	return (def.fields || []).filter((f) => f.editable && !PROTECTED_METADATA_KEYS.has(f.path));
}

/** Human-readable stream label, capitalizing an ID fallback when stream metadata has not loaded yet. */
export function streamDisplayLabel(def: StreamDefinition | undefined, fallbackId: string): string {
	if (def?.label) return def.label;
	if (!fallbackId) return '';
	return fallbackId.charAt(0).toUpperCase() + fallbackId.slice(1);
}

/** Singular form of a stream label for creation affordances (e.g. Hypotheses -> Hypothesis, Notes -> Note). */
export function singularStreamLabel(label: string | undefined, fallback = 'Item'): string {
	const text = (label || '').trim();
	if (!text) return fallback;
	if (/ses$/i.test(text)) return text.slice(0, -2) + 'is';
	if (/ies$/i.test(text)) return text.slice(0, -3) + 'y';
	if (/s$/i.test(text) && !/ss$/i.test(text)) return text.slice(0, -1);
	return text;
}
