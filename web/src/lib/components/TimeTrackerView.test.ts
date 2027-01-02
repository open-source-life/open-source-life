// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import type { AuthoredItem, OperationResult, StreamDefinition } from '../api/types';
import { appStore } from '../state/store.svelte';
import { TIME_STREAM_ID } from '../time-tracking';
import TimeTrackerView from './TimeTrackerView.svelte';
import TimerBar from './TimerBar.svelte';
import Toolbar from './Toolbar.svelte';

const TIME_STREAM_DEF: StreamDefinition = {
	id: TIME_STREAM_ID,
	definition_version: 1,
	revision: 'time-def-v1',
	label: 'Time',
	schema_ref: 'time_entry.v1',
	origin: 'authored',
	fields: [
		{ path: 'title', label: 'Description', type: 'string', editable: true },
		{ path: 'start_time', label: 'Start', type: 'datetime', editable: true, required: true },
		{ path: 'end_time', label: 'End', type: 'datetime', editable: true },
		{ path: 'project', label: 'Project', type: 'string', editable: true },
		{ path: 'project_color', label: 'Project color', type: 'string', editable: true }
	],
	filters: ['text', 'deleted'],
	capabilities: ['list', 'detail', 'history', 'search', 'create', 'update', 'delete', 'export'],
	behaviors: [{ kind: 'document', version: 1 }],
	display: { renderer: 'markdown', title_field: 'title', color: '#8957e5' }
};

let mounted: ReturnType<typeof mount>[] = [];
let storedItems: AuthoredItem[] = [];

function makeItem(id: string, fields: Record<string, unknown>, body = ''): AuthoredItem {
	return {
		id,
		stream_id: TIME_STREAM_ID,
		definition_version: 1,
		definition_revision: 'time-def-v1',
		revision: `rev-${id}-1`,
		fields,
		body,
		created_at: String(fields.start_time || new Date().toISOString()),
		updated_at: String(fields.end_time || fields.start_time || new Date().toISOString()),
		deleted: false,
		sync_status: 'synced',
		source_owned: false,
		protected: false
	};
}

beforeEach(() => {
	storedItems = [
		makeItem('past-1', {
			title: 'Design review',
			start_time: new Date(Date.now() - 2 * 3_600_000).toISOString(),
			end_time: new Date(Date.now() - 3_600_000).toISOString(),
			project: 'open-source-life',
			project_color: '#0b57d0'
		})
	];

	vi.stubGlobal(
		'matchMedia',
		vi.fn().mockImplementation((query: string) => ({
			matches: query === '(prefers-reduced-motion: reduce)',
			media: query,
			addEventListener() {},
			removeEventListener() {}
		}))
	);

	appStore.streams = [...FIXTURE_STREAMS, TIME_STREAM_DEF];
	appStore.registryVersion = FIXTURE_BOOTSTRAP.registry_version;
	appStore.bootstrap = {
		...FIXTURE_BOOTSTRAP,
		owner: true,
		capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, edit: true }
	};
	appStore.timeTracker.entries = [];
	appStore.timeTracker.savedProjects = [];
	appStore.timeTracker.loaded = false;

	vi.spyOn(appStore.api, 'getBootstrap').mockResolvedValue({
		...FIXTURE_BOOTSTRAP,
		owner: true,
		capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, edit: true }
	});
	vi.spyOn(appStore.api, 'getStreams').mockResolvedValue({
		registry_version: FIXTURE_BOOTSTRAP.registry_version,
		streams: [...FIXTURE_STREAMS, TIME_STREAM_DEF]
	});

	vi.spyOn(appStore.api, 'getCollectionItems').mockImplementation(async (streamId) => {
		if (streamId === TIME_STREAM_ID) {
			return { items: storedItems.filter((i) => !i.deleted), next_cursor: null };
		}
		return { items: [], next_cursor: null };
	});

	vi.spyOn(appStore.api, 'getPreferences').mockResolvedValue({
		time_projects: {
			revision: 'proj-rev-1',
			value: { projects: [{ name: 'open-source-life', color: '#0b57d0' }] }
		}
	});

	let revCounter = 1;
	vi.spyOn(appStore.api, 'timer').mockImplementation(async (action, cmd) => {
		const items: AuthoredItem[] = [];
		storedItems = storedItems.map(item => {
			if (item.fields.end_time || (action === 'stop' && cmd.id !== item.id)) return item;
			if (action === 'stop' && cmd.revision && cmd.revision !== item.revision) {
				throw new Error('Timer changed');
			}
			const nextFields: Record<string, unknown> = {
				...item.fields,
				end_time: cmd.end_time ?? cmd.start_time
			};
			if (action === 'stop' && cmd.title?.trim()) {
				nextFields.title = cmd.title.trim();
			}
			if (action === 'stop' && cmd.project?.trim()) {
				nextFields.project = cmd.project.trim();
			}
			if (action === 'stop' && cmd.project_color?.trim()) {
				nextFields.project_color = cmd.project_color.trim();
			}
			const stopped = { ...item, revision: `rev-timer-${++revCounter}`, fields: nextFields };
			items.push(stopped);
			return stopped;
		});
		if (action === 'start') {
			const started = makeItem(
				cmd.id!,
				{
					title: cmd.title ?? '',
					project: cmd.project ?? '',
					project_color: cmd.project_color ?? '',
					start_time: cmd.start_time ?? new Date().toISOString(),
					end_time: null
				},
				cmd.body ?? ''
			);
			started.revision = `rev-timer-${++revCounter}`;
			storedItems.unshift(started);
			items.push(started);
		}
		return {items, today_completed_seconds: 0};
	});

	vi.spyOn(appStore.api, 'applyOperation').mockImplementation(async (op): Promise<OperationResult> => {
		if (op.kind === 'item.create') {
			const created = makeItem(
				op.item_id,
				(op.payload.fields as Record<string, unknown>) || {},
				String(op.payload.body || '')
			);
			created.revision = op.id;
			storedItems = [created, ...storedItems.filter((i) => i.id !== op.item_id)];
			return { operation_id: op.id, status: 'accepted', revision: op.id, item: created };
		}
		if (op.kind === 'item.update') {
			const existing = storedItems.find((i) => i.id === op.item_id)!;
			if (op.base_revision && op.base_revision !== existing.revision) {
				throw new Error('Item was modified; reload the latest revision before editing');
			}
			const updated: AuthoredItem = {
				...existing,
				revision: op.id,
				fields: { ...existing.fields, ...((op.payload.fields as Record<string, unknown>) || {}) },
				body: op.payload.body !== undefined ? String(op.payload.body) : existing.body
			};
			storedItems = storedItems.map((i) => (i.id === op.item_id ? updated : i));
			return { operation_id: op.id, status: 'accepted', revision: op.id, item: updated };
		}
		if (op.kind === 'item.delete') {
			storedItems = storedItems.filter((i) => i.id !== op.item_id);
			return { operation_id: op.id, status: 'accepted', revision: op.id };
		}
		return { operation_id: op.id, status: 'accepted', revision: op.id };
	});
});

afterEach(async () => {
	for (const c of mounted.splice(0)) {
		await unmount(c);
	}
	appStore.timeTracker.destroy();
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	document.body.replaceChildren();
});

describe('TimeTrackerView & TimerBar live stopwatch UX', () => {
	it('keeps stopwatch controls out of Toolbar and drives start, continue, and stop from TimerBar', async () => {
		const toolbarHost = document.createElement('div');
		const dockHost = document.createElement('div');
		const viewHost = document.createElement('div');
		document.body.append(toolbarHost, dockHost, viewHost);

		mounted.push(mount(Toolbar, { target: toolbarHost }));
		mounted.push(mount(TimerBar, { target: dockHost }));
		mounted.push(mount(TimeTrackerView, { target: viewHost }));
		flushSync();

		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));
		flushSync();

		// Topbar omits stopwatch controls; bottom TimerBar renders idle stopwatch launcher
		expect(toolbarHost.querySelector('[aria-label="Time tracker"]')).toBeNull();
		expect(toolbarHost.querySelector('[aria-label="Stop active timer"]')).toBeNull();
		expect(dockHost.querySelector('[aria-label="Time tracker"]')).toBeTruthy();
		expect(dockHost.querySelector('[aria-label="Start stopwatch"]')).toBeTruthy();
		expect(viewHost.querySelector('[aria-label="Toggle billable"]')).toBeNull();
		expect(viewHost.querySelector('[aria-label="Add tags"]')).toBeNull();

		// Clicking the clock icon in TimerBar opens the Time Tracker sidebar
		const openSidebar = vi.spyOn(appStore, 'openSidebar').mockImplementation(() => {});
		dockHost.querySelector<HTMLButtonElement>('[aria-label="Time tracker"]')!.click();
		expect(openSidebar).toHaveBeenCalledWith({ kind: 'collection', streamId: TIME_STREAM_ID });
		openSidebar.mockRestore();

		// Type a description and start timer from TimeTrackerView
		const descInput = viewHost.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		descInput.value = 'Implement Toggl sync';
		descInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		viewHost.querySelector<HTMLButtonElement>('[aria-label="Start timer"]')!.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.description).toBe('Implement Toggl sync');
			expect(appStore.timeTracker.busy).toBe(false);
		});
		flushSync();

		// Bottom TimerBar displays the live running timer pill while Toolbar remains clean
		expect(toolbarHost.querySelector('[aria-label="Stop active timer"]')).toBeNull();
		const dockStop = dockHost.querySelector<HTMLButtonElement>('[aria-label="Stop active timer"]')!;
		expect(dockStop).toBeTruthy();
		expect(dockHost.textContent).toContain('Implement Toggl sync');

		// Running timer is NOT duplicated inside the completed day list below
		const listedTitles = Array.from(viewHost.querySelectorAll('.entry-desc')).map((el) => el.textContent?.trim());
		expect(listedTitles).not.toContain('Implement Toggl sync');
		expect(listedTitles).toContain('Design review');

		// Clicking Continue on past entry auto-stops current timer and starts the continued entry!
		const continueBtn = viewHost.querySelector<HTMLButtonElement>('[aria-label="Continue Design review"]')!;
		continueBtn.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.description).toBe('Design review');
			expect(appStore.timeTracker.busy).toBe(false);
		});
		expect(appStore.timeTracker.runningEntries).toHaveLength(1);
		const stoppedPrev = appStore.timeTracker.entries.find((e) => e.description === 'Implement Toggl sync');
		expect(stoppedPrev?.endMs).not.toBeNull();

		// Stop directly from the bottom TimerBar pill!
		flushSync();
		dockHost.querySelector<HTMLButtonElement>('[aria-label="Stop active timer"]')!.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry).toBeNull();
			expect(appStore.timeTracker.busy).toBe(false);
		});
		flushSync();
		expect(dockHost.querySelector('[aria-label="Stop active timer"]')).toBeNull();

		// Launch stopwatch directly from TimerBar input + Start stopwatch button
		const dockInput = dockHost.querySelector<HTMLInputElement>('[aria-label="Stopwatch description"]')!;
		dockInput.value = 'Quick deep work';
		dockInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		dockHost.querySelector<HTMLButtonElement>('[aria-label="Start stopwatch"]')!.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.description).toBe('Quick deep work');
			expect(appStore.timeTracker.busy).toBe(false);
		});
	});

	it('creates manual entries and supports inline edit and 2-step delete', async () => {
		mounted.push(mount(TimeTrackerView, { target: document.body }));
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));
		flushSync();

		// Open Manual composer and add a completed entry
		const manualBtn = document.querySelector<HTMLButtonElement>('[aria-label="Add manual entry"]')!;
		manualBtn.click();
		flushSync();

		const manualDesc = document.querySelector<HTMLInputElement>('[aria-label="Manual entry description"]')!;
		manualDesc.value = 'Manual walk';
		manualDesc.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const addBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Add entry'
		)!;
		addBtn.click();
		await vi.waitFor(() =>
			expect(appStore.timeTracker.entries.some((e) => e.description === 'Manual walk')).toBe(true)
		);
		flushSync();

		// Open inline editor on the new entry and delete it with 2-step confirm
		const entryBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.entry-main-btn')).find(
			(b) => b.textContent?.includes('Manual walk')
		)!;
		entryBtn.click();
		flushSync();

		const editDesc = document.querySelector<HTMLInputElement>('[aria-label="Edit description"]')!;
		expect(editDesc.value).toBe('Manual walk');

		const deleteBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Delete'
		)!;
		deleteBtn.click();
		flushSync();
		expect(deleteBtn.textContent?.trim()).toBe('Confirm delete');
		deleteBtn.click();

		await vi.waitFor(() =>
			expect(appStore.timeTracker.entries.some((e) => e.description === 'Manual walk')).toBe(false)
		);
	});

	it('syncs immediately when an SSE invalidation arrives from another device', async () => {
		mounted.push(mount(TimeTrackerView, { target: document.body }));
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));

		// Simulate another device (e.g. Android phone) starting a timer on the server
		storedItems = [
			makeItem('phone-running', {
				title: 'Walking outside',
				start_time: new Date(Date.now() - 120_000).toISOString(),
				end_time: null,
				project: 'Health',
				project_color: '#146c2e'
			}),
			...storedItems
		];

		appStore.timeTracker.handleSSEInvalidation({
			kind: 'item.create',
			stream_id: TIME_STREAM_ID,
			item_id: 'phone-running',
			revision: 'rev-phone-running-1'
		});

		await vi.waitFor(() => expect(appStore.timeTracker.activeEntry?.id).toBe('phone-running'));
		flushSync();

		const descInput = document.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		expect(descInput.value).toBe('Walking outside');
	});

	it('renders Summary report breakdown and filters back to Timer on project click', async () => {
		mounted.push(mount(TimeTrackerView, { target: document.body }));
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));
		flushSync();

		const summaryTab = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Summary'
		)!;
		summaryTab.click();
		flushSync();

		expect(document.body.textContent).toContain('Total tracked');
		expect(document.body.textContent).toContain('By project');
		expect(document.body.textContent).toContain('open-source-life');
		expect(document.body.textContent).not.toContain('By tag');
		expect(document.body.textContent).not.toContain('Billable');

		// Clicking a project switches back to Timer filtered by that project
		const projectRow = document.querySelector<HTMLButtonElement>('.breakdown-row')!;
		projectRow.click();
		flushSync();
		expect(document.body.textContent).toContain('Project: open-source-life ×');
	});

	it('auto-focuses Title on open, carries TimerBar draft, and supports keyboard suggestions while idle and running', async () => {
		const dockHost = document.createElement('div');
		const viewHost = document.createElement('div');
		document.body.append(dockHost, viewHost);

		mounted.push(mount(TimerBar, { target: dockHost }));
		await appStore.timeTracker.init();
		flushSync();

		// Type draft in TimerBar and click clock icon to open TimeTrackerView
		const dockInput = dockHost.querySelector<HTMLInputElement>('[aria-label="Stopwatch description"]')!;
		dockInput.value = 'Draft task';
		dockInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		dockHost.querySelector<HTMLButtonElement>('[aria-label="Time tracker"]')!.click();
		mounted.push(mount(TimeTrackerView, { target: viewHost }));
		flushSync();

		const descInput = viewHost.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		await vi.waitFor(() => expect(document.activeElement).toBe(descInput));
		expect(descInput.value).toBe('Draft task');

		// Start an untitled timer, then trigger widget deep-link focus -> Title input receives focus
		descInput.value = '';
		descInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		await appStore.timeTracker.startTimer({ description: '' });
		flushSync();

		descInput.blur();
		expect(document.activeElement).not.toBe(descInput);
		appStore.navigatePath('/?view=collection&stream=time_entries&focus=title');
		flushSync();
		await vi.waitFor(() => expect(document.activeElement).toBe(descInput));

		// While running, pressing ArrowDown + Enter applies a recent suggestion to the running timer without creating a second entry
		const runningId = appStore.timeTracker.activeEntry!.id;
		descInput.dispatchEvent(new FocusEvent('focus'));
		flushSync();
		descInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
		flushSync();
		descInput.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.id).toBe(runningId);
			expect(appStore.timeTracker.activeEntry?.description).toBe('Design review');
			expect(appStore.timeTracker.activeEntry?.project).toBe('open-source-life');
		});
	});

	it('supports holding Stop in TimerBar to finish earlier (-5m, hold-slide-release) and custom time in TimeTrackerView', async () => {
		const dockHost = document.createElement('div');
		const viewHost = document.createElement('div');
		document.body.append(dockHost, viewHost);

		// Seed a timer started 20 minutes ago so -2m, -5m, -10m, -15m are enabled and -30m, -1h are disabled.
		const startMs = Date.now() - 20 * 60_000;
		storedItems = [
			makeItem('run-20m', {
				title: 'Writing docs',
				start_time: new Date(startMs).toISOString(),
				end_time: null,
				project: 'open-source-life',
				project_color: '#0b57d0'
			}),
			...storedItems
		];

		mounted.push(mount(TimerBar, { target: dockHost }));
		mounted.push(mount(TimeTrackerView, { target: viewHost }));
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.activeEntry?.id).toBe('run-20m'));
		flushSync();

		const dockStop = dockHost.querySelector<HTMLButtonElement>('[aria-label="Stop active timer"]')!;
		expect(dockStop).toBeTruthy();

		// Press and hold for 320ms opens the finish-earlier menu without stopping immediately.
		vi.useFakeTimers();
		dockStop.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerId: 1, clientX: 100, clientY: 100, bubbles: true }));
		await vi.advanceTimersByTimeAsync(320);
		flushSync();

		const menu = dockHost.querySelector<HTMLElement>('[role="menu"][aria-label="Finish stopwatch"]')!;
		expect(menu).toBeTruthy();
		expect(appStore.timeTracker.activeEntry?.id).toBe('run-20m');

		// Offsets beyond timer start are disabled; -5m is enabled.
		const minus5 = menu.querySelector<HTMLButtonElement>('[data-stop-option="5"]')!;
		const minus30 = menu.querySelector<HTMLButtonElement>('[data-stop-option="30"]')!;
		expect(minus5.disabled).toBe(false);
		expect(minus30.disabled).toBe(true);

		// Releasing pointer without sliding onto an option keeps the menu open and suppresses the trailing click.
		window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 1, clientX: 100, clientY: 100, bubbles: true }));
		dockStop.click();
		flushSync();
		expect(dockHost.querySelector('[aria-label="Finish stopwatch"]')).toBeTruthy();
		expect(appStore.timeTracker.activeEntry?.id).toBe('run-20m');

		// Clicking -5m finishes the stopwatch 5 minutes earlier than now.
		vi.useRealTimers();
		const beforeStopMs = Date.now();
		minus5.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry).toBeNull();
			expect(appStore.timeTracker.busy).toBe(false);
		});
		const stopped = appStore.timeTracker.entries.find((e) => e.id === 'run-20m')!;
		expect(stopped.endMs).not.toBeNull();
		const expectedEndMs = beforeStopMs - 5 * 60_000;
		expect(Math.abs(stopped.endMs! - expectedEndMs)).toBeLessThan(3000);

		// Start another timer 25 minutes ago and test hold-slide-release in one gesture.
		const start2Ms = Date.now() - 25 * 60_000;
		await appStore.timeTracker.startTimer({ description: 'Slide finish', startISO: new Date(start2Ms).toISOString() });
		flushSync();
		const dockStop2 = dockHost.querySelector<HTMLButtonElement>('[aria-label="Stop active timer"]')!;

		vi.useFakeTimers();
		dockStop2.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerId: 2, clientX: 100, clientY: 100, bubbles: true }));
		await vi.advanceTimersByTimeAsync(320);
		flushSync();
		const menu2 = dockHost.querySelector<HTMLElement>('[role="menu"][aria-label="Finish stopwatch"]')!;
		const minus10 = menu2.querySelector<HTMLButtonElement>('[data-stop-option="10"]')!;

		const origElementFromPoint = document.elementFromPoint;
		document.elementFromPoint = vi.fn(() => minus10);
		vi.useRealTimers();
		const beforeSlideMs = Date.now();
		window.dispatchEvent(new PointerEvent('pointermove', { pointerId: 2, clientX: 80, clientY: 60, bubbles: true }));
		flushSync();
		expect(minus10.classList.contains('is-drag-hover')).toBe(true);
		window.dispatchEvent(new PointerEvent('pointerup', { pointerId: 2, clientX: 80, clientY: 60, bubbles: true }));
		document.elementFromPoint = origElementFromPoint;

		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry).toBeNull();
			expect(appStore.timeTracker.busy).toBe(false);
		});
		const slideStopped = appStore.timeTracker.entries.find((e) => e.description === 'Slide finish')!;
		expect(Math.abs(slideStopped.endMs! - (beforeSlideMs - 10 * 60_000))).toBeLessThan(3000);

		// In TimeTrackerView, right-clicking Stop opens the menu, custom time uses TimePicker, and unsaved description is flushed atomically.
		const start3Ms = Date.now() - 30 * 60_000;
		await appStore.timeTracker.startTimer({ description: 'Old title', startISO: new Date(start3Ms).toISOString() });
		flushSync();

		const descInput = viewHost.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		descInput.value = 'Updated before finish';
		descInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const viewStop = viewHost.querySelector<HTMLButtonElement>('[aria-label="Stop timer"]')!;
		viewStop.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true }));
		flushSync();

		const viewMenu = viewHost.querySelector<HTMLElement>('[role="menu"][aria-label="Finish stopwatch"]')!;
		expect(viewMenu).toBeTruthy();

		const customBtn = Array.from(viewMenu.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.includes('Custom time')
		)!;
		customBtn.click();
		flushSync();

		// Clicking "Custom time…" opens the shared M3 Expressive TimePicker (dial + keyboard mode).
		const customDialog = await vi.waitFor(() => {
			const d = viewMenu.querySelector<HTMLElement>('[role="dialog"][aria-label="Custom finish time"]');
			expect(d).toBeTruthy();
			return d!;
		});
		const toggleKb = customDialog.querySelector<HTMLButtonElement>('[aria-label="Switch to keyboard input"]')!;
		toggleKb.click();
		flushSync();

		const targetFinish = new Date(Date.now() - 12 * 60_000);
		const targetH = String(targetFinish.getHours()).padStart(2, '0');
		const targetM = String(targetFinish.getMinutes()).padStart(2, '0');
		const hourInput = customDialog.querySelector<HTMLInputElement>('[aria-label="Hour"]')!;
		const minInput = customDialog.querySelector<HTMLInputElement>('[aria-label="Minute"]')!;
		hourInput.value = targetH;
		hourInput.dispatchEvent(new Event('input', { bubbles: true }));
		minInput.value = targetM;
		minInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		const doneBtn = Array.from(customDialog.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Done'
		)!;
		doneBtn.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry).toBeNull();
			expect(appStore.timeTracker.busy).toBe(false);
		});
		const customStopped = appStore.timeTracker.entries.find((e) => e.description === 'Updated before finish')!;
		expect(customStopped).toBeTruthy();
		expect(Math.abs(customStopped.endMs! - targetFinish.getTime())).toBeLessThan(65_000);
	});

	it('shows recent activity quick-launch buttons (with hold -5m / Last end) and one-tap Last end when editing timers', async () => {
		const viewHost = document.createElement('div');
		document.body.append(viewHost);

		const nowMs = Date.now();
		const sleepStart = nowMs - 6 * 3_600_000;
		const sleepEnd = nowMs - 2 * 3_600_000;
		const workStart = nowMs - 90 * 60_000;
		const workEnd = nowMs - 30 * 60_000;
		storedItems = [
			makeItem('e-work', {
				title: 'Deep work',
				start_time: new Date(workStart).toISOString(),
				end_time: new Date(workEnd).toISOString(),
				project: 'open-source-life',
				project_color: '#0b57d0'
			}),
			makeItem('e-sleep', {
				title: 'Sleep',
				start_time: new Date(sleepStart).toISOString(),
				end_time: new Date(sleepEnd).toISOString(),
				project: 'Health',
				project_color: '#036c4a'
			})
		];

		mounted.push(mount(TimeTrackerView, { target: viewHost }));
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));
		flushSync();

		// Recent activity quick-launch buttons appear right inside the timer card.
		const recentGroup = viewHost.querySelector<HTMLElement>('[aria-label="Recent activities"]')!;
		expect(recentGroup).toBeTruthy();
		const sleepChip = recentGroup.querySelector<HTMLButtonElement>('[aria-label="Start Sleep"]')!;
		expect(sleepChip).toBeTruthy();

		// Holding a recent activity chip opens the start-earlier menu with Last end and -5m.
		vi.useFakeTimers();
		sleepChip.dispatchEvent(new PointerEvent('pointerdown', { button: 0, pointerId: 3, clientX: 50, clientY: 50, bubbles: true }));
		await vi.advanceTimersByTimeAsync(320);
		flushSync();

		const startMenu = viewHost.querySelector<HTMLElement>('[role="menu"][aria-label="Start stopwatch"]')!;
		expect(startMenu).toBeTruthy();
		const minus5Btn = startMenu.querySelector<HTMLButtonElement>('[data-time-option="5"]')!;
		const lastEndOption = startMenu.querySelector<HTMLButtonElement>('[data-time-option="last-end"]')!;
		expect(minus5Btn).toBeTruthy();
		expect(lastEndOption).toBeTruthy();

		// Click -5m -> launches Sleep starting 5 minutes earlier.
		vi.useRealTimers();
		const beforeStartMs = Date.now();
		minus5Btn.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.description).toBe('Sleep');
			expect(appStore.timeTracker.busy).toBe(false);
		});
		expect(Math.abs(appStore.timeTracker.activeEntry!.startMs - (beforeStartMs - 5 * 60_000))).toBeLessThan(3000);
		flushSync();

		// Editing the current running timer exposes TimePicker + one-tap Last end (workEnd) to snap start time.
		viewHost.querySelector<HTMLButtonElement>('.timer-clock')!.click();
		flushSync();
		expect(viewHost.querySelector('.start-adjust-popover [aria-haspopup="dialog"][aria-label="Start time"]')).toBeTruthy();
		expect(viewHost.querySelector('.start-adjust-popover input[type="text"]')).toBeNull();
		const snapRunningBtn = viewHost.querySelector<HTMLButtonElement>('.start-adjust-popover [aria-label^="Set start to last entry end"]')!;
		expect(snapRunningBtn).toBeTruthy();
		snapRunningBtn.click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.activeEntry?.startMs).toBe(workEnd);
			expect(appStore.timeTracker.busy).toBe(false);
		});

		// Editing a finished entry (Deep work) exposes one-tap Last end (sleepEnd) to snap its start time.
		const workRowBtn = Array.from(viewHost.querySelectorAll<HTMLButtonElement>('.entry-main-btn')).find(
			(btn) => btn.textContent?.includes('Deep work')
		)!;
		workRowBtn.click();
		flushSync();
		const snapFinishedBtn = viewHost.querySelector<HTMLButtonElement>('.inline-editor [aria-label^="Set start to last entry end"]')!;
		expect(snapFinishedBtn).toBeTruthy();
		snapFinishedBtn.click();
		flushSync();
		viewHost.querySelector<HTMLButtonElement>('.inline-editor button[type="submit"]')!.click();
		await vi.waitFor(() => {
			const updated = appStore.timeTracker.entries.find((e) => e.id === 'e-work');
			expect(updated?.startMs).toBe(sleepEnd);
			expect(appStore.timeTracker.busy).toBe(false);
		});
	});

	it('serializes rapid start -> rename -> stop without 409 conflicts, preserves full names on unmount, and ignores self SSE echoes', async () => {
		const viewHost = document.createElement('div');
		const dockHost = document.createElement('div');
		document.body.append(dockHost, viewHost);

		let releaseStart!: () => void;
		const startGate = new Promise<void>((resolve) => {
			releaseStart = resolve;
		});
		const origTimer = appStore.api.timer.bind(appStore.api);
		let slowNextStart = true;
		vi.spyOn(appStore.api, 'timer').mockImplementation(async (action, cmd) => {
			if (action === 'start' && slowNextStart) {
				slowNextStart = false;
				await startGate;
			}
			const res = await origTimer(action, cmd);
			// Simulate immediate SSE echo arriving for this local mutation.
			for (const item of res.items) {
				appStore.timeTracker.handleSSEInvalidation({
					kind: action === 'start' ? 'item.create' : 'item.update',
					stream_id: TIME_STREAM_ID,
					item_id: item.id,
					revision: item.revision
				});
			}
			return res;
		});

		const getCollectionSpy = vi.spyOn(appStore.api, 'getCollectionItems');

		const dockComp = mount(TimerBar, { target: dockHost });
		const viewComp = mount(TimeTrackerView, { target: viewHost });
		mounted.push(dockComp, viewComp);
		flushSync();
		await vi.waitFor(() => expect(appStore.timeTracker.loaded).toBe(true));
		flushSync();

		const initialFetches = getCollectionSpy.mock.calls.length;

		// 1. Click Start while network is slow -> optimistic running entry appears immediately.
		viewHost.querySelector<HTMLButtonElement>('[aria-label="Start timer"]')!.click();
		flushSync();
		expect(appStore.timeTracker.activeEntry).toBeTruthy();

		// 2. Immediately type a full name and click Stop BEFORE startTimer even returns!
		// Stop button must NOT be disabled while busy, and full name must be preserved with zero conflicts.
		const descInput = viewHost.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		descInput.focus();
		descInput.value = 'Rest & recovery';
		descInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// TimerBar reflects the live unsaved name immediately.
		expect(dockHost.textContent).toContain('Rest & recovery');

		const stopBtn = viewHost.querySelector<HTMLButtonElement>('[aria-label="Stop timer"]')!;
		expect(stopBtn.disabled).toBe(false);
		stopBtn.click();
		flushSync();

		// Optimistically stopped immediately (0ms UI latency)!
		expect(appStore.timeTracker.activeEntry).toBeNull();

		// Now release the slow start network call -> queued stop commits cleanly with the real revision.
		releaseStart();
		await vi.waitFor(() => expect(appStore.timeTracker.busy).toBe(false));

		const saved = storedItems.find((i) => i.fields.title === 'Rest & recovery');
		expect(saved).toBeTruthy();
		expect(saved!.fields.end_time).toBeTruthy();
		// Self-echo SSE did NOT trigger a redundant 200-item re-fetch!
		expect(getCollectionSpy.mock.calls.length).toBe(initialFetches);

		// 3. Typing a name and unmounting TimeTrackerView before debounce fires still flushes the full name!
		await appStore.timeTracker.startTimer({ description: '' });
		flushSync();
		const descInput2 = viewHost.querySelector<HTMLInputElement>('[aria-label="What are you working on?"]')!;
		descInput2.focus();
		descInput2.value = 'Hygiene routine';
		descInput2.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		// Close TimeTrackerView immediately (unmount) before the 450ms debounce fires.
		await unmount(viewComp);
		mounted.splice(mounted.indexOf(viewComp), 1);

		await vi.waitFor(() => {
			expect(appStore.timeTracker.busy).toBe(false);
			expect(appStore.timeTracker.activeEntry?.description).toBe('Hygiene routine');
		});
		expect(storedItems.find((i) => i.id === appStore.timeTracker.activeEntry!.id)?.fields.title).toBe(
			'Hygiene routine'
		);
	});
});
