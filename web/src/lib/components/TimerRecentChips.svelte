<script lang="ts">
	import type { TimeEntry } from '../time-tracking';
	import TimerTimeAction from './TimerTimeAction.svelte';

	interface Props {
		activities: TimeEntry[];
		nowMs: number;
		lastEndMs?: number | null;
		disabled?: boolean;
		onTintedSurface?: boolean;
		onLaunch: (entry: TimeEntry, startISO?: string) => void | Promise<void>;
	}

	let {
		activities,
		nowMs,
		lastEndMs = null,
		disabled = false,
		onTintedSurface = false,
		onLaunch
	}: Props = $props();

	function labelFor(entry: TimeEntry): string {
		return entry.description || entry.project || 'Untitled';
	}
</script>

{#if activities.length > 0}
	<div
		class="recent-activities"
		class:on-tinted={onTintedSurface}
		role="group"
		aria-label="Recent activities"
	>
		{#each activities as entry (entry.id)}
			{@const label = labelFor(entry)}
			<TimerTimeAction
				mode="start"
				{nowMs}
				{lastEndMs}
				{disabled}
				align="left"
				buttonClass="activity-pill"
				ariaLabel={`Start ${label}`}
				title={`Start ${label} — hold for earlier start time`}
				onCommit={(startISO) => onLaunch(entry, startISO)}
			>
				{#if entry.projectColor}
					<span class="activity-dot" style:background={entry.projectColor} aria-hidden="true"></span>
				{/if}
				<span class="activity-label">{label}</span>
			</TimerTimeAction>
		{/each}
	</div>
{/if}

<style>
	.recent-activities {
		display: flex;
		align-items: center;
		gap: 6px;
		overflow-x: auto;
		scrollbar-width: none;
		min-width: 0;
		padding: 1px 0;
	}

	.recent-activities::-webkit-scrollbar {
		display: none;
	}

	.recent-activities :global(.activity-pill) {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		max-width: 176px;
		height: 34px;
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-primary);
		font-size: 13px;
		font-weight: 500;
		white-space: nowrap;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.recent-activities.on-tinted :global(.activity-pill) {
		background: color-mix(in srgb, var(--bg-card) 72%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.recent-activities :global(.activity-pill:hover:not(:disabled)) {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.recent-activities :global(.activity-pill:active:not(:disabled)) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.activity-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.activity-label {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	@media (prefers-reduced-motion: reduce) {
		.recent-activities :global(.activity-pill) {
			transition: none;
		}
	}
</style>
