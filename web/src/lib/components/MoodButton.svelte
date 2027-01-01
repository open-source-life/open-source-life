<script lang="ts">
	import { hasCapability } from '$lib/registry/stream';
	import { appStore } from '$lib/state/store.svelte';
	import Icon from './Icon.svelte';
	import MoodSheet from './MoodSheet.svelte';

	interface Props {
		onClosed?: () => void;
	}

	let { onClosed }: Props = $props();

	let open = $state(false);

	let visible = $derived(
		appStore.canEdit && hasCapability(appStore.streamsById.get('mood'), 'create')
	);
	let latest = $derived(appStore.latestMood);
	let label = $derived(latest?.title || 'Mood');

	export function openSheet(): boolean {
		if (!visible) return false;
		open = true;
		return true;
	}

	export function dismissIfOpen(): boolean {
		if (!open) return false;
		open = false;
		onClosed?.();
		return true;
	}

	function handleSheetClose() {
		open = false;
		onClosed?.();
	}
</script>

{#if visible}
	<div class="mood-btn-wrap">
		<button
			type="button"
			class="mood-pill-btn"
			aria-label={latest ? `Mood: ${label} — open Feeling Wheel` : 'Log mood — open Feeling Wheel'}
			title={latest ? `Last feeling: ${label}` : 'Log mood'}
			onclick={() => (open = true)}
		>
			{#if latest?.color}
				<span class="mood-dot" style:background={latest.color} aria-hidden="true"></span>
			{:else}
				<span class="mood-icon" aria-hidden="true">
					<Icon name="smile" size={18} />
				</span>
			{/if}
			<span class="mood-label">{label}</span>
		</button>
		<MoodSheet {open} onClose={handleSheetClose} />
	</div>
{/if}

<style>
	.mood-btn-wrap {
		position: relative;
		display: inline-flex;
		align-items: center;
		flex-shrink: 0;
		pointer-events: auto;
	}

	.mood-pill-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-md);
		max-width: 152px;
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high);
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 560;
		line-height: 1;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.mood-pill-btn:hover {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.mood-pill-btn:active {
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.96);
	}

	.mood-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.mood-icon {
		display: inline-flex;
		color: var(--text-secondary);
		flex-shrink: 0;
	}

	.mood-label {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	@media (max-width: 479px) {
		.mood-pill-btn {
			max-width: 112px;
			padding: 0 12px;
			gap: 6px;
			font-size: 13px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.mood-pill-btn {
			transition: none;
		}
	}
</style>
