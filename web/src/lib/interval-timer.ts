export const INTERVAL_TIMER_PREF_KEY = 'interval_timer';
export const MIN_INTERVAL_MINUTES = 1;
export const MAX_INTERVAL_MINUTES = 1440;
export const INTERVAL_PRESETS = [5, 10, 15, 30, 60] as const;

export type IntervalAction = 'audio' | 'video' | 'note' | 'mood';

export interface IntervalActionSpec {
	id: IntervalAction;
	label: string;
	icon: 'mic' | 'video' | 'file-text' | 'smile';
}

export const INTERVAL_ACTIONS: readonly IntervalActionSpec[] = [
	{ id: 'audio', label: 'Audio', icon: 'mic' },
	{ id: 'video', label: 'Video', icon: 'video' },
	{ id: 'note', label: 'Note', icon: 'file-text' },
	{ id: 'mood', label: 'Mood', icon: 'smile' }
];

const ACTION_ORDER: readonly IntervalAction[] = ['audio', 'video', 'note', 'mood'];
const CAPTURE_ORDER: readonly IntervalAction[] = ['audio', 'video', 'mood', 'note'];

export interface IntervalTimerConfig {
	id: string;
	enabled: boolean;
	intervalMinutes: number;
	actions: IntervalAction[];
	startedAt: string;
}

export function defaultIntervalTimer(): IntervalTimerConfig {
	return {
		id: '',
		enabled: false,
		intervalMinutes: 5,
		actions: ['audio'],
		startedAt: ''
	};
}

export function clampIntervalMinutes(value: number): number {
	if (!Number.isFinite(value)) return 5;
	return Math.max(MIN_INTERVAL_MINUTES, Math.min(MAX_INTERVAL_MINUTES, Math.round(value)));
}

export function normalizeIntervalActions(raw: unknown): IntervalAction[] {
	if (!Array.isArray(raw)) return [];
	const present = new Set<IntervalAction>();
	for (const entry of raw) {
		if (typeof entry !== 'string') continue;
		const clean = entry.trim().toLowerCase();
		if (clean === 'audio' || clean === 'video' || clean === 'note' || clean === 'mood') {
			present.add(clean);
		}
	}
	return ACTION_ORDER.filter((a) => present.has(a));
}

export function extractIntervalTimer(prefs: Record<string, unknown> | undefined): {
	revision: string;
	config: IntervalTimerConfig;
} {
	const raw = prefs?.[INTERVAL_TIMER_PREF_KEY];
	if (!raw || typeof raw !== 'object') {
		return { revision: '', config: defaultIntervalTimer() };
	}
	const entry = raw as Record<string, unknown>;
	const revision = typeof entry.revision === 'string' ? entry.revision : '';
	const val = (entry.value && typeof entry.value === 'object' ? entry.value : entry) as Record<string, unknown>;
	const actions = normalizeIntervalActions(val.actions);
	const rawMinutes = typeof val.interval_minutes === 'number' ? val.interval_minutes : Number(val.interval_minutes);
	const intervalMinutes = Number.isFinite(rawMinutes) && rawMinutes >= MIN_INTERVAL_MINUTES
		? clampIntervalMinutes(rawMinutes)
		: 5;
	const id = typeof val.id === 'string' ? val.id.trim() : '';
	const startedAt = typeof val.started_at === 'string' ? val.started_at.trim() : '';
	const enabled = Boolean(val.enabled) && actions.length > 0 && Boolean(id) && Number.isFinite(Date.parse(startedAt));
	return {
		revision,
		config: {
			id,
			enabled,
			intervalMinutes,
			actions: actions.length > 0 ? actions : ['audio'],
			startedAt
		}
	};
}

export function isIntervalTimerRunning(config: IntervalTimerConfig): boolean {
	return (
		config.enabled &&
		Boolean(config.id) &&
		config.intervalMinutes >= MIN_INTERVAL_MINUTES &&
		config.actions.length > 0 &&
		Number.isFinite(Date.parse(config.startedAt))
	);
}

export function intervalNextFireMs(config: IntervalTimerConfig, nowMs: number): number | null {
	if (!isIntervalTimerRunning(config)) return null;
	const startedMs = Date.parse(config.startedAt);
	if (!Number.isFinite(startedMs)) return null;
	const intervalMs = config.intervalMinutes * 60_000;
	const elapsed = nowMs - startedMs;
	if (elapsed < intervalMs) return startedMs + intervalMs;
	const cycle = Math.floor(elapsed / intervalMs);
	return startedMs + (cycle + 1) * intervalMs;
}

export function intervalRemainingMs(config: IntervalTimerConfig, nowMs: number): number {
	const next = intervalNextFireMs(config, nowMs);
	if (next === null) return 0;
	return Math.max(0, next - nowMs);
}

export function formatIntervalCountdown(ms: number): string {
	const totalSec = Math.max(0, Math.ceil(ms / 1000));
	const h = Math.floor(totalSec / 3600);
	const m = Math.floor((totalSec % 3600) / 60);
	const s = totalSec % 60;
	const pad = (n: number) => String(n).padStart(2, '0');
	return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

export function parseCaptureActionsParam(raw: string | null): IntervalAction[] {
	if (!raw) return [];
	const parts = raw.split(',').map((s) => s.trim().toLowerCase());
	const present = new Set<IntervalAction>();
	for (const p of parts) {
		if (p === 'audio' || p === 'video' || p === 'note' || p === 'mood') {
			present.add(p);
		}
	}
	return CAPTURE_ORDER.filter((a) => present.has(a));
}
