<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { canHandleKey, consumeKey, popoverKeyboard } from '../keyboard';
	import { springIn } from '../motion';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';
	import Icon from './Icon.svelte';

	interface Props {
		value?: string;
		id?: string;
		size?: 'md' | 'sm';
		align?: 'left' | 'right';
		placeholder?: string;
		ariaLabel?: string;
		title?: string;
		clearable?: boolean;
		disabled?: boolean;
		autoOpen?: boolean;
		onchange?: (value: string) => void;
		oncommit?: (value: string) => void;
	}

	let {
		value = $bindable(''),
		id,
		size = 'md',
		align = 'left',
		placeholder = 'Select time',
		ariaLabel = 'Select time',
		title,
		clearable = false,
		disabled = false,
		autoOpen = false,
		onchange,
		oncommit
	}: Props = $props();

	const DIAL_SIZE = 244;
	const DIAL_CENTER = DIAL_SIZE / 2;
	const OUTER_RADIUS = 96;
	const INNER_RADIUS = 60;
	const OUTER_HOURS = [12, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11] as const;
	const INNER_HOURS = [0, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23] as const;
	const MINUTE_MARKS = [0, 5, 10, 15, 20, 25, 30, 35, 40, 45, 50, 55] as const;

	function pad2(n: number): string {
		return String(n).padStart(2, '0');
	}

	function parseHHMM(raw: string): { hour: number; minute: number } | null {
		const m = raw.trim().match(/^(\d{1,2}):(\d{2})(?::\d{2})?$/);
		if (!m) return null;
		const hour = Number(m[1]);
		const minute = Number(m[2]);
		if (hour < 0 || hour > 23 || minute < 0 || minute > 59) return null;
		return { hour, minute };
	}

	function currentLocalTime(): { hour: number; minute: number } {
		const d = new Date();
		return { hour: d.getHours(), minute: d.getMinutes() };
	}

	let open = $state(false);
	let inputMode = $state<'dial' | 'keyboard'>('dial');
	let activeUnit = $state<'hour' | 'minute'>('hour');
	let draftHour = $state(0);
	let draftMinute = $state(0);
	let hourText = $state('00');
	let minuteText = $state('00');
	let dragging = $state(false);
	let digitBuffer = '';
	let digitTimer: ReturnType<typeof setTimeout> | null = null;
	let suppressDialButtonClick = false;

	let anchorEl: HTMLDivElement | undefined = $state();
	let triggerEl: HTMLButtonElement | undefined = $state();
	let popoverEl: HTMLDivElement | undefined = $state();
	let dialEl: HTMLDivElement | undefined = $state();
	let hourInputEl: HTMLInputElement | undefined = $state();
	let minuteInputEl: HTMLInputElement | undefined = $state();
	let popoverStyle = $state('');

	let parsedValue = $derived(parseHHMM(value));
	let displayText = $derived(parsedValue ? `${pad2(parsedValue.hour)}:${pad2(parsedValue.minute)}` : '');

	let isInnerHour = $derived(activeUnit === 'hour' && (draftHour === 0 || draftHour >= 13));
	let handRadius = $derived(isInnerHour ? INNER_RADIUS : OUTER_RADIUS);
	let handAngleDeg = $derived(
		activeUnit === 'hour' ? (draftHour % 12) * 30 : draftMinute * 6
	);
	let handTipPos = $derived.by(() => {
		const rad = (handAngleDeg * Math.PI) / 180;
		return {
			x: DIAL_CENTER + handRadius * Math.sin(rad),
			y: DIAL_CENTER - handRadius * Math.cos(rad)
		};
	});
	let isBetweenMinuteMarks = $derived(activeUnit === 'minute' && draftMinute % 5 !== 0);

	function dialPoint(index: number, radius: number): { x: number; y: number } {
		const rad = (index * 30 * Math.PI) / 180;
		return {
			x: DIAL_CENTER + radius * Math.sin(rad),
			y: DIAL_CENTER - radius * Math.cos(rad)
		};
	}

	function syncDraftFromValue() {
		const parsed = parseHHMM(value) ?? currentLocalTime();
		draftHour = parsed.hour;
		draftMinute = parsed.minute;
		hourText = pad2(parsed.hour);
		minuteText = pad2(parsed.minute);
	}

	function emitTime(hour: number, minute: number, syncText = true) {
		const next = `${pad2(hour)}:${pad2(minute)}`;
		draftHour = hour;
		draftMinute = minute;
		if (syncText) {
			hourText = pad2(hour);
			minuteText = pad2(minute);
		}
		if (next !== value || !value) {
			value = next;
			onchange?.(next);
		}
	}

	function updatePosition() {
		if (!open) return;
		popoverStyle = anchoredPopoverStyle(triggerEl, popoverEl, {
			align,
			gap: 6,
			fallbackWidth: 300,
			fallbackHeight: inputMode === 'dial' ? 430 : 216
		});
	}

	async function openPopover() {
		if (disabled) return;
		syncDraftFromValue();
		activeUnit = 'hour';
		digitBuffer = '';
		open = true;
		await tick();
		updatePosition();
	}

	function closePopover(restoreFocus = false) {
		open = false;
		dragging = false;
		digitBuffer = '';
		if (digitTimer) {
			clearTimeout(digitTimer);
			digitTimer = null;
		}
		if (restoreFocus) triggerEl?.focus({ preventScroll: true });
	}

	async function toggleOpen() {
		if (disabled) return;
		if (open) {
			closePopover();
		} else {
			await openPopover();
		}
	}

	function commitDone() {
		if (inputMode === 'keyboard') {
			commitKeyboardInputs();
		} else {
			emitTime(draftHour, draftMinute);
		}
		const committed = `${pad2(draftHour)}:${pad2(draftMinute)}`;
		closePopover(true);
		oncommit?.(committed);
	}

	function pickNow() {
		const now = currentLocalTime();
		emitTime(now.hour, now.minute);
		const committed = `${pad2(now.hour)}:${pad2(now.minute)}`;
		closePopover(true);
		oncommit?.(committed);
	}

	function clearTime(e?: MouseEvent) {
		e?.stopPropagation();
		value = '';
		onchange?.('');
		closePopover(true);
	}

	async function toggleInputMode() {
		if (inputMode === 'dial') {
			hourText = pad2(draftHour);
			minuteText = pad2(draftMinute);
			inputMode = 'keyboard';
			await tick();
			updatePosition();
			hourInputEl?.focus({ preventScroll: true });
			hourInputEl?.select();
		} else {
			commitKeyboardInputs();
			inputMode = 'dial';
			await tick();
			updatePosition();
		}
	}

	function commitKeyboardInputs() {
		const hNum = Number.parseInt(hourText.trim(), 10);
		const mNum = Number.parseInt(minuteText.trim(), 10);
		const nextH = Number.isFinite(hNum) ? Math.max(0, Math.min(23, hNum)) : draftHour;
		const nextM = Number.isFinite(mNum) ? Math.max(0, Math.min(59, mNum)) : draftMinute;
		emitTime(nextH, nextM);
	}

	function handleHourTextInput(e: Event) {
		const digits = (e.currentTarget as HTMLInputElement).value.replace(/\D/g, '').slice(0, 2);
		hourText = digits;
		if (digits.length === 0) return;
		const num = Number.parseInt(digits, 10);
		if (!Number.isFinite(num)) return;
		const clamped = Math.min(23, num);
		draftHour = clamped;
		if (digits.length === 2 || num > 2) {
			emitTime(clamped, draftMinute, true);
			minuteInputEl?.focus({ preventScroll: true });
			minuteInputEl?.select();
		} else {
			emitTime(clamped, draftMinute, false);
		}
	}

	function handleMinuteTextInput(e: Event) {
		const digits = (e.currentTarget as HTMLInputElement).value.replace(/\D/g, '').slice(0, 2);
		minuteText = digits;
		if (digits.length === 0) return;
		const num = Number.parseInt(digits, 10);
		if (!Number.isFinite(num)) return;
		const clamped = Math.min(59, num);
		draftMinute = clamped;
		emitTime(draftHour, clamped, digits.length === 2);
	}

	function stepHour(delta: number) {
		const next = (draftHour + delta + 24) % 24;
		emitTime(next, draftMinute);
	}

	function stepMinute(delta: number) {
		const next = (draftMinute + delta + 60) % 60;
		emitTime(draftHour, next);
	}

	function handleUnitKeydown(event: KeyboardEvent, unit: 'hour' | 'minute') {
		if (!canHandleKey(event) || event.metaKey || event.ctrlKey || event.altKey) return;
		if (event.key === 'ArrowUp') {
			consumeKey(event);
			if (unit === 'hour') stepHour(1);
			else stepMinute(event.shiftKey ? 5 : 1);
			return;
		}
		if (event.key === 'ArrowDown') {
			consumeKey(event);
			if (unit === 'hour') stepHour(-1);
			else stepMinute(event.shiftKey ? -5 : -1);
			return;
		}
		if (event.key === 'ArrowRight' && unit === 'hour') {
			consumeKey(event);
			activeUnit = 'minute';
			return;
		}
		if (event.key === 'ArrowLeft' && unit === 'minute') {
			consumeKey(event);
			activeUnit = 'hour';
			return;
		}
		if (/^\d$/.test(event.key)) {
			consumeKey(event);
			if (digitTimer) clearTimeout(digitTimer);
			digitBuffer = (digitBuffer + event.key).slice(-2);
			digitTimer = setTimeout(() => {
				digitBuffer = '';
				digitTimer = null;
			}, 900);
			const num = Number.parseInt(digitBuffer, 10);
			if (unit === 'hour') {
				if (num <= 23) {
					emitTime(num, draftMinute);
					if (digitBuffer.length === 2 || num > 2) {
						digitBuffer = '';
						activeUnit = 'minute';
					}
				} else {
					const single = Number.parseInt(event.key, 10);
					digitBuffer = event.key;
					emitTime(single, draftMinute);
				}
			} else {
				if (num <= 59) {
					emitTime(draftHour, num);
					if (digitBuffer.length === 2 || num > 5) digitBuffer = '';
				} else {
					const single = Number.parseInt(event.key, 10);
					digitBuffer = event.key;
					emitTime(draftHour, single);
				}
			}
		}
	}

	function resolveDialPointer(clientX: number, clientY: number): boolean {
		if (!dialEl) return false;
		const rect = dialEl.getBoundingClientRect();
		if (rect.width < 10 || rect.height < 10) return false;
		const cx = rect.left + rect.width / 2;
		const cy = rect.top + rect.height / 2;
		const dx = clientX - cx;
		const dy = clientY - cy;
		const deg = ((Math.atan2(dx, -dy) * 180) / Math.PI + 360) % 360;
		const dist = Math.hypot(dx, dy);

		if (activeUnit === 'hour') {
			const sector = Math.round(deg / 30) % 12;
			const inner = dist < rect.width * 0.31;
			const hour = inner ? (sector === 0 ? 0 : sector + 12) : sector === 0 ? 12 : sector;
			emitTime(hour, draftMinute);
		} else {
			const minute = Math.round(deg / 6) % 60;
			emitTime(draftHour, minute);
		}
		return true;
	}

	function handleDialPointerDown(event: PointerEvent) {
		if (event.button !== 0 || !dialEl) return;
		if (!resolveDialPointer(event.clientX, event.clientY)) return;
		dragging = true;
		suppressDialButtonClick = true;
		try {
			dialEl.setPointerCapture(event.pointerId);
		} catch {
			// Pointer capture is optional in simulated environments.
		}
	}

	function handleDialPointerMove(event: PointerEvent) {
		if (!dragging) return;
		resolveDialPointer(event.clientX, event.clientY);
	}

	function handleDialPointerUp(event: PointerEvent) {
		if (!dragging) return;
		resolveDialPointer(event.clientX, event.clientY);
		dragging = false;
		try {
			dialEl?.releasePointerCapture(event.pointerId);
		} catch {
			// Optional in simulated environments.
		}
		if (activeUnit === 'hour') {
			activeUnit = 'minute';
		}
		setTimeout(() => {
			suppressDialButtonClick = false;
		}, 0);
	}

	function handleHourButtonClick(hour: number) {
		if (suppressDialButtonClick) return;
		emitTime(hour, draftMinute);
		activeUnit = 'minute';
	}

	function handleMinuteButtonClick(minute: number) {
		if (suppressDialButtonClick) return;
		emitTime(draftHour, minute);
	}

	$effect(() => {
		if (!open) return;
		return popoverLifecycle({
			isOpen: () => open,
			anchor: () => anchorEl,
			popover: () => popoverEl,
			dismiss: () => closePopover(false),
			reposition: updatePosition
		});
	});

	onMount(() => {
		if (autoOpen && !disabled) {
			void openPopover();
		}
	});
</script>

<div class="tp-anchor" bind:this={anchorEl}>
	<div class="tp-input-wrap" class:control-sm={size === 'sm'} class:is-open={open} class:is-disabled={disabled}>
		<button
			bind:this={triggerEl}
			{id}
			type="button"
			class="tp-input-btn tabular"
			aria-label={ariaLabel}
			aria-haspopup="dialog"
			aria-expanded={open}
			title={title ?? ariaLabel}
			{disabled}
			onclick={() => void toggleOpen()}
		>
			<span class="tp-input-icon">
				<Icon name="clock" size={13} />
			</span>
			<span class="tp-input-val" class:is-placeholder={!displayText}>
				{displayText || placeholder}
			</span>
		</button>
		{#if clearable && value && !disabled}
			<button
				type="button"
				class="tp-clear-btn"
				aria-label={`Clear ${ariaLabel.toLowerCase()}`}
				title="Clear time"
				onclick={clearTime}
			>
				<Icon name="x" size={12} />
			</button>
		{/if}
	</div>

	{#if open}
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<div
			bind:this={popoverEl}
			class="tp-popover"
			style={popoverStyle}
			transition:springIn={{ y: 6, scale: 0.97, duration: 220, preset: 'fast' }}
			use:popoverKeyboard={{ dismiss: () => closePopover(false), trigger: () => triggerEl }}
			role="dialog"
			tabindex="-1"
			aria-label={ariaLabel}
			onclick={(e) => e.stopPropagation()}
		>
			<div class="tp-eyebrow">{ariaLabel}</div>

			{#if inputMode === 'dial'}
				<div class="tp-display-row">
					<button
						type="button"
						class="tp-tile tabular"
						class:is-active={activeUnit === 'hour'}
						data-unit="hour"
						aria-label="Select hour"
						aria-pressed={activeUnit === 'hour'}
						onclick={() => (activeUnit = 'hour')}
						onkeydown={(e) => handleUnitKeydown(e, 'hour')}
					>
						{pad2(draftHour)}
					</button>
					<span class="tp-colon" aria-hidden="true">:</span>
					<button
						type="button"
						class="tp-tile tabular"
						class:is-active={activeUnit === 'minute'}
						data-unit="minute"
						aria-label="Select minute"
						aria-pressed={activeUnit === 'minute'}
						onclick={() => (activeUnit = 'minute')}
						onkeydown={(e) => handleUnitKeydown(e, 'minute')}
					>
						{pad2(draftMinute)}
					</button>
				</div>

				<div
					bind:this={dialEl}
					class="tp-dial"
					class:is-dragging={dragging}
					style:width={`${DIAL_SIZE}px`}
					style:height={`${DIAL_SIZE}px`}
					role="group"
					aria-label={activeUnit === 'hour' ? 'Choose hour' : 'Choose minute'}
					onpointerdown={handleDialPointerDown}
					onpointermove={handleDialPointerMove}
					onpointerup={handleDialPointerUp}
					onpointercancel={() => (dragging = false)}
				>
					<div class="tp-dial-pivot" aria-hidden="true"></div>
					<div
						class="tp-dial-hand"
						aria-hidden="true"
						style:height={`${handRadius}px`}
						style:transform={`translate(-50%, -100%) rotate(${handAngleDeg}deg)`}
					></div>
					<div
						class="tp-dial-knob"
						class:is-inner={isInnerHour}
						aria-hidden="true"
						style:left={`${handTipPos.x}px`}
						style:top={`${handTipPos.y}px`}
					>
						{#if isBetweenMinuteMarks}
							<span class="tp-dial-knob-dot"></span>
						{/if}
					</div>

					{#if activeUnit === 'hour'}
						{#each OUTER_HOURS as h, idx (h)}
							{@const pos = dialPoint(idx, OUTER_RADIUS)}
							<button
								type="button"
								class="tp-dial-num tabular"
								class:is-selected={draftHour === h}
								data-hour={h}
								aria-label={`${pad2(h)} hours`}
								aria-pressed={draftHour === h}
								style:left={`${pos.x}px`}
								style:top={`${pos.y}px`}
								onclick={() => handleHourButtonClick(h)}
							>
								{h}
							</button>
						{/each}
						{#each INNER_HOURS as h, idx (h)}
							{@const pos = dialPoint(idx, INNER_RADIUS)}
							<button
								type="button"
								class="tp-dial-num is-inner tabular"
								class:is-selected={draftHour === h}
								data-hour={h}
								aria-label={`${pad2(h)} hours`}
								aria-pressed={draftHour === h}
								style:left={`${pos.x}px`}
								style:top={`${pos.y}px`}
								onclick={() => handleHourButtonClick(h)}
							>
								{h === 0 ? '00' : h}
							</button>
						{/each}
					{:else}
						{#each MINUTE_MARKS as m, idx (m)}
							{@const pos = dialPoint(idx, OUTER_RADIUS)}
							<button
								type="button"
								class="tp-dial-num tabular"
								class:is-selected={draftMinute === m}
								data-minute={m}
								aria-label={`${pad2(m)} minutes`}
								aria-pressed={draftMinute === m}
								style:left={`${pos.x}px`}
								style:top={`${pos.y}px`}
								onclick={() => handleMinuteButtonClick(m)}
							>
								{pad2(m)}
							</button>
						{/each}
					{/if}
				</div>
			{:else}
				<form
					class="tp-kb-form"
					onsubmit={(e) => {
						e.preventDefault();
						commitDone();
					}}
				>
					<div class="tp-kb-col">
						<input
							bind:this={hourInputEl}
							type="text"
							inputmode="numeric"
							autocomplete="off"
							maxlength="2"
							class="tp-kb-input tabular"
							aria-label="Hour"
							value={hourText}
							oninput={handleHourTextInput}
							onblur={() => (hourText = pad2(draftHour))}
							onkeydown={(e) => {
								if (e.key === 'ArrowUp') {
									e.preventDefault();
									stepHour(1);
								} else if (e.key === 'ArrowDown') {
									e.preventDefault();
									stepHour(-1);
								}
							}}
						/>
						<span class="tp-kb-label">Hour</span>
					</div>
					<span class="tp-colon tp-kb-colon" aria-hidden="true">:</span>
					<div class="tp-kb-col">
						<input
							bind:this={minuteInputEl}
							type="text"
							inputmode="numeric"
							autocomplete="off"
							maxlength="2"
							class="tp-kb-input tabular"
							aria-label="Minute"
							value={minuteText}
							oninput={handleMinuteTextInput}
							onblur={() => (minuteText = pad2(draftMinute))}
							onkeydown={(e) => {
								if (e.key === 'ArrowUp') {
									e.preventDefault();
									stepMinute(e.shiftKey ? 5 : 1);
								} else if (e.key === 'ArrowDown') {
									e.preventDefault();
									stepMinute(e.shiftKey ? -5 : -1);
								}
							}}
						/>
						<span class="tp-kb-label">Minute</span>
					</div>
				</form>
			{/if}

			<div class="tp-footer">
				<div class="tp-foot-left">
					<button
						type="button"
						class="tp-mode-btn"
						aria-label={inputMode === 'dial' ? 'Switch to keyboard input' : 'Switch to clock dial'}
						title={inputMode === 'dial' ? 'Type time' : 'Clock dial'}
						onclick={() => void toggleInputMode()}
					>
						<Icon name={inputMode === 'dial' ? 'keyboard' : 'clock'} size={16} />
					</button>
					<button type="button" class="tp-foot-btn" onclick={pickNow}>Now</button>
					{#if clearable && value}
						<button type="button" class="tp-foot-btn tp-clear" onclick={() => clearTime()}>Clear</button>
					{/if}
				</div>
				<button type="button" class="tp-foot-btn is-tonal" onclick={commitDone}>Done</button>
			</div>
		</div>
	{/if}
</div>

<style>
	.tp-anchor {
		position: relative;
		display: flex;
		width: 100%;
		min-width: 0;
	}

	.tp-input-wrap {
		display: flex;
		align-items: center;
		width: 100%;
		min-width: 0;
		height: var(--control-h);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-input);
		transition: background var(--motion-effect-fast), outline-color var(--motion-effect-fast);
	}

	.tp-input-wrap:hover:not(.is-disabled):not(.is-open) {
		background: var(--bg-elevated);
	}

	.tp-input-wrap.is-open,
	.tp-input-wrap:has(.tp-input-btn:focus-visible) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
		background: var(--bg-input);
	}

	.tp-input-wrap.is-disabled {
		opacity: 0.5;
	}

	.tp-input-btn {
		flex: 1;
		min-width: 0;
		height: 100%;
		padding: 0 14px;
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: var(--input-font-size);
		line-height: 22px;
		text-align: left;
		color: var(--text-primary);
		background: transparent;
		white-space: nowrap;
	}

	.tp-input-btn:focus-visible {
		outline: none;
	}

	.tp-input-icon {
		display: inline-flex;
		align-items: center;
		color: var(--text-faint);
		flex-shrink: 0;
	}

	.tp-input-val {
		overflow: hidden;
		text-overflow: ellipsis;
		font-weight: 500;
	}

	.is-placeholder {
		color: var(--text-faint);
		font-weight: 400;
	}

	.tp-clear-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 30px;
		height: 30px;
		margin-right: 6px;
		border-radius: var(--radius-pill);
		color: var(--text-faint);
		flex-shrink: 0;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.tp-clear-btn:hover {
		background: var(--bg-ghost-hover);
		color: var(--text-primary);
	}

	.tp-popover {
		position: fixed;
		z-index: 145;
		width: min(300px, calc(100vw - 24px));
		max-height: calc(100dvh - 16px);
		overflow: auto;
		padding: 18px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-elevated);
		color: var(--text-primary);
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 16px;
		user-select: none;
		-webkit-user-select: none;
	}

	.tp-eyebrow {
		width: 100%;
		font-size: 12px;
		font-weight: 600;
		letter-spacing: 0.02em;
		color: var(--text-secondary);
	}

	.tp-display-row {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		width: 100%;
	}

	.tp-tile {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 92px;
		height: 64px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 36px;
		font-weight: 500;
		line-height: 1;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.tp-tile:hover:not(.is-active) {
		background: var(--surface-container-highest);
	}

	.tp-tile:active {
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.97);
	}

	.tp-tile.is-active {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.tp-colon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 18px;
		font-size: 32px;
		font-weight: 600;
		line-height: 1;
		color: var(--text-secondary);
	}

	.tp-dial {
		position: relative;
		border-radius: 50%;
		background: var(--bg-card);
		touch-action: none;
		cursor: pointer;
		flex-shrink: 0;
	}

	.tp-dial-pivot {
		position: absolute;
		left: 50%;
		top: 50%;
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--accent);
		transform: translate(-50%, -50%);
		pointer-events: none;
		z-index: 1;
	}

	.tp-dial-hand {
		position: absolute;
		left: 50%;
		top: 50%;
		width: 2px;
		background: var(--accent);
		transform-origin: 50% 100%;
		pointer-events: none;
		z-index: 1;
		transition:
			transform 180ms cubic-bezier(0.2, 0, 0, 1),
			height 180ms cubic-bezier(0.2, 0, 0, 1);
	}

	.tp-dial-knob {
		position: absolute;
		width: 36px;
		height: 36px;
		border-radius: 50%;
		background: var(--accent);
		transform: translate(-50%, -50%);
		pointer-events: none;
		z-index: 1;
		display: flex;
		align-items: center;
		justify-content: center;
		transition:
			left 180ms cubic-bezier(0.2, 0, 0, 1),
			top 180ms cubic-bezier(0.2, 0, 0, 1),
			width 180ms cubic-bezier(0.2, 0, 0, 1),
			height 180ms cubic-bezier(0.2, 0, 0, 1);
	}

	.tp-dial-knob.is-inner {
		width: 32px;
		height: 32px;
	}

	.tp-dial.is-dragging .tp-dial-hand,
	.tp-dial.is-dragging .tp-dial-knob {
		transition: none;
	}

	.tp-dial-knob-dot {
		width: 4px;
		height: 4px;
		border-radius: 50%;
		background: var(--accent-fg);
	}

	.tp-dial-num {
		position: absolute;
		width: 36px;
		height: 36px;
		padding: 0;
		border: 0;
		border-radius: 50%;
		background: transparent;
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 500;
		line-height: 1;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		transform: translate(-50%, -50%);
		z-index: 2;
		transition: color var(--motion-effect-fast);
	}

	.tp-dial-num.is-inner {
		width: 32px;
		height: 32px;
		font-size: 12px;
		color: var(--text-secondary);
	}

	.tp-dial-num:hover:not(.is-selected) {
		background: var(--state-hover);
	}

	.tp-dial-num.is-selected {
		color: var(--accent-fg);
		font-weight: 600;
	}

	.tp-kb-form {
		display: flex;
		align-items: flex-start;
		justify-content: center;
		gap: 6px;
		width: 100%;
		padding: 4px 0;
	}

	.tp-kb-col {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 6px;
	}

	.tp-kb-input {
		width: 92px;
		height: 64px;
		padding: 0 8px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 34px;
		font-weight: 500;
		text-align: center;
		user-select: text;
		-webkit-user-select: text;
		transition: background var(--motion-effect-fast), outline-color var(--motion-effect-fast);
	}

	.tp-kb-input:focus {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
		outline: 2px solid var(--md-sys-color-primary);
		outline-offset: -2px;
	}

	.tp-kb-colon {
		height: 64px;
	}

	.tp-kb-label {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-secondary);
	}

	.tp-footer {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		width: 100%;
		padding-top: 2px;
	}

	.tp-foot-left {
		display: flex;
		align-items: center;
		gap: 2px;
	}

	.tp-mode-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.tp-mode-btn:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.tp-mode-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
	}

	.tp-foot-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: var(--btn-h-sm);
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		font-size: 14px;
		font-weight: 500;
		color: var(--tone-accent);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.tp-foot-btn:hover {
		background: var(--state-hover);
	}

	.tp-foot-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.tp-foot-btn.is-tonal {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-weight: 600;
	}

	.tp-foot-btn.is-tonal:hover {
		background: var(--tonal-bg-hover);
	}

	.tp-clear {
		color: var(--text-muted);
	}

	.tp-clear:hover {
		color: var(--text-primary);
	}
</style>
