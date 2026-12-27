<script lang="ts">
	import {
		DAY_MS,
		formatValue,
		matchesArchiveQuery,
		weekRange,
		type ParsedWeek
	} from '$lib/journal/model';
	import { appStore } from '$lib/state/store.svelte';
	import Icon from '../Icon.svelte';

	type ArchiveFilter = 'all' | 'active' | 'reviewed';

	interface Props {
		weeks: ParsedWeek[];
		today?: number;
		onSelectWeek: (id: string) => void;
		onCopyUrl: (url: string) => void;
		onNewWeek?: () => void;
		onDeleteWeek?: (weekId: string) => Promise<void>;
	}

	let {
		weeks,
		today = Date.now(),
		onSelectWeek,
		onCopyUrl,
		onNewWeek,
		onDeleteWeek
	}: Props = $props();

	let searchQuery = $state('');
	let filterMode = $state<ArchiveFilter>('all');
	let searchInputEl: HTMLInputElement | undefined = $state();
	let confirmingDeleteId = $state<string | null>(null);
	let deletingId = $state<string | null>(null);

	function isReviewed(week: ParsedWeek): boolean {
		return Boolean(week.discussion?.trim());
	}

	function weekStatusBadge(week: ParsedWeek): { label: string; tone: 'current' | 'upcoming' | 'reviewed' } | null {
		if (today >= week.start && today < week.start + 7 * DAY_MS) {
			return { label: 'This week', tone: 'current' };
		}
		if (today < week.start) {
			return { label: 'Upcoming', tone: 'upcoming' };
		}
		if (isReviewed(week)) {
			return { label: 'Reviewed', tone: 'reviewed' };
		}
		return null;
	}

	function primarySummary(week: ParsedWeek): string {
		const m = week.metrics[0];
		if (!m) return '';
		if (m.dailyTarget != null && m.daysMet != null && m.goalDays) {
			return `${formatValue(m.daysMet)}/${m.goalDays} days`;
		}
		if (m.value != null) {
			return formatValue(m.value, m);
		}
		return '';
	}

	let reviewedCount = $derived(weeks.filter(isReviewed).length);
	let activeCount = $derived(weeks.length - reviewedCount);
	let showFilters = $derived(weeks.length > 1 && reviewedCount > 0 && activeCount > 0);

	let filtered = $derived(
		weeks.filter((w) => {
			if (filterMode === 'reviewed' && !isReviewed(w)) return false;
			if (filterMode === 'active' && isReviewed(w)) return false;
			return matchesArchiveQuery(w, searchQuery);
		})
	);

	let statusText = $derived.by(() => {
		const q = searchQuery.trim();
		if (!q && filterMode === 'all') return '';
		if (!filtered.length) return 'No matching hypotheses.';
		return weeks.length === 1 ? '1 hypothesis' : `${filtered.length} of ${weeks.length} hypotheses`;
	});

	function handleRowClick(event: MouseEvent, id: string) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		onSelectWeek(id);
	}

	function handleKeydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && !event.isComposing && filtered.length > 0) {
			const first = document.querySelector<HTMLAnchorElement>('#archive .archive-link');
			first?.focus();
		}
	}

	async function handleDeleteClick(weekId: string) {
		if (!onDeleteWeek || deletingId) return;
		if (confirmingDeleteId !== weekId) {
			confirmingDeleteId = weekId;
			return;
		}
		deletingId = weekId;
		try {
			await onDeleteWeek(weekId);
			confirmingDeleteId = null;
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			deletingId = null;
		}
	}
</script>

<section id="history" class="archive-section" tabindex="-1" aria-labelledby="history-heading">
	<div class="archive-intro">
		<div class="archive-title-group">
			<h2 id="history-heading">All hypotheses</h2>
			{#if weeks.length > 0}
				<span class="count-pill tabular">{weeks.length}</span>
			{/if}
		</div>

		<div class="archive-controls">
			{#if weeks.length > 0}
				<div class="archive-search">
					<span class="search-icon" aria-hidden="true"><Icon name="search" size={20} /></span>
					<input
						bind:this={searchInputEl}
						type="search"
						placeholder="Search"
						aria-label="Search hypotheses"
						enterkeyhint="search"
						bind:value={searchQuery}
						onkeydown={handleKeydown}
					/>
					{#if searchQuery}
						<button
							type="button"
							class="clear-btn"
							aria-label="Clear search"
							onclick={() => {
								searchQuery = '';
								searchInputEl?.focus();
							}}
						>
							<Icon name="x" size={18} />
						</button>
					{/if}
				</div>
			{/if}
			{#if onNewWeek}
				<button type="button" class="new-btn" onclick={() => onNewWeek?.()}>
					<Icon name="plus" size={18} />
					<span>New</span>
				</button>
			{/if}
		</div>
	</div>

	{#if showFilters}
		<div class="filter-bar" role="group" aria-label="Filter hypotheses">
			<button
				type="button"
				class="filter-chip"
				class:is-selected={filterMode === 'all'}
				aria-pressed={filterMode === 'all'}
				onclick={() => (filterMode = 'all')}
			>
				{#if filterMode === 'all'}<Icon name="check" size={14} />{/if}
				<span>All</span>
			</button>
			<button
				type="button"
				class="filter-chip"
				class:is-selected={filterMode === 'active'}
				aria-pressed={filterMode === 'active'}
				onclick={() => (filterMode = 'active')}
			>
				{#if filterMode === 'active'}<Icon name="check" size={14} />{/if}
				<span>In progress ({activeCount})</span>
			</button>
			<button
				type="button"
				class="filter-chip"
				class:is-selected={filterMode === 'reviewed'}
				aria-pressed={filterMode === 'reviewed'}
				onclick={() => (filterMode = 'reviewed')}
			>
				{#if filterMode === 'reviewed'}<Icon name="check" size={14} />{/if}
				<span>Reviewed ({reviewedCount})</span>
			</button>
		</div>
	{/if}

	{#if statusText}
		<p class="archive-meta" role="status">{statusText}</p>
	{/if}

	{#if filtered.length > 0}
		<div id="archive" class="archive-list">
			{#each filtered as week (week.id)}
				{@const badge = weekStatusBadge(week)}
				{@const summary = primarySummary(week)}
				<div class="archive-row">
					<div class="row-main">
						<span class="week-meta">
							<button
								type="button"
								class="week-id-btn"
								title="Copy link"
								aria-label="Copy link to hypothesis {week.id}"
								onclick={() => onCopyUrl(week.url)}
							>
								<span>
									{week.id}
									<span class="copy-ico" aria-hidden="true"><Icon name="copy" size={14} /></span>
								</span>
							</button>
							<time datetime={week.id.toUpperCase()}>{weekRange(week.start)}</time>
							{#if badge}
								<span class="status-pill" data-tone={badge.tone}>{badge.label}</span>
							{/if}
							{#if summary}
								<span class="metric-pill tabular">{summary}</span>
							{/if}
						</span>
						<a
							class="archive-link"
							href="/{week.id}/"
							onclick={(e) => handleRowClick(e, week.id)}
						>
							{week.title}
						</a>
						<p class="row-prediction">{week.hypothesis}</p>
					</div>

					<div class="row-trail">
						{#if onDeleteWeek}
							{#if confirmingDeleteId === week.id}
								<div class="row-delete-confirm" role="group" aria-label="Confirm delete {week.id}">
									<button
										type="button"
										class="row-confirm-btn danger"
										disabled={deletingId === week.id}
										onclick={() => void handleDeleteClick(week.id)}
									>
										{deletingId === week.id ? 'Deleting…' : 'Delete?'}
									</button>
									<button
										type="button"
										class="row-confirm-btn"
										disabled={deletingId === week.id}
										onclick={() => (confirmingDeleteId = null)}
									>
										Cancel
									</button>
								</div>
							{:else}
								<button
									type="button"
									class="row-action danger-hover"
									title="Delete {week.id}"
									aria-label="Delete hypothesis {week.id}"
									onclick={() => void handleDeleteClick(week.id)}
								>
									<Icon name="trash" size={16} />
								</button>
							{/if}
						{/if}
						<span class="row-arrow" aria-hidden="true"><Icon name="arrow-right" size={20} /></span>
					</div>
				</div>
			{/each}
		</div>
	{:else if weeks.length === 0}
		<div class="archive-empty">
			<p>No hypotheses yet.</p>
		</div>
	{/if}
</section>

<style>
	.archive-section {
		outline: none;
	}

	.archive-intro {
		display: flex;
		flex-direction: column;
		align-items: stretch;
		gap: 14px;
	}

	.archive-title-group {
		display: inline-flex;
		align-items: center;
		gap: 10px;
	}

	.count-pill {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 28px;
		height: 28px;
		padding: 0 10px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 0.875rem;
		font-weight: 620;
	}

	.archive-controls {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 10px;
		flex: 1;
		justify-content: flex-start;
	}

	@container journal (min-width: 580px) {
		.archive-intro {
			flex-direction: row;
			justify-content: space-between;
			align-items: center;
		}
		.archive-controls {
			justify-content: flex-end;
		}
		.archive-search {
			width: min(100%, 300px);
		}
	}

	h2 {
		margin: 0;
		font-size: clamp(1.5rem, 1.2rem + 1.4cqi, 2.125rem);
		font-weight: 600;
		line-height: 1.2;
		letter-spacing: -0.025em;
	}

	.archive-search {
		position: relative;
		display: flex;
		align-items: center;
		flex: 1;
		max-width: 320px;
	}

	.search-icon {
		position: absolute;
		left: 16px;
		display: inline-flex;
		color: var(--text-muted);
		pointer-events: none;
	}

	input {
		width: 100%;
		min-height: var(--btn-h-md);
		padding: 8px 48px 8px 50px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-primary);
		font: inherit;
		font-size: 1rem;
	}

	input:focus,
	input:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	input::-webkit-search-cancel-button {
		appearance: none;
	}

	input::placeholder {
		color: var(--text-muted);
	}

	.clear-btn {
		position: absolute;
		right: 8px;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-muted);
		cursor: pointer;
	}

	.clear-btn:hover {
		background: var(--state-hover);
	}

	.new-btn {
		flex-shrink: 0;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-md);
		padding: 0 24px 0 20px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font: inherit;
		font-size: 1rem;
		font-weight: 580;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.new-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.new-btn:active {
		background: var(--tonal-bg-active);
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.96);
	}

	.filter-bar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
		margin-top: 14px;
	}

	.filter-chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.875rem;
		font-weight: 550;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.filter-chip:hover {
		background: var(--bg-card-hover);
		color: var(--text-primary);
	}

	.filter-chip:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.filter-chip.is-selected {
		border-radius: var(--radius-btn-selected-sm);
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.archive-meta {
		margin: 12px 0 0;
		color: var(--text-muted);
		font-size: 0.9375rem;
	}

	.archive-list {
		display: grid;
		gap: 3px;
		margin-top: 20px;
	}

	.archive-row {
		position: relative;
		isolation: isolate;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 14px 20px;
		padding: 18px 20px;
		border-radius: 6px;
		background: var(--bg-card);
		contain: layout style;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	@container journal (min-width: 580px) {
		.archive-row {
			padding: 22px 28px;
		}
	}

	.archive-row:first-child {
		border-top-left-radius: var(--radius-xl);
		border-top-right-radius: var(--radius-xl);
	}

	.archive-row:last-child {
		border-bottom-left-radius: var(--radius-xl);
		border-bottom-right-radius: var(--radius-xl);
	}

	.archive-row:hover {
		background: var(--bg-card-hover);
	}

	.archive-row:active {
		background: var(--bg-card-active);
	}

	.archive-row:has(.archive-link:focus-visible) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-offset);
		z-index: 2;
	}

	.row-main {
		min-width: 0;
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.week-meta {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 6px 12px;
		font-size: 0.875rem;
	}

	.week-meta time {
		color: var(--text-muted);
	}

	.status-pill {
		display: inline-flex;
		align-items: center;
		padding: 2px 9px;
		border-radius: var(--radius-pill);
		font-size: 0.75rem;
		font-weight: 600;
		line-height: 1.4;
	}

	.status-pill[data-tone='current'] {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.status-pill[data-tone='upcoming'] {
		background: var(--md-sys-color-tertiary-container);
		color: var(--md-sys-color-on-tertiary-container);
	}

	.status-pill[data-tone='reviewed'] {
		background: var(--md-ext-teal-container);
		color: var(--md-ext-on-teal-container);
	}

	.metric-pill {
		display: inline-flex;
		align-items: center;
		padding: 2px 9px;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-secondary);
		font-size: 0.75rem;
		font-weight: 580;
		line-height: 1.4;
	}

	.week-id-btn {
		position: relative;
		z-index: 2;
		display: inline-flex;
		margin-inline-start: -8px;
		padding: 0;
		border: 0;
		border-radius: 10px;
		background: transparent;
		color: var(--osl-primary, var(--tone-accent));
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 580;
		font-variant-numeric: tabular-nums;
		cursor: pointer;
	}

	.week-id-btn > span {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-height: var(--btn-h-xs);
		padding: 4px 10px;
		border-radius: 10px;
	}

	.week-id-btn:hover > span {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.copy-ico {
		display: none;
	}

	.week-id-btn:hover .copy-ico,
	.week-id-btn:focus-visible .copy-ico {
		display: inline-flex;
	}

	.archive-link {
		color: var(--text-primary);
		font-size: clamp(1.0625rem, 3.6cqi, 1.25rem);
		font-weight: 560;
		line-height: 1.35;
		text-decoration: none;
	}

	.archive-link:focus-visible {
		outline: none;
	}

	.archive-link::after {
		content: '';
		position: absolute;
		inset: 0;
	}

	.row-prediction {
		margin: 0;
		color: var(--text-muted);
		font-size: 0.90625rem;
		line-height: 1.4;
		display: -webkit-box;
		-webkit-line-clamp: 1;
		line-clamp: 1;
		-webkit-box-orient: vertical;
		overflow: hidden;
	}

	.row-trail {
		position: relative;
		z-index: 2;
		display: inline-flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
	}

	.row-action {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-muted);
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.row-action:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.row-action.danger-hover:hover {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.row-action:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.row-delete-confirm {
		display: inline-flex;
		align-items: center;
		gap: 4px;
	}

	.row-confirm-btn {
		height: var(--btn-h-xs);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-secondary);
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 580;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.row-confirm-btn:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
	}

	.row-confirm-btn:hover:not(:disabled) {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.row-confirm-btn.danger {
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
	}

	.row-confirm-btn.danger:hover:not(:disabled) {
		background: var(--tone-danger-bg-hover);
	}

	.row-arrow {
		display: inline-flex;
		margin-inline-start: 4px;
		color: var(--osl-primary, var(--tone-accent));
		pointer-events: none;
	}

	.archive-empty {
		margin-top: 20px;
		padding: 28px;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
		color: var(--text-muted);
	}

	.archive-empty p {
		margin: 0;
	}
</style>
