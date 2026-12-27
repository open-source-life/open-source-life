<script lang="ts">
	import Icon from './Icon.svelte';

	let {
		active = false,
		progress = 0,
		anchorY = 180,
		willCommit = false
	}: {
		active?: boolean;
		progress?: number;
		anchorY?: number;
		willCommit?: boolean;
	} = $props();

	let shiftX = $derived(active ? Math.min(20, progress * 34) - 12 : -56);
	let scale = $derived(active ? 0.78 + Math.min(1, progress * 1.4) * 0.22 : 0.7);
</script>

{#if active}
	<div
		class="m3-back-pill"
		class:is-ready={willCommit}
		aria-hidden="true"
		style:top={`${anchorY}px`}
		style:opacity={Math.min(1, progress * 3.2)}
		style:transform={`translate3d(${shiftX}px, -50%, 0) scale(${scale})`}
	>
		<Icon name="arrow-left" size={18} />
	</div>
{/if}

<style>
	.m3-back-pill {
		position: absolute;
		left: 0;
		z-index: 40;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-highest, var(--bg-elevated));
		color: var(--text-primary);
		box-shadow: var(--shadow-md);
		pointer-events: none;
		will-change: transform, width, background-color;
		transition:
			width var(--motion-spatial-fast),
			background-color var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.m3-back-pill.is-ready {
		width: 56px;
		background: var(--md-sys-color-primary-container, var(--tonal-bg));
		color: var(--md-sys-color-on-primary-container, var(--tonal-fg));
		border-radius: var(--radius-lg);
	}
</style>
