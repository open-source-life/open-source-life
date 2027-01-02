import { createOperationId, createStableItemId, type OslApiClient } from '../api/client';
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
		id?: string;
		kind: MutationOperation['kind'];
		item_id: string;
		base_revision: string;
		payload: Record<string, unknown>;
		silent?: boolean;
		edited_at?: string;
	}): Promise<OperationResult>;
	notify(message: string, tone?: 'neutral' | 'success' | 'warning' | 'error'): void;
	describeError(err: unknown): string;
	onTimeMutation(revisions?: string[]): void;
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

interface QueuedFieldUpdate {
	patch: UpdateEntryInput;
	seq: number;
	promise: Promise<TimeEntry | null>;
}

const PAGE_LIMIT = 200;
const DRAFT_SAVE_DEBOUNCE_MS = 450;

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
	private writeEpoch = 0;
	private writeQueue: Promise<void> = Promise.resolve();
	private committedEntries = new Map<string, TimeEntry>();
	private entryMutationSeq = new Map<string, number>();
	private queuedFieldUpdates = new Map<string, QueuedFieldUpdate>();
	private localRevisions = new Set<string>();
	private pendingRemoteRevisions = new Set<string>();
	private pendingRemoteUnknown = false;
	private pendingRemoteOnlyProjects = true;
	private activeDraftTimer: ReturnType<typeof setTimeout> | null = null;

	activeDraft = $state<{ id: string; text: string } | null>(null);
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
	activeDisplayDescription = $derived.by(() => {
		const active = this.activeEntry;
		if (!active) return '';
		if (this.activeDraft && this.activeDraft.id === active.id) {
			return this.activeDraft.text.trim();
		}
		return active.description;
	});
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

	private rememberLocalRevision(revision: string | undefined) {
		if (!revision || revision === 'pending') return;
		this.localRevisions.add(revision);
		if (this.localRevisions.size > 200) {
			const oldest = this.localRevisions.values().next().value;
			if (oldest) this.localRevisions.delete(oldest);
		}
	}

	private bumpEntrySeq(id: string): number {
		const next = (this.entryMutationSeq.get(id) ?? 0) + 1;
		this.entryMutationSeq.set(id, next);
		return next;
	}

	private findEntry(id: string): TimeEntry | undefined {
		return this.entries.find((e) => e.id === id);
	}

	private latestRevisionFor(id: string, fallback = ''): string {
		const committed = this.committedEntries.get(id)?.revision;
		if (committed && committed !== 'pending') return committed;
		const current = this.findEntry(id)?.revision;
		if (current && current !== 'pending') return current;
		return fallback === 'pending' ? '' : fallback;
	}

	private commitServerEntry(committed: TimeEntry, mutationSeq?: number) {
		this.rememberLocalRevision(committed.revision);
		this.committedEntries.set(committed.id, committed);
		const latestSeq = this.entryMutationSeq.get(committed.id) ?? 0;
		if (mutationSeq !== undefined && latestSeq > mutationSeq) {
			// A newer local optimistic edit is already queued for this entry; only
			// refresh its server revision so the queued write uses the right base revision
			// without clobbering the user's newer optimistic fields.
			const existing = this.findEntry(committed.id);
			if (existing) {
				this.upsertEntry({
					...existing,
					revision: committed.revision,
					item: { ...existing.item, revision: committed.revision }
				});
			}
			return;
		}
		this.upsertEntry(committed);
	}

	private rollbackEntry(id: string, mutationSeq: number) {
		if ((this.entryMutationSeq.get(id) ?? 0) !== mutationSeq) return;
		const prev = this.committedEntries.get(id);
		if (prev) {
			this.upsertEntry(prev);
		} else {
			this.entries = this.entries.filter((e) => e.id !== id);
			this.syncTickerAndTitle();
		}
	}

	private clearActiveDraftTimer() {
		if (this.activeDraftTimer) {
			clearTimeout(this.activeDraftTimer);
			this.activeDraftTimer = null;
		}
	}

	hasPendingDraftFor(entryId: string): boolean {
		return this.activeDraft?.id === entryId;
	}

	setActiveDescriptionDraft(entryId: string, rawDescription: string) {
		if (!this.host.canEdit || !entryId) return;
		this.activeDraft = { id: entryId, text: rawDescription };
		this.updateDocumentTitle();
		this.clearActiveDraftTimer();
		this.activeDraftTimer = setTimeout(() => {
			this.activeDraftTimer = null;
			void this.flushActiveDescription(entryId);
		}, DRAFT_SAVE_DEBOUNCE_MS);
	}

	clearActiveDescriptionDraft(entryId?: string) {
		if (entryId && this.activeDraft && this.activeDraft.id !== entryId) return;
		this.clearActiveDraftTimer();
		this.activeDraft = null;
		this.updateDocumentTitle();
	}

	flushActiveDescription(entryId?: string): Promise<TimeEntry | null> {
		const draft = this.activeDraft;
		if (!draft) return Promise.resolve(null);
		if (entryId && draft.id !== entryId) return Promise.resolve(null);
		this.clearActiveDraftTimer();
		this.activeDraft = null;
		const live = this.findEntry(draft.id);
		if (!live || live.endMs !== null || !this.host.canEdit) {
			this.updateDocumentTitle();
			return Promise.resolve(null);
		}
		const clean = draft.text.trim();
		if (clean === live.description) {
			this.updateDocumentTitle();
			return Promise.resolve(live);
		}
		return this.updateEntry(live, { description: clean });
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
			const label = this.activeDisplayDescription || active.project || 'Timer';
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
			if (this.loaded && this.activeWrites === 0) void this.refresh({ silent: true });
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
		if (ev.revision && this.localRevisions.has(ev.revision)) return;
		if (this.activeWrites > 0) {
			if (isTimeEvent) this.pendingRemoteOnlyProjects = false;
			if (ev.revision) this.pendingRemoteRevisions.add(ev.revision);
			else this.pendingRemoteUnknown = true;
			return;
		}
		void this.refresh({ silent: true, onlyProjects: isPrefEvent && !isTimeEvent });
	}

	handleReconnect() {
		if (this.loaded && this.activeWrites === 0) {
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
		const startEpoch = this.writeEpoch;

		try {
			const tasks: Promise<void>[] = [];
			if (!options.onlyProjects && this.host.streamsById.has(TIME_STREAM_ID)) {
				tasks.push(
					this.host.api
						.getCollectionItems(TIME_STREAM_ID, { limit: PAGE_LIMIT }, ctrl.signal)
						.then((page) => {
							if (ctrl.signal.aborted) return;
							// Never let an older refresh overwrite newer local optimistic writes.
							if (this.activeWrites > 0 || this.writeEpoch !== startEpoch) return;
							const parsed = (page.items || [])
								.map(parseTimeEntry)
								.filter((e): e is TimeEntry => e !== null)
								.sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
							this.committedEntries = new Map(parsed.map((e) => [e.id, e]));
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
			for (const entry of incoming) {
				if (!this.committedEntries.has(entry.id)) {
					this.committedEntries.set(entry.id, entry);
				}
			}
			const byId = new Map(this.entries.map((e) => [e.id, e]));
			for (const entry of incoming) {
				if (!byId.has(entry.id)) byId.set(entry.id, entry);
			}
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

	private enqueueWrite<T>(fn: () => Promise<T>): Promise<T> {
		this.activeWrites++;
		this.writeEpoch++;
		this.busy = true;
		const run = this.writeQueue.then(fn, fn);
		this.writeQueue = run.then(
			() => undefined,
			() => undefined
		);
		return run.finally(() => {
			this.writeEpoch++;
			this.activeWrites = Math.max(0, this.activeWrites - 1);
			this.busy = this.activeWrites > 0;
			if (this.activeWrites === 0) {
				for (const rev of this.localRevisions) {
					this.pendingRemoteRevisions.delete(rev);
				}
				if (this.pendingRemoteUnknown || this.pendingRemoteRevisions.size > 0) {
					const onlyProjects = this.pendingRemoteOnlyProjects;
					this.pendingRemoteUnknown = false;
					this.pendingRemoteRevisions.clear();
					this.pendingRemoteOnlyProjects = true;
					void this.refresh({ silent: true, onlyProjects });
				}
			}
		});
	}

	async startTimer(input: StartTimerInput = {}): Promise<TimeEntry | null> {
		if (!this.host.canEdit) return null;
		const def = this.host.streamsById.get(TIME_STREAM_ID);
		if (!def) return null;

		// Flush any unsaved active title onto the write queue BEFORE stopping the running entry.
		if (this.activeDraft) {
			void this.flushActiveDescription().catch(() => {});
		}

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
		const toStopSeqs = new Map<string, number>();
		for (const r of toStop) {
			this.queuedFieldUpdates.delete(r.id);
			toStopSeqs.set(r.id, this.bumpEntrySeq(r.id));
		}

		const newId = createStableItemId(TIME_STREAM_ID);
		const newSeq = this.bumpEntrySeq(newId);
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
				if (!toStopSeqs.has(entry.id)) return entry;
				const clampedEnd = Math.max(entry.startMs, stopMs);
				const clampedISO = new Date(clampedEnd).toISOString();
				return { ...entry, endMs: clampedEnd, endISO: clampedISO };
			})
		].sort((a, b) => b.startMs - a.startMs || a.id.localeCompare(b.id));
		this.nowMs = Date.now();
		this.syncTickerAndTitle();

		return this.enqueueWrite(async () => {
			try {
				const { items } = await this.host.api.timer('start', {
					id: newId,
					title: description,
					project,
					project_color: projectColor,
					start_time: startISO,
					body
				});
				let committed: TimeEntry | null = null;
				const revisions: string[] = [];
				for (const item of items) {
					if (item.revision) {
						this.rememberLocalRevision(item.revision);
						revisions.push(item.revision);
					}
					const entry = parseTimeEntry(item);
					if (entry) {
						const seq = item.id === newId ? newSeq : toStopSeqs.get(item.id);
						this.commitServerEntry(entry, seq);
					}
					if (item.id === newId) committed = entry;
				}
				if (!committed) throw new Error('Could not start timer');
				this.host.onTimeMutation(revisions);
				return committed;
			} catch (err) {
				this.rollbackEntry(newId, newSeq);
				for (const [stopId, stopSeq] of toStopSeqs) {
					this.rollbackEntry(stopId, stopSeq);
				}
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async stopTimer(
		target?: TimeEntry,
		explicitEndISO?: string,
		overrides?: { description?: string }
	): Promise<TimeEntry | null> {
		const rawEntry = target ?? this.activeEntry;
		if (!rawEntry || !this.host.canEdit) return null;
		const entry = this.findEntry(rawEntry.id) ?? rawEntry;
		if (entry.endMs !== null) return entry;

		// Consume any pending unsaved title draft for this running entry atomically.
		let explicitDescription = overrides?.description;
		if (this.activeDraft?.id === entry.id) {
			if (explicitDescription === undefined) {
				explicitDescription = this.activeDraft.text;
			}
			this.clearActiveDescriptionDraft(entry.id);
		}
		const nextDescription =
			explicitDescription !== undefined ? explicitDescription.trim() : entry.description;
		const titleChanged = nextDescription !== entry.description;

		const parsedExplicit = explicitEndISO ? Date.parse(explicitEndISO) : NaN;
		const endMs = Math.max(
			entry.startMs,
			Number.isFinite(parsedExplicit) ? parsedExplicit : Date.now()
		);
		const endISO = new Date(endMs).toISOString();

		this.queuedFieldUpdates.delete(entry.id);
		const mySeq = this.bumpEntrySeq(entry.id);
		this.upsertEntry({
			...entry,
			description: nextDescription,
			endMs,
			endISO
		});

		return this.enqueueWrite(async () => {
			try {
				let rev = this.latestRevisionFor(entry.id, entry.revision);
				const revisions: string[] = [];

				// POST /api/v1/timer/stop omits empty cmd.title so widgets don't clear titles.
				// Only when the user explicitly cleared a non-empty title right before stopping
				// do we clear it first; every other stop (including new/edited names) is 1 atomic call!
				const committedDesc = this.committedEntries.get(entry.id)?.description ?? entry.description;
				const needsTitleClear = nextDescription === '' && committedDesc !== '';
				const sendTitleOnStop = nextDescription !== '' && (titleChanged || nextDescription !== committedDesc);

				if (needsTitleClear) {
					const base = this.committedEntries.get(entry.id) ?? entry;
					const clearOpId = createOperationId();
					this.rememberLocalRevision(clearOpId);
					const clearRes = await this.host.submitOperation({
						id: clearOpId,
						kind: 'item.update',
						item_id: entry.id,
						base_revision: rev,
						silent: true,
						payload: {
							fields: this.buildFields({
								description: '',
								startISO: base.startISO,
								endISO: null,
								project: base.project,
								projectColor: base.projectColor
							}),
							body: base.body
						}
					});
					if (clearRes.revision) {
						rev = clearRes.revision;
						this.rememberLocalRevision(rev);
						revisions.push(rev);
					}
					if (clearRes.item) {
						const parsedCleared = parseTimeEntry(clearRes.item);
						if (parsedCleared) this.committedEntries.set(parsedCleared.id, parsedCleared);
					}
				}

				const { items } = await this.host.api.timer('stop', {
					id: entry.id,
					revision: rev,
					end_time: endISO,
					...(sendTitleOnStop ? { title: nextDescription } : {})
				});
				const [item] = items;
				if (item) {
					if (item.revision) {
						this.rememberLocalRevision(item.revision);
						revisions.push(item.revision);
					}
					const committed = parseTimeEntry(item);
					if (committed) {
						this.commitServerEntry(committed, mySeq);
						this.host.onTimeMutation(revisions);
						if (explicitEndISO) {
							this.host.notify(`Stopped at ${formatTimeOfDay(committed.endMs ?? endMs)}`, 'neutral');
						}
						return committed;
					}
				}
				return null;
			} catch (err) {
				this.rollbackEntry(entry.id, mySeq);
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

		const current = this.findEntry(entry.id) ?? entry;
		if (patch.description !== undefined && this.activeDraft?.id === entry.id) {
			this.clearActiveDescriptionDraft(entry.id);
		}

		const description = patch.description !== undefined ? patch.description.trim() : current.description;
		const project = patch.project !== undefined ? patch.project.trim() : current.project;
		const projectColor = project
			? this.resolveProjectColor(
					project,
					patch.projectColor ?? (project === current.project ? current.projectColor : undefined)
				)
			: '';
		const startISO = patch.startISO !== undefined ? patch.startISO : current.startISO;
		const endISO = patch.endISO !== undefined ? patch.endISO : current.endISO;
		const body = patch.body !== undefined ? patch.body : current.body;

		const startMs = Date.parse(startISO);
		const endMs = endISO ? Date.parse(endISO) : null;
		if (!Number.isFinite(startMs)) throw new Error('Invalid start time');
		if (endMs !== null && (!Number.isFinite(endMs) || endMs < startMs)) {
			throw new Error('End time must follow start time');
		}

		const mySeq = this.bumpEntrySeq(current.id);
		const optimistic: TimeEntry = {
			...current,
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

		// Coalesce rapid unstarted updates for the same entry into one network request.
		const existingQueued = this.queuedFieldUpdates.get(current.id);
		if (existingQueued) {
			existingQueued.patch = { ...existingQueued.patch, ...patch };
			existingQueued.seq = mySeq;
			return existingQueued.promise;
		}

		const queued: QueuedFieldUpdate = {
			patch: { ...patch },
			seq: mySeq,
			promise: Promise.resolve(null)
		};
		this.queuedFieldUpdates.set(current.id, queued);

		queued.promise = this.enqueueWrite(async () => {
			if (this.queuedFieldUpdates.get(current.id) === queued) {
				this.queuedFieldUpdates.delete(current.id);
			}
			const mergedPatch = queued.patch;
			const finalSeq = queued.seq;

			// If this entry was already deleted optimistically while queued, skip the stale update.
			if (!this.findEntry(current.id)) return null;

			// Merge onto the latest server-committed state (not later optimistic mutations
			// such as a queued stopTimer's end_time) so each queued step stays conflict-free.
			const base = this.committedEntries.get(current.id) ?? current;

			const finalDesc =
				mergedPatch.description !== undefined ? mergedPatch.description.trim() : base.description;
			const finalProj =
				mergedPatch.project !== undefined ? mergedPatch.project.trim() : base.project;
			const finalColor = finalProj
				? this.resolveProjectColor(
						finalProj,
						mergedPatch.projectColor ??
							(finalProj === base.project ? base.projectColor : undefined)
					)
				: '';
			const finalStartISO =
				mergedPatch.startISO !== undefined ? mergedPatch.startISO : base.startISO;
			const finalEndISO =
				mergedPatch.endISO !== undefined ? mergedPatch.endISO : base.endISO;
			const finalBody = mergedPatch.body !== undefined ? mergedPatch.body : base.body;

			const baseRev = this.latestRevisionFor(current.id, base.revision);
			const opId = createOperationId();
			this.rememberLocalRevision(opId);

			try {
				const res = await this.host.submitOperation({
					id: opId,
					kind: 'item.update',
					item_id: current.id,
					base_revision: baseRev,
					silent: true,
					payload: {
						fields: this.buildFields({
							description: finalDesc,
							startISO: finalStartISO,
							endISO: finalEndISO,
							project: finalProj,
							projectColor: finalColor
						}),
						body: finalBody
					}
				});
				if (res.item) {
					const committed = parseTimeEntry(res.item);
					if (committed) {
						this.commitServerEntry(committed, finalSeq);
						this.host.onTimeMutation([committed.revision]);
						return committed;
					}
				}
				return null;
			} catch (err) {
				this.rollbackEntry(current.id, finalSeq);
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});

		return queued.promise;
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

		const nowISO = new Date().toISOString();
		const description = (input.description ?? '').trim();
		const project = (input.project ?? '').trim();
		const projectColor = this.resolveProjectColor(project, input.projectColor);
		const body = input.body ?? '';
		const newId = createStableItemId(TIME_STREAM_ID);
		const mySeq = this.bumpEntrySeq(newId);

		const fields = this.buildFields({
			description,
			startISO: input.startISO,
			endISO: input.endISO,
			project,
			projectColor
		});

		const optimisticItem: AuthoredItem = {
			id: newId,
			stream_id: TIME_STREAM_ID,
			definition_version: def.definition_version,
			definition_revision: def.revision,
			revision: 'pending',
			fields,
			body,
			created_at: nowISO,
			updated_at: nowISO,
			deleted: false,
			sync_status: 'saved-locally',
			source_owned: false,
			protected: false
		};
		const optimisticEntry = parseTimeEntry(optimisticItem)!;
		this.upsertEntry(optimisticEntry);

		return this.enqueueWrite(async () => {
			const opId = createOperationId();
			this.rememberLocalRevision(opId);
			try {
				const res = await this.host.submitOperation({
					id: opId,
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
					this.commitServerEntry(committed, mySeq);
					this.host.onTimeMutation([committed.revision]);
					this.host.notify('Time entry added', 'success');
					return committed;
				}
				return null;
			} catch (err) {
				this.rollbackEntry(newId, mySeq);
				this.host.notify(this.host.describeError(err), 'error');
				throw err;
			}
		});
	}

	async deleteEntry(entry: TimeEntry): Promise<void> {
		if (!this.host.canEdit) return;
		if (this.activeDraft?.id === entry.id) {
			this.clearActiveDescriptionDraft(entry.id);
		}
		this.queuedFieldUpdates.delete(entry.id);
		const mySeq = this.bumpEntrySeq(entry.id);
		this.entries = this.entries.filter((e) => e.id !== entry.id);
		this.syncTickerAndTitle();

		return this.enqueueWrite(async () => {
			const baseRev = this.latestRevisionFor(entry.id, entry.revision);
			const opId = createOperationId();
			this.rememberLocalRevision(opId);
			try {
				await this.host.submitOperation({
					id: opId,
					kind: 'item.delete',
					item_id: entry.id,
					base_revision: baseRev,
					silent: true,
					payload: { confirmed: true }
				});
				this.committedEntries.delete(entry.id);
				this.host.onTimeMutation([opId]);
			} catch (err) {
				this.rollbackEntry(entry.id, mySeq);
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
		const previous = this.savedProjects;
		this.savedProjects = projects;
		return this.enqueueWrite(async () => {
			const opId = createOperationId();
			this.rememberLocalRevision(opId);
			try {
				const res = await this.host.submitOperation({
					id: opId,
					kind: 'preferences.update',
					item_id: TIME_PROJECTS_PREF_KEY,
					base_revision: this.savedProjectsRevision,
					silent: true,
					payload: { projects }
				});
				if (res.revision) {
					this.savedProjectsRevision = res.revision;
					this.rememberLocalRevision(res.revision);
				}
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
		this.intervalTimer = next;
		this.nowMs = Date.now();
		this.syncTickerAndTitle();
		try {
			await this.enqueueWrite(async () => {
				const opId = createOperationId();
				this.rememberLocalRevision(opId);
				try {
					const res = await this.host.submitOperation({
						id: opId,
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
					if (res.revision) {
						this.intervalTimerRevision = res.revision;
						this.rememberLocalRevision(res.revision);
					}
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
		this.clearActiveDraftTimer();
		this.activeDraft = null;
		if (this.tickTimer) {
			clearInterval(this.tickTimer);
			this.tickTimer = null;
		}
		this.entries = [];
		this.committedEntries.clear();
		this.entryMutationSeq.clear();
		this.queuedFieldUpdates.clear();
		this.localRevisions.clear();
		this.pendingRemoteRevisions.clear();
		this.pendingRemoteUnknown = false;
		this.pendingRemoteOnlyProjects = true;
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
		this.updateDocumentTitle();
	}

	resetOnSignOut() {
		this.reset();
	}

	destroy() {
		this.loadAbort?.abort();
		this.loadAbort = null;
		this.clearActiveDraftTimer();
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
