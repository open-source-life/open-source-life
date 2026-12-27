// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { OslApiClient } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_ITEMS, FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import type { WorkspaceView } from '../api/types';
import { AppStore } from './store.svelte';

let store: AppStore | undefined;

afterEach(() => {
	store?.destroy();
	store = undefined;
	vi.restoreAllMocks();
	window.localStorage?.removeItem('osl:view:prefs:v1');
	window.localStorage?.removeItem('osl:visitor:prefs:v1');
	window.history.replaceState(null, '', '/');
});

function mockWorkspaceBootstrap(api: OslApiClient, view: WorkspaceView) {
	vi.spyOn(api, 'getBootstrap').mockResolvedValue({
		...FIXTURE_BOOTSTRAP,
		owner: true,
		preferences: { timeline: { revision: 'workspace-rev', value: { view } } }
	});
	vi.spyOn(api, 'getStreams').mockResolvedValue({
		registry_version: 'fixture-v1',
		streams: FIXTURE_STREAMS
	});
	vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});
}

describe('workspace navigation', () => {
	it('dismisses direct links in place and unwinds only the panels opened in this session', async () => {
		window.history.replaceState({ oslSession: 'other', oslDepth: 7 }, '', '/?workspace=main&view=search');
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, 'main');
		store = new AppStore(api);
		await store.init();
		const go = vi.spyOn(window.history, 'go').mockImplementation(() => {});
		store.closeSidebar();
		expect(go).not.toHaveBeenCalled();
		expect(new URLSearchParams(location.search).has('view')).toBe(false);
		const base = window.history.state;
		store.openSidebar({ kind: 'search' });
		store.openSidebar({ kind: 'collection', streamId: 'notes' });
		store.openSidebar({ kind: 'item', itemId: 'example' });
		await store.updatePreferences({ view: 'timeline' });
		store.closeSidebar();
		expect(go).toHaveBeenCalledWith(-2);
		expect(store.sidebar.kind).toBe('closed');
		window.history.replaceState(base, '', '/?workspace=main');
		window.dispatchEvent(new PopStateEvent('popstate'));
		expect(new URLSearchParams(location.search).get('workspace')).toBe('timeline');
		expect(store.preferences.view).toBe('timeline');
	});

	it('updates the view immediately, preserves the sidebar, and makes jumps select Timeline', async () => {
		store = new AppStore(new OslApiClient());
		expect(store.preferences.view).toBe('main');

		store.openSidebar({ kind: 'search' });
		const updating = store.updatePreferences({ view: 'columns' });
		expect(store.preferences.view).toBe('columns');
		expect(store.sidebar.kind).toBe('search');
		expect(new URLSearchParams(window.location.search).get('workspace')).toBe('columns');
		expect(new URLSearchParams(window.location.search).has('section')).toBe(false);
		await updating;

		await store.updatePreferences({ view: 'main' });
		expect(store.preferences.view).toBe('main');
		expect(new URLSearchParams(window.location.search).get('workspace')).toBe('main');

		await store.updatePreferences({ view: 'columns' });
		store.jumpTo(Date.parse('2026-11-24T09:30:00Z'));
		expect(store.preferences.view).toBe('timeline');
		expect(new URLSearchParams(window.location.search).get('workspace')).toBe('timeline');
		expect(store.sidebar.kind).toBe('search');
	});

	it('keeps zoom and period navigation in Columns', async () => {
		store = new AppStore(new OslApiClient());
		await store.updatePreferences({ view: 'columns' });

		store.zoomBy(1.2);
		expect(store.preferences.view).toBe('columns');
		store.stepPeriod(1);
		expect(store.preferences.view).toBe('columns');
		store.jumpToNow();
		expect(store.preferences.view).toBe('columns');
		expect(new URLSearchParams(window.location.search).get('workspace')).toBe('columns');
	});

	it('keeps the initial URL workspace through hydration and restores popstate views', async () => {
		window.history.replaceState(null, '', '/?workspace=columns&view=item&item=note-1');
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, 'timeline');
		store = new AppStore(api);
		await store.init();
		expect(store.preferences.view).toBe('columns');
		expect(store.sidebar).toMatchObject({ kind: 'item', itemId: 'note-1' });

		window.history.replaceState(null, '', '/?workspace=main');
		window.dispatchEvent(new PopStateEvent('popstate'));
		expect(store.preferences.view).toBe('main');
		expect(store.sidebar.kind).toBe('closed');

		window.history.replaceState(null, '', '/?view=record&record=observation-1&stream=observations');
		window.dispatchEvent(new PopStateEvent('popstate'));
		expect(store.preferences.view).toBe('timeline');
		expect(store.sidebar).toMatchObject({
			kind: 'record',
			recordId: 'observation-1',
			streamId: 'observations'
		});
	});

	it('restores the Columns zoom before fetching on browser back', async () => {
		window.history.replaceState(null, '', '/?workspace=columns&zoom=1');
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, 'columns');
		const read = vi.spyOn(api, 'getTimeline').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getTimelineSlots').mockResolvedValue({ items: [], next_cursor: null });
		store = new AppStore(api);
		await store.init();
		let query: Promise<void> | undefined;
		store.registerTimelineJumpHandler(at => { query = store!.loadTimelineRange(at, at + 86400000); });
		window.history.replaceState(null, '', '/?workspace=columns&at=2026-01-01T00:00:00Z&zoom=0.0006');
		window.dispatchEvent(new PopStateEvent('popstate'));
		await query;
		expect(read.mock.calls[0][0].resolution).toBe('year');
		expect(read).toHaveBeenCalledTimes(1);
		expect(api.getTimelineSlots).not.toHaveBeenCalled();
	});

	it.each(['timeline', 'columns'] as const)('uses a saved %s preference without a URL override', async (view) => {
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, view);
		store = new AppStore(api);
		await store.init();
		expect(store.preferences.view).toBe(view);
	});
});

describe('workspace load ownership', () => {
	it('keeps owner controls hidden after sign-out even if stale requests finish', async () => {
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, 'main');
		const logout = vi.spyOn(api, 'logout').mockResolvedValue();
		store = new AppStore(api);
		store.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
		let lateStatus!: () => void;
		vi.mocked(api.getBootstrap).mockImplementationOnce(() => new Promise(resolve => {
			lateStatus = () => resolve({ ...FIXTURE_BOOTSTRAP, owner: true });
		})).mockRejectedValueOnce(new Error('Offline'));
		const pending = store.refreshBootstrapQuietly();
		await store.signOut();
		expect(logout).toHaveBeenCalledOnce();
		expect(store.canEdit).toBe(false);
		lateStatus();
		await pending;
		expect(store.isOwner).toBe(false);
		expect(store.isPublicVisitor).toBe(true);
		expect(api.connectEvents).not.toHaveBeenCalled();
	});

	it('cancels a superseded startup and does not restore stale preferences or listeners', async () => {
		const api = new OslApiClient();
		mockWorkspaceBootstrap(api, 'main');
		let finish!: (value: typeof FIXTURE_BOOTSTRAP) => void;
		vi.mocked(api.getBootstrap).mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
		store = new AppStore(api);
		const first = store.init();
		const signal = vi.mocked(api.getBootstrap).mock.calls[0][0];
		await store.init();
		expect(signal?.aborted).toBe(true);
		finish({ ...FIXTURE_BOOTSTRAP, preferences: { timeline: { value: { view: 'columns' } } } });
		await first;
		expect(store.preferences.view).toBe('main');
		expect(api.connectEvents).toHaveBeenCalledTimes(1);
	});

	it('offers a retry after a stalled connection without loading panels against an empty registry', async () => {
		vi.useFakeTimers();
		try {
			const api = new OslApiClient();
			mockWorkspaceBootstrap(api, 'timeline');
			vi.mocked(api.getBootstrap).mockImplementationOnce(signal => new Promise((_, reject) => {
				signal?.addEventListener('abort', () => reject(signal.reason));
			}));
			store = new AppStore(api);
			const pending = store.init();
			await vi.advanceTimersByTimeAsync(20_000);
			await pending;
			expect(store.bootstrapError).toContain('too long');
			expect(store.ready).toBe(false);
			await store.init();
			expect(store.bootstrapError).toBeNull();
			expect(store.ready).toBe(true);
			expect(api.connectEvents).toHaveBeenCalledTimes(1);
		} finally {
			vi.useRealTimers();
		}
	});

	it('stops work on the old viewport and skips its jump handler on a workspace switch', async () => {
		const api = new OslApiClient();
		const get = vi.spyOn(api, 'getTimeline').mockImplementation((_, signal) => new Promise((_, reject) => {
			signal?.addEventListener('abort', () => reject(signal.reason));
		}));
		store = new AppStore(api);
		store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
		await store.updatePreferences({ view: 'timeline' });
		const old = store.loadTimelineRange(0, 3600000);
		const jump = vi.fn();
		store.registerTimelineJumpHandler(jump);
		store.jumpTo(5000, 1, 'columns');
		expect(jump).not.toHaveBeenCalled();
		expect(get.mock.calls[0][1]?.aborted).toBe(true);
		await old;
		expect(store.timelineLoading).toBe(false);
		expect(store.timelineError).toBeNull();
	});

	it('reloads newly revealed sources immediately, including when reverting', async () => {
		store = new AppStore(new OslApiClient());
		store.streams = FIXTURE_STREAMS;
		await store.updatePreferences({ view: 'columns' });
		store.savedPreferences = { ...store.preferences };
		const load = vi.spyOn(store, 'loadTimelineRange').mockResolvedValue();
		await store.updatePreferences({ hiddenColumns: ['notes'] });
		expect(load).not.toHaveBeenCalled();
		await store.updatePreferences({ hiddenColumns: [] });
		expect(load).toHaveBeenCalledTimes(1);
		await store.updatePreferences({ hiddenColumns: ['notes'] });
		await store.revertViewToSaved();
		expect(load).toHaveBeenCalledTimes(2);
	});

	it('coalesces background changes and skips authored panels for archive-only changes', async () => {
		vi.useFakeTimers();
		try {
			const api = new OslApiClient();
			mockWorkspaceBootstrap(api, 'main');
			store = new AppStore(api);
			await store.init();
			const { onInvalidate } = vi.mocked(api.connectEvents).mock.calls[0][0];
			const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
			onInvalidate({ kind: 'source.changed' }, '1');
			onInvalidate({ kind: 'source.changed' }, '2');
			await vi.advanceTimersByTimeAsync(1000);
			expect(api.getBootstrap).toHaveBeenCalledTimes(1);
			hidden.mockReturnValue(false);
			document.dispatchEvent(new Event('visibilitychange'));
			await vi.advanceTimersByTimeAsync(500);
			expect(api.getBootstrap).toHaveBeenCalledTimes(2);
			expect(store.recordRefreshSignal).toBe(1);
			expect(store.refreshSignal).toBe(0);
			onInvalidate({ kind: 'item.update' }, '3');
			onInvalidate({ kind: 'source.changed' }, '4');
			await vi.advanceTimersByTimeAsync(500);
			expect(store.recordRefreshSignal).toBe(2);
			expect(store.refreshSignal).toBe(1);
		} finally {
			vi.useRealTimers();
		}
	});

	it('lets slow sync status finish and coalesces later events into one follow-up', async () => {
		vi.useFakeTimers();
		try {
			const api = new OslApiClient();
			mockWorkspaceBootstrap(api, 'main');
			store = new AppStore(api);
			await store.init();
			const { onInvalidate } = vi.mocked(api.connectEvents).mock.calls[0][0];
			let finish!: () => void;
			vi.mocked(api.getBootstrap).mockImplementationOnce(() => new Promise(resolve => {
				finish = () => resolve({ ...FIXTURE_BOOTSTRAP, owner: true });
			}));
			for (const event of ['1', '2', '3']) {
				onInvalidate({ kind: 'source.changed' }, event);
				await vi.advanceTimersByTimeAsync(500);
			}
			expect(api.getBootstrap).toHaveBeenCalledTimes(2);
			expect(vi.mocked(api.getBootstrap).mock.calls[1][0]?.aborted).toBe(false);
			finish();
			await vi.advanceTimersByTimeAsync(1500);
			expect(api.getBootstrap).toHaveBeenCalledTimes(3);
			expect(store.recordRefreshSignal).toBe(3);
		} finally {
			vi.useRealTimers();
		}
	});

	it('clears all cached data, timers, drafts, and journal state on vault switch and reconnects SSE with the new cursor', async () => {
		const api = new OslApiClient();
		const oldBoot = {
			...FIXTURE_BOOTSTRAP,
			owner: true,
			device_id: 'dev-vault-1',
			event_cursor: '500',
			sync: { ...FIXTURE_BOOTSTRAP.sync, node_id: 'node-vault-1', op_count: 500 }
		};
		const newBoot = {
			...FIXTURE_BOOTSTRAP,
			owner: true,
			device_id: 'dev-vault-2',
			event_cursor: '1',
			sync: { ...FIXTURE_BOOTSTRAP.sync, node_id: 'node-vault-2', op_count: 1 }
		};
		const getBootstrap = vi.spyOn(api, 'getBootstrap').mockResolvedValueOnce(oldBoot).mockResolvedValueOnce(newBoot);
		vi.spyOn(api, 'getStreams').mockResolvedValue({ registry_version: 'v1', streams: FIXTURE_STREAMS });
		const getTimeline = vi.spyOn(api, 'getTimeline').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getDrafts').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getPreferences').mockResolvedValue({});
		const sseDisconnect = vi.fn();
		const connectEvents = vi.spyOn(api, 'connectEvents').mockReturnValue(sseDisconnect);

		store = new AppStore(api);
		await store.init();
		await store.updatePreferences({ view: 'timeline' });
		store.records = [{
			...FIXTURE_RECORDS[0],
			id: 'hyp-old',
			item_id: 'hyp-old',
			stream_id: 'hypotheses',
			origin: 'authored',
			event_time: new Date(store.centerMs).toISOString(),
			end_time: null,
			payload: { title: 'Deferred Optimization', status: 'Testing' },
			media: [],
			deleted: false
		}];
		store.drafts = {
			'hyp-old': { itemId: 'hyp-old', streamId: 'hypotheses', baseRevision: 'rev-1', fields: {}, body: 'draft', dirty: true }
		};
		store.timeTracker.entries = [{
			id: 'te-1',
			revision: 'r1',
			description: 'Old timer',
			project: 'Old project',
			projectColor: '#22c55e',
			startISO: new Date().toISOString(),
			startMs: Date.now() - 60_000,
			endISO: null,
			endMs: null,
			body: '',
			item: FIXTURE_ITEMS[0]
		}];
		store.openSidebar({ kind: 'item', itemId: 'hyp-old' });

		const resetSpy = vi.fn();
		store.onWorkspaceReset(resetSpy);
		const epochBefore = store.vaultEpoch;

		await store.reloadWorkspace();

		expect(sseDisconnect).toHaveBeenCalled();
		expect(resetSpy).toHaveBeenCalledOnce();
		expect(store.vaultEpoch).toBe(epochBefore + 1);
		expect(store.records).toEqual([]);
		expect(store.overview).toEqual([]);
		expect(store.drafts).toEqual({});
		expect(store.timeTracker.entries).toEqual([]);
		expect(store.sidebar.kind).toBe('closed');
		expect(getBootstrap).toHaveBeenCalledTimes(2);
		expect(connectEvents).toHaveBeenLastCalledWith(expect.objectContaining({ cursor: '1' }));
		expect(getTimeline).toHaveBeenCalled();
	});

	it('automatically reloads workspace when another tab switches vaults and node_id changes', async () => {
		const api = new OslApiClient();
		vi.spyOn(api, 'getBootstrap')
			.mockResolvedValueOnce({
				...FIXTURE_BOOTSTRAP,
				owner: true,
				device_id: 'dev-a',
				event_cursor: '50',
				sync: { ...FIXTURE_BOOTSTRAP.sync, node_id: 'node-a' }
			})
			.mockResolvedValue({
				...FIXTURE_BOOTSTRAP,
				owner: true,
				device_id: 'dev-b',
				event_cursor: '1',
				sync: { ...FIXTURE_BOOTSTRAP.sync, node_id: 'node-b' }
			});
		vi.spyOn(api, 'getStreams').mockResolvedValue({ registry_version: 'v1', streams: FIXTURE_STREAMS });
		vi.spyOn(api, 'getDrafts').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'getPreferences').mockResolvedValue({});
		vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});

		store = new AppStore(api);
		await store.init();
		const reload = vi.spyOn(store, 'reloadWorkspace').mockResolvedValue();
		await store.refreshBootstrapQuietly();
		expect(reload).toHaveBeenCalledOnce();
	});
});
