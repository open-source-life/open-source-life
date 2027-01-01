<script lang="ts">
	import { onMount } from 'svelte';
	import { appStore } from '$lib/state/store.svelte';
	import { compareCollections, hasCapability, singularStreamLabel, streamColor } from '$lib/registry/stream';
	import { formatIntervalCountdown } from '$lib/interval-timer';
	import { TIME_STREAM_ID } from '$lib/time-tracking';
	import { popoverKeyboard } from '$lib/keyboard';
	import { settleSpring, springIn } from '$lib/motion';
	import { attachBottomSheetDismiss, type BottomSheetState } from '$lib/expressive-gestures';
	import Icon from './Icon.svelte';

	let open = $state(false);
	let busyId = $state<string | null>(null);
	let uploading = $state(false);
	let root: HTMLDivElement | undefined = $state();
	let menuEl: HTMLDivElement | undefined = $state();
	let triggerEl: HTMLButtonElement | undefined = $state();
	let fileInputEl: HTMLInputElement | undefined = $state();
	let menuDrag = $state<BottomSheetState>({ dragging: false, offsetY: 0, progress: 0, willDismiss: false });

	$effect(() => {
		if (!menuEl || !open) {
			menuDrag = { dragging: false, offsetY: 0, progress: 0, willDismiss: false };
			return;
		}
		return attachBottomSheetDismiss(menuEl, {
			isEnabled: () => open,
			mouseMaxWidth: 1024,
			onState: (next) => {
				menuDrag = next;
			},
			onDismiss: () => {
				menuDrag = { dragging: false, offsetY: 0, progress: 0, willDismiss: false };
				open = false;
			},
			onCancel: (prev) => {
				if (menuEl && Math.abs(prev.offsetY) > 0.5) {
					void settleSpring(
						menuEl,
						[{ transform: `translate3d(0, ${prev.offsetY}px, 0)` }, { transform: 'translate3d(0, 0, 0)' }],
						'fast'
					);
				}
			}
		});
	});

	let creatableStreams = $derived.by(() =>
		appStore.authoredStreams
			.filter(
				(stream) =>
					stream.id !== TIME_STREAM_ID &&
					stream.id !== 'hypotheses' &&
					stream.id !== 'notes' &&
					stream.id !== 'mood' &&
					hasCapability(stream, 'create')
			)
			.toSorted(compareCollections)
	);

	let visible = $derived(appStore.canEdit);

	onMount(() => {
		const onPointerDown = (event: PointerEvent) => {
			if (open && event.target instanceof Node && !root?.contains(event.target)) {
				open = false;
			}
		};
		const onBlur = () => {
			open = false;
		};
		document.addEventListener('pointerdown', onPointerDown, true);
		window.addEventListener('blur', onBlur);
		return () => {
			document.removeEventListener('pointerdown', onPointerDown, true);
			window.removeEventListener('blur', onBlur);
		};
	});

	export function dismissIfOpen(): boolean {
		if (!open) return false;
		open = false;
		return true;
	}

	async function handleCreate(streamId: string) {
		if (busyId) return;
		busyId = streamId;
		try {
			await appStore.createAndOpenItem(streamId, {});
			open = false;
		} catch (err) {
			appStore.notify(appStore.describeError(err), 'error');
		} finally {
			busyId = null;
		}
	}

	function handleNewNote() {
		open = false;
		appStore.openWiki({ createNote: true });
	}

	function handleUploadClick() {
		open = false;
		fileInputEl?.click();
	}

	async function handleFileChange(event: Event) {
		const input = event.currentTarget as HTMLInputElement;
		const files = input.files ? Array.from(input.files) : [];
		input.value = '';
		if (files.length === 0 || uploading) return;
		uploading = true;
		try {
			const res = await appStore.uploadFilesToWiki(files);
			if (res.paths.length > 0) {
				appStore.openWiki({ path: res.paths[res.paths.length - 1] });
			}
		} finally {
			uploading = false;
		}
	}

	function handleRecord(mode: 'audio' | 'video') {
		open = false;
		appStore.startRecording(mode);
	}

	function handleOpenIntervalTimer() {
		open = false;
		appStore.openSidebar({ kind: 'collection', streamId: TIME_STREAM_ID, tab: 'interval' });
	}
</script>

{#if visible}
	<div bind:this={root} class="fab-wrap">
		{#if appStore.canUploadMedia}
			<input
				bind:this={fileInputEl}
				type="file"
				multiple
				hidden
				aria-hidden="true"
				onchange={(e) => void handleFileChange(e)}
			/>
		{/if}
		{#if open}
			<div
				bind:this={menuEl}
				class="fab-menu"
				role="menu"
				aria-label="New record"
				style:transform={menuDrag.dragging ? `translate3d(0, ${menuDrag.offsetY}px, 0)` : undefined}
				transition:springIn={{ y: 12, scale: 0.94, duration: 280, preset: 'fast' }}
				use:popoverKeyboard={{ dismiss: () => (open = false), trigger: () => triggerEl, menu: true }}
			>
				<button
					type="button"
					class="fab-item"
					role="menuitem"
					onclick={handleNewNote}
				>
					<Icon name="file-plus" size={18} />
					<span>New note</span>
				</button>

				{#if appStore.canUploadMedia}
					<button
						type="button"
						class="fab-item"
						role="menuitem"
						disabled={uploading}
						onclick={handleUploadClick}
					>
						<Icon name="upload" size={18} />
						<span>{uploading ? 'Uploading…' : 'Upload file'}</span>
					</button>
				{/if}

				{#each creatableStreams as stream (stream.id)}
					{@const singular = singularStreamLabel(stream.label)}
					<button
						type="button"
						class="fab-item"
						role="menuitem"
						disabled={busyId !== null}
						onclick={() => void handleCreate(stream.id)}
					>
						<span class="fab-dot" style:background={streamColor(stream)}></span>
						<span>
							{busyId === stream.id ? 'Creating…' : `New ${singular.toLowerCase()}`}
						</span>
					</button>
				{/each}

				{#if appStore.streamsById.has(TIME_STREAM_ID)}
					<button
						type="button"
						class="fab-item"
						role="menuitem"
						onclick={handleOpenIntervalTimer}
					>
						<Icon name="clock" size={18} />
						<span class="fab-item-label">Interval timer</span>
						{#if appStore.timeTracker.intervalRunning}
							<span class="fab-interval-badge tabular">
								{formatIntervalCountdown(appStore.timeTracker.intervalRemainingMs)}
							</span>
						{/if}
					</button>
				{/if}

				{#if appStore.canRecord}
					<div class="fab-media-row">
						<button
							type="button"
							class="fab-item fab-media"
							role="menuitem"
							disabled={appStore.recorder.busy || Boolean(appStore.recorder.pending)}
							onclick={() => handleRecord('audio')}
						>
							<Icon name="mic" size={18} />
							<span>Audio</span>
						</button>
						<button
							type="button"
							class="fab-item fab-media"
							role="menuitem"
							disabled={appStore.recorder.busy || Boolean(appStore.recorder.pending)}
							onclick={() => handleRecord('video')}
						>
							<Icon name="video" size={18} />
							<span>Video</span>
						</button>
					</div>
				{/if}
			</div>
		{/if}

		<button
			bind:this={triggerEl}
			type="button"
			class="fab-trigger"
			class:is-open={open}
			aria-label={open ? 'Close new record menu' : 'New record'}
			aria-expanded={open}
			aria-haspopup="menu"
			title="New record"
			onclick={() => (open = !open)}
		>
			<span class="fab-icon">
				<Icon name="plus" size={24} />
			</span>
		</button>
	</div>
{/if}

<style>
	.fab-wrap {
		position: relative;
		flex-shrink: 0;
		pointer-events: auto;
	}

	/* M3 Expressive Primary FAB (56px Medium): 16px squircle at rest → morphs to pill when open */
	.fab-trigger {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-md);
		height: var(--btn-h-md);
		border: 0;
		border-radius: var(--radius-md);
		background: var(--btn-primary-bg);
		color: var(--btn-primary-fg);
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.fab-trigger:hover {
		background: var(--btn-primary-hover);
	}

	.fab-trigger:active {
		background: var(--btn-primary-active);
		border-radius: var(--radius-btn-pressed-md);
		transform: scale(0.95);
	}

	.fab-trigger.is-open {
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.fab-icon {
		display: inline-flex;
		transition: transform var(--motion-shape);
	}

	.fab-trigger.is-open .fab-icon {
		transform: rotate(45deg);
	}

	/* M3 Expressive Floating Action Button Menu */
	.fab-menu {
		position: absolute;
		right: 0;
		bottom: calc(100% + 12px);
		z-index: 80;
		display: flex;
		flex-direction: column;
		align-items: stretch;
		gap: 6px;
		min-width: min(232px, calc(100vw - 24px));
		max-height: calc(100dvh - var(--nav-h, 0px) - var(--safe-top) - 100px);
		overflow-y: auto;
		overscroll-behavior: contain;
		scroll-padding-block: 10px;
		box-shadow: var(--shadow-md);
		max-width: min(280px, calc(100vw - 24px));
		padding: 10px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-high);
	}

	.fab-item {
		display: flex;
		align-items: center;
		gap: 12px;
		width: 100%;
		min-height: 48px;
		flex-shrink: 0;
		padding: 0 16px;
		border-radius: var(--radius-control);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 14px;
		font-weight: 500;
		text-align: left;
		overflow-wrap: anywhere;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-shape);
	}

	.fab-item:hover:not(:disabled) {
		background: var(--tonal-bg-hover);
		color: var(--tonal-fg);
	}

	.fab-item:active:not(:disabled) {
		border-radius: var(--radius-md);
		transform: scale(0.97);
	}

	.fab-item :global(svg) {
		flex-shrink: 0;
	}

	.fab-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.fab-item-label {
		flex: 1;
		min-width: 0;
	}

	.fab-interval-badge {
		font-size: 12px;
		font-weight: 600;
		color: var(--accent);
		flex-shrink: 0;
	}

	.fab-media-row {
		display: grid;
		grid-template-columns: repeat(2, 1fr);
		gap: 6px;
		margin-top: 2px;
	}

	.fab-media {
		justify-content: center;
		gap: 8px;
		padding: 0 12px;
		white-space: nowrap;
		overflow-wrap: normal;
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	@media (prefers-reduced-motion: reduce) {
		.fab-trigger,
		.fab-icon,
		.fab-item {
			transition: none;
		}
	}
</style>
