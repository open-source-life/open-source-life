import { afterEach, describe, expect, it, vi } from 'vitest';
import { OslApiClient } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import type { AuthoredItem } from '../api/types';
import { AppStore } from './store.svelte';

describe('draft protection during startup and live updates', () => {
	let store: AppStore;
	afterEach(() => {
		store?.destroy();
		vi.restoreAllMocks();
		vi.useRealTimers();
	});

	async function setup() {
		vi.useFakeTimers();
		const api = new OslApiClient();
		const item: AuthoredItem = {
			id: 'note-1', stream_id: 'notes', revision: 'item-current',
			fields: { title: 'Note' }, body: 'Saved content', definition_version: 1,
			deleted: false, sync_status: 'synced', source_owned: false, protected: false
		};
		vi.spyOn(api, 'getBootstrap').mockResolvedValue({ ...FIXTURE_BOOTSTRAP, event_cursor: '42' });
		vi.spyOn(api, 'getStreams').mockResolvedValue({ registry_version: 'fixture-v1', streams: FIXTURE_STREAMS });
		vi.spyOn(api, 'getDrafts').mockResolvedValue({ items: [{
			id: item.id, item_id: item.id, base_revision: item.revision, revision: 'draft-current',
			fields: item.fields, body: 'Unsaved content', updated_at: '2026-11-24T09:00:00Z'
		}], next_cursor: null });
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

	it('starts the event stream at the bootstrap checkpoint', async () => {
		const { callbacks } = await setup();
		expect(callbacks.cursor).toBe('42');
		expect(store.drafts['note-1'].body).toBe('Unsaved content');
	});

	it('does not mistake replayed events or draft autosaves for external edits', async () => {
		const { emit } = await setup();
		await emit('item.create', 'item-old');
		await emit('item.update', 'item-current');
		await emit('draft.save', 'draft-current');
		await emit('draft.save', 'draft-new');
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

	it('uses the restored draft revision when autosaving and clearing a draft after reload', async () => {
		const { item, apply } = await setup();
		store.setDraft({ ...store.drafts[item.id], body: 'More edits' });
		await vi.advanceTimersByTimeAsync(650);
		expect(apply.mock.calls[0][0]).toMatchObject({ kind: 'draft.save', base_revision: 'draft-current' });
		store.clearDraft(item.id);
		expect(apply.mock.calls[1][0]).toMatchObject({
			kind: 'draft.save', base_revision: apply.mock.calls[0][0].id, payload: { body: '', fields: {} }
		});
	});

	it('clears a restored draft without requiring another edit first', async () => {
		const { item, apply } = await setup();
		store.clearDraft(item.id);
		expect(apply).toHaveBeenCalledWith(expect.objectContaining({ kind: 'draft.save', base_revision: 'draft-current' }));
	});

	it('coalesces slow autosaves and writes the newest edit against the returned revision', async () => {
		const { item, apply } = await setup();
		let finish!: () => void;
		apply.mockImplementationOnce(op => new Promise(resolve => {
			finish = () => resolve({ operation_id: op.id, status: 'accepted', revision: 'saved-1' });
		}));
		for (const body of ['one', 'two', 'three']) {
			store.setDraft({ ...store.drafts[item.id], body });
			await vi.advanceTimersByTimeAsync(650);
		}
		expect(apply).toHaveBeenCalledTimes(1);
		finish();
		await vi.advanceTimersByTimeAsync(0);
		expect(apply).toHaveBeenCalledTimes(2);
		expect(apply.mock.calls[1][0]).toMatchObject({ base_revision: 'saved-1', payload: { body: 'three' } });
	});

	it('clears a new draft even when the first autosave has not returned yet', async () => {
		const { item, apply } = await setup();
		let finish!: () => void;
		apply.mockImplementationOnce(op => new Promise(resolve => {
			finish = () => resolve({ operation_id: op.id, status: 'accepted', revision: 'first' });
		}));
		store.setDraft({ ...store.drafts[item.id], itemId: 'new' });
		await vi.advanceTimersByTimeAsync(650);
		store.clearDraft('new');
		expect(apply).toHaveBeenCalledTimes(1);
		finish();
		await vi.advanceTimersByTimeAsync(0);
		expect(apply).toHaveBeenCalledTimes(2);
		expect(apply.mock.calls[1][0]).toMatchObject({
			item_id: 'new', base_revision: 'first', payload: { body: '', fields: {} }
		});
		expect(store.drafts.new).toBeUndefined();
	});

	it('updates sync status on autosave without loading records or hiding a real edit', async () => {
		const { api, emit } = await setup();
		const read = vi.spyOn(store, 'loadTimelineRange').mockResolvedValue();
		store.preferences = { ...store.preferences, view: 'columns' };
		await emit('draft.save', 'first');
		await emit('preferences.update', 'settings');
		await vi.advanceTimersByTimeAsync(500);
		expect(api.getBootstrap).toHaveBeenCalledTimes(2);
		expect(store.recordRefreshSignal).toBe(0);
		expect(read).not.toHaveBeenCalled();
		await emit('item.update', 'edit');
		await emit('draft.save', 'second');
		await vi.advanceTimersByTimeAsync(500);
		expect(store.refreshSignal).toBe(1);
		expect(read).toHaveBeenCalledTimes(1);
	});
});
