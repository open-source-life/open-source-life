<script lang="ts">
	import { onDestroy, type ComponentProps } from 'svelte';
	import { appStore } from '../state/store.svelte';
	import Icon from './Icon.svelte';

	interface Props {
		text: string;
		label: string;
		title: string;
		successMessage?: string;
		leadingIcon?: ComponentProps<typeof Icon>['name'];
		showCopyIcon?: boolean;
		compact?: boolean;
		pill?: boolean;
		mono?: boolean;
		field?: boolean;
		surface?: 'inset' | 'surface' | 'control';
		class?: string;
	}

	let {
		text,
		label,
		title,
		successMessage = 'Copied',
		leadingIcon,
		showCopyIcon = true,
		compact = false,
		pill = false,
		mono = true,
		field = false,
		surface = 'inset',
		class: className = ''
	}: Props = $props();

	let copiedText = $state<string | null>(null);
	let copyTimer: ReturnType<typeof setTimeout> | null = null;
	let copied = $derived(copiedText === text);

	async function copy() {
		try {
			await navigator.clipboard.writeText(text);
			copiedText = text;
			if (copyTimer) clearTimeout(copyTimer);
			copyTimer = setTimeout(() => {
				copiedText = null;
				copyTimer = null;
			}, 1400);
			appStore.notify(successMessage, 'success');
		} catch {
			appStore.notify('Copy failed', 'error');
		}
	}

	onDestroy(() => {
		if (copyTimer) clearTimeout(copyTimer);
	});
</script>

<button
	type="button"
	class="btn copy-chip {className}"
	class:mono
	class:is-compact={compact}
	class:is-pill={pill}
	class:is-field={field}
	class:is-copied={copied}
	data-surface={surface}
	{title}
	onclick={copy}
>
	{#if leadingIcon}
		<Icon name={leadingIcon} size={11} />
	{/if}
	<span class="copy-chip-label">{label}</span>
	{#if showCopyIcon}
		<Icon name={copied ? 'check' : 'copy'} size={11} />
	{/if}
</button>

<style>
	.copy-chip {
		justify-content: flex-start;
		gap: 6px;
		max-width: 100%;
		height: auto;
		min-height: 32px;
		padding: 4px 10px;
		border-radius: var(--radius-sm);
		font-size: 12px;
		font-weight: 400;
		line-height: 18px;
		letter-spacing: normal;
		color: var(--text-secondary);
		background: var(--bg-inset);
	}
	.copy-chip[data-surface='surface'] {
		background: var(--bg-surface);
	}
	.copy-chip[data-surface='control'] {
		background: var(--bg-control);
	}
	.copy-chip.is-compact {
		min-height: 26px;
		padding: 3px 9px;
	}
	.copy-chip.is-pill {
		min-height: 32px;
		padding: 4px 12px;
		border-radius: var(--radius-pill);
	}
	.copy-chip.is-field {
		min-height: 24px;
		padding: 3px 8px;
		font-weight: 600;
		color: var(--text-primary);
	}
	.copy-chip:hover:not(:disabled) {
		color: var(--text-primary);
		background: var(--bg-hover);
	}
	.copy-chip.is-copied,
	.copy-chip.is-copied:hover:not(:disabled) {
		color: var(--tone-success-on-container);
		background: var(--tone-success-bg);
	}
	.copy-chip-label {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.copy-chip :global(svg) {
		flex-shrink: 0;
	}
	@media (pointer: coarse) {
		.copy-chip,
		.copy-chip.is-compact,
		.copy-chip.is-pill,
		.copy-chip.is-field {
			min-height: 48px;
		}
	}
</style>
