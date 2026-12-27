<script lang="ts">
	import type { Snippet } from 'svelte';
	import Icon from './Icon.svelte';

	export type DisclosureTone = 'neutral' | 'accent' | 'success' | 'warning' | 'danger' | 'info';

	interface Props {
		title: string;
		count?: number | string;
		status?: string;
		statusTone?: DisclosureTone;
		variant?: 'card' | 'inline';
		padded?: boolean;
		open?: boolean;
		children: Snippet;
	}

	let {
		title,
		count,
		status,
		statusTone = 'neutral',
		variant = 'card',
		padded = false,
		open = $bindable(false),
		children
	}: Props = $props();
</script>

<details class="disclosure" class:is-inline={variant === 'inline'} bind:open>
	<summary class="disclosure-summary">
		<span class="disclosure-lead">
			<span class="disclosure-chevron" aria-hidden="true">
				<Icon name="chevron-right" size={13} />
			</span>
			<span class="disclosure-title">{title}</span>
			{#if count !== undefined && count !== ''}
				<span class="disclosure-count tabular">{count}</span>
			{/if}
		</span>
		{#if status}
			<span
				class="pill"
				class:pill-accent={statusTone === 'accent'}
				class:pill-success={statusTone === 'success'}
				class:pill-warning={statusTone === 'warning'}
				class:pill-danger={statusTone === 'danger'}
				class:pill-info={statusTone === 'info'}
			>
				{status}
			</span>
		{/if}
	</summary>
	<div class="disclosure-body" class:is-padded={padded}>
		{@render children()}
	</div>
</details>

<style>
	.disclosure {
		border-radius: var(--radius-xl);
		background: var(--bg-subtle);
		overflow: hidden;
	}

	.disclosure.is-inline {
		border-radius: var(--radius-md);
		background: transparent;
	}

	.disclosure-summary {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		min-height: 58px;
		padding: 10px 20px;
		border-radius: var(--radius-xl);
		background: transparent;
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 600;
		cursor: pointer;
		user-select: none;
		list-style: none;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.disclosure-summary:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.disclosure.is-inline > .disclosure-summary {
		min-height: 50px;
		padding: 10px 16px;
		border-radius: var(--radius-md);
		font-size: 13.5px;
		font-weight: 500;
		color: var(--text-secondary);
	}

	.disclosure-summary::-webkit-details-marker {
		display: none;
	}

	.disclosure-summary:hover {
		background: var(--bg-card-hover);
	}

	.disclosure.is-inline > .disclosure-summary:hover {
		background: var(--bg-card-hover);
	}

	.disclosure-lead {
		display: inline-flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}

	.disclosure-chevron {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 24px;
		height: 24px;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		transition: transform var(--motion-spatial-fast), color var(--motion-effect-fast);
		flex-shrink: 0;
	}

	.disclosure[open] > .disclosure-summary .disclosure-chevron {
		transform: rotate(90deg);
		color: var(--text-primary);
	}

	.disclosure-title {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.disclosure-count {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-faint);
	}

	.disclosure-body {
		border-top: 0;
	}

	.disclosure-body.is-padded {
		padding: 20px;
	}
</style>
