<script lang="ts">
	import {
		buildMetricChart,
		formatValue,
		summaryLabel as getSummaryLabel,
		type MeasuredMetric
	} from '$lib/journal/model';

	interface Props {
		metric: MeasuredMetric;
		prior?: MeasuredMetric;
		days: string[];
		secondary?: boolean;
	}

	let { metric, prior, days, secondary = false }: Props = $props();

	let model = $derived(buildMetricChart(metric, prior, days));
	let summaryText = $derived(getSummaryLabel(metric.summary, metric.scope));
	let isStatCard = $derived(model.chart === 'none');
	let weeklyProgress = $derived.by(() => {
		if (!isStatCard || metric.target == null || metric.value == null) return null;
		if (metric.target <= 0 || metric.value < 0) return null;
		const pct = Math.max(0, Math.min(100, (metric.value / metric.target) * 100));
		return pct;
	});
</script>

<figure
	class="metric-card"
	class:is-secondary={secondary}
	class:is-stat={isStatCard}
	data-chart={model.chart}
>
	<figcaption>
		<span class="card-title">{metric.name}</span>
		<div class="metric-value">
			{#if metric.dailyTarget != null}
				<strong class="result">{formatValue(metric.daysMet)}/{metric.goalDays}</strong>
				<span>days</span>
			{:else}
				<strong class="result">{formatValue(metric.value, metric)}</strong>
				<span>{summaryText}</span>
			{/if}
		</div>
		{#if model.comparison != null}
			<div class="target" class:is-met={metric.targetMet === true}>
				<span>{model.comparisonLabel}</span>
				<strong>{model.comparisonPrefix}{formatValue(model.comparison, metric)}</strong>
			</div>
		{/if}
		{#if metric.dailyTarget != null && metric.value != null}
			<span class="aggregate">{formatValue(metric.value, metric)} {summaryText}</span>
		{:else if isStatCard && weeklyProgress != null}
			<div class="stat-progress" aria-hidden="true">
				<div class="stat-progress-fill" style:width="{weeklyProgress}%"></div>
			</div>
		{/if}
	</figcaption>

	{#if !isStatCard}
		<div class="chart" style:--zero={model.zeroFraction} style:--scale={model.scale}>
			{#if model.linePath}
				<svg
					class="plot"
					viewBox="0 0 {days.length - 1} 1"
					preserveAspectRatio="none"
					aria-hidden="true"
				>
					<path
						d={model.linePath}
						fill="none"
						stroke="currentColor"
						stroke-width="2.5"
						vector-effect="non-scaling-stroke"
					/>
				</svg>
			{/if}
			{#each model.bars as bar, idx (idx)}
				<div
					class="day"
					class:unrecorded={bar.unrecorded}
					class:negative={bar.negative}
					style:--v={bar.height}
					title={bar.tooltip}
				>
					{bar.dayLabel}
					<b data-short={bar.shortLabel ?? undefined}>{bar.label}</b>
					{#if bar.showMark}<i></i>{/if}
				</div>
			{/each}
		</div>
	{/if}
</figure>

<style>
	.metric-card {
		--accent-c: var(--md-sys-color-primary, #0056d2);
		--fill-c: var(--md-sys-color-primary-container, #dae2ff);
		--on-fill-c: var(--md-sys-color-on-primary-container, #0040a1);
		flex: 1 1 min(100%, 20rem);
		margin: 0;
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 15rem), 1fr));
		align-items: center;
		align-content: space-between;
		gap: 22px clamp(24px, 4vw, 48px);
		min-width: 0;
		padding: clamp(24px, 3vw, 32px);
		border-radius: var(--radius-xl);
		background: var(--fill-c);
		color: var(--on-fill-c);
		container-type: inline-size;
	}

	.metric-card.is-stat {
		grid-template-columns: minmax(0, 1fr);
		align-content: center;
	}

	.stat-progress {
		grid-column: 1 / -1;
		height: 8px;
		margin-top: 6px;
		border-radius: var(--radius-pill);
		background: color-mix(in srgb, var(--on-fill-c) 14%, transparent);
		overflow: hidden;
	}

	.stat-progress-fill {
		height: 100%;
		border-radius: var(--radius-pill);
		background: var(--accent-c);
		transition: width 220ms cubic-bezier(0.2, 0, 0, 1);
	}

	.metric-card.is-secondary {
		--accent-c: var(--md-sys-color-tertiary, #655688);
		--fill-c: var(--md-sys-color-tertiary-container, #e9ddff);
		--on-fill-c: var(--md-sys-color-on-tertiary-container, #4d3f6f);
	}

	.metric-card.is-secondary[data-chart='line'] {
		--accent-c: var(--md-ext-teal, #006971);
		--fill-c: var(--md-ext-teal-container, #a3eff8);
		--on-fill-c: var(--md-ext-on-teal-container, #002023);
	}

	figcaption {
		display: grid;
		grid-template-columns: 1fr fit-content(45%);
		align-items: baseline;
		gap: 8px 12px;
		min-width: 0;
	}

	.card-title {
		font-size: clamp(1.125rem, 6.2cqi, 1.45rem);
		line-height: 1.2;
		font-weight: 590;
		letter-spacing: -0.02em;
	}

	.metric-value {
		grid-area: 2 / 1;
		display: flex;
		align-items: baseline;
		flex-wrap: wrap;
		gap: 0 8px;
		color: var(--accent-c);
		font-size: clamp(0.875rem, 4.4cqi, 1rem);
	}

	.result {
		font-size: clamp(2rem, 12cqi, 3rem);
		font-weight: 560;
		line-height: 1.12;
		letter-spacing: -0.035em;
		font-variant-numeric: tabular-nums;
	}

	.aggregate {
		grid-column: 1 / -1;
		font-size: 0.9375rem;
		font-variant-numeric: tabular-nums;
	}

	.target {
		display: contents;
		text-align: right;
	}

	.target span {
		grid-area: 1 / 2;
		color: var(--accent-c);
		font-size: clamp(0.8125rem, 4.2cqi, 0.9375rem);
	}

	.target strong {
		grid-area: 2 / 2;
		font-size: clamp(1.375rem, 7.5cqi, 1.75rem);
		letter-spacing: -0.02em;
		font-weight: 510;
		font-variant-numeric: tabular-nums;
	}

	.chart {
		--base-height: clamp(72px, 24cqi, 110px);
		--height: calc(var(--base-height) * var(--scale));
		--label-size: clamp(0.6875rem, 4cqi, 0.9375rem);
		display: grid;
		grid-template-columns: repeat(7, minmax(0, 1fr));
		position: relative;
		margin-top: calc(1.5em + 8px);
		font-size: var(--label-size);
		font-variant-numeric: tabular-nums;
	}

	.day {
		display: block;
		position: relative;
		text-align: center;
		padding-top: calc(var(--height) + 8px);
		color: var(--accent-c);
	}

	.day b {
		position: absolute;
		inset-inline: 0;
		bottom: calc(100% - var(--height) * (1 - var(--v)) + 6px);
		text-align: center;
		color: var(--on-fill-c);
		font-weight: 555;
		white-space: nowrap;
	}

	.day i {
		display: block;
		position: absolute;
		inset-inline: 0;
		margin-inline: auto;
		top: calc(var(--height) * (1 - var(--v)));
		height: calc(var(--height) * (var(--v) - var(--zero)));
		width: min(57%, 48px);
		border-radius: 20px 20px 5px 5px;
		background: var(--accent-c);
	}

	[data-chart='bar'] .negative i {
		top: calc(var(--height) * (1 - var(--zero)));
		height: calc(var(--height) * (var(--zero) - var(--v)));
		border-radius: 5px 5px 20px 20px;
	}

	[data-chart='bar'] .negative b {
		bottom: calc(100% - var(--height) * (1 - var(--zero)) + 6px);
	}

	.day b[data-short] {
		font-size: 0;
	}

	.day b[data-short]::after {
		content: attr(data-short);
		font-size: var(--label-size);
	}

	.day.unrecorded b {
		visibility: hidden;
	}

	.day.unrecorded i {
		background: transparent;
		border: 1px dashed color-mix(in srgb, var(--on-fill-c) 32%, transparent);
	}

	.plot {
		display: block;
		position: absolute;
		height: var(--height);
		width: calc(100% * 6 / 7);
		left: calc(100% / 14);
		overflow: visible;
		color: var(--accent-c);
	}

	[data-chart='line'] .day i {
		width: 2px;
		background: color-mix(in srgb, var(--on-fill-c) 16%, transparent);
	}

	[data-chart='line'] .day i::before {
		content: '';
		position: absolute;
		top: 0;
		left: 50%;
		transform: translate(-50%, -50%);
		width: 11px;
		height: 11px;
		border-radius: 50%;
		background: currentColor;
	}

	[data-chart='line'] .day b {
		margin-bottom: 5px;
	}
</style>
