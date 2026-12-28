<script lang="ts">
	import {
		formatValue,
		summaryLabel,
		type DailyCellModel,
		type WeekTimelineModel
	} from '$lib/journal/model';
	import Icon from '../Icon.svelte';

	interface Props {
		timeline: WeekTimelineModel;
		onOpenCell: (cell: DailyCellModel) => void;
		onEditMetrics?: () => void;
	}

	let { timeline, onOpenCell, onEditMetrics }: Props = $props();
	let cols = $derived(timeline.highlightColumns ?? timeline.columns);

	function columnSubtitle(col: WeekTimelineModel['columns'][number]): string {
		if (!col.metric) return '';
		const summary =
			col.metric.value == null
				? ''
				: `${formatValue(col.metric.value, col.metric)} ${summaryLabel(col.metric.summary, col.metric.scope)}`;
		const sourceName =
			col.name && col.name.trim().toLowerCase() !== col.metric.name.trim().toLowerCase()
				? col.name
				: '';
		return [sourceName, summary].filter(Boolean).join(' · ');
	}
</script>

<figure id="highlights" class="highlights-figure">
	<figcaption>
		<h3 id="highlights-title">Highlighted data</h3>
		{#if onEditMetrics}
			<button type="button" class="tonal-btn" onclick={onEditMetrics}>
				<Icon name="sliders" size={16} />
				<span>Metrics</span>
			</button>
		{/if}
	</figcaption>
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<div class="source-grid" tabindex="0" role="region" aria-labelledby="highlights-title">
		<table aria-labelledby="highlights-title">
			<thead>
				<tr>
					<th scope="col">Day</th>
					{#each cols as col, idx (idx)}
						{#if col.metric}
							{@const sub = columnSubtitle(col)}
							<th scope="col">
								{col.metric.name}
								{#if sub}<small>{sub}</small>{/if}
							</th>
						{:else}
							<th scope="col">{col.name}</th>
						{/if}
					{/each}
				</tr>
			</thead>
			<tbody>
				{#each timeline.calendar as day, dayIndex (dayIndex)}
					<tr>
						<th scope="row">
							{day.label}
							<small>{day.date}</small>
						</th>
						{#each cols as col, colIndex (colIndex)}
							{@const cell = col.cells[dayIndex]}
							{#if cell.entries.length === 0}
								{#if cell.reading}
									<td>{cell.reading}</td>
								{:else}
									<td class="empty" aria-label="No records">—</td>
								{/if}
							{:else}
								<td>
									<button
										type="button"
										aria-haspopup="dialog"
										onclick={() => onOpenCell(cell)}
									>
										{#if cell.hasMedia}
											<span class="attach-icon" aria-hidden="true">
												<Icon name="paperclip" size={16} />
											</span>
										{/if}
										<span>{cell.displayLabel}</span>
										{#if cell.moreCount > 0}
											<small>+{cell.moreCount}</small>
										{/if}
									</button>
								</td>
							{/if}
						{/each}
					</tr>
				{/each}
			</tbody>
		</table>
	</div>
</figure>

<style>
	.highlights-figure {
		margin: 32px 0 0;
	}

	figcaption {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		margin-bottom: 12px;
	}

	h3 {
		margin: 0;
		font-size: clamp(1.125rem, 3.5vw, 1.375rem);
		font-weight: 570;
		letter-spacing: -0.02em;
	}

	.tonal-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 0.875rem;
		font-weight: 540;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.tonal-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.tonal-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.source-grid {
		--rail: 4.75rem;
		overflow: auto;
		border-radius: var(--radius-xl);
		scroll-padding-inline-start: var(--rail);
		scroll-snap-type: x proximity;
		background: var(--bg-card);
	}

	table {
		width: 100%;
		border-spacing: 0;
		font-variant-numeric: tabular-nums;
		font-size: 0.9375rem;
	}

	th,
	td {
		padding: 0;
		background: var(--bg-card);
		text-align: center;
	}

	th {
		min-width: 9rem;
		padding: 16px 18px;
		font-weight: 570;
	}

	thead small {
		white-space: nowrap;
	}

	th:not(:first-child) {
		scroll-snap-align: start;
	}

	th:first-child {
		position: sticky;
		left: 0;
		z-index: 1;
		min-width: var(--rail);
		width: var(--rail);
	}

	thead th {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	thead th small {
		color: var(--tone-accent-muted);
	}

	small {
		display: block;
		font-size: 0.8125rem;
		font-weight: 440;
		color: var(--text-muted);
	}

	td button {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		width: 100%;
		min-height: 52px;
		padding: 14px 16px;
		border: 0;
		border-radius: 14px;
		background: transparent;
		color: inherit;
		font: inherit;
		cursor: pointer;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	td button:hover,
	td button:focus-visible {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	td button:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	td button:hover .attach-icon,
	td button:focus-visible .attach-icon {
		color: var(--tonal-fg);
	}

	td button:hover small,
	td button:focus-visible small {
		background: color-mix(in srgb, var(--tonal-fg) 14%, transparent);
		color: var(--tonal-fg);
	}

	td span {
		display: -webkit-box;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
		min-width: 0;
		line-height: 1.25;
	}

	.attach-icon {
		display: inline-flex;
		color: var(--osl-primary, var(--tone-accent));
		flex: none;
	}

	td small {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
		padding: 2px 6px;
		border-radius: 12px;
		font-weight: 560;
		white-space: nowrap;
	}

	.empty {
		color: var(--text-muted);
	}
</style>
