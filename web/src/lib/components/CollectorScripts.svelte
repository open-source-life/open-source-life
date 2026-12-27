<script lang="ts">
	import { untrack } from 'svelte';
	import type { CollectorItem, CollectorsResponse, MeshNodeOption } from '../api/types';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import Select from './Select.svelte';
	import Skeleton from './Skeleton.svelte';

	interface Props {
		onChanged?: () => void;
	}

	let { onChanged }: Props = $props();

	const api = appStore.api;
	let open = $state(false);
	let addOpen = $state(false);
	let directory = $state('');
	let nodes = $state<MeshNodeOption[]>([]);
	let items = $state<CollectorItem[] | null>(null);
	let busy = $state(false);
	let error = $state('');
	let secretsOpenId = $state<string | null>(null);
	let secretDraft = $state<Record<string, string>>({});

	let newId = $state('');
	let newName = $state('');
	let newInterval = $state(300);
	let newNode = $state('');
	let newScript = $state(
		`# Declare required env vars here (values are configured encrypted in Settings)\nENV_VARS = []\n\nfrom collector_support import save, when, utcnow\n\ndef collect(state, request=None):\n    # Return {'records': N, 'changed': M, 'detail': '...'}\n    return {'records': 0, 'changed': 0, 'detail': 'No new records'}\n`
	);

	let nodeOptions = $derived([
		{ value: '', label: 'Any node' },
		...nodes.map((n) => ({
			value: n.id,
			label: n.self ? `${n.name} (this node)` : n.name
		}))
	]);

	let runnableItems = $derived((items ?? []).filter((it) => it.kind !== 'external'));
	let allPaused = $derived(runnableItems.length > 0 && runnableItems.every((it) => it.paused));

	function optionsFor(assigned?: string) {
		if (!assigned || nodeOptions.some((o) => o.value === assigned)) return nodeOptions;
		return [...nodeOptions, { value: assigned, label: `Node ${assigned.slice(0, 8)}` }];
	}

	let lastEpoch = appStore.vaultEpoch;
	$effect(() => {
		const epoch = appStore.vaultEpoch;
		if (epoch !== lastEpoch) {
			untrack(() => {
				lastEpoch = epoch;
				directory = '';
				nodes = [];
				items = null;
				error = '';
				secretsOpenId = null;
				secretDraft = {};
				addOpen = false;
			});
		}
		if (open) untrack(() => void load());
	});

	function applyResponse(res: CollectorsResponse) {
		directory = res.directory;
		nodes = res.nodes ?? [];
		items = res.items;
	}

	async function runAction(action?: () => Promise<unknown>, onSuccess?: () => void) {
		if (busy) return;
		busy = true;
		error = '';
		try {
			const result = action ? await action() : undefined;
			const res =
				result && typeof result === 'object' && 'items' in result && 'directory' in result
					? (result as CollectorsResponse)
					: await api.getCollectors();
			applyResponse(res);
			onSuccess?.();
			if (action) onChanged?.();
		} catch (e) {
			error = appStore.describeError(e);
		} finally {
			busy = false;
		}
	}

	const load = (action?: () => Promise<CollectorsResponse>) => runAction(action);

	function assignNode(item: CollectorItem, node: string) {
		if ((item.node || '') === node) return;
		return runAction(() => api.updateCollector(item.id, { node }));
	}

	const toggleEnabled = (item: CollectorItem) =>
		runAction(() => api.updateCollector(item.id, { enabled: item.paused }));

	function toggleAllEnabled() {
		const targetEnabled = allPaused;
		const toUpdate = runnableItems.filter((it) => it.paused === targetEnabled);
		if (!toUpdate.length) return;
		return runAction(() =>
			Promise.all(toUpdate.map((it) => api.updateCollector(it.id, { enabled: targetEnabled })))
		);
	}

	const remove = (item: CollectorItem) =>
		runAction(() => api.deleteCollector(item.id));

	function toggleSecrets(item: CollectorItem) {
		if (secretsOpenId === item.id) {
			secretsOpenId = null;
			secretDraft = {};
			return;
		}
		secretsOpenId = item.id;
		secretDraft = {};
	}

	function secretFieldsFor(item: CollectorItem): { key: string; saved: boolean }[] {
		const saved = new Set(item.secret_keys ?? []);
		const order: string[] = [];
		const seen = new Set<string>();
		for (const k of [...(item.suggested_secrets ?? []), ...(item.secret_keys ?? [])]) {
			if (!seen.has(k)) {
				seen.add(k);
				order.push(k);
			}
		}
		return order.map((key) => ({ key, saved: saved.has(key) }));
	}

	function hasPendingSecrets(item: CollectorItem): boolean {
		return secretFieldsFor(item).some((f) => (secretDraft[f.key] ?? '').trim() !== '');
	}

	function saveSecrets(item: CollectorItem, e: SubmitEvent) {
		e.preventDefault();
		const allowed = new Set(secretFieldsFor(item).map((f) => f.key));
		const set: Record<string, string> = {};
		for (const [k, v] of Object.entries(secretDraft)) {
			if (allowed.has(k) && v.trim() !== '') set[k] = v;
		}
		if (Object.keys(set).length === 0) return;
		return runAction(
			() => api.saveCollectorSecrets(item.id, { set }),
			() => {
				secretDraft = {};
			}
		);
	}

	const removeSecret = (item: CollectorItem, key: string) =>
		runAction(() => api.saveCollectorSecrets(item.id, { remove: [key] }));

	function install(e: SubmitEvent) {
		e.preventDefault();
		if (!newId.trim()) return;
		return runAction(
			() =>
				api.createCollector({
					id: newId.trim().toLowerCase(),
					name: newName.trim() || newId.trim(),
					interval: Number(newInterval) || 300,
					node: newNode || undefined,
					script_content: newScript
				}),
			() => {
				newId = '';
				newName = '';
				newNode = '';
				addOpen = false;
			}
		);
	}
</script>

<Disclosure
	title="Collectors"
	bind:open
	status={items ? (items.length ? `${items.length} ${items.length === 1 ? 'script' : 'scripts'}` : 'None') : ''}
>
	{#if open}
		{#if !items && !error}
			<Skeleton variant="rows" count={3} label="Loading collectors" />
		{:else}
			<div class="coll-body" aria-busy={busy}>
				{#if error}
					<div class="notice-error notice-between" role="alert">
						<span>{error}</span>
						<button type="button" class="btn btn-sm" disabled={busy} onclick={() => load()}>Refresh</button>
					</div>
				{/if}

				<div class="coll-toolbar">
					<button
						type="button"
						class="btn btn-sm btn-subtle"
						disabled={busy}
						onclick={() => load(() => api.reloadCollectors())}
					>
						Reload
					</button>
					<button
						type="button"
						class="btn btn-sm btn-subtle"
						disabled={busy}
						onclick={() => (addOpen = !addOpen)}
					>
						{addOpen ? 'Cancel' : 'Add'}
					</button>
					{#if runnableItems.length >= 2}
						<button
							type="button"
							class="btn btn-sm btn-subtle"
							disabled={busy}
							onclick={() => void toggleAllEnabled()}
						>
							{allPaused ? 'Resume all' : 'Pause all'}
						</button>
					{/if}
				</div>

				{#if directory}
					<p class="hint-text coll-dir">Folder: <code>{directory}</code></p>
				{/if}

				{#if addOpen}
					<form class="coll-form" onsubmit={install}>
						<label>
							ID
							<input
								class="input control-sm"
								bind:value={newId}
								placeholder="my-collector"
								pattern="[a-z][a-z0-9-]*"
								required
							/>
						</label>
						<label>
							Name
							<input class="input control-sm" bind:value={newName} placeholder="My Collector" />
						</label>
						<label>
							Interval (s)
							<input
								class="input control-sm tabular"
								type="number"
								min="15"
								max="3600"
								bind:value={newInterval}
								required
							/>
						</label>
						<label>
							Node
							<Select
								label="Execution node"
								value={newNode}
								options={nodeOptions}
								disabled={busy}
								onchange={(value) => (newNode = value)}
							/>
						</label>
						<label>
							Script (define <code>ENV_VARS = [...]</code> for secrets)
							<textarea class="textarea mono coll-code" rows="7" bind:value={newScript} required></textarea>
						</label>
						<button type="submit" class="btn btn-sm btn-primary" disabled={busy || !newId.trim()}>
							Install
						</button>
					</form>
				{/if}

				{#if items && items.length > 0}
					<ul class="list-reset coll-list">
						{#each items as item (item.id)}
							{@const fields = secretFieldsFor(item)}
							{@const savedCount = fields.filter((f) => f.saved).length}
							<li class="coll-item">
								<div class="coll-row">
									<div class="coll-info">
										<span class="coll-name">{item.name}</span>
										<span class="coll-meta">
											{item.interval}s{#if item.paused} · Paused{/if}{#if fields.length > 0} · {savedCount}/{fields.length} env{/if}
										</span>
									</div>
									<div class="coll-actions">
										{#if item.kind !== 'external' && item.kind !== 'agent'}
											<Select
												label={`Run ${item.name} on node`}
												value={item.node || ''}
												options={optionsFor(item.node)}
												disabled={busy}
												onchange={(value) => void assignNode(item, value)}
											/>
											{#if fields.length > 0}
												<button
													type="button"
													class="btn btn-icon btn-sm"
													class:coll-secret-active={secretsOpenId === item.id || savedCount > 0}
													disabled={busy}
													title="Collector env vars"
													aria-label={`Secrets for ${item.name}`}
													aria-expanded={secretsOpenId === item.id}
													onclick={() => toggleSecrets(item)}
												>
													<Icon name="lock" size={16} />
												</button>
											{/if}
										{/if}
										{#if item.kind !== 'external'}
											<button
												type="button"
												class="btn btn-icon btn-sm"
												disabled={busy}
												title={item.paused ? 'Resume' : 'Pause'}
												aria-label={`${item.paused ? 'Resume' : 'Pause'} ${item.name}`}
												onclick={() => toggleEnabled(item)}
											>
												<Icon name={item.paused ? 'play' : 'pause'} size={16} />
											</button>
										{/if}
										<button
											type="button"
											class="btn btn-icon btn-sm"
											disabled={busy}
											title="Remove collector"
											aria-label={`Remove ${item.name}`}
											onclick={() => remove(item)}
										>
											<Icon name="trash" size={16} />
										</button>
									</div>
								</div>

								{#if secretsOpenId === item.id}
									<form class="coll-secrets" onsubmit={(e) => void saveSecrets(item, e)}>
										<p class="hint-text coll-secrets-hint">
											Encrypted with cluster key; injected as env vars defined by this script.
										</p>
										{#each fields as field (field.key)}
											<div class="coll-secret-row">
												<label class="coll-secret-label">
													<span class="coll-secret-head">
														<span class="mono">{field.key}</span>
														{#if field.saved}
															<span class="saved-pill">Saved</span>
														{/if}
													</span>
													<input
														class="input control-sm mono"
														type="password"
														autocomplete="off"
														placeholder={field.saved ? 'Enter new value to replace' : 'Enter value'}
														value={secretDraft[field.key] ?? ''}
														oninput={(e) => {
															secretDraft = { ...secretDraft, [field.key]: (e.currentTarget as HTMLInputElement).value };
														}}
														disabled={busy}
													/>
												</label>
												{#if field.saved}
													<button
														type="button"
														class="btn btn-icon btn-sm"
														disabled={busy}
														title={`Remove ${field.key}`}
														aria-label={`Remove secret ${field.key}`}
														onclick={() => void removeSecret(item, field.key)}
													>
														<Icon name="x" size={14} />
													</button>
												{/if}
											</div>
										{/each}
										<div class="coll-secret-footer">
											<button
												type="submit"
												class="btn btn-sm btn-primary"
												disabled={busy || !hasPendingSecrets(item)}
											>
												Save
											</button>
											<button
												type="button"
												class="btn btn-sm btn-subtle"
												disabled={busy}
												onclick={() => toggleSecrets(item)}
											>
												Done
											</button>
										</div>
									</form>
								{/if}
							</li>
						{/each}
					</ul>
				{:else if items}
					<p class="hint-text">No collectors yet.</p>
				{/if}
			</div>
		{/if}
	{/if}
</Disclosure>

<style>
	.coll-body {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px 18px;
		font-size: 13px;
	}

	.coll-toolbar {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.coll-dir {
		margin: 0;
		font-size: 12px;
		overflow-wrap: anywhere;
	}

	.coll-form {
		display: grid;
		gap: 10px;
		padding: 16px;
		border-radius: var(--radius-lg);
		background: var(--bg-subtle);
	}

	.coll-form label {
		display: grid;
		gap: 4px;
		font-size: 12px;
		font-weight: 500;
		color: var(--text-secondary);
	}

	.coll-code {
		font-size: 12px;
		line-height: 1.4;
	}

	.coll-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.coll-item {
		display: flex;
		flex-direction: column;
		padding: 10px 12px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}

	.coll-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		min-height: 40px;
	}

	.coll-info {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.coll-name {
		font-weight: 580;
		color: var(--text-primary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.coll-meta {
		font-size: 12px;
		color: var(--text-muted);
	}

	.coll-actions {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}

	.coll-actions :global(.select-shell) {
		min-width: 112px;
	}

	.coll-secret-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.coll-secrets {
		display: flex;
		flex-direction: column;
		gap: 10px;
		margin-top: 10px;
		padding-top: 10px;
		border-top: 1px solid var(--border-subtle);
	}

	.coll-secrets-hint {
		margin: 0;
		font-size: 12px;
	}

	.coll-secret-row {
		display: flex;
		align-items: flex-end;
		gap: 8px;
	}

	.coll-secret-label {
		display: grid;
		gap: 5px;
		flex: 1;
		min-width: 0;
		font-size: 12px;
		font-weight: 540;
		color: var(--text-secondary);
	}

	.coll-secret-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.saved-pill {
		padding: 1px 7px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 11px;
		font-weight: 600;
	}

	.coll-secret-footer {
		display: flex;
		align-items: center;
		gap: 8px;
	}
</style>
