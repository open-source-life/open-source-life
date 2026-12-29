<script lang="ts">
	import type { ExportJob } from '../api/types';
	import { formatExactTimestamp } from '../registry/formatting';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import Skeleton from './Skeleton.svelte';
	import StructuredValue from './StructuredValue.svelte';

	let open = $state(false);
	let jobs = $state.raw<ExportJob[] | null>(null);
	let detailsId = $state('');
	let retry = $state(0);
	let error = $state('');
	let creating = $state.raw<Promise<ExportJob>>();
	let importing = $state(false);
	let fileInput = $state<HTMLInputElement | null>(null);

	let available = $derived(Boolean(appStore.bootstrap && appStore.bootstrap.capabilities.exports !== false));
	let owner = $derived(available && appStore.isOwner);
	let canCreate = $derived(owner && !creating);

	$effect(() => {
		// Clear the previous user's exports and ignore in-flight writes on lock or logout.
		owner;
		available;
		return () => {
			jobs = null;
			creating = undefined;
			importing = false;
			detailsId = '';
			error = '';
		};
	});

	$effect(() => {
		if (!available || !open) return;
		owner;
		appStore.refreshSignal;
		retry;

		const request = new AbortController();
		const { signal } = request;
		void (async () => {
			try {
				const page = await appStore.api.getExports(undefined, 50, signal);
				if (signal.aborted) return;
				jobs = page.items.filter((job) => job.status === 'ready');
				error = '';
			} catch (err) {
				if (signal.aborted) return;
				error = appStore.describeError(err);
			}
		})();
		return () => request.abort();
	});

	async function createExport() {
		if (!canCreate) return;
		const request = appStore.api.createExport({ kind: 'node' });
		creating = request;
		try {
			const job = await request;
			if (creating !== request) return;
			jobs = [job, ...(jobs ?? []).filter((entry) => entry.id !== job.id)];
			appStore.notify('Export ready', 'success');
		} catch (err) {
			if (creating === request) appStore.notify(appStore.describeError(err), 'error');
		} finally {
			if (creating === request) creating = undefined;
		}
	}

	async function handleImportFile(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const file = input.files?.[0];
		input.value = '';
		if (!file || !owner || importing) return;
		importing = true;
		try {
			const res = await appStore.api.importBundle(file);
			await appStore.refreshBootstrapQuietly();
			appStore.refreshSignal++;
			appStore.bumpRecordRefresh();
			const summary = [
				res.counts?.items ? `${res.counts.items} items` : '',
				res.counts?.archive_records ? `${res.counts.archive_records} records` : '',
				res.wiki_restored ? `${res.wiki_restored} wiki files` : '',
				res.collectors ? `${res.collectors} collectors` : ''
			]
				.filter(Boolean)
				.join(', ');
			appStore.notify(summary ? `Imported node bundle (${summary})` : 'Imported node bundle', 'success');
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			importing = false;
		}
	}

	async function download(event: MouseEvent, url: string) {
		if (!appStore.api.isDesktopApp()) return;
		event.preventDefault();
		try {
			if (await appStore.api.openExternal(url)) return;
		} catch {
			// The desktop bridge can be offline.
		}
		appStore.notify('Unable to open download', 'error');
	}
</script>

{#if available}
	<Disclosure title="Exports" bind:open>
		{#if open}
			<div class="export-view">
				{#if owner}
					<section class="surface-card">
						<h2>Node bundle</h2>
						<p class="hint-text">Full backup ZIP for restore or deployment.</p>
						<div class="export-buttons">
							<button type="button" class="btn btn-primary export-action" disabled={!canCreate} onclick={createExport}>
								{creating ? 'Creating…' : 'Export full node'}
							</button>
							<input
								bind:this={fileInput}
								type="file"
								accept=".zip,application/zip"
								class="sr-only"
								aria-label="Import node bundle ZIP"
								onchange={handleImportFile}
							/>
							<button
								type="button"
								class="btn import-action"
								disabled={importing}
								onclick={() => fileInput?.click()}
							>
								{importing ? 'Importing…' : 'Import bundle'}
							</button>
						</div>
					</section>
				{:else}
					<p class="hint-text">{appStore.isLocalMode ? 'Unlock' : 'Sign in'} to export.</p>
				{/if}

				<section class="list-section">
					<div class="section-label">Recent</div>
					{#if error}
						<div class="notice-error notice-between" role="alert">
							<span>{error}</span>
							<button type="button" class="btn" onclick={() => retry++}>Retry</button>
						</div>
					{/if}
					{#if !jobs && !error}
						<Skeleton variant="card" count={2} label="Loading exports" />
					{:else if jobs?.length}
						<ul class="list-reset exp-list">
							{#each jobs as job (job.id)}
								{@const url = job.download_url || appStore.api.exportDownloadUrl(job.id)}
								{@const fileName = `open-source-life-node-${job.id}.zip`}
								<li class="surface-card exp-card">
									<div class="ec-top">
										<time class="tabular" datetime={job.created_at}>{formatExactTimestamp(job.created_at)}</time>
										<div class="ec-pills">
											<span class="pill pill-info">Full node</span>
											<span class="pill pill-success">Ready</span>
										</div>
									</div>
									<div class="ec-actions">
										{#if job.manifest}
											<button
												type="button"
												class="btn"
												aria-expanded={detailsId === job.id}
												onclick={() => (detailsId = detailsId === job.id ? '' : job.id)}
											>Details</button>
										{/if}
										<a
											href={url}
											download={fileName}
											class="btn btn-primary btn-icon"
											aria-label="Download"
											title="Download"
											onclick={(event) => download(event, url)}
										><Icon name="download" size={18} /></a>
									</div>
									{#if job.manifest && detailsId === job.id}
										<pre class="deploy-cmd"><code>open-source-life serve --import {fileName}</code></pre>
										<div class="manifest-body"><StructuredValue value={job.manifest} /></div>
									{/if}
								</li>
							{/each}
						</ul>
					{:else if !error}
						<p class="hint-text">No exports.</p>
					{/if}
				</section>
			</div>
		{/if}
	</Disclosure>
{/if}

<style>
	.export-view, .list-section, .exp-list {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}
	.export-view {
		padding: 0 16px 16px;
		gap: 16px;
		overflow-wrap: anywhere;
	}
	h2 {
		margin: 0;
		font-size: 20px;
		font-weight: 600;
		line-height: 28px;
	}
	.export-buttons {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}
	.exp-card {
		gap: 8px;
	}
	.ec-top, .ec-actions, .ec-pills {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.ec-top {
		justify-content: space-between;
		font-size: 14px;
		font-weight: 500;
	}
	.ec-actions {
		justify-content: flex-end;
	}
	.ec-actions button[aria-expanded] {
		margin-right: auto;
	}
	.deploy-cmd {
		margin: 0;
		padding: 8px 10px;
		border-radius: 10px;
		background: var(--surface-container-low, rgba(127, 127, 127, 0.08));
		font-size: 12px;
		overflow-x: auto;
	}
	.manifest-body {
		max-height: 220px;
		overflow: auto;
	}
</style>
