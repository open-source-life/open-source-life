import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiClientError, extractHistoricalUnavailable, OslApiClient } from './client';
import { formatScientificValue, syncStatusLabel } from '../registry/formatting';

describe('shared in-flight reads', () => {
	afterEach(() => vi.unstubAllGlobals());
	const json = (value: unknown) => new Response(JSON.stringify(value), { status: 200 });
	function delayedFetch() {
		const finish: ((response: Response) => void)[] = [];
		const fetch = vi.fn((_url: string, _init: RequestInit) => new Promise<Response>(resolve => finish.push(resolve)));
		vi.stubGlobal('fetch', fetch);
		return { fetch, finish };
	}

	it('shares one retry when a collector changes the first page mid-read', async () => {
		const client = new OslApiClient();
		const fetch = vi.fn()
			.mockResolvedValueOnce(new Response(JSON.stringify({ error: { code: 'cursor_expired' } }), { status: 409 }))
			.mockResolvedValueOnce(json({ items: [], next_cursor: null }));
		vi.stubGlobal('fetch', fetch);
		const range = { start: '2026-01-01', end: '2026-01-02' };
		const [one, two] = await Promise.all([client.getTimeline(range), client.getTimeline(range)]);
		expect(one).toEqual({ items: [], next_cursor: null });
		expect(two).toEqual(one);
		expect(fetch).toHaveBeenCalledTimes(2);
	});

	it('bounds retries and leaves continuation recovery to the caller', async () => {
		const client = new OslApiClient();
		const fetch = vi.fn(async () => new Response(JSON.stringify({ error: { code: 'cursor_expired' } }), { status: 409 }));
		vi.stubGlobal('fetch', fetch);
		const range = { start: '2026-01-01', end: '2026-01-02' };
		await expect(client.getTimeline(range)).rejects.toMatchObject({ code: 'cursor_expired' });
		expect(fetch).toHaveBeenCalledTimes(2);
		await expect(client.getTimeline({ ...range, cursor: 'older' })).rejects.toMatchObject({ code: 'cursor_expired' });
		expect(fetch).toHaveBeenCalledTimes(3);
	});

	it('shares simultaneous panel reads, but never caches a completed response', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const first = client.getCollectionItems('notes', { limit: 12 });
		const second = client.getCollectionItems('notes', { limit: 12 });
		expect(fetch).toHaveBeenCalledTimes(1);
		finish[0](json({ items: [{ id: 'one' }] }));
		expect(await first).toEqual(await second);
		const refresh = client.getCollectionItems('notes', { limit: 12 });
		expect(fetch).toHaveBeenCalledTimes(2);
		finish[1](json({ items: [{ id: 'two' }] }));
		expect((await refresh).items[0].id).toBe('two');
	});

	it('keeps the other panel loading when one consumer cancels', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const controller = new AbortController();
		const first = client.getStreams('current', controller.signal);
		const second = client.getStreams();
		const rejected = expect(first).rejects.toMatchObject({ name: 'AbortError' });
		controller.abort();
		await rejected;
		expect(fetch.mock.calls[0][1].signal?.aborted).toBe(false);
		finish[0](json({ registry_version: 'v1', streams: [] }));
		expect((await second).registry_version).toBe('v1');
		expect(fetch).toHaveBeenCalledTimes(1);
	});

	it('aborts unused network reads and allows immediate replacement', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const controller = new AbortController();
		const first = client.getStreams('current', controller.signal);
		const rejected = expect(first).rejects.toMatchObject({ name: 'AbortError' });
		controller.abort();
		await rejected;
		expect(fetch.mock.calls[0][1].signal?.aborted).toBe(true);
		const next = client.getStreams();
		expect(fetch).toHaveBeenCalledTimes(2);
		finish[0](json({ registry_version: 'old', streams: [] }));
		await Promise.resolve();
		const shared = client.getStreams();
		expect(fetch).toHaveBeenCalledTimes(2);
		finish[1](json({ registry_version: 'new', streams: [] }));
		expect((await next).registry_version).toBe('new');
		expect(await shared).toEqual(await next);
	});

	it('does not send a request for an already aborted consumer', async () => {
		const { fetch } = delayedFetch();
		const controller = new AbortController();
		controller.abort();
		await expect(new OslApiClient().getStreams('current', controller.signal)).rejects.toMatchObject({ name: 'AbortError' });
		expect(fetch).not.toHaveBeenCalled();
	});

	it('keeps distinct query parameters separate', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const first = client.getCollectionItems('notes', { limit: 12 });
		const second = client.getCollectionItems('notes', { limit: 100 });
		expect(fetch).toHaveBeenCalledTimes(2);
		finish.forEach(resolve => resolve(json({ items: [] })));
		await Promise.all([first, second]);
	});

	it('does not reuse reads from before or during a write', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const before = client.getSources();
		const write = client.configureSource('notes', { enabled: false });
		const during = client.getSources();
		expect(fetch).toHaveBeenCalledTimes(3);
		finish[1](json({}));
		await write;
		const after = client.getSources();
		expect(fetch).toHaveBeenCalledTimes(4);
		finish.forEach(resolve => resolve(json({ items: [] })));
		await Promise.all([before, during, after]);
	});

	it('starts a new read after an external invalidation', async () => {
		const client = new OslApiClient();
		const { fetch, finish } = delayedFetch();
		const before = client.getSources();
		client.invalidateReads();
		const after = client.getSources();
		expect(fetch).toHaveBeenCalledTimes(2);
		finish.forEach(resolve => resolve(json({ items: [] })));
		await Promise.all([before, after]);
	});
});

describe('HTTP client, scientific formatting, and historical errors', () => {
	it('distinguishes zero, missing, pending, failed, estimated, and n/a', () => {
		expect(formatScientificValue(0, 'bpm').state).toBe('zero');
		expect(formatScientificValue(0, 'bpm').exactText).toBe('0 bpm');
		expect(formatScientificValue(null, 'bpm').state).toBe('missing');
		expect(formatScientificValue('pending').state).toBe('pending');
		expect(formatScientificValue('failed').state).toBe('failed');
		expect(formatScientificValue(64.25, 'bpm', 'estimated')).toMatchObject({
			state: 'estimated',
			exactText: '64.25 bpm'
		});
		expect(formatScientificValue('n/a').state).toBe('na');
	});

	it('labels Standalone, Syncing, Synced, and Sync error distinctly', () => {
		expect(syncStatusLabel('standalone')).toEqual({
			label: 'Standalone',
			tone: 'muted'
		});
		expect(syncStatusLabel('syncing')).toEqual({
			label: 'Syncing',
			tone: 'local'
		});
		expect(syncStatusLabel('synced')).toEqual({
			label: 'Synced',
			tone: 'synced'
		});
		expect(syncStatusLabel('error')).toEqual({
			label: 'Sync error',
			tone: 'conflict'
		});
	});

	it('extracts historical_unavailable with current_item_id instead of substituting current content', () => {
		const err = new ApiClientError(404, 'historical_unavailable', 'Historical version missing', {
			current_item_id: 'note-1'
		});
		const info = extractHistoricalUnavailable(err, 'rec-1', 'rev-old');
		expect(info).toMatchObject({
			id: 'rec-1',
			requestedRevision: 'rev-old',
			currentItemId: 'note-1'
		});
	});

	it('retries transient network failure with the exact same idempotent operation ID', async () => {
		const client = new OslApiClient();
		client.setCsrfToken('csrf-test');
		const sentIds: string[] = [];

		const fetchMock = vi
			.fn()
			.mockImplementationOnce(async (_url: string, init: RequestInit) => {
				sentIds.push(JSON.parse(String(init.body)).id);
				throw new TypeError('network reset');
			})
			.mockImplementationOnce(async (_url: string, init: RequestInit) => {
				sentIds.push(JSON.parse(String(init.body)).id);
				return new Response(
					JSON.stringify({ operation_id: 'op-retry-1', status: 'saved-locally' }),
					{ status: 200, headers: { 'Content-Type': 'application/json' } }
				);
			});

		vi.stubGlobal('fetch', fetchMock);
		try {
			const res = await client.applyOperation({
				id: 'op-retry-1',
				device_id: 'mac-1',
				kind: 'item.update',
				item_id: 'note-1',
				base_revision: 'rev-1',
				schema_version: 1,
				edited_at: '2026-11-24T09:00:00Z',
				dependencies: [],
				payload: { body: 'hello' }
			});
			expect(res.status).toBe('saved-locally');
			expect(sentIds).toEqual(['op-retry-1', 'op-retry-1']);
		} finally {
			vi.unstubAllGlobals();
		}
	});

	it('uploads files directly to the Wiki directory with CSRF header and progress callbacks', async () => {
		const client = new OslApiClient();
		client.setCsrfToken('csrf-upload');
		const calls: Array<{ url: string; method: string; csrf?: string; contentType?: string }> = [];

		const fetchMock = vi.fn().mockImplementation(async (url: string, init: RequestInit) => {
			const headers = (init.headers || {}) as Record<string, string>;
			calls.push({
				url,
				method: init.method || 'GET',
				csrf: headers['X-CSRF-Token'],
				contentType: headers['Content-Type']
			});
			if (url.includes('too-big')) {
				return new Response(
					JSON.stringify({
						error: { code: 'payload_too_large', message: 'File exceeds configured limit' }
					}),
					{ status: 413, headers: { 'Content-Type': 'application/json' } }
				);
			}
			const parsedPath = new URL(url, 'http://localhost').searchParams.get('path') || 'media/clip.bin';
			return new Response(
				JSON.stringify({
					file: {
						path: parsedPath,
						name: parsedPath.split('/').at(-1) || parsedPath,
						is_dir: false,
						size: 10,
						mime: 'application/octet-stream',
						sha256: 'abc123'
					}
				}),
				{ status: 200, headers: { 'Content-Type': 'application/json' } }
			);
		});

		vi.stubGlobal('fetch', fetchMock);
		try {
			const file = new File([new Uint8Array([0, 1, 2, 3, 4, 5, 6, 7, 8, 9])], 'clip.bin', {
				type: 'application/octet-stream'
			});
			const progress: Array<[number, number]> = [];
			const res = await client.putWikiFile('media/clip.bin', file, file.type, {
				onProgress: (loaded, total) => progress.push([loaded, total])
			});

			expect(res.file.path).toBe('media/clip.bin');
			expect(calls[0]).toEqual({
				url: '/api/v1/wiki/file?path=media%2Fclip.bin',
				method: 'PUT',
				csrf: 'csrf-upload',
				contentType: 'application/octet-stream'
			});
			expect(progress).toEqual([
				[0, 10],
				[10, 10]
			]);

			const bigFile = new File([new Uint8Array([1, 2])], 'huge.bin');
			await expect(client.putWikiFile('media/too-big.bin', bigFile)).rejects.toMatchObject({
				status: 413,
				code: 'payload_too_large'
			});

			const uniqueRes = await client.putWikiFile('Untitled.md', 'New note', 'text/markdown; charset=utf-8', {
				unique: true
			});
			expect(uniqueRes.file.path).toBe('Untitled.md');
			expect(calls.at(-1)?.url).toBe('/api/v1/wiki/file?path=Untitled.md&unique=1');
		} finally {
			vi.unstubAllGlobals();
		}
	});

	it('reconnects zombie EventSource when heartbeat pings stop arriving', () => {
		vi.useFakeTimers();
		const instances: Array<{
			url: string;
			closed: boolean;
			onopen: (() => void) | null;
			onerror: (() => void) | null;
			listeners: Map<string, Array<(ev: MessageEvent) => void>>;
			emit(type: string, data?: string, lastEventId?: string): void;
		}> = [];

		class FakeEventSource {
			url: string;
			closed = false;
			onopen: (() => void) | null = null;
			onerror: (() => void) | null = null;
			listeners = new Map<string, Array<(ev: MessageEvent) => void>>();
			constructor(url: string) {
				this.url = url;
				instances.push(this);
			}
			addEventListener(type: string, cb: (ev: MessageEvent) => void) {
				const list = this.listeners.get(type) ?? [];
				list.push(cb);
				this.listeners.set(type, list);
			}
			emit(type: string, data = '{}', lastEventId = '') {
				for (const cb of this.listeners.get(type) ?? []) {
					cb({ data, lastEventId } as MessageEvent);
				}
			}
			close() {
				this.closed = true;
			}
		}

		vi.stubGlobal('EventSource', FakeEventSource as unknown as typeof EventSource);
		try {
			const client = new OslApiClient();
			const statuses: boolean[] = [];
			const stop = client.connectEvents({
				cursor: '10',
				idleTimeoutMs: 1000,
				onInvalidate: () => {},
				onStatusChange: (ok) => statuses.push(ok)
			});

			expect(instances).toHaveLength(1);
			expect(instances[0].url).toBe('/api/v1/events?cursor=10');
			instances[0].onopen?.();
			expect(statuses).toEqual([true]);

			// Regular pings keep the connection alive without reconnecting.
			vi.advanceTimersByTime(700);
			instances[0].emit('ping');
			vi.advanceTimersByTime(700);
			expect(instances).toHaveLength(1);
			expect(instances[0].closed).toBe(false);

			// Advance last cursor on an invalidation, then simulate a silently dead socket.
			instances[0].emit('invalidate', '{"stream_id":"time_entries"}', '12');
			vi.advanceTimersByTime(1000);

			expect(instances[0].closed).toBe(true);
			expect(instances).toHaveLength(2);
			expect(instances[1].url).toBe('/api/v1/events?cursor=12');
			instances[1].onopen?.();
			expect(statuses).toEqual([true, false, true]);

			stop();
			expect(instances[1].closed).toBe(true);
		} finally {
			vi.unstubAllGlobals();
			vi.useRealTimers();
		}
	});
});
