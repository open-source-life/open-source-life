<script lang="ts">
	import { canHandleKey, consumeKey, popoverKeyboard } from '../keyboard';
	import { onMount, tick, type ComponentProps } from 'svelte';
	import Icon from './Icon.svelte';
	import { popoverLifecycle } from '../popover-lifecycle';
	import { anchoredPopoverStyle } from '../popover-position';

	export interface ActionMenuItem {
		id: string;
		label: string;
		icon?: ComponentProps<typeof Icon>['name'];
		tone?: 'default' | 'danger';
		disabled?: boolean;
		separatorBefore?: boolean;
		onclick: () => void;
	}

	interface Props {
		items: ActionMenuItem[];
		label?: string;
		align?: 'left' | 'right';
		subtle?: boolean;
	}

	let { items, label = 'More options', align = 'right', subtle = false }: Props = $props();

	let open = $state(false);
	let initialFocus = $state<'first' | 'last'>('first');
	let anchorEl: HTMLDivElement | undefined = $state();
	let triggerEl: HTMLButtonElement | undefined = $state();
	let popoverEl: HTMLDivElement | undefined = $state();
	let popoverStyle = $state('');

	function updatePosition() {
		if (!open) return;
		popoverStyle = anchoredPopoverStyle(triggerEl, popoverEl, { align, gap: 6, fallbackWidth: 184, fallbackHeight: 160 });
	}

	async function triggerKeydown(event: KeyboardEvent) {
		if (!canHandleKey(event) || event.metaKey || event.ctrlKey || event.altKey || !['ArrowDown', 'ArrowUp'].includes(event.key)) return;
		consumeKey(event);
		if (event.repeat) return;
		if (!open) { await toggleOpen(event.key === 'ArrowUp' ? 'last' : 'first'); return; }
		const buttons = popoverEl?.querySelectorAll<HTMLButtonElement>('[role="menuitem"]:not(:disabled)');
		(event.key === 'ArrowUp' ? buttons?.[buttons.length - 1] : buttons?.[0])?.focus();
	}

	async function toggleOpen(focus: 'first' | 'last' = 'first') {
		initialFocus = focus;
		open = !open;
		if (open) {
			await tick();
			updatePosition();
		}
	}

	onMount(() => popoverLifecycle({
		isOpen: () => open,
		anchor: () => anchorEl,
		popover: () => popoverEl,
		dismiss: () => open = false,
		reposition: updatePosition
	}));
</script>

<div class="action-menu-anchor" bind:this={anchorEl}>
	<button
		bind:this={triggerEl}
		type="button"
		class="btn btn-icon btn-sm"
		class:btn-subtle={subtle}
		class:is-open={open}
		aria-label={label}
		aria-haspopup="menu"
		aria-expanded={open}
		title={label}
		onkeydown={triggerKeydown}
		onclick={() => toggleOpen()}
	>
		<Icon name="more-horizontal" size={15} />
	</button>

	{#if open}
		<div
			bind:this={popoverEl}
			class="action-menu-popover"
			style={popoverStyle}
			use:popoverKeyboard={{ dismiss: () => open = false, trigger: () => triggerEl, menu: true, initialFocus }}
			role="menu"
			aria-label={label}
		>
			{#each items as action, idx (action.id)}
				{#if action.separatorBefore && idx > 0}
					<div class="action-menu-sep" role="separator"></div>
				{/if}
				<button
					type="button"
					class="action-menu-item"
					class:is-danger={action.tone === 'danger'}
					role="menuitem"
					disabled={action.disabled}
					onclick={() => {
						open = false;
						triggerEl?.focus();
						action.onclick();
					}}
				>
					{#if action.icon}
						<span class="action-menu-icon">
							<Icon name={action.icon} size={13} />
						</span>
					{/if}
					<span>{action.label}</span>
				</button>
			{/each}
		</div>
	{/if}
</div>

<style>
	.action-menu-anchor {
		position: relative;
		display: inline-flex;
		align-items: center;
	}

	.is-open {
		background: var(--bg-ghost-hover);
		color: var(--text-primary);
	}

	.action-menu-popover {
		position: fixed;
		z-index: 120;
		min-width: 200px;
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		overflow: auto;
		padding: 8px;
		border-radius: var(--radius-xl);
		background: var(--bg-elevated);
		border: 0;
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.action-menu-sep {
		height: 1px;
		margin: 4px 12px;
		background: var(--border-subtle);
	}

	.action-menu-item {
		display: flex;
		align-items: center;
		gap: 12px;
		width: 100%;
		min-height: 48px;
		padding: 8px 12px;
		border-radius: var(--radius-md);
		font-size: 14px;
		text-align: left;
		color: var(--text-primary);
		white-space: nowrap;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.action-menu-item:hover:not(:disabled) {
		background: var(--state-hover);
	}

	.action-menu-item:active:not(:disabled) {
		background: var(--state-pressed);
	}

	.action-menu-item:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.action-menu-item.is-danger {
		color: var(--tone-danger);
	}

	.action-menu-item.is-danger:hover:not(:disabled) {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}

	.action-menu-item.is-danger:active:not(:disabled) {
		background: var(--tone-danger-bg-hover);
		color: var(--tone-danger-on-container);
	}

	.action-menu-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		flex-shrink: 0;
	}

	.action-menu-item.is-danger .action-menu-icon {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}

	.action-menu-item.is-danger:hover:not(:disabled) .action-menu-icon {
		background: color-mix(in srgb, var(--tone-danger-on-container) 12%, transparent);
		color: var(--tone-danger-on-container);
	}
</style>
