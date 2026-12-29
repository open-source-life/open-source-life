<script lang="ts">
	import type { WikiEntry } from '../api/types';
	import {
		evaluateBaseView,
		formatBaseValue,
		parseObsidianBase,
		type BaseRow
	} from '../wiki/base';
	import { displayWikiName } from '../wiki/tree';

	interface Props {
		source: string;
		entries: WikiEntry[];
		onopen: (path: string) => void;
		initialView?: string;
		embedded?: boolean;
	}

	let { source, entries, onopen, initialView, embedded = false }: Props = $props();

	let base = $derived(parseObsidianBase(source));
	let viewIndex = $state(0);

	$effect(() => {
		const target = initialView?.trim().toLowerCase();
		const idx = target ? base.views.findIndex((v) => v.name.toLowerCase() === target) : 0;
		viewIndex = idx >= 0 ? idx : 0;
	});

	let activeView = $derived(base.views[viewIndex] ?? base.views[0]);
	let evaluated = $derived(evaluateBaseView(base, activeView, entries));
</script>

{#snippet renderValue(val: unknown)}
	{#if Array.isArray(val)}
		<span class="base-chips">
			{#each val.map(formatBaseValue).filter(Boolean) as chip}
				<span class="base-chip">{chip}</span>
			{/each}
		</span>
	{:else if typeof val === 'boolean'}
		<span class="base-bool" class:is-true={val}>{val ? '✓' : '—'}</span>
	{:else}
		<span>{formatBaseValue(val)}</span>
	{/if}
{/snippet}

{#snippet renderTable(rows: BaseRow[])}
	<div class="base-table-wrap">
		<table class="base-table">
			<thead>
				<tr>
					{#each evaluated.columns as col (col.key)}
						<th>{col.label}</th>
					{/each}
				</tr>
			</thead>
			<tbody>
				{#each rows as row (row.entry.path)}
					<tr>
						{#each evaluated.columns as col, idx (col.key)}
							<td>
								{#if idx === 0 || col.key === 'file.name' || col.key === 'file.basename'}
									<button type="button" class="base-link" onclick={() => onopen(row.entry.path)}>
										{formatBaseValue(row.values[col.key]) || displayWikiName(row.entry)}
									</button>
								{:else}
									{@render renderValue(row.values[col.key])}
								{/if}
							</td>
						{/each}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
{/snippet}

<div class="base-shell" class:is-embedded={embedded}>
	<div class="base-bar">
		<div class="base-views" role="tablist" aria-label="Base views">
			{#if base.views.length > 1}
				{#each base.views as view, idx (view.name + idx)}
					<button
						type="button"
						role="tab"
						class="base-tab"
						class:is-active={idx === viewIndex}
						aria-selected={idx === viewIndex}
						onclick={() => (viewIndex = idx)}
					>
						{view.name}
					</button>
				{/each}
			{:else}
				<span class="base-count tabular">{evaluated.rows.length}</span>
			{/if}
		</div>
	</div>

	{#if evaluated.rows.length === 0}
		<div class="base-empty">No matching notes</div>
	{:else if evaluated.groups.length > 0}
		{#each evaluated.groups as group (group.key)}
			<div class="base-group-head">
				<span>{group.key}</span>
				<span class="base-group-count tabular">{group.rows.length}</span>
			</div>
			{@render renderTable(group.rows)}
		{/each}
	{:else}
		{@render renderTable(evaluated.rows)}
	{/if}
</div>

<style>
	.base-shell {
		display: flex;
		flex-direction: column;
		gap: 14px;
		width: 100%;
		min-width: 0;
	}

	.base-shell.is-embedded {
		margin: 16px 0;
		padding: 14px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
	}

	.base-bar {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		flex-wrap: wrap;
	}

	.base-views {
		display: flex;
		align-items: center;
		gap: 4px;
		flex-wrap: wrap;
	}

	.base-tab {
		height: var(--btn-h-sm);
		padding: 0 16px;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		font-size: 14px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.base-tab:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.base-tab:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.base-tab.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}

	.base-count {
		font-size: 12px;
		font-weight: 600;
		padding: 4px 12px;
		border-radius: var(--radius-pill);
		background: var(--surface-container);
		color: var(--text-muted);
	}

	.base-empty {
		padding: 28px 16px;
		text-align: center;
		font-size: 13px;
		color: var(--text-muted);
	}

	.base-group-head {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 13px;
		font-weight: 600;
		color: var(--text-primary);
		margin-top: 6px;
	}

	.base-group-count {
		font-size: 11px;
		font-weight: 600;
		padding: 2px 8px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-muted);
	}

	/* Table — borderless M3 Expressive tonal rows */
	.base-table-wrap {
		width: 100%;
		overflow-x: auto;
		padding: 6px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
		-webkit-overflow-scrolling: touch;
	}

	.base-shell.is-embedded .base-table-wrap {
		background: var(--surface-container);
	}

	.base-table {
		width: 100%;
		border-collapse: separate;
		border-spacing: 0 3px;
		font-size: 13.5px;
		text-align: left;
	}

	.base-table th {
		padding: 8px 14px 6px;
		font-size: 12px;
		font-weight: 600;
		color: var(--text-muted);
		white-space: nowrap;
	}

	.base-table tbody tr {
		background: var(--bg-card);
		transition: background var(--motion-effect-fast);
	}

	.base-table tbody tr:hover {
		background: var(--surface-container-high);
	}

	.base-table td {
		padding: 11px 14px;
		color: var(--text-primary);
		vertical-align: middle;
	}

	.base-table tbody tr td:first-child {
		border-top-left-radius: var(--radius-xs);
		border-bottom-left-radius: var(--radius-xs);
	}

	.base-table tbody tr td:last-child {
		border-top-right-radius: var(--radius-xs);
		border-bottom-right-radius: var(--radius-xs);
	}

	.base-table tbody tr:first-child td:first-child {
		border-top-left-radius: var(--radius-md);
	}

	.base-table tbody tr:first-child td:last-child {
		border-top-right-radius: var(--radius-md);
	}

	.base-table tbody tr:last-child td:first-child {
		border-bottom-left-radius: var(--radius-md);
	}

	.base-table tbody tr:last-child td:last-child {
		border-bottom-right-radius: var(--radius-md);
	}

	.base-link {
		font-weight: 500;
		color: var(--accent);
		text-align: left;
		padding: 0;
	}

	.base-link:hover {
		text-decoration: underline;
	}

	.base-chips {
		display: inline-flex;
		flex-wrap: wrap;
		gap: 4px;
	}

	.base-chip {
		display: inline-flex;
		align-items: center;
		padding: 2px 8px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 12px;
		font-weight: 500;
		white-space: nowrap;
	}

	.base-bool {
		color: var(--text-faint);
		font-weight: 600;
	}

	.base-bool.is-true {
		color: var(--tone-success);
	}

	@media (prefers-reduced-motion: reduce) {
		.base-tab,
		.base-table tbody tr {
			transition: none;
		}
	}
</style>
