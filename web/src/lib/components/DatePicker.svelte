<script lang="ts">
	import { popoverKeyboard } from '../keyboard';
	import { onMount, tick } from 'svelte';
	import {
		formatDisplayDate,
		formatISODate,
		formatShortDateLabel
	} from '../registry/formatting';
	import DateCalendar from './DateCalendar.svelte';
	import Icon from './Icon.svelte';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';

	interface Props {
		value?: string;
		id?: string;
		size?: 'md' | 'sm';
		variant?: 'input' | 'subtle' | 'group' | 'icon';
		align?: 'left' | 'right';
		placeholder?: string;
		ariaLabel?: string;
		title?: string;
		clearable?: boolean;
		disabled?: boolean;
		timezone?: string;
		defaultIso?: string;
		showJumpInput?: boolean;
		onchange?: (value: string) => void;
	}

	let {
		value = $bindable(''),
		id,
		size = 'md',
		variant = 'input',
		align = 'left',
		placeholder = 'Select date',
		ariaLabel = 'Select date',
		title,
		clearable = false,
		disabled = false,
		timezone,
		defaultIso,
		showJumpInput = false,
		onchange
	}: Props = $props();

	let open = $state(false);
	let anchorEl: HTMLDivElement | undefined = $state();
	let triggerEl: HTMLButtonElement | undefined = $state();
	let popoverEl: HTMLDivElement | undefined = $state();
	let popoverStyle = $state('');

	let todayIso = $derived(defaultIso ?? formatISODate(new Date(), timezone));
	let isCustomIconDate = $derived(variant === 'icon' && Boolean(value) && value !== todayIso);
	let displayText = $derived.by(() => {
		if (!value) return '';
		if (variant === 'icon') return formatShortDateLabel(value);
		return formatDisplayDate(value);
	});

	function updatePosition() {
		if (!open) return;
		popoverStyle = anchoredPopoverStyle(triggerEl, popoverEl, { align, gap: 6, fallbackWidth: 268, fallbackHeight: 320 });
	}

	async function toggleOpen() {
		if (disabled) return;
		open = !open;
		if (open) {
			await tick();
			updatePosition();
		}
	}

	function selectDate(iso: string) {
		value = iso;
		onchange?.(iso);
		open = false;
		triggerEl?.focus();
	}

	function clearDate(e?: MouseEvent) {
		e?.stopPropagation();
		value = '';
		onchange?.('');
		open = false;
		triggerEl?.focus();
	}

	onMount(() => popoverLifecycle({
		isOpen: () => open,
		anchor: () => anchorEl,
		popover: () => popoverEl,
		dismiss: () => open = false,
		reposition: updatePosition
	}));
</script>

<div
	class="dp-anchor"
	class:is-full={variant === 'input'}
	class:is-group={variant === 'group'}
	bind:this={anchorEl}
>
	{#if variant === 'icon'}
		<button
			bind:this={triggerEl}
			{id}
			type="button"
			class="btn btn-sm dp-icon-btn"
			class:btn-icon={!isCustomIconDate}
			class:is-custom={isCustomIconDate}
			class:is-open={open}
			aria-label={ariaLabel}
			aria-haspopup="dialog"
			aria-expanded={open}
			title={title ?? (isCustomIconDate ? `Date: ${value}` : ariaLabel)}
			{disabled}
			onclick={toggleOpen}
		>
			<Icon name="calendar" size={12} />
			{#if isCustomIconDate}
				<span class="tabular">{displayText}</span>
			{/if}
		</button>
	{:else if variant === 'group'}
		<button
			bind:this={triggerEl}
			{id}
			type="button"
			class="dp-group-btn tabular"
			class:is-open={open}
			aria-label={ariaLabel}
			aria-haspopup="dialog"
			aria-expanded={open}
			{title}
			{disabled}
			onclick={toggleOpen}
		>
			<Icon name="calendar" size={12} />
			<span>{displayText || placeholder}</span>
		</button>
	{:else if variant === 'subtle'}
		<button
			bind:this={triggerEl}
			{id}
			type="button"
			class="btn btn-subtle dp-subtle-btn tabular"
			class:btn-sm={size === 'sm'}
			class:is-open={open}
			aria-label={ariaLabel}
			aria-haspopup="dialog"
			aria-expanded={open}
			{title}
			{disabled}
			onclick={toggleOpen}
		>
			<Icon name="calendar" size={13} />
			<span class:is-placeholder={!displayText}>{displayText || placeholder}</span>
		</button>
	{:else}
		<div class="dp-input-wrap" class:control-sm={size === 'sm'} class:is-open={open} class:is-disabled={disabled}>
			<button
				bind:this={triggerEl}
				{id}
				type="button"
				class="dp-input-btn tabular"
				aria-label={ariaLabel}
				aria-haspopup="dialog"
				aria-expanded={open}
				{title}
				{disabled}
				onclick={toggleOpen}
			>
				<span class="dp-input-icon">
					<Icon name="calendar" size={13} />
				</span>
				<span class="dp-input-val" class:is-placeholder={!displayText}>
					{displayText || placeholder}
				</span>
			</button>
			{#if clearable && value && !disabled}
				<button
					type="button"
					class="dp-clear-btn"
					aria-label="Clear date"
					title="Clear date"
					onclick={clearDate}
				>
					<Icon name="x" size={12} />
				</button>
			{/if}
		</div>
	{/if}

	{#if open}
		<!-- Only prevent clicks from reaching a containing card; native controls handle keyboard input. -->
		<!-- svelte-ignore a11y_click_events_have_key_events -->
		<div
			bind:this={popoverEl}
			class="dp-popover"
			style={popoverStyle}
			use:popoverKeyboard={{ dismiss: () => open = false, trigger: () => triggerEl }}
			role="dialog"
			tabindex="-1"
			aria-label={ariaLabel}
			onclick={(e) => e.stopPropagation()}
		>
			<DateCalendar
				{value}
				{timezone}
				{clearable}
				{showJumpInput}
				onselect={selectDate}
				onclear={() => clearDate()}
			/>
		</div>
	{/if}
</div>

<style>
	.dp-anchor {
		position: relative;
		display: inline-flex;
		align-items: center;
	}

	.dp-anchor.is-full {
		display: flex;
		width: 100%;
	}

	.dp-anchor.is-group {
		display: inline-flex;
		align-items: stretch;
		height: 100%;
	}

	.dp-input-wrap {
		display: flex;
		align-items: center;
		width: 100%;
		height: var(--control-h);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-input);
		transition: background var(--motion-effect-fast), outline-color var(--motion-effect-fast);
	}

	.dp-input-wrap:hover:not(.is-disabled):not(.is-open) {
		background: var(--bg-elevated);
	}

	.dp-input-wrap.is-open,
	.dp-input-wrap:has(.dp-input-btn:focus-visible) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
		background: var(--bg-input);
	}

	.dp-input-wrap.is-disabled {
		opacity: 0.5;
	}

	.dp-input-btn {
		flex: 1;
		min-width: 0;
		height: 100%;
		padding: 0 18px;
		display: inline-flex;
		align-items: center;
		gap: 10px;
		font-size: var(--input-font-size);
		line-height: 24px;
		text-align: left;
		color: var(--text-primary);
		background: transparent;
		white-space: nowrap;
	}

	.dp-input-btn:focus-visible {
		outline: none;
	}

	.dp-input-icon {
		display: inline-flex;
		align-items: center;
		color: var(--text-faint);
		flex-shrink: 0;
	}

	.dp-input-val {
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.is-placeholder {
		color: var(--text-faint);
	}

	.dp-clear-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		margin-right: 8px;
		border-radius: var(--radius-pill);
		color: var(--text-faint);
		flex-shrink: 0;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.dp-clear-btn:hover {
		background: var(--bg-ghost-hover);
		color: var(--text-primary);
	}

	.dp-group-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: 100%;
		padding: 0 14px;
		border-radius: var(--radius-xs);
		font-size: 13px;
		font-weight: 500;
		color: var(--text-primary);
		background: transparent;
		white-space: nowrap;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.dp-group-btn:focus-visible {
		position: relative;
		z-index: 2;
	}

	.dp-group-btn:hover {
		background: var(--bg-hover);
	}

	.dp-group-btn:active,
	.dp-group-btn.is-open {
		background: var(--bg-active);
	}

	.dp-subtle-btn.is-open {
		background: var(--bg-active);
	}

	.dp-icon-btn {
		color: var(--text-faint);
	}

	.dp-icon-btn:hover,
	.dp-icon-btn.is-open {
		color: var(--text-primary);
		background: var(--bg-ghost-hover);
	}

	.dp-icon-btn.is-custom {
		color: var(--text-muted);
		padding: 0 8px;
	}

	.dp-popover {
		position: fixed;
		z-index: 120;
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		overflow: auto;
		padding: 12px;
		border-radius: var(--radius-xl);
		background: var(--bg-elevated);
		border: 0;
	}
</style>
