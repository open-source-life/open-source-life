<script lang="ts">
	import { onMount, tick } from 'svelte';
	import Icon from './Icon.svelte';
	import { springIn } from '../motion';
	import { anchoredPopoverStyle } from '../popover-position';

	export interface SelectOption {
		value: string;
		label: string;
		triggerLabel?: string;
	}
	interface Props {
		value: string;
		label: string;
		options: SelectOption[];
		disabled?: boolean;
		size?: 'default' | 'compact';
		surface?: 'input' | 'card' | 'control';
		menuMinWidth?: number;
		onchange?: (value: string) => void;
	}

	let {
		value = $bindable(),
		label,
		options,
		disabled = false,
		size = 'default',
		surface = 'input',
		menuMinWidth,
		onchange
	}: Props = $props();
	const uid = $props.id();
	let root: HTMLDivElement | undefined = $state();
	let trigger: HTMLButtonElement | undefined = $state();
	let menu: HTMLDivElement | undefined = $state();
	let open = $state(false);
	let menuStyle = $state('');
	let menuId = $derived(`select-${uid}-${label.toLowerCase().replace(/[^a-z0-9]+/g, '-')}`);
	let selectedOption = $derived(options.find((option) => option.value === value));
	let selectedLabel = $derived(selectedOption?.triggerLabel ?? selectedOption?.label ?? 'Select…');
	let resolvedMinWidth = $derived(menuMinWidth ?? (size === 'compact' ? 148 : 200));

	function positionMenu() {
		menuStyle = anchoredPopoverStyle(trigger, menu, {
			gap: 4,
			fallbackWidth: resolvedMinWidth,
			fallbackHeight: Math.min(320, options.length * 48 + 8),
			width: Math.max(trigger?.getBoundingClientRect().width ?? resolvedMinWidth, resolvedMinWidth)
		});
	}

	async function openMenu() {
		if (disabled) return;
		open = true;
		await tick();
		positionMenu();
		menu?.querySelector<HTMLButtonElement>('[aria-selected="true"]')?.focus();
	}

	function closeMenu(focus = false) {
		open = false;
		if (focus) trigger?.focus();
	}

	function choose(option: SelectOption) {
		value = option.value;
		onchange?.(value);
		closeMenu(true);
	}

	function menuKeydown(event: KeyboardEvent) {
		if (event.key === 'Escape') {
			event.preventDefault(); event.stopPropagation(); closeMenu(true); return;
		}
		if (event.key === 'Tab') { closeMenu(); return; }
		const buttons = [...(menu?.querySelectorAll<HTMLButtonElement>('[role="option"]') ?? [])];
		const current = buttons.indexOf(document.activeElement as HTMLButtonElement);
		let next: number;
		switch (event.key) {
			case 'ArrowDown': next = Math.min(buttons.length - 1, current + 1); break;
			case 'ArrowUp': next = Math.max(0, current - 1); break;
			case 'Home': next = 0; break;
			case 'End': next = buttons.length - 1; break;
			default: return;
		}
		event.preventDefault();
		buttons[next]?.focus();
	}

	onMount(() => {
		const outside = (event: PointerEvent) => {
			if (event.target instanceof Node && !root?.contains(event.target) && !menu?.contains(event.target)) closeMenu();
		};
		const reposition = () => { if (open) positionMenu(); };
		const blur = () => closeMenu();
		document.addEventListener('pointerdown', outside, true);
		window.addEventListener('resize', reposition);
		window.addEventListener('blur', blur);
		return () => {
			document.removeEventListener('pointerdown', outside, true);
			window.removeEventListener('resize', reposition);
			window.removeEventListener('blur', blur);
		};
	});
</script>

<div class="select-shell" class:is-compact={size === 'compact'} bind:this={root}>
	<button
		bind:this={trigger}
		type="button"
		class="select-trigger surface-{surface}"
		class:is-compact={size === 'compact'}
		class:is-open={open}
		aria-label={label}
		aria-haspopup="listbox"
		aria-expanded={open}
		aria-controls={menuId}
		{disabled}
		onclick={() => open ? closeMenu() : void openMenu()}
		onkeydown={(event) => {
			if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
				event.preventDefault(); void openMenu();
			}
		}}
	>
		<span class="select-value">{selectedLabel}</span>
		<Icon name="chevron-down" size={size === 'compact' ? 16 : 20} />
	</button>
</div>

{#if open}
	<div
		bind:this={menu}
		id={menuId}
		class="select-menu"
		style={menuStyle}
		role="listbox"
		tabindex={-1}
		aria-label={label}
		transition:springIn={{ duration: 280, y: 6, scale: 0.98 }}
		onkeydown={menuKeydown}
	>
		{#each options as option (option.value)}
			<button
				type="button"
				role="option"
				aria-selected={option.value === value}
				class="select-option"
				onclick={() => choose(option)}
			>
				<span class="option-check">{#if option.value === value}<Icon name="check" size={18} />{/if}</span>
				<span>{option.label}</span>
			</button>
		{/each}
	</div>
{/if}

<style>
	.select-shell { width: 100%; min-width: 0; }
	.select-shell.is-compact { width: auto; flex: 0 0 auto; }
	.select-trigger {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		width: 100%;
		height: var(--control-h);
		padding: 0 16px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-input);
		color: var(--text-primary);
		font-size: 16px;
		text-align: left;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}
	.select-trigger.surface-card { background: var(--bg-card); }
	.select-trigger.surface-control { background: var(--bg-control); }
	.select-trigger.is-compact {
		width: auto;
		height: var(--btn-h-xs);
		padding: 0 10px 0 14px;
		gap: 6px;
		border-radius: var(--radius-pill);
		font-size: 0.8125rem;
		font-weight: 560;
	}
	.select-trigger:hover { background: var(--bg-elevated); }
	.select-trigger.surface-card:hover { background: var(--bg-card-hover); }
	.select-trigger:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}
	.select-trigger.is-open { background: var(--surface-container-highest); }
	.select-trigger.is-compact.is-open {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-btn-selected-sm);
	}
	.select-trigger.is-compact.is-open :global(svg) { color: var(--tonal-fg); }
	.select-trigger :global(svg) { flex-shrink: 0; color: var(--text-secondary); }
	.select-value { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
	.select-menu {
		position: fixed;
		z-index: 130;
		max-height: 320px;
		overflow-y: auto;
		padding: 6px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high);
		transform-origin: 50% 0;
	}
	.select-option {
		display: flex;
		align-items: center;
		gap: 10px;
		width: 100%;
		min-height: 44px;
		padding: 0 14px 0 10px;
		border: 0;
		border-radius: var(--radius-md);
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 500;
		text-align: left;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}
	.select-option:hover { background: var(--state-hover); }
	.select-option:focus-visible { outline-offset: var(--focus-ring-inset-offset); }
	.select-option[aria-selected='true'] { background: var(--tonal-bg); color: var(--tonal-fg); font-weight: 580; }
	.select-option[aria-selected='true']:hover { background: var(--tonal-bg-hover); }
	.option-check { display: inline-flex; width: 20px; flex-shrink: 0; }
</style>
