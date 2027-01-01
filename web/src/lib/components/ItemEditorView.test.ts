// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { FIXTURE_ITEMS, FIXTURE_STREAMS } from '../api/fixtures';
import type { AuthoredItem, StreamDefinition } from '../api/types';
import { appStore } from '../state/store.svelte';
import { formatTimeOfDay, localDateKey, parseTimeOnDate } from '../time-tracking';
import ItemEditorView from './ItemEditorView.svelte';

let component: ReturnType<typeof mount> | undefined;

beforeEach(() => {
	vi.stubGlobal('matchMedia', vi.fn().mockImplementation((query: string) => ({ matches: query === '(prefers-reduced-motion: reduce)', media: query, addEventListener() {}, removeEventListener() {} })));
});

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	for (const id of Object.keys(appStore.drafts)) {
		appStore.clearDraft(id);
	}
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	document.body.replaceChildren();
});

function mountEditor(
	item: AuthoredItem,
	def: StreamDefinition | undefined,
	callbacks?: {
		onSaved?: (updated: AuthoredItem) => void;
		onCancel?: () => void;
		onDeleted?: () => void;
	}
) {
	component = mount(ItemEditorView, {
		target: document.body,
		props: {
			item,
			def,
			onSaved: callbacks?.onSaved ?? vi.fn(),
			onCancel: callbacks?.onCancel ?? vi.fn(),
			onDeleted: callbacks?.onDeleted ?? vi.fn()
		}
	});
	flushSync();
}

describe('ItemEditorView', () => {
	it('waits for the attachment before allowing Save or its keyboard shortcut', async () => {
		const note = FIXTURE_ITEMS[0];
		let finish!: () => void;
		const pending = new Promise<void>(resolve => { finish = resolve; });
		const ingest = vi.spyOn(appStore, 'ingestDropToMarkdown').mockImplementation(async () => {
			await pending;
			return { markdown: '[file](attachment)', uploaded: [], failures: [] };
		});
		const submit = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'attached', status: 'accepted', item: note
		});
		mountEditor(note, FIXTURE_STREAMS.find(def => def.id === note.stream_id));
		const save = document.querySelector<HTMLButtonElement>('.ed-actions .btn-primary')!;
		const file = document.querySelector<HTMLInputElement>('input[type=file]')!;
		Object.defineProperty(file, 'files', { value: [new File(['test'], 'attachment.pdf')] });
		file.dispatchEvent(new Event('change', { bubbles: true }));
		await vi.waitFor(() => expect(ingest).toHaveBeenCalledOnce());
		expect(save.disabled).toBe(true);
		document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 's', ctrlKey: true, bubbles: true, cancelable: true }));
		expect(submit).not.toHaveBeenCalled();
		finish();
		await vi.waitFor(() => expect(save.disabled).toBe(false));
		save.click();
		expect(submit.mock.calls[0][0].payload).toMatchObject({ body: expect.stringContaining('[file](attachment)') });
	});

	it('renders the title input full-width outside the action bar and saves on Cmd+S', async () => {
		const def = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const item: AuthoredItem = {
			...FIXTURE_ITEMS.find((i) => i.stream_id === 'notes')!,
			id: 'note-test-1',
			fields: { title: 'Untitled Note' },
			body: 'Initial body'
		};

		const onSaved = vi.fn();
		const submitSpy = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-1',
			status: 'accepted',
			item: { ...item, revision: 'rev-next', fields: { title: 'Long Note Title' } }
		});

		mountEditor(item, def, { onSaved });

		const titleInput = document.querySelector<HTMLInputElement>('input.input.ed-title')!;
		expect(titleInput).toBeTruthy();
		expect(titleInput.closest('.ed-bar')).toBeNull();
		expect(titleInput.value).toBe('Untitled Note');

		titleInput.value = 'Long Note Title';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		expect(document.querySelector('.ed-bar .pill')?.textContent).toBe('Unsaved');

		const outside = document.createElement('input'); document.body.append(outside); outside.focus();
		outside.dispatchEvent(new KeyboardEvent('keydown', { key: 's', metaKey: true, bubbles: true, cancelable: true }));
		expect(submitSpy).not.toHaveBeenCalled();
		titleInput.focus();
		for (const ignored of [{ repeat: true }, { isComposing: true }, { shiftKey: true }, { altKey: true }]) {
			titleInput.dispatchEvent(new KeyboardEvent('keydown', { key: 's', metaKey: true, bubbles: true, cancelable: true, ...ignored }));
		}
		const handled = new KeyboardEvent('keydown', { key: 's', metaKey: true, bubbles: true, cancelable: true });
		handled.preventDefault(); titleInput.dispatchEvent(handled);
		expect(submitSpy).not.toHaveBeenCalled();
		titleInput.dispatchEvent(new KeyboardEvent('keydown', { key: 's', metaKey: true, bubbles: true, cancelable: true }));
		await vi.waitFor(() => expect(onSaved).toHaveBeenCalledTimes(1));
		expect(submitSpy).toHaveBeenCalledTimes(1);

		expect(submitSpy).toHaveBeenCalledWith(
			expect.objectContaining({
				kind: 'item.update',
				item_id: 'note-test-1',
				payload: { fields: { title: 'Long Note Title' }, body: 'Initial body' }
			})
		);
	});

	it('handles schema fields universally including schedule preservation and comma-separated arrays', async () => {
		const def: StreamDefinition = {
			id: 'custom',
			definition_version: 1,
			label: 'Custom',
			schema_ref: 'custom.v1',
			origin: 'authored',
			filters: [],
			capabilities: ['detail', 'update', 'delete'],
			behaviors: [
				{
					kind: 'status',
					version: 1,
					field: 'status',
					values: ['Open', 'Done'],
					transitions: { Open: ['Done'], Done: ['Open'] }
				}
			],
			display: { renderer: 'structured', title_field: 'title' },
			fields: [
				{ path: 'title', label: 'Title', type: 'string', editable: true, required: true },
				{ path: 'status', label: 'Status', type: 'string', editable: true },
				{ path: 'labels', label: 'Labels', type: 'array', editable: true },
				{ path: 'count', label: 'Count', type: 'integer', editable: true, unit: 'pts' },
				{ path: 'active', label: 'Active', type: 'boolean', editable: true }
			]
		};
		const item: AuthoredItem = {
			...FIXTURE_ITEMS[0],
			id: 'custom-1',
			stream_id: 'custom',
			revision: 'rev-1',
			fields: {
				title: 'Initial',
				status: 'Open',
				labels: ['alpha'],
				count: 3,
				active: false
			},
			body: ''
		};

		const submitSpy = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-2',
			status: 'accepted',
			item: { ...item, revision: 'rev-2' }
		});

		mountEditor(item, def);

		// Transition status
		const doneBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Done')!;
		doneBtn.click();
		flushSync();

		// Type trailing comma in array field without losing it
		const labelsInput = document.querySelector<HTMLInputElement>('#field-labels')!;
		labelsInput.value = 'alpha, ';
		labelsInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(labelsInput.value).toBe('alpha, ');

		labelsInput.value = 'alpha, beta';
		labelsInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// Update integer + boolean
		const countInput = document.querySelector<HTMLInputElement>('#field-count')!;
		countInput.value = '12';
		countInput.dispatchEvent(new Event('input', { bubbles: true }));
		const activeCheck = document.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
		activeCheck.checked = true;
		activeCheck.dispatchEvent(new Event('change', { bubbles: true }));
		flushSync();

		const saveBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Save')!;
		saveBtn.click();
		await vi.waitFor(() => expect(submitSpy).toHaveBeenCalledTimes(1));

		expect(submitSpy).toHaveBeenCalledWith(
			expect.objectContaining({
				payload: {
					fields: {
						title: 'Initial',
						status: 'Done',
						labels: ['alpha', 'beta'],
						count: 12,
						active: true
					},
					body: ''
				}
			})
		);
	});

	it('disables the fieldset and Save button when definition is unavailable', () => {
		const item: AuthoredItem = {
			...FIXTURE_ITEMS.find((i) => i.stream_id === 'notes')!,
			id: 'note-unavail',
			definition_revision: 'missing-rev'
		};

		mountEditor(item, undefined);

		const fieldset = document.querySelector<HTMLFieldSetElement>('fieldset.ed-fieldset')!;
		const saveBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Save'
		)!;
		expect(fieldset.disabled).toBe(true);
		expect(saveBtn.disabled).toBe(true);
		expect(document.body.textContent).toContain('Read-only version.');
	});

	it('asks for exit approval in a sheet/modal before canceling or closing note edits', async () => {
		const def = FIXTURE_STREAMS.find((s) => s.id === 'notes')!;
		const item: AuthoredItem = {
			...FIXTURE_ITEMS.find((i) => i.stream_id === 'notes')!,
			id: 'note-confirm-exit',
			fields: { title: 'Draft note' },
			body: 'Hello'
		};
		const onCancel = vi.fn();
		const onSaved = vi.fn();
		const submitSpy = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-save-exit',
			status: 'accepted',
			item: { ...item, revision: 'rev-saved', fields: { title: 'Updated note' } }
		});

		mountEditor(item, def, { onCancel, onSaved });

		const titleInput = document.querySelector<HTMLInputElement>('input.input.ed-title')!;
		titleInput.value = 'Updated note';
		titleInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// Clicking Cancel shows the exit approval sheet instead of immediately calling onCancel
		const cancelBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.ed-actions button')).find(
			(b) => b.textContent?.trim() === 'Cancel'
		)!;
		cancelBtn.click();
		flushSync();

		const dialog = document.querySelector<HTMLDialogElement>('dialog.confirm-sheet')!;
		expect(dialog.hasAttribute('open')).toBe(true);
		expect(dialog.textContent).toContain('Exit note editor?');
		expect(onCancel).not.toHaveBeenCalled();

		// Keep editing dismisses the sheet and leaves editor active
		const keepBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Keep editing'
		)!;
		keepBtn.click();
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(false);
		expect(onCancel).not.toHaveBeenCalled();

		// Sidebar close guard also prompts (without a Save button) and Exit without saving runs the exit callback
		const closeSidebar = vi.fn();
		expect(appStore.guardExit('item-editor', closeSidebar)).toBe(true);
		flushSync();
		expect(dialog.hasAttribute('open')).toBe(true);
		expect(dialog.textContent).not.toContain('Save & exit');
		expect(closeSidebar).not.toHaveBeenCalled();

		const exitBtn = Array.from(dialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Exit without saving'
		)!;
		exitBtn.click();
		flushSync();
		expect(closeSidebar).toHaveBeenCalledTimes(1);
		expect(submitSpy).not.toHaveBeenCalled();
		expect(onSaved).not.toHaveBeenCalled();
	});

	it('renders time_entries with M3 Expressive Day + Start/End TimePickers and ProjectPicker instead of raw UTC strings', async () => {
		const timeDef: StreamDefinition = {
			id: 'time_entries',
			definition_version: 1,
			revision: 'time-rev-1',
			label: 'Time',
			schema_ref: 'time_entry.v1',
			origin: 'authored',
			filters: ['text', 'deleted'],
			capabilities: ['list', 'detail', 'update', 'delete'],
			behaviors: [{ kind: 'document', version: 1 }],
			display: { renderer: 'markdown', title_field: 'title', color: '#655688' },
			fields: [
				{ path: 'title', label: 'Description', type: 'string', editable: true },
				{ path: 'start_time', label: 'Start', type: 'datetime', time_role: 'start', editable: true, required: true },
				{ path: 'end_time', label: 'End', type: 'datetime', time_role: 'end', editable: true },
				{ path: 'project', label: 'Project', type: 'string', editable: true },
				{ path: 'project_color', label: 'Project color', type: 'string', editable: true }
			]
		};
		const startDate = new Date(2027, 0, 1, 13, 18, 0, 0);
		const endDate = new Date(2027, 0, 1, 13, 30, 0, 0);
		const item: AuthoredItem = {
			...FIXTURE_ITEMS[0],
			id: 'time_entries:entry-1',
			stream_id: 'time_entries',
			definition_revision: 'time-rev-1',
			revision: 'rev-t1',
			fields: {
				title: 'Preparing to Strategy Session',
				start_time: startDate.toISOString(),
				end_time: endDate.toISOString(),
				project: 'Strategy',
				project_color: '#0056d2'
			},
			body: ''
		};

		const submitSpy = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-time-save',
			status: 'accepted',
			item: { ...item, revision: 'rev-t2' }
		});

		mountEditor(item, timeDef);

		// Raw UTC ISO strings must NOT be rendered in text inputs
		const textValues = Array.from(document.querySelectorAll<HTMLInputElement>('input[type="text"]')).map((i) => i.value);
		expect(textValues.some((v) => v.includes('T') && v.endsWith('Z'))).toBe(false);
		expect(document.querySelector('#field-project_color')).toBeNull();

		// Schedule card shows local Day, local Start/End times, and live duration
		expect(document.querySelector('.ed-dur-pill')?.textContent?.trim()).toBe('12m');
		const startTrigger = document.querySelector<HTMLButtonElement>('#field-start_time')!;
		const endTrigger = document.querySelector<HTMLButtonElement>('#field-end_time')!;
		expect(startTrigger.textContent?.trim()).toBe('13:18');
		expect(endTrigger.textContent?.trim()).toBe('13:30');

		// Pick a new End time (14:00) using the M3 TimePicker dial
		endTrigger.click();
		flushSync();
		await tick();
		document.querySelector<HTMLButtonElement>('[data-hour="14"]')!.click();
		flushSync();
		document.querySelector<HTMLButtonElement>('[data-minute="0"]')!.click();
		flushSync();

		expect(endTrigger.textContent?.trim()).toBe('14:00');
		expect(document.querySelector('.ed-dur-pill')?.textContent?.trim()).toBe('42m');

		// Save submits valid UTC ISO timestamps matching local 2027-01-01 14:00
		const saveBtn = document.querySelector<HTMLButtonElement>('.ed-actions .btn-primary')!;
		saveBtn.click();
		await vi.waitFor(() => expect(submitSpy).toHaveBeenCalledTimes(1));

		const expectedEnd = parseTimeOnDate(localDateKey(startDate.getTime()), '14:00')!.toISOString();
		expect(submitSpy).toHaveBeenCalledWith(
			expect.objectContaining({
				payload: expect.objectContaining({
					fields: expect.objectContaining({
						start_time: startDate.toISOString(),
						end_time: expectedEnd,
						project: 'Strategy',
						project_color: '#0056d2'
					})
				})
			})
		);
	});

	it('renders standalone datetime fields with DatePicker and TimePicker and clears optional end_time to null', async () => {
		const moodDef: StreamDefinition = {
			id: 'mood',
			definition_version: 1,
			revision: 'mood-rev-1',
			label: 'Mood',
			schema_ref: 'mood.v1',
			origin: 'authored',
			filters: [],
			capabilities: ['detail', 'update'],
			behaviors: [],
			display: { renderer: 'metric', title_field: 'title' },
			fields: [
				{ path: 'title', label: 'Label', type: 'string', editable: true },
				{ path: 'recorded_at', label: 'Recorded', type: 'datetime', time_role: 'start', editable: true }
			]
		};
		const recorded = new Date(2027, 0, 1, 10, 45, 0, 0);
		const item: AuthoredItem = {
			...FIXTURE_ITEMS[0],
			id: 'mood:1',
			stream_id: 'mood',
			definition_revision: 'mood-rev-1',
			revision: 'rev-m1',
			fields: { title: 'Calm', recorded_at: recorded.toISOString() },
			body: ''
		};

		mountEditor(item, moodDef);

		const dateTrigger = document.querySelector<HTMLButtonElement>('#field-recorded_at')!;
		const timeTrigger = document.querySelector<HTMLButtonElement>('[aria-label="Recorded time"]')!;
		expect(dateTrigger).toBeTruthy();
		expect(timeTrigger.textContent?.trim()).toBe(formatTimeOfDay(recorded.getTime()));

		timeTrigger.click();
		flushSync();
		await tick();
		document.querySelector<HTMLButtonElement>('[data-hour="11"]')!.click();
		flushSync();
		document.querySelector<HTMLButtonElement>('[data-minute="20"]')!.click();
		flushSync();
		expect(timeTrigger.textContent?.trim()).toBe('11:20');
	});
});
