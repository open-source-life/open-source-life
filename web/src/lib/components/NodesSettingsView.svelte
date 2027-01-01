<script lang="ts">
	import type { MeshPeer, MeshStatus, OpenAISettings, ProxySettings } from '../api/types';
	import { journalStore } from '../journal/store.svelte';
	import {
		openAndroidStorageAccess,
		pickAndroidVaultDirectory,
		readPlatformSettings,
		subscribePlatformSettings,
		type PlatformSettingsState
	} from '../platform/settings';
	import { formatExactTimestamp, syncStatusLabel } from '../registry/formatting';
	import { streamColor } from '../registry/stream';
	import { appStore } from '../state/store.svelte';
	import CopyChip from './CopyChip.svelte';
	import Disclosure from './Disclosure.svelte';
	import ExportView from './ExportView.svelte';
	import Icon from './Icon.svelte';
	import OwnerSignIn from './OwnerSignIn.svelte';
	import PlatformSettingsView from './PlatformSettingsView.svelte';
	import SegmentedControl from './SegmentedControl.svelte';
	import Skeleton from './Skeleton.svelte';
	import Switch from './Switch.svelte';

	let mesh = $state<MeshStatus | null>(null);
	let loading = $state(false);
	let syncing = $state(false);
	let updatingVisibility = $state(false);
	let updatingSyncPolicy = $state(false);
	let signingOut = $state(false);
	let error = $state('');
	let peerUrl = $state('');
	let joinKey = $state('');
	let showJoinKey = $state(false);
	let adding = $state(false);
	let copied = $state<'key' | 'deploy' | 'widget' | 'mcp' | ''>('');
	let deployDomain = $state('');
	let deployVisibility = $state<'public' | 'private'>('public');
	let embedFormat = $state<'script' | 'iframe'>('script');
	let syncDataOpen = $state(false);
	let syncQuery = $state('');
	let detailsOpen = $state(false);
	let deployOpen = $state(false);
	let embedOpen = $state(false);
	let previewHeight = $state(260);
	let vaultDir = $state('');
	let vaultDirInput = $state('');
	let savingVault = $state(false);
	let pickingVault = $state(false);
	let vaultError = $state('');
	let platformState = $state<PlatformSettingsState | null>(readPlatformSettings());
	let contactEmail = $state('');
	let contactEmailInput = $state('');
	let journalPrefRevision = $state('');
	let journalPrefValue = $state<Record<string, unknown>>({});
	let savingEmail = $state(false);
	let emailError = $state('');
	let openai = $state<OpenAISettings | null>(null);
	let openaiKeyInput = $state('');
	let openaiBaseUrlInput = $state('');
	let openaiEndpointOpen = $state(false);
	let savingOpenai = $state(false);
	let reindexingOpenai = $state(false);
	let openaiError = $state('');
	let proxy = $state<ProxySettings | null>(null);
	let proxyUrlInput = $state('');
	let savingProxy = $state(false);
	let proxyError = $state('');

	let boot = $derived(appStore.bootstrap);
	let appVersion = $derived(boot?.version?.trim() || '');
	let liveSyncState = $derived.by(() => {
		if (!mesh) return boot?.sync.state;
		const total = mesh.peers.length;
		if (total === 0) return 'standalone';
		const connected = mesh.peers.filter((p) => p.status === 'connected').length;
		if (connected === total) return 'synced';
		const active = mesh.peers.filter((p) => p.status === 'syncing' || p.status === 'connecting').length;
		if (connected > 0 || active > 0) return 'syncing';
		if (mesh.peers.some((p) => p.status === 'error')) return 'error';
		return 'offline';
	});
	let syncInfo = $derived(
		liveSyncState ? syncStatusLabel(liveSyncState) : { label: 'Loading', tone: 'muted' as const }
	);
	let isPublic = $derived(mesh?.public ?? boot?.public ?? true);
	let vaultDirty = $derived(Boolean(vaultDirInput.trim()) && vaultDirInput.trim() !== vaultDir);
	let isAndroidLocalNode = $derived(
		platformState?.platform === 'android' && platformState.localNode
	);
	let androidStorageAccess = $derived(
		platformState?.platform === 'android' ? platformState.storageAccess : true
	);
	let androidStorageRoot = $derived(
		platformState?.platform === 'android' ? platformState.storageRoot || '/storage/emulated/0' : ''
	);
	let vaultPlaceholder = $derived(
		isAndroidLocalNode
			? `${androidStorageRoot}/Documents/ObsidianVault`
			: '~/Documents/ObsidianVault'
	);
	let vaultInsideAndroidApp = $derived(
		isAndroidLocalNode &&
			Boolean(vaultDir) &&
			(vaultDir.startsWith('/data/user/') || vaultDir.startsWith('/data/data/'))
	);
	let emailDirty = $derived(contactEmailInput.trim() !== contactEmail);
	let openaiActive = $derived(Boolean(openai?.configured && openai?.enabled));
	let openaiDirty = $derived(
		Boolean(openaiKeyInput.trim()) ||
			(openai !== null &&
				(openaiBaseUrlInput.trim() || 'https://api.openai.com/v1') !== openai.base_url)
	);
	let proxyActive = $derived(Boolean(proxy?.configured && proxy?.enabled));
	let proxyDirty = $derived(Boolean(proxyUrlInput.trim()));

	let nodeId = $derived(boot?.sync.node_id || boot?.device_id || '');
	let nodeShortId = $derived(nodeId ? nodeId.slice(0, 8) : '');
	let peerTotal = $derived(mesh ? mesh.peers.length : (boot?.sync.peers ?? 0));
	let peerConnected = $derived(
		mesh
			? mesh.peers.filter((p) => p.status === 'connected').length
			: (boot?.sync.connected_peers ?? 0)
	);
	let peerActive = $derived(
		mesh ? mesh.peers.filter((p) => p.status === 'syncing' || p.status === 'connecting').length : 0
	);
	let opCount = $derived(mesh?.op_count ?? boot?.sync.op_count ?? 0);

	type SyncScopeItem = {
		id: string;
		label: string;
		color?: string;
		icon?: 'book-open' | 'code' | 'sliders';
	};

	const WORKSPACE_SYNC_SCOPES: SyncScopeItem[] = [
		{ id: 'wiki', label: 'Wiki', icon: 'book-open' },
		{ id: 'collectors', label: 'Collectors', icon: 'code' },
		{ id: 'preferences', label: 'Preferences', icon: 'sliders' }
	];

	let excludedScopes = $derived(new Set(mesh?.sync_exclude ?? []));
	let localOnlyCount = $derived(excludedScopes.size);

	let syncScopeItems = $derived.by<SyncScopeItem[]>(() => {
		const items: SyncScopeItem[] = [];
		const seen = new Set<string>();
		const streams = appStore.streams
			.filter((s) => s.origin !== 'derived')
			.sort((a, b) => {
				if (a.origin !== b.origin) return a.origin === 'authored' ? -1 : 1;
				return a.label.localeCompare(b.label);
			});
		for (const s of streams) {
			if (seen.has(s.id)) continue;
			seen.add(s.id);
			items.push({ id: s.id, label: s.label, color: streamColor(s) });
		}
		for (const ws of WORKSPACE_SYNC_SCOPES) {
			if (seen.has(ws.id)) continue;
			seen.add(ws.id);
			items.push(ws);
		}
		for (const id of mesh?.sync_exclude ?? []) {
			if (seen.has(id)) continue;
			seen.add(id);
			items.push({ id, label: id });
		}
		return items;
	});

	let filteredSyncItems = $derived.by(() => {
		const q = syncQuery.trim().toLowerCase();
		if (!q) return syncScopeItems;
		return syncScopeItems.filter(
			(item) => item.label.toLowerCase().includes(q) || item.id.toLowerCase().includes(q)
		);
	});

	let nodeSummary = $derived.by(() => {
		const parts: string[] = [];
		if (mesh?.node_name) parts.push(mesh.node_name);
		if (peerTotal > 0) {
			if (peerConnected === 0 && peerActive > 0) {
				parts.push(`${peerActive}/${peerTotal} syncing`);
			} else {
				parts.push(`${peerConnected}/${peerTotal} ${peerTotal === 1 ? 'peer' : 'peers'}`);
			}
		} else {
			parts.push('This device only');
		}
		return parts.join(' · ');
	});

	let heroIconName = $derived.by<'cloud' | 'refresh' | 'alert' | 'laptop'>(() => {
		if (syncing || liveSyncState === 'syncing') return 'refresh';
		if (syncInfo.tone === 'conflict') return 'alert';
		if (peerTotal === 0) return 'laptop';
		return 'cloud';
	});

	function isLoopbackOrigin(raw: string): boolean {
		try {
			const host = new URL(raw).hostname;
			return host === 'localhost' || host === '127.0.0.1' || host === '::1';
		} catch {
			return true;
		}
	}

	function cleanDomain(raw: string): string {
		return (
			raw
				.trim()
				.replace(/^https?:\/\//i, '')
				.replace(/\/.*$/, '')
				.trim() || 'life.example.com'
		);
	}

	function normalizePeerInput(raw: string): string {
		const trimmed = raw.trim();
		if (!trimmed) return '';
		if (/^https?:\/\//i.test(trimmed)) return trimmed;
		const localHost = /^(localhost|127\.0\.0\.1|\[::1\]|10\.|192\.168\.|172\.(1[6-9]|2\d|3[0-1])\.)/i.test(trimmed);
		return `${localHost ? 'http' : 'https'}://${trimmed}`;
	}

	function formatPeerHost(rawUrl: string): string {
		try {
			const parsed = new URL(rawUrl);
			const path = parsed.pathname === '/' ? '' : parsed.pathname.replace(/\/+$/, '');
			return `${parsed.host}${path}`;
		} catch {
			return rawUrl;
		}
	}

	function peerTone(status: string): 'success' | 'danger' | 'accent' | 'muted' {
		if (status === 'connected') return 'success';
		if (status === 'offline' || status === 'error') return 'danger';
		if (status === 'connecting' || status === 'syncing') return 'accent';
		return 'muted';
	}

	function peerSubtitle(peer: MeshPeer): string {
		const parts: string[] = [];
		if (peer.status) {
			parts.push(peer.status.charAt(0).toUpperCase() + peer.status.slice(1));
		}
		if (peer.public !== undefined) {
			parts.push(peer.public ? 'Public' : 'Private');
		}
		const host = formatPeerHost(peer.url);
		if (peer.name && peer.name !== host) {
			parts.push(host);
		}
		return parts.join(' · ');
	}

	let peerHint = $derived.by(() => {
		const self = mesh?.self_url || (typeof window !== 'undefined' ? window.location.origin : '');
		return self && !isLoopbackOrigin(self) ? self : '';
	});

	let mcpEndpoint = $derived.by(() => {
		const browserOrigin = typeof window !== 'undefined' && window.location?.origin ? window.location.origin : '';
		const origin =
			peerHint ||
			(browserOrigin && !isLoopbackOrigin(browserOrigin) ? browserOrigin : '') ||
			browserOrigin ||
			mesh?.self_url ||
			'http://127.0.0.1:8080';
		return `${origin.replace(/\/+$/, '')}/mcp`;
	});
	let mcpSetupPrompt = $derived(
		`Call get_setup_guide from Open Source Life (${mcpEndpoint}) and follow its instructions to set up.`
	);

	let widgetOrigin = $derived.by(() => {
		if (peerHint) return peerHint.replace(/\/+$/, '');
		if (deployDomain.trim()) return `https://${cleanDomain(deployDomain)}`;
		if (typeof window !== 'undefined' && !isLoopbackOrigin(window.location.origin)) {
			return window.location.origin.replace(/\/+$/, '');
		}
		return 'https://life.example.com';
	});

	let widgetHost = $derived.by(() => {
		try {
			return new URL(widgetOrigin).hostname;
		} catch {
			return 'life.example.com';
		}
	});

	let widgetScriptSnippet = $derived(
		`<a href="${widgetOrigin}/" data-osl-widget="${widgetOrigin}/">${widgetHost} — Open Source Life</a>\n<script async src="${widgetOrigin}/widget.js"><\/script>`
	);

	let widgetIframeSnippet = $derived(
		`<iframe src="${widgetOrigin}/widget" title="${widgetHost} — Open Source Life" loading="lazy" style="width:100%;max-width:560px;height:${previewHeight}px;border:0;border-radius:28px;color-scheme:light dark"></iframe>`
	);

	let activeWidgetSnippet = $derived(embedFormat === 'script' ? widgetScriptSnippet : widgetIframeSnippet);

	$effect(() => {
		const initial = readPlatformSettings();
		if (initial) platformState = initial;
		return subscribePlatformSettings((next) => {
			platformState = next;
		});
	});

	$effect(() => {
		if (!embedOpen || typeof window === 'undefined') return;
		const onMessage = (event: MessageEvent) => {
			if (event.origin !== window.location.origin) return;
			const data = event.data as { type?: string; height?: number } | null;
			if (data?.type === 'osl-widget:resize' && typeof data.height === 'number' && data.height > 80 && data.height < 1200) {
				previewHeight = Math.ceil(data.height);
			}
		};
		window.addEventListener('message', onMessage);
		return () => window.removeEventListener('message', onMessage);
	});

	let dockerCommand = $derived.by(() => {
		const domain = cleanDomain(deployDomain);
		const key = mesh?.cluster_key || '<CLUSTER_KEY>';
		const parts = [
			`OSL_DOMAIN="${domain}"`,
			`OSL_PUBLIC=${deployVisibility === 'public' ? 'true' : 'false'}`,
			`OSL_CLUSTER_KEY="${key}"`
		];
		if (peerHint) parts.push(`OSL_PEERS="${peerHint}"`);
		return `${parts.join(' ')} docker compose up -d`;
	});

	async function loadMesh() {
		if (!appStore.isOwner) {
			mesh = null;
			return;
		}
		loading = true;
		error = '';
		try {
			mesh = await appStore.api.getMeshStatus();
		} catch (e) {
			error = appStore.describeError(e);
		} finally {
			loading = false;
		}
	}

	async function loadVaultConfig() {
		if (!appStore.isOwner) {
			vaultDir = '';
			vaultDirInput = '';
			return;
		}
		try {
			const res = await appStore.api.getWikiConfig();
			vaultDir = res.directory || '';
			vaultDirInput = vaultDir;
			vaultError = '';
		} catch {
			// Wiki store optional on nodes without it.
		}
	}

	async function saveVaultDirectory(nextPath: string) {
		const next = nextPath.trim();
		if (!next || savingVault) return;
		savingVault = true;
		vaultError = '';
		try {
			const res = await appStore.api.setWikiConfig(next);
			vaultDir = res.directory;
			vaultDirInput = res.directory;
			appStore.refreshSignal++;
			appStore.notify('Vault updated', 'success');
		} catch (err) {
			vaultError = appStore.describeError(err);
		} finally {
			savingVault = false;
		}
	}

	async function handleSaveVault(e: Event) {
		e.preventDefault();
		await saveVaultDirectory(vaultDirInput);
	}

	async function handlePickAndroidVault() {
		if (pickingVault || savingVault) return;
		pickingVault = true;
		vaultError = '';
		try {
			const current = vaultInsideAndroidApp ? '' : vaultDirInput.trim() || vaultDir;
			const result = await pickAndroidVaultDirectory(current);
			if (result.status === 'selected') {
				vaultDirInput = result.path;
				await saveVaultDirectory(result.path);
			} else if (result.status === 'permission_denied') {
				vaultError = 'Allow All files access in Android settings to choose a vault folder on device storage.';
			} else if (result.status === 'error') {
				vaultError = result.error;
			}
		} finally {
			pickingVault = false;
		}
	}

	function extractJournalPref(prefs: Record<string, unknown> | undefined): {
		revision: string;
		value: Record<string, unknown>;
		email: string;
	} {
		const raw = prefs?.journal;
		const entry = raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, unknown>) : {};
		const revision = typeof entry.revision === 'string' ? entry.revision : '';
		const value =
			entry.value && typeof entry.value === 'object' && !Array.isArray(entry.value)
				? (entry.value as Record<string, unknown>)
				: {};
		const email = typeof value.email === 'string' ? value.email.trim() : '';
		return { revision, value, email };
	}

	async function loadContactEmail() {
		if (!appStore.isOwner) {
			contactEmail = '';
			contactEmailInput = '';
			journalPrefRevision = '';
			journalPrefValue = {};
			return;
		}
		try {
			const prefs = await appStore.api.getPreferences();
			const extracted = extractJournalPref(prefs);
			journalPrefRevision = extracted.revision;
			journalPrefValue = extracted.value;
			contactEmail = extracted.email;
			contactEmailInput = extracted.email;
			emailError = '';
		} catch {
			// Preferences remain optional when offline.
		}
	}

	async function handleSaveEmail(e: Event) {
		e.preventDefault();
		if (savingEmail) return;
		const next = contactEmailInput.trim();
		if (next && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(next)) {
			emailError = 'Enter a valid email address.';
			return;
		}
		savingEmail = true;
		emailError = '';
		try {
			let baseRevision = journalPrefRevision;
			let baseValue = journalPrefValue;
			try {
				const latest = extractJournalPref(await appStore.api.getPreferences());
				baseRevision = latest.revision;
				baseValue = latest.value;
			} catch {
				// Use cached preference snapshot if refresh fails.
			}
			const nextPayload: Record<string, unknown> = { ...baseValue };
			if (next) nextPayload.email = next;
			else delete nextPayload.email;

			const res = await appStore.submitOperation({
				kind: 'preferences.update',
				item_id: 'journal',
				base_revision: baseRevision,
				silent: true,
				payload: nextPayload
			});
			if (res.revision) journalPrefRevision = res.revision;
			journalPrefValue = nextPayload;
			contactEmail = next;
			contactEmailInput = next;
			if (journalStore.parsed) void journalStore.load(true);
			appStore.notify(next ? 'Contact email saved' : 'Contact email cleared', 'success');
		} catch (err) {
			emailError = appStore.describeError(err);
		} finally {
			savingEmail = false;
		}
	}

	async function loadOpenAI() {
		if (!appStore.isOwner) return;
		openaiError = '';
		try {
			const st = await appStore.api.getOpenAISettings();
			openai = st;
			openaiBaseUrlInput = st.base_url === 'https://api.openai.com/v1' ? '' : (st.base_url || '');
		} catch (err) {
			openaiError = appStore.describeError(err);
		}
	}

	async function handleSaveOpenAI(e?: Event) {
		e?.preventDefault();
		if (savingOpenai) return;
		savingOpenai = true;
		openaiError = '';
		try {
			const trimmedKey = openaiKeyInput.trim();
			const st = await appStore.api.updateOpenAISettings({
				api_key: trimmedKey || undefined,
				base_url: openaiBaseUrlInput.trim()
			});
			openai = st;
			openaiKeyInput = '';
			openaiBaseUrlInput = st.base_url === 'https://api.openai.com/v1' ? '' : st.base_url;
			appStore.notify('OpenAI settings saved', 'success');
		} catch (err) {
			openaiError = appStore.describeError(err);
		} finally {
			savingOpenai = false;
		}
	}

	async function handleToggleOpenAI(nextEnabled: boolean) {
		if (savingOpenai || !openai || openai.enabled === nextEnabled) return;
		savingOpenai = true;
		openaiError = '';
		try {
			openai = await appStore.api.updateOpenAISettings({ enabled: nextEnabled });
		} catch (err) {
			openaiError = appStore.describeError(err);
		} finally {
			savingOpenai = false;
		}
	}

	async function handleClearOpenAIKey() {
		if (savingOpenai) return;
		savingOpenai = true;
		openaiError = '';
		try {
			openai = await appStore.api.updateOpenAISettings({ clear_api_key: true });
			openaiKeyInput = '';
			appStore.notify('API key removed', 'success');
		} catch (err) {
			openaiError = appStore.describeError(err);
		} finally {
			savingOpenai = false;
		}
	}

	async function handleReindexOpenAI() {
		if (reindexingOpenai) return;
		reindexingOpenai = true;
		openaiError = '';
		try {
			openai = await appStore.api.reindexOpenAIEmbeddings(false);
		} catch (err) {
			openaiError = appStore.describeError(err);
		} finally {
			reindexingOpenai = false;
		}
	}

	$effect(() => {
		if (!appStore.isOwner || !openai?.indexing) return;
		const timer = setInterval(() => {
			void loadOpenAI();
		}, 2000);
		return () => clearInterval(timer);
	});

	let hasPendingPeer = $derived(
		Boolean(mesh?.peers.some((p) => p.status === 'connecting' || p.status === 'syncing'))
	);

	$effect(() => {
		if (!appStore.isOwner || !hasPendingPeer) return;
		const timer = setInterval(() => {
			void (async () => {
				try {
					mesh = await appStore.api.getMeshStatus();
					await appStore.refreshBootstrapQuietly();
				} catch {
					// Keep current mesh snapshot until the next poll.
				}
			})();
		}, 2000);
		return () => clearInterval(timer);
	});

	async function loadProxy() {
		if (!appStore.isOwner) return;
		proxyError = '';
		try {
			proxy = await appStore.api.getProxySettings();
		} catch (err) {
			proxyError = appStore.describeError(err);
		}
	}

	async function handleSaveProxy(e?: Event) {
		e?.preventDefault();
		const trimmed = proxyUrlInput.trim();
		if (savingProxy || !trimmed) return;
		savingProxy = true;
		proxyError = '';
		try {
			proxy = await appStore.api.updateProxySettings({ proxy_url: trimmed });
			proxyUrlInput = '';
			appStore.notify('Proxy saved', 'success');
		} catch (err) {
			proxyError = appStore.describeError(err);
		} finally {
			savingProxy = false;
		}
	}

	async function handleToggleProxy(nextEnabled: boolean) {
		if (savingProxy || !proxy || proxy.enabled === nextEnabled) return;
		savingProxy = true;
		proxyError = '';
		try {
			proxy = await appStore.api.updateProxySettings({ enabled: nextEnabled });
		} catch (err) {
			proxyError = appStore.describeError(err);
		} finally {
			savingProxy = false;
		}
	}

	async function handleClearProxy() {
		if (savingProxy) return;
		savingProxy = true;
		proxyError = '';
		try {
			proxy = await appStore.api.updateProxySettings({ clear_proxy: true });
			proxyUrlInput = '';
			appStore.notify('Proxy removed', 'success');
		} catch (err) {
			proxyError = appStore.describeError(err);
		} finally {
			savingProxy = false;
		}
	}

	$effect(() => {
		if (appStore.isOwner) {
			mesh = null;
			error = '';
			peerUrl = '';
			joinKey = '';
			showJoinKey = false;
			syncQuery = '';
			vaultDir = '';
			vaultDirInput = '';
			vaultError = '';
			contactEmail = '';
			contactEmailInput = '';
			journalPrefRevision = '';
			journalPrefValue = {};
			emailError = '';
			openai = null;
			openaiKeyInput = '';
			openaiError = '';
			proxy = null;
			proxyUrlInput = '';
			proxyError = '';
			void loadMesh();
			void loadVaultConfig();
			void loadContactEmail();
			void loadOpenAI();
			void loadProxy();
		} else {
			mesh = null;
			vaultDir = '';
			vaultDirInput = '';
			contactEmail = '';
			contactEmailInput = '';
			journalPrefRevision = '';
			journalPrefValue = {};
			openai = null;
			openaiKeyInput = '';
			proxy = null;
			proxyUrlInput = '';
		}
	});

	async function copyText(kind: 'key' | 'deploy' | 'widget' | 'mcp', value: string, message: string) {
		try {
			await navigator.clipboard?.writeText(value);
			copied = kind;
			appStore.notify(message, 'success');
			setTimeout(() => {
				if (copied === kind) copied = '';
			}, 2000);
		} catch {
			appStore.notify('Copy failed', 'error');
		}
	}

	async function handleSetVisibility(nextPublic: boolean) {
		if (updatingVisibility || nextPublic === isPublic) return;
		updatingVisibility = true;
		error = '';
		try {
			mesh = await appStore.api.updateMeshNode({ public: nextPublic });
			await appStore.refreshBootstrapQuietly();
			appStore.notify(nextPublic ? 'Node is now public' : 'Node is now private', 'success');
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			updatingVisibility = false;
		}
	}

	async function saveSyncExclude(nextExclude: string[]) {
		if (updatingSyncPolicy) return;
		updatingSyncPolicy = true;
		error = '';
		try {
			mesh = await appStore.api.updateMeshNode({ sync_exclude: nextExclude });
			void appStore.refreshBootstrapQuietly();
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			updatingSyncPolicy = false;
		}
	}

	async function handleToggleSyncScope(scopeId: string, synced: boolean) {
		const next = new Set(mesh?.sync_exclude ?? []);
		if (synced) next.delete(scopeId);
		else next.add(scopeId);
		await saveSyncExclude([...next].sort());
	}

	async function handleResetSyncPolicy() {
		if (localOnlyCount === 0) return;
		await saveSyncExclude([]);
		if (!error) appStore.notify('Syncing all data', 'success');
	}

	async function handleSignOut() {
		if (signingOut) return;
		signingOut = true;
		try {
			await appStore.signOut();
			mesh = null;
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			signingOut = false;
		}
	}

	async function handleAddPeer(e: Event) {
		e.preventDefault();
		const url = normalizePeerInput(peerUrl);
		if (!url || adding) return;
		adding = true;
		error = '';
		try {
			await appStore.api.addMeshPeer({
				url,
				cluster_key: joinKey.trim() || undefined
			});
			peerUrl = '';
			joinKey = '';
			showJoinKey = false;
			syncQuery = '';
			appStore.notify('Peer added', 'success');
			await Promise.all([loadMesh(), appStore.refreshBootstrapQuietly()]);
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			adding = false;
		}
	}

	async function handleRemovePeer(id: string) {
		try {
			await appStore.api.removeMeshPeer(id);
			appStore.notify('Peer removed', 'success');
			await Promise.all([loadMesh(), appStore.refreshBootstrapQuietly()]);
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		}
	}

	async function handleSyncNow() {
		if (syncing) return;
		syncing = true;
		try {
			const res = await appStore.api.syncMesh();
			mesh = res.status ? { ...(mesh ?? res.status), ...res.status } : mesh;
			await appStore.refreshBootstrapQuietly();
			appStore.notify(res.warning ? `Sync warning: ${res.warning}` : 'Mesh synced', res.warning ? 'warning' : 'success');
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			syncing = false;
		}
	}
</script>

<div class="settings-view">
	<section class="surface-card node-card">
		<div class="node-hero">
			<div
				class="node-icon"
				class:tone-success={syncInfo.tone === 'synced'}
				class:tone-accent={syncing || syncInfo.tone === 'local'}
				class:tone-danger={syncInfo.tone === 'conflict'}
				aria-hidden="true"
			>
				<span class:is-spinning={syncing || liveSyncState === 'syncing'}>
					<Icon name={heroIconName} size={20} />
				</span>
			</div>

			<div class="node-heading">
				<div class="node-title-row">
					<h2>Mesh node</h2>
					<span
						class="pill"
						class:pill-success={!syncing && syncInfo.tone === 'synced'}
						class:pill-accent={syncing || syncInfo.tone === 'local'}
						class:pill-danger={!syncing && syncInfo.tone === 'conflict'}
					>{syncing ? 'Syncing' : syncInfo.label}</span>
				</div>
				{#if boot}
					<p class="node-subtitle tabular">{nodeSummary}</p>
				{/if}
			</div>

			{#if appStore.isOwner}
				<button
					type="button"
					class="btn btn-subtle btn-sm sync-btn"
					disabled={syncing}
					aria-label="Sync now"
					title="Sync now"
					onclick={handleSyncNow}
				>
					<span class="btn-icon-wrap" class:is-spinning={syncing}>
						<Icon name="refresh" size={15} />
					</span>
					<span class="sync-label">{syncing ? 'Syncing' : 'Sync'}</span>
				</button>
			{/if}
		</div>

		{#if appStore.isOwner}
			<div class="control-block">
				<div class="block-head">
					<span class="section-label">Access</span>
				</div>
				<SegmentedControl
					label="Node visibility"
					items={[
						{ value: 'private', label: 'Private', icon: 'lock' },
						{ value: 'public', label: 'Public', icon: 'globe' }
					]}
					value={isPublic ? 'public' : 'private'}
					onchange={(val) => void handleSetVisibility(val === 'public')}
				/>
				<p class="hint-text">
					{#if isPublic}
						Hypotheses are public. Everything else stays private.{#if appStore.isLocalMode}{' '}Localhost only.{/if}
					{:else}
						Private to you and peers.
					{/if}
				</p>
			</div>

			{#if error}
				<div class="notice-error" role="alert">{error}</div>
			{/if}

			{#if loading && !mesh}
				<Skeleton variant="rows" count={2} label="Loading mesh peers" />
			{:else if mesh}
				<div class="control-block">
					<div class="block-head">
						<span class="section-label">Peers</span>
						{#if peerTotal > 0}
							<span class="block-count tabular">{peerConnected}/{peerTotal}</span>
						{/if}
					</div>

					{#if mesh.peers.length > 0}
						<ul class="list-reset m3-group-list">
							{#each mesh.peers as peer (peer.id)}
								{@const tone = peerTone(peer.status)}
								{@const displayLabel = peer.name || formatPeerHost(peer.url)}
								<li class="m3-group-item peer-row">
									<span
										class="status-dot"
										class:dot-success={tone === 'success'}
										class:dot-danger={tone === 'danger'}
										class:dot-accent={tone === 'accent'}
										class:dot-muted={tone === 'muted'}
										class:is-pulsing={tone === 'accent'}
										aria-hidden="true"
									></span>
									<div class="peer-meta">
										<span class="peer-name" title={peer.url}>{displayLabel}</span>
										{#if peer.last_error}
											<span class="peer-sub is-error">{peer.last_error}</span>
										{:else}
											<span class="peer-sub">{peerSubtitle(peer)}</span>
										{/if}
									</div>
									<button
										type="button"
										class="btn btn-icon btn-sm peer-remove"
										aria-label={`Remove ${peer.name || peer.url}`}
										title="Remove peer"
										onclick={() => handleRemovePeer(peer.id)}
									>
										<Icon name="x" size={16} />
									</button>
								</li>
							{/each}
						</ul>
					{/if}

					<form class="peer-form" onsubmit={handleAddPeer}>
						<div class="control-row">
							<input
								class="input"
								type="text"
								inputmode="url"
								autocapitalize="off"
								autocomplete="off"
								spellcheck="false"
								aria-label="Peer URL"
								placeholder="Add peer (life.example.com)"
								bind:value={peerUrl}
								required
							/>
							<button type="submit" class="btn btn-primary" disabled={adding || !peerUrl.trim()}>
								{adding ? 'Adding…' : 'Add'}
							</button>
						</div>

						{#if showJoinKey}
							<div class="key-field-wrap">
								<input
									class="input mono"
									type="password"
									aria-label="Cluster key"
									placeholder="osl_mesh_..."
									bind:value={joinKey}
								/>
								<button
									type="button"
									class="text-toggle"
									onclick={() => {
										showJoinKey = false;
										joinKey = '';
									}}
								>
									Hide cluster key
								</button>
							</div>
						{:else}
							<button type="button" class="text-toggle" onclick={() => (showJoinKey = true)}>
								<Icon name="lock" size={13} />
								<span>Join another cluster with a key</span>
							</button>
						{/if}
					</form>
				</div>

				<div class="m3-group-list disclosure-stack">
					<Disclosure
						title="Sync data"
						variant="inline"
						status={localOnlyCount > 0 ? `${localOnlyCount} local only` : 'All'}
						statusTone={localOnlyCount > 0 ? 'accent' : 'neutral'}
						bind:open={syncDataOpen}
					>
						{#if syncDataOpen}
							<div class="disclosure-content">
								<div class="block-head">
									<p class="hint-text">Turn off anything that should stay on this node only.</p>
									{#if localOnlyCount > 0}
										<button
											type="button"
											class="btn btn-subtle btn-sm"
											disabled={updatingSyncPolicy}
											onclick={() => void handleResetSyncPolicy()}
										>
											Sync all
										</button>
									{/if}
								</div>

								{#if syncScopeItems.length > 8}
									<div class="search-field">
										<Icon name="search" size={14} />
										<input
											type="search"
											placeholder="Find data type"
											aria-label="Filter sync data types"
											bind:value={syncQuery}
										/>
									</div>
								{/if}

								<ul class="list-reset list-box">
									{#each filteredSyncItems as item (item.id)}
										{@const synced = !excludedScopes.has(item.id)}
										<li class="sync-scope-row">
											<Switch
												checked={synced}
												disabled={updatingSyncPolicy}
												ariaLabel={`Sync ${item.label}`}
												onchange={(next) => void handleToggleSyncScope(item.id, next)}
												class="sync-scope-switch"
											>
												{#snippet leading()}
													{#if item.color}
														<span class="scope-dot" style:background={item.color} aria-hidden="true"></span>
													{:else if item.icon}
														<span class="scope-icon" aria-hidden="true">
															<Icon name={item.icon} size={15} />
														</span>
													{/if}
													<span class="scope-copy">
														<span class="scope-label">{item.label}</span>
														{#if !synced}
															<span class="scope-note">This node only</span>
														{/if}
													</span>
												{/snippet}
											</Switch>
										</li>
									{:else}
										<li class="empty-state"><span role="status">No matching data types</span></li>
									{/each}
								</ul>
							</div>
						{/if}
					</Disclosure>

					<Disclosure
						title="Node details"
						variant="inline"
						status={opCount > 0 ? `${opCount} ${opCount === 1 ? 'op' : 'ops'}` : nodeShortId}
						bind:open={detailsOpen}
					>
						{#if detailsOpen}
						<div class="disclosure-content">
							<div class="detail-list">
								{#if nodeId}
									<div class="detail-row">
										<span class="detail-label">Node</span>
										<CopyChip
											text={nodeId}
											label={mesh.node_name ? `${mesh.node_name} · ${nodeShortId}` : nodeShortId}
											title={`Copy node ID (${nodeId})`}
											successMessage="Node ID copied"
											surface="control"
											compact
										/>
									</div>
								{/if}
								<div class="detail-row">
									<span class="detail-label">Operations</span>
									<span class="detail-value tabular">{opCount}</span>
								</div>
								{#if boot?.sync.last_synced_at}
									<div class="detail-row">
										<span class="detail-label">Last synced</span>
										<span class="detail-value tabular">{formatExactTimestamp(boot.sync.last_synced_at)}</span>
									</div>
								{/if}
								{#if mesh.author_id}
									<div class="detail-row">
										<span class="detail-label">Identity</span>
										<CopyChip
											text={mesh.author_id}
											label={`${mesh.author_id.slice(0, 20)}…`}
											title={`Copy identity (${mesh.author_id})`}
											successMessage="Identity copied"
											surface="control"
											compact
										/>
									</div>
								{/if}
								{#if mesh.tree_head}
									<div class="detail-row">
										<span class="detail-label">Merkle head</span>
										<div class="detail-stack">
											<CopyChip
												text={mesh.tree_head.root}
												label={`${mesh.tree_head.root.slice(0, 20)}…`}
												title={`Copy Merkle root (${mesh.tree_head.root})`}
												successMessage="Merkle root copied"
												surface="control"
												compact
											/>
											<span class="detail-caption tabular">
												{mesh.tree_head.tree_size} {mesh.tree_head.tree_size === 1 ? 'entry' : 'entries'}{#if mesh.tree_head.witnesses?.length}{' · '}{mesh.tree_head.witnesses.length} {mesh.tree_head.witnesses.length === 1 ? 'witness' : 'witnesses'}{/if}
											</span>
										</div>
									</div>
								{/if}
								{#if mesh.cluster_key}
									<div class="detail-row">
										<span class="detail-label">Cluster key</span>
										<CopyChip
											text={mesh.cluster_key}
											label={mesh.cluster_fingerprint || 'Copy key'}
											title="Copy secret cluster key"
											successMessage="Cluster key copied"
											leadingIcon="lock"
											surface="control"
											compact
										/>
									</div>
								{/if}
							</div>
						</div>
						{/if}
					</Disclosure>

					{#if mesh.cluster_key}
						<Disclosure title="Deploy server" variant="inline" status={mesh.cluster_fingerprint} bind:open={deployOpen}>
							{#if deployOpen}
							<div class="disclosure-content">
								<input
									class="input"
									type="text"
									aria-label="Custom domain"
									placeholder="life.example.com"
									bind:value={deployDomain}
								/>
								<SegmentedControl
									label="Server node visibility"
									items={[
										{ value: 'public', label: 'Public', icon: 'globe' },
										{ value: 'private', label: 'Private', icon: 'lock' }
									]}
									value={deployVisibility}
									onchange={(v) => (deployVisibility = v as 'public' | 'private')}
								/>
								<pre class="cmd-code"><code>{dockerCommand}</code></pre>
								<div class="action-row">
									<button
										type="button"
										class="btn btn-subtle btn-sm"
										onclick={() => copyText('deploy', dockerCommand, 'Command copied')}
									>
										<Icon name={copied === 'deploy' ? 'check' : 'copy'} size={14} />
										<span>{copied === 'deploy' ? 'Copied' : 'Copy command'}</span>
									</button>
									<button
										type="button"
										class="btn btn-sm"
										onclick={() => copyText('key', mesh!.cluster_key!, 'Cluster key copied')}
									>
										<Icon name={copied === 'key' ? 'check' : 'lock'} size={14} />
										<span>{copied === 'key' ? 'Copied key' : 'Copy key'}</span>
									</button>
								</div>
							</div>
							{/if}
						</Disclosure>
					{/if}

					<Disclosure
						title="Embed card"
						variant="inline"
						status={isPublic ? 'Ready' : 'Private'}
						statusTone={isPublic ? 'success' : 'neutral'}
						bind:open={embedOpen}
					>
						{#if embedOpen}
						<div class="disclosure-content">
							{#if !isPublic}
								<p class="hint-text">Switch node access to Public so external sites can load this card.</p>
							{:else if !peerHint}
								<p class="hint-text">Deploy on a public domain (or enter one in Deploy server) to embed externally.</p>
							{/if}
							{#if embedOpen}
								<iframe
									class="widget-preview"
									src="/widget"
									title="Node card widget preview"
									style:height={`${previewHeight}px`}
								></iframe>
							{/if}
							<SegmentedControl
								label="Embed format"
								items={[
									{ value: 'script', label: 'Script' },
									{ value: 'iframe', label: 'Iframe' }
								]}
								value={embedFormat}
								onchange={(v) => (embedFormat = v as 'script' | 'iframe')}
							/>
							<pre class="cmd-code"><code>{activeWidgetSnippet}</code></pre>
							<div class="action-row">
								<button
									type="button"
									class="btn btn-subtle btn-sm"
									onclick={() => copyText('widget', activeWidgetSnippet, 'Embed snippet copied')}
								>
									<Icon name={copied === 'widget' ? 'check' : 'copy'} size={14} />
									<span>{copied === 'widget' ? 'Copied' : 'Copy snippet'}</span>
								</button>
								<a class="btn btn-sm" href="/widget" target="_blank" rel="noopener noreferrer">
									<span>Preview</span>
									<Icon name="external" size={14} />
								</a>
							</div>
						</div>
						{/if}
					</Disclosure>
				</div>
			{/if}

			{#if !appStore.isLocalMode}
				<div class="node-footer">
					<button type="button" class="btn btn-sm signout-btn" disabled={signingOut} onclick={handleSignOut}>
						{signingOut ? 'Signing out…' : 'Sign out'}
					</button>
				</div>
			{/if}
		{:else}
			<OwnerSignIn onSignedIn={() => void loadMesh()} />
		{/if}
	</section>

	<PlatformSettingsView />

	{#if appStore.isOwner}
		<section class="surface-card">
			<h2>Workspace</h2>

			<form class="field-group" onsubmit={handleSaveVault}>
				<label class="section-label" for="settings-vault-input">Obsidian vault</label>
				<div class="control-row">
					<input
						id="settings-vault-input"
						class="input mono"
						type="text"
						autocapitalize="off"
						autocomplete="off"
						spellcheck="false"
						aria-label="Obsidian vault folder"
						placeholder={vaultPlaceholder}
						bind:value={vaultDirInput}
						required
					/>
					<button type="submit" class="btn btn-primary" disabled={savingVault || pickingVault || !vaultDirty}>
						{savingVault ? 'Saving…' : 'Save'}
					</button>
				</div>
				{#if isAndroidLocalNode}
					<div class="action-row">
						<button
							type="button"
							class="btn btn-subtle btn-sm"
							disabled={pickingVault || savingVault}
							onclick={() => void handlePickAndroidVault()}
						>
							<Icon name="folder-open" size={14} />
							<span>{pickingVault ? 'Choosing…' : 'Choose folder'}</span>
						</button>
						{#if !androidStorageAccess}
							<button
								type="button"
								class="btn btn-sm"
								onclick={openAndroidStorageAccess}
							>
								<span>Allow file access</span>
							</button>
						{/if}
					</div>
					{#if !androidStorageAccess}
						<p class="hint-text">
							Allow All files access so Open Source Life can sync your Obsidian vault folder on device storage.
						</p>
					{:else if vaultInsideAndroidApp}
						<p class="hint-text">
							Currently stored inside the app. Choose a folder on device storage to share with Obsidian.
						</p>
					{/if}
				{/if}
				{#if vaultError}
					<div class="notice-error" role="alert">{vaultError}</div>
				{/if}
			</form>

			<form class="field-group" onsubmit={handleSaveEmail}>
				<label class="section-label" for="settings-email-input">Contact email</label>
				<div class="control-row">
					<input
						id="settings-email-input"
						class="input"
						type="email"
						aria-label="Contact email"
						placeholder="you@example.com"
						bind:value={contactEmailInput}
					/>
					<button type="submit" class="btn btn-primary" disabled={savingEmail || !emailDirty}>
						{savingEmail ? 'Saving…' : 'Save'}
					</button>
				</div>
				{#if emailError}
					<div class="notice-error" role="alert">{emailError}</div>
				{/if}
			</form>
		</section>

		<section class="surface-card">
			<h2>MCP</h2>
			<div class="detail-row">
				<span class="detail-label">URL</span>
				<CopyChip
					text={mcpEndpoint}
					label={mcpEndpoint}
					title="Copy MCP URL"
					successMessage="MCP URL copied"
					surface="control"
					compact
				/>
			</div>
			<div class="field-group">
				<div class="block-head">
					<span class="section-label">Setup prompt</span>
					<button
						type="button"
						class="btn btn-subtle btn-sm"
						onclick={() => copyText('mcp', mcpSetupPrompt, 'Setup prompt copied')}
					>
						<Icon name={copied === 'mcp' ? 'check' : 'copy'} size={14} />
						<span>{copied === 'mcp' ? 'Copied' : 'Copy'}</span>
					</button>
				</div>
				<p class="mcp-prompt">{mcpSetupPrompt}</p>
			</div>
		</section>

		<section class="surface-card">
			<div class="node-title-row">
				<h2>OpenAI</h2>
				{#if openai?.configured}
					<span
						class="pill"
						class:pill-success={openaiActive && !openai.indexing}
						class:pill-accent={openai.indexing}
					>
						{openai.indexing ? 'Indexing' : openaiActive ? 'Active' : 'Paused'}
					</span>
				{/if}
			</div>

			<form class="field-group" onsubmit={handleSaveOpenAI}>
				<div class="block-head">
					<label class="section-label" for="settings-openai-key-input">API key</label>
					{#if openai?.configured && openai.api_key_hint}
						<span class="block-count mono">{openai.api_key_hint}</span>
					{/if}
				</div>
				<div class="control-row">
					<input
						id="settings-openai-key-input"
						class="input mono"
						type="password"
						autocomplete="off"
						spellcheck="false"
						aria-label="OpenAI API key"
						placeholder={openai?.configured ? 'Replace key…' : 'sk-...'}
						bind:value={openaiKeyInput}
					/>
					<button type="submit" class="btn btn-primary" disabled={savingOpenai || !openaiDirty}>
						{savingOpenai ? 'Saving…' : 'Save'}
					</button>
				</div>

				{#if openai?.configured}
					<SegmentedControl
						label="OpenAI enabled"
						items={[
							{ value: 'on', label: 'On' },
							{ value: 'off', label: 'Paused' }
						]}
						value={openai.enabled ? 'on' : 'off'}
						onchange={(v) => void handleToggleOpenAI(v === 'on')}
					/>
				{/if}

				<div class="m3-group-list disclosure-stack">
					<Disclosure
						title="Base URL"
						variant="inline"
						status={openaiBaseUrlInput.trim() ? 'Custom' : 'Default'}
						bind:open={openaiEndpointOpen}
					>
						{#if openaiEndpointOpen}
							<div class="disclosure-content">
								<input
									id="settings-openai-url-input"
									class="input mono"
									type="text"
									inputmode="url"
									autocapitalize="off"
									autocomplete="off"
									spellcheck="false"
									aria-label="OpenAI base URL"
									placeholder="https://api.openai.com/v1"
									bind:value={openaiBaseUrlInput}
								/>
							</div>
						{/if}
					</Disclosure>
				</div>

				{#if openai?.configured}
					<div class="action-row">
						<span class="detail-caption tabular">{openai.indexed_total} indexed</span>
						<button
							type="button"
							class="btn btn-subtle btn-sm"
							disabled={reindexingOpenai || openai.indexing || !openai.enabled}
							onclick={handleReindexOpenAI}
						>
							<span class="btn-icon-wrap" class:is-spinning={reindexingOpenai || openai.indexing}>
								<Icon name="refresh" size={14} />
							</span>
							<span>Reindex</span>
						</button>
						<button
							type="button"
							class="btn btn-sm"
							disabled={savingOpenai}
							onclick={handleClearOpenAIKey}
						>
							Remove
						</button>
					</div>
				{/if}

				{#if openaiError || openai?.last_error}
					<div class="notice-error" role="alert">{openaiError || openai?.last_error}</div>
				{/if}
			</form>

			<form class="field-group" onsubmit={handleSaveProxy}>
				<div class="block-head">
					<div class="node-title-row">
						<label class="section-label" for="settings-proxy-input">API proxy</label>
						{#if proxy?.configured}
							<span class="pill" class:pill-success={proxyActive}>
								{proxyActive ? 'Active' : 'Paused'}
							</span>
						{/if}
					</div>
					{#if proxy?.configured && proxy.proxy_hint}
						<span class="block-count mono">{proxy.proxy_hint}</span>
					{/if}
				</div>
				<div class="control-row">
					<input
						id="settings-proxy-input"
						class="input mono"
						type="password"
						autocomplete="off"
						spellcheck="false"
						aria-label="OpenAI API proxy URL"
						placeholder={proxy?.configured ? 'Replace proxy…' : 'socks5://user:pass@host:port'}
						bind:value={proxyUrlInput}
					/>
					<button type="submit" class="btn btn-primary" disabled={savingProxy || !proxyDirty}>
						{savingProxy ? 'Saving…' : 'Save'}
					</button>
				</div>
				<p class="hint-text">Used only for OpenAI API requests (api.openai.com).</p>

				{#if proxy?.configured}
					<div class="action-row">
						<SegmentedControl
							label="OpenAI API proxy enabled"
							items={[
								{ value: 'on', label: 'On' },
								{ value: 'off', label: 'Paused' }
							]}
							value={proxy.enabled ? 'on' : 'off'}
							onchange={(v) => void handleToggleProxy(v === 'on')}
						/>
						<button
							type="button"
							class="btn btn-sm"
							disabled={savingProxy}
							onclick={handleClearProxy}
						>
							Remove
						</button>
					</div>
				{/if}

				{#if proxyError}
					<div class="notice-error" role="alert">{proxyError}</div>
				{/if}
			</form>
		</section>
	{/if}

	<section class="surface-card">
		<h2>Appearance</h2>
		<SegmentedControl
			label="Theme"
			items={[
				{ value: 'system', label: 'System', icon: 'laptop' },
				{ value: 'light', label: 'Light', icon: 'sun' },
				{ value: 'dark', label: 'Dark', icon: 'moon' }
			]}
			value={appStore.preferences.theme || 'system'}
			onchange={(theme) => appStore.updatePreferences({ theme: theme as 'system' | 'light' | 'dark' })}
		/>
	</section>

	<ExportView />

	{#if appVersion}
		<footer class="settings-version" aria-label="App version">
			<span>Open Source Life</span>
			<span class="settings-version-value tabular">{appVersion.startsWith('v') ? appVersion : `v${appVersion}`}</span>
		</footer>
	{/if}
</div>

<style>
	.settings-view {
		container-type: inline-size;
		display: flex;
		flex-direction: column;
		gap: 16px;
	}

	h2 {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
		line-height: 24px;
		letter-spacing: -0.01em;
	}

	.node-card {
		gap: 18px;
	}

	.node-hero {
		display: flex;
		align-items: center;
		gap: 12px;
	}

	.node-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		flex-shrink: 0;
		border-radius: var(--radius-md);
		background: var(--t-bg, var(--surface-container-high, var(--bg-subtle)));
		color: var(--t-fg, var(--text-secondary));
		transition:
			background var(--motion-effect-default),
			color var(--motion-effect-default),
			border-radius var(--motion-shape);
	}

	.node-heading {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
		flex: 1;
	}

	.node-title-row {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	.node-subtitle {
		margin: 0;
		font-size: 12.5px;
		line-height: 18px;
		color: var(--text-secondary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.sync-btn {
		flex-shrink: 0;
	}

	.btn-icon-wrap {
		display: inline-flex;
		align-items: center;
		justify-content: center;
	}

	.is-spinning {
		display: inline-flex;
		animation: osl-spin 1s linear infinite;
	}

	@keyframes osl-spin {
		to {
			transform: rotate(360deg);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.is-spinning {
			animation: none;
		}
	}

	@container (max-width: 320px) {
		.sync-btn {
			width: var(--control-h-sm);
			padding: 0;
		}
		.sync-label {
			display: none;
		}
	}

	.control-block,
	.field-group,
	.peer-form,
	.key-field-wrap,
	.disclosure-content {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.disclosure-content {
		padding: 8px 16px 18px;
		gap: 12px;
	}

	.block-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.block-count {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
	}

	.peer-row {
		display: flex;
		align-items: center;
		gap: 12px;
		min-height: 58px;
		padding: 10px 12px 10px 18px;
	}

	.peer-meta {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
		flex: 1;
	}

	.peer-name {
		font-size: 14px;
		font-weight: 500;
		line-height: 20px;
		color: var(--text-primary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.peer-sub {
		font-size: 12px;
		line-height: 16px;
		color: var(--text-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.peer-sub.is-error {
		color: var(--tone-danger);
		white-space: normal;
		overflow-wrap: anywhere;
		text-overflow: unset;
	}

	.peer-remove {
		color: var(--text-muted);
	}

	.peer-remove:hover:not(:disabled) {
		color: var(--tone-danger-on-container);
		background: var(--tone-danger-bg);
	}

	.text-toggle {
		display: inline-flex;
		align-items: center;
		align-self: flex-start;
		gap: 6px;
		min-height: 32px;
		padding: 4px 10px;
		margin-left: -10px;
		border-radius: var(--radius-pill);
		font-size: 12.5px;
		font-weight: 500;
		color: var(--text-secondary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast);
	}

	.text-toggle:hover {
		background: var(--bg-ghost-hover);
		color: var(--text-primary);
	}

	.sync-scope-row {
		padding: 2px 14px 2px 16px;
	}

	.sync-scope-row :global(.sync-scope-switch) {
		min-height: 48px;
		gap: 10px;
	}

	.scope-dot {
		width: 8px;
		height: 8px;
		margin: 0 3.5px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.scope-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 15px;
		color: var(--text-secondary);
		flex-shrink: 0;
	}

	.scope-copy {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.scope-label {
		font-size: 13.5px;
		font-weight: 500;
		line-height: 19px;
		color: var(--text-primary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.scope-note {
		font-size: 11.5px;
		line-height: 15px;
		color: var(--text-muted);
	}

	/* Grouped inline disclosures inherit M3 Expressive segmented tonal corners */
	.disclosure-stack > :global(.disclosure.is-inline) {
		background: var(--bg-subtle);
		border-radius: var(--radius-xs);
	}

	.disclosure-stack > :global(.disclosure.is-inline:first-child) {
		border-top-left-radius: var(--radius-md);
		border-top-right-radius: var(--radius-md);
	}

	.disclosure-stack > :global(.disclosure.is-inline:last-child) {
		border-bottom-left-radius: var(--radius-md);
		border-bottom-right-radius: var(--radius-md);
	}

	.disclosure-stack > :global(.disclosure.is-inline > .disclosure-summary) {
		border-radius: inherit;
		color: var(--text-primary);
		font-size: 13.5px;
	}

	.detail-list {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.detail-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		min-height: 28px;
		font-size: 13px;
	}

	.detail-row > :global(.copy-chip) {
		min-width: 0;
	}

	.mcp-prompt {
		margin: 0;
		padding: 10px 12px;
		border-radius: var(--radius-sm);
		background: var(--bg-subtle);
		color: var(--text-primary);
		font-size: 13px;
		line-height: 1.45;
		overflow-wrap: anywhere;
		user-select: all;
	}

	.detail-label {
		color: var(--text-muted);
		flex-shrink: 0;
	}

	.detail-value {
		color: var(--text-primary);
		font-weight: 500;
		text-align: right;
	}

	.detail-stack {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 4px;
		min-width: 0;
	}

	.detail-caption {
		font-size: 11.5px;
		color: var(--text-muted);
	}

	.action-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}

	.cmd-code {
		margin: 0;
		padding: 12px;
		border-radius: var(--radius-sm);
		background: var(--bg-card);
		color: var(--text-primary);
		font-family: var(--font-mono);
		font-size: 11.5px;
		line-height: 1.5;
		overflow-x: auto;
	}

	.widget-preview {
		width: 100%;
		max-width: 560px;
		border: 0;
		border-radius: var(--radius-xl);
		background: transparent;
		color-scheme: light dark;
	}

	.node-footer {
		display: flex;
		justify-content: flex-end;
		padding-top: 2px;
	}

	.signout-btn {
		color: var(--text-secondary);
	}

	.mono {
		font-family: var(--font-mono);
		font-size: 13px;
	}

	.settings-version {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 6px 12px;
		padding: 4px 6px 8px;
		font-size: 12px;
		line-height: 18px;
		color: var(--text-muted);
	}

	.settings-version-value {
		font-family: var(--font-mono);
		font-size: 11.5px;
		user-select: text;
	}
</style>
