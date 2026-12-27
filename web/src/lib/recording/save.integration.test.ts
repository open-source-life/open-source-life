import { afterAll, beforeAll, describe, expect, it, vi } from 'vitest';
import { spawn, type ChildProcess } from 'node:child_process';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { IDBFactory, IDBKeyRange } from 'fake-indexeddb';
import { AppStore } from '../state/store.svelte';
import { OslApiClient } from '../api/client';
import { recordingBackup, recordingFile } from './backup';

// Run the actual frontend upload + save against the Go HTTP server and schema:
// OSL_RECORDING_TEST_BINARY=/absolute/path/to/open-source-life npm test -- save.integration
describe.skipIf(!process.env.OSL_RECORDING_TEST_BINARY)('recording with the real backend', () => {
	let server: ChildProcess;
	let dir: string;
	let base: string;
	let cookie: string;
	let originalFetch: typeof fetch;
	let failOperations = false;
	let loseResponse = false;
	let store: AppStore;

	async function connect() {
		const api = new OslApiClient();
		const next = new AppStore(api);
		next.bootstrap = await api.getBootstrap();
		api.setCsrfToken(next.bootstrap.csrf_token);
		next.streams = (await api.getStreams()).streams;
		return next;
	}

	beforeAll(async () => {
		dir = await mkdtemp(join(tmpdir(), 'osl-recording-contract-'));
		server = spawn(process.env.OSL_RECORDING_TEST_BINARY!, ['serve', '--data-dir', dir, '--listen', '127.0.0.1:0']);
		await new Promise<void>((resolve, reject) => {
			let output = '';
			server.on('error', reject);
			server.on('exit', (code) => reject(new Error(`Test service exited: ${code}`)));
			server.stdout!.on('data', (chunk) => {
				output += chunk;
				const match = output.match(/open-source-life: (http:\/\/127\.0\.0\.1:\d+)/);
				if (match) { base = match[1]; resolve(); }
			});
		});
		originalFetch = globalThis.fetch;
		const capability = (await readFile(join(dir, 'private', 'local-capability'), 'utf8')).trim();
		const auth = await originalFetch(`${base}/auth/local?capability=${encodeURIComponent(capability)}`, { redirect: 'manual' });
		cookie = auth.headers.getSetCookie().map((value) => value.split(';')[0]).join('; ');
		vi.stubGlobal('indexedDB', new IDBFactory());
		vi.stubGlobal('IDBKeyRange', IDBKeyRange);
		vi.stubGlobal('fetch', async (input: string | URL | Request, init?: RequestInit) => {
			const url = new URL(input instanceof Request ? input.url : String(input), base);
			const headers = new Headers(init?.headers);
			headers.set('Cookie', cookie);
			headers.set('Origin', base);
			const target = `${base}${url.pathname}${url.search}`;
			if (failOperations && url.pathname === '/api/v1/wiki/file') throw new TypeError('Connection lost');
			const result = await originalFetch(target, { ...init, headers });
			if (loseResponse && url.pathname === '/api/v1/wiki/file') {
				loseResponse = false;
				throw new TypeError('Response lost after commit');
			}
			return result;
		});
		store = await connect();
	}, 30000);

	afterAll(async () => {
		store?.destroy();
		if (server && server.exitCode === null) {
			const exited = new Promise((resolve) => server.once('exit', resolve));
			server.kill('SIGTERM');
			await exited;
		}
		vi.unstubAllGlobals();
		if (dir) await rm(dir, { recursive: true, force: true });
	});

	it.each(['audio', 'video'] as const)('saves %s directly into the Wiki directory', async (mode) => {
		const startedAt = new Date(Date.now() - 10000).toISOString();
		const id = `recording-contract-${mode}`;
		const file = recordingFile([`${mode} fixture bytes`], mode, startedAt, `${mode}/webm`);
		store.recorder.pending = { id, mode, startedAt, durationMs: 9000, file };
		await store.recorder.retrySave();
		expect(store.recorder.error).toBe('');
		expect(store.recorder.pending).toBeNull();
		const relPath = `media/${file.name}`;
		const bytes = await fetch(store.api.wikiFileUrl(relPath));
		expect(bytes.ok).toBe(true);
		expect(await bytes.text()).toBe(`${mode} fixture bytes`);
	});

	it('recovers and retries a failed Wiki upload cleanly', async () => {
		const startedAt = new Date().toISOString();
		const id = 'recording-contract-retry';
		const file = recordingFile(['recoverable'], 'video', startedAt, 'video/webm');
		store.recorder.pending = { id, mode: 'video', startedAt, durationMs: 4000, file };
		failOperations = true;
		await store.recorder.retrySave();
		expect(store.recorder.state).toBe('error');
		expect(await (await recordingBackup().list())[0].file.text()).toBe('recoverable');
		store.destroy();
		store = await connect();
		await store.recorder.restore();
		expect(store.recorder.pending!.id).toBe(id);
		failOperations = false;
		await store.recorder.retrySave();
		expect(store.recorder.error).toBe('');
		expect(await recordingBackup().list()).toEqual([]);
		const bytes = await fetch(store.api.wikiFileUrl(`media/${file.name}`));
		expect(await bytes.text()).toBe('recoverable');
	}, 15000);
});
