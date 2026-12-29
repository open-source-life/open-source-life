<script lang="ts">
	import { onDestroy, onMount, tick, type Snippet } from 'svelte';
	import { canHandleKey, consumeKey, popoverKeyboard } from '../keyboard';
	import { springIn } from '../motion';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';
	import {
		computeOffsetEndMs,
		computeOffsetStartMs,
		formatCompactDuration,
		formatStopOffsetLabel,
		formatTimeOfDay,
		resolveTimerClockInput,
		TIMER_TIME_OFFSETS_MIN,
		type TimeEntry
	} from '../time-tracking';
	import Icon from './Icon.svelte';

	interface Props {
		mode: 'start' | 'stop';
		entry?: TimeEntry | null;
		nowMs: number;
		lastEndMs?: number | null;
		disabled?: boolean;
		buttonClass?: string;
		ariaLabel: string;
		title?: string;
		align?: 'left' | 'right';
		onCommit: (timeISO?: string) => void | Promise<void>;
		children: Snippet;
	}

	let {
		mode,
		entry = null,
		nowMs,
		lastEndMs = null,
		disabled = false,
		buttonClass = '',
		ariaLabel,
		title,
		align = 'right',
		onCommit,
		children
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

	const isStop = $derived(mode === 'stop');
	const effectiveNowMs = $derived(isStop && entry ? Math.max(nowMs, entry.startMs) : nowMs);
	const validLastEndMs = $derived(
		!isStop && lastEndMs !== null && lastEndMs < effectiveNowMs ? lastEndMs : null
	);

	const offsetOptions = $derived(
		TIMER_TIME_OFFSETS_MIN.map((minutes) => {
			const timeMs = isStop
				? entry
					? computeOffsetEndMs(entry.startMs, effectiveNowMs, minutes)
					: null
				: computeOffsetStartMs(effectiveNowMs, minutes);
			return {
				id: String(minutes),
				minutes,
				label: formatStopOffsetLabel(minutes),
				timeMs,
				timeText: timeMs !== null ? formatTimeOfDay(timeMs) : '—',
				disabled: timeMs === null
			};
		})
	);

	const previewId = $derived(holdDragging ? dragHoverId : pointerHoverId);

	const headerPreview = $derived.by(() => {
		if (isStop && entry) {
			if (previewId === 'now') {
				return `Now · ${formatCompactDuration(Math.max(0, effectiveNowMs - entry.startMs))}`;
			}
			if (previewId) {
				const opt = offsetOptions.find((o) => o.id === previewId);
				if (opt && opt.timeMs !== null) {
					return `${opt.timeText} · ${formatCompactDuration(opt.timeMs - entry.startMs)}`;
				}
			}
			return `Started ${formatTimeOfDay(entry.startMs)}`;
		}
		if (previewId === 'now') {
			return `Now · ${formatTimeOfDay(effectiveNowMs)}`;
		}
		if (previewId === 'last-end' && validLastEndMs !== null) {
			return `${formatTimeOfDay(validLastEndMs)} · ${formatCompactDuration(Math.max(0, effectiveNowMs - validLastEndMs))} ago`;
		}
		if (previewId) {
			const opt = offsetOptions.find((o) => o.id === previewId);
			if (opt && opt.timeMs !== null) {
				return `${opt.timeText} · ${formatCompactDuration(Math.max(0, effectiveNowMs - opt.timeMs))} ago`;
			}
		}
		return `Now ${formatTimeOfDay(effectiveNowMs)}`;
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
			align,
			gap: 8,
			fallbackWidth: 248,
			fallbackHeight: customOpen ? 290 : validLastEndMs !== null ? 270 : 226
		});
	}

	function resolveOptionAtPoint(x: number, y: number): string | null {
		if (typeof document === 'undefined' || typeof document.elementFromPoint !== 'function') {
			return null;
		}
		const target = document.elementFromPoint(x, y);
		const btn = target?.closest?.('[data-time-option]') as HTMLButtonElement | null;
		if (!btn || btn.disabled || !popoverEl?.contains(btn)) return null;
		return btn.dataset.timeOption ?? null;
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
			void onCommit();
			return;
		}
		if (optionId === 'last-end') {
			if (validLastEndMs === null) return;
			closePopover();
			void onCommit(new Date(validLastEndMs).toISOString());
			return;
		}
		const minutes = Number(optionId);
		if (!Number.isFinite(minutes) || minutes <= 0) return;
		const timeMs = isStop
			? entry
				? computeOffsetEndMs(entry.startMs, Date.now(), minutes)
				: null
			: computeOffsetStartMs(Date.now(), minutes);
		if (timeMs === null) return;
		closePopover();
		void onCommit(new Date(timeMs).toISOString());
	}

	async function openCustomRow() {
		customOpen = true;
		customError = '';
		await tick();
		updatePosition();
		customInputEl?.focus({ preventScroll: true });
	}

	function submitCustom() {
		if (disabled) return;
		const resolved = resolveTimerClockInput(
			customInput,
			Date.now(),
			isStop && entry ? { minMs: entry.startMs, minError: 'Before timer start.' } : {}
		);
		if ('error' in resolved) {
			customError = resolved.error;
			return;
		}
		closePopover();
		void onCommit(new Date(resolved.timeMs).toISOString());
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
		void onCommit();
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

<div class="time-action-anchor" bind:this={anchorEl}>
	<button
		bind:this={buttonEl}
		type="button"
		class={`time-action-trigger ${isStop ? 'is-stop' : 'is-start'} ${buttonClass}`.trim()}
		class:is-holding={holding}
		class:is-open={open}
		aria-label={ariaLabel}
		aria-haspopup="menu"
		aria-expanded={open}
		title={title ?? (isStop ? 'Stop timer — hold for earlier time' : 'Start — hold for earlier time')}
		{disabled}
		onpointerdown={handlePointerDown}
		onclick={handleClick}
		oncontextmenu={handleContextMenu}
		onkeydown={handleKeydown}
	>
		{@render children()}
	</button>

	{#if open}
		<div
			bind:this={popoverEl}
			class="time-popover"
			style={popoverStyle}
			role="menu"
			aria-label={isStop ? 'Finish stopwatch' : 'Start stopwatch'}
			transition:springIn={{ y: 8, scale: 0.96, duration: 200, preset: 'fast' }}
			use:popoverKeyboard={{
				dismiss: closePopover,
				trigger: () => buttonEl,
				menu: !customOpen,
				initialFocus
			}}
		>
			<div class="time-head">
				<span class="time-head-title">{isStop ? 'Finish' : 'Start'}</span>
				<span class="time-head-meta tabular">{headerPreview}</span>
			</div>

			<button
				type="button"
				class="time-now-btn"
				class:is-stop={isStop}
				class:is-drag-hover={dragHoverId === 'now'}
				role="menuitem"
				data-time-option="now"
				data-stop-option={isStop ? 'now' : undefined}
				{disabled}
				onpointerenter={() => (pointerHoverId = 'now')}
				onpointerleave={() => {
					if (pointerHoverId === 'now') pointerHoverId = null;
				}}
				onfocus={() => (pointerHoverId = 'now')}
				onclick={() => commitOption('now')}
			>
				<span class="time-now-main">
					<Icon name={isStop ? 'square' : 'play'} size={12} />
					<span>{isStop ? 'Finish now' : 'Start now'}</span>
				</span>
				<span class="time-opt-time tabular">{formatTimeOfDay(effectiveNowMs)}</span>
			</button>

			{#if validLastEndMs !== null}
				<button
					type="button"
					class="time-last-end-btn"
					class:is-drag-hover={dragHoverId === 'last-end'}
					role="menuitem"
					data-time-option="last-end"
					{disabled}
					onpointerenter={() => (pointerHoverId = 'last-end')}
					onpointerleave={() => {
						if (pointerHoverId === 'last-end') pointerHoverId = null;
					}}
					onfocus={() => (pointerHoverId = 'last-end')}
					onclick={() => commitOption('last-end')}
				>
					<span class="time-now-main">
						<Icon name="clock" size={12} />
						<span>Last end</span>
					</span>
					<span class="time-opt-time tabular">{formatTimeOfDay(validLastEndMs)}</span>
				</button>
			{/if}

			<div class="time-offset-grid">
				{#each offsetOptions as opt (opt.id)}
					<button
						type="button"
						class="time-offset-chip"
						class:is-drag-hover={dragHoverId === opt.id}
						role="menuitem"
						data-time-option={opt.id}
						data-stop-option={isStop ? opt.id : undefined}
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
						<span class="time-offset-label tabular">{opt.label}</span>
						<span class="time-offset-time tabular">{opt.timeText}</span>
					</button>
				{/each}
			</div>

			{#if customOpen}
				<form
					class="time-custom-form"
					onsubmit={(e) => {
						e.preventDefault();
						submitCustom();
					}}
				>
					<input
						bind:this={customInputEl}
						type="text"
						class="input time-custom-input tabular"
						aria-label={isStop ? 'Custom finish time or offset' : 'Custom start time or offset'}
						placeholder="HH:MM or -12m"
						autocomplete="off"
						bind:value={customInput}
						oninput={() => {
							if (customError) customError = '';
						}}
					/>
					<button type="submit" class="btn btn-sm btn-primary time-custom-submit" {disabled}>
						Set
					</button>
				</form>
				{#if customError}
					<p class="time-custom-err" role="alert">{customError}</p>
				{/if}
			{:else}
				<button
					type="button"
					class="time-custom-trigger"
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
	.time-action-anchor {
		position: relative;
		display: inline-flex;
		align-items: center;
		flex-shrink: 0;
	}

	.time-action-trigger {
		user-select: none;
		-webkit-user-select: none;
		-webkit-touch-callout: none;
		touch-action: manipulation;
	}

	.time-action-trigger.is-stop:not(.custom-styled) {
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
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast),
			box-shadow var(--motion-effect-fast);
	}

	.time-action-trigger.is-stop:not(.custom-styled):hover:not(:disabled) {
		background: var(--tone-danger-solid-hover);
	}

	.time-action-trigger.is-stop:not(.custom-styled):active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.time-action-trigger.is-stop.is-holding:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.9);
		box-shadow: 0 0 0 4px color-mix(in srgb, var(--tone-danger-solid) 28%, transparent);
	}

	.time-action-trigger.is-start.is-holding:not(:disabled) {
		transform: scale(0.94);
		box-shadow: 0 0 0 4px color-mix(in srgb, var(--accent) 26%, transparent);
	}

	.time-action-trigger.is-stop.is-open:not(:disabled) {
		border-radius: var(--radius-pill);
	}

	.time-action-trigger:disabled {
		opacity: 0.6;
	}

	.time-popover {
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

	.time-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 2px 4px 0;
	}

	.time-head-title {
		font-size: 12px;
		font-weight: 600;
		color: var(--text-secondary);
		letter-spacing: 0.01em;
	}

	.time-head-meta {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.time-now-btn,
	.time-last-end-btn {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		width: 100%;
		min-height: 42px;
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-md);
		font-size: 14px;
		font-weight: 600;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.time-now-btn.is-stop {
		background: var(--tone-danger-surface);
		color: var(--tone-danger-on-container);
	}

	.time-now-btn.is-stop:hover:not(:disabled),
	.time-now-btn.is-stop.is-drag-hover:not(:disabled) {
		background: var(--tone-danger-solid);
		color: var(--tone-danger-solid-fg);
	}

	.time-now-btn:not(.is-stop) {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.time-now-btn:not(.is-stop):hover:not(:disabled),
	.time-now-btn:not(.is-stop).is-drag-hover:not(:disabled) {
		background: var(--accent);
		color: var(--accent-fg);
	}

	.time-last-end-btn {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.time-last-end-btn:hover:not(:disabled),
	.time-last-end-btn.is-drag-hover:not(:disabled) {
		background: var(--accent);
		color: var(--accent-fg);
	}

	.time-now-btn:active:not(:disabled),
	.time-now-btn.is-drag-hover:not(:disabled),
	.time-last-end-btn:active:not(:disabled),
	.time-last-end-btn.is-drag-hover:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.98);
	}

	.time-now-main {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}

	.time-opt-time {
		font-size: 12px;
		font-weight: 500;
		opacity: 0.82;
	}

	.time-offset-grid {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 6px;
	}

	.time-offset-chip {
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

	.time-offset-chip:hover:not(:disabled),
	.time-offset-chip.is-drag-hover:not(:disabled) {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.time-offset-chip:active:not(:disabled),
	.time-offset-chip.is-drag-hover:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.96);
	}

	.time-offset-chip:disabled {
		opacity: 0.36;
		cursor: default;
	}

	.time-offset-label {
		font-size: 13px;
		font-weight: 600;
		line-height: 1.2;
	}

	.time-offset-time {
		font-size: 11px;
		font-weight: 500;
		line-height: 1.2;
		opacity: 0.72;
	}

	.time-custom-trigger {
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

	.time-custom-trigger:hover:not(:disabled) {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.time-custom-form {
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.time-custom-input {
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

	.time-custom-submit {
		flex-shrink: 0;
		height: 38px;
	}

	.time-custom-err {
		margin: -2px 4px 0;
		font-size: 12px;
		color: var(--tone-danger);
	}

	@media (prefers-reduced-motion: reduce) {
		.time-action-trigger,
		.time-now-btn,
		.time-last-end-btn,
		.time-offset-chip,
		.time-custom-trigger {
			transition: none;
		}
	}
</style>
