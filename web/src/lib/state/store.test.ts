import { describe, expect, it, vi } from 'vitest';
import { OslApiClient } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import {
	columnWidthForStream,
	DEFAULT_SIDEBAR_WIDTH_PX,
	MAX_COLUMN_WIDTH_SCALE,
	MAX_SIDEBAR_WIDTH_PX,
	MIN_COLUMN_WIDTH_SCALE,
	MIN_SIDEBAR_WIDTH_PX
} from '../timeline/layout';
import { AppStore } from './store.svelte';
import { FIXTURE_RECORDS } from '../api/fixtures';

describe('unified Timeline source loading', () => {
	it('loads feed contributors as records independently of column visibility and zoom', async () => {
		const api = new OslApiClient();
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		const telemetry = { ...notes, id: 'telemetry', label: 'Sensor', origin: 'imported' as const, display: { renderer: 'metric' } };
		const entry = { ...FIXTURE_RECORDS[0], stream_id: notes.id, event_time: '2026-11-25T09:00:00Z', end_time: null };
		const getTimeline = vi.spyOn(api, 'getTimeline').mockResolvedValue({ items: [entry], overview: [], next_cursor: null });
		vi.spyOn(api, 'getTimelineSlots').mockResolvedValue({ items: [], overview: [], next_cursor: null });
		const store = new AppStore(api);
		store.streams = [notes, telemetry];
		store.zoom = 1;
		store.preferences = { ...store.preferences, hiddenColumns: ['notes', 'telemetry'] };
		store.zoom = 0.001;
		await store.loadTimelineRange(Date.parse('2026-11-25T00:00:00Z'), Date.parse('2026-11-26T00:00:00Z'));
		expect(getTimeline).toHaveBeenCalledTimes(1);
		expect(getTimeline.mock.calls[0][0].streams).toEqual(['notes']);
		expect(store.timelineView.streams.some(s => s.id === 'all')).toBe(false);
		expect(getTimeline.mock.calls[0][0].resolution).toBe('records');
		getTimeline.mockClear();
		store.preferences = { ...store.preferences, view: 'columns' };
		await store.loadTimelineRange(Date.parse('2026-11-25T00:00:00Z'), Date.parse('2026-11-26T00:00:00Z'));
		expect(getTimeline).not.toHaveBeenCalled();
		store.destroy();
	});
});

describe('exact historical definition lookup', () => {
	it('uses an exact current registry definition without another network request', async () => {
		const api = new OslApiClient();
		const current = { ...FIXTURE_STREAMS[0], revision: 'current-hash' };
		const fetch = vi.spyOn(api, 'getStreamDefinition');
		const store = new AppStore(api);
		store.streams = [current];
		expect(await store.resolveStreamDefinition(current.id, current.revision)).toEqual(current);
		expect(fetch).not.toHaveBeenCalled();
	});
	it('returns unavailable after a failed lookup and retries instead of caching current metadata', async () => {
		const api = new OslApiClient();
		const current = { ...FIXTURE_STREAMS[0], revision: 'current-hash' };
		const exact = { ...current, revision: 'historical-hash', label: 'Earlier definition' };
		const fetch = vi.spyOn(api, 'getStreamDefinition').mockRejectedValueOnce(new Error('unavailable')).mockResolvedValue(exact);
		const store = new AppStore(api);
		store.streams = [current];
		expect(await store.resolveStreamDefinition(current.id, exact.revision)).toBeUndefined();
		expect(await store.resolveStreamDefinition(current.id, exact.revision)).toEqual(exact);
		expect(await store.resolveStreamDefinition(current.id, exact.revision)).toEqual(exact);
		expect(fetch).toHaveBeenCalledTimes(2);
	});

	it('rejects an endpoint returning a different definition hash', async () => {
		const api = new OslApiClient();
		const current = { ...FIXTURE_STREAMS[0], revision: 'current-hash' };
		vi.spyOn(api, 'getStreamDefinition').mockResolvedValue(current);
		const store = new AppStore(api);
		store.streams = [current];
		expect(await store.resolveStreamDefinition(current.id, 'missing-hash')).toBeUndefined();
	});
});

describe('column width scale preferences', () => {
	it('clamps and updates columnWidthScale immediately without toast spam', () => {
		const api = new OslApiClient();
		const store = new AppStore(api);

		store.setColumnWidthScale(1.6);
		expect(store.preferences.columnWidthScale).toBe(1.6);
		expect(store.toasts).toHaveLength(0);

		store.setColumnWidthScale(0.05);
		expect(store.preferences.columnWidthScale).toBe(MIN_COLUMN_WIDTH_SCALE);

		store.setColumnWidthScale(99);
		expect(store.preferences.columnWidthScale).toBe(MAX_COLUMN_WIDTH_SCALE);

		store.destroy();
	});

	it('keeps layout tweaks local until explicitly saved to all devices or reverted', async () => {
		const api = new OslApiClient();
		const calls: Array<{ kind: string; base_revision: string; payload: Record<string, unknown> }> = [];
		const applySpy = vi.spyOn(api, 'applyOperation').mockImplementation(async (op) => {
			calls.push({
				kind: op.kind,
				base_revision: op.base_revision,
				payload: op.payload as Record<string, unknown>
			});
			return {
				operation_id: op.id,
				status: 'accepted',
				item_id: op.item_id,
				revision: 'rev-saved-2'
			};
		});
		vi.spyOn(api, 'getBootstrap').mockResolvedValue({
			mode: 'local',
			owner: true,
			device_id: 'test-device',
			registry_version: 'v1',
			capabilities: { edit: true },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {
				timeline: {
					revision: 'rev-saved-2',
					value: {
						columnOrder: [],
						pinnedColumns: [],
						hiddenColumns: [],
						columnWidthScale: 1,
						columnWidths: { notes: 340 },
						sidebarWidth: 560,
						theme: 'system'
					}
				}
			},
			coverage: []
		} as never);

		const store = new AppStore(api);
		store.bootstrap = {
			mode: 'local',
			owner: true,
			device_id: 'test-device',
			registry_version: 'v1',
			capabilities: { edit: true },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {},
			coverage: []
		} as unknown as typeof store.bootstrap;

		expect(store.hasUnsavedViewChanges).toBe(false);

		// Clamping sidebar width stays purely local (no backend mutation yet)
		store.setSidebarWidth(100);
		expect(store.preferences.sidebarWidth).toBe(MIN_SIDEBAR_WIDTH_PX);
		store.setSidebarWidth(5000);
		expect(store.preferences.sidebarWidth).toBe(MAX_SIDEBAR_WIDTH_PX);
		store.setSidebarWidth(560);
		expect(store.preferences.sidebarWidth).toBe(560);
		expect(store.hasUnsavedViewChanges).toBe(true);

		// Per-column width updates stay purely local
		const notes = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		store.setColumnWidth(notes.id, 340);
		expect(columnWidthForStream(notes, 1, store.preferences.columnWidths)).toBe(340);
		expect(applySpy).not.toHaveBeenCalled();
		expect(store.toasts).toHaveLength(0);

		// Explicit save sends a single preferences.update and clears dirty state
		await store.saveViewToAllDevices();
		expect(calls).toHaveLength(1);
		expect(calls[0].kind).toBe('preferences.update');
		expect(calls[0].payload.sidebarWidth).toBe(560);
		expect(calls[0].payload.columnWidths).toEqual({ [notes.id]: 340 });
		expect(store.hasUnsavedViewChanges).toBe(false);

		// Further tweak marks view dirty; revert snaps back to the saved view
		store.resetColumnWidth(notes.id);
		expect(store.preferences.columnWidths?.[notes.id]).toBeUndefined();
		expect(store.hasUnsavedViewChanges).toBe(true);

		await store.revertViewToSaved();
		expect(store.preferences.columnWidths).toEqual({ [notes.id]: 340 });
		expect(store.preferences.sidebarWidth).toBe(560);
		expect(store.hasUnsavedViewChanges).toBe(false);

		store.destroy();
	});

	it('adopts newly synced saved views when clean and preserves local tweaks when modified', async () => {
		const api = new OslApiClient();
		let serverSidebar = 500;
		let serverRevision = 'rev-1';
		vi.spyOn(api, 'getBootstrap').mockImplementation(async () => ({
			mode: 'hosted',
			owner: true,
			device_id: 'dev-1',
			registry_version: 'v1',
			capabilities: { edit: true },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {
				timeline: {
					revision: serverRevision,
					value: {
						columnOrder: [],
						pinnedColumns: [],
						hiddenColumns: [],
						columnWidthScale: 1,
						columnWidths: {},
						sidebarWidth: serverSidebar,
						conversations: 'default',
						theme: 'system'
					}
				}
			},
			coverage: []
		}) as never);
		vi.spyOn(api, 'getStreams').mockResolvedValue({
			registry_version: 'v1',
			streams: FIXTURE_STREAMS
		});
		vi.spyOn(api, 'getDrafts').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});

		const store = new AppStore(api);
		await store.init();
		expect(store.preferences.sidebarWidth).toBe(500);
		expect(store.hasUnsavedViewChanges).toBe(false);

		// Remote save while local working view is clean -> adopted automatically
		serverSidebar = 610;
		serverRevision = 'rev-2';
		await store.refreshBootstrapQuietly();
		expect(store.preferences.sidebarWidth).toBe(610);
		expect(store.hasUnsavedViewChanges).toBe(false);

		// Local uncommitted tweak -> remote save updates save point without clobbering working view
		store.setSidebarWidth(440);
		expect(store.hasUnsavedViewChanges).toBe(true);
		serverSidebar = 680;
		serverRevision = 'rev-3';
		await store.refreshBootstrapQuietly();
		expect(store.preferences.sidebarWidth).toBe(440);
		expect(store.savedPreferences.sidebarWidth).toBe(680);
		expect(store.hasUnsavedViewChanges).toBe(true);

		// Reverting jumps to the latest synced save point (680)
		await store.revertViewToSaved();
		expect(store.preferences.sidebarWidth).toBe(680);
		expect(store.hasUnsavedViewChanges).toBe(false);

		store.destroy();
	});

	it('hydrates persisted sidebarWidth and columnWidths from bootstrap preferences', async () => {
		const api = new OslApiClient();
		vi.spyOn(api, 'getBootstrap').mockResolvedValue({
			mode: 'local',
			owner: true,
			device_id: 'test-device',
			registry_version: 'v1',
			capabilities: { edit: true },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {
				timeline: {
					revision: 'rev-saved',
					value: {
						columnOrder: ['notes'],
						pinnedColumns: [],
						hiddenColumns: [],
						columnWidthScale: 1.2,
						columnWidths: { notes: 310, invalid: -5 },
						sidebarWidth: 620,
						conversations: 'default',
						theme: 'system'
					}
				}
			},
			coverage: []
		} as never);
		vi.spyOn(api, 'getStreams').mockResolvedValue({
			registry_version: 'v1',
			streams: FIXTURE_STREAMS
		});
		vi.spyOn(api, 'getDrafts').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});

		const store = new AppStore(api);
		await store.init();

		expect(store.preferences.sidebarWidth).toBe(620);
		expect(store.preferences.columnWidths).toEqual({ notes: 310 });
		expect(store.preferences.columnWidthScale).toBe(1.2);
		expect(store.timelineBounds).toBeNull();

		store.bootstrap = {
			...store.bootstrap!,
			timeline_bounds: { start: '2020-01-01T00:00:00Z', end: '2026-11-24T09:00:00Z' }
		};
		expect(store.timelineBounds).toEqual({
			startMs: Date.parse('2020-01-01T00:00:00Z'),
			endMs: Date.parse('2026-11-24T09:00:00Z')
		});

		// Reset sidebar width back to default
		store.setSidebarWidth(DEFAULT_SIDEBAR_WIDTH_PX);
		expect(store.preferences.sidebarWidth).toBe(DEFAULT_SIDEBAR_WIDTH_PX);

		store.destroy();
	});
});

describe('universal Wiki file upload and editor drop ingestion', () => {
	it('uploads dropped binary files into Wiki and formats Markdown links cleanly', async () => {
		const api = new OslApiClient();
		const putFile = vi.spyOn(api, 'putWikiFile').mockImplementation(async (path, body, contentType) => ({
			file: {
				path,
				name: path.split('/').at(-1) || path,
				is_dir: false,
				size: typeof body === 'string' ? body.length : body.size,
				mime: contentType || 'application/octet-stream'
			}
		}));

		const store = new AppStore(api);
		store.streams = FIXTURE_STREAMS;
		store.bootstrap = {
			mode: 'local',
			owner: true,
			device_id: 'dev-1',
			registry_version: 'v1',
			capabilities: { edit: true, media_upload: true },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {},
			coverage: []
		} as never;

		const png = new File([new Uint8Array([1, 2, 3, 4])], 'sketch.png', { type: 'image/png' });
		const md = new File(['# Calm evening'], 'evening.md', { type: 'text/markdown' });
		const upRes = await store.uploadFilesToWiki([md, png]);
		expect(upRes.failures).toEqual([]);
		expect(upRes.paths).toEqual(['Inbox/evening.md', 'Inbox/sketch.png']);
		expect(putFile).toHaveBeenCalledTimes(2);
		expect(putFile).toHaveBeenNthCalledWith(1, 'Inbox/evening.md', md, 'text/markdown', { unique: true });
		expect(putFile).toHaveBeenNthCalledWith(2, 'Inbox/sketch.png', png, 'image/png', { unique: true });

		const customRes = await store.uploadFilesToWiki([md], 'Documents');
		expect(customRes.paths).toEqual(['Documents/evening.md']);

		const dropRes = await store.ingestDropToMarkdown({
			entries: [
				{
					kind: 'markdown',
					source: 'file',
					name: 'evening.md',
					title: 'evening',
					mime: 'text/markdown',
					size: 14,
					text: '# Calm evening'
				},
				{
					kind: 'image',
					source: 'file',
					name: 'sketch.png',
					title: 'sketch',
					mime: 'image/png',
					size: 4,
					file: png
				}
			]
		});
		expect(dropRes.failures).toEqual([]);
		expect(dropRes.uploaded).toHaveLength(1);
		expect(dropRes.markdown).toBe('# Calm evening\n\n![sketch.png](/api/v1/wiki/file?path=Attachments%2Fsketch.png)');

		// When media_upload capability is disabled, binary drops report a clear error
		store.bootstrap = {
			mode: 'local',
			owner: true,
			device_id: 'dev-1',
			registry_version: 'v1',
			capabilities: { edit: true, media_upload: false },
			sync: { state: 'synced', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {},
			coverage: []
		} as never;
		const blocked = await store.ingestDropToMarkdown({
			entries: [
				{
					kind: 'image',
					source: 'file',
					name: 'sketch.png',
					title: 'sketch',
					mime: 'image/png',
					size: 4,
					file: png
				}
			]
		});
		expect(blocked.uploaded).toHaveLength(0);
		expect(blocked.failures[0]).toContain('unavailable');

		store.destroy();
	});
});

describe('progressive Timeline loading', () => {
 const start = Date.parse('2026-11-24T00:00:00Z');
 const end = start + 86400000;
 const page = (items: unknown[], next_cursor: string | null = null) => ({ items, overview: [], next_cursor }) as never;
 const record = (id: string, stream_id = 'notes') => ({
  id, stream_id, definition_version: 1, schema_version: 1, origin: 'authored' as const,
  event_time: new Date(start + 3600000).toISOString(), end_time: null, collected_at: null,
  revision: id, payload: { title: id }, provenance: {}, media: []
 });
 it('loads only the new day when scrolling and reuses a complete unchanged range', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const later = { ...record('next-day'), event_time: new Date(end + 3600000).toISOString() };
  const get = vi.spyOn(api, 'getTimeline')
   .mockResolvedValueOnce(page([record('first')], 'second'))
   .mockResolvedValueOnce(page([record('second')]))
   .mockResolvedValueOnce(page([later]));
  await store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start, end + 86400000);
  expect(get).toHaveBeenCalledTimes(3);
  expect(get.mock.calls[2][0]).toMatchObject({ start: new Date(end).toISOString(), end: new Date(end + 86400000).toISOString() });
  expect(store.records.map(r => r.id)).toEqual(['first', 'second', 'next-day']);
  await store.loadTimelineRange(start, end + 86400000);
  expect(get).toHaveBeenCalledTimes(3);
  await store.loadTimelineRange(end, end + 86400000);
  expect(get).toHaveBeenCalledTimes(3);
  expect(store.records.map(r => r.id)).toEqual(['next-day']);
  store.destroy();
 });
 it('refreshes the full authoritative interval after invalidation and removes deleted records', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const get = vi.spyOn(api, 'getTimeline').mockResolvedValueOnce(page([record('deleted')])).mockResolvedValueOnce(page([]));
  await store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start, end, true);
  expect(get).toHaveBeenCalledTimes(2);
  expect(store.records).toEqual([]);
  store.destroy();
 });
 it('revalidates the overlap on the next read after an edge cursor expires', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const later = { ...record('next-day'), event_time: new Date(end + 3600000).toISOString() };
  const get = vi.spyOn(api, 'getTimeline')
   .mockResolvedValueOnce(page([record('deleted-during-import')]))
   .mockResolvedValueOnce(page([{ ...later, id: 'expired-page' }], 'older'))
   .mockRejectedValueOnce({ code: 'cursor_expired' })
   .mockResolvedValueOnce(page([later]))
   .mockResolvedValueOnce(page([later]));
  await store.loadTimelineRange(start, end);
  const extendedEnd = end + 86400000;
  await store.loadTimelineRange(start, extendedEnd);
  // Restart only the affected edge. Keep existing cards until the next authoritative read.
  expect(get).toHaveBeenCalledTimes(4);
  expect(store.records.map(r => r.id)).toEqual(['deleted-during-import', 'next-day']);
  await store.loadTimelineRange(start, extendedEnd);
  expect(get).toHaveBeenCalledTimes(5);
  expect(get.mock.calls[4][0]).toMatchObject({ start: new Date(start).toISOString(), end: new Date(extendedEnd).toISOString() });
  expect(store.records.map(r => r.id)).toEqual(['next-day']);
  await store.loadTimelineRange(start, extendedEnd);
  expect(get).toHaveBeenCalledTimes(5);
  store.destroy();
 });
 it('does not reuse incomplete snapshots after a failed page', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const get = vi.spyOn(api, 'getTimeline').mockResolvedValueOnce(page([record('first')], 'second'))
   .mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce(page([record('first'), record('second')]));
  await store.loadTimelineRange(start, end);
  expect(store.timelineError).toBe('offline');
  await store.loadTimelineRange(start, end);
  expect(get).toHaveBeenCalledTimes(3);
  expect(store.records.map(r => r.id)).toEqual(['first', 'second']);
  store.destroy();
 });
 it('loads both exposed edges without discarding the complete middle', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const earlier = { ...record('earlier'), event_time: new Date(start - 3600000).toISOString() };
  const later = { ...record('later'), event_time: new Date(end + 3600000).toISOString() };
  const get = vi.spyOn(api, 'getTimeline').mockImplementation(async params =>
   page([Date.parse(params.start) < start ? earlier : Date.parse(params.start) >= end ? later : record('middle')]));
  await store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start - 86400000, end + 86400000);
  expect(get).toHaveBeenCalledTimes(3);
  expect(store.records.map(r => r.id).sort()).toEqual(['earlier', 'later', 'middle']);
  store.destroy();
 });
 it('retains a duration card from the complete overlap when an edge query selects only start times', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const duration = { ...record('duration'), end_time: new Date(end + 3600000).toISOString() };
  vi.spyOn(api, 'getTimeline').mockResolvedValueOnce(page([duration])).mockResolvedValueOnce(page([])).mockResolvedValueOnce(page([]));
  await store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start, end + 86400000);
  expect(store.records.map(r => r.id)).toEqual(['duration']);
  // A full refresh remains authoritative and can remove a deleted duration card.
  await store.loadTimelineRange(start, end + 86400000, true);
  expect(store.records).toEqual([]);
  store.destroy();
 });
 it('does not discard a newly fetched duration card when it crosses into the other queried edge', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  const duration = { ...record('duration'), event_time: new Date(start - 3600000).toISOString(), end_time: new Date(end + 3600000).toISOString() };
  vi.spyOn(api, 'getTimeline').mockResolvedValueOnce(page([])).mockResolvedValueOnce(page([duration])).mockResolvedValueOnce(page([]));
  await store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start - 86400000, end + 86400000);
  expect(store.records.map(r => r.id)).toEqual(['duration']);
  store.destroy();
 });
 it('invalidates hidden Timeline data without querying it until it is visible', async () => {
  vi.useFakeTimers();
  const api = new OslApiClient(); const store = new AppStore(api);
  vi.spyOn(api, 'getBootstrap').mockResolvedValue({ ...FIXTURE_BOOTSTRAP, owner: true, registry_version: 'v1' });
  vi.spyOn(api, 'getStreams').mockResolvedValue({ registry_version: 'v1', streams: FIXTURE_STREAMS.filter(s => s.id === 'notes') });
  const connect = vi.spyOn(api, 'connectEvents').mockReturnValue(() => {});
  const get = vi.spyOn(api, 'getTimeline').mockResolvedValue(page([]));
  await store.init();
  await store.loadTimelineRange(start, end);
  store.preferences = { ...store.preferences, view: 'main' };
  connect.mock.calls[0][0].onInvalidate({ kind: 'item.update' }, '2');
  await vi.advanceTimersByTimeAsync(600);
  expect(get).toHaveBeenCalledTimes(1);
  store.preferences = { ...store.preferences, view: 'timeline' };
  await store.loadTimelineRange(start, end);
  expect(get).toHaveBeenCalledTimes(2);
  store.destroy(); vi.useRealTimers();
 });
 it('keeps public visitors scoped to public hypotheses without querying private streams or SSE', async () => {
  const api = new OslApiClient(); const store = new AppStore(api);
  vi.spyOn(api, 'getBootstrap').mockResolvedValue({ ...FIXTURE_BOOTSTRAP, owner: false, public: true });
  const getStreams = vi.spyOn(api, 'getStreams');
  const connect = vi.spyOn(api, 'connectEvents');
  await store.init();
  expect(store.ready).toBe(true);
  expect(store.isOwner).toBe(false);
  expect(store.isPublicVisitor).toBe(true);
  expect(store.isPrivateLocked).toBe(false);
  expect(store.streams).toEqual([]);
  expect(getStreams).not.toHaveBeenCalled();
  expect(connect).not.toHaveBeenCalled();
  store.destroy();
 });
 it.each(['before', 'after'])('retires placeholders arriving %s a failed group', async timing => {
  const api = new OslApiClient();
  const store = new AppStore(api);
  store.preferences = { ...store.preferences, view: 'columns' };
  store.streams = ['a', 'b', 'c', 'd', 'e'].map(id => ({ ...FIXTURE_STREAMS[0], id }));
  const slot = {
   stream_id: 'c', start: new Date(start).toISOString(), end: new Date(end).toISOString(),
   count: '1', calculation: { id: 'slot', version: 1 }, coverage: {}
  };
  let release!: () => void;
  const wait = new Promise<void>(resolve => { release = resolve; });
  const slots = vi.spyOn(api, 'getTimelineSlots').mockImplementation(async () => {
   if (timing === 'after') await wait;
   return { items: [], overview: [slot], next_cursor: null };
  });
  vi.spyOn(api, 'getTimeline').mockImplementation(async ({ streams }) => {
   if (streams!.includes('c')) throw new Error('Unavailable');
   return page([record('ok', streams![0])]);
  });
  await store.loadTimelineRange(start, end);
  release();
  await wait;
  await Promise.resolve();
  expect(store.timelineLoading).toBe(false);
  expect(store.timelineError).toContain('Unavailable');
  expect(slots.mock.calls[0][1]?.aborted).toBe(true);
  expect(store.overview).toEqual([]);
  expect(store.records.map(r => r.stream_id)).toEqual(expect.arrayContaining(['a', 'b']));
  store.destroy();
 });
 it('retains later pages until a source completes, then removes stale records', async () => {
  vi.useFakeTimers();
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  store.records = [record('first'), record('later'), record('deleted')];
  let finish!: (value: never) => void;
  vi.spyOn(api, 'getTimeline').mockImplementation(async params => params.cursor
   ? new Promise(resolve => { finish = resolve; }) : page([record('first')], 'second'));
  const loading = store.loadTimelineRange(start, end);
  await vi.advanceTimersByTimeAsync(100);
  expect(store.records.map(r => r.id)).toEqual(['first', 'later', 'deleted']);
  finish(page([record('later')])); await loading;
  expect(store.records.map(r => r.id)).toEqual(['first', 'later']);
  expect(store.timelineLoading).toBe(false);
  store.destroy(); vi.useRealTimers();
 });
 it('ignores obsolete responses and cancels their queued publication', async () => {
  vi.useFakeTimers();
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  let obsolete!: (value: never) => void;
  vi.spyOn(api, 'getTimeline').mockImplementationOnce(() => new Promise(resolve => { obsolete = resolve; }))
   .mockResolvedValueOnce(page([record('current')]));
  const old = store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start + 1, end + 1);
  obsolete(page([record('obsolete')])); await old; await vi.advanceTimersByTimeAsync(100);
  expect(store.records.map(r => r.id)).toEqual(['current']);
  expect(store.timelineLoading).toBe(false);
  store.destroy(); vi.useRealTimers();
 });
 it('deduplicates simultaneous viewport requests without scheduling another reload', async () => {
  vi.useFakeTimers();
  const api = new OslApiClient(); const store = new AppStore(api);
  store.streams = FIXTURE_STREAMS.filter(s => s.id === 'notes');
  let finish!: (value: never) => void;
  const get = vi.spyOn(api, 'getTimeline').mockImplementation(() => new Promise(resolve => { finish = resolve; }));
  const loading = store.loadTimelineRange(start, end);
  await store.loadTimelineRange(start, end);
  finish(page([])); await loading; await vi.advanceTimersByTimeAsync(1000);
  expect(get).toHaveBeenCalledTimes(1);
  store.destroy(); vi.useRealTimers();
 });
});

describe('sidebar navigation and back button visibility', () => {
	it('does not show go back when switching between header pages', () => {
		const store = new AppStore();

		store.openSidebar({ kind: 'collection', streamId: 'notes' });
		expect(store.canGoBack).toBe(false);
		expect(store.sidebarStack).toHaveLength(1);

		store.openSidebar({ kind: 'collection', streamId: 'hypotheses' });
		expect(store.canGoBack).toBe(false);
		expect(store.sidebarStack).toEqual([{ kind: 'collection', streamId: 'hypotheses' }]);

		store.openSidebar({ kind: 'search' });
		expect(store.canGoBack).toBe(false);

		store.openSidebar({ kind: 'streams' });
		expect(store.canGoBack).toBe(false);

		store.openSidebar({ kind: 'sync' });
		expect(store.canGoBack).toBe(false);
		expect(store.sidebarStack).toEqual([{ kind: 'sync' }]);

		store.destroy();
	});

	it('shows go back only on non-main detail pages and resets when returning to a header page', () => {
		const store = new AppStore();

		store.openSidebar({ kind: 'collection', streamId: 'hypotheses' });
		expect(store.canGoBack).toBe(false);

		store.openSidebar({ kind: 'item', itemId: 'p1' });
		expect(store.canGoBack).toBe(true);

		store.openSidebar({ kind: 'record', recordId: 'r1', streamId: 'messages' });
		expect(store.canGoBack).toBe(true);

		store.goBackSidebar();
		expect(store.sidebar).toEqual({ kind: 'item', itemId: 'p1' });
		expect(store.canGoBack).toBe(true);

		store.goBackSidebar();
		expect(store.sidebar).toEqual({ kind: 'collection', streamId: 'hypotheses' });
		expect(store.canGoBack).toBe(false);

		// Opening a header page from a detail page clears the back stack
		store.openSidebar({ kind: 'item', itemId: 'p1' });
		expect(store.canGoBack).toBe(true);
		store.openSidebar({ kind: 'collection', streamId: 'notes' });
		expect(store.canGoBack).toBe(false);
		expect(store.sidebarStack).toEqual([{ kind: 'collection', streamId: 'notes' }]);

		store.destroy();
	});

	it('does not show go back when opening a detail page directly from closed sidebar', () => {
		const store = new AppStore();

		store.openSidebar({ kind: 'item', itemId: 'p1' });
		expect(store.canGoBack).toBe(false);

		store.openSidebar({ kind: 'item', itemId: 'p2' });
		expect(store.canGoBack).toBe(true);

		store.goBackSidebar();
		expect(store.sidebar).toEqual({ kind: 'item', itemId: 'p1' });
		expect(store.canGoBack).toBe(false);

		store.destroy();
	});

	it('opens authored timeline records as live editable items instead of read-only revisions', () => {
		const store = new AppStore();
		const authoredRecord = FIXTURE_RECORDS.find((r) => r.origin === 'authored' && r.item_id)!;

		store.openRecordFromTimeline(authoredRecord);
		expect(store.sidebar).toEqual({ kind: 'item', itemId: authoredRecord.item_id });

		store.destroy();
	});
});

describe('private node startup gating', () => {
	it('locks UI without fetching streams when node is private and caller is anonymous', async () => {
		const api = new OslApiClient();
		vi.spyOn(api, 'getBootstrap').mockResolvedValue({
			mode: 'hosted',
			owner: false,
			public: false,
			device_id: 'private',
			registry_version: '',
			capabilities: { edit: false, media_upload: false, google_auth: false, key_auth: true },
			sync: { state: 'standalone', peers: 0, connected_peers: 0, op_count: 0 },
			preferences: {},
			coverage: [],
			version: '0.1.0'
		});
		const streamsSpy = vi.spyOn(api, 'getStreams');
		const store = new AppStore(api);

		await store.init();

		expect(store.ready).toBe(true);
		expect(store.bootstrapError).toBeNull();
		expect(store.isPrivateLocked).toBe(true);
		expect(store.canKeyAuth).toBe(true);
		expect(streamsSpy).not.toHaveBeenCalled();
		store.destroy();
	});
});
