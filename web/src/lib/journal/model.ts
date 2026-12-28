// Shared Open Source Life weekly experiment model, calculations, and timeline geometry.

export const SITE_NAME = 'Open Source Life';
export const MINUTES_PER_DAY = 24 * 60;
export const DAY_MS = MINUTES_PER_DAY * 60_000;
export const TAP_MINUTES = 40;

const DATES = new Intl.DateTimeFormat('en', { month: 'short', day: 'numeric', timeZone: 'UTC' });
const NUMBERS = new Intl.NumberFormat('en-US', { maximumSignificantDigits: 21 });
const COMPACT_NUMBERS = new Intl.NumberFormat('en', { notation: 'compact', maximumSignificantDigits: 2 });
const JOURNAL_DAY_FORMATTERS = new Map<string, Intl.DateTimeFormat>();

function journalDayFormatter(timeZone: string): Intl.DateTimeFormat {
	let fmt = JOURNAL_DAY_FORMATTERS.get(timeZone);
	if (!fmt) {
		fmt = new Intl.DateTimeFormat('en', { timeZone });
		JOURNAL_DAY_FORMATTERS.set(timeZone, fmt);
	}
	return fmt;
}

export const SUMMARY_LABELS = {
	sum: 'total',
	mean: 'daily avg',
	min: 'min',
	max: 'max',
	median: 'median',
	count: 'count',
	first: 'first',
	last: 'latest'
} as const;

export type SummaryKind = keyof typeof SUMMARY_LABELS;
export type ChartKind = 'bar' | 'line' | 'none';
export type MetricScope = 'daily' | 'weekly';
export type TargetOp = '>=' | '<=' | '>' | '<' | '=';

export const TARGET_OPS: readonly TargetOp[] = ['>=', '<=', '>', '<', '='];

export function normalizeScope(scope?: string): MetricScope {
	return scope?.trim().toLowerCase() === 'weekly' ? 'weekly' : 'daily';
}

export function normalizeTargetOp(op?: string): TargetOp {
	const t = (op ?? '').trim();
	if (t === '<=' || t === '>' || t === '<' || t === '=') return t;
	return '>=';
}

export function zeroIsRestOp(op?: TargetOp | string): boolean {
	const norm = normalizeTargetOp(op);
	return norm === '>=' || norm === '>';
}

export function defaultChartFor(summary: SummaryKind, scope?: MetricScope | string): ChartKind {
	if (normalizeScope(scope) === 'weekly') return 'none';
	return summary === 'mean' || summary === 'min' || summary === 'max' || summary === 'median' || summary === 'last'
		? 'line'
		: 'bar';
}

export function formatTargetPrefix(op?: string): string {
	switch ((op ?? '').trim()) {
		case '<=':
			return '≤ ';
		case '<':
			return '< ';
		case '>':
			return '> ';
		case '=':
			return '= ';
		default:
			return '';
	}
}

export function summaryLabel(summary: SummaryKind, scope?: MetricScope | string): string {
	if (normalizeScope(scope) === 'weekly') {
		switch (summary) {
			case 'sum':
			case 'count':
				return 'this week';
			case 'mean':
				return 'weekly avg';
			case 'min':
				return 'weekly min';
			case 'max':
				return 'weekly max';
			case 'median':
				return 'weekly median';
			case 'first':
				return 'first';
			case 'last':
				return 'latest';
		}
	}
	return SUMMARY_LABELS[summary] ?? summary;
}

export interface MeasureDefinition {
	name: string;
	unit: string;
	summary: SummaryKind;
	chart?: ChartKind;
}

export interface WeekMetricInput {
	key: string;
	name?: string;
	unit?: string;
	summary?: SummaryKind;
	chart?: ChartKind;
	scope?: MetricScope;
	formula?: string;
	stream?: string;
	target?: number;
	dailyTarget?: number | number[];
	targetOp?: TargetOp;
	value?: number | null;
	values?: (number | null)[];
	baseline?: (number | null)[][];
}

export interface WeekInput {
	observations?: string;
	title?: string;
	question?: string;
	hypothesis: string;
	background?: string;
	method: string;
	measurement?: string;
	metrics: WeekMetricInput[];
	highlightedMetrics?: string[];
	allDataMetrics?: string[];
	reviewPlan?: string;
	limitations?: string;
	discussion?: string | null;
}

export interface JournalData {
	site: string;
	repository: string;
	author: string;
	email?: string;
	days: string[];
	updatedAt?: string | null;
	timeZone: string;
	note?: string;
	measures: Record<string, MeasureDefinition>;
	weeks: Record<string, WeekInput>;
}

export interface MediaRef {
	type: 'image' | 'audio' | 'video';
	path: string;
	alt?: string;
}

export interface ObservationRecordInput {
	day: number;
	time?: string;
	end?: string;
	durationSeconds?: number;
	durationMinutes?: number;
	title: string;
	text?: string;
	value?: number;
	unit?: string;
	inferred?: number | null;
	media?: MediaRef[];
}

export interface ObservationSourceInput {
	name: string;
	metric?: string;
	summary?: 'count' | 'duration';
	readings?: (number | null)[];
	records: ObservationRecordInput[];
}

export interface WeekRecordsFile {
	week: string;
	sources: ObservationSourceInput[];
}

export interface MeasuredMetric extends MeasureDefinition {
	plot: { scale: number; zeroFraction: number; linePath: string; days: { height: number; showMark: boolean }[] };
	key: string;
	scope: MetricScope;
	formula?: string;
	targetOp: TargetOp;
	values: (number | null)[];
	target?: number;
	targetMet?: boolean;
	dailyTarget?: number[];
	value: number | null;
	daysMet?: number | null;
	goalDays?: number;
	goal?: number;
	baseline?: (number | null)[][];
}

export interface BaselineRow {
	scores?: (number | null)[];
	score: number | null;
	amount: number | null;
	id: string;
	start: number;
	values: (number | null)[];
}

export interface BaselinePage extends BaselineRow {
	metric: MeasuredMetric;
}

export interface ParsedWeek extends Omit<WeekInput, 'metrics' | 'title'> {
	id: string;
	title: string;
	url: string;
	start: number;
	metrics: MeasuredMetric[];
	baseline?: BaselineRow[];
	revisionCount?: number;
}

export interface WeekEditEntry {
	revision: string;
	editedAt: string;
	kind: 'created' | 'updated' | 'status_changed' | 'deleted';
	changedFields?: string[];
}

export interface WeekTextFields {
	title?: string;
	hypothesis?: string;
	background?: string;
	method?: string;
	measurement?: string;
	reviewPlan?: string;
	discussion?: string;
	limitations?: string;
}

export interface WeekHistoricalSnapshot {
	at: string;
	revision: string;
	editedAt: string;
	kind: 'created' | 'updated' | 'status_changed' | 'deleted';
	changedFields?: string[];
	previousText?: WeekTextFields;
	view: JournalView;
	records?: WeekRecordsFile | null;
}

export interface WeekHistoryResponse {
	weekId: string;
	itemId: string;
	edits: WeekEditEntry[];
	snapshot?: WeekHistoricalSnapshot;
}

export interface ParsedJournal {
	data: JournalData;
	weeks: ParsedWeek[];
	latest: ParsedWeek | null;
	label: string;
	baselinePages: Map<string, BaselinePage>;
	today: number;
	live?: boolean;
}

export interface ChartDayBar {
	dayLabel: string;
	value: number | null;
	label: string;
	shortLabel: string | null;
	height: number;
	showMark: boolean;
	unrecorded: boolean;
	negative: boolean;
	tooltip: string;
}

export interface MetricChartModel {
	chart: ChartKind;
	comparison: number | null;
	comparisonLabel: string;
	comparisonPrefix: string;
	zeroFraction: number;
	scale: number;
	linePath: string;
	bars: ChartDayBar[];
}

export interface TimedObservation extends ObservationRecordInput {
	start?: number;
	span?: number;
	duration: string;
}

export interface DailyCellModel {
	id: string;
	name?: string;
	metric?: MeasuredMetric;
	date: string;
	summary?: 'count' | 'duration'; readings?: (number | null)[];
	entries: TimedObservation[];
	reading: string | null;
	displayLabel: string;
	moreCount: number;
	hasMedia: boolean;
	empty: boolean;
}

export interface TimelineColumnModel {
	name?: string;
	metric?: MeasuredMetric;
	summary?: 'count' | 'duration'; readings?: (number | null)[];
	cells: DailyCellModel[];
}

export interface TrackEvent {
	start: number;
	span: number;
	until: number;
	lane: number;
	lanes: number;
	cellId: string;
	entryIndex: number;
	title: string;
	label: string;
	duration: string;
	isoDuration: string;
	shortDuration: string;
	isPoint: boolean;
}

export interface UntimedEntry {
	cellId?: string;
	entryIndex?: number;
	text: string;
	clickable: boolean;
}

export interface SourceTrackModel {
	events: TrackEvent[];
	untimed: UntimedEntry[];
	width: number;
}

export interface CalendarDay {
	label: string;
	date: string;
}

export interface WeekTimelineModel {
	columns: TimelineColumnModel[];
	highlightColumns: TimelineColumnModel[];
	calendar: CalendarDay[];
	startedCalendar: CalendarDay[];
	tracks: SourceTrackModel[];
	hasClock: boolean;
	firstTrackIndex: number;
	before: number;
	after: number;
	hasUntimed: boolean;
}

const isNonEmptyText = (s: unknown): s is string => typeof s === 'string' && s.trim().length > 0;

export function dataFile(id: string, extension: string): string {
	return `${id}-data.${extension}`;
}

export function isWeekId(id: string): boolean {
	try {
		monday(id);
		return true;
	} catch {
		return false;
	}
}

export function monday(id: string): number {
	const year = Number(id.slice(0, 4));
	const jan4 = new Date(Date.UTC(year, 0, 4));
	const start = +jan4 + (7 * (Number(id.slice(6)) - 1) - ((jan4.getUTCDay() + 6) % 7)) * DAY_MS;
	if (!/^\d{4}-w(0[1-9]|[1-4]\d|5[0-3])$/.test(id) || new Date(start + 3 * DAY_MS).getUTCFullYear() !== year) {
		throw new Error('Invalid ISO week ' + id);
	}
	return start;
}

export function weekId(start: number): string {
	const year = new Date(start + 3 * DAY_MS).getUTCFullYear();
	const number = 1 + (start - monday(`${year}-w01`)) / (7 * DAY_MS);
	return `${year}-w${String(number).padStart(2, '0')}`;
}

export function weekRange(start: number): string {
	return DATES.formatRange(start, start + 6 * DAY_MS).replace(/\s*–\s*/g, '–');
}

export function localWeekIdForMs(ms: number): string {
	const d = new Date(Number.isFinite(ms) ? ms : Date.now());
	const utcDay = Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
	const monUtc = utcDay - ((new Date(utcDay).getUTCDay() + 6) % 7) * DAY_MS;
	return weekId(monUtc);
}

export function weekLocalBounds(id: string): { startMs: number; endMs: number } {
	const monUtc = new Date(monday(id));
	const y = monUtc.getUTCFullYear();
	const m = monUtc.getUTCMonth();
	const day = monUtc.getUTCDate();
	const startMs = new Date(y, m, day, 0, 0, 0, 0).getTime();
	const endMs = new Date(y, m, day + 7, 0, 0, 0, 0).getTime();
	return { startMs, endMs };
}

export function journalDateMs(ms: number, timeZone: string): number {
	const parts = journalDayFormatter(timeZone).formatToParts(new Date(ms));
	const local = Object.fromEntries(parts.map((p) => [p.type, p.value]));
	return Date.UTC(Number(local.year), Number(local.month) - 1, Number(local.day));
}

export function weekForTimestamp(journal: ParsedJournal | null | undefined, ms: number): ParsedWeek | null {
	if (!journal || !Number.isFinite(ms)) return null;
	const day = journalDateMs(ms, journal.data.timeZone);
	return journal.weeks.find((week) => day >= week.start && day < week.start + 7 * DAY_MS) ?? null;
}

export function currentIsoWeekId(timeZone = 'UTC', now: Date = new Date()): string {
	let dayMs: number;
	try {
		dayMs = journalDateMs(now.getTime(), timeZone);
	} catch {
		dayMs = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
	}
	const offset = (new Date(dayMs).getUTCDay() + 6) % 7;
	return weekId(dayMs - offset * DAY_MS);
}

export function suggestNextWeekId(
	existingWeeks: Record<string, unknown>,
	timeZone = 'UTC',
	now: Date = new Date()
): string {
	const current = currentIsoWeekId(timeZone, now);
	if (!Object.hasOwn(existingWeeks, current)) return current;
	let candidateStart = monday(current) + 7 * DAY_MS;
	for (let i = 0; i < 104; i++) {
		const id = weekId(candidateStart);
		if (!Object.hasOwn(existingWeeks, id)) return id;
		candidateStart += 7 * DAY_MS;
	}
	return weekId(candidateStart);
}

export function formatDuration(minutes: number): string {
	const hours = Math.floor(minutes / 60);
	const rest = minutes % 60;
	return [hours ? `${hours}h` : '', rest ? `${NUMBERS.format(rest)}m` : ''].filter(Boolean).join(' ');
}

export function formatValue(n: number | null | undefined, { unit = '' }: { unit?: string } = {}): string {
	if (n == null) return '—';
	if (unit === 's' && n >= 0) {
		const whole = Math.round(n);
		const duration = formatDuration(Math.floor(whole / 60));
		const seconds = whole % 60;
		return [duration, seconds ? `${NUMBERS.format(seconds)}s` : ''].filter(Boolean).join(' ') || '0s';
	}
	const trimmed = unit.trim();
	return NUMBERS.format(n) + (trimmed.length > 1 ? ' ' : '') + trimmed;
}

export function formatSpan(spanMinutes: number): string {
	return formatValue(Math.round(spanMinutes * 60), { unit: 's' });
}

export function compactLabel(value: number, unit = ''): string {
	if (unit === 's') {
		return `${Math.floor(value / 3600)}:${String(Math.floor(value / 60) % 60).padStart(2, '0')}`;
	}
	return COMPACT_NUMBERS.format(value);
}

export function dayLabel(
	name: string,
	value: number | null,
	metric: Pick<MeasuredMetric, 'unit' | 'dailyTarget' | 'targetOp'>,
	i: number
): string {
	const goal = metric.dailyTarget?.[i];
	const prefix = formatTargetPrefix(metric.targetOp);
	return (
		name +
		' · ' +
		(value == null ? 'No reading' : formatValue(value, metric)) +
		(goal == null ? '' : ' · Goal ' + prefix + formatValue(goal, metric))
	);
}

export function splitParagraphs(value: string): string[] {
	return value
		.trim()
		.split(/\r?\n\s*\n/)
		.map((part) => part.trim())
		.filter(Boolean);
}

export interface JournalView {
	data: JournalData;
	weeks: Pick<ParsedWeek, 'id' | 'title' | 'url' | 'start' | 'metrics' | 'baseline' | 'revisionCount'>[];
	latestId: string;
	label: string;
	today: number;
	baselinePages: Record<string, BaselinePage>;
	live?: boolean;
}

export function hydrateJournal(view: JournalView): ParsedJournal {
	const {data, label, today} = view;
	const weeks = view.weeks.map(week => ({...data.weeks[week.id], ...week}));
	const latest = weeks.find(week => week.id === view.latestId) ?? null;
	return {data, weeks, latest, label, today, live: Boolean(view.live), baselinePages: new Map(Object.entries(view.baselinePages))};
}

export function buildMetricChart(metric: MeasuredMetric, prior: MeasuredMetric | undefined, days: string[]): MetricChartModel {
	const { values, unit, target, dailyTarget, targetOp } = metric;
	const isWeekly = metric.scope === 'weekly' || metric.chart === 'none' || values.length === 0;
	const hasPriorValue =
		prior != null &&
		(prior.scope === 'weekly'
			? prior.value != null
			: prior.values.length === days.length && prior.values.every((v) => typeof v === 'number' && Number.isFinite(v)));
	const comparison =
		dailyTarget != null
			? (metric.goal ?? null)
			: (target ?? (hasPriorValue ? prior!.value : null));
	const comparisonLabel =
		dailyTarget != null
			? 'Daily goal'
			: target != null
				? isWeekly
					? 'Weekly target'
					: 'Target'
				: 'Last week';
	const comparisonPrefix = dailyTarget != null || target != null ? formatTargetPrefix(targetOp) : '';
	const chart: ChartKind = isWeekly ? 'none' : (metric.chart ?? 'bar');
	if (chart === 'none') {
		return {
			chart: 'none',
			comparison,
			comparisonLabel,
			comparisonPrefix,
			zeroFraction: 0,
			scale: 1,
			linePath: '',
			bars: []
		};
	}
	const {scale, zeroFraction, linePath} = metric.plot;
	const bars: ChartDayBar[] = values.map((v, i) => {
		const label = formatValue(v, metric);
		const {height, showMark} = metric.plot.days[i];
		return {
			dayLabel: days[i],
			value: v,
			label,
			shortLabel: v != null && label.length > 4 ? compactLabel(v, unit) : null,
			height,
			showMark,
			unrecorded: v == null,
			negative: v != null && v < 0,
			tooltip: dayLabel(days[i], v, metric, i)
		};
	});

	return {
		chart,
		comparison,
		comparisonLabel,
		comparisonPrefix,
		zeroFraction,
		scale,
		linePath,
		bars
	};
}

export function archiveQuery(value: string): { query: string; id: string | undefined } {
	const query = value.trim().toLowerCase().replace(/\s+/g, ' ');
	const path = query.split(/[?#]/, 1)[0];
	const id = path.match(/(?:^|\/)(\d{4}-w\d{2})\/?$/)?.[1];
	return { query, id };
}

export function matchesArchiveQuery(week: ParsedWeek, rawQuery: string): boolean {
	const { query, id } = archiveQuery(rawQuery);
	if (!query) return true;
	if (id) return week.id === id;
	const haystack = [
		week.id,
		weekRange(week.start),
		week.title,
		`Week ${Number(week.id.slice(6))}`,
		week.hypothesis,
		week.background,
		week.method,
		week.measurement,
		week.reviewPlan,
		week.limitations,
		week.discussion,
		...week.metrics.map((m) => m.name)
	]
		.filter(Boolean)
		.join(' ')
		.toLowerCase()
		.replace(/\s+/g, ' ');
	return haystack.includes(query);
}

function parseMinutes(time: string): number {
	if (!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(time)) throw new Error(`Invalid local time ${time}`);
	return Number(time.slice(0, 2)) * 60 + Number(time.slice(3));
}

function normalizeObservation(entry: ObservationRecordInput): TimedObservation {
	const { day, time, end, durationSeconds } = entry;
	if (durationSeconds != null && (!Number.isInteger(durationSeconds) || durationSeconds < 0 || entry.durationMinutes != null)) {
		throw new Error('Invalid duration in seconds');
	}
	const durationMinutes = durationSeconds == null ? entry.durationMinutes : durationSeconds / 60;
	if (!time && !end) return { ...entry, duration: '' };
	const at = parseMinutes((time || end)!);
	if (durationMinutes != null && (!Number.isFinite(durationMinutes) || durationMinutes < 0 || (time && end))) {
		throw new Error('Provide a duration with one timestamp');
	}
	const span = time && end ? (parseMinutes(end) - at + MINUTES_PER_DAY) % MINUTES_PER_DAY : (durationMinutes ?? 0);
	const start = (day - 1) * MINUTES_PER_DAY + at - (time ? 0 : span);
	const duration = span ? formatSpan(span) : '';
	return { ...entry, start, span, duration };
}

function packLanes(events: TrackEvent[]): number {
	let lanes: number[] = [];
	let width = 1;
	const groups: { events: TrackEvent[]; lanes: number[] }[] = [];
	let currentGroup: { events: TrackEvent[]; lanes: number[] } | null = null;

	for (const event of events.sort((a, b) => a.start - b.start)) {
		if (lanes.every((end) => end <= event.start)) {
			lanes = [];
			currentGroup = { events: [], lanes };
			groups.push(currentGroup);
		}
		const free = lanes.findIndex((end) => end <= event.start);
		event.lane = free < 0 ? lanes.length : free;
		lanes[event.lane] = event.until;
		currentGroup?.events.push(event);
		width = Math.max(width, lanes.length);
	}
	for (const group of groups) {
		for (const event of group.events) {
			event.lanes = group.lanes.length;
		}
	}
	return width;
}

export function buildTimelineModel(
	week: ParsedWeek,
	days: string[],
	records: WeekRecordsFile | null | undefined,
	today: number,
	measures: Record<string, MeasureDefinition> = {}
): WeekTimelineModel {
	if (records && records.week !== week.id) throw new Error(`Check observations for ${week.id}`);

	const metricByKey = new Map<string, MeasuredMetric>();
	for (const m of week.metrics) metricByKey.set(m.key, m);

	const sourceByMetric = new Map<
		string,
		{ name: string; summary?: 'count' | 'duration'; readings?: (number | null)[]; byDay: Record<number, TimedObservation[]> }
	>();
	for (const src of records?.sources ?? []) {
		if (!isNonEmptyText(src.name) || src.records.some((r) => !Number.isInteger(r.day) || !days[r.day - 1] || !isNonEmptyText(r.title))) {
			throw new Error(`Invalid record in ${src.name}`);
		}
		if (!src.metric || sourceByMetric.has(src.metric)) continue;
		const byDay: Record<number, TimedObservation[]> = {};
		for (const rec of src.records.map(normalizeObservation)) {
			(byDay[rec.day] ??= []).push(rec);
		}
		sourceByMetric.set(src.metric, { name: src.name, summary: src.summary, readings: src.readings, byDay });
	}

	const uniqueKeys = (list: string[]): string[] => {
		const seen = new Set<string>();
		const out: string[] = [];
		for (const raw of list) {
			const k = raw.trim();
			if (!k || seen.has(k)) continue;
			seen.add(k);
			out.push(k);
		}
		return out;
	};

	const resultKeys = uniqueKeys(week.metrics.map((m) => m.key));
	const highlightKeys = week.highlightedMetrics?.length
		? uniqueKeys(week.highlightedMetrics)
		: resultKeys;
	const allDataKeys = week.allDataMetrics?.length
		? uniqueKeys(week.allDataMetrics)
		: uniqueKeys([...resultKeys, ...highlightKeys]);

	const calendar: CalendarDay[] = days.map((label, i) => ({
		label,
		date: DATES.format(week.start + i * DAY_MS)
	}));

	const buildColumn = (key: string, colIndex: number, idPrefix: string): TimelineColumnModel => {
		const metric = metricByKey.get(key);
		const src = sourceByMetric.get(key);
		const def = metric ?? measures[key];
		const displayName = src?.name ?? def?.name ?? key;
		const byDay = src?.byDay ?? {};

		const cells: DailyCellModel[] = calendar.map(({ date }, i) => {
			const entries = byDay[i + 1] ?? [];
			let reading: string | null = null;
			if (metric && metric.values.length > i) {
				reading = metric.values[i] == null ? null : formatValue(metric.values[i], metric);
			} else if (entries.length) {
				const readingValue = src?.readings?.[i];
				if (readingValue != null && def) {
					reading = formatValue(readingValue, def);
				} else if (def?.unit === 's' && entries.every((e) => e.span != null)) {
					reading = formatSpan(entries.reduce((sum, e) => sum + (e.span ?? 0), 0));
				} else if (src?.summary === 'duration' && entries.every((e) => e.span != null)) {
					reading = formatSpan(entries.reduce((sum, e) => sum + (e.span ?? 0), 0));
				} else if (src?.summary === 'count' || def) {
					reading = NUMBERS.format(entries.length);
				}
			}
			if (reading && entries.some((e) => e.inferred != null)) {
				reading += ' (inferred)';
			}
			const first = entries[0];
			const displayLabel =
				reading ?? (first ? [first.title, first.duration].filter(Boolean).join(' · ') : '—');
			const moreCount = !reading && entries.length > 1 ? entries.length - 1 : 0;
			return {
				id: `${idPrefix}-${i}-${colIndex}`,
				name: displayName,
				metric,
				date,
				summary: src?.summary,
				entries,
				reading,
				displayLabel,
				moreCount,
				hasMedia: entries.some((e) => (e.media?.length ?? 0) > 0),
				empty: entries.length === 0 && !reading
			};
		});

		return {
			name: displayName,
			metric,
			summary: src?.summary,
			cells
		};
	};

	const columns: TimelineColumnModel[] = allDataKeys.map((key, j) => buildColumn(key, j, 'records'));
	const highlightColumns: TimelineColumnModel[] = highlightKeys.map((key, j) =>
		buildColumn(key, j, 'highlights')
	);

	const startedCalendar = calendar.filter((_, i) => week.start + i * DAY_MS <= today);
	const tracks: SourceTrackModel[] = columns.map((col) => {
		const events: TrackEvent[] = [];
		const untimed: UntimedEntry[] = [];
		for (const cell of col.cells.slice(0, startedCalendar.length)) {
			if (!cell.entries.length && cell.reading) {
				untimed.push({ text: `${cell.date} · ${cell.reading}`, clickable: false });
			}
			for (const [index, entry] of cell.entries.entries()) {
				if (entry.start == null) {
					untimed.push({ cellId: cell.id, entryIndex: index, text: `${cell.date} · ${entry.title}`, clickable: true });
					continue;
				}
				const span = entry.span ?? 0;
				const iso = span ? `PT${Number.isInteger(span) ? `${span}M` : `${Math.round(span * 60)}S`}` : '';
				const shortDuration = span ? formatDuration(Math.floor(span)) || formatSpan(span) : '';
				events.push({
					start: entry.start,
					span,
					until: entry.start + Math.max(TAP_MINUTES, span),
					lane: 0,
					lanes: 1,
					cellId: cell.id,
					entryIndex: index,
					title: entry.title,
					label: [cell.date, entry.title, entry.duration].filter(Boolean).join(' · '),
					duration: entry.duration,
					isoDuration: iso,
					shortDuration,
					isPoint: span === 0
				});
			}
		}
		return { events, untimed, width: packLanes(events) };
	});

	let firstTrackIndex = -1;
	let earliestStart = Infinity;
	let before = 0;
	let after = 0;
	tracks.forEach((track, idx) => {
		for (const ev of track.events) {
			if (ev.start < earliestStart) {
				earliestStart = ev.start;
				firstTrackIndex = idx;
			}
			before = Math.max(before, -ev.start);
			after = Math.max(after, ev.until - startedCalendar.length * MINUTES_PER_DAY);
		}
	});

	return {
		columns,
		highlightColumns,
		calendar,
		startedCalendar,
		tracks,
		hasClock: firstTrackIndex >= 0,
		firstTrackIndex,
		before,
		after,
		hasUntimed: tracks.some((t) => t.untimed.length > 0)
	};
}
