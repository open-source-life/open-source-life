<script lang="ts">
	import { untrack } from 'svelte';
	import { weekForTimestamp } from '../journal/model';
	import { journalStore } from '../journal/store.svelte';
	import { appStore } from '../state/store.svelte';
	import Icon from '../components/Icon.svelte';

	interface Props {
		timestampMs: number;
		active?: boolean;
		variant?: 'feed' | 'columns';
	}

	let { timestampMs, active = true, variant = 'feed' }: Props = $props();

	let lastRefresh = -1;
	let lastEpoch = appStore.vaultEpoch;

	$effect(() => {
		const epoch = appStore.vaultEpoch;
		const refresh = appStore.recordRefreshSignal;
		if (!active || !appStore.ready) return;
		untrack(() => {
			const epochChanged = epoch !== lastEpoch;
			const force = epochChanged || (lastRefresh !== -1 && refresh !== lastRefresh);
			lastEpoch = epoch;
			lastRefresh = refresh;
			void journalStore.load(force);
		});
	});

	const week = $derived(weekForTimestamp(journalStore.parsed, timestampMs));

	function openWeek(event: MouseEvent, id: string) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		journalStore.navigateToWeek(id);
	}
</script>

{#if week}
	<aside
		class="week-hypothesis-bar"
		class:is-columns={variant === 'columns'}
		aria-label="Week hypothesis"
		data-week-id={week.id}
	>
		<a
			class="week-hypothesis-card"
			href="/{week.id}/"
			onclick={(e) => openWeek(e, week.id)}
		>
			<span class="week-hypothesis-body">
				<strong class="week-title">{week.title}</strong>
				{#if week.hypothesis}
					<span class="week-prediction">{week.hypothesis}</span>
				{/if}
			</span>
			<span class="week-arrow" aria-hidden="true">
				<Icon name="arrow-right" size={18} />
			</span>
		</a>
	</aside>
{/if}

<style>
	.week-hypothesis-bar {
		flex: none;
		width: 100%;
		z-index: 8;
		background: var(--feed-bg, var(--bg-surface));
		padding: 14px 16px 6px;
	}

	.week-hypothesis-bar.is-columns {
		padding: 12px 16px;
	}

	.week-hypothesis-card {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 16px;
		width: 100%;
		max-width: 880px;
		margin: 0 auto;
		padding: 18px 22px;
		border-radius: var(--radius-xl);
		background: var(--md-sys-color-primary-container, var(--tone-accent-surface));
		color: var(--md-sys-color-on-primary-container, var(--tone-accent-on-container));
		text-decoration: none;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-shape);
	}

	.week-hypothesis-bar.is-columns .week-hypothesis-card {
		max-width: none;
		padding: 16px 22px;
	}

	.week-hypothesis-card:hover {
		background: var(--tone-accent-bg-hover);
	}

	.week-hypothesis-card:active {
		background: var(--tone-accent-bg-active);
		border-radius: var(--radius-md);
		transform: scale(0.992);
	}

	.week-hypothesis-card:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-offset);
	}

	.week-hypothesis-body {
		min-width: 0;
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 5px;
	}

	.week-title {
		font-size: 16px;
		font-weight: 620;
		line-height: 1.3;
		letter-spacing: -0.015em;
		color: inherit;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.week-prediction {
		font-size: 13.5px;
		line-height: 1.48;
		color: inherit;
		opacity: 0.84;
		display: -webkit-box;
		line-clamp: 2;
		-webkit-line-clamp: 2;
		-webkit-box-orient: vertical;
		overflow: hidden;
	}

	.week-arrow {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 36px;
		height: 36px;
		border-radius: var(--radius-pill);
		background: color-mix(in srgb, currentColor 10%, transparent);
		color: inherit;
		transition:
			background var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}

	.week-hypothesis-card:hover .week-arrow {
		background: color-mix(in srgb, currentColor 16%, transparent);
		transform: translateX(2px);
	}

	@media (max-width: 639px) {
		.week-prediction {
			line-clamp: 1;
			-webkit-line-clamp: 1;
		}
	}

	@media (min-width: 640px) {
		.week-hypothesis-bar {
			padding: 18px 24px 10px;
		}

		.week-hypothesis-bar.is-columns {
			padding: 12px 20px;
		}

		.week-hypothesis-card {
			padding: 22px 28px;
			gap: 20px;
		}

		.week-hypothesis-bar.is-columns .week-hypothesis-card {
			padding: 18px 26px;
		}

		.week-title {
			font-size: 18px;
			letter-spacing: -0.02em;
		}

		.week-prediction {
			font-size: 14.5px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.week-hypothesis-card,
		.week-arrow {
			transition: none;
		}
		.week-hypothesis-card:active,
		.week-hypothesis-card:hover .week-arrow {
			transform: none;
		}
	}
</style>
