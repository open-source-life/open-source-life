import { ExitGuards } from './exit-guards';
export type { ExitGuard, ExitGuardId } from './exit-guards';
import { EventConnection } from './connection';
import { prehydrateLocalLayout, readLocalPreferences, syncLocalPreferences } from './view-preferences';
import { loadStreamPages, loadTimelinePages, uncoveredTimelineRanges } from '../timeline/load';
import { buildTimelineColumns, resolveColumnPreferences, sourceRecord } from '../timeline/columns';
import { isFeedStream } from '../timeline/feed-policy';
import { clearWaveformCache } from '../timeline/media-view';
import {
	apiClient,
	ApiClientError,
	createOperationId,
	createStableItemId,
	type OslApiClient
} from '../api/client';
import type {
	AuthoredItem,
	BootstrapResponse,
	MediaAttachment,
	MutationOperation,
	OperationResult,
	OverviewBucket,
	SSEInvalidation,
	StreamDefinition,
	TimelinePreferences,
	TimelineRecord,
	WorkspaceView
} from '../api/types';
import {
	buildDefaultItemFields,
	formatEntryAsMarkdown,
	type DropPayload,
	type DropProgress
} from '../drop/ingest';
import { hasCapability, isAuthoredStream } from '../registry/stream';
import { QuickRecorder, type Recording, type RecordingMode } from '../recording/recorder.svelte';
import { formatWikiTimestamp, WIKI_ATTACHMENTS_DIR, WIKI_INBOX_DIR } from '../wiki/tree';
import { TimeTrackerStore } from './time-tracker.svelte';
import {
	clampZoom,
	DEFAULT_ZOOM,
	DAY_MS,
	HOUR_MS,
	resolutionForZoom,
	type TimelineBoundsMs
} from '../timeline/geometry';
import {
	baseWidthForRenderedColumnWidth,
	DEFAULT_COLUMN_WIDTH_SCALE
} from '../timeline/layout';
import {
	defaultPreferences,
	extractSavedPreferences,
	normalizePreferences,
	preferencesEqual
} from '../timeline/preferences';
import {
	isWeekId,
	localWeekIdForMs,
	monday,
	weekId as formatIsoWeekId,
	weekLocalBounds
} from '../journal/model';
import {
	isMainSidebarRoute,
	parseUrlState,
	serializeUrlState,
	type SidebarRoute
} from './url';
import { applyDocumentTheme, type ThemeMode } from './theme';



export interface ActiveDraft {
	itemId: string;
	streamId: string;
	baseRevision: string;
	fields: Record<string, unknown>;
	body: string;
	dirty: boolean;
}

export interface ToastNotice {
	id: string;
	message: string;
	tone: 'neutral' | 'success' | 'warning' | 'error';
}

interface NewItemOptions {
	title?: string;
	body?: string;
	fields?: Record<string, unknown>;
	silent?: boolean;
}

function newItemPayload(def: StreamDefinition, options: NewItemOptions): Record<string, unknown> {
	return {
		stream_id: def.id, definition_version: def.definition_version,
		...(def.revision ? { definition_revision: def.revision } : {}),
		fields: buildDefaultItemFields(def, options.title, options.fields), body: options.body ?? ''
	};
}

export class AppStore {
	readonly api: OslApiClient;
	readonly recorder = new QuickRecorder((recording, progress) => this.saveRecording(recording, progress));
	readonly timeTracker: TimeTrackerStore;

	// Core bootstrap & registry
	ready = $state(false);
	bootstrapError = $state<string | null>(null);
	bootstrap = $state<BootstrapResponse | null>(null);
	registryVersion = $state('');
	streams = $state.raw<StreamDefinition[]>([]);
	private historicalDefs = new Map<string, StreamDefinition>();

	// Preferences: working view on this device vs durable saved view save point
	savedPreferences = $state<TimelinePreferences>(defaultPreferences());
	preferences = $state<TimelinePreferences>(defaultPreferences());
	wikiRequest = $state<{ path?: string; createNote?: boolean; seq: number } | null>(null);
	private readonly guards = new ExitGuards();
	registerExitGuard = this.guards.registerExitGuard.bind(this.guards);
	hasExitGuard = this.guards.hasExitGuard.bind(this.guards);
	hasUnsavedExitGuard = this.guards.hasUnsavedExitGuard.bind(this.guards);
	guardExit = this.guards.guardExit.bind(this.guards);
	savingView = $state(false);
	hasUnsavedViewChanges = $derived(!preferencesEqual(this.preferences, this.savedPreferences));
	private savedPrefsRevision = '';

	// Global selected ISO week driving all workspace tabs (always synchronized with centerMs)
	private _centerMs = $state(Date.now());
	selectedWeekId = $state<string>(localWeekIdForMs(Date.now()));
	get centerMs(): number {
		return this._centerMs;
	}
	set centerMs(ms: number) {
		this._centerMs = ms;
		if (Number.isFinite(ms)) {
			const w = localWeekIdForMs(ms);
			if (w !== this.selectedWeekId) this.selectedWeekId = w;
		}
	}
	selectedWeekRange = $derived.by(() => {
		const id = isWeekId(this.selectedWeekId) ? this.selectedWeekId : localWeekIdForMs(Date.now());
		const { startMs, endMs } = weekLocalBounds(id);
		const currentId = localWeekIdForMs(Date.now());
		return {
			weekId: id,
			startMs,
			endMs,
			isCurrentWeek: id === currentId,
			isPastWeek: endMs <= Date.now()
		};
	});

	// Timeline state (single persistent instance)
	zoom = $state(DEFAULT_ZOOM);
	windowStartMs = $state(Date.now() - DAY_MS);
	windowEndMs = $state(Date.now() + DAY_MS);
	records = $state.raw<TimelineRecord[]>([]);
	overview = $state.raw<OverviewBucket[]>([]);
	timelineBounds = $derived.by<TimelineBoundsMs | null>(() => {
		const raw = this.bootstrap?.timeline_bounds;
		if (!raw) return null;
		const a = Date.parse(raw.start);
		const b = Date.parse(raw.end);
		if (!Number.isFinite(a) || !Number.isFinite(b)) return null;
		return { startMs: Math.min(a, b), endMs: Math.max(a, b) };
	});
	timelineView = $derived(buildTimelineColumns(this.streams,this.records,this.overview));
	timelinePreferences = $derived(resolveColumnPreferences(this.preferences,this.timelineView.aliases));
	timelineLoading = $state(false);
	timelineError = $state<string | null>(null);

	// Shared Sidebar navigation stack (never stacks drawers!)
	sidebarStack = $state<SidebarRoute[]>([]);
	sidebar = $derived<SidebarRoute>(
		this.sidebarStack.length > 0
			? this.sidebarStack[this.sidebarStack.length - 1]
			: { kind: 'closed' }
	);
	canGoBack = $derived(this.sidebarStack.length > 1 && !isMainSidebarRoute(this.sidebar));

	// Active drafts keyed by itemId (protected from SSE & persisted durably via draft.save)
	drafts = $state<Record<string, ActiveDraft>>({});
	private draftRevisions = new Map<string, string>();
	private draftSaveTimers = new Map<string, ReturnType<typeof setTimeout>>();
	private draftWrites = new Map<string, ActiveDraft>();
	private draftWarningRevisions = new Map<string, string>();
	private localOperationIds = new Set<string>();

	// Sync, SSE, Notices
	toasts = $state<ToastNotice[]>([]);
	vaultEpoch = $state(0);
	refreshSignal = $state(0);
	private archiveUpdates = $state(0);
	recordRefreshSignal = $derived(this.refreshSignal + this.archiveUpdates);
	private resetListeners = new Set<() => void>();
	private reloadingWorkspace: Promise<void> | null = null;

	onWorkspaceReset(listener: () => void): () => void {
		this.resetListeners.add(listener);
		return () => {
			this.resetListeners.delete(listener);
		};
	}

	bumpRecordRefresh() {
		this.archiveUpdates += 1;
	}

	// Imperative scroll callback hooked by TimelineCanvas
	private timelineJumpHandler: ((ms: number, zoom?: number) => void) | null = null;
	private timelineAbort: AbortController | null = null;
	private timelinePublishTimer: ReturnType<typeof setTimeout> | null = null;
	private timelineInteractionUntil = 0;
	private timelineRefreshTimer: ReturnType<typeof setTimeout> | null = null;
	private invalidationTimer: ReturnType<typeof setTimeout> | null = null;
	private registryInvalidated = false;
	private pendingInvalidation: 'status' | 'archive' | 'all' | null = null;
	private readonly connection = new EventConnection();
	private startup: AbortController | null = null;
	private statusRequest: AbortController | null = null;
	private statusPending = false;
	private popstateCleanup: (() => void) | null = null;
	private themeCleanup: (() => void) | null = null;
	private urlSyncTimer: ReturnType<typeof setTimeout> | null = null;
	private readonly panelSession = Math.random();
	private panelReturn: 'replace' | 'push' | null = null;

	// Derived conveniences
	streamsById = $derived.by(() => {
		const map = new Map<string, StreamDefinition>();
		for (const s of this.streams) map.set(s.id, s);
		return map;
	});

	authoredStreams = $derived(this.streams.filter((s) => isAuthoredStream(s)));

	isOwner = $derived(Boolean(this.bootstrap?.owner));
	isPrivateLocked = $derived(Boolean(this.bootstrap && this.bootstrap.public === false && !this.bootstrap.owner));
	isPublicVisitor = $derived(Boolean(this.bootstrap && this.bootstrap.public !== false && !this.bootstrap.owner));
	canGoogleAuth = $derived(Boolean(this.bootstrap?.capabilities?.google_auth));
	canKeyAuth = $derived(Boolean(this.bootstrap?.capabilities?.key_auth));
	canEdit = $derived(Boolean(this.bootstrap?.owner && this.bootstrap?.capabilities?.edit !== false));
	canUploadMedia = $derived(
		Boolean(this.canEdit && this.bootstrap?.capabilities?.media_upload !== false)
	);
	canRecord = $derived(Boolean(this.canEdit && this.bootstrap?.capabilities?.media_upload === true));
	isLocalMode = $derived(this.bootstrap?.mode === 'local');
	deviceId = $derived(this.bootstrap?.device_id || 'web-client');

	selectedTimelineId = $derived.by(() => {
		if (this.sidebar.kind === 'record') return this.sidebar.recordId;
		if (this.sidebar.kind === 'item') return this.sidebar.itemId;
		return undefined;
	});

	constructor(client: OslApiClient = apiClient) {
		this.api = client;
		const storeRef = this;
		this.timeTracker = new TimeTrackerStore({
			api: this.api,
			get canEdit() {
				return storeRef.canEdit;
			},
			get isOwner() {
				return storeRef.isOwner;
			},
			get streamsById() {
				return storeRef.streamsById;
			},
			submitOperation: (params) => this.submitOperation(params),
			notify: (msg, tone) => this.notify(msg, tone),
			describeError: (err) => this.describeError(err),
			onTimeMutation: () => this.refreshAfterMutation()
		});
	}

	registerTimelineJumpHandler(fn: ((ms: number, zoom?: number) => void) | null) {
		this.timelineJumpHandler = fn;
	}

	async init() {
		this.startup?.abort();
		this.statusRequest?.abort();
		const startup = new AbortController();
		this.startup = startup;
		this.bootstrapError = null;
		this.popstateCleanup?.();
		this.invalidateTimelineSnapshot();
		// 1. Pre-hydrate local layout sizes and theme immediately so first paint has zero flash
		this.preferences = prehydrateLocalLayout(this.preferences);
		this.applyTheme(this.preferences.theme || 'system');
		this.bindThemeListeners();

		// 2. Parse initial URL state before fetching so share links restore exact view
		let urlWorkspace: WorkspaceView | undefined;
		if (typeof window !== 'undefined') {
			const urlState = parseUrlState(window.location.search, window.location.pathname);
			urlWorkspace = urlState.workspace;
			if (urlWorkspace) this.preferences = { ...this.preferences, view: urlWorkspace };
			if (urlState.at !== undefined) this.centerMs = urlState.at;
			if (urlState.zoom !== undefined) this.zoom = clampZoom(urlState.zoom);
			if (urlState.sidebar.kind !== 'closed') {
				const initialSidebar = urlState.sidebar;
				if (initialSidebar.kind === 'collection' && initialSidebar.streamId === 'time_entries') {
					const wantsTitleFocus = initialSidebar.focus === 'title';
					const { focus: _drop, ...cleanRoute } = initialSidebar;
					this.sidebarStack = [cleanRoute];
					if (wantsTitleFocus) {
						this.timeTracker.requestTitleFocus({ showKeyboard: true });
						this.syncUrl(false);
					}
				} else {
					this.sidebarStack = [initialSidebar];
				}
			}

			const onPop = () => {
				if (this.panelReturn) {
					// The close/back action already updated the UI. Keep any date or
					// workspace change made while the panel was open.
					const push = this.panelReturn === 'push';
					this.panelReturn = null;
					this.syncUrl(push);
					return;
				}
				if (this.recorder.blocksNavigation) {
					this.syncUrl(false);
					return;
				}
				const parsed = parseUrlState(window.location.search, window.location.pathname);
				urlWorkspace = parsed.workspace;
				const workspace = parsed.workspace ?? this.savedPreferences.view ?? 'main';
				const switched = workspace !== this.preferences.view;
				if (switched) {
					this.cancelTimelineLoad();
					this.preferences = { ...this.preferences, view: workspace };
					syncLocalPreferences(this.preferences, this.savedPreferences);
				}
				// The jump handler selects a query resolution synchronously.
				if (parsed.zoom !== undefined) this.zoom = clampZoom(parsed.zoom);
				if (parsed.at !== undefined) {
					this.centerMs = parsed.at;
					if (!switched) this.timelineJumpHandler?.(parsed.at, this.zoom);
				}
				if (parsed.sidebar.kind === 'closed') {
					this.sidebarStack = [];
				} else {
					const target = serializeUrlState({ sidebar: parsed.sidebar });
					const index = this.sidebarStack.findLastIndex(sidebar => serializeUrlState({ sidebar }) === target);
					this.sidebarStack = index < 0 ? [parsed.sidebar] : this.sidebarStack.slice(0, index + 1);
				}
			};
			window.addEventListener('popstate', onPop);
			const resume = () => {
				if (this.pendingInvalidation && !document.hidden) this.queueRefresh();
			};
			document.addEventListener('visibilitychange', resume);
			this.popstateCleanup = () => {
				window.removeEventListener('popstate', onPop);
				document.removeEventListener('visibilitychange', resume);
			};
		}

		// A stalled server must leave a reachable retry action.
		const timeout = setTimeout(() => startup.abort(), 20_000);
		try {
			const boot = await this.api.getBootstrap(startup.signal);
			if (this.startup !== startup) return;
			this.bootstrap = boot;
			if (!boot.owner) {
				this.connection.close();
				this.streams = [];
				this.records = [];
				this.overview = [];
				this.sidebarStack = [];
				this.registryVersion = '';
				this.bootstrapError = null;
				this.ready = true;
				return;
			}
			const reg = await this.api.getStreams('current', startup.signal);
			if (this.startup !== startup) return;
			this.registryVersion = reg.registry_version;
			this.streams = reg.streams;
			this.hydratePreferences(boot, urlWorkspace);
			this.applyTheme(this.preferences.theme || 'system');
			this.bootstrapError = null;
			this.ready = true;

			if (boot.owner) {
				void this.recorder.restore().then(() => {
					if (this.recorder.pending && this.sidebar.kind === 'closed') {
						this.openSidebar({ kind: 'collection', streamId: 'notes' });
					}
				});
				this.loadDurableDrafts().catch(() => {});
			}

			// 3. Connect SSE for live invalidations & hydrate active timer state
			this.connectEvents();
			if (this.streamsById.has('time_entries')) {
				void this.timeTracker.init();
			}
		} catch (err) {
			if (this.startup !== startup) return;
			this.bootstrapError = startup.signal.aborted
				? 'The service took too long to respond.'
				: this.describeError(err);
			startup.abort();
		} finally {
			clearTimeout(timeout);
			if (this.startup === startup) this.startup = null;
		}
	}

	private bindThemeListeners() {
		this.themeCleanup?.();
		this.themeCleanup = null;
		if (typeof window === 'undefined') return;
		const desktop = window as Window & { __oslSyncTheme?: () => void };
		const sync = () => {
			this.applyTheme(this.preferences.theme || 'system');
		};
		desktop.__oslSyncTheme = sync;
		const mq = typeof window.matchMedia === 'function' ? window.matchMedia('(prefers-color-scheme: dark)') : null;
		const onMediaChange = () => {
			if ((this.preferences.theme || 'system') === 'system') {
				sync();
			}
		};
		mq?.addEventListener?.('change', onMediaChange);
		this.themeCleanup = () => {
			mq?.removeEventListener?.('change', onMediaChange);
			if (desktop.__oslSyncTheme === sync) {
				delete desktop.__oslSyncTheme;
			}
		};
	}

	private hydratePreferences(
		boot: BootstrapResponse,
		urlWorkspace?: WorkspaceView
	) {
		const { revision, value: saved } = extractSavedPreferences(
			boot.preferences as Record<string, unknown> | undefined
		);
		this.savedPrefsRevision = revision;
		this.savedPreferences = saved;

		const localOverride = readLocalPreferences();
		let working = localOverride
			? normalizePreferences(localOverride, saved)
			: normalizePreferences(saved);
		if (urlWorkspace) {
			working = { ...working, view: urlWorkspace };
		}
		this.preferences = working;
		syncLocalPreferences(this.preferences, this.savedPreferences);
	}

	applyTheme(theme: ThemeMode) {
		applyDocumentTheme(theme);
	}

	async updatePreferences(patch: Partial<TimelinePreferences>) {
		const next = normalizePreferences(patch, this.preferences);
		if (preferencesEqual(next, this.preferences)) return;
		const previous = this.preferences;
		const viewChanged = next.view !== previous.view;
		// A hidden source wasn't queried. Revealing it must load the current range
		// even if the user hasn't moved the viewport.
		const revealed = next.view === 'columns' && previous.hiddenColumns.some(id =>
			this.streamsById.has(id) && !next.hiddenColumns.includes(id));
		this.preferences = next;
		if (next.theme !== previous.theme) this.applyTheme(next.theme || 'system');
		syncLocalPreferences(this.preferences, this.savedPreferences);
		if (viewChanged) this.syncUrl(false);
		if (viewChanged) {
			// The destination owns its viewport and will request the right interval.
			this.cancelTimelineLoad();
		} else if (next.view !== 'main' && revealed) {
			await this.loadTimelineRange(this.windowStartMs, this.windowEndMs);
		}
	}

	async revertViewToSaved() {
		await this.updatePreferences(this.savedPreferences);
		this.notify('View restored', 'neutral');
	}

	async saveViewToAllDevices() {
		if (!this.canEdit || this.savingView) return;
		const snapshot = normalizePreferences(this.preferences);
		this.savingView = true;
		try {
			const res = await this.submitOperation({
				kind: 'preferences.update',
				item_id: 'timeline',
				base_revision: this.savedPrefsRevision,
				payload: snapshot as unknown as Record<string, unknown>,
				silent: true
			});
			this.savedPreferences = snapshot;
			if (res.revision) this.savedPrefsRevision = res.revision;
			syncLocalPreferences(this.preferences, this.savedPreferences);
			this.notify(
				res.status === 'saved-locally'
					? 'View saved locally'
					: 'View saved',
				'success'
			);
			this.refreshBootstrapQuietly().catch(() => {});
		} catch (err) {
			this.notify(this.describeError(err), 'error');
		} finally {
			this.savingView = false;
		}
	}

	togglePinColumn(streamId: string) {
		const pinned = new Set(this.timelinePreferences.pinnedColumns);
		if (pinned.has(streamId)) pinned.delete(streamId);
		else pinned.add(streamId);
		void this.updatePreferences({ pinnedColumns: [...pinned] });
	}

	toggleHideColumn(streamId: string) {
		const hidden = new Set(this.timelinePreferences.hiddenColumns);
		if (hidden.has(streamId)) hidden.delete(streamId);
		else hidden.add(streamId);
		void this.updatePreferences({ hiddenColumns: [...hidden] });
	}

	reorderColumns(newOrder: string[]) {
		void this.updatePreferences({ columnOrder: newOrder });
	}

	setSidebarWidth(widthPx: number) {
		void this.updatePreferences({ sidebarWidth: widthPx });
	}

	setColumnWidth(streamId: string, renderedWidthPx: number) {
		if (!streamId) return;
		const scale = this.preferences.columnWidthScale ?? DEFAULT_COLUMN_WIDTH_SCALE;
		const base = baseWidthForRenderedColumnWidth(renderedWidthPx, scale);
		const current = this.timelinePreferences.columnWidths ?? {};
		void this.updatePreferences({ columnWidths: { ...current, [streamId]: base } });
	}

	resetColumnWidth(streamId: string) {
		const current = this.timelinePreferences.columnWidths ?? {};
		if (!(streamId in current)) return;
		const nextWidths = { ...current };
		delete nextWidths[streamId];
		void this.updatePreferences({ columnWidths: nextWidths });
	}

	setColumnWidthScale(scale: number) {
		void this.updatePreferences({ columnWidthScale: scale });
	}

	sendColumnToEnd(streamId: string) {
		const all = this.timelineView.streams.map((s) => s.id);
		const existing = this.timelinePreferences.columnOrder.length
			? this.timelinePreferences.columnOrder
			: all;
		const set = new Set([...existing, ...all]);
		const ordered = [...set].filter((id) => id !== streamId);
		ordered.push(streamId);
		const pinned = this.timelinePreferences.pinnedColumns.filter((id) => id !== streamId);
		void this.updatePreferences({ columnOrder: ordered, pinnedColumns: pinned });
	}

	private connectEvents() {
		this.connection.open(this.api, this.bootstrap?.event_cursor, {
			reconnect: () => {
				this.timeTracker.handleReconnect();
				this.scheduleInvalidation('item.update', undefined, 'time_entries');
			},
			invalidate: (ev) => {
				this.timeTracker.handleSSEInvalidation(ev);
				this.scheduleInvalidation(ev.kind, ev.item_id, ev.stream_id);
				void this.checkDraftUpdate(ev);
			},
			reset: () => {
				void this.refreshBootstrapQuietly();
				this.scheduleInvalidation('definition.update');
			}
		});
	}

	private async checkDraftUpdate(ev: SSEInvalidation) {
		const itemId = ev.item_id;
		const draft = itemId ? this.drafts[itemId] : undefined;
		// Draft saves and preferences do not change the authored item.
		if (!itemId || !draft?.dirty || !ev.revision ||
			!(ev.kind?.startsWith('item.') || ev.kind === 'status.change') ||
			ev.revision === draft.baseRevision || this.localOperationIds.has(ev.revision)) return;

		try {
			// An invalidation can be a replay. Confirm the current item revision,
			// then recheck the draft in case it was saved/discarded during the read.
			const item = await this.api.getItem(itemId);
			const currentDraft = this.drafts[itemId];
			if (!currentDraft?.dirty || currentDraft.baseRevision !== draft.baseRevision ||
				item.revision !== ev.revision || item.revision === currentDraft.baseRevision ||
				this.localOperationIds.has(item.revision)) return;
			const warningRevision = `${currentDraft.baseRevision}:${item.revision}`;
			if (this.draftWarningRevisions.get(itemId) === warningRevision) return;
			this.draftWarningRevisions.set(itemId, warningRevision);
			this.notify('Updated elsewhere; draft kept.', 'warning');
		} catch {
			// A failed read is not evidence of an external edit. Keep the draft.
		}
	}

	private scheduleInvalidation(kind?: string, itemId?: string, streamId?: string) {
		this.registryInvalidated ||= kind === 'definition.update';
		// Autosaves and most preferences affect sync status, not visible records.
		// Journal site preferences (e.g. contact email) refresh the journal view.
		// Keep the broadest change seen during this burst.
		if (kind === 'draft.save' || (kind === 'preferences.update' && itemId !== 'journal')) {
			this.pendingInvalidation ??= 'status';
		} else {
			this.invalidateTimelineSnapshot();
			if (this.pendingInvalidation !== 'all') {
				this.pendingInvalidation = kind === 'source.changed' ? 'archive' : 'all';
			}
		}
		this.queueRefresh(streamId === 'time_entries');
	}

	private queueRefresh(immediate = false) {
		if (typeof document !== 'undefined' && document.hidden) return;
		if (immediate && this.invalidationTimer) {
			clearTimeout(this.invalidationTimer);
			this.invalidationTimer = null;
		}
		if (this.invalidationTimer) return;
		// Collector bursts share one refresh, without starving updates during a continuous feed.
		// Stopwatch transitions flush immediately so live metrics and timelines update in real time.
		this.invalidationTimer = setTimeout(async () => {
			this.invalidationTimer = null;
			if (typeof document !== 'undefined' && document.hidden) return;
			const refreshRegistry = this.registryInvalidated;
			const changes = this.pendingInvalidation;
			this.pendingInvalidation = null;
			this.registryInvalidated = false;
			if (refreshRegistry) await this.refreshRegistry().catch(() => {});
			// A burst of collector updates should not keep cancelling a slow read.
			if (this.statusRequest) this.statusPending = true;
			else void this.refreshBootstrapQuietly();
			if (changes === 'status') return;
			if (this.preferences.view !== 'main') void this.loadTimelineRange(this.windowStartMs, this.windowEndMs, true);
			if (changes === 'all') this.refreshSignal += 1;
			else this.archiveUpdates += 1;
		}, immediate ? 0 : 500);
	}

	async signOut() {
		await this.api.logout();
		// Once the server has locked this session, hide owner actions immediately,
		// even when the next status read is slow or offline.
		this.statusRequest?.abort();
		this.api.abortReads();
		this.cancelTimelineLoad();
		this.invalidateTimelineSnapshot();
		clearWaveformCache();
		this.historicalDefs.clear();
		for (const timer of this.draftSaveTimers.values()) clearTimeout(timer);
		this.draftSaveTimers.clear();
		this.draftRevisions.clear();
		this.draftWrites.clear();
		this.draftWarningRevisions.clear();
		this.localOperationIds.clear();
		this.drafts = {};
		this.timeTracker.resetOnSignOut();
		if (this.bootstrap) {
			this.bootstrap = { ...this.bootstrap, owner: false, csrf_token: undefined, preferences: {} };
			this.connection.close();
			this.streams = [];
			this.records = [];
			this.overview = [];
			this.sidebarStack = [];
		}
		for (const listener of this.resetListeners) listener();
		this.vaultEpoch += 1;
		await this.refreshBootstrapQuietly();
	}

	async refreshBootstrapQuietly() {
		this.statusRequest?.abort();
		this.statusPending = false;
		const request = new AbortController();
		this.statusRequest = request;
		try {
			const boot = await this.api.getBootstrap(request.signal);
			if (request.signal.aborted) return;
			const prevNodeId = this.bootstrap?.sync?.node_id || '';
			const prevDeviceId = this.bootstrap?.device_id || '';
			const nextNodeId = boot.sync?.node_id || '';
			const nextDeviceId = boot.device_id || '';
			const vaultChanged =
				Boolean(this.bootstrap?.owner && boot.owner) &&
				((Boolean(prevNodeId && nextNodeId) && prevNodeId !== nextNodeId) ||
					(Boolean(prevDeviceId && nextDeviceId) && prevDeviceId !== nextDeviceId));
			if (vaultChanged) {
				this.bootstrap = boot;
				void this.reloadWorkspace();
				return;
			}
			const wasOwner = this.isOwner;
			this.bootstrap = boot;
			if (wasOwner !== boot.owner) {
				if (boot.owner) {
					this.connectEvents();
					void this.loadDurableDrafts().catch(() => {});
					if (this.streamsById.has('time_entries')) void this.timeTracker.refresh({ silent: true });
				} else {
					this.connection.close();
					this.streams = [];
					this.records = [];
					this.overview = [];
					this.sidebarStack = [];
				}
			}
			const { revision, value: saved } = extractSavedPreferences(
				boot.preferences as Record<string, unknown> | undefined
			);
			if (revision !== this.savedPrefsRevision || !preferencesEqual(saved, this.savedPreferences)) {
				const hadLocalChanges = this.hasUnsavedViewChanges;
				this.savedPrefsRevision = revision;
				this.savedPreferences = saved;
				if (!hadLocalChanges) void this.updatePreferences(saved);
				syncLocalPreferences(this.preferences, this.savedPreferences);
			}
			if (boot.registry_version !== this.registryVersion) {
				await this.refreshRegistry();
			}
		} catch {
			// quiet background refresh
		} finally {
			if (this.statusRequest === request) {
				this.statusRequest = null;
				if (this.statusPending && !request.signal.aborted) {
					this.pendingInvalidation ??= 'status';
					this.queueRefresh();
				}
			}
		}
	}

	async refreshRegistry() {
		const reg = await this.api.getStreams('current');
		if (reg.registry_version !== this.registryVersion) this.invalidateTimelineSnapshot();
		this.registryVersion = reg.registry_version;
		this.streams = reg.streams;
	}

	async reloadWorkspace() {
		if (this.reloadingWorkspace) return this.reloadingWorkspace;
		const task = this.performReloadWorkspace();
		this.reloadingWorkspace = task;
		try {
			await task;
		} finally {
			if (this.reloadingWorkspace === task) this.reloadingWorkspace = null;
		}
	}

	private async performReloadWorkspace() {
		// 1. Stop all in-flight work from the previous vault before reading the new vault.
		this.connection.close();
		this.statusRequest?.abort();
		this.statusRequest = null;
		this.statusPending = false;
		if (this.invalidationTimer) {
			clearTimeout(this.invalidationTimer);
			this.invalidationTimer = null;
		}
		this.pendingInvalidation = null;
		this.registryInvalidated = false;
		this.cancelTimelineLoad();
		this.api.abortReads();

		// 2. Clear every cached piece of vault state synchronously so no old data can remain visible.
		clearWaveformCache();
		this.invalidateTimelineSnapshot();
		this.timelineRequestKey = '';
		this.timelineError = null;
		this.records = [];
		this.overview = [];
		this.streams = [];
		this.registryVersion = '';
		this.historicalDefs.clear();
		this.wikiRequest = null;
		for (const timer of this.draftSaveTimers.values()) clearTimeout(timer);
		this.draftSaveTimers.clear();
		this.draftRevisions.clear();
		this.draftWrites.clear();
		this.draftWarningRevisions.clear();
		this.localOperationIds.clear();
		this.drafts = {};
		this.timeTracker.reset();

		// Discard item/record detail routes that belonged to the previous vault.
		if (this.sidebar.kind === 'item' || this.sidebar.kind === 'record') {
			this.sidebarStack = [];
			this.syncUrl(false);
		} else if (this.sidebarStack.length > 1) {
			this.sidebarStack = [this.sidebar];
		}

		// Reset saved view layout from the previous vault while preserving active workspace tab & theme.
		const currentView = this.preferences.view;
		const currentTheme = this.preferences.theme;
		this.savedPrefsRevision = '';
		this.savedPreferences = defaultPreferences();
		this.preferences = normalizePreferences({ view: currentView, theme: currentTheme });
		syncLocalPreferences(this.preferences, this.savedPreferences);

		// Notify auxiliary stores (such as JournalStore) to abort loads and clear cached data.
		for (const listener of this.resetListeners) listener();

		// 3. Hydrate fresh bootstrap, preferences, and stream registry from the newly active vault.
		const request = new AbortController();
		this.statusRequest = request;
		try {
			const boot = await this.api.getBootstrap(request.signal);
			if (request.signal.aborted) return;
			this.bootstrap = boot;
			if (!boot.owner) {
				this.streams = [];
				this.records = [];
				this.overview = [];
				this.sidebarStack = [];
				this.registryVersion = '';
				return;
			}
			const { revision, value: saved } = extractSavedPreferences(
				boot.preferences as Record<string, unknown> | undefined
			);
			this.savedPrefsRevision = revision;
			this.savedPreferences = saved;
			this.preferences = normalizePreferences(
				{ ...saved, view: currentView, theme: currentTheme ?? saved.theme },
				saved
			);
			syncLocalPreferences(this.preferences, this.savedPreferences);
			this.applyTheme(this.preferences.theme || 'system');

			await this.refreshRegistry().catch(() => {});
		} catch {
			// Keep cleared state if node is temporarily unreachable.
		} finally {
			if (this.statusRequest === request) this.statusRequest = null;
		}

		// 4. Advance vaultEpoch so all views/panels remount or reset against the hydrated vault,
		// then reconnect SSE with the new vault's cursor and reload live workspace data.
		this.vaultEpoch += 1;
		if (this.isOwner) {
			this.connectEvents();
			void this.loadDurableDrafts().catch(() => {});
			if (this.streamsById.has('time_entries')) {
				void this.timeTracker.refresh({ silent: true });
			}
			if (this.preferences.view === 'timeline') {
				const { startMs, endMs } = this.selectedWeekRange;
				void this.loadTimelineRange(startMs, endMs, true);
			} else if (this.preferences.view === 'columns') {
				const { startMs, endMs } = this.selectedWeekRange;
				const rangeStart = this.windowEndMs > this.windowStartMs ? this.windowStartMs : startMs;
				const rangeEnd = this.windowEndMs > this.windowStartMs ? this.windowEndMs : endMs;
				void this.loadTimelineRange(rangeStart, rangeEnd, true);
			}
		}
		this.refreshSignal += 1;
	}

	async resolveStreamDefinition(
		streamId: string,
		definitionRevision?: string
	): Promise<StreamDefinition | undefined> {
		if (!streamId) return undefined;
		if (definitionRevision) {
			const current = this.streamsById.get(streamId);
			if (current?.revision === definitionRevision) return current;
			const cacheKey = `${streamId}:${definitionRevision}`;
			const cached = this.historicalDefs.get(cacheKey);
			if (cached) return cached;
			try {
				const exact = await this.api.getStreamDefinition(streamId, definitionRevision);
				if (exact.id !== streamId || exact.revision !== definitionRevision) return undefined;
				this.historicalDefs.set(cacheKey, exact);
				return exact;
			} catch {
				// A missing historical interpretation must not inherit current units,
				// fields or edit rules, even when its display version is identical.
				return undefined;
			}
		}
		return this.streamsById.get(streamId);
	}

	/**
	 * Bounded Timeline query with automatic AbortController cancellation for obsolete requests.
	 * Preserves previously loaded records while fetching so Timeline never flashes blank.
	 */
	private timelineRequestKey = '';
	private timelineReload = false;
	private timelineDataVersion = 0;
	private timelineSnapshot: { start: number; end: number; key: string } | null = null;
	private cancelTimelineLoad() {
		this.finishTimelineRead();
		if (this.timelinePublishTimer) clearTimeout(this.timelinePublishTimer);
		if (this.timelineRefreshTimer) clearTimeout(this.timelineRefreshTimer);
		this.timelinePublishTimer = this.timelineRefreshTimer = null;
		this.timelineReload = false;
	}
	private finishTimelineRead() {
		// Slots only describe pending reads. Cancel a slower slot request and
		// retire its placeholders even if a page failed or navigation interrupted it.
		if (!this.timelineAbort) return;
		this.timelineAbort.abort();
		this.timelineAbort = null;
		if (this.overview.some(b => b.calculation.id === 'slot')) {
			this.overview = this.overview.filter(b => b.calculation.id !== 'slot');
		}
		this.timelineLoading = false;
	}
	private invalidateTimelineSnapshot() {
		this.timelineDataVersion++;
		this.timelineSnapshot = null;
	}
	deferTimelinePublication() {
		this.timelineInteractionUntil = Date.now() + 200;
	}

	async loadTimelineRange(startMs: number, endMs: number, refresh = false) {
		if (refresh) this.invalidateTimelineSnapshot();
		const resolution = this.preferences.view === 'columns' ? resolutionForZoom(this.zoom) : 'records';
		const streams = this.streams
			.filter((s) => this.preferences.view !== 'columns' ? isFeedStream(s) : !this.preferences.hiddenColumns.includes(s.id))
			.map((s) => s.id);
		// Fetch pinned/leftmost columns and feed contributors first, rather than making
		// them wait behind archives that are currently far to the right of the viewport.
		const preferences = this.timelinePreferences;
		const priority = new Map<string, number>();
		for (const id of [...preferences.pinnedColumns, ...preferences.columnOrder]) {
			const source = this.timelineView.parents.get(id) || id;
			if (!priority.has(source)) priority.set(source, priority.size);
		}
		for (const s of this.streams) {
			if (isFeedStream(s) && !priority.has(s.id)) priority.set(s.id, priority.size);
		}
		streams.sort((a, b) => (priority.get(a) ?? Infinity) - (priority.get(b) ?? Infinity));
		const key = JSON.stringify([startMs, endMs, resolution, streams]);
		if (this.timelineLoading && key === this.timelineRequestKey) {
			this.timelineReload ||= refresh;
			return;
		}
		this.cancelTimelineLoad();
		this.timelineRequestKey = key;
		this.windowStartMs = startMs;
		this.windowEndMs = endMs;
		const controller = new AbortController();
		this.timelineAbort = controller;
		this.timelineLoading = true;
		this.timelineError = null;
		const params = { start: new Date(startMs).toISOString(), end: new Date(endMs).toISOString(),
			resolution, limit: 500 };
		const dataVersion = this.timelineDataVersion;
		const snapshotKey = JSON.stringify([resolution, [...streams].sort()]);
		const previousSnapshot = this.timelineSnapshot?.key === snapshotKey &&
			this.timelineSnapshot.end > startMs && this.timelineSnapshot.start < endMs ? this.timelineSnapshot : null;
		const ranges = uncoveredTimelineRanges(startMs, endMs, previousSnapshot);
		// Only a fully loaded snapshot can be reused by a later viewport request.
		this.timelineSnapshot = null;
		let publish: ((force?: boolean) => void) | undefined;
		try {
			if (!streams.length) { this.records = []; this.overview = []; return; }
			if (resolution !== 'records') {
				const page = await this.api.getTimeline({ ...params, streams }, controller.signal);
				if (controller.signal.aborted) return;
				this.records = page.items || [];
				this.overview = page.overview || [];
			} else {
				const streamSet = new Set(streams);
				const recordKey = (r: TimelineRecord) => `${r.stream_id}:${r.id}`;
				const records = new Map(this.records.filter(r => {
					const start = Date.parse(r.event_time || '');
					const end = Date.parse(r.end_time || r.event_time || '');
					return streamSet.has(r.stream_id) && start < endMs && end >= startMs;
				}).map(r => [recordKey(r), r]));
				// Authored queries select by start time; imported queries may select by
				// interval overlap. An empty edge response cannot delete a duration card
				// already supplied by the complete retained interval.
				const retainedIds = previousSnapshot ? new Set(records.keys()) : null;
				const recordIds = new Map<string, Set<string>>();
				for (const [id, record] of records) {
					if (!recordIds.has(record.stream_id)) recordIds.set(record.stream_id, new Set());
					recordIds.get(record.stream_id)!.add(id);
				}
				const resolved = new Set<string>();
				let dirty = ranges.length > 0 || records.size !== this.records.length;
				let publishedBatches = 0;
				// Fetch exact card-position slots in parallel so loading placeholders appear ONLY where real cards exist.
				if (this.preferences.view === 'columns' && ranges.length) void this.api
					.getTimelineSlots(
						{
							start: params.start,
							end: params.end,
							streams
						},
						controller.signal
					)
					.then((slotPage) => {
						if (controller.signal.aborted) return;
						const pendingSlots = (slotPage.overview || []).filter((b) => !resolved.has(b.stream_id));
						if (pendingSlots.length > 0) {
							this.overview = pendingSlots;
						}
					})
					.catch(() => {});
				publish = (force = false) => {
					this.timelinePublishTimer = null;
					if (!dirty || controller.signal.aborted) return;
					const delay = this.timelineInteractionUntil - Date.now();
					if (!force && delay > 0) {
						this.timelinePublishTimer = setTimeout(publish!, delay);
						return;
					}
					dirty = false;
					publishedBatches++;
					this.records = [...records.values()];
					// Retain placeholders/aggregates only for sources that have not supplied records yet.
					if (this.overview.length) {
						this.overview = this.overview.filter(b => !resolved.has(b.stream_id));
					}
				};
				const rangeRecords = ranges.map(() => new Map<string, Set<string>>());
				const concurrency = Math.max(1, Math.floor(6 / Math.max(1, ranges.length)));
				const results = await Promise.allSettled(ranges.map(async (range, rangeIndex) => {
					const received = rangeRecords[rangeIndex];
					const rangeStartIso = new Date(range.start).toISOString();
					const rangeEndIso = new Date(range.end).toISOString();
					const onItems = (stream: string, items: TimelineRecord[], first: boolean, complete: boolean) => {
						if (first) received.set(stream, new Set());
						const seen = received.get(stream)!;
						for (const record of items) {
							const id = recordKey(record);
							seen.add(id);
							records.set(id, record);
							if (!recordIds.has(record.stream_id)) recordIds.set(record.stream_id, new Set());
							recordIds.get(record.stream_id)!.add(id);
						}
						// Reconcile only the queried interval, preserving the complete overlap
						// and later pages until this source's authoritative snapshot arrives.
						if (complete) {
							for (const id of recordIds.get(stream) || []) {
								if (retainedIds?.has(id) || rangeRecords.some(snapshot => snapshot.get(stream)?.has(id))) continue;
								const record = records.get(id)!;
								const start = Date.parse(record.event_time || '');
								const end = Date.parse(record.end_time || record.event_time || '');
								if (start < range.end && end >= range.start) {
									records.delete(id);
									recordIds.get(stream)!.delete(id);
								}
							}
						}
						if (complete || items.length) resolved.add(stream);
						dirty = true;
						// Publish the first batch quickly so cards appear right away, then coalesce
						// remaining pages while dense streams finish so we don't re-project 20k rows every frame.
						if (!this.timelinePublishTimer) {
							this.timelinePublishTimer = setTimeout(publish!, publishedBatches === 0 ? 80 : 650);
						}
					};
					// Give each stream its own cursor when stream count is reasonable so one dense
					// stream (e.g. 15k file events) never stalls quiet columns sharing a group cursor.
					const { restarted } = streams.length <= 24
						? await loadStreamPages(
							streams,
							controller.signal,
							(stream, cursor) => this.api.getTimeline({
								...params,
								start: rangeStartIso,
								end: rangeEndIso,
								streams: [stream],
								cursor
							}, controller.signal),
							onItems,
							concurrency
						)
						: await loadTimelinePages(
							streams,
							controller.signal,
							(group, cursor) => this.api.getTimeline({
								...params,
								start: rangeStartIso,
								end: rangeEndIso,
								streams: group,
								cursor
							}, controller.signal),
							onItems,
							concurrency
						);
					// A cursor restart can leave the overlap or other groups on an older
					// generation. Keep them visible, but revalidate on the next range read.
					if (restarted && !controller.signal.aborted) this.invalidateTimelineSnapshot();
				}));
				const failure = results.find((result) => result.status === 'rejected');
				if (failure?.status === 'rejected') throw failure.reason;
				if (!controller.signal.aborted) {
					if (dataVersion === this.timelineDataVersion) this.timelineSnapshot = { start: startMs, end: endMs, key: snapshotKey };
				}
			}
		} catch (error) {
			if (!controller.signal.aborted) this.timelineError = this.describeError(error);
		} finally {
			if (!controller.signal.aborted) {
				if (this.timelinePublishTimer) clearTimeout(this.timelinePublishTimer);
				publish?.(true);
				this.finishTimelineRead();
				if (this.timelineReload) {
					this.timelineReload = false;
					this.timelineRefreshTimer = setTimeout(() => {
						this.timelineRefreshTimer = null;
						if (this.timelineRequestKey === key) void this.loadTimelineRange(startMs, endMs);
					}, 500);
				}
			}
		}
	}

	async loadMoreTimeline() { await this.loadTimelineRange(this.windowStartMs, this.windowEndMs, true); }

	handleViewportChange(centerMs: number, zoom: number) {
		this.centerMs = centerMs;
		this.zoom = clampZoom(zoom);
		this.scheduleUrlSync();
	}

	selectWeek(id: string) {
		const normalized = id.trim().toLowerCase();
		if (!isWeekId(normalized)) return;
		this.selectedWeekId = normalized;
		const { startMs, endMs } = weekLocalBounds(normalized);
		const now = Date.now();
		const targetMs = now >= startMs && now < endMs ? now : startMs + Math.floor((endMs - startMs) / 2);
		this._centerMs = targetMs;
		this.timelineJumpHandler?.(targetMs, this.zoom);
		this.syncUrl(false);
	}

	stepWeek(direction: -1 | 1) {
		const base = isWeekId(this.selectedWeekId) ? this.selectedWeekId : localWeekIdForMs(Date.now());
		const nextId = formatIsoWeekId(monday(base) + direction * 7 * DAY_MS);
		this.selectWeek(nextId);
	}

	jumpTo(ms: number, nextZoom?: number, view: 'timeline' | 'columns' = 'timeline') {
		const z = clampZoom(nextZoom ?? this.zoom);
		const viewChanged = this.preferences.view !== view;
		this.centerMs = ms;
		this.selectedWeekId = localWeekIdForMs(ms);
		this.zoom = z;
		if (viewChanged) void this.updatePreferences({ view });
		else {
			this.timelineJumpHandler?.(ms, z);
			this.syncUrl(false);
		}
	}

	jumpToNow() {
		this.jumpTo(
			Date.now(),
			Math.max(this.zoom, 0.8),
			this.preferences.view === 'columns' ? 'columns' : 'timeline'
		);
	}

	stepPeriod(direction: -1 | 1) {
		if (this.preferences.view !== 'columns') {
			const date = new Date(this.centerMs);
			date.setDate(date.getDate() + direction);
			this.jumpTo(date.getTime());
			return;
		}
		const res = resolutionForZoom(this.zoom);
		let delta = DAY_MS;
		if (res === 'records' || res === 'hour') delta = HOUR_MS * 6;
		else if (res === '3h' || res === 'period' || res === '12h') delta = HOUR_MS * 12;
		else if (res === 'day') delta = DAY_MS;
		else if (res === 'week') delta = DAY_MS * 7;
		else if (res === 'month') delta = DAY_MS * 30;
		else if (res === 'year') delta = DAY_MS * 365;
		else delta = DAY_MS * 365 * 5;
		this.jumpTo(this.centerMs + direction * delta, undefined, 'columns');
	}

	zoomBy(factor: number) {
		const nextZoom = clampZoom(this.zoom * factor);
		this.jumpTo(
			this.centerMs,
			nextZoom,
			this.preferences.view === 'columns' ? 'columns' : 'timeline'
		);
	}

	// --- Sidebar stack navigation (no stacked drawers) ---

	private panelDepth() {
		if (!this.popstateCleanup || typeof window === 'undefined') return 0;
		const state = window.history.state;
		return state?.oslSession === this.panelSession ? state.oslDepth as number : 0;
	}

	private returnFromPanel(steps: number) {
		// Traverse only entries pushed by this app instance. A deep link has
		// no parent here, so closing it must never leave the app.
		const count = Math.min(steps, this.panelDepth());
		if (!count) return this.syncUrl(false);
		if (this.panelReturn) return;
		this.panelReturn = 'replace';
		window.history.go(-count);
	}

	openSidebar(route: SidebarRoute) {
		if (this.recorder.blocksNavigation) {
			if (this.sidebar.kind !== 'closed') return;
			route = { kind: 'collection', streamId: 'notes' };
		}
		if (route.kind === 'closed') {
			this.closeSidebar();
			return;
		}
		let cleanRoute: SidebarRoute = route;
		if (route.kind === 'collection' && route.streamId === 'time_entries' && route.focus === 'title') {
			const { focus: _drop, ...rest } = route;
			cleanRoute = rest;
			this.timeTracker.requestTitleFocus({ showKeyboard: true });
		}
		const current = this.sidebar;
		if (JSON.stringify(current) === JSON.stringify(cleanRoute)) return;
		if (isMainSidebarRoute(cleanRoute)) {
			this.sidebarStack = [cleanRoute];
		} else {
			this.sidebarStack = [...this.sidebarStack.slice(-24), cleanRoute];
		}
		this.syncUrl(current.kind === 'closed' || !isMainSidebarRoute(cleanRoute));
	}

	navigatePath(path: string): boolean {
		if (typeof window === 'undefined' || !path.startsWith('/') || path.startsWith('//')) return false;
		if (this.recorder.blocksNavigation) return false;
		let parsedUrl: URL;
		try {
			parsedUrl = new URL(path, window.location.origin);
		} catch {
			return false;
		}
		const state = parseUrlState(parsedUrl.search, parsedUrl.pathname);
		if (state.workspace && state.workspace !== this.preferences.view) {
			void this.updatePreferences({ view: state.workspace });
		}
		if (state.zoom !== undefined) this.zoom = clampZoom(state.zoom);
		if (state.at !== undefined) {
			this.centerMs = state.at;
			this.timelineJumpHandler?.(state.at, this.zoom);
		}
		if (state.sidebar.kind === 'closed') {
			if (this.sidebar.kind !== 'closed') this.closeSidebar();
		} else {
			this.openSidebar(state.sidebar);
		}
		if (parsedUrl.pathname !== window.location.pathname) {
			window.history.replaceState(window.history.state, '', parsedUrl.pathname + serializeUrlState({
				workspace: this.preferences.view,
				sidebar: this.sidebar
			}));
			window.dispatchEvent(new PopStateEvent('popstate'));
		}
		return true;
	}

	requestCloseSidebar() {
		this.guardExit('item-editor', () => this.closeSidebar());
	}

	requestGoBackSidebar() {
		this.guardExit('item-editor', () => this.goBackSidebar());
	}

	requestOpenSidebar(route: SidebarRoute) {
		this.guardExit('item-editor', () => this.openSidebar(route));
	}

	goBackSidebar() {
		if (this.recorder.blocksNavigation) return;
		if (this.sidebarStack.length <= 1) {
			this.closeSidebar();
			return;
		}
		this.sidebarStack = this.sidebarStack.slice(0, -1);
		this.returnFromPanel(1);
	}

	closeSidebar() {
		if (this.recorder.blocksNavigation) return;
		this.sidebarStack = [];
		this.returnFromPanel(Infinity);
	}

	openRecordFromTimeline(record: TimelineRecord) {
		record = sourceRecord(record);
		// Authored items always open live so users can edit or delete without getting stuck in read-only mode.
		if (record.origin === 'authored' && record.item_id) {
			this.openSidebar({
				kind: 'item',
				itemId: record.item_id
			});
			return;
		}
		this.openSidebar({
			kind: 'record',
			recordId: record.id,
			revision: record.revision || undefined,
			streamId: record.stream_id,
			itemId: record.item_id || undefined
		});
	}

	// --- Durable Draft protection (persisted via draft.save so port/restart cannot lose work) ---

	async loadDurableDrafts() {
		if (!this.isOwner) return;
		const page = await this.api.getDrafts();
		if (!this.isOwner) return;
		const hydrated: Record<string, ActiveDraft> = { ...this.drafts };
		for (const d of page.items || []) {
			if (!d.item_id) continue;
			if (d.revision) this.draftRevisions.set(d.item_id, d.revision);
			if (hydrated[d.item_id]?.dirty) continue;
			const hasContent = Boolean(d.body) || Object.keys(d.fields || {}).length > 0;
			if (!hasContent) continue;
			hydrated[d.item_id] = {
				itemId: d.item_id,
				streamId: String(d.fields?.stream_id || ''),
				baseRevision: d.base_revision || '',
				fields: d.fields || {},
				body: d.body || '',
				dirty: true
			};
		}
		this.drafts = hydrated;
	}

	setDraft(draft: ActiveDraft) {
		this.drafts = { ...this.drafts, [draft.itemId]: draft };
		if (!this.canEdit) return;

		const prevTimer = this.draftSaveTimers.get(draft.itemId);
		if (prevTimer) clearTimeout(prevTimer);
		this.draftSaveTimers.set(
			draft.itemId,
			setTimeout(() => {
				this.draftSaveTimers.delete(draft.itemId);
				this.persistDraftToBackend(draft).catch(() => {});
			}, 650)
		);
	}

	private async persistDraftToBackend(draft: ActiveDraft) {
		if (!this.canEdit) return;
		// A save must use the revision returned by the previous one. While it is
		// running keep only the latest pending edit, including an explicit clear.
		const id = draft.itemId;
		const saving = this.draftWrites.has(id);
		this.draftWrites.set(id, draft);
		if (saving) return;
		try {
			await this.writeDraft(draft);
		} finally {
			const latest = this.draftWrites.get(id);
			this.draftWrites.delete(id);
			if (latest && latest !== draft) await this.persistDraftToBackend(latest);
		}
	}

	private async writeDraft(draft: ActiveDraft) {
		const op: MutationOperation = {
			id: createOperationId(),
			device_id: this.deviceId,
			kind: 'draft.save',
			item_id: draft.itemId,
			base_revision: this.draftRevisions.get(draft.itemId) || '',
			schema_version: 1,
			edited_at: new Date().toISOString(),
			dependencies: [],
			payload: {
				item_id: draft.itemId,
				base_revision: draft.baseRevision,
				fields: draft.fields,
				body: draft.body,
				updated_at: new Date().toISOString()
			}
		};
		const res = await this.api.applyOperation(op);
		if (res.revision) {
			this.draftRevisions.set(draft.itemId, res.revision);
		}
	}

	clearDraft(itemId: string) {
		this.draftWarningRevisions.delete(itemId);
		const prevTimer = this.draftSaveTimers.get(itemId);
		if (prevTimer) {
			clearTimeout(prevTimer);
			this.draftSaveTimers.delete(itemId);
		}
		if (!this.drafts[itemId]) return;
		const next = { ...this.drafts };
		delete next[itemId];
		this.drafts = next;

		if (this.canEdit && (this.draftRevisions.has(itemId) || this.draftWrites.has(itemId))) {
			// Clear durable draft record on backend quietly
			this.persistDraftToBackend({
				itemId,
				streamId: '',
				baseRevision: '',
				fields: {},
				body: '',
				dirty: false
			}).catch(() => {});
		}
	}

	// --- Shared idempotent operations ---

	async submitOperation(params: {
		id?: string;
		kind: MutationOperation['kind'];
		item_id: string;
		base_revision: string;
		payload: Record<string, unknown>;
		dependencies?: string[];
		silent?: boolean;
		edited_at?: string;
		device_id?: string;
	}): Promise<OperationResult> {
		const op: MutationOperation = {
			id: params.id || createOperationId(),
			device_id: params.device_id || this.deviceId,
			kind: params.kind,
			item_id: params.item_id,
			base_revision: params.base_revision,
			schema_version: 1,
			edited_at: params.edited_at || new Date().toISOString(),
			dependencies: params.dependencies || [],
			payload: params.payload
		};

		// Authored item revisions use operation IDs. Remember this session's
		// saves before sending, since SSE may arrive before the HTTP response.
		this.localOperationIds.add(op.id);
		if (this.localOperationIds.size > 1000) {
			this.localOperationIds.delete(this.localOperationIds.values().next().value!);
		}
		const result = await this.api.applyOperation(op);

		if (!params.silent) {
			if (result.status === 'saved-locally' || result.status === 'accepted') {
				this.notify('Saved', 'success');
			}
		}

		if (!params.silent) {
			this.refreshAfterMutation();
		}

		return result;
	}

	private refreshAfterMutation() {
		this.refreshBootstrapQuietly().catch(() => {});
		this.invalidateTimelineSnapshot();
		if (this.preferences.view !== 'main') this.loadTimelineRange(this.windowStartMs, this.windowEndMs, true).catch(() => {});
		this.refreshSignal += 1;
	}

	async createStreamItem(
		streamId: string,
		options: NewItemOptions = {}
	): Promise<AuthoredItem | undefined> {
		const def = this.streamsById.get(streamId);
		if (!def || !this.canEdit || !hasCapability(def, 'create')) return undefined;
		const newId = createStableItemId(def.id);
		const res = await this.submitOperation({
			kind: 'item.create',
			item_id: newId,
			base_revision: '',
			silent: options.silent,
			payload: newItemPayload(def, options)
		});
		return res.item;
	}

	async createAndOpenItem(
		streamId: string,
		options: NewItemOptions = {}
	): Promise<AuthoredItem | undefined> {
		const created = await this.createStreamItem(streamId, options);
		if (created) {
			this.openSidebar({ kind: 'item', itemId: created.id, edit: true });
		}
		return created;
	}

	openWiki(options: { path?: string; createNote?: boolean } = {}) {
		this.closeSidebar();
		void this.updatePreferences({ view: 'wiki' });
		this.wikiRequest = { ...options, seq: (this.wikiRequest?.seq ?? 0) + 1 };
	}

	startRecording(mode: RecordingMode = 'video') {
		if (!this.canRecord) return;
		void this.recorder.start(mode);
	}

	private sanitizeWikiFilename(name: string, fallback = 'file'): string {
		const cleaned = (name || '')
			.replace(/\\/g, '/')
			.split('/')
			.at(-1)
			?.replace(/^\.+/, '')
			.replace(/[\x00-\x1f<>:"|?*]/g, '-')
			.trim();
		return cleaned || fallback;
	}

	private async saveRecording(recording: Recording, progress: (fraction: number) => void) {
		if (!this.canRecord) throw new Error('Sign in as the owner to save your recording.');
		const relPath = `${WIKI_INBOX_DIR}/${this.sanitizeWikiFilename(recording.file.name, `${formatWikiTimestamp(recording.startedAt)}.webm`)}`;
		await this.recorder.backupPending();
		const res = await this.api.putWikiFile(
			relPath,
			recording.file,
			recording.file.type || undefined,
			{
				onProgress: (loaded, total) => progress(total ? (loaded / total) * 0.95 : 0.95)
			}
		);
		progress(1);
		this.bumpRecordRefresh();
		this.notify(`Saved ${res.file.path} to Wiki`, 'success');
	}

	/**
	 * Uploads one or more files directly into the Wiki directory
	 * (defaults to `Inbox/` so fast-created notes and media stay organized in one folder).
	 */
	async uploadFilesToWiki(
		files: FileList | File[],
		folder = ''
	): Promise<{ paths: string[]; failures: string[] }> {
		const list = Array.from(files || []);
		if (!this.canUploadMedia) {
			return { paths: [], failures: ['File uploads are unavailable in this session'] };
		}
		const paths: string[] = [];
		const failures: string[] = [];
		const cleanFolder = folder.replace(/^\/+|\/+$/g, '') || WIKI_INBOX_DIR;
		for (const file of list) {
			const safeName = this.sanitizeWikiFilename(file.name, formatWikiTimestamp());
			const relPath = `${cleanFolder}/${safeName}`;
			try {
				const res = await this.api.putWikiFile(relPath, file, file.type || undefined, {
					unique: true
				});
				paths.push(res.file.path);
			} catch (err) {
				failures.push(`${file.name}: ${this.describeError(err)}`);
			}
		}
		if (paths.length > 0) {
			this.bumpRecordRefresh();
			this.notify(
				paths.length === 1 ? `Saved ${paths[0]} to Wiki` : `Saved ${paths.length} files to Wiki`,
				'success'
			);
		}
		if (failures.length > 0) {
			this.notify(
				failures.length === 1 ? failures[0] : `${failures.length} uploads failed`,
				'error'
			);
		}
		return { paths, failures };
	}

	/**
	 * Universal drop/paste ingestion into any Markdown editor:
	 * saves binary files directly into Wiki (`Attachments/...`) and formats clean Markdown snippets.
	 */
	async ingestDropToMarkdown(
		payload: DropPayload,
		options: {
			onProgress?: (progress: DropProgress) => void;
		} = {}
	): Promise<{ markdown: string; uploaded: { path: string; url: string; name: string; mime: string }[]; failures: string[] }> {
		const entries = payload.entries;
		const snippets: string[] = [];
		const uploaded: { path: string; url: string; name: string; mime: string }[] = [];
		const failures: string[] = [];
		const total = entries.length;

		for (let i = 0; i < total; i++) {
			const entry = entries[i];
			const stepBase = i / total;
			const stepSpan = 1 / total;

			try {
				let link: { path: string; url: string; name: string; mime: string } | undefined;
				if (entry.file && entry.text === undefined) {
					if (!this.canUploadMedia) {
						throw new Error('File uploads are unavailable in this session');
					}
					options.onProgress?.({
						current: i + 1,
						total,
						label: `Uploading ${entry.name}…`,
						fraction: stepBase
					});
					const safeName = this.sanitizeWikiFilename(entry.name, formatWikiTimestamp());
					const res = await this.api.putWikiFile(
						`${WIKI_ATTACHMENTS_DIR}/${safeName}`,
						entry.file,
						entry.file.type || entry.mime || undefined,
						{
							unique: true,
							onProgress: (loaded, fileTotal) => {
								const ratio = fileTotal > 0 ? loaded / fileTotal : 1;
								options.onProgress?.({
									current: i + 1,
									total,
									label: `Uploading ${entry.name}…`,
									fraction: stepBase + stepSpan * ratio
								});
							}
						}
					);
					link = {
						path: res.file.path,
						url: this.api.wikiFileUrl(res.file.path),
						name: res.file.name,
						mime: res.file.mime || entry.mime
					};
					uploaded.push(link);
				} else {
					options.onProgress?.({
						current: i + 1,
						total,
						label: `Adding ${entry.name}…`,
						fraction: stepBase + stepSpan * 0.5
					});
				}

				const md = formatEntryAsMarkdown(entry, link);
				if (md) snippets.push(md);
			} catch (err) {
				failures.push(`${entry.name}: ${this.describeError(err)}`);
			}
		}

		if (uploaded.length > 0) {
			this.bumpRecordRefresh();
		}
		if (failures.length > 0) {
			this.notify(
				failures.length === 1 ? failures[0] : `${failures.length} uploads failed`,
				'error'
			);
		}

		return {
			markdown: snippets.join('\n\n'),
			uploaded,
			failures
		};
	}

	async resolveWikiLink(target: string): Promise<void> {
		// Check direct ID match first, then search archive
		try {
			const item = await this.api.getItem(target);
			this.openSidebar({ kind: 'item', itemId: item.id });
			return;
		} catch {
			// not an exact item ID, fall back to search
		}
		try {
			const page = await this.api.search({ q: target, limit: 10 });
			const exact = page.items.find((r) => {
				const title = String(r.payload?.title || '').toLowerCase();
				return title === target.toLowerCase();
			});
			const hit = exact || page.items[0];
			if (hit?.item_id) {
				this.openSidebar({ kind: 'item', itemId: hit.item_id });
				return;
			}
			if (hit) {
				this.openSidebar({ kind: 'record', recordId: hit.id, streamId: hit.stream_id });
				return;
			}
		} catch {
			// fallback to search view
		}
		this.openSidebar({ kind: 'search', q: target });
	}

	notify(message: string, tone: ToastNotice['tone'] = 'neutral') {
		const id = `${Date.now()}-${Math.random().toString(36).slice(2, 6)}`;
		this.toasts = [...this.toasts.slice(-3), { id, message, tone }];
		setTimeout(() => {
			this.toasts = this.toasts.filter((t) => t.id !== id);
		}, 4000);
	}

	dismissToast(id: string) {
		this.toasts = this.toasts.filter((t) => t.id !== id);
	}

	private scheduleUrlSync() {
		if (this.urlSyncTimer) clearTimeout(this.urlSyncTimer);
		this.urlSyncTimer = setTimeout(() => this.syncUrl(false), 300);
	}

	private syncUrl(push: boolean) {
		if (typeof window === 'undefined') return;
		if (this.panelReturn) {
			if (push) this.panelReturn = 'push';
			return;
		}
		const nextSearch = serializeUrlState({
			workspace: this.preferences.view ?? 'main',
			at: this.centerMs,
			zoom: this.zoom,
			sidebar: this.sidebar
		});
		const nextUrl = `${window.location.pathname}${nextSearch}`;
		if (nextUrl === `${window.location.pathname}${window.location.search}`) return;
		if (push) {
			window.history.pushState({ oslSession: this.panelSession, oslDepth: this.panelDepth() + 1 }, '', nextUrl);
		} else {
			window.history.replaceState(window.history.state, '', nextUrl);
		}
	}

	describeError(err: unknown): string {
		if (err instanceof ApiClientError) {
			return err.message || err.code;
		}
		return err instanceof Error ? err.message : 'Unexpected error';
	}

	destroy() {
		this.invalidateTimelineSnapshot();
		this.statusRequest?.abort();
		this.recorder.destroy();
		this.timeTracker.destroy();
		this.startup?.abort();
		this.startup = null;
		this.cancelTimelineLoad();
		if (this.invalidationTimer) clearTimeout(this.invalidationTimer);
		this.invalidationTimer = null;
		this.pendingInvalidation = null;
		this.registryInvalidated = false;
		this.connection.close();
		this.popstateCleanup?.();
		this.themeCleanup?.();
		this.themeCleanup = null;
		if (this.urlSyncTimer) clearTimeout(this.urlSyncTimer);
		for (const t of this.draftSaveTimers.values()) clearTimeout(t);
		this.draftSaveTimers.clear();
	}
}

export const appStore = new AppStore();

export type { AuthoredItem };
