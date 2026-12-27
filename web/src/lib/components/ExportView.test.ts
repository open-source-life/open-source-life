// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_EXPORT, FIXTURE_STREAMS } from '../api/fixtures';
import type { ExportJob, ExportPage, ImportResult } from '../api/types';
import { appStore } from '../state/store.svelte';
import ExportView from './ExportView.svelte';
import NodesSettingsView from './NodesSettingsView.svelte';

let component: ReturnType<typeof mount> | undefined;
const ready = FIXTURE_EXPORT;
const created: ExportJob = {
	id: 'exp-created',
	status: 'ready',
	created_at: ready.created_at,
	download_url: '/api/v1/exports/exp-created/download',
	manifest: { export_id: 'exp-created' }
};
const createdNode: ExportJob = {
	id: 'exp-node-1',
	status: 'ready',
	created_at: ready.created_at,
	download_url: '/api/v1/exports/exp-node-1/download',
	manifest: { export_id: 'exp-node-1', format: 'open-source-life-node', owner_only: true }
};
const importResult: ImportResult = {
	mode: 'live',
	export_id: 'exp-node-1',
	counts: { items: 5, archive_records: 12 },
	wiki_restored: 3,
	blobs_imported: 3,
	collectors: 1,
	archive_loaded: true
};
const page = (...items: ExportJob[]): ExportPage => ({ items, next_cursor: null });
const button = (selector: string) => document.querySelector<HTMLButtonElement>(selector)!;

function deferred<T>() {
	let resolve!: (value: T) => void;
	const promise = new Promise<T>((done) => (resolve = done));
	return { promise, resolve };
}

async function settle() {
	flushSync();
	await Promise.resolve();
	await Promise.resolve();
	flushSync();
}

async function openExports() {
	const details = document.querySelector('details')!;
	details.open = true;
	details.dispatchEvent(new Event('toggle'));
	await settle();
	return details;
}

function switchToPublicData() {
	const buttons = document.querySelectorAll<HTMLButtonElement>('[aria-label="Export type"] button');
	buttons[1].click();
	flushSync();
}

beforeEach(() => {
	appStore.bootstrap = { ...FIXTURE_BOOTSTRAP };
	appStore.streams = FIXTURE_STREAMS;
	appStore.preferences.hiddenColumns = [];
	vi.spyOn(appStore, 'notify').mockImplementation(() => {});
	vi.spyOn(appStore, 'refreshBootstrapQuietly').mockResolvedValue();
	vi.spyOn(appStore.api, 'getExports').mockResolvedValue(page(ready));
	vi.spyOn(appStore.api, 'createExport').mockResolvedValue(createdNode);
	vi.spyOn(appStore.api, 'importBundle').mockResolvedValue(importResult);
	vi.spyOn(appStore.api, 'getVaults').mockResolvedValue({
		active_id: 'default',
		vaults: [{ id: 'default', name: 'Main', created_at: ready.created_at, active: true, default: true, size_bytes: 4096 }]
	});
	vi.spyOn(appStore.api, 'getMeshStatus').mockResolvedValue({
		node_id: 'node-main',
		cluster_fingerprint: 'aabbccddeeff',
		cluster_key: 'osl_mesh_test',
		head_seq: 12,
		op_count: 12,
		peers: []
	});
});

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('Exports', () => {
	it('defaults to full-node export, shows deploy command in details, and handles desktop downloads', async () => {
		vi.spyOn(appStore.api, 'isDesktopApp').mockReturnValue(true);
		const external = vi.spyOn(appStore.api, 'openExternal').mockResolvedValue(true);
		component = mount(ExportView, { target: document.body });
		expect(appStore.api.getExports).not.toHaveBeenCalled();
		await openExports();
		expect(document.body.textContent).toContain('Export full node');
		expect(document.body.textContent).not.toContain(ready.id);
		expect(document.querySelector('time')?.dateTime).toBe(ready.created_at);
		expect(document.querySelector('.manifest-body')).toBeNull();

		// Creating default export requests kind: 'node' and renders deploy hint in details.
		button('.export-action').click();
		await settle();
		expect(appStore.api.createExport).toHaveBeenCalledWith({ kind: 'node' });
		expect(document.body.textContent).toContain('Full node');
		button('[aria-expanded=false]').click();
		flushSync();
		expect(document.querySelector('.deploy-cmd')?.textContent).toContain('open-source-life serve --import open-source-life-node-exp-node-1.zip');
		expect(document.querySelector('.manifest-body')).not.toBeNull();

		const links = document.querySelectorAll<HTMLAnchorElement>('[download]');
		expect(links[1].getAttribute('href')).toBe(ready.download_url);
		links[1].click();
		await settle();
		expect(external).toHaveBeenCalledWith(ready.download_url);
	});

	it('imports a node bundle ZIP live and refreshes application state', async () => {
		component = mount(ExportView, { target: document.body });
		await openExports();
		const input = document.querySelector<HTMLInputElement>('input[type="file"]')!;
		const file = new File([new Uint8Array([80, 75, 5, 6])], 'node.zip', { type: 'application/zip' });
		Object.defineProperty(input, 'files', { value: [file], configurable: true });
		input.dispatchEvent(new Event('change', { bubbles: true }));
		await vi.waitFor(() => {
			expect(appStore.notify).toHaveBeenCalledWith(
				'Imported node bundle (5 items, 12 records, 3 wiki files, 1 collectors)',
				'success'
			);
		});
		expect(appStore.api.importBundle).toHaveBeenCalledWith(file);
		expect(appStore.refreshBootstrapQuietly).toHaveBeenCalled();
	});

	it('renders Mesh node status and Peer URL input inside Settings alongside Exports', async () => {
		appStore.bootstrap = {
			...FIXTURE_BOOTSTRAP,
			sync: { state: 'standalone', node_id: 'node-standalone', peers: 0, connected_peers: 0, op_count: 0, last_synced_at: null }
		};
		component = mount(NodesSettingsView, { target: document.body });
		await settle();
		expect(document.body.textContent).toContain('Standalone');
		expect(document.querySelector('[aria-label="Peer URL"]')).not.toBeNull();
		const exportDetails = Array.from(document.querySelectorAll('details')).find((d) =>
			d.textContent?.includes('Exports')
		)!;
		exportDetails.open = true;
		exportDetails.dispatchEvent(new Event('toggle'));
		await settle();
		expect(document.body.textContent).toContain('Export full node');
	});

	it('loads, saves, and clears contact email in Settings while preserving journal preferences', async () => {
		vi.spyOn(appStore.api, 'getPreferences').mockResolvedValue({
			journal: {
				revision: 'pref-journal-1',
				value: { author: 'Owner', measures: { study: { name: 'Study', unit: 's', summary: 'sum' } } }
			}
		});
		const submit = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-email',
			status: 'saved-locally',
			revision: 'pref-journal-2'
		});

		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const input = document.querySelector<HTMLInputElement>('[aria-label="Contact email"]')!;
		expect(input).not.toBeNull();
		expect(input.value).toBe('');

		input.value = 'me@example.com';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const form = input.closest('form')!;
		form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.notify).toHaveBeenCalledWith('Contact email saved', 'success');
		});

		expect(submit).toHaveBeenCalledWith(
			expect.objectContaining({
				kind: 'preferences.update',
				item_id: 'journal',
				base_revision: 'pref-journal-1',
				payload: {
					author: 'Owner',
					measures: { study: { name: 'Study', unit: 's', summary: 'sum' } },
					email: 'me@example.com'
				}
			})
		);

		vi.mocked(appStore.api.getPreferences).mockResolvedValue({
			journal: {
				revision: 'pref-journal-2',
				value: {
					author: 'Owner',
					measures: { study: { name: 'Study', unit: 's', summary: 'sum' } },
					email: 'me@example.com'
				}
			}
		});
		input.value = '';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.notify).toHaveBeenCalledWith('Contact email cleared', 'success');
		});

		expect(submit).toHaveBeenLastCalledWith(
			expect.objectContaining({
				kind: 'preferences.update',
				item_id: 'journal',
				base_revision: 'pref-journal-2',
				payload: {
					author: 'Owner',
					measures: { study: { name: 'Study', unit: 's', summary: 'sum' } }
				}
			})
		);
	});

	it('opens in Settings on demand, blocks an empty public data selection and creates a ZIP synchronously', async () => {
		appStore.preferences.hiddenColumns = FIXTURE_STREAMS.map((s) => s.id);
		component = mount(NodesSettingsView, { target: document.body });
		await settle();
		expect(appStore.api.getExports).not.toHaveBeenCalled();
		const exportDetails = Array.from(document.querySelectorAll('details')).find((d) =>
			d.textContent?.includes('Exports')
		)!;
		exportDetails.open = true;
		exportDetails.dispatchEvent(new Event('toggle'));
		await settle();
		switchToPublicData();
		expect(button('.export-action').disabled).toBe(true);
		button('.export-action').click();
		expect(appStore.api.createExport).not.toHaveBeenCalled();
		document.querySelectorAll<HTMLButtonElement>('[aria-label="Export range"] button')[1].click();
		button('.export-view .check-row input').click();
		flushSync();
		const pending = deferred<ExportJob>();
		vi.mocked(appStore.api.createExport).mockReturnValueOnce(pending.promise);
		button('.export-action').click();
		button('.export-action').click();
		flushSync();
		expect(appStore.api.createExport).toHaveBeenCalledTimes(1);
		expect(appStore.api.createExport).toHaveBeenCalledWith({
			kind: 'data',
			start: null,
			end: null,
			streams: undefined,
			formats: ['jsonl', 'csv'],
			include_history: false,
			scope: 'all'
		});
		expect(button('.export-action').disabled).toBe(true);
		pending.resolve(created);
		await settle();
		expect(button('.export-action').disabled).toBe(false);
		expect(document.querySelectorAll('[download]')).toHaveLength(2);
		expect(appStore.notify).toHaveBeenCalledWith('Export ready', 'success');
	});

	it('keeps content on refresh failure, retries in place and aborts on unmount', async () => {
		const read = vi.mocked(appStore.api.getExports)
			.mockResolvedValueOnce(page(ready))
			.mockRejectedValueOnce(new Error('Offline'))
			.mockImplementation(() => new Promise(() => {}));
		component = mount(ExportView, { target: document.body });
		await openExports();
		expect(read).toHaveBeenCalledTimes(1);
		appStore.refreshSignal++;
		await settle();
		expect(document.querySelector('[role=alert]')?.textContent).toContain('Offline');
		expect(document.querySelectorAll('.exp-card')).toHaveLength(1);
		button('[role=alert] button').click();
		await settle();
		expect(read).toHaveBeenCalledTimes(3);
		await unmount(component!);
		component = undefined;
		expect(read.mock.calls[2][2]?.aborted).toBe(true);
	});

	it('clears private work on logout and skips disabled exports entirely', async () => {
		const late = deferred<ExportJob>();
		vi.mocked(appStore.api.createExport).mockReturnValue(late.promise);
		appStore.preferences.hiddenColumns = FIXTURE_STREAMS.slice(1).map((s) => s.id);
		component = mount(ExportView, { target: document.body });
		await openExports();
		switchToPublicData();
		button('.export-action').click();
		await settle();
		expect(appStore.api.createExport).toHaveBeenCalledWith(
			expect.objectContaining({
				kind: 'data',
				streams: [FIXTURE_STREAMS[0].id],
				start: new Date(appStore.windowStartMs).toISOString(),
				end: new Date(appStore.windowEndMs).toISOString()
			})
		);
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		await settle();
		late.resolve(created);
		await settle();
		expect(document.querySelector('.export-action')).toBeNull();
		expect(document.querySelectorAll('[download]')).toHaveLength(1);
		expect(appStore.notify).not.toHaveBeenCalled();
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, exports: false } };
		await settle();
		expect(document.querySelector('.export-view')).toBeNull();
	});
});
