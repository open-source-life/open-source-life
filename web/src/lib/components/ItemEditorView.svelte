<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { commandKey, consumeKey, popoverKeyboard } from '../keyboard';
	import type { AuthoredItem, FieldDefinition, StreamDefinition } from '../api/types';
	import { createOperationId } from '../api/client';
	import {
		allowedStatusTransitions,
		editableFields,
		extractItemTitle,
		getBehavior,
		hasBehavior,
		hasCapability,
		PROTECTED_METADATA_KEYS
	} from '../registry/stream';
	import { statusTone } from '../registry/structured';
	import { appStore } from '../state/store.svelte';
	import type { DropPayload, DropProgress } from '../drop/ingest';
	import CodeMirrorEditor from './CodeMirrorEditor.svelte';
	import ConfirmSheet from './ConfirmSheet.svelte';
	import DatePicker from './DatePicker.svelte';
	import DropZone from './DropZone.svelte';
	import Icon from './Icon.svelte';
	import PanelActions from './PanelActions.svelte';
	import Chip from './Chip.svelte';
	import Select from './Select.svelte';
	import Switch from './Switch.svelte';

	interface Props {
		item: AuthoredItem;
		def: StreamDefinition | undefined;
		onSaved: (updated: AuthoredItem) => void;
		onCancel: () => void;
		onDeleted: () => void;
	}

	let { item: source, def, onSaved, onCancel, onDeleted }: Props = $props();
	// A draft and any in-flight attachments belong to the item that opened
	// this editor, even if the sidebar navigates before an operation finishes.
	const item = untrack(() => source);
	let editorEl: HTMLDivElement | undefined = $state();
	let actionsEl: HTMLDivElement | undefined = $state();
	let titleInputEl: HTMLInputElement | undefined = $state();

	onMount(() => {
		if (!definitionAvailable || !titleInputEl) return;
		const val = titleInputEl.value.trim();
		if (!val || /^untitled\b/i.test(val)) {
			titleInputEl.focus({ preventScroll: true });
			titleInputEl.select();
		}
	});

	let definitionAvailable = $derived(
		Boolean(def && def.id === item.stream_id && (!item.definition_revision || def.revision === item.definition_revision))
	);
	let fieldsList = $derived(editableFields(def));
	let titleField = $derived(
		fieldsList.find((field) => field.path === (def?.display?.title_field || 'title') && field.type === 'string')
	);
	let otherFields = $derived(fieldsList.filter((field) => field !== titleField));
	let hasDoc = $derived(hasBehavior(def, 'document'));
	let statusBehavior = $derived(getBehavior(def, 'status'));
	let canDelete = $derived(definitionAvailable && hasCapability(def, 'delete'));
	let hasDirtyDraft = $derived(Boolean(appStore.drafts[item.id]?.dirty));

	// Restore any existing unsaved draft for this item, otherwise initialize from canonical fields + body
	const initialSnap = untrack(() => {
		const draft = appStore.drafts[item.id];
		return {
			fields: draft ? { ...draft.fields } : { ...item.fields },
			body: draft ? draft.body : item.body || ''
		};
	});
	let fields = $state<Record<string, unknown>>(initialSnap.fields);
	let body = $state<string>(initialSnap.body);
	let arrayInputs = $state<Record<string, string>>({});

	// Save / Delete state with stable idempotent op ID per pending attempt
	let saving = $state(false);
	let pendingOpId = $state<string | null>(null);
	let saveError = $state<string | null>(null);
	let confirmDeleteOpen = $state(false);
	let deleting = $state(false);
	let exitSheet: ConfirmSheet | undefined = $state();

	// Universal drag-and-drop / paste ingestion into Markdown body
	let editorRef: { insertText: (snippet: string) => void } | undefined = $state();
	let ingestingDrop = $state(false);
	let dropProgress = $state<DropProgress | null>(null);
	let saveDisabled = $derived(saving || deleting || ingestingDrop || confirmDeleteOpen || !definitionAvailable);

	function isEditableKey(path: string): boolean {
		return !PROTECTED_METADATA_KEYS.has(path);
	}

	function fieldLabel(field: FieldDefinition): string {
		const suffix =
			field.type === 'array'
				? ' (comma-separated)'
				: (field.type === 'number' || field.type === 'integer') && field.unit
					? ` (${field.unit})`
					: '';
		return `${field.label}${suffix}${field.required ? ' *' : ''}`;
	}

	function markDirty() {
		pendingOpId = null;
		appStore.setDraft({
			itemId: item.id,
			streamId: item.stream_id,
			baseRevision: item.revision,
			fields: { ...fields },
			body,
			dirty: true
		});
	}

	function setField(path: string, val: unknown) {
		if (!isEditableKey(path)) return;
		fields = { ...fields, [path]: val };
		markDirty();
	}

	async function handleEditorDrop(payload: DropPayload) {
		if (!definitionAvailable || ingestingDrop) return;
		ingestingDrop = true;
		dropProgress = null;
		try {
			const res = await appStore.ingestDropToMarkdown(payload, {
				onProgress: (p) => {
					dropProgress = p;
				}
			});
			if (res.markdown) {
				if (editorRef) {
					editorRef.insertText(res.markdown);
				} else {
					const sep = body.length > 0 && !body.endsWith('\n') ? '\n\n' : '';
					body = `${body}${sep}${res.markdown}`;
					markDirty();
				}
				// Fill empty or default "Untitled …" title when a single entry is dropped
				if (titleField && payload.entries.length === 1) {
					const curTitle = String(fields[titleField.path] ?? '').trim();
					if (!curTitle || /^untitled\b/i.test(curTitle)) {
						setField(titleField.path, payload.entries[0].title);
					}
				}
			}
		} finally {
			ingestingDrop = false;
			dropProgress = null;
		}
	}

	async function handleSave(): Promise<boolean> {
		if (saveDisabled) return false;
		saveError = null;

		const cleanFields = Object.fromEntries(Object.entries(fields).filter(([k]) => isEditableKey(k)));
		const opId = pendingOpId || createOperationId();
		pendingOpId = opId;
		saving = true;

		try {
			const res = await appStore.submitOperation({
				id: opId,
				kind: 'item.update',
				item_id: item.id,
				base_revision: item.revision,
				payload: { fields: cleanFields, body }
			});

			if (res.item) {
				pendingOpId = null;
				appStore.clearDraft(item.id);
				onSaved(res.item);
				return true;
			}
			return false;
		} catch (err) {
			saveError = appStore.describeError(err);
			return false;
		} finally {
			saving = false;
		}
	}

	async function handleConfirmDelete() {
		if (deleting || !definitionAvailable) return;
		deleting = true;
		saveError = null;
		try {
			await appStore.submitOperation({
				kind: 'item.delete',
				item_id: item.id,
				base_revision: item.revision,
				payload: { confirmed: true }
			});
			appStore.clearDraft(item.id);
			onDeleted();
		} catch (err) {
			saveError = appStore.describeError(err);
		} finally {
			deleting = false;
		}
	}

	function discardDraft() {
		fields = { ...item.fields };
		body = item.body || '';
		arrayInputs = {};
		pendingOpId = null;
		saveError = null;
		appStore.clearDraft(item.id);
		appStore.notify('Draft discarded');
	}

	function handleKeydown(e: KeyboardEvent) {
		if (commandKey(e, 's')) {
			const active = document.activeElement;
			if (active !== document.body && !editorEl?.contains(active) && !actionsEl?.contains(active)) return;
			consumeKey(e);
			if (!e.repeat) void handleSave();
		}
	}
</script>

<svelte:window onkeydown={handleKeydown} />

<div class="editor-view" bind:this={editorEl}>
	<PanelActions>
		<div class="ed-bar" bind:this={actionsEl}>
			{#if hasDirtyDraft && !saving}
				<span class="pill pill-warning" role="status" title="Unsaved changes">Unsaved</span>
			{/if}
			<div class="ed-actions">
				<button type="button" class="btn btn-pill" onclick={() => exitSheet?.requestExit(onCancel)}>Cancel</button>
				<button
					type="button"
					class="btn btn-primary btn-pill"
					aria-keyshortcuts="Meta+s Control+s" title="Save (⌘S / Ctrl+S)"
					disabled={saveDisabled}
					onclick={handleSave}
				>
					{saving ? 'Saving…' : 'Save'}
				</button>
				{#if hasDirtyDraft}
					<button
						type="button"
						class="btn btn-icon btn-sm"
						aria-label="Discard draft"
						title="Discard draft"
						onclick={discardDraft}
					>
						<Icon name="rotate-ccw" size={15} />
					</button>
				{/if}
				{#if canDelete}
					<button
						type="button"
						class="btn btn-icon btn-sm ed-delete-btn"
						class:is-active={confirmDeleteOpen}
						aria-label="Delete"
						title="Delete"
						onclick={() => (confirmDeleteOpen = !confirmDeleteOpen)}
					>
						<Icon name="trash" size={15} />
					</button>
				{/if}
			</div>
		</div>
	</PanelActions>

	{#if confirmDeleteOpen}
		<div class="notice notice-danger notice-stack" role="alertdialog" aria-label="Confirm deletion"
			use:popoverKeyboard={{ dismiss: () => confirmDeleteOpen = false, trigger: () => actionsEl?.querySelector<HTMLButtonElement>('[aria-label="Delete"]') ?? undefined }}>
			<p>Delete this item?</p>
			<div class="notice-actions">
				<button type="button" class="btn btn-sm btn-pill" onclick={() => (confirmDeleteOpen = false)}>Cancel</button>
				<button type="button" class="btn btn-sm btn-pill btn-danger" disabled={deleting} onclick={handleConfirmDelete}>
					{deleting ? 'Deleting…' : 'Delete'}
				</button>
			</div>
		</div>
	{/if}

	{#if !definitionAvailable}
		<div class="notice-warn">Read-only version.</div>
	{/if}

	{#if saveError}
		<div class="notice-error" role="alert">
			<span>{saveError}</span>
		</div>
	{/if}

	<fieldset class="ed-fieldset" disabled={!definitionAvailable}>
		{#if titleField}
			<input
				bind:this={titleInputEl}
				class="input ed-title"
				type="text"
				aria-label={titleField.label}
				title={String(fields[titleField.path] ?? '')}
				placeholder="Untitled"
				required={titleField.required}
				value={String(fields[titleField.path] ?? '')}
				oninput={(e) => setField(titleField.path, e.currentTarget.value)}
			/>
		{:else}
			<h3 class="ed-heading">{extractItemTitle(item, def)}</h3>
		{/if}

		{#if otherFields.length > 0}
			<div class="ed-fields-card">
		{#each otherFields as field (field.path)}
			{@const fieldId = `field-${field.path}`}
			{#if statusBehavior && field.path === statusBehavior.field}
				{@const currentSt = String(fields[field.path] ?? '')}
				{@const stTone = statusTone(currentSt)}
				{@const nextAllowed = allowedStatusTransitions(def, currentSt)}
				<div class="form-field">
					<span class="field-label">{field.label}</span>
					<div class="ed-row">
						<Chip label={currentSt || 'Unset'} tone={stTone === 'neutral' ? undefined : stTone} />
						{#if nextAllowed.length > 0}
							<span class="ed-arrow" aria-hidden="true">→</span>
							{#each nextAllowed as targetSt}
								<Chip label={targetSt} size="small" onclick={() => setField(field.path, targetSt)} />
							{/each}
						{/if}
					</div>
				</div>
			{:else if field.type === 'boolean'}
				<Switch
					checked={Boolean(fields[field.path])}
					label={field.label}
					onchange={(next) => setField(field.path, next)}
					class="check-row"
				/>
			{:else}
				<div class="form-field">
					<label class="field-label" for={fieldId}>{fieldLabel(field)}</label>
					{#if field.enum?.length}
						<Select
							label={fieldLabel(field)}
							value={String(fields[field.path] ?? '')}
							options={field.enum.map((option) => ({ value: option, label: option }))}
							onchange={(next) => setField(field.path, next)}
						/>
					{:else if field.type === 'array'}
						<input
							id={fieldId}
							type="text"
							class="input"
							value={arrayInputs[field.path] ??
								(Array.isArray(fields[field.path]) ? (fields[field.path] as string[]).join(', ') : '')}
							oninput={(e) => {
								const raw = e.currentTarget.value;
								arrayInputs = { ...arrayInputs, [field.path]: raw };
								setField(
									field.path,
									raw
										.split(',')
										.map((s) => s.trim())
										.filter(Boolean)
								);
							}}
						/>
					{:else if field.type === 'number' || field.type === 'integer'}
						<input
							id={fieldId}
							type="number"
							step={field.type === 'integer' ? '1' : 'any'}
							class="input tabular"
							value={fields[field.path] != null ? String(fields[field.path]) : ''}
							oninput={(e) => {
								const v = e.currentTarget.value.trim();
								setField(field.path, v === '' ? null : Number(v));
							}}
						/>
					{:else if field.type === 'date'}
						<DatePicker
							id={fieldId}
							value={String(fields[field.path] ?? '')}
							ariaLabel={field.label}
							clearable={!field.required}
							disabled={!definitionAvailable}
							onchange={(v) => setField(field.path, v)}
						/>
					{:else}
						<input
							id={fieldId}
							type="text"
							class="input"
							required={field.required}
							value={String(fields[field.path] ?? '')}
							oninput={(e) => setField(field.path, e.currentTarget.value)}
						/>
					{/if}
				</div>
			{/if}
		{/each}
			</div>
		{/if}
	</fieldset>

	{#if hasDoc}
		<div class="form-field ed-doc">
			<DropZone
				variant="overlay"
				showBar={true}
				enablePaste={true}
				ignoreInternalTextDrag={true}
				icon="paperclip"
				hint="Drop, paste, or"
				browseLabel="browse"
				dropLabel="Drop to insert"
				disabled={!definitionAvailable}
				busy={ingestingDrop}
				progress={dropProgress}
				ariaLabel="Attach or drop files into Markdown body"
				ondrop={handleEditorDrop}
			>
				<CodeMirrorEditor
					bind:this={editorRef}
					value={body}
					placeholder="Write in Markdown…"
					readonly={!definitionAvailable}
					onchange={(next) => {
						if (next === body) return;
						body = next;
						markDirty();
					}}
				/>
			</DropZone>
		</div>
	{/if}
</div>

<ConfirmSheet
	bind:this={exitSheet}
	guardId="item-editor"
	active={true}
	title={item.stream_id === 'notes' ? 'Exit note editor?' : 'Exit editor?'}
	message={hasDirtyDraft ? 'You have unsaved changes. Leave editing with your draft kept?' : 'Leave editing mode?'}
	confirmLabel={hasDirtyDraft ? 'Exit without saving' : 'Exit editing'}
	dirty={hasDirtyDraft}
/>

<style>
	.editor-view {
		display: flex;
		flex-direction: column;
		gap: 12px;
		min-width: 0;
	}
	.ed-bar {
		container: editor-actions / inline-size;
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 4px;
	}
	.ed-bar .pill {
		margin-right: auto;
	}
	.ed-actions {
		display: flex;
		align-items: center;
		gap: 4px;
	}
	.ed-delete-btn {
		color: var(--text-muted);
	}
	.ed-delete-btn:hover,
	.ed-delete-btn.is-active {
		background: var(--tone-danger-bg);
		color: var(--tone-danger-on-container);
	}
	@container editor-actions (max-width: 300px) {
		.ed-actions > .btn {
			padding-inline: 8px;
			min-width: 56px;
		}
	}
	@container editor-actions (max-width: 248px) {
		.ed-actions > .btn {
			padding-inline: 6px;
			min-width: 48px;
		}
		.ed-bar .pill {
			padding-inline: 4px;
			font-size: 11px;
		}
	}
	@container editor-actions (max-width: 223px) {
		.ed-bar .pill {
			padding: 0;
			width: 8px;
			height: 8px;
			min-height: 0;
			font-size: 0;
			background: var(--tone-warning);
		}
	}
	.ed-fieldset {
		border: 0;
		margin: 0;
		padding: 0;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 12px;
	}
	.ed-title {
		height: auto;
		min-height: var(--control-h);
		padding: 12px 16px;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
		font-size: 20px;
		font-weight: 600;
		line-height: 1.3;
	}
	.ed-heading {
		margin: 0;
		padding: 4px 4px 0;
		font-size: 20px;
		font-weight: 600;
		line-height: 1.3;
		overflow-wrap: anywhere;
	}
	.ed-fields-card {
		display: flex;
		flex-direction: column;
		min-width: 0;
		background: var(--bg-card);
		border-radius: var(--radius-lg);
		overflow: hidden;
	}
	.ed-fields-card > .form-field,
	.ed-fields-card > :global(.check-row) {
		padding: 10px 16px;
	}
	.ed-fields-card > :global(.check-row) {
		min-height: 56px;
	}
	.ed-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
	.ed-row :global(button.chip) {
		min-height: 40px;
	}
	.ed-arrow {
		color: var(--text-faint);
	}
	.ed-doc :global(.dz-frame) {
		border: 0;
		box-shadow: none;
	}
	.ed-doc :global(.osl-cm-wrap) {
		border-radius: 0;
	}
	.ed-doc :global(.osl-cm-wrap:focus-within) {
		outline: none;
	}
	.ed-doc :global(.dz-bar.is-attached-bottom) {
		border-radius: 0 0 calc(var(--radius-lg) - 1px) calc(var(--radius-lg) - 1px);
		padding-block: 0;
		min-height: 48px;
	}
	.ed-doc :global(.dz-link) {
		display: inline-block;
		margin-block: 0;
		min-height: 48px;
	}
</style>
