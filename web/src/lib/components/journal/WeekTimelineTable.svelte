<script lang="ts">
	import {
		type DailyCellModel,
		type TrackEvent,
		type WeekTimelineModel
	} from '$lib/journal/model';
	import Icon from '../Icon.svelte';

	interface Props {
		timeline: WeekTimelineModel;
		onOpenEntry: (cell: DailyCellModel, entryIndex: number) => void;
		onEditMetrics?: () => void;
	}

	let { timeline, onOpenEntry, onEditMetrics }: Props = $props();

	let pickerOpen = $state(false);
	let cellMap = $derived.by(() => {
		const map = new Map<string, DailyCellModel>();
		for (const col of timeline.columns) {
			for (const cell of col.cells) map.set(cell.id, cell);
		}
		return map;
	});

	const HOURS = Array.from({ length: 24 }, (_, h) => `${String(h).padStart(2, '0')}:00`);

	let columnSizes = $derived.by(() => {
		const widths = timeline.tracks.map((t) => `max(8rem, ${t.width} * var(--lane-size))`);
		return {
			columns: widths.map((w) => `minmax(${w}, 1fr)`).join(' '),
			minimum: `calc(var(--rail) + ${widths.join(' + ')})`
		};
	});

	function openById(cellId: string, entryIndex: number) {
		const cell = cellMap.get(cellId);
		if (cell) onOpenEntry(cell, entryIndex);
	}

	function jumpToDay(dayIndex: number) {
		pickerOpen = false;
		const el = document.getElementById(`week-day-${dayIndex + 1}`);
		el?.scrollIntoView({ behavior: 'smooth', block: 'start' });
		el?.focus({ preventScroll: true });
	}
</script>

{#if timeline.hasClock}
	<figure id="all-data" class="all-data-figure">
		<figcaption class="clock-caption">
			<h2 id="all-data-title">All data</h2>
			<div class="clock-controls">
				{#if onEditMetrics}
					<button type="button" class="tonal-btn" onclick={onEditMetrics}>
						<Icon name="sliders" size={16} />
						<span>Metrics</span>
					</button>
				{/if}
				{#if timeline.startedCalendar.length >= 2}
					<div class="day-picker">
						<button
							type="button"
							class="tonal-btn picker-trigger"
							aria-expanded={pickerOpen}
							aria-label="Jump to day"
							onclick={() => (pickerOpen = !pickerOpen)}
						>
							<span>Day</span>
							<Icon name="chevron-down" size={16} />
						</button>
						{#if pickerOpen}
							<div class="picker-menu" role="menu">
								{#each timeline.startedCalendar as day, i (i)}
									<button
										type="button"
										role="menuitem"
										onclick={() => jumpToDay(i)}
									>
										{day.label}, {day.date}
									</button>
								{/each}
							</div>
						{/if}
					</div>
				{/if}
			</div>
		</figcaption>

		<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
		<div class="clock-scroll" role="region" aria-labelledby="all-data-title" tabindex="0">
			<table
				class="clock-table"
				aria-labelledby="all-data-title"
				style:--columns={columnSizes.columns}
				style:--minimum={columnSizes.minimum}
				style:--before={timeline.before}
				style:--after={timeline.after}
			>
				<thead>
					<tr>
						<th scope="col">Time</th>
						{#each timeline.columns as col, idx (idx)}
							<th scope="col" class="col-header col-tone-{idx % 3}">
								{col.name ?? col.metric?.name ?? ''}
							</th>
						{/each}
					</tr>
				</thead>
				<tbody>
					<tr class="hours">
						<th scope="row" aria-label="Local time" class="time-rail">
							{#each timeline.startedCalendar as day, i (i)}
								<div id="week-day-{i + 1}" tabindex="-1" class="day-block">
									<b>{day.label}<br />{day.date}</b>
									{#each HOURS as hour (hour)}
										<time>{hour}</time>
									{/each}
								</div>
							{/each}
						</th>
						{#each timeline.tracks as track, idx (idx)}
							<td class="track-col col-tone-{idx % 3}">
								{#each track.events as ev, ei (ei)}
									<button
										type="button"
										class="track-event"
										class:interval={!ev.isPoint}
										class:point={ev.isPoint}
										aria-haspopup="dialog"
										aria-label={ev.label}
										style:--start={ev.start}
										style:--span={ev.span}
										style:--lanes={ev.lanes}
										style:--lane={ev.lane}
										onclick={() => openById(ev.cellId, ev.entryIndex)}
									>
										<span class="event-label">
											<span>{ev.title}</span>
											{#if ev.shortDuration}
												<time datetime={ev.isoDuration}>{ev.shortDuration}</time>
											{/if}
										</span>
									</button>
								{/each}
							</td>
						{/each}
					</tr>
					{#if timeline.hasUntimed}
						<tr class="untimed-row">
							<th scope="row">No time</th>
							{#each timeline.tracks as track, idx (idx)}
								<td class="untimed-cell col-tone-{idx % 3}">
									{#each track.untimed as item, ui (ui)}
										{#if item.clickable && item.cellId != null && item.entryIndex != null}
											<button
												type="button"
												class="untimed-btn"
												aria-haspopup="dialog"
												onclick={() => openById(item.cellId!, item.entryIndex!)}
											>
												{item.text}
											</button>
										{:else}
											<div class="untimed-text">{item.text}</div>
										{/if}
									{/each}
								</td>
							{/each}
						</tr>
					{/if}
				</tbody>
			</table>
		</div>
	</figure>
{/if}

<style>
	.all-data-figure {
		--head-height: 48px;
		--hour: 72px;
		--rail: 3.75rem;
		--lane-size: 88px;
		--line: color-mix(in srgb, var(--text-muted) 14%, transparent);
		margin: 40px 0 0;
	}

	.clock-caption {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 12px;
		margin-bottom: 14px;
	}

	.clock-caption h2 {
		margin: 0;
		font-size: clamp(1.375rem, 3.5vw, 1.875rem);
		font-weight: 600;
		letter-spacing: -0.025em;
	}

	.clock-controls {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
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
		font: inherit;
		font-size: 0.875rem;
		font-weight: 560;
		text-decoration: none;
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

	.day-picker {
		position: relative;
	}

	.picker-menu {
		position: absolute;
		top: calc(100% + 6px);
		right: 0;
		z-index: 20;
		min-width: 11rem;
		display: grid;
		gap: 4px;
		padding: 8px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high);
		box-shadow: var(--shadow-md);
	}

	.picker-menu button {
		display: flex;
		align-items: center;
		width: 100%;
		min-height: 40px;
		padding: 6px 12px;
		border: 0;
		border-radius: 14px;
		background: transparent;
		color: var(--text-primary);
		font: inherit;
		font-size: 0.875rem;
		text-align: left;
		cursor: pointer;
	}

	.picker-menu button:hover {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.picker-menu button:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.clock-scroll {
		overflow-x: auto;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
	}

	.clock-table {
		display: block;
		width: 100%;
		min-width: var(--minimum);
		border-spacing: 0;
		font-variant-numeric: tabular-nums;
	}

	.clock-table thead,
	.clock-table tbody {
		display: block;
	}

	.clock-table tr {
		display: grid;
		grid-template-columns: var(--rail) var(--columns);
		min-width: min-content;
	}

	.clock-table thead th {
		display: flex;
		align-items: center;
		justify-content: center;
		height: var(--head-height);
		padding: 0 8px;
		background: var(--surface-container-high);
		color: var(--text-primary);
		font-size: 0.875rem;
		font-weight: 570;
	}

	.clock-table thead th:first-child,
	.time-rail,
	.untimed-row th {
		position: sticky;
		left: 0;
		z-index: 2;
	}

	.col-tone-0 {
		--col-accent: var(--md-sys-color-primary, #0056d2);
	}

	.col-tone-1 {
		--col-accent: var(--md-ext-teal, #006971);
	}

	.col-tone-2 {
		--col-accent: var(--md-sys-color-tertiary, #655688);
	}

	.col-header::before {
		content: '';
		display: inline-block;
		width: 8px;
		height: 8px;
		border-radius: 50%;
		margin-inline-end: 8px;
		background: var(--col-accent);
		flex: none;
	}

	.hours {
		--lead: calc(var(--before) * var(--hour) / 60);
		--tail: calc(var(--after) * var(--hour) / 60);
	}

	.time-rail {
		display: block;
		padding: var(--lead) 0 var(--tail);
		background: var(--bg-card);
		font-size: 0.75rem;
		font-weight: 460;
		color: var(--text-muted);
		text-align: center;
	}

	.day-block {
		position: relative;
		outline: none;
		contain: layout style;
	}

	.day-block b {
		position: absolute;
		inset: 1.5rem 0 auto;
		color: var(--osl-primary, var(--tone-accent));
		font-weight: 600;
		line-height: 1.25;
	}

	.day-block time {
		display: block;
		height: var(--hour);
		padding-top: 3px;
	}

	.day-block time:nth-of-type(6n + 1) {
		font-weight: 650;
		color: var(--text-primary);
	}

	.track-col {
		position: relative;
		padding: 0;
		contain: layout style;
		background-color: var(--bg-card);
		background-image: repeating-linear-gradient(var(--line) 0 1px, transparent 1px var(--hour));
		background-position: 0 var(--lead);
		background-size: 100% calc(100% - var(--lead) - var(--tail));
		background-repeat: no-repeat;
	}

	.track-event {
		--bar-top: calc(var(--lead) + var(--start) * var(--hour) / 60);
		--bar-height: calc(var(--span) * var(--hour) / 60);
		position: absolute;
		top: var(--bar-top);
		height: max(40px, var(--bar-height));
		left: calc(100% * var(--lane) / var(--lanes) + 2px);
		width: calc(100% / var(--lanes) - 4px);
		display: block;
		padding: 0;
		border: 0;
		border-radius: 12px;
		background: transparent;
		color: var(--text-primary);
		text-align: left;
		font: inherit;
		font-size: 0.8125rem;
		font-weight: 560;
		line-height: 1.3;
		cursor: pointer;
	}

	.track-event::before {
		content: '';
		position: absolute;
		inset: 0 0 auto;
		height: var(--bar-height);
		border-radius: inherit;
		background: color-mix(in srgb, var(--col-accent) 18%, var(--bg-card));
	}

	.track-event.point::before {
		height: 2px;
		background: var(--col-accent);
	}

	.track-event:hover {
		background: color-mix(in srgb, var(--col-accent) 10%, var(--bg-card));
	}

	.track-event:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
		z-index: 3;
	}

	.track-event.interval:hover::before {
		background: color-mix(in srgb, var(--col-accent) 28%, var(--bg-card));
	}

	.event-label {
		position: relative;
		z-index: 1;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 8px 10px;
	}

	.event-label > * {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.event-label time {
		font-size: 0.75rem;
		color: var(--col-accent);
	}

	.untimed-row th {
		display: flex;
		align-items: center;
		justify-content: center;
		padding: 12px 6px;
		background: var(--bg-card);
		border-top: 1px solid var(--border-subtle);
		font-size: 0.75rem;
		color: var(--text-muted);
	}

	.untimed-cell {
		padding: 8px;
		border-top: 1px solid var(--border-subtle);
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.untimed-btn {
		width: 100%;
		min-height: 36px;
		padding: 6px 10px;
		border: 0;
		border-radius: 10px;
		background: color-mix(in srgb, var(--col-accent) 14%, var(--bg-card));
		color: var(--text-primary);
		font: inherit;
		font-size: 0.8125rem;
		text-align: left;
		cursor: pointer;
	}

	.untimed-btn:hover {
		background: color-mix(in srgb, var(--col-accent) 24%, var(--bg-card));
	}

	.untimed-text {
		font-size: 0.8125rem;
		color: var(--text-muted);
		padding: 4px 6px;
	}
</style>
