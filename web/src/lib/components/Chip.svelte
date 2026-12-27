<script lang="ts">
	import type { ComponentProps } from 'svelte';
	import Icon from './Icon.svelte';

	interface Props {
		label: string;
		icon?: ComponentProps<typeof Icon>['name'];
		dotColor?: string;
		tone?: 'accent' | 'success' | 'warning' | 'danger' | 'info';
		selected?: boolean;
		pressed?: boolean;
		size?: 'small' | 'medium';
		title?: string;
		onclick?: () => void;
		disabled?: boolean;
	}

	let { label, icon, dotColor, tone, selected = false, pressed, size = 'medium', title, onclick, disabled = false }: Props = $props();
</script>

{#if onclick}
	<button
		type="button"
		class="chip {tone ? `chip-${tone}` : ''}"
		class:is-selected={selected}
		class:chip-sm={size === 'small'}
		aria-pressed={pressed}
		{title}
		{onclick}
		{disabled}
	>
		{#if dotColor}<span class="chip-dot" style:background={dotColor} aria-hidden="true"></span>{/if}
		{#if icon}<Icon name={icon} size={16} />{/if}
		<span>{label}</span>
	</button>
{:else}
	<span class="chip {tone ? `chip-${tone}` : ''}" class:is-selected={selected} class:chip-sm={size === 'small'} {title}>
		{#if dotColor}<span class="chip-dot" style:background={dotColor} aria-hidden="true"></span>{/if}
		{#if icon}<Icon name={icon} size={16} />{/if}
		<span>{label}</span>
	</span>
{/if}

<style>
	.chip :global(svg) {
		flex-shrink: 0;
	}
	.chip-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		flex-shrink: 0;
	}
</style>
