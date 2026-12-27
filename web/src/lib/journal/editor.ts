import type { StreamDefinition } from '../api/types';
import { appStore } from '../state/store.svelte';
import {
	DAY_MS,
	defaultChartFor,
	isWeekId,
	monday,
	normalizeScope,
	normalizeTargetOp,
	SUMMARY_LABELS,
	zeroIsRestOp,
	type ChartKind,
	type JournalData,
	type MeasureDefinition,
	type MetricScope,
	type SummaryKind,
	type TargetOp,
	type WeekInput,
	type WeekMetricInput
} from './model';
import { journalStore } from './store.svelte';

export type TargetMode = 'daily' | 'weekly';

export interface MetricDraft {
	key: string;
	name: string;
	unit: string;
	summary: SummaryKind;
	chart: ChartKind;
	scope: MetricScope;
	formula: string;
	stream?: string;
	targetMode: TargetMode;
	targetOp: TargetOp;
	dailyTarget: string;
	target: string;
	value: string;
	values: string[];
}

export interface LiveFormulaEval {
	key: string;
	scope: MetricScope;
	value: number | null;
	values?: (number | null)[];
	referencedSources?: string[];
	error?: string;
}

export interface AvailableMeasure {
	key: string;
	def: MeasureDefinition;
	stream?: string;
	sourceLabel?: string;
}

export interface WeekDraft {
	weekId: string;
	title: string;
	hypothesis: string;
	background: string;
	method: string;
	measurement: string;
	reviewPlan: string;
	limitations: string;
	discussion: string;
	metrics: MetricDraft[];
	highlightedMetrics: string[];
	allDataMetrics: string[];
}

export interface FormulaSnippet {
	label: string;
	snippet: string;
	description: string;
}

export const FORMULA_SNIPPETS: FormulaSnippet[] = [
	{ label: 'net_time', snippet: 'net_time("time_entries")', description: 'Merged non-overlapping duration (s)' },
	{ label: 'raw_time', snippet: 'raw_time("time_entries")', description: 'Raw total duration (s)' },
	{ label: 'count', snippet: 'count("observations")', description: 'Count of matching records' },
	{ label: 'sum', snippet: 'sum("stream", field="value")', description: 'Sum of numeric readings' },
	{ label: 'mean', snippet: 'mean("stream")', description: 'Arithmetic average' },
	{ label: 'max', snippet: 'max("stream")', description: 'Maximum reading' },
	{ label: 'min', snippet: 'min("stream")', description: 'Minimum reading' },
	{ label: 'median', snippet: 'median("stream")', description: 'Median reading' },
	{ label: 'days_where', snippet: 'days_where(net_time("time_entries") >= 6h)', description: 'Days meeting a condition' },
	{ label: 'active_days', snippet: 'active_days("stream")', description: 'Days with at least 1 record' },
	{ label: 'count_distinct', snippet: 'count_distinct("stream", field="category")', description: 'Distinct values of a field' }
];

function validSummary(raw?: string): SummaryKind {
	const s = (raw ?? '').trim().toLowerCase();
	if (s in SUMMARY_LABELS) return s as SummaryKind;
	return 'sum';
}

export function buildAvailableMeasures(
	data: JournalData,
	streams: StreamDefinition[] = appStore.streams
): Record<string, AvailableMeasure> {
	const out: Record<string, AvailableMeasure> = {};

	// 1. Discover metrics dynamically from every registered stream & collector metric (excluding hypotheses).
	for (const s of streams) {
		if (!s.id || s.id === 'hypotheses') continue;
		if (s.id === 'time_entries') {
			out[s.id] = {
				key: s.id,
				stream: s.id,
				sourceLabel: s.label || 'Time',
				def: { name: s.label || 'Time', unit: 's', summary: 'sum', chart: 'bar' }
			};
			continue;
		}
		if (s.metrics && s.metrics.length > 0) {
			for (const m of s.metrics) {
				if (!m.key) continue;
				const key = `${s.id}:${m.key}`;
				const summary = validSummary(m.aggregate);
				out[key] = {
					key,
					stream: key,
					sourceLabel: s.label || s.id,
					def: {
						name: m.label || m.key,
						unit: m.unit || '',
						summary,
						chart: defaultChartFor(summary, 'daily')
					}
				};
			}
			continue;
		}
		const isMean = s.calculations?.some((c) => c.id === 'mean') ?? false;
		const summary: SummaryKind = isMean ? 'mean' : 'sum';
		out[s.id] = {
			key: s.id,
			stream: s.id,
			sourceLabel: s.label || s.id,
			def: {
				name: s.label || s.id,
				unit: s.unit || '',
				summary,
				chart: summary === 'mean' ? 'line' : 'bar'
			}
		};
	}

	// 2. Overlay configured/historical journal measures so saved definitions always remain selectable.
	for (const [key, def] of Object.entries(data.measures)) {
		out[key] = {
			key,
			stream: out[key]?.stream,
			sourceLabel: out[key]?.sourceLabel,
			def
		};
	}

	return out;
}

/**
 * Parses a plain number or duration shorthand (e.g. "6h", "1h30m", "45m", "90s") into a finite number.
 * Duration shorthands convert to seconds and are accepted whenever unit === 's' (or unconditionally if they end in d/h/m/s).
 */
export function parseNumberOrDuration(raw: string): number {
	const trimmed = raw.trim();
	if (!trimmed) return Number.NaN;
	const direct = Number(trimmed);
	if (Number.isFinite(direct)) return direct;
	const durRe = /^(?:(\d+(?:\.\d+)?)\s*d)?\s*(?:(\d+(?:\.\d+)?)\s*h)?\s*(?:(\d+(?:\.\d+)?)\s*m)?\s*(?:(\d+(?:\.\d+)?)\s*s)?$/i;
	const match = durRe.exec(trimmed);
	if (match && (match[1] || match[2] || match[3] || match[4])) {
		const d = match[1] ? Number(match[1]) * 86400 : 0;
		const h = match[2] ? Number(match[2]) * 3600 : 0;
		const m = match[3] ? Number(match[3]) * 60 : 0;
		const s = match[4] ? Number(match[4]) : 0;
		const total = d + h + m + s;
		if (Number.isFinite(total)) return Math.round(total);
	}
	return Number.NaN;
}

export function formatDailyTarget(target?: number | number[]): string {
	if (target == null) return '';
	return Array.isArray(target) ? target.join(', ') : String(target);
}

export function parseDailyTarget(raw: string, allowNegative = false): number | number[] | undefined {
	const trimmed = raw.trim();
	if (!trimmed) return undefined;
	if (!trimmed.includes(',')) {
		const n = parseNumberOrDuration(trimmed);
		if (!Number.isFinite(n) || (!allowNegative && n < 0)) throw new Error(`Invalid daily target: ${raw}`);
		return n;
	}
	const parts = trimmed.split(',').map((s) => parseNumberOrDuration(s));
	if (parts.length !== 7 || parts.some((n) => !Number.isFinite(n) || (!allowNegative && n < 0))) {
		throw new Error('Enter 1 number or 7 (Mon–Sun).');
	}
	return parts;
}

export function parseWeeklyTarget(raw: string): number | undefined {
	const trimmed = raw.trim();
	if (!trimmed) return undefined;
	const n = parseNumberOrDuration(trimmed);
	if (!Number.isFinite(n)) throw new Error(`Invalid target: ${raw}`);
	return n;
}

export function createCustomMetricDraft(existingKeys: string[], defaultSource?: string): MetricDraft {
	let idx = 1;
	const used = new Set(existingKeys);
	while (used.has(`metric_${idx}`)) idx++;
	const key = `metric_${idx}`;
	return {
		key,
		name: `Metric ${idx}`,
		unit: '',
		summary: 'sum',
		chart: 'bar',
		scope: 'daily',
		formula: defaultSource ? `count("${defaultSource}")` : '',
		targetMode: 'daily',
		targetOp: '>=',
		dailyTarget: '',
		target: '',
		value: '',
		values: Array(7).fill('')
	};
}

function defaultInitialMetrics(data: JournalData, streams: StreamDefinition[]): WeekMetricInput[] {
	const available = buildAvailableMeasures(data, streams);
	const keys = Object.keys(available);
	if (keys.length === 0) return [];
	const configuredKeys = Object.keys(data.measures);
	const pick = configuredKeys.length ? configuredKeys.slice(0, 2) : keys.slice(0, 1);
	return pick.map((key) => ({
		key,
		...(available[key]?.stream ? { stream: available[key].stream } : {}),
		values: Array(7).fill(null)
	}));
}

function toMetricDraft(m: WeekMetricInput, available: Record<string, AvailableMeasure>, data: JournalData): MetricDraft {
	const def = data.measures[m.key] ?? available[m.key]?.def;
	const scope = normalizeScope(m.scope);
	const summary = m.summary ?? def?.summary ?? 'sum';
	const chart: ChartKind = m.chart ?? def?.chart ?? (scope === 'weekly' ? 'none' : 'bar');
	const targetMode: TargetMode = scope === 'weekly' || (m.target != null && m.dailyTarget == null) ? 'weekly' : 'daily';
	return {
		key: m.key,
		name: m.name ?? def?.name ?? m.key,
		unit: m.unit ?? def?.unit ?? '',
		summary,
		chart,
		scope,
		formula: m.formula ?? '',
		...(m.stream ? { stream: m.stream } : {}),
		targetMode,
		targetOp: normalizeTargetOp(m.targetOp),
		dailyTarget: formatDailyTarget(m.dailyTarget),
		target: m.target == null ? '' : String(m.target),
		value: m.value == null ? '' : String(m.value),
		values: Array.from({ length: 7 }, (_, i) => {
			const v = m.values?.[i];
			return v == null ? '' : String(v);
		})
	};
}

function buildWeekDraft(
	weekId: string,
	data: JournalData,
	source: Partial<WeekInput> | undefined,
	streams: StreamDefinition[]
): WeekDraft {
	const available = buildAvailableMeasures(data, streams);
	const sourceMetrics: WeekMetricInput[] = source?.metrics?.length
		? source.metrics.map((m) => ({
				...m,
				values: m.values?.length === 7 ? [...m.values] : Array(7).fill(null)
			}))
		: defaultInitialMetrics(data, streams);

	return {
		weekId,
		title: source?.title ?? source?.question ?? '',
		hypothesis: source?.hypothesis ?? '',
		background: source?.background ?? '',
		method: source?.method ?? '',
		measurement: source?.measurement ?? '',
		reviewPlan: source?.reviewPlan ?? '',
		limitations: source?.limitations ?? '',
		discussion: source?.discussion ?? '',
		metrics: sourceMetrics.map((m) => toMetricDraft(m, available, data)),
		highlightedMetrics: [...(source?.highlightedMetrics ?? [])],
		allDataMetrics: [...(source?.allDataMetrics ?? [])]
	};
}

export function createDraftFromWeek(
	weekId: string,
	data: JournalData,
	streams: StreamDefinition[] = appStore.streams
): WeekDraft {
	return buildWeekDraft(weekId, data, data.weeks[weekId], streams);
}

export function createNewWeekDraft(
	weekId: string,
	data: JournalData,
	template?: Partial<WeekInput>,
	streams: StreamDefinition[] = appStore.streams
): WeekDraft {
	return buildWeekDraft(weekId, data, template, streams);
}

export function cloneDraft(draft: WeekDraft): WeekDraft {
	return {
		weekId: draft.weekId,
		title: draft.title,
		hypothesis: draft.hypothesis,
		background: draft.background,
		method: draft.method,
		measurement: draft.measurement,
		reviewPlan: draft.reviewPlan,
		limitations: draft.limitations,
		discussion: draft.discussion,
		metrics: draft.metrics.map((m) => ({
			...m,
			values: [...m.values]
		})),
		highlightedMetrics: [...draft.highlightedMetrics],
		allDataMetrics: [...draft.allDataMetrics]
	};
}

function normalizeDraftForDiff(draft: WeekDraft): string {
	return JSON.stringify({
		weekId: draft.weekId.trim().toLowerCase(),
		title: draft.title.trim(),
		hypothesis: draft.hypothesis.trim(),
		background: draft.background.trim(),
		method: draft.method.trim(),
		measurement: draft.measurement.trim(),
		reviewPlan: draft.reviewPlan.trim(),
		limitations: draft.limitations.trim(),
		discussion: draft.discussion.trim(),
		metrics: draft.metrics.map((m) => ({
			key: m.key,
			name: m.name.trim(),
			unit: m.unit.trim(),
			summary: m.summary,
			chart: m.chart,
			scope: m.scope,
			formula: m.formula.trim(),
			stream: m.stream ?? '',
			targetMode: m.targetMode,
			targetOp: m.targetOp,
			dailyTarget: m.dailyTarget.trim(),
			target: m.target.trim(),
			value: m.value.trim(),
			values: m.values.map((v) => v.trim())
		})),
		highlightedMetrics: draft.highlightedMetrics,
		allDataMetrics: draft.allDataMetrics
	});
}

export function isDraftDirty(draft: WeekDraft, baseline: WeekDraft): boolean {
	return normalizeDraftForDiff(draft) !== normalizeDraftForDiff(baseline);
}

function effectiveDataWithAvailableMeasures(
	data: JournalData,
	metrics: MetricDraft[],
	streams: StreamDefinition[] = appStore.streams
): JournalData {
	const available = buildAvailableMeasures(data, streams);
	const measures: Record<string, MeasureDefinition> = { ...data.measures };
	for (const m of metrics) {
		measures[m.key] = {
			name: m.name.trim() || available[m.key]?.def.name || m.key,
			unit: m.unit.trim(),
			summary: m.summary,
			chart: m.scope === 'weekly' ? 'none' : m.chart
		};
	}
	return { ...data, measures };
}

/**
 * Serializes draft metrics into lightweight payload objects for POST /api/v1/journal/evaluate.
 */
export function buildEvaluationPayload(metricsDraft: MetricDraft[]): Record<string, unknown>[] {
	return metricsDraft.map((m) => {
		const out: Record<string, unknown> = {
			key: m.key,
			name: m.name.trim() || m.key,
			unit: m.unit.trim(),
			summary: m.summary,
			scope: m.scope
		};
		if (m.formula.trim()) out.formula = m.formula.trim();
		if (m.stream) out.stream = m.stream;
		if (m.scope === 'weekly') {
			const n = parseNumberOrDuration(m.value);
			if (m.value.trim() && Number.isFinite(n)) out.value = n;
		} else {
			out.values = Array.from({ length: 7 }, (_, i) => {
				const raw = (m.values[i] ?? '').trim();
				if (!raw) return null;
				const n = parseNumberOrDuration(raw);
				return Number.isFinite(n) ? n : null;
			});
		}
		return out;
	});
}

export function buildPreviewPayload(
	data: JournalData,
	metricsDraft: MetricDraft[],
	existing?: WeekInput,
	streams: StreamDefinition[] = appStore.streams,
	formulaEvals?: Record<string, LiveFormulaEval>
) {
	const safeData = effectiveDataWithAvailableMeasures(data, metricsDraft, streams);
	const out: WeekMetricInput[] = [];
	for (const draft of metricsDraft) {
		const prior = existing?.metrics.find((m) => m.key === draft.key);
		const evalRes = formulaEvals?.[draft.key];
		const hasFormula = draft.formula.trim().length > 0;
		const scope = draft.scope;
		const unit = draft.unit.trim();
		const targetOp = normalizeTargetOp(draft.targetOp);
		const zeroIsRest = zeroIsRestOp(targetOp);

		let values: (number | null)[] | undefined;
		let value: number | null | undefined;

		if (scope === 'weekly') {
			if (hasFormula && evalRes && !evalRes.error) {
				value = evalRes.value;
			} else if (draft.value.trim() !== '') {
				const n = parseNumberOrDuration(draft.value);
				if (Number.isFinite(n) && (unit !== 's' || n >= 0)) value = n;
			} else if (evalRes && !evalRes.error) {
				value = evalRes.value;
			} else {
				value = null;
			}
		} else {
			if (hasFormula && evalRes && !evalRes.error && Array.isArray(evalRes.values) && evalRes.values.length === 7) {
				values = evalRes.values;
			} else {
				values = Array.from({ length: 7 }, (_, i) => {
					const raw = (draft.values[i] ?? '').trim();
					if (raw === '') return null;
					const n = parseNumberOrDuration(raw);
					if (!Number.isFinite(n)) return null;
					if (unit === 's' && n < 0) return null;
					return n;
				});
			}
		}

		let dailyTarget: number | number[] | undefined;
		let target: number | undefined;
		if (scope === 'daily' && draft.targetMode === 'daily') {
			try {
				const parsed = parseDailyTarget(draft.dailyTarget, !zeroIsRest && unit !== 's');
				if (parsed !== undefined) {
					const expanded = Array.isArray(parsed) ? parsed : Array(7).fill(parsed);
					const valid =
						(!zeroIsRest || expanded.some((v) => v > 0)) &&
						expanded.every((v) => Number.isFinite(v) && (unit !== 's' || v >= 0) && (!zeroIsRest || v >= 0));
					if (valid) dailyTarget = parsed;
				}
			} catch {
				// Ignore incomplete typing during live preview
			}
		} else {
			try {
				const parsed = parseWeeklyTarget(draft.target);
				if (parsed !== undefined && (unit !== 's' || parsed >= 0)) target = parsed;
			} catch {
				// Ignore incomplete typing during live preview
			}
		}

		const input: WeekMetricInput = {
			key: draft.key,
			name: draft.name.trim() || draft.key,
			unit,
			summary: draft.summary,
			chart: scope === 'weekly' ? 'none' : draft.chart,
			scope,
			targetOp,
			...(hasFormula ? { formula: draft.formula.trim() } : {})
		};
		if (draft.stream) input.stream = draft.stream;
		else if (prior?.stream) input.stream = prior.stream;
		if (scope === 'weekly') {
			input.value = value ?? null;
		} else {
			input.values = values ?? Array(7).fill(null);
		}
		if (dailyTarget !== undefined) input.dailyTarget = dailyTarget;
		else if (target !== undefined) input.target = target;

		out.push(input);
	}
	return {days: safeData.days, measures: safeData.measures, metrics: out};
}

export function parseMetricsDraft(
	metricsDraft: MetricDraft[],
	data: JournalData,
	existing?: WeekInput,
	streams: StreamDefinition[] = appStore.streams,
	formulaEvals?: Record<string, LiveFormulaEval>
): WeekMetricInput[] {
	if (!metricsDraft.length) {
		throw new Error('Select or add at least one metric.');
	}
	const available = buildAvailableMeasures(data, streams);
	return metricsDraft.map((draft) => {
		const prior = existing?.metrics.find((m) => m.key === draft.key);
		const baseDef = data.measures[draft.key] ?? available[draft.key]?.def;
		const name = draft.name.trim() || baseDef?.name || draft.key;
		const unit = draft.unit.trim();
		const scope = draft.scope;
		const summary = draft.summary;
		const chart: ChartKind = scope === 'weekly' ? 'none' : draft.chart;
		const targetOp = normalizeTargetOp(draft.targetOp);
		const zeroIsRest = zeroIsRestOp(targetOp);
		const formula = draft.formula.trim();
		const evalRes = formulaEvals?.[draft.key];
		if (formula && evalRes?.error) {
			throw new Error(`Formula error in ${name}: ${evalRes.error}`);
		}

		const out: WeekMetricInput = { key: draft.key };
		if (name && name !== baseDef?.name) out.name = name;
		if (!baseDef) out.name = name;
		if (unit !== (baseDef?.unit ?? '')) out.unit = unit;
		if (summary !== (baseDef?.summary ?? 'sum')) out.summary = summary;
		if (chart !== (baseDef?.chart ?? (scope === 'weekly' ? 'none' : 'bar'))) out.chart = chart;
		if (scope === 'weekly') out.scope = 'weekly';
		if (formula) out.formula = formula;
		if (draft.stream && !formula) out.stream = draft.stream;
		else if (prior?.stream && !formula) out.stream = prior.stream;
		if (targetOp !== '>=') out.targetOp = targetOp;

		if (scope === 'weekly') {
			if (formula) {
				out.value = evalRes && !evalRes.error ? evalRes.value : null;
			} else {
				const raw = draft.value.trim();
				if (raw === '') {
					out.value = null;
				} else {
					const n = parseNumberOrDuration(raw);
					if (!Number.isFinite(n)) throw new Error(`Invalid number "${raw}" in ${name}`);
					if (unit === 's' && n < 0) throw new Error(`${name} expects a non-negative duration.`);
					out.value = n;
				}
			}
			const target = parseWeeklyTarget(draft.target);
			if (target !== undefined) {
				if (unit === 's' && target < 0) throw new Error(`Target for ${name} cannot be negative.`);
				out.target = target;
			}
			return out;
		}

		// Daily scope
		if (formula) {
			out.values =
				evalRes && !evalRes.error && Array.isArray(evalRes.values) && evalRes.values.length === 7
					? [...evalRes.values]
					: Array(7).fill(null);
		} else {
			out.values = Array.from({ length: 7 }, (_, i) => {
				const raw = (draft.values[i] ?? '').trim();
				if (raw === '') return null;
				const n = parseNumberOrDuration(raw);
				if (!Number.isFinite(n)) throw new Error(`Invalid number "${raw}" in ${name}`);
				if (unit === 's' && n < 0) {
					throw new Error(`${name} expects non-negative seconds (>= 0).`);
				}
				return n;
			});
		}

		if (draft.targetMode === 'weekly') {
			const target = parseWeeklyTarget(draft.target);
			if (target !== undefined) {
				if (unit === 's' && target < 0) throw new Error(`Target for ${name} cannot be negative.`);
				out.target = target;
			}
		} else {
			const dailyTarget = parseDailyTarget(draft.dailyTarget, !zeroIsRest && unit !== 's');
			if (dailyTarget !== undefined) {
				const expanded = Array.isArray(dailyTarget) ? dailyTarget : Array(7).fill(dailyTarget);
				if (zeroIsRest && !expanded.some((v) => v > 0)) {
					throw new Error(`Daily target for ${name} must include a positive value.`);
				}
				if (unit === 's' && expanded.some((v) => v < 0)) {
					throw new Error(`Daily target for ${name} cannot be negative.`);
				}
				out.dailyTarget = dailyTarget;
				if (prior?.baseline) out.baseline = prior.baseline;
			}
		}
		return out;
	});
}

async function ensureJournalMeasuresConfigured(
	data: JournalData,
	metrics: MetricDraft[],
	extraKeys: string[],
	streams: StreamDefinition[] = appStore.streams
): Promise<void> {
	const available = buildAvailableMeasures(data, streams);
	const draftByKey = new Map(metrics.map((m) => [m.key, m]));
	const allKeys = [...new Set([...metrics.map((m) => m.key), ...extraKeys].filter(Boolean))];
	const uniqueMissing = allKeys.filter((k) => !data.measures[k]);
	if (!uniqueMissing.length) return;
	try {
		const prefs = await appStore.api.getPreferences();
		const entry = prefs?.journal as { revision?: string; value?: Record<string, unknown> } | undefined;
		const revision = typeof entry?.revision === 'string' ? entry.revision : '';
		const currentVal =
			entry?.value && typeof entry.value === 'object' && !Array.isArray(entry.value) ? entry.value : {};
		const existingMeasures =
			currentVal.measures && typeof currentVal.measures === 'object' && !Array.isArray(currentVal.measures)
				? (currentVal.measures as Record<string, MeasureDefinition>)
				: {};
		const nextMeasures: Record<string, MeasureDefinition> = { ...existingMeasures };
		for (const key of uniqueMissing) {
			if (!nextMeasures[key]) {
				const md = draftByKey.get(key);
				nextMeasures[key] = md
					? {
							name: md.name.trim() || key,
							unit: md.unit.trim(),
							summary: md.summary,
							chart: md.scope === 'weekly' ? 'none' : md.chart
						}
					: (available[key]?.def ?? {
							name: key,
							unit: '',
							summary: 'sum',
							chart: 'bar'
						});
			}
		}
		await appStore.submitOperation({
			kind: 'preferences.update',
			item_id: 'journal',
			base_revision: revision,
			silent: true,
			payload: { ...currentVal, measures: nextMeasures }
		});
	} catch {
		// Non-fatal if preferences endpoint is unavailable in tests
	}
}

export async function saveWeekDraft(
	draft: WeekDraft,
	data: JournalData,
	formulaEvals?: Record<string, LiveFormulaEval>
): Promise<{ weekId: string; created: boolean }> {
	const id = draft.weekId.trim().toLowerCase();
	if (!isWeekId(id)) {
		throw new Error('Invalid week ID (e.g. 2026-w52).');
	}
	if (!draft.title.trim() || !draft.hypothesis.trim() || !draft.method.trim()) {
		throw new Error('Title, prediction, and method are required.');
	}

	const existingWeek = data.weeks[id];
	const metrics = parseMetricsDraft(draft.metrics, data, existingWeek, appStore.streams, formulaEvals);
	const highlightedMetrics = [...new Set(draft.highlightedMetrics.map((k) => k.trim()).filter(Boolean))];
	const allDataMetrics = [...new Set(draft.allDataMetrics.map((k) => k.trim()).filter(Boolean))];

	await ensureJournalMeasuresConfigured(data, draft.metrics, [...highlightedMetrics, ...allDataMetrics]);

	const startMs = monday(id);
	const startDate = new Date(startMs).toISOString().slice(0, 10);
	const endDate = new Date(startMs + 6 * DAY_MS).toISOString().slice(0, 10);

	const page = await appStore.api.getCollectionItems('hypotheses', { limit: 200, deleted: false });
	const existingItem = page.items.find((item) => !item.deleted && item.fields?.week_id === id);

	const nextFields: Record<string, unknown> = {
		...(existingItem?.fields ?? {}),
		title: draft.title.trim(),
		status: draft.discussion.trim() ? 'Inference' : (existingItem?.fields?.status ?? 'Testing'),
		week_id: id,
		hypothesis: draft.hypothesis.trim(),
		method: draft.method.trim(),
		action: draft.method.trim().split(/\n\s*\n/, 1)[0] ?? '',
		metric: metrics[0]?.key ?? '',
		start_date: startDate,
		end_date: endDate,
		metrics
	};
	if (highlightedMetrics.length > 0) nextFields.highlighted_metrics = highlightedMetrics;
	else delete nextFields.highlighted_metrics;
	if (allDataMetrics.length > 0) nextFields.all_data_metrics = allDataMetrics;
	else delete nextFields.all_data_metrics;

	const optionalText: [string, string][] = [
		['background', draft.background.trim()],
		['measurement', draft.measurement.trim()],
		['review_plan', draft.reviewPlan.trim()],
		['limitations', draft.limitations.trim()],
		['discussion', draft.discussion.trim()]
	];
	for (const [k, v] of optionalText) {
		if (v) nextFields[k] = v;
		else delete nextFields[k];
	}
	if (draft.discussion.trim()) nextFields.inference = draft.discussion.trim();
	else delete nextFields.inference;

	if (existingItem) {
		await appStore.submitOperation({
			kind: 'item.update',
			item_id: existingItem.id,
			base_revision: existingItem.revision,
			payload: {
				fields: nextFields,
				body: draft.hypothesis.trim()
			}
		});
	} else {
		const def = appStore.streamsById.get('hypotheses');
		await appStore.submitOperation({
			kind: 'item.create',
			item_id: `week-${id}`,
			base_revision: '',
			payload: {
				stream_id: 'hypotheses',
				definition_version: def?.definition_version ?? 1,
				...(def?.revision ? { definition_revision: def.revision } : {}),
				fields: nextFields,
				body: draft.hypothesis.trim()
			}
		});
	}

	await journalStore.load(true);
	appStore.notify(existingItem ? `Saved ${id}` : `Created ${id}`, 'success');
	return { weekId: id, created: !existingItem };
}

export async function deleteWeekHypothesis(weekId: string): Promise<void> {
	const id = weekId.trim().toLowerCase();
	const page = await appStore.api.getCollectionItems('hypotheses', { limit: 200, deleted: false });
	const existingItem = page.items.find((item) => !item.deleted && item.fields?.week_id === id);
	if (!existingItem) {
		throw new Error(`Hypothesis ${id} not found.`);
	}
	await appStore.submitOperation({
		kind: 'item.delete',
		item_id: existingItem.id,
		base_revision: existingItem.revision,
		payload: {}
	});
	await journalStore.load(true);
	appStore.notify(`Deleted ${id}`, 'success');
}
