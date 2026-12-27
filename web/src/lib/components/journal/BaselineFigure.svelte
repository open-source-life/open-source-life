<script lang="ts">
	import {
		dayLabel,
		formatDuration,
		formatTargetPrefix,
		formatValue,
		weekRange,
		type ParsedWeek
	} from '$lib/journal/model';

	interface Props {
		week: ParsedWeek;
		days: string[];
		onSelectWeek: (id: string) => void;
	}

	let { week, days, onSelectWeek }: Props = $props();

	let primary = $derived(week.metrics[0]);
	let rows = $derived.by(() => {
		if (!week.baseline?.length || !primary?.dailyTarget) return [];
		return week.baseline.map((row) => {
			const {scores = [], score, amount} = row;
			const total =
				primary.unit === 's' && amount != null
					? formatDuration(Math.round(amount / 60)) || '0m'
					: formatValue(amount, primary);
			const marks = days.map((name, j) => {
				const v = row.values[j];
				const state = v == null ? 'missing' : scores[j] ? 'met' : 'recorded';
				return { state, label: dayLabel(name, v, primary, j) };
			});
			return { ...row, score, total, marks };
		});
	});

	function handleClick(event: MouseEvent, id: string) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		onSelectWeek(id);
	}
</script>

{#if rows.length > 0 && primary}
	<figure class="baseline">
		<figcaption>
			Baseline{primary.goal == null ? '' : ` · ${formatTargetPrefix(primary.targetOp)}${formatValue(primary.goal, primary)}`}
		</figcaption>
		<ul>
			{#each rows as row (row.id)}
				<li>
					<a href="/{row.id}/" onclick={(e) => handleClick(e, row.id)}>
						<span class="week-meta">
							<span class="week-id">{row.id}</span>
							<time datetime={row.id.toUpperCase()}>{weekRange(row.start)}</time>
						</span>
						<span class="marks">
							{#each row.marks as mark, j (j)}
								<i class={mark.state} role="img" aria-label={mark.label} title={mark.label}></i>
							{/each}
						</span>
						<b>{formatValue(row.score)}/{primary.goalDays}</b>
						<span class="total">{row.total}</span>
					</a>
				</li>
			{/each}
		</ul>
	</figure>
{/if}

<style>
	.baseline {
		margin: 0;
		max-width: 68ch;
		container-type: inline-size;
		align-self: center;
	}

	figcaption {
		font-size: 1.125rem;
		font-weight: 580;
		letter-spacing: -0.015em;
		color: var(--text-primary);
	}

	ul {
		list-style: none;
		display: grid;
		grid-template-columns: fit-content(32%) minmax(7rem, 1fr) max-content fit-content(25%);
		align-items: center;
		gap: 3px 14px;
		padding: 0;
		margin: 14px 0 0;
		font-variant-numeric: tabular-nums;
	}

	li,
	a {
		display: grid;
		grid-template-columns: subgrid;
		grid-column: 1 / -1;
		align-items: center;
		gap: inherit;
	}

	a {
		padding: 16px 20px;
		border-radius: 6px;
		background: var(--bg-card);
		color: inherit;
		text-decoration: none;
		transition: background var(--motion-effect-fast);
	}

	li:first-child a {
		border-top-left-radius: var(--radius-lg);
		border-top-right-radius: var(--radius-lg);
	}

	li:last-child a {
		border-bottom-left-radius: var(--radius-lg);
		border-bottom-right-radius: var(--radius-lg);
	}

	a:hover {
		background: var(--bg-card-hover);
	}

	a:active {
		background: var(--bg-card-active);
	}

	a:focus-visible {
		position: relative;
		z-index: 2;
	}

	.week-meta {
		display: grid;
		gap: 0;
		font-size: 0.8125rem;
	}

	.week-id {
		color: var(--osl-primary, var(--tone-accent));
		font-weight: 600;
	}

	time {
		color: var(--text-muted);
	}

	.marks {
		display: grid;
		grid-template-columns: repeat(7, minmax(0, 1fr));
		gap: 4px;
	}

	.marks i {
		display: block;
		height: 12px;
		border-radius: 3px;
		background: color-mix(in srgb, var(--text-muted) 18%, transparent);
	}

	.marks .met {
		background: var(--osl-primary, var(--tone-accent));
	}

	.marks .missing {
		background: none;
		border: 1px dashed var(--text-muted);
	}

	b {
		font-weight: 600;
		color: var(--osl-primary, var(--tone-accent));
	}

	.total {
		text-align: right;
		color: var(--text-muted);
	}

	@container (width < 26rem) {
		ul {
			grid-template-columns: 1fr auto fit-content(40%);
			font-size: 0.875rem;
			column-gap: 8px;
		}
		a {
			row-gap: 8px;
		}
		.marks {
			grid-row: 2;
			grid-column: 1 / -1;
		}
		.marks i {
			height: 6px;
		}
	}
</style>
