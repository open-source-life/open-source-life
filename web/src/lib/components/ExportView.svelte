<script lang="ts">
	import type { ExportJob } from '../api/types';
	import { formatExactTimestamp } from '../registry/formatting';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import Icon from './Icon.svelte';
	import SegmentedControl from './SegmentedControl.svelte';
	import Skeleton from './Skeleton.svelte';
	import StructuredValue from './StructuredValue.svelte';
	import Switch from './Switch.svelte';

	let open = $state(false);
	let jobs = $state.raw<ExportJob[] | null>(null);
	let detailsId = $state('');
	let retry = $state(0);
	let error = $state('');
	let creating = $state.raw<Promise<ExportJob>>();
	let importing = $state(false);
	let fileInput = $state<HTMLInputElement | null>(null);
	let exportKind = $state<'node' | 'data'>('node');
	let range = $state('selection');
	let includeHistory = $state(true);

	let available = $derived(Boolean(appStore.bootstrap && appStore.bootstrap.capabilities.exports !== false));
	let owner = $derived(available && appStore.isOwner);
	let streams = $derived(
		exportKind === 'data' && range === 'selection'
			? appStore.streams.filter((s) => !appStore.preferences.hiddenColumns.includes(s.id)).map((s) => s.id)
			: undefined
	);
	// The API interprets an empty streams array as all streams.
	let canCreate = $derived(owner && !creating && (exportKind === 'node' || streams?.length !== 0));

	function isNodeBundle(job: ExportJob): boolean {
		const m = job.manifest as Record<string, unknown> | undefined;
		return Boolean(m && (m.owner_only === true || m.format === 'open-source-life-node'));
	}

	$effect(() => {
		// Clear the previous user's or vault's exports and ignore in-flight writes on lock, logout, or vault switch.
		owner;
		available;
		appStore.vaultEpoch;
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
		appStore.vaultEpoch;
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
		const request =
			exportKind === 'node'
				? appStore.api.createExport({ kind: 'node' })
				: appStore.api.createExport({
						kind: 'data',
						streams,
						start: streams ? new Date(appStore.windowStartMs).toISOString() : null,
						end: streams ? new Date(appStore.windowEndMs).toISOString() : null,
						scope: 'all',
						include_history: includeHistory,
						formats: ['jsonl', 'csv']
					});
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
						<h2>New export</h2>
						<SegmentedControl
							label="Export type"
							items={[
								{ value: 'node', label: 'Full node' },
								{ value: 'data', label: 'Public data' }
							]}
							value={exportKind}
							onchange={(value) => (exportKind = value as 'node' | 'data')}
						/>
						{#if exportKind === 'node'}
							<p class="hint-text">Full backup ZIP for restore or deployment.</p>
						{:else}
							<SegmentedControl
								label="Export range"
								items={[{ value: 'selection', label: 'Current range' }, { value: 'archive', label: 'All records' }]}
								value={range}
								onchange={(value) => (range = value)}
							/>
							{#if streams}
								<div class="hint-text tabular">
									{#if streams.length}
										{formatExactTimestamp(new Date(appStore.windowStartMs).toISOString())} →
										{formatExactTimestamp(new Date(appStore.windowEndMs).toISOString())}
									{:else}
										Show a column to export.
									{/if}
								</div>
							{/if}
							<Switch bind:checked={includeHistory} label="Include history" class="check-row" />
							<p class="hint-text">Public ZIP (JSONL + CSV).</p>
						{/if}
						<div class="export-buttons">
							<button type="button" class="btn btn-primary export-action" disabled={!canCreate} onclick={createExport}>
								{creating ? 'Creating…' : exportKind === 'node' ? 'Export full node' : 'Create ZIP'}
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
								{@const nodeBundle = isNodeBundle(job)}
								{@const fileName = nodeBundle ? `open-source-life-node-${job.id}.zip` : `${job.id}.zip`}
								<li class="surface-card exp-card">
									<div class="ec-top">
										<time class="tabular" datetime={job.created_at}>{formatExactTimestamp(job.created_at)}</time>
										<div class="ec-pills">
											{#if nodeBundle}
												<span class="pill pill-info">Full node</span>
											{/if}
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
										{#if nodeBundle}
											<pre class="deploy-cmd"><code>open-source-life serve --import {fileName}</code></pre>
										{/if}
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
	.export-view :global(.check-row) {
		min-height: 48px;
		padding: 4px 2px;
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
