import type { AuthoredItem } from './api/types';

export const TIME_STREAM_ID = 'time_entries';
export const TIME_PROJECTS_PREF_KEY = 'time_projects';

export const PROJECT_COLORS = [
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
] as const;

export interface TimeProject {
	name: string;
	color: string;
	archived?: boolean;
}

export interface TimeEntry {
	id: string;
	revision: string;
	description: string;
	startMs: number;
	endMs: number | null;
	startISO: string;
	endISO: string | null;
	project: string;
	projectColor: string;
	body: string;
	item: AuthoredItem;
}

export interface EntryGroup {
	key: string;
	description: string;
	project: string;
	projectColor: string;
	entries: TimeEntry[];
	totalMs: number;
	startMs: number;
	endMs: number | null;
}

export interface DayGroup {
	dayKey: string;
	label: string;
	totalMs: number;
	groups: EntryGroup[];
	entries: TimeEntry[];
}

export type SummaryPeriod = 'today' | 'week' | 'month' | '30d';

export interface ProjectSummary {
	name: string;
	color: string;
	durationMs: number;
	percent: number;
	entryCount: number;
}

export interface DayBar {
	dayKey: string;
	label: string;
	durationMs: number;
}

export interface TimeSummary {
	totalMs: number;
	entryCount: number;
	byProject: ProjectSummary[];
	byDay: DayBar[];
}

const HEX_COLOR_RE = /^#[0-9a-fA-F]{6}$/;

export function normalizeProjectColor(color: unknown, fallbackName = ''): string {
	if (typeof color === 'string' && HEX_COLOR_RE.test(color.trim())) {
		return color.trim().toLowerCase();
	}
	if (!fallbackName) return PROJECT_COLORS[0];
	let hash = 0;
	for (let i = 0; i < fallbackName.length; i++) {
		hash = (hash * 31 + fallbackName.charCodeAt(i)) >>> 0;
	}
	return PROJECT_COLORS[hash % PROJECT_COLORS.length];
}

export function parseTimeEntry(item: AuthoredItem): TimeEntry | null {
	if (!item || item.deleted || item.stream_id !== TIME_STREAM_ID) return null;
	const fields = item.fields || {};
	const startRaw = typeof fields.start_time === 'string' ? fields.start_time : '';
	const startMs = Date.parse(startRaw);
	if (!Number.isFinite(startMs)) return null;

	let endMs: number | null = null;
	let endISO: string | null = null;
	if (typeof fields.end_time === 'string' && fields.end_time.trim() !== '') {
		const parsedEnd = Date.parse(fields.end_time);
		if (Number.isFinite(parsedEnd)) {
			endMs = Math.max(startMs, parsedEnd);
			endISO = fields.end_time;
		}
	}

	const description = typeof fields.title === 'string' ? fields.title.trim() : '';
	const project = typeof fields.project === 'string' ? fields.project.trim() : '';
	const projectColor = project
		? normalizeProjectColor(fields.project_color, project)
		: '';

	return {
		id: item.id,
		revision: item.revision,
		description,
		startMs,
		endMs,
		startISO: startRaw,
		endISO,
		project,
		projectColor,
		body: item.body || '',
		item
	};
}

export function entryDurationMs(entry: Pick<TimeEntry, 'startMs' | 'endMs'>, nowMs: number): number {
	const end = entry.endMs ?? nowMs;
	return Math.max(0, end - entry.startMs);
}

export function formatTimerClock(ms: number): string {
	const totalSec = Math.max(0, Math.floor(ms / 1000));
	const hours = Math.floor(totalSec / 3600);
	const minutes = Math.floor((totalSec % 3600) / 60);
	const seconds = totalSec % 60;
	const mm = String(minutes).padStart(2, '0');
	const ss = String(seconds).padStart(2, '0');
	return `${hours}:${mm}:${ss}`;
}

export function formatCompactDuration(ms: number): string {
	const totalSec = Math.max(0, Math.floor(ms / 1000));
	if (totalSec === 0) return '0m';
	if (totalSec < 60) return `${totalSec}s`;
	const totalMin = Math.floor(totalSec / 60);
	const hours = Math.floor(totalMin / 60);
	const minutes = totalMin % 60;
	if (hours === 0) return `${minutes}m`;
	if (minutes === 0) return `${hours}h`;
	return `${hours}h ${minutes}m`;
}

export function formatTimeOfDay(ms: number): string {
	const d = new Date(ms);
	const hh = String(d.getHours()).padStart(2, '0');
	const mm = String(d.getMinutes()).padStart(2, '0');
	return `${hh}:${mm}`;
}

export function localDateKey(ms: number): string {
	const d = new Date(ms);
	const y = d.getFullYear();
	const m = String(d.getMonth() + 1).padStart(2, '0');
	const day = String(d.getDate()).padStart(2, '0');
	return `${y}-${m}-${day}`;
}

export function formatDayHeader(dayKey: string, nowMs = Date.now()): string {
	const todayKey = localDateKey(nowMs);
	if (dayKey === todayKey) return 'Today';
	const yesterday = new Date(nowMs);
	yesterday.setDate(yesterday.getDate() - 1);
	if (dayKey === localDateKey(yesterday.getTime())) return 'Yesterday';
	const [y, m, d] = dayKey.split('-').map(Number);
	const date = new Date(y, (m || 1) - 1, d || 1);
	const sameYear = date.getFullYear() === new Date(nowMs).getFullYear();
	return new Intl.DateTimeFormat(undefined, {
		weekday: 'short',
		day: 'numeric',
		month: 'short',
		...(sameYear ? {} : { year: 'numeric' })
	}).format(date);
}

/**
 * Parses human-friendly Toggl duration inputs:
 * "1h 30m", "45m", "1.5h", "1:30", "0:45:15", "90" (minutes).
 */
export function parseDurationInput(raw: string): number | null {
	const text = raw.trim().toLowerCase();
	if (!text) return null;

	// HH:MM:SS or HH:MM
	const colonMatch = text.match(/^(\d{1,3}):(\d{1,2})(?::(\d{1,2}))?$/);
	if (colonMatch) {
		const h = Number(colonMatch[1]);
		const m = Number(colonMatch[2]);
		const s = colonMatch[3] ? Number(colonMatch[3]) : 0;
		if (m >= 60 || s >= 60) return null;
		const totalMs = (h * 3600 + m * 60 + s) * 1000;
		return totalMs >= 0 ? totalMs : null;
	}

	// Plain number = minutes
	if (/^\d+(?:\.\d+)?$/.test(text)) {
		const mins = Number(text);
		return Number.isFinite(mins) && mins >= 0 ? Math.round(mins * 60_000) : null;
	}

	// Unit tokens: 1h 30m 15s, 1.5h, 45m
	const tokenRe = /(\d+(?:\.\d+)?)\s*(h|hr|hrs|hour|hours|m|min|mins|minute|minutes|s|sec|secs|second|seconds)\b/g;
	let totalMs = 0;
	let matched = false;
	let consumed = text;
	for (const match of text.matchAll(tokenRe)) {
		matched = true;
		const val = Number(match[1]);
		const unit = match[2];
		if (!Number.isFinite(val)) return null;
		if (unit.startsWith('h')) totalMs += val * 3_600_000;
		else if (unit.startsWith('m')) totalMs += val * 60_000;
		else totalMs += val * 1_000;
		consumed = consumed.replace(match[0], '');
	}
	if (!matched || consumed.trim() !== '') return null;
	return Math.round(totalMs);
}

/** Parses local YYYY-MM-DD + HH:MM (or HH:MM:SS) into a Date. */
export function parseTimeOnDate(dateISO: string, timeText: string): Date | null {
	const dateMatch = dateISO.trim().match(/^(\d{4})-(\d{2})-(\d{2})$/);
	const timeMatch = timeText.trim().match(/^(\d{1,2}):(\d{2})(?::(\d{2}))?$/);
	if (!dateMatch || !timeMatch) return null;
	const y = Number(dateMatch[1]);
	const mo = Number(dateMatch[2]);
	const d = Number(dateMatch[3]);
	const hh = Number(timeMatch[1]);
	const mm = Number(timeMatch[2]);
	const ss = timeMatch[3] ? Number(timeMatch[3]) : 0;
	if (mo < 1 || mo > 12 || d < 1 || d > 31 || hh > 23 || mm > 59 || ss > 59) return null;
	const out = new Date(y, mo - 1, d, hh, mm, ss, 0);
	if (out.getFullYear() !== y || out.getMonth() !== mo - 1 || out.getDate() !== d) return null;
	return out;
}

export const TIMER_TIME_OFFSETS_MIN = [2, 5, 10, 15, 30, 60] as const;
export const STOP_EARLIER_OFFSETS_MIN = TIMER_TIME_OFFSETS_MIN;

export function formatStopOffsetLabel(minutes: number): string {
	if (minutes >= 60 && minutes % 60 === 0) {
		return `-${minutes / 60}h`;
	}
	return `-${minutes}m`;
}

/** Returns end timestamp for a negative minute offset, or null if it precedes timer start. */
export function computeOffsetEndMs(startMs: number, nowMs: number, offsetMin: number): number | null {
	const endMs = nowMs - offsetMin * 60_000;
	return endMs > startMs ? endMs : null;
}

/** Returns start timestamp for a negative minute offset (clamped to optional lower bound). */
export function computeOffsetStartMs(nowMs: number, offsetMin: number): number {
	return nowMs - offsetMin * 60_000;
}

/**
 * Resolves a custom clock or negative-offset input ("19:20", "-12m", "-1h 15m", "15m", "20")
 * into an epoch ms <= nowMs (and >= options.minMs when specified).
 */
export function resolveTimerClockInput(
	raw: string,
	nowMs: number,
	options: { minMs?: number; minError?: string } = {}
): { timeMs: number } | { error: string } {
	const text = raw.trim();
	if (!text) return { error: 'Use HH:MM or -10m.' };

	let timeMs: number | null = null;
	if (text.startsWith('-') || text.startsWith('−')) {
		const durMs = parseDurationInput(text.slice(1));
		if (durMs === null) return { error: 'Use HH:MM or -10m.' };
		timeMs = nowMs - durMs;
	} else if (/^\d{1,2}:\d{2}(?::\d{2})?$/.test(text)) {
		const todayParsed = parseTimeOnDate(localDateKey(nowMs), text);
		if (!todayParsed) return { error: 'Use HH:MM or -10m.' };
		if (todayParsed.getTime() <= nowMs) {
			timeMs = todayParsed.getTime();
		} else {
			// Handle cross-midnight runs (e.g. started 23:30, now 00:20, clock 23:50).
			const yesterday = new Date(nowMs);
			yesterday.setDate(yesterday.getDate() - 1);
			const prevParsed = parseTimeOnDate(localDateKey(yesterday.getTime()), text);
			const minBound = options.minMs ?? nowMs - 6 * 3_600_000;
			if (prevParsed && prevParsed.getTime() >= minBound && prevParsed.getTime() <= nowMs) {
				timeMs = prevParsed.getTime();
			} else {
				return { error: 'Cannot be in the future.' };
			}
		}
	} else {
		const durMs = parseDurationInput(text);
		if (durMs === null) return { error: 'Use HH:MM or -10m.' };
		timeMs = nowMs - durMs;
	}

	if (timeMs > nowMs) return { error: 'Cannot be in the future.' };
	if (options.minMs !== undefined && timeMs < options.minMs) {
		return { error: options.minError ?? 'Before timer start.' };
	}
	return { timeMs };
}

/**
 * Resolves a custom stopwatch finish input ("19:20", "-12m", "-1h 15m", "15m", "20")
 * into an epoch ms bounded by [startMs, nowMs].
 */
export function resolveStopEndMs(
	raw: string,
	startMs: number,
	nowMs: number
): { endMs: number } | { error: string } {
	const res = resolveTimerClockInput(raw, nowMs, { minMs: startMs, minError: 'Before timer start.' });
	return 'error' in res ? res : { endMs: res.timeMs };
}

/**
 * Finds the most recent completed entry end time before an optional start bound.
 * Used both for snapping a running/new timer to the previous entry's end and for
 * snapping a finished entry's start time to the entry that preceded it.
 */
export function findPreviousEntryEndMs(
	entries: TimeEntry[],
	options: { excludeId?: string; beforeStartMs?: number; maxEndMs?: number } = {}
): number | null {
	let best: number | null = null;
	for (const entry of entries) {
		if (entry.endMs === null) continue;
		if (options.excludeId && entry.id === options.excludeId) continue;
		if (options.maxEndMs !== undefined && entry.endMs > options.maxEndMs) continue;
		if (options.beforeStartMs !== undefined && entry.startMs >= options.beforeStartMs) continue;
		if (best === null || entry.endMs > best) {
			best = entry.endMs;
		}
	}
	return best;
}

function entryGroupSignature(entry: TimeEntry): string {
	return `${entry.description.toLocaleLowerCase()}|${entry.project.toLocaleLowerCase()}`;
}

export function groupEntriesByDay(
	entries: TimeEntry[],
	nowMs: number,
	options: { groupIdentical?: boolean } = {}
): DayGroup[] {
	const groupIdentical = options.groupIdentical !== false;
	const sorted = [...entries].sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
	const byDay = new Map<string, TimeEntry[]>();
	for (const entry of sorted) {
		const key = localDateKey(entry.startMs);
		const list = byDay.get(key);
		if (list) list.push(entry);
		else byDay.set(key, [entry]);
	}

	const days: DayGroup[] = [];
	for (const [dayKey, dayEntries] of byDay) {
		let dayTotal = 0;
		for (const e of dayEntries) dayTotal += entryDurationMs(e, nowMs);

		const groups: EntryGroup[] = [];
		if (groupIdentical) {
			const groupMap = new Map<string, EntryGroup>();
			for (const entry of dayEntries) {
				// Running entries stay standalone at the top of their day.
				const sig = entry.endMs === null ? `running:${entry.id}` : `${dayKey}:${entryGroupSignature(entry)}`;
				const existing = groupMap.get(sig);
				const dur = entryDurationMs(entry, nowMs);
				if (existing) {
					existing.entries.push(entry);
					existing.totalMs += dur;
					existing.startMs = Math.min(existing.startMs, entry.startMs);
					if (existing.endMs !== null && entry.endMs !== null) {
						existing.endMs = Math.max(existing.endMs, entry.endMs);
					} else {
						existing.endMs = null;
					}
				} else {
					const created: EntryGroup = {
						key: sig,
						description: entry.description,
						project: entry.project,
						projectColor: entry.projectColor,
						entries: [entry],
						totalMs: dur,
						startMs: entry.startMs,
						endMs: entry.endMs
					};
					groupMap.set(sig, created);
					groups.push(created);
				}
			}
		} else {
			for (const entry of dayEntries) {
				groups.push({
					key: entry.id,
					description: entry.description,
					project: entry.project,
					projectColor: entry.projectColor,
					entries: [entry],
					totalMs: entryDurationMs(entry, nowMs),
					startMs: entry.startMs,
					endMs: entry.endMs
				});
			}
		}

		days.push({
			dayKey,
			label: formatDayHeader(dayKey, nowMs),
			totalMs: dayTotal,
			groups,
			entries: dayEntries
		});
	}

	return days.sort((a, b) => b.dayKey.localeCompare(a.dayKey));
}

export function startOfLocalDay(ms: number): number {
	const d = new Date(ms);
	d.setHours(0, 0, 0, 0);
	return d.getTime();
}

export function startOfLocalWeek(ms: number): number {
	const d = new Date(ms);
	d.setHours(0, 0, 0, 0);
	// Monday-first week (ISO standard, matches Toggl default)
	const day = d.getDay();
	const diff = (day + 6) % 7;
	d.setDate(d.getDate() - diff);
	return d.getTime();
}

export function periodBounds(
	period: SummaryPeriod,
	offset = 0,
	nowMs = Date.now()
): { startMs: number; endMs: number; label: string } {
	const todayStart = new Date(startOfLocalDay(nowMs));
	if (period === 'today') {
		const start = new Date(todayStart);
		start.setDate(start.getDate() + offset);
		const end = new Date(start);
		end.setDate(end.getDate() + 1);
		return {
			startMs: start.getTime(),
			endMs: end.getTime(),
			label: formatDayHeader(localDateKey(start.getTime()), nowMs)
		};
	}
	if (period === 'week') {
		const start = new Date(startOfLocalWeek(nowMs));
		start.setDate(start.getDate() + offset * 7);
		const end = new Date(start);
		end.setDate(end.getDate() + 7);
		const lastDay = new Date(end.getTime() - 1);
		const fmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' });
		const label =
			offset === 0
				? 'This week'
				: offset === -1
					? 'Last week'
					: `${fmt.format(start)} – ${fmt.format(lastDay)}`;
		return { startMs: start.getTime(), endMs: end.getTime(), label };
	}
	if (period === 'month') {
		const start = new Date(todayStart.getFullYear(), todayStart.getMonth() + offset, 1);
		const end = new Date(start.getFullYear(), start.getMonth() + 1, 1);
		const label = new Intl.DateTimeFormat(undefined, {
			month: 'long',
			...(start.getFullYear() === todayStart.getFullYear() ? {} : { year: 'numeric' })
		}).format(start);
		return { startMs: start.getTime(), endMs: end.getTime(), label };
	}
	// 30d rolling
	const end = new Date(todayStart);
	end.setDate(end.getDate() + 1 + offset * 30);
	const start = new Date(end);
	start.setDate(start.getDate() - 30);
	const fmt = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' });
	const label =
		offset === 0
			? 'Last 30 days'
			: `${fmt.format(start)} – ${fmt.format(new Date(end.getTime() - 1))}`;
	return { startMs: start.getTime(), endMs: end.getTime(), label };
}

export function buildTimeSummary(
	entries: TimeEntry[],
	startMs: number,
	endMs: number,
	nowMs: number
): TimeSummary {
	let totalMs = 0;
	let entryCount = 0;

	const projectMap = new Map<string, { name: string; color: string; durationMs: number; entryCount: number }>();
	const dayMap = new Map<string, number>();

	// Seed every calendar day in range so the chart has no gaps
	const cursor = new Date(startOfLocalDay(startMs));
	const lastMs = Math.max(startMs, endMs - 1);
	let safety = 0;
	while (cursor.getTime() <= lastMs && safety < 62) {
		dayMap.set(localDateKey(cursor.getTime()), 0);
		cursor.setDate(cursor.getDate() + 1);
		safety++;
	}

	for (const entry of entries) {
		const eStart = entry.startMs;
		const eEnd = entry.endMs ?? nowMs;
		const clippedStart = Math.max(eStart, startMs);
		const clippedEnd = Math.min(eEnd, endMs);
		const dur = Math.max(0, clippedEnd - clippedStart);
		if (dur <= 0 && (eStart < startMs || eStart >= endMs)) continue;

		entryCount++;
		totalMs += dur;

		const projName = entry.project || 'No project';
		const projKey = projName.toLocaleLowerCase();
		const projColor = entry.project ? entry.projectColor : '#757780';
		const prevProj = projectMap.get(projKey);
		if (prevProj) {
			prevProj.durationMs += dur;
			prevProj.entryCount++;
		} else {
			projectMap.set(projKey, { name: projName, color: projColor, durationMs: dur, entryCount: 1 });
		}

		const dayKey = localDateKey(clippedStart);
		dayMap.set(dayKey, (dayMap.get(dayKey) || 0) + dur);
	}

	const byProject: ProjectSummary[] = [...projectMap.values()]
		.sort((a, b) => b.durationMs - a.durationMs || a.name.localeCompare(b.name))
		.map((p) => ({
			...p,
			percent: totalMs > 0 ? Math.round((p.durationMs / totalMs) * 100) : 0
		}));

	const dayFmt = new Intl.DateTimeFormat(undefined, { weekday: 'short', day: 'numeric' });
	const byDay: DayBar[] = [...dayMap.entries()]
		.sort(([a], [b]) => a.localeCompare(b))
		.map(([dayKey, durationMs]) => {
			const [y, m, d] = dayKey.split('-').map(Number);
			return {
				dayKey,
				label: dayFmt.format(new Date(y, (m || 1) - 1, d || 1)),
				durationMs
			};
		});

	return { totalMs, entryCount, byProject, byDay };
}

export function extractSavedProjects(
	preferences: Record<string, unknown> | undefined
): { revision: string; projects: TimeProject[] } {
	const raw = preferences?.[TIME_PROJECTS_PREF_KEY];
	if (!raw || typeof raw !== 'object' || Array.isArray(raw)) {
		return { revision: '', projects: [] };
	}
	const envelope = raw as Record<string, unknown>;
	const revision = typeof envelope.revision === 'string' ? envelope.revision : '';
	const value = (envelope.value && typeof envelope.value === 'object'
		? envelope.value
		: envelope) as Record<string, unknown>;
	const list = Array.isArray(value.projects) ? value.projects : [];
	const seen = new Set<string>();
	const projects: TimeProject[] = [];
	for (const item of list) {
		if (!item || typeof item !== 'object') continue;
		const obj = item as Record<string, unknown>;
		const name = typeof obj.name === 'string' ? obj.name.trim().slice(0, 120) : '';
		if (!name) continue;
		const key = name.toLocaleLowerCase();
		if (seen.has(key)) continue;
		seen.add(key);
		projects.push({
			name,
			color: normalizeProjectColor(obj.color, name),
			...(obj.archived === true ? { archived: true } : {})
		});
	}
	return { revision, projects };
}

export function mergeProjects(saved: TimeProject[], entries: TimeEntry[]): TimeProject[] {
	const seen = new Set<string>();
	const out: TimeProject[] = [];
	for (const proj of saved) {
		const name = proj.name.trim();
		if (!name || proj.archived) continue;
		const key = name.toLocaleLowerCase();
		if (seen.has(key)) continue;
		seen.add(key);
		out.push({ name, color: normalizeProjectColor(proj.color, name) });
	}
	for (const entry of entries) {
		const name = entry.project.trim();
		if (!name) continue;
		const key = name.toLocaleLowerCase();
		if (seen.has(key)) continue;
		seen.add(key);
		out.push({ name, color: normalizeProjectColor(entry.projectColor, name) });
	}
	return out;
}

export function recentSuggestions(
	entries: TimeEntry[],
	query: string,
	limit = 6
): TimeEntry[] {
	const needle = query.trim().toLocaleLowerCase();
	const seen = new Set<string>();
	const out: TimeEntry[] = [];
	for (const entry of entries) {
		if (!entry.description && !entry.project) continue;
		if (needle) {
			const haystack = `${entry.description} ${entry.project}`.toLocaleLowerCase();
			if (!haystack.includes(needle)) continue;
		}
		const sig = entryGroupSignature(entry);
		if (seen.has(sig)) continue;
		seen.add(sig);
		out.push(entry);
		if (out.length >= limit) break;
	}
	return out;
}

/** Returns up to `limit` unique recent activities, excluding the currently running activity if identical. */
export function quickRecentActivities(
	entries: TimeEntry[],
	active: TimeEntry | null,
	limit = 5
): TimeEntry[] {
	const activeSig = active && (active.description || active.project) ? entryGroupSignature(active) : null;
	const list = recentSuggestions(entries, '', limit + 1);
	return (activeSig ? list.filter((e) => entryGroupSignature(e) !== activeSig) : list).slice(0, limit);
}

function csvCell(value: string): string {
	if (/[",\n\r]/.test(value)) {
		return `"${value.replace(/"/g, '""')}"`;
	}
	return value;
}

export function exportEntriesCSV(entries: TimeEntry[], nowMs = Date.now()): string {
	const header = [
		'Description',
		'Project',
		'Start date',
		'Start time',
		'End date',
		'End time',
		'Duration'
	];
	const rows = [header.join(',')];
	for (const e of entries) {
		const end = e.endMs ?? nowMs;
		const startDate = localDateKey(e.startMs);
		const endDate = localDateKey(end);
		const startTime = new Date(e.startMs).toTimeString().slice(0, 8);
		const endTime = new Date(end).toTimeString().slice(0, 8);
		rows.push(
			[
				e.description,
				e.project,
				startDate,
				startTime,
				endDate,
				endTime,
				formatTimerClock(entryDurationMs(e, nowMs))
			]
				.map(csvCell)
				.join(',')
		);
	}
	return rows.join('\n');
}
