<script lang="ts">
	import type { Snippet } from 'svelte';
	import { formatExactTimestamp } from '../registry/formatting';

	export interface VersionBarItem {
		id: string;
		at: string;
		badge?: string;
		title?: string;
		deleted?: boolean;
	}

	interface Props {
		versions: VersionBarItem[];
		activeAt: string;
		liveAt?: string;
		liveTitle?: string;
		timeZone?: string;
		label?: string;
		class?: string;
		onSelectLive: () => void;
		onSelectVersion: (item: VersionBarItem) => void;
		actions?: Snippet;
	}

	let {
		versions,
		activeAt,
		liveAt,
		liveTitle,
		timeZone,
		label = 'Versions',
		class: className = '',
		onSelectLive,
		onSelectVersion,
		actions
	}: Props = $props();

	let isSnapshot = $derived(activeAt !== '');

	function handleVersionKeydown(event: KeyboardEvent, index: number) {
		if (event.metaKey || event.ctrlKey || event.altKey) return;
		const total = versions.length + 1;
		if (total <= 1) return;
		let next: number;
		switch (event.key) {
			case 'ArrowRight':
				next = (index + 1) % total;
				break;
			case 'ArrowLeft':
				next = (index + total - 1) % total;
				break;
			case 'Home':
				next = 0;
				break;
			case 'End':
				next = total - 1;
				break;
			default:
				return;
		}
		event.preventDefault();
		event.stopPropagation();
		const group = (event.currentTarget as HTMLElement).parentElement;
		const buttons = group?.querySelectorAll<HTMLButtonElement>('[data-version-btn]');
		const targetBtn = buttons?.[next];
		targetBtn?.focus();
		targetBtn?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
		if (next === 0) {
			onSelectLive();
		} else {
			const rev = versions[next - 1];
			if (rev) onSelectVersion(rev);
		}
	}
</script>

<div class="versions-bar {className}" class:is-snapshot={isSnapshot} role="region" aria-label={label}>
	<div class="versions-scroll">
		<div class="versions-group" role="group" aria-label="Versions">
			<button
				type="button"
				data-version-btn
				class="ver-btn is-live"
				class:is-active={!isSnapshot}
				aria-pressed={!isSnapshot}
				title={liveTitle ?? (liveAt ? `Live · ${formatExactTimestamp(liveAt, timeZone)}` : 'Live version')}
				onclick={onSelectLive}
				onkeydown={(e) => handleVersionKeydown(e, 0)}
			>
				<span class="ver-dot" aria-hidden="true"></span>
				<span>Live</span>
				{#if liveAt}
					<span class="ver-time tabular">{formatExactTimestamp(liveAt, timeZone)}</span>
				{/if}
			</button>
			{#each versions as rev, idx (rev.id)}
				{@const activeRev = activeAt === rev.at}
				<button
					type="button"
					data-version-btn
					class="ver-btn tabular"
					class:is-active={activeRev}
					class:is-deleted={Boolean(rev.deleted)}
					aria-pressed={activeRev}
					title={rev.title ?? `${formatExactTimestamp(rev.at, timeZone)}${rev.deleted ? ' · deleted' : ''}`}
					onclick={() => onSelectVersion(rev)}
					onkeydown={(e) => handleVersionKeydown(e, idx + 1)}
				>
					<span>{formatExactTimestamp(rev.at, timeZone)}</span>
					{#if rev.badge}
						<span class="ver-badge">{rev.badge}</span>
					{/if}
				</button>
			{/each}
		</div>
	</div>
	{#if actions}
		{@render actions()}
	{/if}
</div>

<style>
	.versions-bar {
		flex: none;
		display: flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
	}

	.versions-scroll {
		flex: 1;
		min-width: 0;
		overflow-x: auto;
		scrollbar-width: none;
		-webkit-overflow-scrolling: touch;
	}

	.versions-scroll::-webkit-scrollbar {
		display: none;
	}

	.versions-group {
		display: inline-flex;
		align-items: center;
		gap: 2px;
	}

	.ver-btn {
		flex: none;
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: var(--btn-h-xs, 32px);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-btn-inner);
		background: var(--bg-control);
		color: var(--text-secondary);
		font: inherit;
		font-size: 12.5px;
		font-weight: 500;
		line-height: 1;
		white-space: nowrap;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.ver-btn:first-child {
		border-top-left-radius: var(--radius-pill);
		border-bottom-left-radius: var(--radius-pill);
	}

	.ver-btn:last-child {
		border-top-right-radius: var(--radius-pill);
		border-bottom-right-radius: var(--radius-pill);
	}

	.ver-btn:hover {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.ver-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.ver-btn:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.ver-btn.is-active {
		border-radius: var(--radius-pill);
		background: var(--tone-warning-bg);
		color: var(--tone-warning-on-container);
		font-weight: 600;
	}

	.ver-btn.is-active:hover {
		background: var(--tone-warning-bg-hover);
		color: var(--tone-warning-on-container);
	}

	.ver-btn.is-live.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.ver-btn.is-live.is-active:hover {
		background: var(--tonal-bg-hover);
		color: var(--tonal-fg);
	}

	.ver-btn.is-deleted:not(.is-active) {
		color: var(--text-muted);
	}

	.ver-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		background: var(--tone-success);
		flex: none;
	}

	.ver-time {
		font-weight: 400;
		opacity: 0.78;
	}

	.ver-badge {
		font-size: 10.5px;
		font-weight: 600;
		padding: 2px 6px;
		border-radius: var(--radius-pill);
		background: color-mix(in srgb, currentColor 12%, transparent);
	}

	@media (prefers-reduced-motion: reduce) {
		.ver-btn {
			transition: none;
		}
	}
</style>
