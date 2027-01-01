<script lang="ts">
	import { onMount, tick } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import { SITE_NAME } from '$lib/journal/model';
	import { journalStore } from '$lib/journal/store.svelte';
	import { appKeyHandler, blurFocusedInput } from '$lib/keyboard';
	import { appStore } from '$lib/state/store.svelte';
	import Sidebar from '$lib/components/Sidebar.svelte';
	import Toolbar from '$lib/components/Toolbar.svelte';
	import BottomNav from '$lib/components/BottomNav.svelte';
	import type { WorkspaceView } from '$lib/api/types';
	import { WORKSPACES } from '$lib/registry/workspaces';
	import Icon from '$lib/components/Icon.svelte';
	import TimerBar from '$lib/components/TimerBar.svelte';
	import MoodButton from '$lib/components/MoodButton.svelte';
	import QuickAddFab from '$lib/components/QuickAddFab.svelte';
	import RecorderPanel from '$lib/components/RecorderPanel.svelte';
	import DevicePingDialog from '$lib/components/DevicePingDialog.svelte';
	import OwnerSignIn from '$lib/components/OwnerSignIn.svelte';
	import { parseCaptureActionsParam, type IntervalAction } from '$lib/interval-timer';
	import PublicSiteShell from '$lib/components/journal/PublicSiteShell.svelte';
	import ResearchView from '$lib/components/ResearchView.svelte';
	import Skeleton from '$lib/components/Skeleton.svelte';
	import ViewLoadError from '$lib/components/ViewLoadError.svelte';
	import { lazyView } from '$lib/lazy-view.svelte';
	import { ensureNativeMediaAudioRouting } from '$lib/platform/settings';
	import { attachWorkspacePager } from '$lib/workspace-pager';

	const overlaySidebar = new MediaQuery('(max-width: 1023px)');
	const modalOpen = $derived(overlaySidebar.current && !appStore.bootstrapError && appStore.sidebar.kind !== 'closed');
	const VIEWS = WORKSPACES.map(({ value }) => value);
	const timeline = lazyView(() => import('$lib/timeline/TimelineFeed.svelte'));
	const columns = lazyView(() => import('$lib/timeline/TimelineCanvas.svelte'));
	const wiki = lazyView(() => import('$lib/components/WikiView.svelte'));

	let quickAdd: QuickAddFab | undefined = $state();
	let moodButton: MoodButton | undefined = $state();
	let pendingOpenMood = $state(false);
	let captureQueue = $state<IntervalAction[]>([]);
	let waitingCaptureStep = $state<'recording' | 'mood' | null>(null);
	let pagerEl: HTMLDivElement | undefined = $state();

	let currentView = $derived<WorkspaceView>(appStore.preferences.view ?? 'main');
	let currentIndex = $derived(Math.max(0, VIEWS.indexOf(currentView)));
	let dockVisible = $derived(
		!appStore.bootstrapError &&
			(appStore.canEdit || Boolean(appStore.timeTracker.activeEntry))
	);

	// Lazily mount heavy views on first visit or when revealed by finger drag, then keep alive for smooth horizontal sliding.
	let mountedViews = $state<Record<WorkspaceView, boolean>>({
		main: false,
		wiki: false,
		columns: false,
		timeline: false
	});

	$effect(() => {
		if (!pendingOpenMood || !appStore.ready || !appStore.canEdit || !moodButton) return;
		if (moodButton.openSheet()) {
			pendingOpenMood = false;
		}
	});

	function enqueueCaptureActions(actions: IntervalAction[]) {
		if (actions.length === 0) return;
		captureQueue = [...actions];
		waitingCaptureStep = null;
	}

	function handleCapturePath(path: string): boolean {
		try {
			const parsedUrl = new URL(path, window.location.origin);
			const captureParam = parsedUrl.searchParams.get('capture');
			if (captureParam) {
				const actions = parseCaptureActionsParam(captureParam);
				if (actions.length > 0) {
					enqueueCaptureActions(actions);
					return true;
				}
			}
		} catch {}
		return false;
	}

	$effect(() => {
		if (waitingCaptureStep === 'recording') {
			if (appStore.recorder.state === 'idle' && !appStore.recorder.pending) {
				waitingCaptureStep = null;
			}
			return;
		}
		if (waitingCaptureStep !== null) return;
		if (captureQueue.length === 0 || !appStore.ready || !appStore.canEdit) return;

		const [next, ...rest] = captureQueue;
		if (next === 'mood' && !moodButton) return;
		captureQueue = rest;

		if (next === 'audio' || next === 'video') {
			if (appStore.canRecord) {
				appStore.startRecording(next);
				waitingCaptureStep = 'recording';
			}
		} else if (next === 'mood') {
			if (moodButton?.openSheet()) {
				waitingCaptureStep = 'mood';
			}
		} else if (next === 'note') {
			ensureMounted('wiki');
			appStore.openWiki({ createNote: true });
		}
	});

	$effect(() => {
		// Hydration can restore a different workspace. Do not fetch Main's data
		// or download the timeline engines before that choice is known.
		if (!appStore.ready || !appStore.isOwner || (currentView === 'main' && modalOpen)) return;
		ensureMounted(currentView);
	});

	$effect(() => {
		if (typeof document === 'undefined') return;
		const parsed = journalStore.parsed;
		const weekId = journalStore.activeWeekId;
		const draft = journalStore.draftRequest;
		if (!parsed) {
			document.title = SITE_NAME;
			return;
		}
		let host = 'open-source-life.com';
		try {
			host = new URL(parsed.data.site).hostname || host;
		} catch {}
		if (draft) {
			document.title = `New hypothesis — ${draft.weekId} — ${host}`;
		} else if (weekId && parsed.baselinePages.has(weekId)) {
			document.title = `Baseline — ${weekId} — ${host}`;
		} else if (weekId) {
			const week = parsed.weeks.find((w) => w.id === weekId);
			document.title = week ? `${week.title} — ${week.id} — ${host}` : `${SITE_NAME} — ${host}`;
		} else {
			document.title = `${SITE_NAME} — ${host}`;
		}
	});

	let dragging = $state(false);
	let dragX = $state(0);
	let dragWidth = $state(0);
	let pagerAnimating = $state(false);
	let prevIndex = -1;
	let animTimer: ReturnType<typeof setTimeout> | null = null;

	$effect(() => {
		const idx = currentIndex;
		if (prevIndex !== -1 && prevIndex !== idx) {
			pagerAnimating = true;
			if (animTimer) clearTimeout(animTimer);
			animTimer = setTimeout(() => {
				animTimer = null;
				pagerAnimating = false;
			}, 520);
		}
		prevIndex = idx;
	});

	let indicatorPosition = $derived.by(() => {
		if (!dragging || dragWidth <= 0) return currentIndex;
		return Math.max(0, Math.min(VIEWS.length - 1, currentIndex - dragX / dragWidth));
	});

	function ensureMounted(view: WorkspaceView | undefined) {
		if (view && !mountedViews[view]) {
			mountedViews[view] = true;
			if (view === 'timeline') void timeline.load();
			if (view === 'columns') void columns.load();
			if (view === 'wiki') void wiki.load();
		}
	}

	function activeViewGuard(view: WorkspaceView): 'wiki' | 'hypothesis' | null {
		if (view === 'wiki') return 'wiki';
		if (view === 'main') return 'hypothesis';
		return null;
	}

	async function selectView(view: WorkspaceView) {
		ensureMounted(view);
		if (view === currentView) return;
		const guard = activeViewGuard(currentView);
		if (guard) {
			appStore.guardExit(guard, () => {
				void appStore.updatePreferences({ view });
			});
			return;
		}
		await appStore.updatePreferences({ view });
	}

	$effect(() => {
		if (!pagerEl) return;
		return attachWorkspacePager(pagerEl, {
			getIndex: () => currentIndex,
			getCount: () => VIEWS.length,
			isDisabled: () => {
				const guard = activeViewGuard(currentView);
				return (
					appStore.sidebar.kind !== 'closed' ||
					Boolean(appStore.bootstrapError) ||
					(guard !== null && appStore.hasExitGuard(guard))
				);
			},
			canDeferEdgeRight: () => currentView === 'main' && Boolean(journalStore.activeWeekId),
			onState: (next) => {
				dragging = next.dragging;
				dragX = next.dragX;
				dragWidth = next.dragWidth;
			},
			onPrepareIndex: (index) => ensureMounted(VIEWS[index]),
			onSelectIndex: (index) => {
				const target = VIEWS[index];
				if (target) void selectView(target);
			}
		});
	});

	onMount(() => {
		const desktop = window as Window & {
			oslPrepareClose?: () => Promise<boolean>;
			__oslNavigate?: (path: string) => boolean;
		};
		desktop.oslPrepareClose = () => appStore.recorder.prepareToClose();
		desktop.__oslNavigate = (path: string) => {
			try {
				const parsedUrl = new URL(path, window.location.origin);
				if (parsedUrl.searchParams.get('capture')) {
					const actions = parseCaptureActionsParam(parsedUrl.searchParams.get('capture'));
					if (actions.length > 0) {
						enqueueCaptureActions(actions);
						return true;
					}
				}
				if (parsedUrl.searchParams.get('mood') === '1') {
					pendingOpenMood = true;
					parsedUrl.searchParams.delete('mood');
					const cleanPath = parsedUrl.pathname + (parsedUrl.search || '') + (parsedUrl.hash || '');
					if (cleanPath && cleanPath !== '/') {
						const handled = appStore.navigatePath(cleanPath);
						if (handled) journalStore.syncPathFromLocation();
					}
					return true;
				}
			} catch {}
			const handled = appStore.navigatePath(path);
			if (handled) journalStore.syncPathFromLocation();
			return handled;
		};
		journalStore.syncPathFromLocation();
		const onJournalPop = () => journalStore.syncPathFromLocation();
		window.addEventListener('popstate', onJournalPop);
		appStore.init();
		if (window.location.search === '?concept') {
			window.history.replaceState(window.history.state, '', window.location.pathname);
			setTimeout(() => {
				const section = document.getElementById('concept');
				section?.scrollIntoView({ behavior: 'smooth', block: 'start' });
				section?.focus({ preventScroll: true });
			}, 120);
		} else if (window.location.search) {
			const params = new URLSearchParams(window.location.search);
			if (params.get('capture')) {
				const actions = parseCaptureActionsParam(params.get('capture'));
				if (actions.length > 0) {
					enqueueCaptureActions(actions);
				}
				params.delete('capture');
				const nextSearch = params.toString();
				window.history.replaceState(
					window.history.state,
					'',
					window.location.pathname + (nextSearch ? `?${nextSearch}` : '') + window.location.hash
				);
			}
			if (params.get('mood') === '1') {
				pendingOpenMood = true;
				params.delete('mood');
				const nextSearch = params.toString();
				window.history.replaceState(
					window.history.state,
					'',
					window.location.pathname + (nextSearch ? `?${nextSearch}` : '') + window.location.hash
				);
			}
			if (params.get('view') === 'wiki') {
				const wikiPath = params.get('path') || undefined;
				appStore.openWiki({ path: wikiPath });
				void wiki.load();
			}
		}
		// init restores URL/local preferences synchronously. Fetch heavy timeline code
		// alongside bootstrap while data loaders still wait for hydration.
		const initialView = appStore.preferences.view ?? 'main';
		if (initialView === 'timeline') void timeline.load();
		else if (initialView === 'columns') void columns.load();
		else if (initialView === 'wiki') void wiki.load();

		const onKeyDown = appKeyHandler({
			search: async () => {
				if (!appStore.isOwner) return;
				if (appStore.sidebar.kind !== 'search') appStore.openSidebar({ kind: 'search' });
				await tick();
				const input = document.querySelector<HTMLInputElement>('[data-search-input]');
				input?.focus();
				input?.select();
			},
			escape: () => {
				if (moodButton?.dismissIfOpen() || quickAdd?.dismissIfOpen() || blurFocusedInput()) return true;
				if (appStore.sidebar.kind !== 'closed') {
					appStore.requestCloseSidebar();
					return true;
				}
				const active = document.activeElement;
				if (active instanceof HTMLElement && active !== document.body) {
					active.blur();
					return true;
				}
				return false;
			}
		});

		const onWindowFileDrag = (e: DragEvent) => {
			if (e.dataTransfer?.types?.includes('Files')) {
				e.preventDefault();
			}
		};

		const onMediaPlay = (e: Event) => {
			if (e.target instanceof HTMLMediaElement) {
				ensureNativeMediaAudioRouting();
			}
		};

		window.addEventListener('keydown', onKeyDown);
		window.addEventListener('dragover', onWindowFileDrag);
		window.addEventListener('drop', onWindowFileDrag);
		document.addEventListener('play', onMediaPlay, true);
		const onBeforeUnload = (e: BeforeUnloadEvent) => {
			if (appStore.recorder.busy || appStore.recorder.pending || appStore.hasUnsavedExitGuard()) {
				e.preventDefault();
				e.returnValue = '';
			}
		};
		window.addEventListener('beforeunload', onBeforeUnload);
		return () => {
			if (animTimer) clearTimeout(animTimer);
			delete desktop.oslPrepareClose;
			delete desktop.__oslNavigate;
			window.removeEventListener('popstate', onJournalPop);
			window.removeEventListener('beforeunload', onBeforeUnload);
			window.removeEventListener('keydown', onKeyDown);
			window.removeEventListener('dragover', onWindowFileDrag);
			window.removeEventListener('drop', onWindowFileDrag);
			document.removeEventListener('play', onMediaPlay, true);
			appStore.destroy();
		};
	});
</script>

<div class="app-shell" data-ready={appStore.ready}>
	{#if appStore.isPrivateLocked}
		<main class="gate-shell">
			<section class="surface-card gate-card">
				<div class="gate-head">
					<span class="gate-icon" aria-hidden="true">
						<Icon name="lock" size={22} />
					</span>
					<div>
						<h1>Private node</h1>
						<p class="hint-text">Owner sign in required.</p>
					</div>
				</div>
				<OwnerSignIn />
			</section>
		</main>
	{:else if appStore.isPublicVisitor}
		<PublicSiteShell />
	{:else if !appStore.ready}
		<main class="startup-shell">
			{#if appStore.bootstrapError}
				<div class="error-overlay notice notice-danger tone-surface" role="alert">
					<Icon name="alert" size={16} />
					<div>
						<strong>Connection failed</strong>
						<p>{appStore.bootstrapError}</p>
					</div>
					<button type="button" class="btn btn-sm btn-danger" onclick={() => appStore.init()}>
						Retry
					</button>
				</div>
			{:else}
				<div class="startup-pad">
					<Skeleton variant="card" count={2} label="Loading" />
				</div>
			{/if}
		</main>
	{:else}
	<div class="chrome" inert={modalOpen}>
		<Toolbar onViewChange={(view) => void selectView(view)} {indicatorPosition} {dragging} />
	</div>

	<main class="workspace">
		<div
			class="pager-viewport"
			id="timeline-panel"
			inert={modalOpen || !!appStore.bootstrapError}
			role="tabpanel"
			aria-labelledby={`view-tab-${currentView}`}
			tabindex="0"
			bind:this={pagerEl}
		>
			<div
				class="pager-track"
				class:is-dragging={dragging}
				class:is-animating={pagerAnimating}
				style:--page-index={currentIndex}
				style:--drag-x={`${dragX}px`}
				ontransitionend={(e) => {
					if (e.target === e.currentTarget && e.propertyName === 'transform') {
						if (animTimer) { clearTimeout(animTimer); animTimer = null; }
						pagerAnimating = false;
					}
				}}
			>
				<div class="pager-slide" class:is-hidden-slide={currentView !== 'main' && !dragging && !pagerAnimating} aria-hidden={currentView !== 'main'} inert={currentView !== 'main' || undefined}>
					<div class="research-panel">
						<ResearchView active={appStore.ready && mountedViews.main && (currentView === 'main' || dragging)} />
					</div>
				</div>

				<div class="pager-slide" class:is-hidden-slide={currentView !== 'wiki' && !dragging && !pagerAnimating} aria-hidden={currentView !== 'wiki'} inert={currentView !== 'wiki' || undefined}>
					<div class="timeline-panel">
						{#if mountedViews.wiki && wiki.component}
							<wiki.component active={currentView === 'wiki'} />
						{:else if mountedViews.wiki && wiki.failed}
							<ViewLoadError name="Wiki" retry={wiki.retry} />
						{:else}
							<div class="feed-placeholder-scroll">
								<div class="feed-placeholder-list">
									<Skeleton variant="rows" count={6} label="Loading wiki" />
								</div>
							</div>
						{/if}
					</div>
				</div>

				<div class="pager-slide" class:is-hidden-slide={currentView !== 'columns' && !dragging && !pagerAnimating} aria-hidden={currentView !== 'columns'} inert={currentView !== 'columns' || undefined}>
					<div class="timeline-panel">
						{#if mountedViews.columns && columns.component}
							<columns.component active={currentView === 'columns'} />
						{:else if mountedViews.columns && columns.failed}
							<ViewLoadError name="Columns" retry={columns.retry} />
						{:else}
							<Skeleton variant="columns" count={8} label="Loading columns" />
						{/if}
					</div>
				</div>

				<div class="pager-slide" class:is-hidden-slide={currentView !== 'timeline' && !dragging && !pagerAnimating} aria-hidden={currentView !== 'timeline'} inert={currentView !== 'timeline' || undefined}>
					<div class="timeline-panel">
						{#if mountedViews.timeline && timeline.component}
							<timeline.component active={currentView === 'timeline'} />
						{:else if mountedViews.timeline && timeline.failed}
							<ViewLoadError name="Timeline" retry={timeline.retry} />
						{:else}
							<div class="feed-placeholder-scroll">
								<div class="feed-placeholder-list">
									<Skeleton variant="feed" count={4} label="Loading timeline" />
								</div>
							</div>
						{/if}
					</div>
				</div>
			</div>
		</div>

		{#if appStore.bootstrapError}
			<div class="error-overlay notice notice-danger tone-surface" role="alert">
				<Icon name="alert" size={16} />
				<div>
					<strong>Connection failed</strong>
					<p>{appStore.bootstrapError}</p>
				</div>
				<button type="button" class="btn btn-sm btn-danger" onclick={() => appStore.init()}>
					Retry
				</button>
			</div>
		{/if}

		<!-- Single shared Sidebar: state-based bottom sheet on mobile, state-based split pane on desktop. -->
		{#if !appStore.bootstrapError}
			<Sidebar />
		{/if}
	</main>

	{#if appStore.recorder.needsAttention}
		<div class="recorder-dock">
			<RecorderPanel />
		</div>
	{/if}

	<div class="bottom-dock" class:is-hidden={!dockVisible} inert={!dockVisible || modalOpen}>
		<TimerBar />
		<MoodButton
			bind:this={moodButton}
			onClosed={() => {
				if (waitingCaptureStep === 'mood') waitingCaptureStep = null;
			}}
		/>
		<QuickAddFab bind:this={quickAdd} />
	</div>

	<DevicePingDialog
		onActionPath={(path) => {
			if (!handleCapturePath(path)) {
				appStore.navigatePath(path);
			}
		}}
	/>

	<div class="chrome" inert={modalOpen}>
	<BottomNav
		value={currentView}
		position={indicatorPosition}
		{dragging}
		onchange={(view) => void selectView(view)}
	/>
	</div>
	{/if}

	{#if appStore.toasts.length > 0}
		<div class="toast-stack" aria-live="polite">
			{#each appStore.toasts as toast (toast.id)}
				<div
					class="toast"
					class:tone-surface={toast.tone !== 'neutral'}
					class:tone-success={toast.tone === 'success'}
					class:tone-warning={toast.tone === 'warning'}
					class:tone-danger={toast.tone === 'error'}
				>
					<span>{toast.message}</span>
					<button
						type="button"
						class="btn btn-sm btn-icon"
						aria-label="Dismiss"
						onclick={() => appStore.dismissToast(toast.id)}
					>
						<Icon name="x" size={12} />
					</button>
				</div>
			{/each}
		</div>
	{/if}
</div>

<style>
	.chrome {
		display: contents;
	}

	.recorder-dock {
		position: fixed;
		right: max(16px, var(--safe-right));
		bottom: calc(var(--bottom-nav-h, 64px) + var(--safe-bottom) + 84px);
		z-index: 70;
		width: min(360px, calc(100vw - 32px));
		pointer-events: auto;
	}

	.recorder-dock :global(.recorder) {
		margin-bottom: 0;
		box-shadow: var(--shadow-lg);
	}

	.startup-shell {
		position: relative;
		flex: 1;
		display: flex;
		align-items: flex-start;
		justify-content: center;
		padding: 32px 16px;
	}

	.startup-pad {
		width: min(var(--paper-max-w, 880px), 100%);
	}

	.app-shell {
		position: relative;
		--nav-h: calc(64px + var(--safe-bottom));
		--dock-clearance: 16px;
		height: 100vh;
		height: 100dvh;
		width: 100%;
		display: flex;
		flex-direction: column;
		overflow: hidden;
		background: var(--bg-canvas);
	}

	.bottom-dock {
		position: relative;
		flex: none;
		margin: 8px max(12px, var(--safe-right)) 2px max(12px, var(--safe-left));
		z-index: 45;
		display: flex;
		align-items: center;
		justify-content: center;
		gap: 10px;
		pointer-events: none;
	}

	.bottom-dock:has(:global(.fab-menu)) {
		z-index: 60;
	}

	.bottom-dock.is-hidden {
		display: none;
	}

	:global(body.osl-has-popover) .bottom-dock {
		visibility: hidden;
	}

	.workspace {
		position: relative;
		flex: 1;
		min-height: 0;
		display: flex;
		overflow: hidden;
	}

	.pager-viewport {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
		margin: 0 10px;
		overflow: hidden;
		border-radius: var(--radius-xl);
		background: transparent;
		overscroll-behavior-x: none;
		touch-action: pan-y;
	}

	.pager-viewport:focus-visible {
		outline: none;
	}

	.pager-viewport:focus-visible::after {
		content: '';
		position: absolute;
		inset: 0;
		z-index: 30;
		border-radius: inherit;
		box-shadow: inset 0 0 0 var(--focus-ring-width) var(--focus-ring);
		pointer-events: none;
	}

	.pager-track {
		display: flex;
		width: 100%;
		height: 100%;
		transform: translate3d(calc(-100% * var(--page-index, 0) + var(--drag-x, 0px)), 0, 0);
		transition: transform var(--motion-spatial-default);
	}

	.pager-track.is-dragging,
	.pager-track.is-animating {
		will-change: transform;
	}

	.pager-track.is-dragging {
		transition: none;
	}

	.pager-slide {
		flex: 0 0 100%;
		width: 100%;
		height: 100%;
		min-width: 0;
		min-height: 0;
		display: flex;
		contain: layout style;
	}

	.pager-slide.is-hidden-slide {
		visibility: hidden;
		content-visibility: hidden;
	}

	.timeline-panel {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
		display: flex;
		overflow: hidden;
		background: var(--bg-surface);
	}

	.research-panel {
		position: relative;
		flex: 1;
		min-width: 0;
		min-height: 0;
		overflow-x: hidden;
		overflow-y: auto;
		padding-bottom: var(--dock-clearance);
		overscroll-behavior: contain;
		overscroll-behavior-x: none;
		touch-action: pan-y;
		scroll-padding-bottom: var(--dock-clearance);
		-webkit-overflow-scrolling: touch;
		background: var(--bg-surface);
	}

	.feed-placeholder-scroll {
		flex: 1;
		min-width: 0;
		min-height: 0;
		overflow: hidden;
	}

	.feed-placeholder-list {
		--rail-x: 16px;
		--rail-gap: 18px;
		position: relative;
		max-width: 880px;
		margin: 0 auto;
		padding: 12px 12px max(48px, var(--dock-clearance, 48px)) calc(var(--rail-x) + var(--rail-gap));
	}

	.feed-placeholder-list::before {
		content: '';
		position: absolute;
		top: 32px;
		bottom: 28px;
		left: var(--rail-x);
		width: 2px;
		border-radius: var(--radius-pill);
		background: var(--bg-control);
	}

	.timeline-panel :global(.timeline-feed) {
		--feed-bg: var(--bg-surface);
	}

	.timeline-panel :global(.osl-tl-viewport) {
		background: var(--bg-surface);
	}

	.error-overlay {
		position: absolute;
		top: 12px;
		left: 50%;
		transform: translateX(-50%);
		z-index: 65;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 10px 12px;
		width: max-content;
		max-width: calc(100% - 24px);
		padding: 10px 12px;
		box-shadow: var(--shadow-md);
		font-size: 13px;
	}

	.error-overlay p {
		margin: 2px 0 0;
		color: var(--t-muted, var(--text-muted));
		overflow-wrap: anywhere;
		font-size: 14px;
	}

	.toast-stack {
		position: fixed;
		right: max(12px, var(--safe-right));
		bottom: calc(var(--nav-h) + 78px);
		left: max(12px, var(--safe-left));
		z-index: 70;
		display: flex;
		flex-direction: column;
		gap: 8px;
		pointer-events: none;
	}

	.toast {
		pointer-events: auto;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 12px 16px;
		border-radius: var(--radius-lg);
		background: var(--t-surface, var(--md-sys-color-inverse-surface));
		color: var(--t-fg, var(--md-sys-color-inverse-on-surface));
		border: 0;
		box-shadow: none;
		font-size: 13.5px;
		font-weight: 500;
	}

	@media (min-width: 640px) {
		.pager-viewport {
			margin: 0 14px 12px;
		}

		.feed-placeholder-list {
			--rail-x: 24px;
			--rail-gap: 28px;
			padding: 16px 24px max(48px, var(--dock-clearance, 48px)) calc(var(--rail-x) + var(--rail-gap));
		}

		.error-overlay {
			top: 16px;
			max-width: calc(100% - 32px);
			padding: 12px 14px;
		}

		.toast-stack {
			right: auto;
			left: max(16px, var(--safe-left));
			bottom: calc(var(--nav-h) + 80px);
			max-width: 420px;
		}

		.toast {
			display: inline-flex;
			padding: 10px 16px;
		}
	}

	@media (min-width: 1024px) {
		.app-shell {
			--nav-h: var(--safe-bottom);
		}

		.bottom-dock {
			margin: 0 max(16px, var(--safe-right)) max(12px, var(--safe-bottom)) max(16px, var(--safe-left));
			gap: 12px;
		}
	}

	.toast .btn {
		color: var(--t-muted, var(--md-sys-color-inverse-on-surface));
	}

	@media (prefers-reduced-motion: reduce) {
		.pager-track {
			transition: none;
		}
	}
</style>
