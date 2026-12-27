<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import {
		extractFromClipboard,
		extractFromDataTransfer,
		extractFromFiles,
		hasDroppableContent,
		type DropPayload,
		type DropProgress
	} from '../drop/ingest';
	import Icon from './Icon.svelte';
	import Progress from './Progress.svelte';

	interface Props {
		/**
		 * Visual presentation:
		 * - `surface`: GitHub blankslate / repo upload card (ideal for empty states or standalone drop panels)
		 * - `bar`: compact GitHub attachment strip (ideal under lists or editors)
		 * - `overlay`: wraps arbitrary children and reveals a GitHub dashed overlay on drag (optionally with an attached bottom bar via `showBar`)
		 */
		variant?: 'surface' | 'bar' | 'overlay';
		/** Attach a compact GitHub-style footer bar beneath `overlay` children (e.g. Markdown editor box). */
		showBar?: boolean;
		/** Match the lower corners when `variant="bar"` is attached beneath content. */
		attached?: 'none' | 'bottom';
		/** Primary heading text (used by `surface`). */
		title?: string;
		/** Secondary helper copy shown before the browse link. */
		hint?: string;
		/** Message displayed while dragging droppable content over the zone. */
		dropLabel?: string;
		/** Label for the file picker link-button. */
		browseLabel?: string;
		/** Leading icon name. */
		icon?: 'upload' | 'paperclip';
		/** Optional HTML `accept` attribute for the file picker (omit to accept anything). */
		accept?: string;
		/** Allow selecting/dropping multiple files at once. */
		multiple?: boolean;
		/** Show the file-picker link-button. */
		allowBrowse?: boolean;
		/** Disable dropping, pasting, and browsing. */
		disabled?: boolean;
		/** External busy state (e.g., while uploading or creating items). */
		busy?: boolean;
		/** Optional structured progress readout. */
		progress?: DropProgress | null;
		/** Intercept clipboard paste events inside this zone. */
		enablePaste?: boolean;
		/** When `enablePaste` is true, only intercept pasted files so plain-text paste works natively. */
		pasteFilesOnly?: boolean;
		/** Ignore text drags that originated inside this same container (e.g., dragging text inside CodeMirror). */
		ignoreInternalTextDrag?: boolean;
		/** Accessible label for the drop region. */
		ariaLabel?: string;
		/** Called with normalized files, text, or URLs. */
		ondrop: (payload: DropPayload) => void | Promise<void>;
		/** Optional slot content: wrapped UI for `overlay`, or extra actions (e.g. Create button) for `surface`. */
		children?: Snippet;
	}

	let {
		variant = 'surface',
		showBar = false,
		attached = 'none',
		title = '',
		hint = 'Drop here, or',
		dropLabel = 'Drop to add',
		browseLabel = 'browse',
		icon = 'upload',
		accept,
		multiple = true,
		allowBrowse = true,
		disabled = false,
		busy = false,
		progress = null,
		enablePaste = false,
		pasteFilesOnly = true,
		ignoreInternalTextDrag = false,
		ariaLabel,
		ondrop,
		children
	}: Props = $props();

	let fileInputEl: HTMLInputElement | undefined = $state();
	let dragDepth = $state(0);
	let internalDrag = $state(false);
	let extracting = $state(false);
	let errorMsg = $state('');

	let isDisabled = $derived(disabled || busy || extracting);
	let isDragging = $derived(dragDepth > 0 && !disabled);
	let isBusy = $derived(busy || extracting);
	let progressPct = $derived(
		progress ? Math.max(4, Math.min(100, Math.round(progress.fraction * 100))) : 0
	);

	function resetDrag() {
		dragDepth = 0;
		internalDrag = false;
	}

	function shouldAcceptDrag(dt: DataTransfer | null): boolean {
		if (disabled || !hasDroppableContent(dt)) return false;
		if (ignoreInternalTextDrag && internalDrag && !dt?.types.includes('Files')) {
			return false;
		}
		return true;
	}

	function handleDragStart() {
		if (ignoreInternalTextDrag) {
			internalDrag = true;
		}
	}

	function handleDragEnd() {
		resetDrag();
	}

	function handleDragEnter(e: DragEvent) {
		if (!shouldAcceptDrag(e.dataTransfer)) return;
		e.preventDefault();
		dragDepth += 1;
	}

	function handleDragOver(e: DragEvent) {
		if (!shouldAcceptDrag(e.dataTransfer)) return;
		e.preventDefault();
		if (e.dataTransfer) {
			e.dataTransfer.dropEffect = 'copy';
		}
	}

	function handleDragLeave(e: DragEvent) {
		if (!shouldAcceptDrag(e.dataTransfer) && dragDepth === 0) return;
		dragDepth = Math.max(0, dragDepth - 1);
	}

	async function ingest(extract: () => Promise<DropPayload | null>) {
		if (isDisabled) return;
		extracting = true;
		errorMsg = '';
		try {
			const payload = await extract();
			// The extraction lock prevents another import, not this import's delivery.
			if (payload?.entries.length && !disabled && !busy) await ondrop(payload);
		} catch (error) {
			errorMsg = error instanceof Error ? error.message : 'Couldn’t read dropped content.';
		} finally {
			extracting = false;
		}
	}

	async function handleDrop(e: DragEvent) {
		const acceptEvent = shouldAcceptDrag(e.dataTransfer);
		resetDrag();
		if (!acceptEvent) return;

		e.preventDefault();
		e.stopPropagation();

		await ingest(() => extractFromDataTransfer(e.dataTransfer));
	}

	async function handleFileChange(e: Event) {
		const input = e.currentTarget as HTMLInputElement;
		const files = input.files;
		if (!files || files.length === 0 || isDisabled) {
			input.value = '';
			return;
		}
		const snapshot = Array.from(files);
		input.value = '';

		await ingest(() => extractFromFiles(snapshot));
	}

	async function handlePaste(e: ClipboardEvent) {
		if (!enablePaste || isDisabled || !e.clipboardData) return;
		const data = e.clipboardData;
		const hasFiles = data.files.length > 0 || Array.from(data.items).some((item) => item.kind === 'file');
		if (pasteFilesOnly ? !hasFiles : !hasFiles && !hasDroppableContent(data)) return;
		// Cancel the native paste before asynchronous file reads begin.
		e.preventDefault();
		e.stopPropagation();
		await ingest(() => extractFromClipboard(data, { filesOnly: pasteFilesOnly }));
	}

	export function openFilePicker() {
		if (isDisabled || !allowBrowse) return;
		fileInputEl?.click();
	}

	onMount(() => {
		const onGlobalReset = () => resetDrag();
		window.addEventListener('blur', onGlobalReset);
		window.addEventListener('drop', onGlobalReset);
		window.addEventListener('dragend', onGlobalReset);
		return () => {
			window.removeEventListener('blur', onGlobalReset);
			window.removeEventListener('drop', onGlobalReset);
			window.removeEventListener('dragend', onGlobalReset);
		};
	});
</script>

{#if allowBrowse && !disabled}
	<input
		bind:this={fileInputEl}
		class="dz-file-input"
		type="file"
		{accept}
		{multiple}
		tabindex="-1"
		aria-hidden="true"
		onchange={handleFileChange}
	/>
{/if}

{#if variant === 'overlay'}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="dz-wrap"
		class:dz-frame={showBar}
		class:is-dragging={isDragging}
		aria-busy={isBusy}
		aria-label={ariaLabel}
		ondragstart={handleDragStart}
		ondragend={handleDragEnd}
		ondragenter={handleDragEnter}
		ondragover={handleDragOver}
		ondragleave={handleDragLeave}
		ondrop={handleDrop}
		onpaste={handlePaste}
	>
		{@render children?.()}

		{#if showBar && !disabled}
			<div class="dz-bar is-attached-bottom" class:is-dragging={isDragging} class:is-disabled={isDisabled}>
				<span class="dz-icon">
					<Icon name={icon} size={13} />
				</span>
				{#if isBusy}
					<span class="dz-bar-text">{progress?.label || 'Processing…'}</span>
					{#if progress}
						<Progress value={progressPct} />
					{/if}
				{:else}
					<span class="dz-bar-text">
						{hint}{#if allowBrowse}{' '}<button type="button" class="dz-link" disabled={isDisabled} onclick={openFilePicker}>{browseLabel}</button>{/if}
					</span>
				{/if}
			</div>
		{/if}

		{#if isDragging}
			<div class="dz-overlay" aria-hidden="true">
				<Icon name={icon} size={22} />
				<span>{dropLabel}</span>
			</div>
		{/if}
	</div>
{:else if variant === 'bar'}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="dz-bar"
		class:is-attached-bottom={attached === 'bottom'}
		class:is-dragging={isDragging}
		class:is-disabled={disabled}
		aria-busy={isBusy}
		aria-label={ariaLabel}
		ondragenter={handleDragEnter}
		ondragover={handleDragOver}
		ondragleave={handleDragLeave}
		ondrop={handleDrop}
		onpaste={handlePaste}
	>
		<span class="dz-icon">
			<Icon name={icon} size={13} />
		</span>
		{#if isBusy}
			<span class="dz-bar-text">{progress?.label || 'Processing…'}</span>
			{#if progress}
				<Progress value={progressPct} />
			{/if}
		{:else if isDragging}
			<span class="dz-bar-text">{dropLabel}</span>
		{:else}
			<span class="dz-bar-text">
				{hint}{#if allowBrowse && !disabled}{' '}<button type="button" class="dz-link" disabled={isDisabled} onclick={openFilePicker}>{browseLabel}</button>{/if}
			</span>
		{/if}
	</div>
{:else}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div
		class="dz-surface"
		class:is-dragging={isDragging}
		class:is-disabled={disabled}
		aria-busy={isBusy}
		aria-label={ariaLabel}
		ondragenter={handleDragEnter}
		ondragover={handleDragOver}
		ondragleave={handleDragLeave}
		ondrop={handleDrop}
		onpaste={handlePaste}
	>
		{#if isBusy}
			<span class="dz-title">{progress?.label || 'Processing…'}</span>
			{#if progress}
				<Progress value={progressPct} />
			{/if}
		{:else if isDragging}
			<span class="dz-title">{dropLabel}</span>
			<span class="dz-hint">Release to add</span>
		{:else}
			<span class="dz-icon dz-icon-lg" aria-hidden="true">
				<Icon name={icon} size={28} />
			</span>
			{#if title}
				<span class="dz-title">{title}</span>
			{/if}
			{#if !disabled && hint}
				<span class="dz-hint">
					{hint}{#if allowBrowse}{' '}<button type="button" class="dz-link" disabled={isDisabled} onclick={openFilePicker}>{browseLabel}</button>{/if}
				</span>
			{/if}
			{#if children}
				<div class="dz-actions">
					{@render children()}
				</div>
			{/if}
		{/if}
	</div>
{/if}

{#if errorMsg}<p class="notice-error" role="alert">{errorMsg}</p>{/if}

<style>
	.dz-frame {
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-input);
		overflow: hidden;
	}
	.dz-frame:has(:global(.osl-cm-wrap:focus-within)) {
		outline: var(--focus-ring-width) solid var(--focus-ring);
		outline-offset: var(--focus-ring-inset-offset);
	}
	.dz-frame.is-dragging {
		outline: 2px dashed var(--accent);
		outline-offset: -2px;
	}
</style>
