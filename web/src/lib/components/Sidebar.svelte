<script lang="ts">
	import { onDestroy } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { canHandleKey, consumeKey, panelFocus, plainKey } from '../keyboard';
	import { appStore } from '../state/store.svelte';
	import {
		clampSidebarWidth,
		DEFAULT_SIDEBAR_WIDTH_PX,
		MAX_SIDEBAR_WIDTH_PX,
		MIN_SIDEBAR_WIDTH_PX
	} from '../timeline/layout';
	import { desktopWindowDrag } from '../desktop/window-drag';
	import { streamDisplayLabel } from '../registry/stream';
	import Icon from './Icon.svelte';
	import RecordNavBar from './RecordNavBar.svelte';
	import { providePanelActions } from './PanelActions.svelte';
	import Skeleton from './Skeleton.svelte';
	import ViewLoadError from './ViewLoadError.svelte';
	import { lazyView } from '../lazy-view.svelte';
	import type { SidebarRoute } from '../state/url';
	import { prefersReducedMotion, settleSpring } from '../motion';
	import {
		attachBottomSheetDismiss,
		attachPredictiveBack,
		type BottomSheetState,
		type PredictiveBackState
	} from '../expressive-gestures';
	import PredictiveBackIndicator from './PredictiveBackIndicator.svelte';

	const isDesktop = appStore.api.isDesktopApp();
	const phone = new MediaQuery('(max-width: 767px)');
	const actions = providePanelActions();

	// Editors and maps are fetched only when a panel is first opened. Keep the
	// loaded module for subsequent navigation so panels do not flash on every switch.
	const content = lazyView(() => import('./SidebarContent.svelte'));
	$effect(() => {
		if (isOpen) void content.load();
	});

	let route = $derived(appStore.sidebar);
	let isOpen = $derived(route.kind !== 'closed');
	let renderedRoute = $state<SidebarRoute>({ kind: 'closed' });
	let closeClearTimer: ReturnType<typeof setTimeout> | null = null;
	let sidebarEl: HTMLElement | undefined = $state();
	let innerEl: HTMLDivElement | undefined = $state();
	let bodyEl: HTMLDivElement | undefined = $state();

	$effect(() => {
		if (closeClearTimer) {
			clearTimeout(closeClearTimer);
			closeClearTimer = null;
		}
		if (isOpen) {
			renderedRoute = route;
		} else if (renderedRoute.kind !== 'closed') {
			const reduced =
				typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches;
			if (reduced) {
				renderedRoute = { kind: 'closed' };
			} else {
				closeClearTimer = setTimeout(() => {
					if (!isOpen) renderedRoute = { kind: 'closed' };
				}, 380);
			}
		}
		return () => {
			if (closeClearTimer) {
				clearTimeout(closeClearTimer);
				closeClearTimer = null;
			}
		};
	});

	let persistedWidth = $derived(
		clampSidebarWidth(appStore.preferences.sidebarWidth ?? DEFAULT_SIDEBAR_WIDTH_PX)
	);
	let dragWidth = $state<number | null>(null);
	let isResizing = $derived(dragWidth !== null);
	let activeWidth = $derived(dragWidth ?? persistedWidth);
	let sheetState = $state<BottomSheetState>({ dragging: false, offsetY: 0, progress: 0, willDismiss: false });
	let backState = $state<PredictiveBackState>({ active: false, progress: 0, dx: 0, anchorY: 160, willCommit: false, width: 0 });
	let backExiting = false;

	function resetSheetState() {
		sheetState = { dragging: false, offsetY: 0, progress: 0, willDismiss: false };
	}

	function backTransform(progress: number): string {
		return `translate3d(${(progress * 32).toFixed(2)}%, 0, 0) scale(${(1 - progress * 0.08).toFixed(4)})`;
	}

	async function commitSidebarBack(prev: PredictiveBackState) {
		if (backExiting) return;
		backExiting = true;
		try {
			if (bodyEl && !prefersReducedMotion() && typeof bodyEl.animate === 'function') {
				const anim = bodyEl.animate(
					[
						{ transform: backTransform(prev.progress), opacity: 1 },
						{ transform: 'translate3d(60%, 0, 0) scale(0.9)', opacity: 0 }
					],
					{ duration: 190, easing: 'cubic-bezier(0.2, 0, 0, 1)' }
				);
				await anim.finished.catch(() => undefined);
			}
			appStore.goBackSidebar();
		} finally {
			backExiting = false;
		}
	}

	$effect(() => {
		if (!sidebarEl || !isOpen || !phone.current) return;
		return attachBottomSheetDismiss(sidebarEl, {
			isEnabled: () =>
				isOpen &&
				!appStore.recorder.blocksNavigation &&
				typeof window !== 'undefined' &&
				window.innerWidth < 768,
			handleSelector: '.sb-header',
			mouseMaxWidth: 768,
			onState: (next) => {
				sheetState = next;
			},
			onDismiss: () => {
				resetSheetState();
				appStore.requestCloseSidebar();
			},
			onCancel: (prev) => {
				if (sidebarEl && Math.abs(prev.offsetY) > 0.5) {
					void settleSpring(
						sidebarEl,
						[{ transform: `translate3d(0, ${prev.offsetY}px, 0)` }, { transform: 'translate3d(0, 0, 0)' }],
						'default'
					);
				}
			}
		});
	});

	$effect(() => {
		if (!innerEl || !isOpen || !appStore.canGoBack) return;
		return attachPredictiveBack(innerEl, {
			isEnabled: () =>
				isOpen &&
				appStore.canGoBack &&
				!appStore.recorder.blocksNavigation &&
				!appStore.hasExitGuard('item-editor') &&
				!backExiting,
			onState: (next) => {
				backState = next;
			},
			onCommit: (prev) => {
				void commitSidebarBack(prev);
			},
			onCancel: (prev) => {
				if (bodyEl && prev.progress > 0) {
					void settleSpring(
						bodyEl,
						[{ transform: backTransform(prev.progress) }, { transform: 'translate3d(0, 0, 0) scale(1)' }],
						'default'
					);
				}
			}
		});
	});

	let activeDrag: {
		pointerId: number;
		startX: number;
		startWidth: number;
		maxWidth: number;
	} | null = null;

	function stopResize(commit: boolean) {
		if (!activeDrag) return;
		const finalWidth = dragWidth;
		const startWidth = activeDrag.startWidth;
		activeDrag = null;
		dragWidth = null;
		if (typeof document !== 'undefined') {
			document.documentElement.classList.remove('osl-col-resizing');
		}
		if (typeof window !== 'undefined') {
			window.removeEventListener('pointermove', onResizeMove);
			window.removeEventListener('pointerup', onResizeUp);
			window.removeEventListener('pointercancel', onResizeCancel);
			window.removeEventListener('keydown', onResizeKeyDown, true);
		}
		if (commit && finalWidth !== null && finalWidth !== startWidth) {
			appStore.setSidebarWidth(finalWidth);
		}
	}

	function onResizeMove(e: PointerEvent) {
		if (!activeDrag || e.pointerId !== activeDrag.pointerId) return;
		e.preventDefault();
		const deltaX = activeDrag.startX - e.clientX;
		dragWidth = clampSidebarWidth(activeDrag.startWidth + deltaX, activeDrag.maxWidth);
	}

	function onResizeUp(e: PointerEvent) {
		if (!activeDrag || e.pointerId !== activeDrag.pointerId) return;
		stopResize(true);
	}

	function onResizeCancel() {
		stopResize(false);
	}

	function onResizeKeyDown(e: KeyboardEvent) {
		if (plainKey(e, 'Escape')) {
			consumeKey(e);
			stopResize(false);
		}
	}

	function maxResizeWidth(): number {
		if (typeof window === 'undefined') return MAX_SIDEBAR_WIDTH_PX;
		return Math.max(MIN_SIDEBAR_WIDTH_PX, window.innerWidth - 360);
	}

	function handleResizePointerDown(e: PointerEvent) {
		if (e.button !== 0 || !sidebarEl) return;
		e.preventDefault();
		e.stopPropagation();
		stopResize(false);

		const startWidth = Math.round(sidebarEl.getBoundingClientRect().width);
		const viewportMax = maxResizeWidth();

		activeDrag = {
			pointerId: e.pointerId,
			startX: e.clientX,
			startWidth,
			maxWidth: viewportMax
		};
		dragWidth = startWidth;
		document.documentElement.classList.add('osl-col-resizing');

		window.addEventListener('pointermove', onResizeMove, { passive: false });
		window.addEventListener('pointerup', onResizeUp);
		window.addEventListener('pointercancel', onResizeCancel);
		window.addEventListener('keydown', onResizeKeyDown, true);
	}

	function handleResizeReset(e: MouseEvent) {
		e.preventDefault();
		e.stopPropagation();
		stopResize(false);
		appStore.setSidebarWidth(DEFAULT_SIDEBAR_WIDTH_PX);
	}

	function handleResizeKeyDown(e: KeyboardEvent) {
		if (!canHandleKey(e) || e.metaKey || e.ctrlKey || e.altKey) return;
		const step = e.shiftKey ? 64 : 24;
		const viewportMax = maxResizeWidth();
		if (e.key === 'ArrowLeft') {
			e.preventDefault();
			appStore.setSidebarWidth(clampSidebarWidth(activeWidth + step, viewportMax));
		} else if (e.key === 'ArrowRight') {
			e.preventDefault();
			appStore.setSidebarWidth(clampSidebarWidth(activeWidth - step, viewportMax));
		} else if (e.key === 'Home' || e.key === '0') {
			e.preventDefault();
			appStore.setSidebarWidth(DEFAULT_SIDEBAR_WIDTH_PX);
		}
	}

	$effect(() => {
		if (!isOpen) {
			stopResize(false);
			resetSheetState();
		}
	});

	onDestroy(() => {
		stopResize(false);
	});

	// Reset on navigation and when switching between details and editing.
	$effect(() => {
		void JSON.stringify(route);
		void appStore.recorder.blocksNavigation;
		void actions.render;
		if (bodyEl) bodyEl.scrollTop = 0;
	});

	function close() {
		appStore.requestCloseSidebar();
	}

	function goBack() {
		appStore.requestGoBackSidebar();
	}

	let activeRoute = $derived(isOpen ? route : renderedRoute);

	let headerTitle = $derived.by(() => {
		switch (activeRoute.kind) {
			case 'collection':
				return streamDisplayLabel(appStore.streamsById.get(activeRoute.streamId), activeRoute.streamId);
			case 'search':
				return 'Records';
			case 'item':
			case 'record':
				return '';
			case 'streams':
				return 'Streams';
			case 'sync':
				return 'Settings';
			default:
				return '';
		}
	});

	let showRecordNav = $derived(
		!appStore.recorder.blocksNavigation &&
			(activeRoute.kind === 'search' || activeRoute.kind === 'collection')
	);
</script>

<button
	type="button"
	class="sb-scrim"
	class:is-open={isOpen && !appStore.recorder.blocksNavigation}
	class:is-dragging-sheet={sheetState.dragging}
	style:opacity={sheetState.dragging ? Math.max(0, 1 - sheetState.progress) : undefined}
	aria-label="Close panel"
	tabindex="-1"
	inert={!isOpen || appStore.recorder.blocksNavigation || undefined}
	onclick={close}
></button>

{#if isOpen}
	<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<div
		class="sb-resize-handle"
		class:is-resizing={isResizing}
		style:--sidebar-w="{activeWidth}px"
		role="separator"
		aria-orientation="vertical"
		aria-label="Resize sidebar"
		aria-valuemin={MIN_SIDEBAR_WIDTH_PX}
		aria-valuemax={MAX_SIDEBAR_WIDTH_PX}
		aria-valuenow={Math.round(activeWidth)}
		tabindex="0"
		title="Drag to resize sidebar (double-click to reset)"
		onpointerdown={handleResizePointerDown}
		ondblclick={handleResizeReset}
		onkeydown={handleResizeKeyDown}
	></div>
{/if}

<aside
	class="sidebar"
	class:is-open={isOpen}
	class:is-desktop={isDesktop}
	class:is-resizing={isResizing}
	class:is-dragging-sheet={sheetState.dragging}
	class:is-dismiss-ready={sheetState.willDismiss}
	style:--sidebar-w="{activeWidth}px"
	style:transform={sheetState.dragging ? `translate3d(0, ${sheetState.offsetY}px, 0)` : undefined}
	aria-label="Workspace sidebar"
	aria-hidden={!isOpen}
	inert={!isOpen || undefined}
	bind:this={sidebarEl}
	ontransitionend={(event) => {
		if (event.target === sidebarEl && !isOpen) renderedRoute = { kind: 'closed' };
	}}
>
	{#if activeRoute.kind !== 'closed'}
		<div class="sb-inner" bind:this={innerEl} use:panelFocus>
			<header
				class="sb-header"
				class:has-actions={Boolean(actions.render)}
				use:desktopWindowDrag={{
					enabled: isDesktop,
					isActive: () => typeof window !== 'undefined' && window.innerWidth < 768
				}}
			>
				<div class="sb-left">
					{#if appStore.canGoBack && !appStore.recorder.blocksNavigation}
						<button
							type="button"
							class="btn btn-icon"
							aria-label="Back"
							title="Back"
							onclick={goBack}
						>
							<Icon name="arrow-left" size={15} />
						</button>
					{/if}
					{#if headerTitle}
						<h2 class="sb-title">{headerTitle}</h2>
					{/if}
				</div>
				{@render actions.render?.()}
				{#if !appStore.recorder.blocksNavigation}
					<button
						type="button"
						class="btn btn-icon sb-close"
						aria-label="Close sidebar"
						title="Close (Esc)"
						onclick={close}
					>
						<Icon name="x" size={15} />
					</button>
				{/if}
			</header>

			{#if showRecordNav}
				<RecordNavBar route={activeRoute} />
			{/if}

			<div
				class="sb-body"
				class:is-back-peeking={backState.active}
				bind:this={bodyEl}
				style:transform={backState.active ? backTransform(backState.progress) : undefined}
				style:border-radius={backState.active ? `${Math.round(backState.progress * 24)}px` : undefined}
			>
				{#if !appStore.recorder.blocksNavigation}
				{#if content.component && appStore.ready}
					<content.component route={activeRoute} />
				{:else if content.failed}
					<ViewLoadError name="this panel" retry={content.retry} />
				{:else if activeRoute.kind === 'item' || activeRoute.kind === 'record'}
					<Skeleton variant="detail" label="Loading panel" />
				{:else}
					<div class="list-box">
						<Skeleton
							variant={activeRoute.kind === 'search'
								? 'search-rows'
								: activeRoute.kind === 'collection'
									? 'collection-rows'
									: 'rows'}
							count={5}
							label="Loading panel"
						/>
					</div>
				{/if}
				{/if}
			</div>

			<PredictiveBackIndicator
				active={backState.active}
				progress={backState.progress}
				anchorY={backState.anchorY}
				willCommit={backState.willCommit}
			/>
		</div>
	{/if}
</aside>

<style>
	.sb-scrim {
		position: fixed;
		inset: 0;
		z-index: 55;
		background: var(--bg-scrim);
		border: 0;
		padding: 0;
		cursor: default;
		opacity: 0;
		pointer-events: none;
		transition: opacity var(--motion-effect-default);
	}

	.sb-scrim.is-open {
		opacity: 1;
		pointer-events: auto;
	}

	.sb-scrim.is-dragging-sheet {
		transition: none;
	}

	.sidebar {
		position: fixed;
		top: auto;
		right: 0;
		bottom: 0;
		left: 0;
		width: 100%;
		height: min(84dvh, calc(100dvh - 56px - var(--safe-top)));
		max-width: 100%;
		flex: none;
		display: flex;
		flex-direction: column;
		background: var(--bg-surface);
		border: 0;
		border-radius: var(--radius-xl) var(--radius-xl) 0 0;
		box-shadow: var(--shadow-lg);
		z-index: 60;
		min-width: 0;
		overflow: hidden;
		transform: translateY(100%);
		pointer-events: none;
		visibility: hidden;
		transition:
			transform var(--motion-spatial-default),
			visibility 0s linear 360ms;
	}

	.sidebar.is-open {
		/* Fixed menus use viewport coordinates once the sheet has opened. */
		transform: none;
		pointer-events: auto;
		visibility: visible;
		transition:
			transform var(--motion-spatial-default),
			visibility 0s;
	}

	.sidebar.is-dragging-sheet {
		user-select: none;
		touch-action: none;
		transition: none;
	}

	.sb-inner {
		position: relative;
		display: flex;
		flex-direction: column;
		flex: 1;
		min-height: 0;
		width: 100%;
		overflow: hidden;
	}

	.sidebar.is-resizing {
		border-left-color: transparent;
		transition: none;
	}

	.sb-resize-handle {
		display: none;
		position: absolute;
		top: 0;
		bottom: 12px;
		right: calc(min(var(--sidebar-w), calc(100% - 360px)) + 15px);
		width: 12px;
		height: auto;
		z-index: 40;
		transition: right var(--motion-spatial-default);
		cursor: col-resize;
		touch-action: none;
		align-items: center;
		justify-content: center;
	}

	.sb-resize-handle.is-resizing {
		transition: none;
	}

	.sb-resize-handle::after {
		content: '';
		width: 4px;
		height: 32px;
		border-radius: var(--radius-pill);
		background: var(--border-default);
		opacity: 0;
		transition: opacity var(--motion-effect-default);
	}

	.sb-resize-handle:hover::after,
	.sb-resize-handle.is-resizing::after {
		opacity: 1;
	}

	.sb-resize-handle:focus-visible::after {
		opacity: 1;
		background: var(--focus-ring);
	}

	.sb-resize-handle:focus-visible,
	.sb-scrim:focus-visible {
		outline: none;
	}

	.sb-header {
		position: relative;
		min-height: 64px;
		touch-action: none;
		cursor: grab;
		flex-shrink: 0;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 16px max(16px, var(--safe-right)) 4px max(20px, var(--safe-left));
		background: transparent;
	}

	.sb-header::before {
		content: '';
		position: absolute;
		top: 8px;
		left: 50%;
		width: 32px;
		height: 4px;
		border-radius: var(--radius-pill);
		background: var(--border-default);
		transform: translateX(-50%);
		transition:
			width var(--motion-spatial-fast),
			background-color var(--motion-effect-fast);
	}

	.sidebar.is-dragging-sheet .sb-header::before {
		width: 44px;
		background: var(--text-muted);
	}

	.sidebar.is-dismiss-ready .sb-header::before {
		width: 52px;
		background: var(--accent);
	}

	.sb-header.has-actions {
		gap: 4px;
	}

	@media (max-height: 520px) and (max-width: 767px) {
		.sidebar {
			height: calc(100dvh - var(--safe-top) - 8px);
		}
		.sidebar.is-desktop {
			height: calc(100dvh - var(--safe-top) - 40px);
		}
		.sb-header {
			min-height: 56px;
			padding-top: 8px;
		}
		.sb-body {
			padding-top: 4px;
		}
	}

	.sb-left {
		display: flex;
		align-items: center;
		gap: 6px;
		min-width: 0;
	}

	.sb-title {
		margin: 0;
		font-size: 20px;
		font-weight: 600;
		line-height: 28px;
		color: var(--text-primary);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.sb-body {
		flex: 1;
		min-height: 0;
		overflow-y: auto;
		overflow-x: hidden;
		padding: 16px max(20px, var(--safe-right)) max(28px, var(--safe-bottom)) max(20px, var(--safe-left));
		overscroll-behavior: contain;
		overscroll-behavior-x: none;
		touch-action: pan-y;
		-webkit-overflow-scrolling: touch;
		transform-origin: center right;
	}

	.sb-body.is-back-peeking {
		will-change: transform, border-radius;
		user-select: none;
		-webkit-user-select: none;
	}

	/* Tablet portrait / medium (768px–1023px): Material 3 Expressive modal side sheet
	   so the workspace behind it stays full-width and uncrushed. */
	@media (min-width: 768px) and (max-width: 1023px) {
		.sidebar {
			top: 0;
			right: 0;
			bottom: 0;
			left: auto;
			width: min(var(--sidebar-w), calc(100vw - 48px));
			height: auto;
			max-width: none;
			border-radius: var(--radius-xl) 0 0 var(--radius-xl);
			box-shadow: var(--shadow-lg);
			transform: translateX(100%);
		}

		.sidebar.is-open {
			transform: none;
		}

		.sb-header,
		.sidebar.is-desktop .sb-header {
			min-height: calc(var(--header-h) + var(--safe-top));
			padding: var(--safe-top) max(20px, var(--safe-right)) 0 24px;
			touch-action: auto;
			cursor: default;
		}

		.sb-header::before {
			display: none;
		}

		.sb-body {
			padding: 16px max(24px, var(--safe-right)) max(28px, var(--safe-bottom)) 24px;
		}
	}

	/* Expanded (landscape tablet & desktop >= 1024px): persistent split pane with resize handle. */
	@media (min-width: 1024px) {
		.sb-scrim {
			display: none;
		}

		.sidebar {
			position: relative;
			inset: auto;
			width: 0;
			height: auto;
			flex: 0 0 0px;
			max-width: none;
			margin: 0;
			opacity: 0;
			transform: translateX(24px);
			pointer-events: none;
			visibility: hidden;
			background: var(--bg-surface);
			border: 0;
			border-radius: var(--radius-xl);
			box-shadow: none;
			z-index: 25;
			transition:
				width var(--motion-spatial-default),
				flex-basis var(--motion-spatial-default),
				margin var(--motion-spatial-default),
				opacity var(--motion-effect-default),
				transform var(--motion-spatial-default),
				visibility 0s linear 360ms;
		}

		.sidebar.is-open {
			width: min(var(--sidebar-w), calc(100% - 360px));
			flex: 0 0 min(var(--sidebar-w), calc(100% - 360px));
			margin: 0 14px 12px 0;
			opacity: 1;
			transform: none;
			pointer-events: auto;
			visibility: visible;
			transition:
				width var(--motion-spatial-default),
				flex-basis var(--motion-spatial-default),
				margin var(--motion-spatial-default),
				opacity var(--motion-effect-default),
				transform var(--motion-spatial-default),
				visibility 0s;
		}

		.sidebar.is-resizing {
			transition: none;
		}

		.sb-inner {
			min-width: min(var(--sidebar-w), calc(100vw - 360px));
		}

		.sb-resize-handle {
			display: flex;
		}

		.sb-header,
		.sidebar.is-desktop .sb-header {
			min-height: var(--header-h);
			height: var(--header-h);
			padding: 0 24px;
			touch-action: auto;
			cursor: default;
		}

		.sb-header::before {
			display: none;
		}

		.sb-body {
			padding: 20px 24px 28px;
		}
	}

</style>
