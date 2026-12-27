<script lang="ts">
	import { onMount } from 'svelte';
	import type { ProcessingStatus } from '../api/types';
	import { summarizeProcessing } from '../registry/processing';
	import { appStore } from '../state/store.svelte';
	import Disclosure from './Disclosure.svelte';
	import AgentAccess from './AgentAccess.svelte';
	import CollectorScripts from './CollectorScripts.svelte';
	import Icon from './Icon.svelte';
	import Skeleton from './Skeleton.svelte';

	const AUTO_COLLAPSE_IDLE_THRESHOLD = 6;
	const POLL_MS = 5000;

	let open = $state(false);
	let showIdle = $state(false);
	let data = $state<ProcessingStatus | null>(null);
	let error = $state('');
	let busyId = $state('');
	let allowance = $state(12);
	let savedAllowance = $state(12);
	let pending: AbortController | undefined;
	let lastRead = 0;
	let disposed = false;

	let summary = $derived(summarizeProcessing(data?.jobs ?? [], data?.host ?? ''));
	let hasSummariesJob = $derived(Boolean(data?.jobs.some((j) => j.id === 'summaries')));
	let collapseIdle = $derived(
		!showIdle && summary.sorted.length > AUTO_COLLAPSE_IDLE_THRESHOLD && summary.idleJobs.length > 0
	);
	let visibleJobs = $derived(collapseIdle ? summary.priorityJobs : summary.sorted);
	let allowanceDirty = $derived(allowance !== savedAllowance);

	async function refresh() {
		if (disposed || document.hidden || pending) return;
		const request = new AbortController();
		pending = request;
		try {
			const next = await appStore.api.getProcessing(request.signal);
			if (request.signal.aborted) return;
			data = next;
			lastRead = Date.now();
			const limit = next.jobs.find((j) => j.id === 'summaries')?.daily_limit ?? 12;
			if (!allowanceDirty) allowance = limit;
			savedAllowance = limit;
			error = '';
		} catch (e) {
			if (!request.signal.aborted) error = appStore.describeError(e);
		} finally {
			if (pending === request) pending = undefined;
		}
	}

	async function runAction(id: string, kind: 'pause' | 'resume' | 'retry' | 'configure') {
		if (busyId) return;
		busyId = id;
		pending?.abort();
		pending = undefined;
		try {
			if (kind === 'configure') {
				await appStore.api.controlProcessing(id, kind, { daily_limit: allowance });
			} else {
				await appStore.api.controlProcessing(id, kind);
			}
			lastRead = 0;
			await refresh();
		} catch (e) {
			error = appStore.describeError(e);
		} finally {
			busyId = '';
		}
	}

	function saveAllowance(e: SubmitEvent) {
		e.preventDefault();
		if (allowanceDirty && allowance != null) void runAction('summaries', 'configure');
	}

	onMount(() => {
		void refresh();
		const resume = () => {
			if (!busyId && (open || !lastRead)) void refresh();
		};
		document.addEventListener('visibilitychange', resume);
		return () => {
			disposed = true;
			pending?.abort();
			document.removeEventListener('visibilitychange', resume);
		};
	});

	let lastEpoch = appStore.vaultEpoch;
	$effect(() => {
		const epoch = appStore.vaultEpoch;
		if (epoch === lastEpoch) return;
		lastEpoch = epoch;
		pending?.abort();
		pending = undefined;
		data = null;
		error = '';
		busyId = '';
		lastRead = 0;
		void refresh();
	});

	$effect(() => {
		if (!open) return;
		if (!busyId && Date.now() - lastRead >= POLL_MS) void refresh();
		const timer = setInterval(() => {
			if (!busyId) void refresh();
		}, POLL_MS);
		return () => clearInterval(timer);
	});
</script>

<Disclosure
	title="Processing"
	status={error && !data ? 'Unavailable' : summary.summaryLabel}
	statusTone={error && !data ? 'warning' : summary.summaryTone}
	bind:open
>
	{#if open && error}
		<div class="proc-pad">
			<div class="notice-error notice-between" role="alert">
				<span>{error}</span>
				<button type="button" class="btn btn-sm" disabled={!!busyId} onclick={() => refresh()}>Refresh</button>
			</div>
		</div>
	{/if}

	{#if open && !data && !error}
		<Skeleton variant="rows" count={3} label="Loading workers" />
	{:else if open && data}
		{#if visibleJobs.length > 0}
			<ul class="list-reset proc-list">
				{#each visibleJobs as job (job.id)}
					{@const view = summary.metaById.get(job.id)!}
					<li class="proc-row" title={view.tooltip} aria-busy={busyId === job.id}>
						<span
							class="status-dot"
							class:dot-danger={view.tone === 'danger'}
							class:dot-warning={view.tone === 'warning'}
							class:dot-accent={view.tone === 'accent'}
							class:dot-success={view.tone === 'success'}
							class:dot-muted={view.tone === 'muted'}
							class:is-pulsing={view.pulsing}
							aria-hidden="true"
						></span>

						<div class="proc-info">
							<span class="proc-label">{job.label}</span>
							{#if view.subtitle}
								<span
									class="proc-sub"
									class:text-danger={view.tone === 'danger'}
									class:text-warning={view.tone === 'warning'}
								>
									{view.subtitle}
								</span>
							{/if}
						</div>

						<div class="proc-actions">
							{#if view.retryable}
								<button
									type="button"
									class="btn btn-icon btn-sm"
									disabled={!!busyId}
									title="Retry"
									aria-label={`Retry ${job.label}`}
									onclick={() => runAction(job.id, 'retry')}
								>
									<Icon name="rotate-ccw" size={18} />
								</button>
							{/if}
							{#if job.kind !== 'external'}<button
								type="button"
								class="btn btn-icon btn-sm"
								disabled={!!busyId}
								title={job.paused ? 'Resume' : 'Pause'}
								aria-label={`${job.paused ? 'Resume' : 'Pause'} ${job.label}`}
								onclick={() => runAction(job.id, job.paused ? 'resume' : 'pause')}
							>
								<Icon name={job.paused ? 'play' : 'pause'} size={18} />
							</button>{/if}
						</div>
					</li>
				{/each}
			</ul>
		{:else if !summary.sorted.length}
			<div class="proc-empty hint-text">No background jobs.</div>
		{/if}

		{#if summary.sorted.length > AUTO_COLLAPSE_IDLE_THRESHOLD && summary.idleJobs.length > 0}
			<button
				type="button"
				class="proc-toggle"
				aria-expanded={showIdle}
				onclick={() => (showIdle = !showIdle)}
			>
				{showIdle ? 'Hide idle' : `Show ${summary.idleJobs.length} idle`}
			</button>
		{/if}

		{#if hasSummariesJob}
			<form class="proc-footer" onsubmit={saveAllowance}>
				<label class="proc-limit-label" for="proc-daily-limit">Daily summaries</label>
				<div class="proc-limit-controls">
					<input
						id="proc-daily-limit"
						type="number"
						required
						min="0"
						max="10000"
						class="input control-sm proc-limit-input tabular"
						bind:value={allowance}
					/>
					<button
						type="submit"
						class="btn btn-sm btn-subtle"
						disabled={!allowanceDirty || allowance == null || !!busyId}
					>
						Save
					</button>
				</div>
			</form>
		{/if}
	{/if}
</Disclosure>
<AgentAccess />
<CollectorScripts onChanged={() => { lastRead = 0; void refresh(); }} />

<style>
	.proc-pad {
		padding: 12px 16px 0;
	}

	.proc-empty {
		padding: 14px 18px;
	}

	.proc-list {
		display: flex;
		flex-direction: column;
	}

	.proc-row {
		display: flex;
		align-items: center;
		gap: 12px;
		min-height: 56px;
		padding: 8px 12px 8px 18px;
		transition: background var(--motion-effect-fast);
	}

	.proc-row:hover {
		background: var(--bg-card-hover);
	}

	.proc-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 1px;
	}

	.proc-label {
		font-size: 14px;
		font-weight: 500;
		color: var(--text-primary);
		overflow-wrap: anywhere;
	}

	.proc-sub {
		font-size: 12px;
		line-height: 1.35;
		color: var(--text-muted);
		overflow-wrap: anywhere;
	}

	.proc-actions {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		flex-shrink: 0;
		color: var(--text-muted);
	}

	.proc-toggle {
		width: 100%;
		min-height: var(--control-h);
		padding: 8px 12px;
		border-radius: var(--radius-md);
		background: transparent;
		color: var(--text-muted);
		font-size: 12px;
		font-weight: 500;
		text-align: left;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.proc-toggle:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.proc-toggle:hover {
		background: var(--bg-card-hover);
		color: var(--text-primary);
	}

	.proc-footer {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 14px 18px;
		background: var(--bg-subtle);
	}

	.proc-limit-label {
		font-size: 12px;
		color: var(--text-secondary);
	}

	.proc-limit-controls {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.proc-limit-input {
		width: 68px;
		text-align: right;
	}
</style>
