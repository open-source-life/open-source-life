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
	import { parseISODate, shiftISODate } from '../registry/formatting';
	import {
		formatCompactDuration,
		formatTimeOfDay,
		localDateKey,
		parseTimeOnDate,
		TIME_STREAM_ID
	} from '../time-tracking';
	import { appStore } from '../state/store.svelte';
	import type { DropPayload, DropProgress } from '../drop/ingest';
	import CodeMirrorEditor from './CodeMirrorEditor.svelte';
	import ConfirmSheet from './ConfirmSheet.svelte';
	import DatePicker from './DatePicker.svelte';
	import DropZone from './DropZone.svelte';
	import Icon from './Icon.svelte';
	import PanelActions from './PanelActions.svelte';
	import ProjectPicker from './ProjectPicker.svelte';
	import Chip from './Chip.svelte';
	import Select from './Select.svelte';
	import Switch from './Switch.svelte';
	import TimePicker from './TimePicker.svelte';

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

	const localTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

	onMount(() => {
		if (projectField && appStore.bootstrap && !appStore.timeTracker.loaded && !appStore.timeTracker.loading) {
			void appStore.timeTracker.init();
		}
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
	let startDatetimeField = $derived(
		otherFields.find((f) => f.type === 'datetime' && (f.time_role === 'start' || f.path === 'start_time'))
	);
	let endDatetimeField = $derived(
		startDatetimeField
			? otherFields.find((f) => f !== startDatetimeField && f.type === 'datetime' && (f.time_role === 'end' || f.path === 'end_time'))
			: undefined
	);
	let projectField = $derived(
		item.stream_id === TIME_STREAM_ID ? otherFields.find((f) => f.path === 'project' && f.type === 'string') : undefined
	);
	let projectColorField = $derived(
		projectField ? otherFields.find((f) => f.path === 'project_color' && f.type === 'string') : undefined
	);
	let hasDoc = $derived(hasBehavior(def, 'document'));
	let statusBehavior = $derived(getBehavior(def, 'status'));
	let canDelete = $derived(definitionAvailable && hasCapability(def, 'delete'));
	let hasDirtyDraft = $derived(Boolean(appStore.drafts[item.id]?.dirty));
	let showSeparateEndDate = $state(false);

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

	function setFields(patch: Record<string, unknown>) {
		const next = { ...fields };
		let changed = false;
		for (const [k, v] of Object.entries(patch)) {
			if (!isEditableKey(k)) continue;
			next[k] = v;
			changed = true;
		}
		if (!changed) return;
		fields = next;
		markDirty();
	}

	function parseDatetimeMs(raw: unknown): number | null {
		if (typeof raw !== 'string' || !raw.trim()) return null;
		const ms = Date.parse(raw);
		return Number.isFinite(ms) ? ms : null;
	}

	function dayDiffBetween(startDay: string, endDay: string): number {
		const a = parseISODate(startDay);
		const b = parseISODate(endDay);
		if (!a || !b) return 0;
		const aMs = Date.UTC(a.year, a.month - 1, a.day);
		const bMs = Date.UTC(b.year, b.month - 1, b.day);
		return Math.round((bMs - aMs) / 86_400_000);
	}

	function updateStandaloneDate(field: FieldDefinition, nextDate: string) {
		if (!nextDate) {
			setField(field.path, null);
			return;
		}
		const existingMs = parseDatetimeMs(fields[field.path]);
		const timeText = existingMs !== null ? formatTimeOfDay(existingMs) : formatTimeOfDay(Date.now());
		const parsed = parseTimeOnDate(nextDate, timeText);
		if (parsed) setField(field.path, parsed.toISOString());
	}

	function updateStandaloneTime(field: FieldDefinition, nextTime: string) {
		if (!nextTime) {
			setField(field.path, null);
			return;
		}
		const existingMs = parseDatetimeMs(fields[field.path]);
		const dateText = existingMs !== null ? localDateKey(existingMs) : localDateKey(Date.now());
		const parsed = parseTimeOnDate(dateText, nextTime);
		if (parsed) setField(field.path, parsed.toISOString());
	}

	function updateScheduleDay(startField: FieldDefinition, endField: FieldDefinition, nextDay: string) {
		const startMs = parseDatetimeMs(fields[startField.path]);
		const endMs = parseDatetimeMs(fields[endField.path]);
		if (!nextDay) {
			const patch: Record<string, unknown> = { [startField.path]: null };
			if (!endField.required) patch[endField.path] = null;
			setFields(patch);
			return;
		}
		const startTime = startMs !== null ? formatTimeOfDay(startMs) : formatTimeOfDay(Date.now());
		const nextStart = parseTimeOnDate(nextDay, startTime);
		if (!nextStart) return;
		const patch: Record<string, unknown> = { [startField.path]: nextStart.toISOString() };
		if (endMs !== null) {
			const oldStartDay = startMs !== null ? localDateKey(startMs) : nextDay;
			const oldEndDay = localDateKey(endMs);
			const spanDays = dayDiffBetween(oldStartDay, oldEndDay);
			const targetEndDay = spanDays > 0 ? shiftISODate(nextDay, spanDays) : nextDay;
			const nextEnd = parseTimeOnDate(targetEndDay, formatTimeOfDay(endMs));
			if (nextEnd) patch[endField.path] = nextEnd.toISOString();
		}
		setFields(patch);
	}

	function updateScheduleStartTime(startField: FieldDefinition, fallbackDay: string, nextTime: string) {
		if (!nextTime) {
			setField(startField.path, null);
			return;
		}
		const parsed = parseTimeOnDate(fallbackDay, nextTime);
		if (parsed) setField(startField.path, parsed.toISOString());
	}

	function updateScheduleEndTime(endField: FieldDefinition, targetDay: string, nextTime: string) {
		if (!nextTime) {
			showSeparateEndDate = false;
			setField(endField.path, null);
			return;
		}
		const parsed = parseTimeOnDate(targetDay, nextTime);
		if (parsed) setField(endField.path, parsed.toISOString());
	}

	function updateScheduleEndDay(endField: FieldDefinition, fallbackTime: string, nextDay: string) {
		if (!nextDay) {
			showSeparateEndDate = false;
			setField(endField.path, null);
			return;
		}
		const existingMs = parseDatetimeMs(fields[endField.path]);
		const timeText = existingMs !== null ? formatTimeOfDay(existingMs) : fallbackTime;
		const parsed = parseTimeOnDate(nextDay, timeText);
		if (parsed) setField(endField.path, parsed.toISOString());
	}

	function moveScheduleEndToNextDay(endField: FieldDefinition, startDay: string, endTime: string) {
		const nextDay = shiftISODate(startDay, 1);
		const parsed = parseTimeOnDate(nextDay, endTime);
		if (parsed) {
			showSeparateEndDate = true;
			setField(endField.path, parsed.toISOString());
		}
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
		showSeparateEndDate = false;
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
			{#if endDatetimeField && field === endDatetimeField}
				<!-- Rendered inside paired schedule block -->
			{:else if projectColorField && field === projectColorField}
				<!-- Rendered inside ProjectPicker -->
			{:else if startDatetimeField && endDatetimeField && field === startDatetimeField}
				{@const startMs = parseDatetimeMs(fields[startDatetimeField.path])}
				{@const endMs = parseDatetimeMs(fields[endDatetimeField.path])}
				{@const startDay = startMs !== null ? localDateKey(startMs) : localDateKey(Date.now())}
				{@const endDay = endMs !== null ? localDateKey(endMs) : startDay}
				{@const startTime = startMs !== null ? formatTimeOfDay(startMs) : ''}
				{@const endTime = endMs !== null ? formatTimeOfDay(endMs) : ''}
				{@const isInvalidRange = startMs !== null && endMs !== null && endMs < startMs}
				{@const daySpan = startMs !== null && endMs !== null ? dayDiffBetween(startDay, endDay) : 0}
				{@const hasSeparateEndDay = showSeparateEndDate || (endMs !== null && endDay !== startDay)}
				<div class="ed-schedule">
					<div class="ed-schedule-head">
						<span class="field-label">Time</span>
						{#if isInvalidRange}
							<span class="pill pill-danger tabular">End before start</span>
						{:else if startMs !== null && endMs !== null}
							<span class="ed-dur-pill tabular">
								{formatCompactDuration(endMs - startMs)}
								{#if daySpan > 0}
									<span class="ed-day-span">+{daySpan}d</span>
								{/if}
							</span>
						{:else if startMs !== null}
							<span class="ed-dur-pill is-running">
								{item.stream_id === TIME_STREAM_ID ? 'Running' : 'Open'}
							</span>
						{/if}
					</div>

					<div class="form-field">
						<label class="field-label" for={`${fieldId}-day`}>Day</label>
						<DatePicker
							id={`${fieldId}-day`}
							value={startMs !== null ? startDay : ''}
							ariaLabel="Day"
							timezone={localTimezone}
							clearable={!startDatetimeField.required}
							disabled={!definitionAvailable}
							onchange={(nextDay) => updateScheduleDay(startDatetimeField, endDatetimeField, nextDay)}
						/>
					</div>

					<div class="ed-time-pair">
						<div class="form-field">
							<label class="field-label" for={fieldId}>{fieldLabel(startDatetimeField)}</label>
							<TimePicker
								id={fieldId}
								value={startTime}
								ariaLabel={startDatetimeField.label}
								placeholder="Start time"
								clearable={!startDatetimeField.required}
								disabled={!definitionAvailable}
								onchange={(nextTime) => updateScheduleStartTime(startDatetimeField, startDay, nextTime)}
							/>
						</div>
						<div class="form-field">
							<label class="field-label" for={`field-${endDatetimeField.path}`}>{fieldLabel(endDatetimeField)}</label>
							<TimePicker
								id={`field-${endDatetimeField.path}`}
								value={endTime}
								align="right"
								ariaLabel={endDatetimeField.label}
								placeholder={item.stream_id === TIME_STREAM_ID ? 'Running' : 'End time'}
								clearable={!endDatetimeField.required}
								disabled={!definitionAvailable}
								onchange={(nextTime) => updateScheduleEndTime(endDatetimeField, endMs !== null ? endDay : startDay, nextTime)}
							/>
						</div>
					</div>

					{#if hasSeparateEndDay}
						<div class="form-field">
							<label class="field-label" for={`field-${endDatetimeField.path}-day`}>End day</label>
							<DatePicker
								id={`field-${endDatetimeField.path}-day`}
								value={endMs !== null ? endDay : ''}
								ariaLabel="End day"
								timezone={localTimezone}
								clearable={!endDatetimeField.required}
								disabled={!definitionAvailable}
								onchange={(nextDay) =>
									updateScheduleEndDay(endDatetimeField, endTime || startTime || formatTimeOfDay(Date.now()), nextDay)}
							/>
						</div>
					{/if}

					{#if isInvalidRange}
						<div class="ed-range-fix">
							<Chip
								label="Move end to next day (+1d)"
								size="small"
								onclick={() => moveScheduleEndToNextDay(endDatetimeField, startDay, endTime)}
							/>
						</div>
					{/if}
				</div>
			{:else if projectField && field === projectField}
				<div class="form-field">
					<span class="field-label">{fieldLabel(field)}</span>
					<div class="ed-project-wrap">
						<ProjectPicker
							project={String(fields[projectField.path] ?? '')}
							projectColor={String(fields[projectColorField?.path ?? 'project_color'] ?? '')}
							projects={appStore.timeTracker.projects}
							disabled={!definitionAvailable}
							onProjectChange={(name, color) =>
								setFields({
									[projectField.path]: name,
									...(projectColorField ? { [projectColorField.path]: color } : {})
								})}
							onCreateProject={async (proj) => {
								await appStore.timeTracker.saveProject(proj);
							}}
						/>
					</div>
				</div>
			{:else if statusBehavior && field.path === statusBehavior.field}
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
							timezone={localTimezone}
							clearable={!field.required}
							disabled={!definitionAvailable}
							onchange={(v) => setField(field.path, v)}
						/>
					{:else if field.type === 'datetime'}
						{@const dtMs = parseDatetimeMs(fields[field.path])}
						<div class="ed-datetime-row">
							<DatePicker
								id={fieldId}
								value={dtMs !== null ? localDateKey(dtMs) : ''}
								ariaLabel={`${field.label} date`}
								timezone={localTimezone}
								clearable={!field.required}
								disabled={!definitionAvailable}
								onchange={(v) => updateStandaloneDate(field, v)}
							/>
							<TimePicker
								value={dtMs !== null ? formatTimeOfDay(dtMs) : ''}
								align="right"
								ariaLabel={`${field.label} time`}
								clearable={!field.required}
								disabled={!definitionAvailable}
								onchange={(v) => updateStandaloneTime(field, v)}
							/>
						</div>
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
		min-height: var(--btn-h-md);
		padding: 14px 18px;
		border-radius: var(--radius-xl);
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
		gap: 14px;
		padding: 16px;
		min-width: 0;
		background: var(--bg-card);
		border-radius: var(--radius-xl);
	}
	.ed-fields-card > :global(.check-row) {
		min-height: 44px;
	}
	.ed-schedule {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 14px;
		border-radius: var(--radius-lg);
		background: var(--bg-subtle);
	}
	.ed-schedule-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
	}
	.ed-dur-pill {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		height: 26px;
		padding: 0 10px;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 12px;
		font-weight: 600;
		white-space: nowrap;
	}
	.ed-dur-pill.is-running {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}
	.ed-day-span {
		opacity: 0.78;
		font-weight: 500;
	}
	.ed-time-pair {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 10px;
	}
	.ed-datetime-row {
		display: grid;
		grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr);
		gap: 8px;
	}
	.ed-range-fix {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}
	.ed-project-wrap {
		display: flex;
		align-items: center;
	}
	@media (max-width: 340px) {
		.ed-time-pair,
		.ed-datetime-row {
			grid-template-columns: 1fr;
		}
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
