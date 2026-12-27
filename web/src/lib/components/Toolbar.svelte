<script lang="ts">
	import { popoverKeyboard } from '../keyboard';
	import { tick } from 'svelte';
	import { appStore } from '../state/store.svelte';
	import { journalStore } from '../journal/store.svelte';
	import { localWeekIdForMs, monday, weekRange } from '../journal/model';
	import type { WorkspaceView } from '../api/types';
	import { WORKSPACES } from '../registry/workspaces';
	import { syncStatusLabel } from '../registry/formatting';
	import { desktopWindowDrag } from '../desktop/window-drag';
	import { anchoredPopoverStyle } from '../popover-position';
	import DateCalendar from './DateCalendar.svelte';
	import Icon from './Icon.svelte';
	import SegmentedControl from './SegmentedControl.svelte';

	let weekAnchorEl: HTMLDivElement | undefined = $state();
	let weekPopoverEl: HTMLDivElement | undefined = $state();

	let weekPopoverOpen = $state(false);
	let weekPopoverStyle = $state('');

	function updatePopoverPositions() {
		if (weekPopoverOpen) {
			const alignRight = typeof window !== 'undefined' && window.innerWidth >= 1024;
			weekPopoverStyle = anchoredPopoverStyle(weekAnchorEl, weekPopoverEl, {
				align: alignRight ? 'right' : 'left',
				fallbackWidth: 356,
				fallbackHeight: 376
			});
		}
	}

	let { onViewChange, indicatorPosition, dragging = false }: { onViewChange?: (view: WorkspaceView) => void; indicatorPosition?: number; dragging?: boolean } = $props();
	const isDesktop = appStore.api.isDesktopApp();
	const isAndroidShell = typeof navigator !== 'undefined' && navigator.userAgent.includes('open-source-life-android/');

	function closeAllPopovers() {
		weekPopoverOpen = false;
	}

	$effect(() => {
		const anyOpen = weekPopoverOpen;
		if (typeof document !== 'undefined') {
			document.body.classList.toggle('osl-has-popover', anyOpen);
		}
		if (!anyOpen || typeof window === 'undefined') return;
		const onPointerDown = (e: PointerEvent) => {
			const target = e.target as Node | null;
			if (!target) return;
			if (weekPopoverOpen && !weekAnchorEl?.contains(target)) {
				weekPopoverOpen = false;
			}
		};
		const onBlur = () => {
			closeAllPopovers();
		};
		const onReposition = () => {
			updatePopoverPositions();
		};

		window.addEventListener('pointerdown', onPointerDown, true);
		window.addEventListener('resize', onReposition, { passive: true });
		window.addEventListener('scroll', onReposition, { capture: true, passive: true });
		window.addEventListener('blur', onBlur);
		return () => {
			if (typeof document !== 'undefined') {
				document.body.classList.remove('osl-has-popover');
			}
			window.removeEventListener('pointerdown', onPointerDown, true);
			window.removeEventListener('resize', onReposition);
			window.removeEventListener('scroll', onReposition, true);
			window.removeEventListener('blur', onBlur);
		};
	});

	let currentView = $derived<WorkspaceView>(appStore.preferences.view ?? 'main');
	let selectedWeekId = $derived(appStore.selectedWeekRange.weekId);
	let currentWeekId = $derived(localWeekIdForMs(Date.now()));
	let selectedWeekLabel = $derived(`${selectedWeekId} · ${weekRange(monday(selectedWeekId))}`);

	let syncBadge = $derived.by(() => {
		const boot = appStore.bootstrap;
		if (!boot) return { label: '…', tone: 'muted' as const };
		if (!boot.owner) return { label: 'Read-only', tone: 'muted' as const };
		return syncStatusLabel(boot.sync.state);
	});

	async function toggleWeekPopover() {
		const opening = !weekPopoverOpen;
		closeAllPopovers();
		weekPopoverOpen = opening;
		if (opening) {
			await tick();
			updatePopoverPositions();
		}
	}

	function handleSelectWeek(id: string) {
		appStore.selectWeek(id);
		journalStore.syncSelectedWeek(id);
		closeAllPopovers();
		weekAnchorEl?.querySelector<HTMLButtonElement>('button')?.focus();
	}

	function handleStepWeek(direction: -1 | 1) {
		closeAllPopovers();
		appStore.stepWeek(direction);
		journalStore.syncSelectedWeek(appStore.selectedWeekRange.weekId);
	}

	function toggleSidebarView(route: Parameters<typeof appStore.openSidebar>[0]) {
		closeAllPopovers();
		if (
			appStore.sidebar.kind === route.kind ||
			(route.kind === 'search' && appStore.sidebar.kind === 'collection')
		) {
			appStore.requestCloseSidebar();
			return;
		}
		appStore.requestOpenSidebar(route);
	}

	function goHome(event: MouseEvent) {
		if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey || event.button !== 0) return;
		event.preventDefault();
		closeAllPopovers();
		appStore.guardExit('hypothesis', () => journalStore.navigateToWeek(null));
	}
</script>

<header
	class="toolbar has-time"
	class:is-desktop={isDesktop}
	use:desktopWindowDrag={{ enabled: isDesktop }}
>
	<div class="tb-leading">
	{#if isDesktop}
		<span class="desktop-traffic-spacer" aria-hidden="true"></span>
	{:else if !isAndroidShell}
		<a class="brand" href="/" title="Open Source Life" onclick={goHome}>
			<img
				class="brand-avatar"
				src="/icons/icon.svg"
				width="30"
				height="30"
				alt=""
				onerror={(e) => ((e.currentTarget as HTMLImageElement).hidden = true)}
			/>
			<span class="brand-name brand-name-full">Open Source Life</span>
			<span class="brand-name brand-name-short" aria-hidden="true">OSL</span>
		</a>
	{/if}

	<div class="tb-views">
		<SegmentedControl
			items={WORKSPACES}
			value={appStore.preferences.view ?? 'main'}
			label="Workspace view"
			mode="tabs"
			variant="underline"
			position={indicatorPosition}
			{dragging}
			controls="timeline-panel"
			onchange={(value) => {
				closeAllPopovers();
				const view = value as WorkspaceView;
				if (onViewChange) onViewChange(view);
				else void appStore.updatePreferences({ view });
			}}
		/>
	</div>
	</div>

	<div class="tb-time">
		<div class="btn-group">
			<button
				type="button"
				class="group-btn group-icon"
				aria-label="Previous week"
				title="Previous week"
				onclick={() => handleStepWeek(-1)}
			>
				<Icon name="chevron-left" size={14} />
			</button>

			<div class="popover-anchor" bind:this={weekAnchorEl}>
				<button
					type="button"
					class="group-btn date-btn tabular"
					class:is-open={weekPopoverOpen}
					aria-label="Select week"
					aria-haspopup="dialog"
					aria-expanded={weekPopoverOpen}
					onclick={toggleWeekPopover}
				>
					<span class="date-icon" aria-hidden="true">
						<Icon name="calendar" size={13} />
					</span>
					<span class="date-full">{selectedWeekLabel}</span>
					<span class="date-compact">{selectedWeekId}</span>
					<span class="date-chevron" class:is-open={weekPopoverOpen} aria-hidden="true">
						<Icon name="chevron-down" size={14} />
					</span>
				</button>

				{#if weekPopoverOpen}
					<div
						bind:this={weekPopoverEl}
						class="popover week-popover"
						style={weekPopoverStyle}
						use:popoverKeyboard={{ dismiss: closeAllPopovers, trigger: () => weekAnchorEl?.querySelector<HTMLButtonElement>('button') ?? undefined }}
						role="dialog"
						aria-label="Select week"
					>
						<DateCalendar
							mode="week"
							value={selectedWeekId}
							onselect={handleSelectWeek}
						/>
					</div>
				{/if}
			</div>

			<button
				type="button"
				class="group-btn group-icon"
				aria-label="Next week"
				title="Next week"
				onclick={() => handleStepWeek(1)}
			>
				<Icon name="chevron-right" size={14} />
			</button>
		</div>

		{#if selectedWeekId !== currentWeekId}
			<button
				type="button"
				class="btn btn-subtle tb-now-btn"
				onclick={() => handleSelectWeek(currentWeekId)}
			>
				Now
			</button>
		{/if}
	</div>

	<div class="tb-trailing">
	<div class="tb-utilities">
		<button
			type="button"
			class="btn btn-icon"
			class:is-active={appStore.sidebar.kind === 'search' || appStore.sidebar.kind === 'collection'}
			aria-label="Records and search"
			title="Records & Search (⌘K / Ctrl+K)" aria-keyshortcuts="Meta+k Control+k"
			onclick={() => toggleSidebarView({ kind: 'search' })}
		>
			<Icon name="search" size={14} />
		</button>

		{#if currentView === 'timeline'}
			<button
				type="button"
				class="btn btn-icon"
				class:is-active={appStore.sidebar.kind === 'streams'}
				aria-label="Timeline settings"
				title="Timeline settings"
				onclick={() => toggleSidebarView({ kind: 'streams' })}
			>
				<Icon name="sliders" size={14} />
			</button>
		{/if}

		<button
			type="button"
			class="btn btn-icon settings-button"
			class:btn-danger={syncBadge.tone === 'conflict'}
			class:is-active={appStore.sidebar.kind === 'sync'}
			aria-label={`Settings — ${syncBadge.label}`}
			title={`Settings (${syncBadge.label})`}
			onclick={() => toggleSidebarView({ kind: 'sync' })}
		>
			<Icon name="settings" size={22} />
			{#if syncBadge.tone === 'conflict' || syncBadge.tone === 'local'}
				<span class="status-dot" aria-hidden="true"></span>
			{/if}
		</button>
	</div>
	</div>
</header>

<style>
	.tb-leading {
		display: contents;
	}

	.tb-views {
		grid-area: views;
		display: none;
		align-items: center;
		justify-content: flex-start;
		justify-self: start;
		align-self: stretch;
		min-width: 0;
	}

	.tb-views :global(.segmented) {
		max-width: 560px;
	}

	.tb-views :global(.is-underline .segment) {
		padding-inline: 16px;
		font-size: 16px;
	}

	.toolbar {
		flex-shrink: 0;
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		grid-template-areas: 'brand utils';
		align-items: center;
		row-gap: 8px;
		column-gap: 10px;
		padding: calc(10px + var(--safe-top)) max(16px, var(--safe-right)) 10px max(16px, var(--safe-left));
		background: var(--bg-canvas);
		border-bottom: 0;
		z-index: 50;
	}

	.toolbar.has-time {
		grid-template-areas:
			'brand utils'
			'time time';
	}

	.toolbar.is-desktop {
		padding-top: calc(var(--desktop-titlebar-top) + var(--safe-top));
		user-select: none;
		-webkit-user-select: none;
	}

	.desktop-traffic-spacer {
		grid-area: brand;
		display: block;
		width: var(--desktop-traffic-w);
		height: 1px;
	}

	:global(html[data-desktop-fullscreen='true']) .desktop-traffic-spacer {
		display: none;
	}

	.toolbar.is-desktop :global(input),
	.toolbar.is-desktop :global(textarea) {
		user-select: text;
		-webkit-user-select: text;
	}

	.brand {
		grid-area: brand;
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-width: 0;
		padding: 4px 10px 4px 4px;
		border-radius: var(--radius-pill);
		color: var(--text-primary);
		text-decoration: none;
		user-select: none;
		transition: background var(--motion-effect-fast);
	}

	.brand:hover {
		background: var(--state-hover);
	}

	.brand-avatar {
		width: 30px;
		height: 30px;
		border-radius: 50%;
		object-fit: cover;
		flex: none;
	}

	.brand-name {
		font-weight: 700;
		font-size: 17px;
		letter-spacing: -0.02em;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.brand-name-short {
		display: none;
	}

	.tb-time {
		grid-area: time;
		display: flex;
		flex-wrap: nowrap;
		align-items: center;
		justify-content: center;
		gap: 8px;
		width: 100%;
		min-width: 0;
	}

	.tb-time > .btn-group {
		flex: 0 1 auto;
		flex-shrink: 1;
		min-width: 0;
	}

	.tb-now-btn {
		height: var(--control-h);
		padding: 0 16px;
		font-size: 14px;
	}

	/* Material 3 Expressive Connected Button Group:
	   2px gap, 8px inner / pill outer corners, spring corner morph on press/open. */
	.btn-group {
		display: inline-flex;
		align-items: stretch;
		height: var(--control-h);
		padding: 0;
		gap: 2px;
		border-radius: var(--radius-pill);
		background: transparent;
		flex-shrink: 0;
		min-width: 0;
	}

	.group-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		height: 100%;
		margin: 0;
		padding: 0 14px;
		border-radius: var(--radius-btn-inner);
		font-size: 14px;
		font-weight: 500;
		color: var(--text-secondary);
		background: var(--surface-container-high, var(--bg-control));
		white-space: nowrap;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.group-icon {
		width: var(--control-h);
		padding: 0;
		flex-shrink: 0;
	}

	.btn-group > .group-btn:first-child {
		border-top-left-radius: var(--radius-pill);
		border-bottom-left-radius: var(--radius-pill);
	}

	.btn-group > .group-btn:last-child {
		border-top-right-radius: var(--radius-pill);
		border-bottom-right-radius: var(--radius-pill);
	}

	.group-btn:hover {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.btn-group > .group-btn:active {
		background: var(--bg-active);
		color: var(--text-primary);
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.group-btn.is-open {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		border-radius: var(--radius-pill);
	}

	.group-btn:focus-visible {
		position: relative;
		z-index: 2;
	}

	.date-btn {
		padding: 0 14px;
		font-size: 14px;
		width: 136px;
		min-width: 0;
		max-width: 100%;
	}

	.date-btn > .date-full,
	.date-btn > .date-compact {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.date-full {
		display: none;
	}

	.date-compact {
		display: inline;
	}

	.date-icon {
		display: none;
		align-items: center;
		flex-shrink: 0;
	}

	.date-chevron {
		display: inline-flex;
		align-items: center;
		flex-shrink: 0;
		transition: transform var(--motion-effect-fast);
	}

	.date-chevron.is-open {
		transform: rotate(180deg);
	}

	.tb-trailing {
		grid-area: utils;
		display: flex;
		gap: 8px;
		align-items: center;
		justify-self: end;
	}

	.tb-utilities {
		display: flex;
		align-items: center;
		gap: 0;
		flex-shrink: 0;
	}

	.tb-time .group-btn :global(svg),
	.tb-utilities :global(svg) {
		width: 20px;
		height: 20px;
	}

	.popover-anchor {
		position: relative;
		display: inline-flex;
		align-items: stretch;
		min-width: 0;
	}

	/* Viewport-clamped fixed popover panel */
	.popover {
		position: fixed;
		z-index: 120;
		min-width: 192px;
		max-width: calc(100vw - 16px);
		max-height: calc(100dvh - 16px);
		overflow: auto;
		padding: 18px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-high, var(--bg-elevated));
		border: 0;
	}

	@keyframes week-popover-in {
		from {
			opacity: 0;
			transform: translateY(-4px) scale(0.97);
		}
		to {
			opacity: 1;
			transform: none;
		}
	}

	.week-popover {
		padding: 18px;
		border-radius: var(--radius-xl);
		transform-origin: top left;
		animation: week-popover-in var(--motion-spatial-fast);
	}

	@media (prefers-reduced-motion: reduce) {
		.week-popover {
			animation: none;
		}
	}

	.tb-utilities .btn-icon.is-active {
		border-radius: var(--radius-btn-selected-sm);
	}

	.settings-button {
		position: relative;
	}

	.settings-button .status-dot {
		position: absolute;
		top: 7px;
		right: 7px;
		background: var(--accent);
	}

	.settings-button.btn-danger .status-dot {
		background: var(--tone-danger);
	}

	/* A single row leaves room for the timeline on phones. */
	@media (max-width: 1023px) {
		.toolbar.has-time {
			grid-template-areas: 'time utils';
		}
		.toolbar:not(.is-desktop).has-time .brand {
			display: none;
		}
		.tb-time {
			justify-content: flex-start;
		}
	}

	@media (max-width: 767px) {
		.toolbar {
			column-gap: 4px;
			padding-inline: max(8px, var(--safe-left)) max(8px, var(--safe-right));
		}
		.tb-time, .tb-trailing {
			gap: 4px;
		}
		.tb-now-btn, .date-btn {
			padding-inline: 10px;
		}
		.date-btn {
			width: 124px;
		}
		.toolbar.is-desktop.has-time {
			grid-template-areas: 'brand utils' 'time time';
		}
		.toolbar.is-desktop .tb-time {
			justify-content: center;
		}
	}

	@media (max-width: 479px) {
		.brand-name-full {
			display: none;
		}
		.brand-name-short {
			display: inline;
		}
		.tb-time .group-icon {
			display: none;
		}
		.tb-time .date-btn {
			border-radius: var(--radius-pill);
		}
	}

	@media (max-width: 359px) {
		.tb-now-btn, .date-btn {
			padding-inline: 10px;
		}
	}

	@media (min-width: 768px) {
		.toolbar {
			padding-inline: max(20px, var(--safe-left)) max(20px, var(--safe-right));
		}
		.date-btn {
			width: 276px;
		}
		.date-icon {
			display: inline-flex;
		}
		.group-icon {
			width: var(--control-h);
		}
		.date-full {
			display: inline;
		}
		.date-compact {
			display: none;
		}
	}

	@media (min-width: 768px) {
		.toolbar.has-time {
			grid-template-areas: 'time utils';
		}
		.toolbar.is-desktop.has-time .tb-time {
			padding-left: var(--desktop-traffic-w);
		}
		.tb-time {
			justify-content: flex-start;
		}
	}

	@media (min-width: 1024px) and (max-width: 1239px) {
		.date-btn {
			width: 136px;
		}
		.date-full, .date-icon {
			display: none;
		}
		.date-compact {
			display: inline;
		}
	}

	@media (min-width: 1024px) {
		.toolbar {
			grid-template-columns: minmax(0, 1fr) auto auto;
			grid-template-areas: 'brand views utils';
		}
		.toolbar.has-time {
			grid-template-areas: 'views time utils';
		}
		.toolbar.is-desktop.has-time .tb-views {
			padding-left: var(--desktop-traffic-w);
		}
		.toolbar.is-desktop.has-time .tb-time {
			padding-left: 0;
		}
		.tb-views {
			display: flex;
		}
		.tb-time {
			width: auto;
			justify-content: flex-end;
			justify-self: end;
			flex-direction: row-reverse;
		}
		.week-popover {
			transform-origin: top right;
		}
	}

	@media (min-width: 768px) {
		.toolbar.has-time .brand, .toolbar.has-time .desktop-traffic-spacer {
			display: none;
		}
	}
</style>
