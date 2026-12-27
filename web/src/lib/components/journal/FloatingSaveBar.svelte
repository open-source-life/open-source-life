<script lang="ts">
	import Icon from '../Icon.svelte';

	interface Props {
		visible: boolean;
		saving?: boolean;
		saveLabel?: string;
		discardLabel?: string;
		statusLabel?: string;
		error?: string;
		onSave: () => void;
		onDiscard: () => void;
	}

	let {
		visible,
		saving = false,
		saveLabel = 'Save',
		discardLabel = 'Discard',
		statusLabel = 'Unsaved changes',
		error = '',
		onSave,
		onDiscard
	}: Props = $props();

	$effect(() => {
		if (!visible || typeof window === 'undefined') return;
		const onKeydown = (event: KeyboardEvent) => {
			if (event.defaultPrevented || event.isComposing) return;
			if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === 's') {
				event.preventDefault();
				if (!saving) onSave();
			}
		};
		window.addEventListener('keydown', onKeydown);
		return () => window.removeEventListener('keydown', onKeydown);
	});
</script>

{#if visible}
	<div class="save-bar-wrap" role="region" aria-label="Unsaved edits">
		{#if error}
			<div class="save-bar-error" role="alert">
				<Icon name="alert" size={16} />
				<span>{error}</span>
			</div>
		{/if}
		<div class="save-bar-pill">
			<span class="save-status">
				<span class="status-dot" aria-hidden="true"></span>
				<span>{statusLabel}</span>
			</span>
			<div class="save-actions">
				<button
					type="button"
					class="bar-btn discard"
					disabled={saving}
					onclick={onDiscard}
				>
					{discardLabel}
				</button>
				<button
					type="button"
					class="bar-btn save"
					disabled={saving}
					onclick={onSave}
				>
					<Icon name="check" size={18} />
					<span>{saving ? 'Saving…' : saveLabel}</span>
				</button>
			</div>
		</div>
	</div>
{/if}

<style>
	.save-bar-wrap {
		position: sticky;
		bottom: 16px;
		z-index: 24;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 8px;
		margin-top: 28px;
		pointer-events: none;
		animation: bar-enter var(--motion-spatial-fast);
	}

	@keyframes bar-enter {
		from {
			opacity: 0;
			transform: translateY(14px) scale(0.95);
		}
		to {
			opacity: 1;
			transform: translateY(0) scale(1);
		}
	}

	.save-bar-error {
		pointer-events: auto;
		display: inline-flex;
		align-items: center;
		gap: 8px;
		max-width: min(100%, 36rem);
		padding: 10px 16px;
		border-radius: var(--radius-md);
		background: var(--md-sys-color-error-container);
		color: var(--md-sys-color-on-error-container);
		font-size: 0.875rem;
		font-weight: 540;
		line-height: 1.35;
	}

	.save-bar-pill {
		pointer-events: auto;
		display: inline-flex;
		align-items: center;
		flex-wrap: wrap;
		justify-content: center;
		gap: 8px 14px;
		max-width: 100%;
		padding: 8px 8px 8px 18px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.save-status {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 0.875rem;
		font-weight: 580;
		white-space: nowrap;
	}

	.status-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--md-sys-color-primary);
		flex-shrink: 0;
	}

	.save-actions {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.bar-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-pill);
		font: inherit;
		font-size: 0.9375rem;
		font-weight: 580;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.bar-btn:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.bar-btn.discard {
		background: transparent;
		color: var(--md-sys-color-on-primary-container);
	}

	.bar-btn.discard:hover:not(:disabled) {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 10%, transparent);
	}

	.bar-btn.save {
		background: var(--md-sys-color-primary);
		color: var(--md-sys-color-on-primary);
		padding-inline: 18px 22px;
	}

	.bar-btn.save:hover:not(:disabled) {
		background: var(--btn-primary-hover);
	}

	@media (prefers-reduced-motion: reduce) {
		.save-bar-wrap {
			animation: none;
		}
	}
</style>
