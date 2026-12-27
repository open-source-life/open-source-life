<script lang="ts">
	import type { WorkspaceView } from '$lib/api/types';
	import { WORKSPACES } from '$lib/registry/workspaces';
	import Icon from './Icon.svelte';

	let {
		value,
		position,
		dragging = false,
		onchange
	}: {
		value: WorkspaceView;
		position: number;
		dragging?: boolean;
		onchange: (view: WorkspaceView) => void;
	} = $props();

	let clampedPos = $derived(Math.max(0, Math.min(WORKSPACES.length - 1, position)));
</script>

<nav class="bottom-nav" aria-label="Primary navigation">
	<div class="nav-track" style:--nav-count={WORKSPACES.length}>
		<span
			class="nav-pill-slot"
			class:is-dragging={dragging}
			aria-hidden="true"
			style:transform={`translate3d(${clampedPos * 100}%, 0, 0)`}
		>
			<span class="nav-pill"></span>
		</span>

		{#each WORKSPACES as item (item.value)}
			{@const selected = item.value === value}
			<button
				type="button"
				class="nav-item"
				class:is-selected={selected}
				aria-current={selected ? 'page' : undefined}
				onclick={() => onchange(item.value)}
			>
				<span class="nav-icon">
					<Icon name={item.mobileIcon} size={20} />
				</span>
				<span class="nav-label">{item.label}</span>
			</button>
		{/each}
	</div>
</nav>

<style>
	.bottom-nav {
		flex-shrink: 0;
		z-index: 40;
		padding: 6px max(12px, var(--safe-right)) calc(6px + var(--safe-bottom)) max(12px, var(--safe-left));
		background: var(--bg-canvas);
	}

	.nav-track {
		position: relative;
		display: grid;
		grid-template-columns: repeat(var(--nav-count, 4), minmax(0, 1fr));
		max-width: 520px;
		margin: 0 auto;
	}

	.nav-pill-slot {
		position: absolute;
		top: 0;
		left: 0;
		width: calc(100% / var(--nav-count, 4));
		height: 32px;
		display: flex;
		align-items: center;
		justify-content: center;
		pointer-events: none;
		will-change: transform;
		transition: transform var(--motion-spatial-default);
	}

	.nav-pill-slot.is-dragging {
		transition: none;
	}

	.nav-pill {
		width: 64px;
		height: 32px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
	}

	.nav-item {
		position: relative;
		z-index: 1;
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 4px;
		min-height: 52px;
		padding: 0 4px;
		border: 0;
		border-radius: var(--radius-md);
		color: var(--text-secondary);
		transition:
			color var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}

	.nav-item:active {
		transform: scale(0.95);
	}

	.nav-item.is-selected {
		color: var(--tonal-fg);
	}

	.nav-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 64px;
		height: 32px;
		border-radius: var(--radius-pill);
	}

	.nav-item:hover:not(.is-selected) .nav-icon {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.nav-label {
		font-size: 12px;
		font-weight: 500;
		line-height: 16px;
		letter-spacing: 0.01em;
	}

	.nav-item.is-selected .nav-label {
		font-weight: 600;
	}

	@media (min-width: 1024px) {
		.bottom-nav {
			display: none;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.nav-item {
			transition: none;
		}
	}
</style>
