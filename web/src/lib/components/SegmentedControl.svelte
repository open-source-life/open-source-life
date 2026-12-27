<script lang="ts">
	import type { ComponentProps } from 'svelte';
	import Icon from './Icon.svelte';

	type IconName = ComponentProps<typeof Icon>['name'];
	export interface Segment {
		value: string;
		label: string;
		icon?: IconName;
		badge?: string;
		id?: string;
	}

	interface Props {
		items: Segment[];
		value: string;
		label: string;
		mode?: 'group' | 'tabs';
		onchange: (value: string) => void;
		controls?: string;
		variant?: 'pill' | 'underline';
		size?: 'sm' | 'xs';
		inline?: boolean;
		position?: number;
		dragging?: boolean;
		class?: string;
	}

	let {
		items,
		value,
		label,
		mode = 'group',
		onchange,
		controls,
		variant = 'pill',
		size = 'sm',
		inline = false,
		position,
		dragging = false,
		class: className = ''
	}: Props = $props();
	let root: HTMLDivElement | undefined = $state();
	let indicatorX = $state(0);
	let selectedIndex = $derived(Math.max(0, items.findIndex((item) => item.value === value)));
	let indicatorPosition = $derived(position ?? selectedIndex);

	function updateIndicator() {
		const buttons = [...(root?.querySelectorAll<HTMLElement>('[data-segment]') ?? [])];
		const centers = buttons.map((button) => button.offsetLeft + button.offsetWidth / 2 - 24);
		const lower = Math.floor(indicatorPosition);
		const upper = Math.min(centers.length - 1, lower + 1);
		if (centers[lower] !== undefined) indicatorX = centers[lower] + (centers[upper] - centers[lower]) * (indicatorPosition - lower);
	}

	$effect(() => {
		indicatorPosition;
		items;
		if (variant === 'underline') updateIndicator();
	});

	$effect(() => {
		if (!root || variant !== 'underline' || typeof ResizeObserver === 'undefined') return;
		const observer = new ResizeObserver(updateIndicator);
		observer.observe(root);
		return () => observer.disconnect();
	});

	function keydown(event: KeyboardEvent, index: number) {
		if (event.metaKey || event.ctrlKey || event.altKey) return;
		let next: number;
		switch (event.key) {
			case 'ArrowRight': next = (index + 1) % items.length; break;
			case 'ArrowLeft': next = (index + items.length - 1) % items.length; break;
			case 'Home': next = 0; break;
			case 'End': next = items.length - 1; break;
			default: return;
		}
		event.preventDefault();
		event.stopPropagation();
		const buttons = (event.currentTarget as HTMLElement).parentElement?.querySelectorAll<HTMLButtonElement>('[data-segment]');
		buttons?.[next]?.focus();
		onchange(items[next].value);
	}
</script>

<div
	bind:this={root}
	class="segmented {className}"
	class:is-underline={variant === 'underline'}
	class:is-xs={size === 'xs'}
	class:is-inline={inline}
	role={mode === 'tabs' ? 'tablist' : 'group'}
	aria-label={label}
>
	{#each items as item, index (item.value)}
		{@const selected = item.value === value}
		<button
			type="button"
			data-segment
			id={item.id}
			role={mode === 'tabs' ? 'tab' : undefined}
			aria-selected={mode === 'tabs' ? selected : undefined}
			aria-pressed={mode === 'group' ? selected : undefined}
			aria-controls={mode === 'tabs' ? controls : undefined}
			tabindex={mode === 'tabs' ? (selected ? 0 : -1) : undefined}
			class="segment"
			onclick={() => onchange(item.value)}
			onkeydown={(event) => keydown(event, index)}
		>
			{#if item.icon}<Icon name={item.icon} size={18} />{/if}
			<span class="segment-label">{item.label}</span>
			{#if item.badge}<span class="segment-badge tabular">{item.badge}</span>{/if}
		</button>
	{/each}
	{#if variant === 'underline'}
		<span
			class="active-indicator"
			class:is-dragging={dragging}
			aria-hidden="true"
			style:transform={`translate3d(${indicatorX}px, 0, 0)`}
		></span>
	{/if}
</div>

<style>
	.segmented:not(.is-underline):not(.is-inline) {
		container-type: inline-size;
	}

	/* Material 3 Expressive Connected Button Group (Small — 40px default, XS — 32px):
	   2px separated tonal buttons, 8px inner / full-pill outer ends,
	   selected button morphs all 4 corners to full pill with spring motion. */
	.segmented {
		display: flex;
		align-items: stretch;
		width: 100%;
		height: var(--btn-h-sm);
		padding: 0;
		gap: 2px;
		border-radius: var(--radius-pill);
		background: transparent;
	}

	.segmented.is-inline {
		display: inline-flex;
		width: auto;
		flex: 0 0 auto;
	}

	.segmented.is-xs {
		height: var(--btn-h-xs);
	}

	.segment {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex: 1 1 0;
		min-width: 0;
		height: var(--btn-h-sm);
		padding: 0 16px;
		gap: 8px;
		border: 0;
		border-radius: var(--radius-btn-inner);
		background: var(--surface-container-high, var(--bg-control));
		color: var(--md-sys-color-on-surface-variant, var(--text-secondary));
		font-size: 14px;
		font-weight: 500;
		line-height: 20px;
		white-space: nowrap;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.segmented.is-inline .segment {
		flex: 0 0 auto;
	}

	.segmented.is-xs .segment {
		height: var(--btn-h-xs);
		padding: 0 12px;
		gap: 5px;
		font-size: 0.8125rem;
		line-height: 18px;
	}

	.segmented.is-xs .segment:not([aria-selected='true']):not([aria-pressed='true']) {
		background: var(--bg-card);
	}

	.segmented.is-xs .segment:not([aria-selected='true']):not([aria-pressed='true']):hover {
		background: var(--bg-card-hover);
	}

	@container (max-width: 334px) {
		.segmented:not(.is-underline) .segment {
			padding-inline: 6px;
			gap: 5px;
		}
	}

	@container (max-width: 270px) {
		.segmented:not(.is-underline) .segment :global(svg) {
			display: none;
		}
	}

	.segment:first-child {
		border-top-left-radius: var(--radius-pill);
		border-bottom-left-radius: var(--radius-pill);
	}

	.segment:last-child {
		border-top-right-radius: var(--radius-pill);
		border-bottom-right-radius: var(--radius-pill);
	}

	.segment:hover {
		background: var(--bg-hover);
		color: var(--md-sys-color-on-surface, var(--text-primary));
	}

	.segment:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.segment[aria-selected='true'],
	.segment[aria-pressed='true'] {
		border-radius: var(--radius-pill);
		background: var(--md-sys-color-secondary);
		color: var(--md-sys-color-on-secondary);
		font-weight: 600;
	}

	.segment[aria-selected='true']:hover,
	.segment[aria-pressed='true']:hover {
		background: color-mix(in srgb, var(--md-sys-color-on-secondary) 8%, var(--md-sys-color-secondary));
		color: var(--md-sys-color-on-secondary);
	}

	.segment[aria-selected='true']:active,
	.segment[aria-pressed='true']:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.segment:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.segment-label {
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.is-underline {
		height: 56px;
		padding: 0 4px;
		gap: 0;
		border-radius: 0;
		background: transparent;
	}

	.is-underline .segment {
		position: relative;
		height: 56px;
		padding: 0 16px;
		border-radius: var(--radius-md) var(--radius-md) 0 0;
		background: transparent;
		font-size: 16px;
	}

	.is-underline .segment-label {
		overflow: visible;
		text-overflow: clip;
	}

	.is-underline {
		position: relative;
	}

	.active-indicator {
		position: absolute;
		bottom: 0;
		left: 0;
		width: 48px;
		height: 3px;
		border-radius: var(--radius-pill) var(--radius-pill) 0 0;
		background: var(--accent);
		pointer-events: none;
		transition: transform var(--motion-spatial-default);
	}

	.active-indicator.is-dragging {
		transition: none;
	}

	.is-underline .segment:hover {
		background: var(--state-hover);
	}

	.is-underline .segment[aria-selected='true'] {
		border-radius: var(--radius-md) var(--radius-md) 0 0;
		background: transparent;
		color: var(--accent);
		font-weight: 500;
	}

	.is-underline .segment[aria-selected='true']:hover {
		background: var(--state-hover);
		color: var(--accent);
	}

	.is-underline .segment:focus-visible {
		outline: none;
	}

	.is-underline .segment:focus-visible::after {
		content: '';
		position: absolute;
		inset: 4px 2px 6px;
		border-radius: var(--radius-md);
		box-shadow: inset 0 0 0 var(--focus-ring-width) var(--focus-ring);
		pointer-events: none;
	}

	@media (min-width: 1024px) {
		.is-underline,
		.is-underline .segment {
			height: 64px;
		}
	}

	.segment-badge {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 24px;
		height: 24px;
		padding: 0 6px;
		border-radius: var(--radius-pill);
		background: var(--state-hover);
		color: currentColor;
		font-size: 12px;
	}
</style>
