<script lang="ts">
	import type { Snippet } from 'svelte';

	interface Props {
		checked?: boolean;
		disabled?: boolean;
		label?: string;
		description?: string;
		ariaLabel?: string;
		id?: string;
		name?: string;
		value?: string;
		class?: string;
		onchange?: (checked: boolean, event: Event) => void;
		leading?: Snippet;
	}

	let {
		checked = $bindable(false),
		disabled = false,
		label,
		description,
		ariaLabel,
		id,
		name,
		value,
		class: className = '',
		onchange,
		leading
	}: Props = $props();

	let hasText = $derived(Boolean(label || description || leading));

	function handleChange(event: Event) {
		const next = (event.currentTarget as HTMLInputElement).checked;
		checked = next;
		onchange?.(next, event);
	}
</script>

<label
	class="m3-switch-row {className}"
	class:is-standalone={!hasText}
	class:is-checked={checked}
	class:is-disabled={disabled}
>
	{#if leading}
		<span class="m3-switch-leading">
			{@render leading()}
		</span>
	{:else if label || description}
		<span class="m3-switch-copy">
			{#if label}
				<span class="m3-switch-label">{label}</span>
			{/if}
			{#if description}
				<span class="m3-switch-desc">{description}</span>
			{/if}
		</span>
	{/if}

	<span class="m3-switch-control">
		<input
			{id}
			{name}
			{value}
			type="checkbox"
			role="switch"
			class="m3-switch-input"
			aria-label={ariaLabel}
			aria-checked={checked}
			{checked}
			{disabled}
			onchange={handleChange}
		/>
		<span class="m3-switch-track" aria-hidden="true">
			<span class="m3-switch-thumb-wrap">
				<span class="m3-switch-halo"></span>
				<span class="m3-switch-thumb">
					<svg class="m3-switch-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round">
						<path d="M5 12.5 9.8 17.3 19 8" />
					</svg>
				</span>
			</span>
		</span>
	</span>
</label>

<style>
	.m3-switch-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 14px;
		min-height: 48px;
		width: 100%;
		cursor: pointer;
		user-select: none;
		-webkit-user-select: none;
		color: var(--text-primary);
		transition: background var(--motion-effect-fast);
	}

	.m3-switch-row.is-standalone {
		display: inline-flex;
		width: auto;
		min-height: 40px;
		gap: 0;
	}

	.m3-switch-row.is-disabled {
		cursor: not-allowed;
	}

	.m3-switch-leading {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
		flex: 1;
	}

	.m3-switch-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
		flex: 1;
	}

	.m3-switch-label {
		font-size: 14px;
		font-weight: 500;
		line-height: 20px;
		color: var(--text-primary);
	}

	.m3-switch-desc {
		font-size: 12.5px;
		font-weight: 400;
		line-height: 17px;
		color: var(--text-secondary);
	}

	.m3-switch-row.is-disabled .m3-switch-copy,
	.m3-switch-row.is-disabled .m3-switch-leading {
		opacity: 0.52;
	}

	/* Material 3 Expressive Switch: 52x32 pill track + 16->24->28px morphing thumb */
	.m3-switch-control {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: 52px;
		height: 32px;
	}

	/* Reset global custom checkbox appearance inside Switch */
	.m3-switch-input {
		position: absolute;
		inset: -8px;
		width: calc(100% + 16px);
		height: calc(100% + 16px);
		margin: 0;
		padding: 0;
		opacity: 0;
		border: 0;
		background: transparent;
		cursor: inherit;
		z-index: 2;
	}

	.m3-switch-input::after {
		display: none;
	}

	.m3-switch-track {
		position: relative;
		display: flex;
		align-items: center;
		width: 52px;
		height: 32px;
		border-radius: var(--radius-pill);
		background: var(--md-sys-color-surface-container-highest);
		border: 2px solid var(--md-sys-color-outline);
		transition:
			background var(--motion-effect-default),
			border-color var(--motion-effect-default);
	}

	.m3-switch-input:focus-visible + .m3-switch-track {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-offset);
	}

	.m3-switch-thumb-wrap {
		position: relative;
		display: flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		margin-left: 0;
		transform: translateX(0);
		transition: transform var(--motion-spatial-fast);
	}

	.m3-switch-halo {
		position: absolute;
		width: 40px;
		height: 40px;
		border-radius: 50%;
		background: var(--md-sys-color-on-surface);
		opacity: 0;
		transform: scale(0.75);
		pointer-events: none;
		transition:
			opacity var(--motion-effect-fast),
			transform var(--motion-spatial-fast),
			background var(--motion-effect-fast);
	}

	.m3-switch-thumb {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 16px;
		height: 16px;
		border-radius: 50%;
		background: var(--md-sys-color-outline);
		color: var(--md-sys-color-surface-container-highest);
		transition:
			width var(--motion-spatial-fast),
			height var(--motion-spatial-fast),
			background var(--motion-effect-default),
			color var(--motion-effect-default);
	}

	.m3-switch-check {
		width: 14px;
		height: 14px;
		opacity: 0;
		transform: scale(0.4) rotate(-18deg);
		transition:
			opacity var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}

	/* Hover state layer (8%) */
	.m3-switch-row:not(.is-disabled):hover .m3-switch-halo {
		opacity: 0.08;
		transform: scale(1);
	}

	.m3-switch-row:not(.is-disabled):hover .m3-switch-thumb {
		background: var(--md-sys-color-on-surface-variant);
	}

	/* Pressed M3 Expressive thumb expansion (28px) + state layer (12%) */
	.m3-switch-row:not(.is-disabled):active .m3-switch-halo {
		opacity: 0.12;
		transform: scale(1);
	}

	.m3-switch-row:not(.is-disabled):active .m3-switch-thumb {
		width: 28px;
		height: 28px;
	}

	/* Checked state */
	.m3-switch-input:checked + .m3-switch-track {
		background: var(--md-sys-color-primary);
		border-color: var(--md-sys-color-primary);
	}

	.m3-switch-input:checked + .m3-switch-track .m3-switch-thumb-wrap {
		transform: translateX(20px);
	}

	.m3-switch-input:checked + .m3-switch-track .m3-switch-halo {
		background: var(--md-sys-color-primary);
	}

	.m3-switch-input:checked + .m3-switch-track .m3-switch-thumb {
		width: 24px;
		height: 24px;
		background: var(--md-sys-color-on-primary);
		color: var(--md-sys-color-on-primary-container);
	}

	.m3-switch-row:not(.is-disabled):hover .m3-switch-input:checked + .m3-switch-track .m3-switch-thumb {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.m3-switch-row:not(.is-disabled):active .m3-switch-input:checked + .m3-switch-track .m3-switch-thumb {
		width: 28px;
		height: 28px;
	}

	.m3-switch-input:checked + .m3-switch-track .m3-switch-check {
		opacity: 1;
		transform: scale(1) rotate(0deg);
	}

	/* Disabled state */
	.m3-switch-row.is-disabled .m3-switch-track {
		opacity: 0.38;
	}

	@media (prefers-reduced-motion: reduce) {
		.m3-switch-track,
		.m3-switch-thumb-wrap,
		.m3-switch-halo,
		.m3-switch-thumb,
		.m3-switch-check {
			transition: none;
		}
	}
</style>
