<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { canHandleKey, consumeKey, popoverKeyboard } from '../keyboard';
	import { springIn } from '../motion';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';
	import {
		computeOffsetEndMs,
		formatCompactDuration,
		formatStopOffsetLabel,
		formatTimeOfDay,
		resolveStopEndMs,
		STOP_EARLIER_OFFSETS_MIN,
		type TimeEntry
	} from '../time-tracking';
	import Icon from './Icon.svelte';

	interface Props {
		entry: TimeEntry;
		nowMs: number;
		disabled?: boolean;
		iconSize?: number;
		ariaLabel?: string;
		title?: string;
		onStop: (endISO?: string) => void | Promise<void>;
	}

	let {
		entry,
		nowMs,
		disabled = false,
		iconSize = 14,
		ariaLabel = 'Stop timer',
		title = 'Stop timer — hold for earlier time',
		onStop
	}: Props = $props();

	const HOLD_CUE_MS = 70;
	const HOLD_OPEN_MS = 300;
	const MOVE_CANCEL_PX = 14;

	let open = $state(false);
	let holding = $state(false);
	let holdDragging = $state(false);
	let dragHoverId = $state<string | null>(null);
	let pointerHoverId = $state<string | null>(null);
	let customOpen = $state(false);
	let customInput = $state('');
	let customError = $state('');
	let popoverStyle = $state('');
	let initialFocus = $state<'first' | 'last'>('first');

	let anchorEl: HTMLDivElement | undefined = $state();
	let buttonEl: HTMLButtonElement | undefined = $state();
	let popoverEl: HTMLDivElement | undefined = $state();
	let customInputEl: HTMLInputElement | undefined = $state();

	let holdCueTimer: ReturnType<typeof setTimeout> | null = null;
	let holdOpenTimer: ReturnType<typeof setTimeout> | null = null;
	let suppressResetTimer: ReturnType<typeof setTimeout> | null = null;
	let suppressNextClick = false;
	let cleanupPreHold: (() => void) | null = null;
	let cleanupDrag: (() => void) | null = null;

	const effectiveNowMs = $derived(Math.max(nowMs, entry.startMs));

	const offsetOptions = $derived(
		STOP_EARLIER_OFFSETS_MIN.map((minutes) => {
			const endMs = computeOffsetEndMs(entry.startMs, effectiveNowMs, minutes);
			return {
				id: String(minutes),
				minutes,
				label: formatStopOffsetLabel(minutes),
				endMs,
				timeText: endMs !== null ? formatTimeOfDay(endMs) : '—',
				disabled: endMs === null
			};
		})
	);

	const previewId = $derived(holdDragging ? dragHoverId : pointerHoverId);

	const headerPreview = $derived.by(() => {
		if (previewId === 'now') {
			return `Now · ${formatCompactDuration(Math.max(0, effectiveNowMs - entry.startMs))}`;
		}
		if (previewId) {
			const opt = offsetOptions.find((o) => o.id === previewId);
			if (opt && opt.endMs !== null) {
				return `${opt.timeText} · ${formatCompactDuration(opt.endMs - entry.startMs)}`;
			}
		}
		return `Started ${formatTimeOfDay(entry.startMs)}`;
	});

	function cancelPreHold() {
		if (holdCueTimer) {
			clearTimeout(holdCueTimer);
			holdCueTimer = null;
		}
		if (holdOpenTimer) {
			clearTimeout(holdOpenTimer);
			holdOpenTimer = null;
		}
		cleanupPreHold?.();
		cleanupPreHold = null;
		holding = false;
	}

	function stopDragTracking() {
		cleanupDrag?.();
		cleanupDrag = null;
		holdDragging = false;
		dragHoverId = null;
	}

	function closePopover() {
		cancelPreHold();
		stopDragTracking();
		open = false;
		customOpen = false;
		customError = '';
		pointerHoverId = null;
	}

	function updatePosition() {
		if (!open) return;
		popoverStyle = anchoredPopoverStyle(buttonEl, popoverEl, {
			align: 'right',
			gap: 8,
			fallbackWidth: 248,
			fallbackHeight: customOpen ? 268 : 226
		});
	}

	function resolveOptionAtPoint(x: number, y: number): string | null {
		if (typeof document === 'undefined' || typeof document.elementFromPoint !== 'function') {
			return null;
		}
		const target = document.elementFromPoint(x, y);
		const btn = target?.closest?.('[data-stop-option]') as HTMLButtonElement | null;
		if (!btn || btn.disabled || !popoverEl?.contains(btn)) return null;
		return btn.dataset.stopOption ?? null;
	}

	async function openPopover(options: { byHold?: boolean; pointerId?: number; focus?: 'first' | 'last' } = {}) {
		if (disabled) return;
		initialFocus = options.focus ?? 'first';
		customOpen = false;
		customInput = '';
		customError = '';
		pointerHoverId = null;
		dragHoverId = null;
		open = true;
		await tick();
		updatePosition();

		if (options.byHold) {
			stopDragTracking();
			holdDragging = true;
			const pointerId = options.pointerId ?? null;
			const onMove = (ev: PointerEvent) => {
				if (pointerId !== null && ev.pointerId !== pointerId) return;
				dragHoverId = resolveOptionAtPoint(ev.clientX, ev.clientY);
			};
			const onUp = (ev: PointerEvent) => {
				if (pointerId !== null && ev.pointerId !== pointerId) return;
				const chosen = resolveOptionAtPoint(ev.clientX, ev.clientY) ?? dragHoverId;
				stopDragTracking();
				if (chosen) {
					commitOption(chosen);
				}
			};
			const onCancel = (ev: PointerEvent) => {
				if (pointerId !== null && ev.pointerId !== pointerId) return;
				stopDragTracking();
			};
			window.addEventListener('pointermove', onMove, { passive: true });
			window.addEventListener('pointerup', onUp, true);
			window.addEventListener('pointercancel', onCancel, true);
			cleanupDrag = () => {
				window.removeEventListener('pointermove', onMove);
				window.removeEventListener('pointerup', onUp, true);
				window.removeEventListener('pointercancel', onCancel, true);
			};
		}
	}

	function commitOption(optionId: string) {
		if (disabled) return;
		if (optionId === 'now') {
			closePopover();
			void onStop();
			return;
		}
		const minutes = Number(optionId);
		if (!Number.isFinite(minutes) || minutes <= 0) return;
		const endMs = computeOffsetEndMs(entry.startMs, Date.now(), minutes);
		if (endMs === null) return;
		closePopover();
		void onStop(new Date(endMs).toISOString());
	}

	async function openCustomRow() {
		customOpen = true;
		customError = '';
		if (!customInput) {
			customInput = '';
		}
		await tick();
		updatePosition();
		customInputEl?.focus({ preventScroll: true });
	}

	function submitCustom() {
		if (disabled) return;
		const resolved = resolveStopEndMs(customInput, entry.startMs, Date.now());
		if ('error' in resolved) {
			customError = resolved.error;
			return;
		}
		closePopover();
		void onStop(new Date(resolved.endMs).toISOString());
	}

	function handlePointerDown(event: PointerEvent) {
		if (disabled || event.button !== 0 || open) return;
		cancelPreHold();
		const pointerId = event.pointerId;
		const startX = event.clientX;
		const startY = event.clientY;

		const onPreMove = (ev: PointerEvent) => {
			if (ev.pointerId !== pointerId) return;
			if (Math.hypot(ev.clientX - startX, ev.clientY - startY) > MOVE_CANCEL_PX) {
				cancelPreHold();
			}
		};
		const onPreEnd = (ev: PointerEvent) => {
			if (ev.pointerId !== pointerId) return;
			cancelPreHold();
		};
		window.addEventListener('pointermove', onPreMove, { passive: true });
		window.addEventListener('pointerup', onPreEnd, true);
		window.addEventListener('pointercancel', onPreEnd, true);
		cleanupPreHold = () => {
			window.removeEventListener('pointermove', onPreMove);
			window.removeEventListener('pointerup', onPreEnd, true);
			window.removeEventListener('pointercancel', onPreEnd, true);
		};

		holdCueTimer = setTimeout(() => {
			holdCueTimer = null;
			holding = true;
		}, HOLD_CUE_MS);

		holdOpenTimer = setTimeout(() => {
			holdOpenTimer = null;
			cancelPreHold();
			suppressNextClick = true;
			if (suppressResetTimer) clearTimeout(suppressResetTimer);
			suppressResetTimer = setTimeout(() => {
				suppressNextClick = false;
				suppressResetTimer = null;
			}, 450);
			try {
				navigator.vibrate?.(12);
			} catch {
				// Haptics are optional.
			}
			void openPopover({ byHold: true, pointerId });
		}, HOLD_OPEN_MS);
	}

	function handleClick() {
		if (suppressNextClick) {
			suppressNextClick = false;
			if (suppressResetTimer) {
				clearTimeout(suppressResetTimer);
				suppressResetTimer = null;
			}
			return;
		}
		if (open) {
			closePopover();
			return;
		}
		if (disabled) return;
		void onStop();
	}

	function handleContextMenu(event: MouseEvent) {
		event.preventDefault();
		if (disabled) return;
		cancelPreHold();
		if (!open) {
			void openPopover({ byHold: false });
		}
	}

	function handleKeydown(event: KeyboardEvent) {
		if (disabled || !canHandleKey(event) || event.metaKey || event.ctrlKey || event.altKey) return;
		if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
			consumeKey(event);
			if (event.repeat) return;
			if (!open) {
				void openPopover({ byHold: false, focus: event.key === 'ArrowUp' ? 'last' : 'first' });
			}
		}
	}

	onMount(() =>
		popoverLifecycle({
			isOpen: () => open,
			anchor: () => anchorEl,
			popover: () => popoverEl,
			dismiss: closePopover,
			reposition: updatePosition
		})
	);

	onDestroy(() => {
		cancelPreHold();
		stopDragTracking();
		if (suppressResetTimer) {
			clearTimeout(suppressResetTimer);
			suppressResetTimer = null;
		}
	});
</script>

<div class="stop-btn-anchor" bind:this={anchorEl}>
	<button
		bind:this={buttonEl}
		type="button"
		class="stop-btn"
		class:is-holding={holding}
		class:is-open={open}
		aria-label={ariaLabel}
		aria-haspopup="menu"
		aria-expanded={open}
		{title}
		{disabled}
		onpointerdown={handlePointerDown}
		onclick={handleClick}
		oncontextmenu={handleContextMenu}
		onkeydown={handleKeydown}
	>
		<Icon name="square" size={iconSize} />
	</button>

	{#if open}
		<div
			bind:this={popoverEl}
			class="stop-popover"
			style={popoverStyle}
			role="menu"
			aria-label="Finish stopwatch"
			transition:springIn={{ y: 8, scale: 0.96, duration: 200, preset: 'fast' }}
			use:popoverKeyboard={{
				dismiss: closePopover,
				trigger: () => buttonEl,
				menu: !customOpen,
				initialFocus
			}}
		>
			<div class="stop-head">
				<span class="stop-head-title">Finish</span>
				<span class="stop-head-meta tabular">{headerPreview}</span>
			</div>

			<button
				type="button"
				class="stop-now-btn"
				class:is-drag-hover={dragHoverId === 'now'}
				role="menuitem"
				data-stop-option="now"
				{disabled}
				onpointerenter={() => (pointerHoverId = 'now')}
				onpointerleave={() => {
					if (pointerHoverId === 'now') pointerHoverId = null;
				}}
				onfocus={() => (pointerHoverId = 'now')}
				onclick={() => commitOption('now')}
			>
				<span class="stop-now-main">
					<Icon name="square" size={12} />
					<span>Finish now</span>
				</span>
				<span class="stop-opt-time tabular">{formatTimeOfDay(effectiveNowMs)}</span>
			</button>

			<div class="stop-offset-grid">
				{#each offsetOptions as opt (opt.id)}
					<button
						type="button"
						class="stop-offset-chip"
						class:is-drag-hover={dragHoverId === opt.id}
						role="menuitem"
						data-stop-option={opt.id}
						disabled={disabled || opt.disabled}
						onpointerenter={() => {
							if (!opt.disabled) pointerHoverId = opt.id;
						}}
						onpointerleave={() => {
							if (pointerHoverId === opt.id) pointerHoverId = null;
						}}
						onfocus={() => {
							if (!opt.disabled) pointerHoverId = opt.id;
						}}
						onclick={() => commitOption(opt.id)}
					>
						<span class="stop-offset-label tabular">{opt.label}</span>
						<span class="stop-offset-time tabular">{opt.timeText}</span>
					</button>
				{/each}
			</div>

			{#if customOpen}
				<form
					class="stop-custom-form"
					onsubmit={(e) => {
						e.preventDefault();
						submitCustom();
					}}
				>
					<input
						bind:this={customInputEl}
						type="text"
						class="input stop-custom-input tabular"
						aria-label="Custom finish time or offset"
						placeholder="HH:MM or -12m"
						autocomplete="off"
						bind:value={customInput}
						oninput={() => {
							if (customError) customError = '';
						}}
					/>
					<button type="submit" class="btn btn-sm btn-primary stop-custom-submit" {disabled}>
						Set
					</button>
				</form>
				{#if customError}
					<p class="stop-custom-err" role="alert">{customError}</p>
				{/if}
			{:else}
				<button
					type="button"
					class="stop-custom-trigger"
					role="menuitem"
					{disabled}
					onclick={() => void openCustomRow()}
				>
					<Icon name="clock" size={13} />
					<span>Custom time…</span>
				</button>
			{/if}
		</div>
	{/if}
</div>

<style>
	.stop-btn-anchor {
		position: relative;
		display: inline-flex;
		align-items: center;
		flex-shrink: 0;
	}

	.stop-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-btn-selected-sm);
		background: var(--tone-danger-solid);
		color: var(--tone-danger-solid-fg);
		flex-shrink: 0;
		user-select: none;
		-webkit-user-select: none;
		-webkit-touch-callout: none;
		touch-action: manipulation;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast),
			box-shadow var(--motion-effect-fast);
	}

	.stop-btn:hover:not(:disabled) {
		background: var(--tone-danger-solid-hover);
	}

	.stop-btn:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.stop-btn.is-holding:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.9);
		box-shadow: 0 0 0 4px color-mix(in srgb, var(--tone-danger-solid) 28%, transparent);
	}

	.stop-btn.is-open:not(:disabled) {
		border-radius: var(--radius-pill);
	}

	.stop-btn:disabled {
		opacity: 0.6;
	}

	.stop-popover {
		position: fixed;
		z-index: 130;
		width: min(248px, calc(100vw - 16px));
		padding: 10px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-elevated);
		color: var(--text-primary);
		box-shadow: var(--shadow-md);
		display: flex;
		flex-direction: column;
		gap: 8px;
		pointer-events: auto;
		user-select: none;
		-webkit-user-select: none;
	}

	.stop-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 2px 4px 0;
	}

	.stop-head-title {
		font-size: 12px;
		font-weight: 600;
		color: var(--text-secondary);
		letter-spacing: 0.01em;
	}

	.stop-head-meta {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.stop-now-btn {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		width: 100%;
		min-height: 44px;
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--tone-danger-surface);
		color: var(--tone-danger-on-container);
		font-size: 14px;
		font-weight: 600;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.stop-now-btn:hover:not(:disabled),
	.stop-now-btn.is-drag-hover:not(:disabled) {
		background: var(--tone-danger-solid);
		color: var(--tone-danger-solid-fg);
	}

	.stop-now-btn:active:not(:disabled),
	.stop-now-btn.is-drag-hover:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.98);
	}

	.stop-now-main {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}

	.stop-opt-time {
		font-size: 12px;
		font-weight: 500;
		opacity: 0.8;
	}

	.stop-offset-grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 6px;
	}

	.stop-offset-chip {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: 1px;
		min-height: 48px;
		padding: 6px 4px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		color: var(--text-primary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.stop-offset-chip:hover:not(:disabled),
	.stop-offset-chip.is-drag-hover:not(:disabled) {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.stop-offset-chip:active:not(:disabled),
	.stop-offset-chip.is-drag-hover:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.stop-offset-chip:disabled {
		opacity: 0.36;
		cursor: default;
	}

	.stop-offset-label {
		font-size: 13px;
		font-weight: 600;
		line-height: 1.2;
	}

	.stop-offset-time {
		font-size: 11px;
		font-weight: 500;
		line-height: 1.2;
		opacity: 0.72;
	}

	.stop-custom-trigger {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		width: 100%;
		min-height: 36px;
		padding: 0 10px;
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		font-size: 13px;
		font-weight: 500;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.stop-custom-trigger:hover:not(:disabled) {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.stop-custom-form {
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.stop-custom-input {
		flex: 1;
		min-width: 0;
		height: 38px;
		min-height: 38px;
		padding: 0 10px;
		background: var(--bg-card);
		font-size: 14px;
		user-select: text;
		-webkit-user-select: text;
	}

	.stop-custom-submit {
		flex-shrink: 0;
		height: 38px;
	}

	.stop-custom-err {
		margin: -2px 4px 0;
		font-size: 12px;
		color: var(--tone-danger);
	}

	@media (prefers-reduced-motion: reduce) {
		.stop-btn,
		.stop-now-btn,
		.stop-offset-chip,
		.stop-custom-trigger {
			transition: none;
		}
	}
</style>
