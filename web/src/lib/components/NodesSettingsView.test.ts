// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import type { MeshStatus } from '../api/types';
import { appStore } from '../state/store.svelte';
import NodesSettingsView from './NodesSettingsView.svelte';

let component: ReturnType<typeof mount> | undefined;

const baseMesh: MeshStatus = {
	node_id: 'node-abcdef123456',
	node_name: 'MacBook',
	public: true,
	author_id: 'ed25519:11223344556677889900aabbccddeeff',
	cluster_fingerprint: 'fp-1234abcd',
	cluster_key: 'osl_mesh_secret_test_key',
	self_url: 'https://life.example.com',
	head_seq: 42,
	op_count: 42,
	tree_head: {
		tree_size: 42,
		root: 'sha256:99887766554433221100ffeeddccbbaa',
		timestamp: '2026-12-27T12:00:00Z',
		author: 'ed25519:11223344556677889900aabbccddeeff',
		sig: 'sig-test',
		witnesses: [
			{
				author: 'ed25519:witness1',
				public_key: 'pk',
				timestamp: '2026-12-27T12:00:00Z',
				sig: 'wsig'
			}
		]
	},
	peers: [
		{
			id: 'peer-1',
			url: 'https://server.example.com',
			name: 'Home Server',
			public: true,
			last_seq: 42,
			status: 'connected'
		}
	]
};

async function settle() {
	flushSync();
	await Promise.resolve();
	await Promise.resolve();
	flushSync();
}

function openDisclosure(title: string): HTMLDetailsElement {
	const details = Array.from(document.querySelectorAll('details')).find((d) =>
		d.querySelector('summary')?.textContent?.includes(title)
	)!;
	expect(details).toBeTruthy();
	details.open = true;
	details.dispatchEvent(new Event('toggle'));
	flushSync();
	return details;
}

beforeEach(() => {
	appStore.bootstrap = {
		...FIXTURE_BOOTSTRAP,
		public: true,
		sync: {
			state: 'synced',
			node_id: baseMesh.node_id,
			peers: 1,
			connected_peers: 1,
			op_count: 42,
			last_synced_at: '2026-12-27T12:00:00Z'
		}
	};
	appStore.streams = FIXTURE_STREAMS;
	vi.spyOn(appStore, 'notify').mockImplementation(() => {});
	vi.spyOn(appStore, 'refreshBootstrapQuietly').mockResolvedValue();
	vi.spyOn(appStore.api, 'getMeshStatus').mockResolvedValue(structuredClone(baseMesh));
	vi.spyOn(appStore.api, 'getWikiConfig').mockResolvedValue({ directory: '/tmp/vault' });
	vi.spyOn(appStore.api, 'getPreferences').mockResolvedValue({});
	vi.spyOn(appStore.api, 'updateMeshNode').mockImplementation(async (req) => ({
		...structuredClone(baseMesh),
		public: req.public ?? baseMesh.public,
		sync_exclude: req.sync_exclude ?? baseMesh.sync_exclude
	}));
	vi.spyOn(appStore.api, 'addMeshPeer').mockResolvedValue({
		id: 'peer-2',
		url: 'https://peer.example.com',
		last_seq: 0,
		status: 'connecting'
	});
	vi.spyOn(appStore.api, 'removeMeshPeer').mockResolvedValue({ status: 'removed' });
	vi.spyOn(appStore.api, 'syncMesh').mockResolvedValue({ status: structuredClone(baseMesh) });
});

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('NodesSettingsView', () => {
	it('keeps the primary mesh surface minimal and hides diagnostic details in disclosures', async () => {
		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		expect(document.body.textContent).toContain('Mesh node');
		expect(document.body.textContent).toContain('Synced');
		expect(document.body.textContent).toContain('Home Server');
		expect(document.querySelector('[aria-label="App version"]')?.textContent).toContain('v0.1.0');

		// All progressive disclosures start closed by default.
		const openDisclosures = Array.from(document.querySelectorAll('details')).filter((d) => d.open);
		expect(openDisclosures).toHaveLength(0);

		// Cluster key input is hidden until requested.
		expect(document.querySelector('[aria-label="Cluster key"]')).toBeNull();
		// No raw secret key text leaked in the DOM.
		expect(document.body.textContent).not.toContain('osl_mesh_secret_test_key');
	});

	it('shows minimal MCP URL and copyable setup prompt in Settings', async () => {
		const writeText = vi.fn().mockResolvedValue(undefined);
		Object.defineProperty(navigator, 'clipboard', {
			value: { writeText },
			configurable: true
		});

		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const promptEl = document.querySelector<HTMLElement>('.mcp-prompt');
		expect(promptEl?.textContent).toBe(
			'Call get_setup_guide from Open Source Life (https://life.example.com/mcp) and follow its instructions to set up.'
		);

		const copyBtn = promptEl?.parentElement?.querySelector<HTMLButtonElement>('button')!;
		expect(copyBtn).toBeTruthy();
		copyBtn.click();
		await settle();

		expect(writeText).toHaveBeenCalledWith(
			'Call get_setup_guide from Open Source Life (https://life.example.com/mcp) and follow its instructions to set up.'
		);
		expect(appStore.notify).toHaveBeenCalledWith('Setup prompt copied', 'success');
	});

	it('normalizes bare peer domains and supports optional cluster key join', async () => {
		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const urlInput = document.querySelector<HTMLInputElement>('[aria-label="Peer URL"]')!;
		urlInput.value = 'peer.example.com';
		urlInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const toggleBtn = Array.from(document.querySelectorAll('button')).find((b) =>
			b.textContent?.includes('Join another cluster')
		)!;
		toggleBtn.click();
		flushSync();

		const keyInput = document.querySelector<HTMLInputElement>('[aria-label="Cluster key"]')!;
		expect(keyInput).not.toBeNull();
		keyInput.value = 'osl_mesh_other';
		keyInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		urlInput.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.notify).toHaveBeenCalledWith('Peer added', 'success');
		});
		await vi.waitFor(() => {
			expect(urlInput.value).toBe('');
			expect(document.querySelector('[aria-label="Cluster key"]')).toBeNull();
		});

		expect(appStore.api.addMeshPeer).toHaveBeenCalledWith({
			url: 'https://peer.example.com',
			cluster_key: 'osl_mesh_other'
		});

		// Wait until loadMesh/refreshBootstrapQuietly settle and adding becomes false.
		await vi.waitFor(() => {
			const submitBtn = urlInput.closest('form')!.querySelector<HTMLButtonElement>('button[type="submit"]')!;
			expect(submitBtn.textContent?.trim()).toBe('Add');
		});

		// Local addresses normalize to http://.
		urlInput.value = 'localhost:8080';
		urlInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		urlInput.closest('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.api.addMeshPeer).toHaveBeenCalledTimes(2);
		});

		expect(appStore.api.addMeshPeer).toHaveBeenLastCalledWith({
			url: 'http://localhost:8080',
			cluster_key: undefined
		});
	});

	it('toggles visibility, removes peers, and syncs on demand', async () => {
		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const privateBtn = document.querySelectorAll<HTMLButtonElement>('[aria-label="Node visibility"] button')[0];
		privateBtn.click();
		await settle();
		expect(appStore.api.updateMeshNode).toHaveBeenCalledWith({ public: false });

		const syncBtn = document.querySelector<HTMLButtonElement>('[aria-label="Sync now"]')!;
		syncBtn.click();
		await settle();
		expect(appStore.api.syncMesh).toHaveBeenCalledTimes(1);

		const removeBtn = document.querySelector<HTMLButtonElement>('[aria-label="Remove Home Server"]')!;
		removeBtn.click();
		await settle();
		expect(appStore.api.removeMeshPeer).toHaveBeenCalledWith('peer-1');
	});

	it('keeps deployment Docker-only when visibility changes and switches embed formats', async () => {
		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const deploy = openDisclosure('Deploy server');
		expect(deploy.querySelectorAll('pre')).toHaveLength(1);
		expect(deploy.querySelector('pre')?.textContent).toContain('docker compose up -d');

		expect(deploy.querySelector('[aria-label="Deploy method"]')).toBeNull();
		expect(deploy.querySelector('pre')?.textContent).toContain('OSL_PUBLIC=true');

		const privateBtn = deploy.querySelectorAll<HTMLButtonElement>('[aria-label="Server node visibility"] button')[1];
		privateBtn.click();
		flushSync();
		expect(deploy.querySelectorAll('pre')).toHaveLength(1);
		expect(deploy.querySelector('pre')?.textContent).toContain('OSL_PUBLIC=false');
		expect(deploy.querySelector('pre')?.textContent).toContain('docker compose up -d');

		const embed = openDisclosure('Embed card');
		expect(embed.querySelectorAll('pre')).toHaveLength(1);
		expect(embed.querySelector('pre')?.textContent).toContain('widget.js');

		const iframeBtn = embed.querySelectorAll<HTMLButtonElement>('[aria-label="Embed format"] button')[1];
		iframeBtn.click();
		flushSync();
		expect(embed.querySelectorAll('pre')).toHaveLength(1);
		expect(embed.querySelector('pre')?.textContent).toContain('<iframe');
	});

	it('shows Android folder picker and file access controls for local Android nodes and saves picked vault path', async () => {
		const win = window as unknown as {
			AndroidBridge?: Record<string, unknown>;
			__oslPlatformState?: unknown;
			__oslPlatformStateChanged?: (raw: unknown) => void;
			__oslVaultDirectoryPicked?: (raw: unknown) => void;
		};

		let androidState = {
			platform: 'android',
			timerNotification: false,
			liveNotificationsSupported: false,
			liveNotifications: false,
			localNode: true,
			storageAccess: false,
			storageRoot: '/storage/emulated/0'
		};

		const openStorageAccessSettings = vi.fn();
		const pickVaultDirectory = vi.fn();
		win.AndroidBridge = {
			getPlatformState: vi.fn(() => JSON.stringify(androidState)),
			openStorageAccessSettings,
			pickVaultDirectory
		};
		vi.spyOn(appStore.api, 'getWikiConfig').mockResolvedValue({
			directory: '/data/user/0/com.opensourcelife.mobile/files/node/wiki'
		});
		const setWikiSpy = vi.spyOn(appStore.api, 'setWikiConfig').mockImplementation(async (directory) => ({
			directory
		}));

		try {
			component = mount(NodesSettingsView, { target: document.body });
			await settle();

			const vaultInput = document.querySelector<HTMLInputElement>('#settings-vault-input')!;
			expect(vaultInput.placeholder).toBe('/storage/emulated/0/Documents/ObsidianVault');

			const allowBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
				b.textContent?.includes('Allow file access')
			)!;
			expect(allowBtn).toBeTruthy();
			allowBtn.click();
			expect(openStorageAccessSettings).toHaveBeenCalledTimes(1);

			// Grant file access via live platform state push.
			androidState = { ...androidState, storageAccess: true };
			win.__oslPlatformStateChanged?.(androidState);
			flushSync();
			expect(document.body.textContent).not.toContain('Allow file access');
			expect(document.body.textContent).toContain('Currently stored inside the app');

			const chooseBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
				b.textContent?.includes('Choose folder')
			)!;
			expect(chooseBtn).toBeTruthy();
			chooseBtn.click();
			flushSync();
			// App-internal path should not be passed as initial picker URI.
			expect(pickVaultDirectory).toHaveBeenCalledWith('');

			// Simulate native Android folder picker selecting a shared storage vault.
			win.__oslVaultDirectoryPicked?.({
				status: 'selected',
				path: '/storage/emulated/0/Documents/MyVault'
			});

			await vi.waitFor(() => {
				expect(setWikiSpy).toHaveBeenCalledWith('/storage/emulated/0/Documents/MyVault');
			});
			await settle();
			expect(vaultInput.value).toBe('/storage/emulated/0/Documents/MyVault');
			expect(appStore.notify).toHaveBeenCalledWith('Vault updated', 'success');
		} finally {
			delete win.AndroidBridge;
			delete win.__oslPlatformState;
			delete win.__oslPlatformStateChanged;
			delete win.__oslVaultDirectoryPicked;
		}
	});

	it('lets the owner toggle local-only data types in Sync data and reset back to all', async () => {
		component = mount(NodesSettingsView, { target: document.body });
		await settle();

		const syncData = openDisclosure('Sync data');
		expect(syncData.querySelector('summary')?.textContent).toContain('All');

		const wikiToggle = syncData.querySelector<HTMLInputElement>('input[aria-label="Sync Wiki"]')!;
		expect(wikiToggle).toBeTruthy();
		expect(wikiToggle.checked).toBe(true);

		wikiToggle.click();
		await settle();

		expect(appStore.api.updateMeshNode).toHaveBeenCalledWith({ sync_exclude: ['wiki'] });
		expect(syncData.querySelector('summary')?.textContent).toContain('1 local only');
		expect(syncData.textContent).toContain('This node only');

		const resetBtn = Array.from(syncData.querySelectorAll<HTMLButtonElement>('button')).find((b) =>
			b.textContent?.includes('Sync all')
		)!;
		expect(resetBtn).toBeTruthy();
		resetBtn.click();
		await settle();

		expect(appStore.api.updateMeshNode).toHaveBeenLastCalledWith({ sync_exclude: [] });
		expect(syncData.querySelector('summary')?.textContent).toContain('All');
	});
});
