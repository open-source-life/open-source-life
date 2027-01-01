import { createStableItemId, type OslApiClient } from '../api/client';
import type { AuthoredItem, MutationOperation, OperationResult, SSEInvalidation, StreamDefinition } from '../api/types';
import {
	clampIntervalMinutes,
	defaultIntervalTimer,
	extractIntervalTimer,
	INTERVAL_TIMER_PREF_KEY,
	intervalRemainingMs,
	isIntervalTimerRunning,
	normalizeIntervalActions,
	type IntervalAction,
	type IntervalTimerConfig
} from '../interval-timer';
import {
	entryDurationMs,
	extractSavedProjects,
	findPreviousEntryEndMs,
	formatTimeOfDay,
	formatTimerClock,
	mergeProjects,
	normalizeProjectColor,
	parseTimeEntry,
	quickRecentActivities,
	startOfLocalDay,
	TIME_PROJECTS_PREF_KEY,
	TIME_STREAM_ID,
	type TimeEntry,
	type TimeProject
} from '../time-tracking';

interface TrackerHost {
	readonly api: OslApiClient;
	readonly canEdit: boolean;
	readonly isOwner: boolean;
	readonly streamsById: Map<string, StreamDefinition>;
	submitOperation(params: {
		kind: MutationOperation['kind'];
		item_id: string;
		base_revision: string;
		payload: Record<string, unknown>;
		silent?: boolean;
		edited_at?: string;
	}): Promise<OperationResult>;
	notify(message: string, tone?: 'neutral' | 'success' | 'warning' | 'error'): void;
	describeError(err: unknown): string;
	onTimeMutation(): void;
}

export interface StartTimerInput {
	description?: string;
	project?: string;
	projectColor?: string;
	startISO?: string;
	body?: string;
}

export interface UpdateEntryInput {
	description?: string;
	project?: string;
	projectColor?: string;
	startISO?: string;
	endISO?: string | null;
	body?: string;
}

export interface ManualEntryInput extends StartTimerInput {
	startISO: string;
	endISO: string;
}

const PAGE_LIMIT = 200;

export class TimeTrackerStore {
	private readonly host: TrackerHost;
	private loadAbort: AbortController | null = null;
	private tickTimer: ReturnType<typeof setInterval> | null = null;
	private lifecycleCleanup: (() => void) | null = null;
	private savedProjectsRevision = '';
	private intervalTimerRevision = '';
	private nextCursor = $state<string | null>(null);
	private defaultDocumentTitle = '';
	private activeWrites = 0;
	private pendingRemoteRefresh = false;

	entries = $state<TimeEntry[]>([]);
	savedProjects = $state<TimeProject[]>([]);
	intervalTimer = $state<IntervalTimerConfig>(defaultIntervalTimer());
	nowMs = $state(Date.now());
	loading = $state(false);
	loadingMore = $state(false);
	loaded = $state(false);
	busy = $state(false);
	intervalBusy = $state(false);
	error = $state<string | null>(null);
	focusTitleSeq = $state(0);
	private focusTitleNeedKeyboard = false;
	private pendingDraftTitle = '';

	requestTitleFocus(options: { draftTitle?: string; showKeyboard?: boolean } = {}) {
		if (options.draftTitle !== undefined) {
			this.pendingDraftTitle = options.draftTitle;
		}
		if (options.showKeyboard) {
			this.focusTitleNeedKeyboard = true;
		}
		this.focusTitleSeq += 1;
	}

	consumePendingDraftTitle(): string {
		const next = this.pendingDraftTitle;
		this.pendingDraftTitle = '';
		return next;
	}

	consumeShowKeyboard(): boolean {
		const next = this.focusTitleNeedKeyboard;
		this.focusTitleNeedKeyboard = false;
		return next;
	}

	hasMore = $derived(Boolean(this.nextCursor));
	runningEntries = $derived(this.entries.filter((e) => e.endMs === null));
	isRunning = $derived(this.runningEntries.length > 0);
	activeEntry = $derived<TimeEntry | null>(this.runningEntries[0] ?? null);
	extraRunningEntries = $derived<TimeEntry[]>(this.runningEntries.slice(1));
	elapsedMs = $derived(this.activeEntry ? entryDurationMs(this.activeEntry, this.nowMs) : 0);
	projects = $derived(mergeProjects(this.savedProjects, this.entries));
	lastEntryEndMs = $derived(
		findPreviousEntryEndMs(this.entries, { excludeId: this.activeEntry?.id, maxEndMs: this.nowMs })
	);
	quickActivities = $derived(quickRecentActivities(this.entries, this.activeEntry, 5));
	intervalRunning = $derived(isIntervalTimerRunning(this.intervalTimer));
	intervalRemainingMs = $derived(intervalRemainingMs(this.intervalTimer, this.nowMs));

	todayTotalMs = $derived.by(() => {
		const start = startOfLocalDay(this.nowMs);
		const end = start + 86_400_000;
		let sum = 0;
		for (const e of this.entries) {
			const s = Math.max(e.startMs, start);
			const endTime = Math.min(e.endMs ?? this.nowMs, end);
			if (endTime > s) sum += endTime - s;
		}
		return sum;
	});

	constructor(host: TrackerHost) {
		this.host = host;
	}

	private syncTickerAndTitle() {
		const running = this.runningEntries.length > 0 || this.intervalRunning;
		if (running && !this.tickTimer) {
			this.nowMs = Date.now();
			this.tickTimer = setInterval(() => {
				this.nowMs = Date.now();
				this.updateDocumentTitle();
			}, 1000);
		} else if (!running && this.tickTimer) {
			clearInterval(this.tickTimer);
			this.tickTimer = null;
		}
		this.updateDocumentTitle();
	}

	private updateDocumentTitle() {
		if (typeof document === 'undefined') return;
		if (!this.defaultDocumentTitle) {
			this.defaultDocumentTitle = document.title || 'Open Source Life';
		}
		const active = this.activeEntry;
		if (active) {
			const clock = formatTimerClock(entryDurationMs(active, this.nowMs));
			const label = active.description || active.project || 'Timer';
			document.title = `${clock} · ${label} — ${this.defaultDocumentTitle}`;
		} else if (document.title !== this.defaultDocumentTitle) {
			document.title = this.defaultDocumentTitle;
		}
	}

	bindLifecycle() {
		if (typeof window === 'undefined' || this.lifecycleCleanup) return;
		const onWake = () => {
			if (typeof document !== 'undefined' && document.hidden) return;
			this.nowMs = Date.now();
			this.updateDocumentTitle();
			if (this.loaded) void this.refresh({ silent: true });
		};
		document.addEventListener('visibilitychange', onWake);
		window.addEventListener('focus', onWake);
		window.addEventListener('online', onWake);
		this.lifecycleCleanup = () => {
			document.removeEventListener('visibilitychange', onWake);
			window.removeEventListener('focus', onWake);
			window.removeEventListener('online', onWake);
		};
	}

	async init() {
		this.bindLifecycle();
		await this.refresh();
	}

	handleSSEInvalidation(ev: SSEInvalidation) {
		const isTimeEvent = ev.stream_id === TIME_STREAM_ID;
		const isPrefEvent =
			ev.kind === 'preferences.update' &&
			(ev.item_id === TIME_PROJECTS_PREF_KEY || ev.item_id === INTERVAL_TIMER_PREF_KEY);
		if (!isTimeEvent && !isPrefEvent) return;
		if (this.activeWrites > 0) {
			this.pendingRemoteRefresh = true;
			return;
		}
		void this.refresh({ silent: true, onlyProjects: isPrefEvent && !isTimeEvent });
	}

	handleReconnect() {
		if (this.loaded) {
			void this.refresh({ silent: true });
		}
	}

	async refresh(options: { silent?: boolean; onlyProjects?: boolean } = {}) {
		if (!options.onlyProjects) {
			this.loadAbort?.abort();
		}
		const ctrl = new AbortController();
		if (!options.onlyProjects) this.loadAbort = ctrl;
		if (!options.silent && !this.loaded) this.loading = true;
		this.error = null;

		try {
			const tasks: Promise<void>[] = [];
			if (!options.onlyProjects && this.host.streamsById.has(TIME_STREAM_ID)) {
				tasks.push(
					this.host.api
						.getCollectionItems(TIME_STREAM_ID, { limit: PAGE_LIMIT }, ctrl.signal)
						.then((page) => {
							if (ctrl.signal.aborted) return;
							const parsed = (page.items || [])
								.map(parseTimeEntry)
								.filter((e): e is TimeEntry => e !== null)
								.sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
							this.entries = parsed;
							this.nextCursor = page.next_cursor ?? null;
							this.loaded = true;
							this.nowMs = Date.now();
							this.syncTickerAndTitle();
						})
				);
			}
			if (this.host.isOwner) {
				tasks.push(
					this.host.api.getPreferences(ctrl.signal).then((prefs) => {
						if (ctrl.signal.aborted) return;
						const extracted = extractSavedProjects(prefs);
						this.savedProjectsRevision = extracted.revision;
						this.savedProjects = extracted.projects;
						const interval = extractIntervalTimer(prefs);
						this.intervalTimerRevision = interval.revision;
						this.intervalTimer = interval.config;
						this.syncTickerAndTitle();
					}).catch(() => {
						// Preferences remain optional; entries still load cleanly.
					})
				);
			}
			await Promise.all(tasks);
		} catch (err) {
			if (ctrl.signal.aborted) return;
			this.error = this.host.describeError(err);
		} finally {
			if (!options.onlyProjects && this.loadAbort === ctrl) {
				this.loadAbort = null;
				this.loading = false;
			}
		}
	}

	async loadMore() {
		if (!this.nextCursor || this.loadingMore) return;
		this.loadingMore = true;
		try {
			const page = await this.host.api.getCollectionItems(TIME_STREAM_ID, {
				limit: PAGE_LIMIT,
				cursor: this.nextCursor
			});
			const incoming = (page.items || [])
				.map(parseTimeEntry)
				.filter((e): e is TimeEntry => e !== null);
			const byId = new Map(this.entries.map((e) => [e.id, e]));
			for (const entry of incoming) byId.set(entry.id, entry);
			this.entries = [...byId.values()].sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
			this.nextCursor = page.next_cursor ?? null;
			this.syncTickerAndTitle();
		} catch (err) {
			this.host.notify(this.host.describeError(err), 'error');
		} finally {
			this.loadingMore = false;
		}
	}

	private buildFields(input: {
		description: string;
		startISO: string;
		endISO: string | null;
		project: string;
		projectColor: string;
	}): Record<string, unknown> {
		return {
			title: input.description,
			start_time: input.startISO,
			end_time: input.endISO,
			project: input.project,
			project_color: input.project ? normalizeProjectColor(input.projectColor, input.project) : ''
		};
	}

	private resolveProjectColor(project: string, explicitColor?: string): string {
		const clean = project.trim();
		if (!clean) return '';
		if (explicitColor) return normalizeProjectColor(explicitColor, clean);
		const existing = this.projects.find((p) => p.name.toLocaleLowerCase() === clean.toLocaleLowerCase());
		return existing ? existing.color : normalizeProjectColor('', clean);
	}

	private upsertEntry(entry: TimeEntry) {
		this.entries = [entry, ...this.entries.filter((e) => e.id !== entry.id)].sort(
			(a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id)
		);
		this.nowMs = Date.now();
		this.syncTickerAndTitle();
	}

	private async runWrite<T>(fn: () => Promise<T>): Promise<T> {
		this.activeWrites++;
		this.busy = true;
		try {
			return await fn();
		} finally {
			this.activeWrites = Math.max(0, this.activeWrites - 1);
			this.busy = this.activeWrites > 0;
			if (this.activeWrites === 0 && this.pendingRemoteRefresh) {
				this.pendingRemoteRefresh = false;
				void this.refresh({ silent: true });
			}
		}
	}

	async startTimer(input: StartTimerInput = {}): Promise<TimeEntry | null> {
		if (!this.host.canEdit) return null;
		const def = this.host.streamsById.get(TIME_STREAM_ID);
		if (!def) return null;

		return this.runWrite(async () => {
			const nowISO = new Date().toISOString();
			const startISO = input.startISO || nowISO;
			const startMs = Date.parse(startISO);
			if (!Number.isFinite(startMs)) throw new Error('Invalid start time');

			const description = (input.description ?? '').trim();
			const project = (input.project ?? '').trim();
			const projectColor = this.resolveProjectColor(project, input.projectColor);
			const body = input.body ?? '';

			// Stop any running timers first (Toggl behavior: one active timer at a time)
			const toStop = [...this.runningEntries];
			const snapshot = [...this.entries];

			const newId = createStableItemId(TIME_STREAM_ID);
			const optimisticItem: AuthoredItem = {
				id: newId,
				stream_id: TIME_STREAM_ID,
				definition_version: def.definition_version,
				definition_revision: def.revision,
				revision: 'pending',
				fields: this.buildFields({
					description,
					startISO,
					endISO: null,
					project,
					projectColor
				}),
				body,
				created_at: nowISO,
				updated_at: nowISO,
				deleted: false,
				sync_status: 'saved-locally',
				source_owned: false,
				protected: false
			};
			const optimisticEntry = parseTimeEntry(optimisticItem)!;

			// Optimistically update running state immediately (0ms UI latency)
			const stopMs = startMs;

			this.entries = [
				optimisticEntry,
				...this.entries.map((entry) => {
					if (!toStop.some((r) => r.id === entry.id)) return entry;
					const clampedEnd = Math.max(entry.startMs, stopMs);
					const clampedISO = new Date(clampedEnd).toISOString();
					return { ...entry, endMs: clampedEnd, endISO: clampedISO };
				})
			].sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
			this.nowMs = Date.now();
			this.syncTickerAndTitle();

			try {
				const { items } = await this.host.api.timer('start', {
					id: newId, title: description, project, project_color: projectColor, start_time: startISO, body
				});
				let committed: TimeEntry | null = null;
				for (const item of items) {
					const entry = parseTimeEntry(item);
					if (entry) this.upsertEntry(entry);
					if (item.id === newId) committed = entry;
				}
				if (!committed) throw new Error('Could not start timer');
				this.host.onTimeMutation();
				return committed;
			} catch (err) {
				this.entries = snapshot;
				this.syncTickerAndTitle();
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async stopTimer(target?: TimeEntry, explicitEndISO?: string): Promise<TimeEntry | null> {
		const entry = target ?? this.activeEntry;
		if (!entry || !this.host.canEdit) return null;

		return this.runWrite(async () => {
			const parsedExplicit = explicitEndISO ? Date.parse(explicitEndISO) : NaN;
			const endMs = Math.max(
				entry.startMs,
				Number.isFinite(parsedExplicit) ? parsedExplicit : Date.now()
			);
			const endISO = new Date(endMs).toISOString();
			const snapshot = [...this.entries];

			this.upsertEntry({ ...entry, endMs, endISO });
			try {
				const { items } = await this.host.api.timer('stop', {
					id: entry.id, revision: entry.revision, end_time: endISO
				});
				const [item] = items;
				if (item) {
					const committed = parseTimeEntry(item);
					if (committed) {
						this.upsertEntry(committed);
						this.host.onTimeMutation();
						if (explicitEndISO) {
							this.host.notify(`Stopped at ${formatTimeOfDay(committed.endMs ?? endMs)}`, 'neutral');
						}
						return committed;
					}
				}
				return null;
			} catch (err) {
				this.entries = snapshot;
				this.syncTickerAndTitle();
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async continueEntry(entry: TimeEntry, startISO?: string): Promise<TimeEntry | null> {
		return this.startTimer({
			description: entry.description,
			project: entry.project,
			projectColor: entry.projectColor,
			startISO
		});
	}

	async updateEntry(entry: TimeEntry, patch: UpdateEntryInput): Promise<TimeEntry | null> {
		if (!this.host.canEdit) return null;

		return this.runWrite(async () => {
			const description = patch.description !== undefined ? patch.description.trim() : entry.description;
			const project = patch.project !== undefined ? patch.project.trim() : entry.project;
			const projectColor = project
				? this.resolveProjectColor(project, patch.projectColor ?? (project === entry.project ? entry.projectColor : undefined))
				: '';
			const startISO = patch.startISO !== undefined ? patch.startISO : entry.startISO;
			const endISO = patch.endISO !== undefined ? patch.endISO : entry.endISO;
			const body = patch.body !== undefined ? patch.body : entry.body;

			const startMs = Date.parse(startISO);
			const endMs = endISO ? Date.parse(endISO) : null;
			if (!Number.isFinite(startMs)) throw new Error('Invalid start time');
			if (endMs !== null && (!Number.isFinite(endMs) || endMs < startMs)) {
				throw new Error('End time must follow start time');
			}

			const snapshot = [...this.entries];
			const optimistic: TimeEntry = {
				...entry,
				description,
				project,
				projectColor,
				startISO,
				startMs,
				endISO,
				endMs,
				body
			};
			this.upsertEntry(optimistic);

			try {
				const res = await this.host.submitOperation({
					kind: 'item.update',
					item_id: entry.id,
					base_revision: entry.revision,
					silent: true,
					payload: {
						fields: this.buildFields({
							description,
							startISO,
							endISO,
							project,
							projectColor
						}),
						body
					}
				});
				if (res.item) {
					const committed = parseTimeEntry(res.item);
					if (committed) {
						this.upsertEntry(committed);
						this.host.onTimeMutation();
						return committed;
					}
				}
				return null;
			} catch (err) {
				this.entries = snapshot;
				this.syncTickerAndTitle();
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async addManualEntry(input: ManualEntryInput): Promise<TimeEntry | null> {
		if (!this.host.canEdit) return null;
		const def = this.host.streamsById.get(TIME_STREAM_ID);
		if (!def) return null;

		const startMs = Date.parse(input.startISO);
		const endMs = Date.parse(input.endISO);
		if (!Number.isFinite(startMs) || !Number.isFinite(endMs) || endMs < startMs) {
			throw new Error('End time must follow start time');
		}

		return this.runWrite(async () => {
			const nowISO = new Date().toISOString();
			const description = (input.description ?? '').trim();
			const project = (input.project ?? '').trim();
			const projectColor = this.resolveProjectColor(project, input.projectColor);
			const body = input.body ?? '';
			const newId = createStableItemId(TIME_STREAM_ID);

			const fields = this.buildFields({
				description,
				startISO: input.startISO,
				endISO: input.endISO,
				project,
				projectColor
			});

			const res = await this.host.submitOperation({
				kind: 'item.create',
				item_id: newId,
				base_revision: '',
				silent: true,
				edited_at: nowISO,
				payload: {
					stream_id: TIME_STREAM_ID,
					definition_version: def.definition_version,
					...(def.revision ? { definition_revision: def.revision } : {}),
					fields,
					body
				}
			});
			if (!res.item) throw new Error('Could not add time entry');
			const committed = parseTimeEntry(res.item);
			if (committed) {
				this.upsertEntry(committed);
				this.host.onTimeMutation();
				this.host.notify('Time entry added', 'success');
				return committed;
			}
			return null;
		});
	}

	async deleteEntry(entry: TimeEntry): Promise<void> {
		if (!this.host.canEdit) return;
		return this.runWrite(async () => {
			const snapshot = [...this.entries];
			this.entries = this.entries.filter((e) => e.id !== entry.id);
			this.syncTickerAndTitle();

			try {
				await this.host.submitOperation({
					kind: 'item.delete',
					item_id: entry.id,
					base_revision: entry.revision,
					silent: true,
					payload: { confirmed: true }
				});
				this.host.onTimeMutation();
			} catch (err) {
				this.entries = snapshot;
				this.syncTickerAndTitle();
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async saveProject(project: TimeProject): Promise<TimeProject> {
		const cleanName = project.name.trim().slice(0, 120);
		if (!cleanName) throw new Error('Project name is required');
		const normalized: TimeProject = {
			name: cleanName,
			color: normalizeProjectColor(project.color, cleanName)
		};
		if (!this.host.canEdit) return normalized;

		const next = [
			normalized,
			...this.projects.filter((p) => p.name.toLocaleLowerCase() !== cleanName.toLocaleLowerCase())
		];
		await this.persistProjects(next);
		return normalized;
	}

	private async persistProjects(projects: TimeProject[]) {
		return this.runWrite(async () => {
			const previous = this.savedProjects;
			this.savedProjects = projects;
			try {
				const res = await this.host.submitOperation({
					kind: 'preferences.update',
					item_id: TIME_PROJECTS_PREF_KEY,
					base_revision: this.savedProjectsRevision,
					silent: true,
					payload: { projects }
				});
				if (res.revision) this.savedProjectsRevision = res.revision;
			} catch (err) {
				this.savedProjects = previous;
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async saveIntervalTimer(input: {
		enabled: boolean;
		intervalMinutes: number;
		actions: IntervalAction[];
	}): Promise<void> {
		if (!this.host.canEdit) return;
		const actions = normalizeIntervalActions(input.actions);
		const minutes = clampIntervalMinutes(input.intervalMinutes);
		if (input.enabled && actions.length === 0) return;

		const prev = this.intervalTimer;
		const nowISO = new Date().toISOString();
		const resetCycle =
			input.enabled && (!prev.enabled || !prev.id || prev.intervalMinutes !== minutes);
		const next: IntervalTimerConfig = {
			id: resetCycle ? createStableItemId('it') : prev.id,
			enabled: input.enabled,
			intervalMinutes: minutes,
			actions: actions.length > 0 ? actions : prev.actions,
			startedAt: resetCycle ? nowISO : prev.startedAt
		};

		this.intervalBusy = true;
		try {
			await this.runWrite(async () => {
				this.intervalTimer = next;
				this.nowMs = Date.now();
				this.syncTickerAndTitle();
				try {
					const res = await this.host.submitOperation({
						kind: 'preferences.update',
						item_id: INTERVAL_TIMER_PREF_KEY,
						base_revision: this.intervalTimerRevision,
						silent: true,
						payload: {
							id: next.id,
							enabled: next.enabled,
							interval_minutes: next.intervalMinutes,
							actions: next.actions,
							started_at: next.startedAt
						}
					});
					if (res.revision) this.intervalTimerRevision = res.revision;
				} catch (err) {
					this.intervalTimer = prev;
					this.syncTickerAndTitle();
					this.host.notify(this.host.describeError(err), 'error');
					throw err;
				}
			});
		} finally {
			this.intervalBusy = false;
		}
	}

	async stopIntervalTimer(): Promise<void> {
		await this.saveIntervalTimer({
			enabled: false,
			intervalMinutes: this.intervalTimer.intervalMinutes,
			actions: this.intervalTimer.actions
		});
	}

	reset() {
		this.loadAbort?.abort();
		this.loadAbort = null;
		if (this.tickTimer) {
			clearInterval(this.tickTimer);
			this.tickTimer = null;
		}
		this.entries = [];
		this.savedProjects = [];
		this.savedProjectsRevision = '';
		this.intervalTimer = defaultIntervalTimer();
		this.intervalTimerRevision = '';
		this.intervalBusy = false;
		this.nextCursor = null;
		this.loaded = false;
		this.loading = false;
		this.loadingMore = false;
		this.error = null;
		this.pendingRemoteRefresh = false;
		this.updateDocumentTitle();
	}

	resetOnSignOut() {
		this.reset();
	}

	destroy() {
		this.loadAbort?.abort();
		this.loadAbort = null;
		if (this.tickTimer) {
			clearInterval(this.tickTimer);
			this.tickTimer = null;
		}
		this.lifecycleCleanup?.();
		this.lifecycleCleanup = null;
		if (typeof document !== 'undefined' && this.defaultDocumentTitle) {
			document.title = this.defaultDocumentTitle;
		}
	}
}
