<script lang="ts">
	import type { WikiEntry } from '../api/types';
	import {
		evaluateBaseView,
		formatBaseValue,
		parseObsidianBase,
		type BaseLayout,
		type BaseRow
	} from '../wiki/base';
	import { displayWikiName, resolveWikiTarget } from '../wiki/tree';
	import Icon from './Icon.svelte';

	interface Props {
		source: string;
		entries: WikiEntry[];
		fileUrl: (path: string) => string;
		onopen: (path: string) => void;
		initialView?: string;
		embedded?: boolean;
	}

	let { source, entries, fileUrl, onopen, initialView, embedded = false }: Props = $props();

	const LAYOUTS: { id: BaseLayout; label: string; icon: 'table' | 'layout-grid' | 'list' | 'columns' }[] = [
		{ id: 'table', label: 'Table', icon: 'table' },
		{ id: 'cards', label: 'Cards', icon: 'layout-grid' },
		{ id: 'list', label: 'List', icon: 'list' },
		{ id: 'kanban', label: 'Kanban', icon: 'columns' }
	];

	let base = $derived(parseObsidianBase(source));
	let viewIndex = $state(0);
	let layoutOverride = $state<BaseLayout | null>(null);

	$effect(() => {
		const target = initialView?.trim().toLowerCase();
		const idx = target ? base.views.findIndex((v) => v.name.toLowerCase() === target) : 0;
		viewIndex = idx >= 0 ? idx : 0;
		layoutOverride = null;
	});

	let activeView = $derived(base.views[viewIndex] ?? base.views[0]);
	let activeLayout = $derived<BaseLayout>(layoutOverride ?? activeView.type);
	let evaluated = $derived(evaluateBaseView(base, activeView, entries, activeLayout));
	let detailCols = $derived(evaluated.columns.filter((c) => c.key !== 'file.name' && c.key !== 'file.basename'));

	function coverUrl(row: BaseRow): string {
		if (!row.image) return '';
		if (/^https?:\/\//i.test(row.image)) return row.image;
		const hit = resolveWikiTarget(row.image, entries, row.entry.path);
		return hit ? fileUrl(hit.path) : '';
	}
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

{#snippet renderCard(row: BaseRow, omitKey?: string)}
	{@const cover = coverUrl(row)}
	<button type="button" class="base-card" onclick={() => onopen(row.entry.path)}>
		{#if cover}
			<img class="base-card-cover" src={cover} alt="" loading="lazy" />
		{/if}
		<div class="base-card-body">
			<span class="base-card-title">{displayWikiName(row.entry)}</span>
			{#each detailCols as col (col.key)}
				{@const val = row.values[col.key]}
				{#if col.key !== omitKey && val !== undefined && val !== null && val !== '' && (!Array.isArray(val) || val.length > 0)}
					<div class="base-card-prop">
						<span class="base-prop-key">{col.label}</span>
						<span class="base-prop-val">{@render renderValue(val)}</span>
					</div>
				{/if}
			{/each}
		</div>
	</button>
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

{#snippet renderList(rows: BaseRow[])}
	<div class="base-list">
		{#each rows as row (row.entry.path)}
			<button type="button" class="base-list-row" onclick={() => onopen(row.entry.path)}>
				<span class="base-list-title">{displayWikiName(row.entry)}</span>
				<span class="base-list-meta">
					{#each detailCols.slice(0, 3) as col (col.key)}
						{@const text = formatBaseValue(row.values[col.key])}
						{#if text}
							<span class="base-chip">{text}</span>
						{/if}
					{/each}
				</span>
			</button>
		{/each}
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
						onclick={() => {
							viewIndex = idx;
							layoutOverride = null;
						}}
					>
						{view.name}
					</button>
				{/each}
			{:else}
				<span class="base-count tabular">{evaluated.rows.length}</span>
			{/if}
		</div>

		<div class="base-layouts" role="group" aria-label="View layout">
			{#each LAYOUTS as item (item.id)}
				<button
					type="button"
					class="base-layout-btn"
					class:is-active={activeLayout === item.id}
					title={item.label}
					aria-label={item.label}
					aria-pressed={activeLayout === item.id}
					onclick={() => (layoutOverride = item.id)}
				>
					<Icon name={item.icon} size={15} />
				</button>
			{/each}
		</div>
	</div>

	{#if evaluated.rows.length === 0}
		<div class="base-empty">No matching notes</div>
	{:else if activeLayout === 'kanban'}
		<div class="base-kanban">
			{#each evaluated.groups as group (group.key)}
				<section class="base-lane">
					<header class="base-lane-head">
						<span class="base-lane-title">{group.key}</span>
						<span class="base-lane-count tabular">{group.rows.length}</span>
					</header>
					<div class="base-lane-cards">
						{#each group.rows as row (row.entry.path)}
							{@render renderCard(row, evaluated.groupKey)}
						{/each}
					</div>
				</section>
			{/each}
		</div>
	{:else if activeLayout === 'cards'}
		{#if evaluated.groups.length > 0}
			{#each evaluated.groups as group (group.key)}
				<div class="base-group-head">
					<span>{group.key}</span>
					<span class="base-lane-count tabular">{group.rows.length}</span>
				</div>
				<div class="base-cards">
					{#each group.rows as row (row.entry.path)}
						{@render renderCard(row, evaluated.groupKey)}
					{/each}
				</div>
			{/each}
		{:else}
			<div class="base-cards">
				{#each evaluated.rows as row (row.entry.path)}
					{@render renderCard(row)}
				{/each}
			</div>
		{/if}
	{:else if activeLayout === 'list'}
		{#if evaluated.groups.length > 0}
			{#each evaluated.groups as group (group.key)}
				<div class="base-group-head">
					<span>{group.key}</span>
					<span class="base-lane-count tabular">{group.rows.length}</span>
				</div>
				{@render renderList(group.rows)}
			{/each}
		{:else}
			{@render renderList(evaluated.rows)}
		{/if}
	{:else if evaluated.groups.length > 0}
		{#each evaluated.groups as group (group.key)}
			<div class="base-group-head">
				<span>{group.key}</span>
				<span class="base-lane-count tabular">{group.rows.length}</span>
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

	.base-layouts {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		padding: 0;
		border-radius: var(--radius-pill);
		background: transparent;
	}

	.base-layout-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border-radius: var(--radius-btn-inner);
		background: var(--surface-container-high, var(--bg-control));
		color: var(--md-sys-color-on-surface-variant, var(--text-secondary));
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.base-layout-btn:first-child {
		border-top-left-radius: var(--radius-pill);
		border-bottom-left-radius: var(--radius-pill);
	}

	.base-layout-btn:last-child {
		border-top-right-radius: var(--radius-pill);
		border-bottom-right-radius: var(--radius-pill);
	}

	.base-layout-btn:hover {
		background: var(--bg-hover);
		color: var(--md-sys-color-on-surface, var(--text-primary));
	}

	.base-layout-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.base-layout-btn.is-active {
		background: var(--md-sys-color-secondary);
		color: var(--md-sys-color-on-secondary);
		border-radius: var(--radius-pill);
	}

	.base-layout-btn.is-active:hover {
		background: color-mix(in srgb, var(--md-sys-color-on-secondary) 8%, var(--md-sys-color-secondary));
		color: var(--md-sys-color-on-secondary);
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

	/* Cards — borderless M3 Expressive tonal cards */
	.base-cards {
		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
		gap: 10px;
	}

	.base-card {
		display: flex;
		flex-direction: column;
		text-align: left;
		border-radius: var(--radius-lg);
		background: var(--surface-container-low);
		overflow: hidden;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-shape);
	}

	.base-shell.is-embedded .base-card,
	.base-lane .base-card {
		background: var(--bg-card);
	}

	.base-card:hover {
		background: var(--surface-container);
	}

	.base-card:active {
		border-radius: var(--radius-md);
		transform: scale(0.985);
	}

	.base-card-cover {
		width: 100%;
		aspect-ratio: 16 / 9;
		object-fit: cover;
		display: block;
	}

	.base-card-body {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 14px 16px;
	}

	.base-card-title {
		font-size: 14.5px;
		font-weight: 600;
		color: var(--text-primary);
		line-height: 1.3;
	}

	.base-card-prop {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 10px;
		font-size: 12.5px;
	}

	.base-prop-key {
		color: var(--text-muted);
		flex: none;
	}

	.base-prop-val {
		color: var(--text-primary);
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		text-align: right;
	}

	/* List — M3 Expressive segmented tonal list (zero dividers) */
	.base-list {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}

	.base-list-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		width: 100%;
		min-height: 48px;
		padding: 10px 16px;
		border-radius: var(--radius-xs);
		background: var(--surface-container-low);
		text-align: left;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-shape);
	}

	.base-list-row:first-child {
		border-top-left-radius: var(--radius-lg);
		border-top-right-radius: var(--radius-lg);
	}

	.base-list-row:last-child {
		border-bottom-left-radius: var(--radius-lg);
		border-bottom-right-radius: var(--radius-lg);
	}

	.base-shell.is-embedded .base-list-row {
		background: var(--bg-card);
	}

	.base-list-row:hover {
		background: var(--surface-container);
	}

	.base-list-row:active {
		border-radius: var(--radius-md);
		transform: scale(0.99);
	}

	.base-list-title {
		font-size: 14px;
		font-weight: 500;
		color: var(--text-primary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.base-list-meta {
		display: flex;
		align-items: center;
		gap: 6px;
		flex-wrap: wrap;
		justify-content: flex-end;
	}

	/* Kanban */
	.base-kanban {
		display: flex;
		align-items: flex-start;
		gap: 12px;
		overflow-x: auto;
		padding-bottom: 8px;
		-webkit-overflow-scrolling: touch;
	}

	.base-lane {
		flex: 0 0 264px;
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 12px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low);
	}

	.base-lane-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 2px 4px;
	}

	.base-lane-title {
		font-size: 13.5px;
		font-weight: 600;
		color: var(--text-primary);
	}

	.base-lane-count {
		font-size: 11px;
		font-weight: 600;
		padding: 2px 8px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-muted);
	}

	.base-lane-cards {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	/* Shared chips & booleans */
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
		.base-layout-btn,
		.base-card,
		.base-list-row,
		.base-table tbody tr {
			transition: none;
		}
	}
</style>
