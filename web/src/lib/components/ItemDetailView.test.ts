// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { fromStore, writable } from 'svelte/store';
import { FIXTURE_BOOTSTRAP, FIXTURE_HISTORY, FIXTURE_ITEMS, FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import type { AuthoredItem, EventPage, RecordPage, StreamDefinition, TimelineRecord } from '../api/types';
import { appStore } from '../state/store.svelte';
import ItemDetailView from './ItemDetailView.svelte';
import Sidebar from './Sidebar.svelte';

let component: ReturnType<typeof mount> | undefined;

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

function setFixtureStreams() {
	appStore.streams = FIXTURE_STREAMS;
}

function deferred<T>() {
	let resolve!: (value: T) => void;
	let reject!: (reason: Error) => void;
	const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej; });
	return { promise, resolve, reject };
}

describe('ItemDetailView background refresh', () => {
	it('retries the same item after an initial request fails', async () => {
		setFixtureStreams();
		const note = FIXTURE_ITEMS[0];
		const read = vi.spyOn(appStore.api, 'getItem').mockRejectedValueOnce(new Error('Offline')).mockResolvedValue(note);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		component = mount(ItemDetailView, { target: document.body, props: { mode: 'item', id: note.id } });
		await vi.waitFor(() => expect(document.querySelector('[role="alert"]')?.textContent).toContain('Offline'));
		document.querySelector<HTMLButtonElement>('[role="alert"] button')!.click();
		await vi.waitFor(() => expect(document.querySelector('.dv-title-row h2')).toBeTruthy());
		expect(read.mock.calls.map(([id]) => id)).toEqual([note.id, note.id]);
		expect(document.querySelector('[role="alert"]')).toBeNull();
	});

	it.each(['item', 'record'] as const)('keeps %s content and expanded sections mounted during a delayed refresh', async (mode) => {
		setFixtureStreams();
		const body = Array.from({ length: 60 }, (_, i) => `Paragraph ${i}: activity details.`).join('\n\n');
		const note = { ...FIXTURE_ITEMS[0], body };
		const record = { ...FIXTURE_RECORDS[0], payload: { title: 'Activity', body } };
		const itemRefresh = deferred<AuthoredItem>();
		const recordRefresh = deferred<TimelineRecord>();
		const getItem = vi.spyOn(appStore.api, 'getItem').mockResolvedValueOnce(note).mockReturnValue(itemRefresh.promise);
		const getRecord = vi.spyOn(appStore.api, 'getRecord').mockResolvedValueOnce(record).mockReturnValue(recordRefresh.promise);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });
		component = mount(ItemDetailView, { target: document.body, props: { mode, id: mode === 'item' ? note.id : record.id } });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.osl-markdown')).toBeTruthy());
		const markdown = document.querySelector('.osl-markdown');
		const info = Array.from(document.querySelectorAll('details')).find((el) => el.querySelector('summary')?.textContent?.includes('Info'))!;
		info.open = true;
		info.dispatchEvent(new Event('toggle'));
		flushSync();

		appStore.refreshSignal += 1;
		flushSync();
		expect(mode === 'item' ? getItem : getRecord).toHaveBeenCalledTimes(2);
		// A loading placeholder would collapse the scroll container in a real browser.
		expect(document.querySelector('.osl-markdown')).toBe(markdown);
		expect(info.isConnected).toBe(true);
		expect(info.open).toBe(true);
		expect(document.querySelector('.empty')).toBeNull();

		itemRefresh.resolve({ ...note, body: `${body}\n\nRefreshed content.` });
		recordRefresh.resolve({ ...record, payload: { ...record.payload, body: `${body}\n\nRefreshed content.` } });
		await vi.waitFor(() => expect(markdown?.textContent).toContain('Refreshed content.'));
		expect(document.querySelector('.osl-markdown')).toBe(markdown);
		expect(info.isConnected).toBe(true);
		expect(info.open).toBe(true);
		expect(mode === 'item' ? getItem : getRecord).toHaveBeenCalledTimes(2);
	});

	it('keeps readable content after a failed refresh and retries without remounting', async () => {
		setFixtureStreams();
		const note = { ...FIXTURE_ITEMS[0], body: 'Keep reading this note.' };
		const refresh = deferred<AuthoredItem>();
		const getItem = vi.spyOn(appStore.api, 'getItem').mockResolvedValueOnce(note).mockReturnValueOnce(refresh.promise).mockResolvedValue(note);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		component = mount(ItemDetailView, { target: document.body, props: { mode: 'item', id: note.id } });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.osl-markdown')).toBeTruthy());
		const markdown = document.querySelector('.osl-markdown');
		appStore.refreshSignal += 1;
		flushSync();
		refresh.reject(new Error('Connection interrupted'));
		await vi.waitFor(() => expect(document.querySelector('.notice-error')?.textContent).toContain('Connection interrupted'));
		expect(document.querySelector('.osl-markdown')).toBe(markdown);
		appStore.refreshSignal += 1;
		flushSync();
		await vi.waitFor(() => expect(getItem).toHaveBeenCalledTimes(3));
		expect(document.querySelector('.notice-error')).toBeNull();
		expect(document.querySelector('.osl-markdown')).toBe(markdown);
	});

	it.each(['item', 'revision'] as const)('clears old content on %s navigation and ignores an aborted refresh response', async (target) => {
		setFixtureStreams();
		const note = { ...FIXTURE_ITEMS[0], body: 'First note.' };
		const refresh = deferred<AuthoredItem>();
		const next = deferred<AuthoredItem>();
		const selected = fromStore(writable({ id: note.id, revision: undefined as string | undefined }));
		const getItem = vi.spyOn(appStore.api, 'getItem').mockResolvedValueOnce(note).mockReturnValueOnce(refresh.promise).mockReturnValueOnce(next.promise);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'item', get id() { return selected.current.id; }, get revision() { return selected.current.revision; } }
		});
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.osl-markdown')?.textContent).toContain('First note.'));
		appStore.refreshSignal += 1;
		flushSync();
		selected.current = target === 'item' ? { id: 'next-note', revision: undefined } : { id: note.id, revision: 'older-revision' };
		flushSync();
		expect(getItem.mock.calls[1][2]?.aborted).toBe(true);
		expect(document.querySelector('.osl-markdown')).toBeNull();
		expect(document.querySelector('.detail-loading .sk-detail')).toBeTruthy();
		expect(document.querySelector('.detail-loading')?.textContent?.trim()).toBe('');
		refresh.resolve({ ...note, body: 'Stale response.' });
		next.resolve({ ...note, id: selected.current.id, revision: selected.current.revision ?? note.revision, body: 'Second note.' });
		await vi.waitFor(() => expect(document.querySelector('.osl-markdown')?.textContent).toContain('Second note.'));
		expect(document.body.textContent).not.toContain('Stale response.');
		expect(getItem).toHaveBeenCalledTimes(3);
	});

	it('keeps the current renderer until the refreshed definition is available', async () => {
		setFixtureStreams();
		const def = { ...FIXTURE_STREAMS.find((s) => s.id === 'observations')!, revision: 'def-1' };
		const record = { ...FIXTURE_RECORDS[0], definition_revision: def.revision };
		const nextDefinition = deferred<StreamDefinition>();
		const resolveDefinition = vi.spyOn(appStore, 'resolveStreamDefinition').mockResolvedValueOnce(def).mockReturnValueOnce(nextDefinition.promise);
		vi.spyOn(appStore.api, 'getRecord').mockResolvedValueOnce(record).mockResolvedValue({ ...record, definition_revision: 'def-2', payload: { ...record.payload, value: 70 } });
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });
		component = mount(ItemDetailView, { target: document.body, props: { mode: 'record', id: record.id } });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.metric-value')?.textContent).toBe('64.5'));
		const hero = document.querySelector('.metric-hero');
		appStore.refreshSignal += 1;
		flushSync();
		await vi.waitFor(() => expect(resolveDefinition).toHaveBeenCalledTimes(2));
		expect(document.querySelector('.metric-hero')).toBe(hero);
		expect(document.querySelector('.metric-value')?.textContent).toBe('64.5');
		expect(document.querySelector('.def-loading')).toBeNull();
		nextDefinition.resolve({ ...def, revision: 'def-2' });
		await vi.waitFor(() => expect(document.querySelector('.metric-value')?.textContent).toBe('70'));
		expect(document.querySelector('.metric-hero')).toBe(hero);
	});

	it.each(['item', 'record'] as const)('retains all loaded %s history pages while refreshing', async (mode) => {
		setFixtureStreams();
		const note = FIXTURE_ITEMS[0];
		const record = FIXTURE_RECORDS[0];
		const events = Array.from({ length: 3 }, (_, i) => ({ ...FIXTURE_HISTORY[0], id: `event-${i}`, revision: `revision-${i}` }));
		const records = events.map((e) => ({ ...record, revision: e.revision }));
		const eventTail = deferred<EventPage>();
		const recordTail = deferred<RecordPage>();
		vi.spyOn(appStore.api, 'getItem').mockResolvedValue(note);
		vi.spyOn(appStore.api, 'getRecord').mockResolvedValue(record);
		const getItemHistory = vi.spyOn(appStore.api, 'getItemHistory')
			.mockResolvedValueOnce({ items: events.slice(0, 1), next_cursor: 'page-2' })
			.mockResolvedValueOnce({ items: events.slice(1, 2), next_cursor: 'page-3' })
			.mockResolvedValueOnce({ items: events.slice(0, 1), next_cursor: 'refreshed-page-2' })
			.mockReturnValueOnce(eventTail.promise)
			.mockResolvedValueOnce({ items: events.slice(2), next_cursor: null });
		const getRecordHistory = vi.spyOn(appStore.api, 'getRecordHistory')
			.mockResolvedValueOnce({ items: records.slice(0, 1), next_cursor: 'page-2' })
			.mockResolvedValueOnce({ items: records.slice(1, 2), next_cursor: 'page-3' })
			.mockResolvedValueOnce({ items: records.slice(0, 1), next_cursor: 'refreshed-page-2' })
			.mockReturnValueOnce(recordTail.promise)
			.mockResolvedValueOnce({ items: records.slice(2), next_cursor: null });
		component = mount(ItemDetailView, { target: document.body, props: { mode, id: mode === 'item' ? note.id : record.id } });
		flushSync();
		await vi.waitFor(() => expect(document.querySelectorAll('.hist-row')).toHaveLength(1));
		const historyDetails = Array.from(document.querySelectorAll('details')).find((el) =>
			el.querySelector('summary')?.textContent?.includes('History')
		)!;
		historyDetails.open = true;
		historyDetails.dispatchEvent(new Event('toggle'));
		flushSync();
		const loadMore = () => Array.from(document.querySelectorAll('button')).find((el) => el.textContent?.trim() === 'Load more')!;
		loadMore().click();
		await vi.waitFor(() => expect(document.querySelectorAll('.hist-row')).toHaveLength(2));
		const tailRow = document.querySelectorAll('.hist-row')[1];
		appStore.refreshSignal += 1;
		flushSync();
		await vi.waitFor(() => expect(mode === 'item' ? getItemHistory : getRecordHistory).toHaveBeenCalledTimes(4));
		expect(document.querySelectorAll('.hist-row')).toHaveLength(2);
		expect(tailRow.isConnected).toBe(true);
		eventTail.resolve({ items: events.slice(1, 2), next_cursor: 'refreshed-page-3' });
		recordTail.resolve({ items: records.slice(1, 2), next_cursor: 'refreshed-page-3' });
		await new Promise((resolve) => setTimeout(resolve, 0));
		flushSync();
		expect(tailRow.isConnected).toBe(true);
		loadMore().click();
		await vi.waitFor(() => expect(document.querySelectorAll('.hist-row')).toHaveLength(3));
		expect((mode === 'item' ? getItemHistory : getRecordHistory).mock.calls[4][1]).toBe('refreshed-page-3');
	});
});

describe('Item and editor actions', () => {
	afterEach(() => {
		appStore.ready = false;
		appStore.bootstrap = null;
		appStore.sidebarStack = [];
		appStore.drafts = {};
	});

	it('shares the panel header, keeps the draft on cancel, and drops edit actions on history navigation', async () => {
		setFixtureStreams();
		const [note, hyp] = FIXTURE_ITEMS;
		appStore.ready = true;
		appStore.bootstrap = FIXTURE_BOOTSTRAP;
		appStore.sidebarStack = [{ kind: 'collection', streamId: note.stream_id }, { kind: 'item', itemId: note.id }];
		vi.spyOn(appStore.api, 'getItem').mockImplementation(async id => id === hyp.id ? hyp : note);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(appStore, 'setDraft').mockImplementation(draft => { appStore.drafts[draft.itemId] = draft; });

		component = mount(Sidebar, { target: document.body });
		const edit = () => document.querySelector<HTMLButtonElement>('.sb-header [aria-label="Edit"]');
		await vi.waitFor(() => expect(edit()).toBeTruthy(), { timeout: 4000 });
		const panel = document.querySelector<HTMLElement>('.sb-body')!;
		panel.scrollTop = 500;
		edit()!.click();
		flushSync();
		expect(panel.scrollTop).toBe(0);
		const header = document.querySelector('.sb-header')!;
		expect(header.querySelector('[aria-label="Back"]')).toBeTruthy();
		expect(header.querySelector('[aria-label="Close sidebar"]')).toBeTruthy();
		expect(header.querySelector('.ed-bar')).toBeTruthy();
		expect(document.querySelector('.editor-view .ed-bar')).toBeNull();
		expect(document.querySelector('.editor-view input[type="file"]')).toBeTruthy();
		const title = document.querySelector<HTMLInputElement>('.ed-title')!;
		panel.scrollTop = 160;
		title.value = 'Draft title';
		title.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(panel.scrollTop).toBe(160);
		expect(header.querySelector('[role="status"]')?.textContent).toBe('Unsaved');
		header.querySelector<HTMLButtonElement>('.ed-actions button')!.click();
		flushSync();
		const exitDialog = document.querySelector<HTMLDialogElement>('dialog.confirm-sheet')!;
		expect(exitDialog.hasAttribute('open')).toBe(true);
		const confirmExitBtn = Array.from(exitDialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Exit without saving'
		)!;
		confirmExitBtn.click();
		flushSync();
		expect(appStore.drafts[note.id].fields.title).toBe('Draft title');
		edit()!.click();
		flushSync();
		expect(document.querySelector<HTMLInputElement>('.ed-title')?.value).toBe('Draft title');
		appStore.sidebarStack = [{ kind: 'item', itemId: hyp.id, revision: 'previous' }];
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.hb-text')?.textContent).toContain('Older version'));
		expect(header.querySelector('.ed-bar')).toBeNull();
		expect(edit()).toBeNull();
		expect(header.querySelector('[aria-label="Delete"]')).toBeTruthy();
		expect(header.textContent).toContain('Hypotheses');
		expect(appStore.drafts[note.id].fields.title).toBe('Draft title');
	});

	it('allows deleting a note even when viewing an older revision by resolving its latest revision', async () => {
		setFixtureStreams();
		const note = FIXTURE_ITEMS[0];
		const older = { ...note, revision: 'rev-older' };
		const latest = { ...note, revision: 'rev-latest' };
		appStore.ready = true;
		appStore.bootstrap = FIXTURE_BOOTSTRAP;
		appStore.sidebarStack = [{ kind: 'item', itemId: note.id, revision: older.revision }];

		vi.spyOn(appStore.api, 'getItem').mockImplementation(async (_id, rev) => (rev ? older : latest));
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		const submit = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-del',
			status: 'accepted',
			revision: 'rev-del'
		});

		component = mount(Sidebar, { target: document.body });
		const delTrigger = () => document.querySelector<HTMLButtonElement>('.sb-header [aria-label="Delete"]');
		await vi.waitFor(() => expect(delTrigger()).toBeTruthy(), { timeout: 4000 });
		delTrigger()!.click();
		flushSync();

		const confirmBtn = document.querySelector<HTMLButtonElement>('[role="alertdialog"] .btn-danger')!;
		expect(confirmBtn).toBeTruthy();
		confirmBtn.click();

		await vi.waitFor(() => expect(submit).toHaveBeenCalledTimes(1));
		expect(submit).toHaveBeenCalledWith({
			kind: 'item.delete',
			item_id: note.id,
			base_revision: latest.revision,
			payload: { confirmed: true }
		});
	});
});

describe('ItemDetailView & smart structured details', () => {
	it('never duplicates the page heading from markdown and renders structured fields cleanly', async () => {
		setFixtureStreams();
		const note: AuthoredItem = {
			id: 'note-post-x',
			stream_id: 'notes',
			definition_version: 1,
			revision: 'rev-post-x-1',
			fields: {
				title: 'Post in X',
				status: 'active',
				meta: {
					timezone: 'UTC',
					start_date: '2026-11-20'
				}
			},
			body: '# Post in X\n',
			created_at: '2026-11-20T09:00:00Z',
			updated_at: '2026-11-22T10:00:00Z',
			deleted: false,
			sync_status: 'synced',
			source_owned: false,
			protected: false
		};

		vi.spyOn(appStore.api, 'getItem').mockResolvedValue(note);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'item', id: note.id }
		});
		flushSync();

		await vi.waitFor(() => {
			expect(document.querySelector('.dv-title-row h2')?.textContent).toBe('Post in X');
		});

		// Must NOT render a duplicate heading inside .osl-markdown
		expect(document.querySelector('.osl-markdown')).toBeNull();
		const headingMatches = (document.body.textContent || '').match(/Post in X/g) ?? [];
		expect(headingMatches).toHaveLength(1);

		// Status renders as a colored semantic chip
		const activePill = Array.from(document.querySelectorAll('.pill-success')).find((el) =>
			el.textContent?.trim().includes('Active')
		);
		expect(activePill).toBeTruthy();
		expect(document.body.textContent).toContain('20 Nov 2026');
	});

	it('strips duplicate leading heading while preserving the rest of markdown body', async () => {
		setFixtureStreams();
		const note: AuthoredItem = {
			id: 'note-dup',
			stream_id: 'notes',
			definition_version: 1,
			revision: 'rev-1',
			fields: { title: 'Weekly Plan' },
			body: '# Weekly Plan\n\nFocus on deep work and ship details view.',
			created_at: '2026-11-24T06:00:00Z',
			updated_at: '2026-11-24T07:00:00Z',
			deleted: false,
			sync_status: 'synced',
			source_owned: false,
			protected: false
		};

		vi.spyOn(appStore.api, 'getItem').mockResolvedValue(note);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'item', id: note.id }
		});
		flushSync();

		await vi.waitFor(() => {
			expect(document.querySelector('.dv-title-row h2')?.textContent).toBe('Weekly Plan');
		});

		const md = document.querySelector('.osl-markdown');
		expect(md).toBeTruthy();
		expect(md?.querySelector('h1')).toBeNull();
		expect(md?.textContent).toContain('Focus on deep work');
	});

	it('omits hero metric fields from structured rows and renders smart chips for all record types', async () => {
		setFixtureStreams();
		const obs: TimelineRecord = {
			...FIXTURE_RECORDS.find((r) => r.id === 'rec-hr-1')!,
			payload: {
				value: 64.5,
				unit: 'bpm',
				quality: 'measured',
				device: 'Mi Band',
				website: 'https://open-source-life.com/metrics/hr',
				verified: true,
				recorded_day: '2026-11-24'
			}
		};

		vi.spyOn(appStore.api, 'getRecord').mockResolvedValue(obs);
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'record', id: obs.id }
		});
		flushSync();

		await vi.waitFor(() => {
			expect(document.querySelector('.metric-hero')).toBeTruthy();
		});

		// Hero shows metric value + unit + quality; structured rows omit those duplicated hero fields
		const propKeys = Array.from(document.querySelectorAll('.prop-key')).map((k) => k.textContent?.trim());
		expect(propKeys).not.toContain('Value');
		expect(propKeys).not.toContain('Unit');
		expect(propKeys).not.toContain('Quality');
		expect(propKeys).toContain('Device');
		expect(propKeys).toContain('Website');
		expect(propKeys).toContain('Verified');
		expect(propKeys).toContain('Recorded day');

		// Smart interactive link chip, boolean pill, date chip
		expect(document.querySelector('a.smart-link')?.getAttribute('href')).toBe('https://open-source-life.com/metrics/hr');
		expect(document.querySelector('.prop-card .pill-success')?.textContent).toContain('Yes');
		expect(document.querySelector('.prop-card .smart-chip')?.textContent).toContain('24 Nov 2026');
	});

	it('does not repeat location heading inside LocationMap or StructuredContent', async () => {
		setFixtureStreams();
		const locRec = FIXTURE_RECORDS.find((r) => r.id === 'rec-loc-1')!;

		vi.spyOn(appStore.api, 'getRecord').mockResolvedValue(locRec);
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'record', id: locRec.id }
		});
		flushSync();

		await vi.waitFor(() => {
			expect(document.querySelector('.loc-card')).toBeTruthy();
		});

		expect(document.querySelector('.dv-title-row h2')?.textContent).toBe('Gorky Park');
		// LocationMap must not duplicate "Gorky Park" when it is already the page heading
		expect(document.querySelector('.loc-label')).toBeNull();
		// Copyable coordinate chip & OpenStreetMap link button exist
		expect(document.querySelector('.loc-chip')?.textContent).toContain('55.72980, 37.60120');
		expect(document.querySelector('a.loc-link')?.getAttribute('href')).toContain('openstreetmap.org');
	});

	it('does not abort an in-flight load when SSE refresh signals burst and coalesces into one follow-up refresh', async () => {
		setFixtureStreams();
		const rec = FIXTURE_RECORDS[0];
		const first = deferred<TimelineRecord>();
		const second = deferred<TimelineRecord>();
		const getRecord = vi.spyOn(appStore.api, 'getRecord')
			.mockReturnValueOnce(first.promise)
			.mockReturnValueOnce(second.promise);
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'record', id: rec.id }
		});
		flushSync();
		expect(getRecord).toHaveBeenCalledTimes(1);

		// Burst of background archive SSE invalidations while initial fetch is pending.
		appStore.bumpRecordRefresh();
		flushSync();
		appStore.bumpRecordRefresh();
		flushSync();
		appStore.bumpRecordRefresh();
		flushSync();

		expect(getRecord.mock.calls[0][2]?.aborted).toBe(false);
		expect(getRecord).toHaveBeenCalledTimes(1);

		first.resolve(rec);
		await vi.waitFor(() => expect(document.querySelector('.metric-hero')).toBeTruthy());
		await vi.waitFor(() => expect(getRecord).toHaveBeenCalledTimes(2));

		second.resolve({ ...rec, payload: { ...rec.payload, value: 72 } });
		await vi.waitFor(() => expect(document.querySelector('.metric-value')?.textContent).toBe('72'));
		expect(getRecord).toHaveBeenCalledTimes(2);
	});

	it('hydrates immediately from cached timeline records without flashing a skeleton', async () => {
		setFixtureStreams();
		const rec = FIXTURE_RECORDS[0];
		appStore.records = [rec];
		const pending = deferred<TimelineRecord>();
		vi.spyOn(appStore.api, 'getRecord').mockReturnValueOnce(pending.promise);
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });

		component = mount(ItemDetailView, {
			target: document.body,
			props: { mode: 'record', id: rec.id }
		});
		flushSync();

		// Visible immediately before the authoritative API response settles.
		expect(document.querySelector('.detail-loading')).toBeNull();
		expect(document.querySelector('.metric-value')?.textContent).toBe('64.5');

		pending.resolve({ ...rec, payload: { ...rec.payload, value: 68 } });
		await vi.waitFor(() => expect(document.querySelector('.metric-value')?.textContent).toBe('68'));
		appStore.records = [];
	});
});
