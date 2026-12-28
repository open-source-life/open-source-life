import { appStore } from '../state/store.svelte';
import {
	isWeekId,
	hydrateJournal,
	type JournalView,
	suggestNextWeekId,
	type JournalData,
	type ParsedJournal,
	type WeekInput,
	type WeekRecordsFile
} from './model';

export interface NewWeekDraftRequest {
	weekId: string;
	template?: Partial<WeekInput>;
	returnWeekId: string | null;
	seq: number;
}

export function parseWeekPath(pathname: string): string | null {
	const match = /^\/(\d{4}-w(?:0[1-9]|[1-4]\d|5[0-3]))\/?$/.exec(pathname);
	if (!match) return null;
	return isWeekId(match[1]) ? match[1] : null;
}

class JournalStore {
	raw = $state.raw<JournalData | null>(null);
	parsed = $state.raw<ParsedJournal | null>(null);
	recordsByWeek = $state<Record<string, WeekRecordsFile | null>>({});
	activeWeekId = $state<string | null>(null);
	draftRequest = $state<NewWeekDraftRequest | null>(null);
	loading = $state(false);
	error = $state<string | null>(null);
	live = $derived(Boolean(this.parsed?.live));
	private abortCtrl: AbortController | null = null;
	private inFlight: Promise<ParsedJournal | null> | null = null;
	private recordAborts = new Map<string, AbortController>();
	private draftSeq = 0;

	constructor() {
		appStore.onWorkspaceReset(() => this.reset());
	}

	reset() {
		this.abortCtrl?.abort();
		this.abortCtrl = null;
		this.inFlight = null;
		for (const ctrl of this.recordAborts.values()) ctrl.abort();
		this.recordAborts.clear();
		this.raw = null;
		this.parsed = null;
		this.recordsByWeek = {};
		this.draftRequest = null;
		this.loading = false;
		this.error = null;
		if (this.activeWeekId !== null) {
			this.activeWeekId = null;
			if (typeof window !== 'undefined' && parseWeekPath(window.location.pathname)) {
				const nextUrl = '/' + window.location.search;
				if (window.location.pathname + window.location.search !== nextUrl) {
					window.history.replaceState(window.history.state, '', nextUrl);
				}
			}
		}
	}

	syncPathFromLocation() {
		if (typeof window === 'undefined') return;
		const parsed = parseWeekPath(window.location.pathname);
		this.activeWeekId = parsed;
		this.draftRequest = null;
		if (parsed) {
			appStore.selectedWeekId = parsed;
		}
	}

	syncSelectedWeek(id: string) {
		if (!isWeekId(id)) return;
		this.draftRequest = null;
		this.activeWeekId = id;
		if (typeof window === 'undefined') return;
		if ((appStore.preferences.view ?? 'main') === 'main') {
			const search = new URLSearchParams(window.location.search);
			const qs = search.toString();
			const nextUrl = `/${id}/` + (qs ? `?${qs}` : '');
			if (window.location.pathname + window.location.search !== nextUrl) {
				window.history.pushState(window.history.state, '', nextUrl);
			}
			const scroller =
				document.querySelector<HTMLElement>('.public-scroll') ??
				document.querySelector<HTMLElement>('.research-panel');
			scroller?.scrollTo({ top: 0 });
		}
	}

	startNewWeek(weekId?: string, template?: Partial<WeekInput>) {
		const data = this.parsed?.data ?? this.raw;
		const suggested =
			weekId && isWeekId(weekId)
				? weekId
				: suggestNextWeekId(data?.weeks ?? {}, data?.timeZone ?? 'UTC');
		this.draftRequest = {
			weekId: suggested,
			template,
			returnWeekId: this.activeWeekId,
			seq: ++this.draftSeq
		};
		if (typeof window !== 'undefined') {
			if (appStore.preferences.view !== 'main') {
				void appStore.updatePreferences({ view: 'main' });
			}
			const panel = document.querySelector<HTMLElement>('.research-panel');
			panel?.scrollTo({ top: 0 });
		}
	}

	cancelNewWeek() {
		const returnTo = this.draftRequest?.returnWeekId ?? null;
		this.draftRequest = null;
		if (returnTo !== this.activeWeekId) {
			this.navigateToWeek(returnTo);
		}
	}

	navigateToWeek(id: string | null) {
		this.draftRequest = null;
		this.activeWeekId = id;
		if (id && isWeekId(id) && appStore.selectedWeekId !== id) {
			appStore.selectWeek(id);
		}
		if (typeof window === 'undefined') return;
		const targetPath = id ? `/${id}/` : '/';
		let nextUrl = targetPath;
		if (appStore.isOwner) {
			const search = new URLSearchParams(window.location.search);
			// Returning to Main workspace when navigating between journal pages.
			if (appStore.preferences.view !== 'main') {
				void appStore.updatePreferences({ view: 'main' });
			}
			if (search.get('workspace') && search.get('workspace') !== 'main') {
				search.set('workspace', 'main');
			}
			const qs = search.toString();
			nextUrl = targetPath + (qs ? `?${qs}` : '');
		}
		if (window.location.pathname + window.location.search !== nextUrl) {
			window.history.pushState(window.history.state, '', nextUrl);
		}
		const scroller =
			document.querySelector<HTMLElement>('.public-scroll') ??
			document.querySelector<HTMLElement>('.research-panel');
		scroller?.scrollTo({ top: 0 });
	}

	async load(force = false, options: { silent?: boolean } = {}): Promise<ParsedJournal | null> {
		const silent = Boolean(options.silent);
		if (!force && this.parsed && !this.error) return this.parsed;
		if ((!force || silent) && this.inFlight) return this.inFlight;
		if (!silent) {
			this.abortCtrl?.abort();
		}
		const ctrl = new AbortController();
		this.abortCtrl = ctrl;
		if (!silent || !this.parsed) {
			this.loading = true;
			this.error = null;
		}
		const request = (async () => {
			try {
				const res = await fetch('/api/v1/journal/view', { cache: 'no-store', signal: ctrl.signal });
				if (!res.ok) throw new Error(`Unable to load journal data (${res.status})`);
				const view = (await res.json()) as JournalView;
				if (ctrl.signal.aborted) return null;
				const parsed = hydrateJournal(view);
				this.raw = view.data;
				this.parsed = parsed;
				this.error = null;
				if (force && this.activeWeekId) {
					const activeWeek = parsed.weeks.find((w) => w.id === this.activeWeekId);
					if (activeWeek) {
						void this.loadRecords(activeWeek.id, activeWeek.observations, true);
					}
				}
				return parsed;
			} catch (err) {
				if (ctrl.signal.aborted) return null;
				if (!silent || !this.parsed) {
					this.error = err instanceof Error ? err.message : 'Unable to load journal data';
				}
				return null;
			} finally {
				if (this.abortCtrl === ctrl) {
					this.loading = false;
					this.inFlight = null;
				}
			}
		})();
		this.inFlight = request;
		return request;
	}

	async loadRecords(weekId: string, observationsPath?: string, force = false): Promise<WeekRecordsFile | null> {
		if (!observationsPath) {
			if (this.recordsByWeek[weekId] !== null) {
				this.recordsByWeek = { ...this.recordsByWeek, [weekId]: null };
			}
			return null;
		}
		if (!force && weekId in this.recordsByWeek) {
			return this.recordsByWeek[weekId];
		}
		this.recordAborts.get(weekId)?.abort();
		const ctrl = new AbortController();
		this.recordAborts.set(weekId, ctrl);
		try {
			const url = observationsPath.startsWith('/') ? observationsPath : `/${observationsPath}`;
			const res = await fetch(url, { cache: 'no-store', signal: ctrl.signal });
			if (res.status === 404) {
				if (!ctrl.signal.aborted) this.recordsByWeek = { ...this.recordsByWeek, [weekId]: null };
				return null;
			}
			if (!res.ok) throw new Error(`Unable to load records (${res.status})`);
			const file = (await res.json()) as WeekRecordsFile;
			if (ctrl.signal.aborted) return null;
			this.recordsByWeek = { ...this.recordsByWeek, [weekId]: file };
			return file;
		} catch {
			if (ctrl.signal.aborted) return null;
			return this.recordsByWeek[weekId] ?? null;
		}
	}
}

export const journalStore = new JournalStore();
