<script lang="ts">
	import type { Vault, VaultsState } from '../api/types';
	import { appStore } from '../state/store.svelte';
	import Icon from './Icon.svelte';
	import Skeleton from './Skeleton.svelte';

	interface Props {
		onSwitched?: () => void;
	}

	let { onSwitched }: Props = $props();

	let data = $state.raw<VaultsState | null>(null);
	let loading = $state(false);
	let busyId = $state('');
	let creating = $state(false);
	let newName = $state('');
	let editingId = $state('');
	let editName = $state('');
	let confirmDeleteId = $state('');
	let error = $state('');

	let owner = $derived(appStore.isOwner);
	let vaults = $derived(data?.vaults ?? []);
	let canDelete = $derived(vaults.length > 1);

	function formatSize(bytes?: number): string {
		if (!bytes || bytes <= 0) return 'Empty';
		if (bytes < 1024) return `${bytes} B`;
		if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
		if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
		return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
	}

	async function load(signal?: AbortSignal) {
		if (!owner) {
			data = null;
			return;
		}
		loading = true;
		error = '';
		try {
			const res = await appStore.api.getVaults(signal);
			if (signal?.aborted) return;
			data = res;
		} catch (err) {
			if (signal?.aborted) return;
			error = appStore.describeError(err);
		} finally {
			if (!signal?.aborted) loading = false;
		}
	}

	$effect(() => {
		const _epoch = appStore.vaultEpoch;
		void _epoch;
		if (!owner) {
			data = null;
			editingId = '';
			confirmDeleteId = '';
			error = '';
			return;
		}
		const controller = new AbortController();
		void load(controller.signal);
		return () => controller.abort();
	});

	async function afterSwitch(next: VaultsState, message: string) {
		data = next;
		editingId = '';
		confirmDeleteId = '';
		await appStore.reloadWorkspace();
		onSwitched?.();
		appStore.notify(message, 'success');
	}

	async function handleCreate(event: Event) {
		event.preventDefault();
		const name = newName.trim();
		if (!name || creating || busyId) return;
		creating = true;
		error = '';
		try {
			const next = await appStore.api.createVault(name, true);
			newName = '';
			await afterSwitch(next, `Created & switched to "${name}"`);
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			creating = false;
		}
	}

	async function handleSwitch(vault: Vault) {
		if (vault.active || busyId || creating) return;
		busyId = vault.id;
		error = '';
		try {
			const next = await appStore.api.activateVault(vault.id);
			await afterSwitch(next, `Switched to "${vault.name}"`);
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			busyId = '';
		}
	}

	function startRename(vault: Vault) {
		confirmDeleteId = '';
		editingId = vault.id;
		editName = vault.name;
	}

	async function handleRename(event: Event, vault: Vault) {
		event.preventDefault();
		const name = editName.trim();
		if (!name || busyId) return;
		if (name === vault.name) {
			editingId = '';
			return;
		}
		busyId = vault.id;
		error = '';
		try {
			data = await appStore.api.renameVault(vault.id, name);
			editingId = '';
			appStore.notify(`Renamed to "${name}"`, 'success');
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			busyId = '';
		}
	}

	async function handleDelete(vault: Vault) {
		if (!canDelete || busyId || creating) return;
		busyId = vault.id;
		error = '';
		const wasActive = vault.active;
		try {
			const next = await appStore.api.deleteVault(vault.id);
			if (wasActive) {
				await afterSwitch(next, `Deleted "${vault.name}"`);
			} else {
				data = next;
				confirmDeleteId = '';
				appStore.notify(`Deleted "${vault.name}"`, 'success');
			}
		} catch (err) {
			error = appStore.describeError(err);
		} finally {
			busyId = '';
		}
	}
</script>

{#if owner}
	<section class="surface-card vaults-card" aria-label="Vaults">
		<div class="vaults-head">
			<div class="vaults-title">
				<h2>Vaults</h2>
				{#if vaults.length > 0}
					<span class="pill">{vaults.length}</span>
				{/if}
			</div>
		</div>

		{#if error}
			<div class="notice-error" role="alert">{error}</div>
		{/if}

		{#if loading && !data}
			<Skeleton variant="rows" count={2} label="Loading vaults" />
		{:else if vaults.length > 0}
			<ul class="list-reset vault-list" role="list">
				{#each vaults as vault (vault.id)}
					{@const isBusy = busyId === vault.id}
					{@const isEditing = editingId === vault.id}
					{@const isConfirmingDelete = confirmDeleteId === vault.id}
					<li class="vault-item" class:active={vault.active} class:confirming={isConfirmingDelete}>
						{#if isEditing}
							<form class="vault-edit" onsubmit={(e) => void handleRename(e, vault)}>
								<input
									class="input"
									type="text"
									aria-label={`Rename ${vault.name}`}
									maxlength={60}
									bind:value={editName}
									required
								/>
								<button type="submit" class="btn btn-primary btn-sm" disabled={isBusy || !editName.trim()}>
									Save
								</button>
								<button type="button" class="btn btn-sm" disabled={isBusy} onclick={() => (editingId = '')}>
									Cancel
								</button>
							</form>
						{:else if isConfirmingDelete}
							<div class="vault-confirm" role="alert">
								<div class="vault-confirm-copy">
									<strong>Delete "{vault.name}"?</strong>
									<span>Removes all local data for this vault.</span>
								</div>
								<div class="vault-confirm-actions">
									<button type="button" class="btn btn-sm" disabled={isBusy} onclick={() => (confirmDeleteId = '')}>
										Cancel
									</button>
									<button
										type="button"
										class="btn btn-danger btn-sm"
										disabled={isBusy}
										onclick={() => void handleDelete(vault)}
									>
										{isBusy ? 'Deleting…' : 'Delete'}
									</button>
								</div>
							</div>
						{:else}
							<div class="vault-row">
								<button
									type="button"
									class="vault-select"
									disabled={vault.active || Boolean(busyId) || creating}
									onclick={() => void handleSwitch(vault)}
								>
									<span class="vault-leading" aria-hidden="true">
										<Icon name={vault.active ? 'check' : 'folder'} size={16} />
									</span>
									<span class="vault-info">
										<span class="vault-name">{vault.name}</span>
										<span class="vault-sub tabular">{formatSize(vault.size_bytes)}</span>
									</span>
									{#if vault.active}
										<span class="pill pill-success">Active</span>
									{:else if isBusy}
										<span class="pill">Switching…</span>
									{/if}
								</button>

								<div class="vault-actions">
									<button
										type="button"
										class="btn btn-sm btn-icon"
										aria-label={`Rename ${vault.name}`}
										title="Rename"
										disabled={Boolean(busyId) || creating}
										onclick={() => startRename(vault)}
									>
										<Icon name="edit" size={14} />
									</button>
									<button
										type="button"
										class="btn btn-sm btn-icon"
										aria-label={`Delete ${vault.name}`}
										title={canDelete ? 'Delete vault' : 'Create another vault first'}
										disabled={!canDelete || Boolean(busyId) || creating}
										onclick={() => {
											editingId = '';
											confirmDeleteId = vault.id;
										}}
									>
										<Icon name="trash" size={14} />
									</button>
								</div>
							</div>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}

		<form class="vault-create" onsubmit={(e) => void handleCreate(e)}>
			<input
				class="input"
				type="text"
				aria-label="New vault name"
				placeholder="Vault name"
				maxlength={60}
				bind:value={newName}
				disabled={creating || Boolean(busyId)}
			/>
			<button
				type="submit"
				class="btn btn-primary"
				disabled={creating || Boolean(busyId) || !newName.trim()}
			>
				<Icon name="plus" size={15} />
				<span>{creating ? 'Creating…' : 'New vault'}</span>
			</button>
		</form>
	</section>
{/if}

<style>
	.vaults-card {
		gap: 14px;
	}
	.vaults-head {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}
	.vaults-title {
		display: flex;
		align-items: center;
		gap: 8px;
	}
	h2 {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
		line-height: 24px;
	}
	/* Material 3 Expressive segmented list: tight 3px gaps, outer 24px corners, inner 6px corners */
	.vault-list {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}
	.vault-item {
		background: var(--md-sys-color-surface-container-low, var(--bg-subtle));
		border-radius: 6px;
		transition:
			background-color 180ms ease,
			border-radius var(--motion-shape);
	}
	.vault-item:first-child {
		border-top-left-radius: var(--radius-lg, 24px);
		border-top-right-radius: var(--radius-lg, 24px);
	}
	.vault-item:last-child {
		border-bottom-left-radius: var(--radius-lg, 24px);
		border-bottom-right-radius: var(--radius-lg, 24px);
	}
	.vault-item.active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-lg, 24px);
	}
	.vault-item.confirming {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
		border-radius: var(--radius-lg, 24px);
	}
	.vault-row {
		display: flex;
		align-items: center;
		gap: 8px;
		padding: 8px 10px 8px 8px;
	}
	.vault-select {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: 12px;
		padding: 10px 12px;
		border: 0;
		border-radius: var(--radius-md, 16px);
		background: transparent;
		color: inherit;
		font: inherit;
		text-align: left;
		cursor: pointer;
		transition: background-color 150ms ease;
	}
	.vault-select:hover:not(:disabled) {
		background: var(--bg-ghost-hover);
	}
	.vault-select:disabled {
		cursor: default;
	}
	.vault-leading {
		width: 32px;
		height: 32px;
		flex-shrink: 0;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-secondary);
	}
	.vault-item.active .vault-leading {
		background: var(--md-sys-color-primary);
		color: var(--md-sys-color-on-primary);
	}
	.vault-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}
	.vault-name {
		font-size: 14px;
		font-weight: 600;
		line-height: 20px;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.vault-sub {
		font-size: 12px;
		opacity: 0.78;
	}
	.vault-actions {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}
	.vault-edit, .vault-create {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.vault-edit {
		padding: 10px 12px;
	}
	.vault-edit .input, .vault-create .input {
		flex: 1;
		min-width: 140px;
	}
	.vault-confirm {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 12px 14px;
	}
	.vault-confirm-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 13px;
		line-height: 18px;
	}
	.vault-confirm-actions {
		display: flex;
		align-items: center;
		gap: 8px;
	}
</style>
