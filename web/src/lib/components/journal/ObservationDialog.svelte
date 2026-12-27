<script lang="ts">
	import { formatValue, type MeasuredMetric, type TimedObservation } from '$lib/journal/model';
	import {
		FORMULA_EXAMPLES,
		FORMULA_REFERENCE_GROUPS,
		type FormulaSourceInfo
	} from '$lib/journal/prompt';
	import { attachBottomSheetDismiss, type BottomSheetState } from '$lib/expressive-gestures';
	import { settleSpring } from '$lib/motion';
	import Icon from '../Icon.svelte';

	export type JournalDialogState =
		| null
		| { kind: 'records'; title: string; entries: TimedObservation[]; metric?: MeasuredMetric }
		| { kind: 'post-image'; title: string; imageUrl: string; downloadName: string }
		| { kind: 'copy-fallback'; title: string; text: string }
		| { kind: 'formula-help'; title: string; sources: FormulaSourceInfo[]; onCopyForAgent: () => void };

	interface Props {
		state: JournalDialogState;
		onClose: () => void;
	}

	let { state: modal, onClose }: Props = $props();
	let dialogEl: HTMLDialogElement | undefined = $state();
	let bodyEl: HTMLDivElement | undefined = $state();
	let sheetState = $state<BottomSheetState>({ dragging: false, offsetY: 0, progress: 0, willDismiss: false });

	$effect(() => {
		if (!dialogEl) return;
		if (modal) {
			if (!dialogEl.open) dialogEl.showModal();
			if (bodyEl) bodyEl.scrollTop = 0;
		} else if (dialogEl.open) {
			dialogEl.close();
		}
	});

	$effect(() => {
		if (!dialogEl) return;
		return attachBottomSheetDismiss(dialogEl, {
			isEnabled: () => Boolean(modal),
			handleSelector: '.dialog-head, .sheet-handle-bar',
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

	function handleClose() {
		bodyEl?.querySelectorAll<HTMLMediaElement>('audio,video').forEach((el) => el.pause());
		onClose();
	}

	function handleBackdropClick(e: MouseEvent) {
		if (e.target === dialogEl) handleClose();
	}

	function entryMeta(entry: TimedObservation, metric?: MeasuredMetric): string {
		const details =
			entry.duration ||
			(typeof entry.value === 'number' && Number.isFinite(entry.value)
				? formatValue(entry.value, metric ?? { unit: entry.unit })
				: '');
		const when = entry.time ?? (entry.end ? `Ended ${entry.end}` : '');
		return [when, details, entry.inferred != null ? 'Inferred' : ''].filter(Boolean).join(' · ');
	}

	function mediaSrc(path: string): string {
		return path.startsWith('/') || path.startsWith('http') || path.startsWith('data:') ? path : `/${path}`;
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events a11y_no_noninteractive_element_interactions -->
<dialog
	bind:this={dialogEl}
	class="journal-dialog"
	class:is-wide={modal?.kind === 'post-image'}
	class:is-guide={modal?.kind === 'formula-help'}
	class:is-dragging-sheet={sheetState.dragging}
	class:is-dismiss-ready={sheetState.willDismiss}
	style:transform={sheetState.dragging ? `translate3d(0, ${sheetState.offsetY}px, 0)` : undefined}
	aria-labelledby="journal-dialog-title"
	onclose={handleClose}
	onclick={handleBackdropClick}
>
	<div class="sheet-handle-bar" aria-hidden="true"><span class="sheet-handle"></span></div>
	<header class="dialog-head">
		<h2 id="journal-dialog-title">{modal?.title ?? ''}</h2>
		<button type="button" class="btn btn-icon btn-subtle" aria-label="Close" onclick={handleClose}>
			<Icon name="x" size={18} />
		</button>
	</header>

	<div class="dialog-body" bind:this={bodyEl}>
		{#if modal?.kind === 'records'}
			{#each modal.entries as entry, i (i)}
				{@const meta = entryMeta(entry, modal.metric)}
				<article class="observation-card">
					<strong>{entry.title}</strong>
					{#if meta}<small>{meta}</small>{/if}
					{#if entry.text}<p>{entry.text}</p>{/if}
					{#if entry.media?.length}
						{#each entry.media as item, mi (mi)}
							{@const src = mediaSrc(item.path)}
							{@const alt = item.alt || item.type}
							{#if item.type === 'image'}
								<img {src} {alt} />
							{:else if item.type === 'audio'}
								<audio controls preload="metadata" {src} aria-label={alt}></audio>
							{:else}
								<video controls playsinline preload="metadata" {src} aria-label={alt}>
									<track kind="captions" />
								</video>
							{/if}
						{/each}
					{/if}
				</article>
			{/each}
		{:else if modal?.kind === 'post-image'}
			<img
				class="post-img"
				src={modal.imageUrl}
				width="1600"
				height="900"
				alt="Weekly hypothesis and daily measurements"
			/>
			<a class="btn btn-primary download-link" href={modal.imageUrl} download={modal.downloadName}>
				<Icon name="download" size={18} />
				<span>Download PNG</span>
			</a>
		{:else if modal?.kind === 'copy-fallback'}
			<textarea
				class="copy-area"
				aria-labelledby="journal-dialog-title"
				readonly
				rows={modal.text.length > 100 ? 9 : 2}
				value={modal.text}
			></textarea>
		{:else if modal?.kind === 'formula-help'}
			<div class="formula-help-banner">
				<div class="formula-help-banner-text">
					<strong>Write universal metric formulas</strong>
					<p>
						Combine streams, filter records, and aggregate by day or across the full week. Need help writing one? Copy full instructions and your live source list for an AI agent.
					</p>
				</div>
				<button type="button" class="btn btn-sm btn-primary" onclick={modal.onCopyForAgent}>
					<Icon name="copy" size={16} />
					<span>Copy for agent</span>
				</button>
			</div>

			{#if modal.sources.length > 0}
				<section class="help-card">
					<h3>Your available sources</h3>
					<div class="help-source-pills">
						{#each modal.sources as src (src.key)}
							<span class="help-source-pill">
								<span>{src.name}</span>
								<code>"{src.key}"</code>
							</span>
						{/each}
					</div>
				</section>
			{/if}

			<section class="help-card">
				<h3>Examples</h3>
				<div class="help-examples">
					{#each FORMULA_EXAMPLES as ex (ex.label)}
						<div class="help-example">
							<div class="help-example-head">
								<strong>{ex.label}</strong>
								<span class="pill">{ex.scope}</span>
							</div>
							<code class="help-code-block">{ex.formula}</code>
							<p>{ex.note}</p>
						</div>
					{/each}
				</div>
			</section>

			{#each FORMULA_REFERENCE_GROUPS as group (group.title)}
				<section class="help-card">
					<h3>{group.title}</h3>
					<dl class="help-ref-list">
						{#each group.entries as entry (entry.syntax)}
							<div class="help-ref-item">
								<dt><code>{entry.syntax}</code></dt>
								<dd>{entry.description}</dd>
							</div>
						{/each}
					</dl>
				</section>
			{/each}
		{/if}
	</div>
</dialog>

<style>
	.journal-dialog {
		width: min(34rem, calc(100vw - 32px));
		max-height: calc(100dvh - 48px);
		padding: 24px 28px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-surface);
		color: var(--text-primary);
		font-variant-numeric: tabular-nums;
	}

	.journal-dialog.is-wide {
		width: min(64rem, 120dvh, calc(100vw - 32px));
	}

	.journal-dialog.is-guide {
		width: min(44rem, calc(100vw - 32px));
	}

	.journal-dialog:modal {
		display: flex;
		flex-direction: column;
		gap: 20px;
		animation: m3-dialog-in var(--motion-spatial-default);
	}

	.journal-dialog.is-dragging-sheet {
		animation: none;
		user-select: none;
		-webkit-user-select: none;
	}

	.journal-dialog::backdrop {
		background: var(--bg-scrim);
	}

	.sheet-handle-bar {
		display: none;
		justify-content: center;
		padding: 8px 0 4px;
		touch-action: none;
		cursor: grab;
	}

	.sheet-handle {
		width: 32px;
		height: 4px;
		border-radius: var(--radius-pill);
		background: var(--border-default);
		transition:
			width var(--motion-spatial-fast),
			background-color var(--motion-effect-fast);
	}

	.journal-dialog.is-dragging-sheet .sheet-handle {
		width: 44px;
		background: var(--text-muted);
	}

	.journal-dialog.is-dismiss-ready .sheet-handle {
		width: 52px;
		background: var(--accent);
	}

	@keyframes m3-dialog-in {
		from {
			opacity: 0;
			transform: translate3d(0, 20px, 0) scale(0.96);
		}
		to {
			opacity: 1;
			transform: translate3d(0, 0, 0) scale(1);
		}
	}

	@media (max-width: 767px) {
		.journal-dialog {
			width: 100vw;
			max-width: 100vw;
			max-height: min(86dvh, calc(100dvh - 48px - var(--safe-top)));
			margin: auto 0 0 0;
			padding: 8px 24px calc(24px + var(--safe-bottom));
			border-radius: var(--radius-xl) var(--radius-xl) 0 0;
		}

		.journal-dialog.is-wide,
		.journal-dialog.is-guide {
			width: 100vw;
		}

		.sheet-handle-bar {
			display: flex;
		}
	}

	.dialog-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
	}

	.dialog-head h2 {
		margin: 0;
		font-size: clamp(1.125rem, 3.5vw, 1.375rem);
		font-weight: 570;
		letter-spacing: -0.02em;
		line-height: 1.25;
	}

	.dialog-body {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 6px;
		margin: -6px;
		overflow: auto;
		overscroll-behavior: contain;
	}

	.observation-card {
		padding: 20px 22px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
		user-select: text;
	}

	.observation-card strong {
		display: block;
		font-size: 1.0625rem;
		font-weight: 570;
	}

	.observation-card small {
		display: block;
		margin-top: 2px;
		font-size: 0.875rem;
		color: var(--text-muted);
	}

	.observation-card p {
		margin: 12px 0 0;
		white-space: pre-wrap;
		color: var(--text-secondary);
		line-height: 1.55;
	}

	.observation-card :is(img, audio, video) {
		display: block;
		margin-top: 12px;
		width: 100%;
		max-height: 50dvh;
		object-fit: contain;
		border-radius: 12px;
	}

	.post-img {
		width: 100%;
		height: auto;
		max-height: 70dvh;
		object-fit: contain;
		border-radius: 16px;
		background: #fff;
	}

	.download-link {
		align-self: flex-end;
		text-decoration: none;
	}

	.copy-area {
		width: 100%;
		padding: 12px;
		border: 0;
		border-radius: 16px;
		background: var(--bg-input);
		color: var(--text-primary);
		font: inherit;
		resize: vertical;
	}

	.copy-area:focus,
	.copy-area:focus-visible {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.formula-help-banner {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 14px 18px;
		padding: 18px 20px;
		border-radius: var(--radius-lg);
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.formula-help-banner-text {
		flex: 1 1 16rem;
		min-width: 0;
	}

	.formula-help-banner-text strong {
		display: block;
		font-size: 1rem;
		font-weight: 600;
	}

	.formula-help-banner-text p {
		margin: 4px 0 0;
		font-size: 0.875rem;
		line-height: 1.45;
		opacity: 0.88;
	}

	.help-card {
		padding: 18px 20px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
		display: flex;
		flex-direction: column;
		gap: 12px;
		user-select: text;
	}

	.help-card h3 {
		margin: 0;
		font-size: 0.9375rem;
		font-weight: 620;
		color: var(--text-primary);
		letter-spacing: -0.01em;
	}

	.help-source-pills {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.help-source-pill {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		min-height: var(--btn-h-xs);
		padding: 4px 12px;
		border-radius: var(--radius-pill);
		background: var(--bg-surface);
		color: var(--text-primary);
		font-size: 0.8125rem;
		font-weight: 540;
	}

	.help-source-pill code {
		font-family: var(--font-mono);
		font-size: 0.78rem;
		color: var(--text-secondary);
	}

	.help-examples {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr));
		gap: 10px;
	}

	.help-example {
		padding: 12px 14px;
		border-radius: var(--radius-md);
		background: var(--bg-surface);
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.help-example-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}

	.help-example-head strong {
		font-size: 0.875rem;
		font-weight: 600;
	}

	.help-code-block {
		display: block;
		padding: 6px 10px;
		border-radius: var(--radius-sm);
		background: var(--bg-card);
		color: var(--md-sys-color-primary);
		font-family: var(--font-mono);
		font-size: 0.78rem;
		line-height: 1.4;
		word-break: break-word;
	}

	.help-example p {
		margin: 0;
		font-size: 0.8125rem;
		line-height: 1.45;
		color: var(--text-secondary);
	}

	.help-ref-list {
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.help-ref-item {
		display: flex;
		flex-direction: column;
		gap: 3px;
		padding: 10px 12px;
		border-radius: var(--radius-md);
		background: var(--bg-surface);
	}

	.help-ref-item dt {
		margin: 0;
	}

	.help-ref-item dt code {
		font-family: var(--font-mono);
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--text-primary);
		word-break: break-word;
	}

	.help-ref-item dd {
		margin: 0;
		font-size: 0.84rem;
		line-height: 1.45;
		color: var(--text-secondary);
	}
</style>
