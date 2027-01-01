<script lang="ts">
	import { tick } from 'svelte';
	import { createOperationId, createStableItemId } from '$lib/api/client';
	import { attachBottomSheetDismiss, type BottomSheetState } from '$lib/expressive-gestures';
	import { commandKey, consumeKey } from '$lib/keyboard';
	import { settleSpring } from '$lib/motion';
	import {
		FEELINGS_BY_ID,
		WILLCOX_CORES,
		WILLCOX_FEELINGS,
		feelingBreadcrumb,
		polarToCartesian,
		summarizeWillcoxSelection,
		toggleWillcoxSelection,
		wedgePath,
		type WillcoxFeeling
	} from '$lib/registry/emotions';
	import { appStore } from '$lib/state/store.svelte';
	import Icon from './Icon.svelte';

	interface Props {
		open: boolean;
		onClose: () => void;
	}

	let { open, onClose }: Props = $props();

	let dialogEl: HTMLDialogElement | undefined = $state();
	let selectedIds = $state<string[]>([]);
	let hoveredId = $state<string | null>(null);
	let note = $state('');
	let saving = $state(false);
	let errorMsg = $state<string | null>(null);
	let sheetState = $state<BottomSheetState>({ dragging: false, offsetY: 0, progress: 0, willDismiss: false });

	// Full Gloria Willcox (1982) 3-ring geometry: 6 core (60°) -> 36 secondary (10°) -> 36 outer (10°)
	const RING = {
		1: { inner: 36, outer: 102, mid: 69 },
		2: { inner: 104, outer: 180, mid: 142 },
		3: { inner: 182, outer: 258, mid: 220 }
	} as const;

	const WEDGES = WILLCOX_FEELINGS.map((feeling) => {
		const coreSpec = WILLCOX_CORES[feeling.coreIndex];
		const r = RING[feeling.ring];
		if (feeling.ring === 1) {
			const startDeg = coreSpec.startDeg + 0.6;
			const endDeg = coreSpec.endDeg - 0.6;
			const midDeg = (coreSpec.startDeg + coreSpec.endDeg) / 2;
			const pt = polarToCartesian(r.mid, midDeg);
			const textRotate = midDeg > 90 && midDeg < 270 ? midDeg + 180 : midDeg;
			return {
				feeling,
				path: wedgePath(r.inner, r.outer, startDeg, endDeg),
				labelX: pt.x,
				labelY: pt.y,
				textRotate,
				fontSize: 12.2
			};
		}
		const startDeg = coreSpec.startDeg + feeling.branchIndex * 10 + 0.35;
		const endDeg = coreSpec.startDeg + (feeling.branchIndex + 1) * 10 - 0.35;
		const midDeg = (startDeg + endDeg) / 2;
		const pt = polarToCartesian(r.mid, midDeg);
		// Radial text: rotate along spoke; flip 180° on left hemisphere (180..360) so text always reads left-to-right.
		const spokeDeg = midDeg - 90;
		const textRotate = midDeg > 180 ? spokeDeg + 180 : spokeDeg;
		return {
			feeling,
			path: wedgePath(r.inner, r.outer, startDeg, endDeg),
			labelX: pt.x,
			labelY: pt.y,
			textRotate,
			fontSize: feeling.ring === 2 ? 8.8 : 8.5
		};
	});

	let selectedFeelings = $derived(
		selectedIds.map((id) => FEELINGS_BY_ID.get(id)).filter((f): f is WillcoxFeeling => Boolean(f))
	);
	let summary = $derived(summarizeWillcoxSelection(selectedFeelings));
	let focusFeeling = $derived(
		(hoveredId ? FEELINGS_BY_ID.get(hoveredId) : undefined) ?? selectedFeelings[selectedFeelings.length - 1]
	);

	$effect(() => {
		if (!dialogEl) return;
		if (open) {
			selectedIds = [];
			hoveredId = null;
			note = '';
			errorMsg = null;
			saving = false;
			if (!dialogEl.open) dialogEl.showModal();
			void tick().then(() => {
				dialogEl?.querySelector<HTMLElement>('[data-emotion-id="joyful"]')?.focus({ preventScroll: true });
			});
		} else if (dialogEl.open) {
			dialogEl.close();
		}
	});

	$effect(() => {
		if (!dialogEl) return;
		return attachBottomSheetDismiss(dialogEl, {
			isEnabled: () => open && !saving,
			handleSelector: '.mood-head, .sheet-handle-bar',
			mouseMaxWidth: 1024,
			onState: (next) => {
				sheetState = next;
			},
			onDismiss: () => {
				sheetState = { dragging: false, offsetY: 0, progress: 0, willDismiss: false };
				handleClose();
			},
			onCancel: (prev) => {
				if (dialogEl && Math.abs(prev.offsetY) > 0.5) {
					void settleSpring(
						dialogEl,
						[{ transform: `translate3d(0, ${prev.offsetY}px, 0)` }, { transform: 'translate3d(0, 0, 0)' }],
						'default'
					);
				}
			}
		});
	});

	function toggleFeeling(spec: WillcoxFeeling) {
		if (saving) return;
		selectedIds = toggleWillcoxSelection(selectedIds, spec.id);
	}

	function handleWedgeKeydown(event: KeyboardEvent, spec: WillcoxFeeling) {
		if (event.key === 'Enter' || event.key === ' ') {
			event.preventDefault();
			toggleFeeling(spec);
		}
	}

	function handleClose() {
		if (saving) return;
		onClose();
	}

	function handleBackdropClick(event: MouseEvent) {
		if (event.target === dialogEl) handleClose();
	}

	async function handleSave() {
		if (!summary || saving) return;
		saving = true;
		errorMsg = null;
		const recordedAt = new Date().toISOString();
		const def = appStore.streamsById.get('mood');
		try {
			await appStore.submitOperation({
				id: createOperationId(),
				kind: 'item.create',
				item_id: createStableItemId('mood'),
				base_revision: '',
				edited_at: recordedAt,
				payload: {
					stream_id: 'mood',
					definition_version: def?.definition_version ?? 1,
					...(def?.revision ? { definition_revision: def.revision } : {}),
					fields: {
						emotion: summary.emotion,
						core: summary.core,
						...(summary.secondary ? { secondary: summary.secondary } : {}),
						ring: summary.ring,
						emotions: summary.emotions,
						valence: summary.valence,
						arousal: summary.arousal,
						value: summary.valence,
						title: summary.title,
						recorded_at: recordedAt
					},
					body: note.trim()
				}
			});
			appStore.setLatestMood({
				emotion: summary.emotion,
				title: summary.title,
				color: selectedFeelings[0]?.fill,
				recordedAt
			});
			appStore.notify(`Logged: ${summary.title}`, 'success');
			onClose();
		} catch (err) {
			errorMsg = appStore.describeError(err);
		} finally {
			saving = false;
		}
	}

	function handleTextareaKeydown(event: KeyboardEvent) {
		if (commandKey(event, 'Enter')) {
			consumeKey(event);
			void handleSave();
		}
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_noninteractive_element_interactions -->
<dialog
	bind:this={dialogEl}
	class="mood-dialog"
	class:is-dragging-sheet={sheetState.dragging}
	class:is-dismiss-ready={sheetState.willDismiss}
	style:transform={sheetState.dragging ? `translate3d(0, ${sheetState.offsetY}px, 0)` : undefined}
	aria-labelledby="mood-dialog-title"
	onclose={handleClose}
	onclick={handleBackdropClick}
>
	<div class="sheet-handle-bar" aria-hidden="true"><span class="sheet-handle"></span></div>
	<header class="mood-head">
		<div class="mood-head-text">
			<h2 id="mood-dialog-title">Feeling Wheel</h2>
			<p class="mood-breadcrumb" aria-hidden={!focusFeeling}>
				{focusFeeling ? feelingBreadcrumb(focusFeeling) : '\u00a0'}
			</p>
		</div>
		<button type="button" class="btn btn-icon btn-subtle" aria-label="Close" disabled={saving} onclick={handleClose}>
			<Icon name="x" size={18} />
		</button>
	</header>

	<div class="wheel-wrap">
		<svg
			class="emotion-wheel"
			class:has-selection={selectedIds.length > 0}
			viewBox="-264 -264 528 528"
			role="group"
			aria-label="Gloria Willcox Feeling Wheel"
			onpointerleave={() => (hoveredId = null)}
		>
			{#each WEDGES as w (w.feeling.id)}
				{@const picked = selectedIds.includes(w.feeling.id)}
				<g
					class="wheel-wedge"
					class:is-selected={picked}
					role="button"
					tabindex={saving ? -1 : 0}
					aria-pressed={picked}
					aria-label={feelingBreadcrumb(w.feeling)}
					data-emotion-id={w.feeling.id}
					onclick={() => toggleFeeling(w.feeling)}
					onkeydown={(e) => handleWedgeKeydown(e, w.feeling)}
					onpointerenter={() => (hoveredId = w.feeling.id)}
				>
					<path d={w.path} fill={w.feeling.fill} />
					<text
						x={w.labelX}
						y={w.labelY}
						fill={w.feeling.ink}
						font-size={w.fontSize}
						transform={`rotate(${w.textRotate} ${w.labelX} ${w.labelY})`}
						text-anchor="middle"
						dominant-baseline="central"
					>
						{w.feeling.label}
					</text>
				</g>
			{/each}

			<circle cx="0" cy="0" r="34" class="wheel-hub" />
			{#if focusFeeling}
				<text x="0" y="0" class="wheel-hub-label" text-anchor="middle" dominant-baseline="central">
					{focusFeeling.label}
				</text>
			{/if}
		</svg>
	</div>

	<div class="mood-selected-row" aria-live="polite">
		{#each selectedFeelings as em (em.id)}
			<button
				type="button"
				class="mood-tag"
				style:--tag-bg={em.fill}
				style:--tag-ink={em.ink}
				onclick={() => toggleFeeling(em)}
				title={`Remove ${em.label}`}
			>
				<span>{em.label}</span>
				<Icon name="x" size={12} />
			</button>
		{/each}
	</div>

	<textarea
		class="mood-note"
		rows="2"
		maxlength="2000"
		aria-label="Note"
		placeholder="Note"
		disabled={saving}
		bind:value={note}
		onkeydown={handleTextareaKeydown}
	></textarea>

	{#if errorMsg}
		<div class="notice-error" role="alert">{errorMsg}</div>
	{/if}

	<footer class="mood-actions">
		<button type="button" class="btn btn-subtle" disabled={saving} onclick={handleClose}>
			Cancel
		</button>
		<button
			type="button"
			class="btn btn-primary"
			disabled={!summary || saving}
			onclick={() => void handleSave()}
		>
			{saving ? 'Saving…' : 'Save'}
		</button>
	</footer>
</dialog>

<style>
	.mood-dialog {
		pointer-events: auto;
		width: min(35rem, calc(100vw - 24px));
		max-height: calc(100dvh - 24px);
		overflow: auto;
		padding: 18px 20px 20px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-surface);
		color: var(--text-primary);
		box-shadow: var(--shadow-lg);
	}

	.mood-dialog:modal {
		display: flex;
		flex-direction: column;
		gap: 12px;
		animation: mood-dialog-in var(--motion-spatial-default);
	}

	.mood-dialog.is-dragging-sheet {
		animation: none;
		user-select: none;
		-webkit-user-select: none;
	}

	.mood-dialog::backdrop {
		background: var(--bg-scrim);
	}

	.sheet-handle-bar {
		display: none;
		justify-content: center;
		padding: 6px 0 2px;
		touch-action: none;
		cursor: grab;
	}

	.sheet-handle {
		width: 32px;
		height: 4px;
		border-radius: var(--radius-pill);
		background: var(--border-default);
	}

	.mood-dialog.is-dismiss-ready .sheet-handle {
		width: 52px;
		background: var(--accent);
	}

	@keyframes mood-dialog-in {
		from {
			opacity: 0;
			transform: translate3d(0, 16px, 0) scale(0.96);
		}
		to {
			opacity: 1;
			transform: translate3d(0, 0, 0) scale(1);
		}
	}

	@media (max-width: 767px) {
		.mood-dialog {
			width: 100vw;
			max-width: 100vw;
			max-height: min(94dvh, calc(100dvh - 16px - var(--safe-top)));
			margin: auto 0 0 0;
			padding: 8px 14px calc(20px + var(--safe-bottom));
			border-radius: var(--radius-xl) var(--radius-xl) 0 0;
		}

		.sheet-handle-bar {
			display: flex;
		}
	}

	.mood-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.mood-head-text {
		min-width: 0;
		flex: 1;
	}

	.mood-head h2 {
		margin: 0;
		font-size: 1.15rem;
		font-weight: 600;
		letter-spacing: -0.02em;
	}

	.mood-breadcrumb {
		margin: 2px 0 0;
		height: 18px;
		line-height: 18px;
		font-size: 12.5px;
		color: var(--text-secondary);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.wheel-wrap {
		display: flex;
		justify-content: center;
		align-items: center;
		width: 100%;
	}

	.emotion-wheel {
		display: block;
		width: min(490px, 100%);
		height: auto;
		user-select: none;
		-webkit-user-select: none;
		touch-action: manipulation;
	}

	.wheel-wedge {
		cursor: pointer;
		outline: none;
		transition: opacity var(--motion-effect-fast);
	}

	.emotion-wheel.has-selection .wheel-wedge:not(.is-selected) {
		opacity: 0.68;
	}

	.wheel-wedge:hover,
	.wheel-wedge:focus-visible {
		opacity: 1 !important;
	}

	.wheel-wedge path {
		stroke: var(--bg-surface);
		stroke-width: 1;
		transition:
			filter var(--motion-effect-fast),
			stroke-width var(--motion-effect-fast);
	}

	.wheel-wedge:hover path {
		filter: brightness(1.07);
	}

	.wheel-wedge:focus-visible path {
		stroke: var(--focus-ring);
		stroke-width: 2.6;
	}

	.wheel-wedge.is-selected path {
		stroke: var(--text-primary);
		stroke-width: 2.8;
		filter: saturate(1.12);
	}

	.wheel-wedge text {
		font-family: inherit;
		font-weight: 650;
		letter-spacing: -0.015em;
		pointer-events: none;
	}

	.wheel-hub {
		fill: var(--bg-surface);
		stroke: var(--border-subtle, transparent);
		stroke-width: 1;
		pointer-events: none;
	}

	.wheel-hub-label {
		fill: var(--text-secondary);
		font-size: 9px;
		font-weight: 650;
		pointer-events: none;
	}

	.mood-selected-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		min-height: 30px;
		gap: 6px;
	}

	.mood-tag {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		min-height: 30px;
		padding: 0 10px 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tag-bg);
		color: var(--tag-ink);
		font-size: 12.5px;
		font-weight: 650;
		cursor: pointer;
	}

	.mood-note {
		width: 100%;
		padding: 12px 14px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-input, var(--surface-container-high));
		color: var(--text-primary);
		font: inherit;
		font-size: 15px;
		line-height: 1.45;
		resize: vertical;
	}

	.mood-note::placeholder {
		color: var(--text-muted);
	}

	.mood-note:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.mood-actions {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
	}

	@media (prefers-reduced-motion: reduce) {
		.mood-dialog:modal,
		.wheel-wedge,
		.wheel-wedge path {
			animation: none;
			transition: none;
		}
	}
</style>
