// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { OslApiClient } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import type { AuthoredItem } from '../api/types';
import { AppStore } from './store.svelte';

describe('draft protection during startup and live updates', () => {
	let store: AppStore;
	afterEach(() => {
		store?.destroy();
		localStorage.clear();
		vi.restoreAllMocks();
		vi.useRealTimers();
	});

	async function setup() {
		vi.useFakeTimers();
		localStorage.clear();
		const api = new OslApiClient();
		const item: AuthoredItem = {
			id: 'note-1', stream_id: 'notes', revision: 'item-current',
			fields: { title: 'Note' }, body: 'Saved content', definition_version: 1,
			deleted: false, sync_status: 'synced', source_owned: false, protected: false
		};
		localStorage.setItem('osl.drafts.v1', JSON.stringify({
			[item.id]: {
				itemId: item.id,
				streamId: item.stream_id,
				baseRevision: item.revision,
				fields: item.fields,
				body: 'Unsaved content',
				dirty: true
			}
		}));
		vi.spyOn(api, 'getBootstrap').mockResolvedValue({ ...FIXTURE_BOOTSTRAP, event_cursor: '42' });
		vi.spyOn(api, 'getStreams').mockResolvedValue({ registry_version: 'fixture-v1', streams: FIXTURE_STREAMS });
		const getItem = vi.spyOn(api, 'getItem').mockResolvedValue(item);
		const connect = vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});
		const apply = vi.spyOn(api, 'applyOperation').mockImplementation(async (op) => ({
			operation_id: op.id, status: 'saved-locally', revision: op.id
		}));
		store = new AppStore(api);
		await store.init();
		const callbacks = connect.mock.calls[0][0];
		const emit = async (kind: string, revision: string) => {
			callbacks.onInvalidate({ item_id: item.id, kind, revision }, '43');
			await Promise.resolve();
		};
		return { api, item, callbacks, getItem, apply, emit };
	}

	it('starts the event stream at the bootstrap checkpoint and restores local drafts', async () => {
		const { callbacks } = await setup();
		expect(callbacks.cursor).toBe('42');
		expect(store.drafts['note-1'].body).toBe('Unsaved content');
	});

	it('does not mistake replayed events or preference updates for external edits', async () => {
		const { emit } = await setup();
		await emit('item.create', 'item-old');
		await emit('item.update', 'item-current');
		await emit('preferences.update', 'prefs-new');
		expect(store.toasts).toHaveLength(0);
		expect(store.drafts['note-1'].body).toBe('Unsaved content');
	});

	it('warns once for a verified external item revision without replacing the draft', async () => {
		const { item, getItem, emit } = await setup();
		getItem.mockResolvedValue({ ...item, revision: 'remote-edit', body: 'Remote content' });
		await emit('item.update', 'remote-edit');
		await emit('item.update', 'remote-edit');
		expect(store.toasts).toHaveLength(1);
		expect(store.toasts[0].tone).toBe('warning');
		expect(store.drafts[item.id]).toMatchObject({ body: 'Unsaved content', baseRevision: item.revision, dirty: true });
	});

	it('does not warn after the draft is cleared during the revision check', async () => {
		const { item, getItem, callbacks } = await setup();
		let resolve!: (value: AuthoredItem) => void;
		getItem.mockReturnValue(new Promise((done) => { resolve = done; }));
		callbacks.onInvalidate({ item_id: item.id, kind: 'item.update', revision: 'remote-edit' }, '43');
		store.clearDraft(item.id);
		resolve({ ...item, revision: 'remote-edit' });
		await Promise.resolve();
		expect(store.toasts).toHaveLength(0);
	});

	it('does not call a save from this session an external edit while its response is pending', async () => {
		const { item, apply, getItem, emit } = await setup();
		let resolve!: (value: Awaited<ReturnType<OslApiClient['applyOperation']>>) => void;
		apply.mockReturnValue(new Promise((done) => { resolve = done; }));
		getItem.mockResolvedValue({ ...item, revision: 'own-edit' });
		const saving = store.submitOperation({
			id: 'own-edit', kind: 'item.update', item_id: item.id, base_revision: item.revision,
			payload: { body: 'Unsaved content' }, silent: true
		});
		await emit('item.update', 'own-edit');
		resolve({ operation_id: 'own-edit', status: 'saved-locally', revision: 'own-edit' });
		await saving;
		expect(store.toasts).toHaveLength(0);
	});

	it('persists and clears drafts in localStorage without hitting the backend', async () => {
		const { item, apply } = await setup();
		store.setDraft({ ...store.drafts[item.id], body: 'More edits' });
		expect(JSON.parse(localStorage.getItem('osl.drafts.v1') || '{}')[item.id].body).toBe('More edits');
		expect(apply).not.toHaveBeenCalled();

		store.clearDraft(item.id);
		expect(store.drafts[item.id]).toBeUndefined();
		expect(localStorage.getItem('osl.drafts.v1')).toBeNull();
		expect(apply).not.toHaveBeenCalled();
	});

	it('updates sync status on preference events without loading records or hiding a real edit', async () => {
		const { api, emit } = await setup();
		const read = vi.spyOn(store, 'loadTimelineRange').mockResolvedValue();
		store.preferences = { ...store.preferences, view: 'columns' };
		await emit('preferences.update', 'settings');
		await vi.advanceTimersByTimeAsync(500);
		expect(api.getBootstrap).toHaveBeenCalledTimes(2);
		expect(store.recordRefreshSignal).toBe(0);
		expect(read).not.toHaveBeenCalled();
		await emit('item.update', 'edit');
		await vi.advanceTimersByTimeAsync(500);
		expect(store.refreshSignal).toBe(1);
		expect(read).toHaveBeenCalledTimes(1);
	});
});
