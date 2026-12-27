<script lang="ts">
	import { attachBottomSheetDismiss, type BottomSheetState } from '../expressive-gestures';
	import { settleSpring } from '../motion';
	import { appStore, type ExitGuardId } from '../state/store.svelte';
	import Icon from './Icon.svelte';

	interface Props {
		guardId?: ExitGuardId;
		active?: boolean;
		title?: string;
		message?: string;
		dirty?: boolean;
		confirmLabel?: string;
		cancelLabel?: string;
		onDefaultDiscard?: () => void;
	}

	let {
		guardId,
		active = true,
		title = 'Exit note editor?',
		message,
		dirty = false,
		confirmLabel,
		cancelLabel = 'Keep editing',
		onDefaultDiscard
	}: Props = $props();

	let dialogEl: HTMLDialogElement | undefined = $state();
	let pending = $state<(() => void) | null>(null);
	let sheetState = $state<BottomSheetState>({ dragging: false, offsetY: 0, progress: 0, willDismiss: false });

	let open = $derived(pending !== null);
	let resolvedMessage = $derived(
		message ?? (dirty ? 'You have unsaved changes. Leave without saving?' : 'Leave note editing mode?')
	);
	let resolvedConfirmLabel = $derived(confirmLabel ?? (dirty ? 'Discard & exit' : 'Exit editing'));

	const headingId = `confirm-sheet-title-${Math.random().toString(36).slice(2, 8)}`;
	const descId = `confirm-sheet-desc-${Math.random().toString(36).slice(2, 8)}`;

	export function requestExit(onApprove: () => void) {
		pending = onApprove;
	}

	export function dismiss() {
		pending = null;
	}

	export function isOpen(): boolean {
		return pending !== null;
	}

	$effect(() => {
		if (!active) pending = null;
	});

	$effect(() => {
		if (!guardId || !active) return;
		return appStore.registerExitGuard(guardId, {
			isDirty: () => dirty,
			requestExit: (proceed) => {
				pending = () => {
					onDefaultDiscard?.();
					proceed();
				};
			}
		});
	});

	$effect(() => {
		if (!dialogEl) return;
		if (open) {
			if (!dialogEl.open) {
				if (typeof dialogEl.showModal === 'function') dialogEl.showModal();
				else dialogEl.setAttribute('open', '');
			}
		} else if (dialogEl.open || dialogEl.hasAttribute('open')) {
			if (typeof dialogEl.close === 'function') dialogEl.close();
			else dialogEl.removeAttribute('open');
		}
	});

	$effect(() => {
		if (!dialogEl) return;
		return attachBottomSheetDismiss(dialogEl, {
			isEnabled: () => open,
			handleSelector: '.cs-head, .cs-handle-bar',
			mouseMaxWidth: 767,
			onState: (next) => {
				sheetState = next;
			},
			onDismiss: () => {
				sheetState = { dragging: false, offsetY: 0, progress: 0, willDismiss: false };
				dismiss();
			},
			onCancel: (prev) => {
				if (dialogEl && Math.abs(prev.offsetY) > 0.5) {
					void settleSpring(
						dialogEl,
						[{ transform: `translate3d(0, ${prev.offsetY}px, 0)` }, { transform: 'translate3d(0, 0, 0)' }],
						'default'
					);
				}
			}
		});
	});

	function approveExit() {
		const next = pending;
		pending = null;
		next?.();
	}

	function handleNativeCancel(e: Event) {
		e.preventDefault();
		dismiss();
	}

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialogEl) dismiss();
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_noninteractive_element_interactions -->
<dialog
	bind:this={dialogEl}
	class="confirm-sheet"
	class:is-dragging-sheet={sheetState.dragging}
	class:is-dismiss-ready={sheetState.willDismiss}
	style:transform={sheetState.dragging ? `translate3d(0, ${sheetState.offsetY}px, 0)` : undefined}
	aria-labelledby={headingId}
	aria-describedby={descId}
	oncancel={handleNativeCancel}
	onclick={handleBackdropClick}
>
	<div class="cs-handle-bar" aria-hidden="true"><span class="cs-handle"></span></div>
	<header class="cs-head">
		<div class="cs-head-copy">
			<span class="cs-icon" class:is-warning={dirty} aria-hidden="true">
				<Icon name={dirty ? 'alert' : 'edit'} size={18} />
			</span>
			<h2 id={headingId}>{title}</h2>
		</div>
		<button
			type="button"
			class="btn btn-icon btn-subtle cs-close"
			aria-label={cancelLabel}
			onclick={dismiss}
		>
			<Icon name="x" size={16} />
		</button>
	</header>

	<p id={descId} class="cs-message">{resolvedMessage}</p>

	<div class="cs-actions">
		<button
			type="button"
			class="btn btn-pill cs-action"
			class:btn-danger={dirty}
			class:btn-primary={!dirty}
			onclick={approveExit}
		>
			{resolvedConfirmLabel}
		</button>
		<button
			type="button"
			class="btn btn-subtle btn-pill cs-action"
			onclick={dismiss}
		>
			{cancelLabel}
		</button>
	</div>
</dialog>

<style>
	.confirm-sheet {
		width: min(26rem, calc(100vw - 32px));
		max-height: calc(100dvh - 48px);
		padding: 22px 24px 24px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-surface);
		color: var(--text-primary);
		box-shadow: var(--shadow-lg);
		overflow: hidden;
	}

	.confirm-sheet[open] {
		display: flex;
		flex-direction: column;
		gap: 14px;
		animation: cs-in var(--motion-spatial-default);
	}

	.confirm-sheet.is-dragging-sheet {
		animation: none;
		user-select: none;
		-webkit-user-select: none;
	}

	.confirm-sheet::backdrop {
		background: var(--bg-scrim);
	}

	.cs-handle-bar {
		display: none;
		justify-content: center;
		padding: 6px 0 2px;
		touch-action: none;
		cursor: grab;
	}

	.cs-handle {
		width: 32px;
		height: 4px;
		border-radius: var(--radius-pill);
		background: var(--border-default);
		transition:
			width var(--motion-spatial-fast),
			background-color var(--motion-effect-fast);
	}

	.confirm-sheet.is-dragging-sheet .cs-handle {
		width: 44px;
		background: var(--text-muted);
	}

	.confirm-sheet.is-dismiss-ready .cs-handle {
		width: 52px;
		background: var(--accent);
	}

	@keyframes cs-in {
		from {
			opacity: 0;
			transform: translate3d(0, 18px, 0) scale(0.96);
		}
		to {
			opacity: 1;
			transform: translate3d(0, 0, 0) scale(1);
		}
	}

	@media (max-width: 767px) {
		.confirm-sheet {
			width: 100vw;
			max-width: 100vw;
			margin: auto 0 0 0;
			padding: 8px 20px calc(22px + var(--safe-bottom));
			border-radius: var(--radius-xl) var(--radius-xl) 0 0;
		}

		.cs-handle-bar {
			display: flex;
		}
	}

	.cs-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.cs-head-copy {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}

	.cs-icon {
		flex: none;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 34px;
		height: 34px;
		border-radius: var(--radius-md);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.cs-icon.is-warning {
		background: var(--tone-warning-bg, var(--md-sys-color-tertiary-container));
		color: var(--tone-warning-on-container, var(--md-sys-color-on-tertiary-container));
	}

	.cs-head h2 {
		margin: 0;
		font-size: 1.125rem;
		font-weight: 600;
		letter-spacing: -0.02em;
		line-height: 1.25;
	}

	.cs-close {
		flex: none;
	}

	.cs-message {
		margin: 0;
		font-size: 0.9375rem;
		line-height: 1.5;
		color: var(--text-secondary);
	}

	.cs-actions {
		display: flex;
		flex-direction: column;
		gap: 8px;
		margin-top: 4px;
	}

	.cs-action {
		width: 100%;
		justify-content: center;
		min-height: var(--btn-h-md, 44px);
	}

	@media (min-width: 768px) {
		.cs-actions {
			flex-direction: row-reverse;
			flex-wrap: wrap;
			justify-content: flex-start;
		}

		.cs-action {
			width: auto;
			min-height: var(--btn-h-sm, 38px);
			padding-inline: 18px;
		}
	}
</style>
