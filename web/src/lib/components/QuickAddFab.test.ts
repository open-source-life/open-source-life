// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_ITEMS, FIXTURE_STREAMS } from '../api/fixtures';
import { appStore } from '../state/store.svelte';
import QuickAddFab from './QuickAddFab.svelte';
import MoodButton from './MoodButton.svelte';
import RecordNavBar from './RecordNavBar.svelte';

let component: ReturnType<typeof mount> | undefined;

beforeEach(() => {
	vi.stubGlobal(
		'matchMedia',
		vi.fn().mockImplementation((query: string) => ({
			matches: query === '(prefers-reduced-motion: reduce)',
			media: query,
			addEventListener() {},
			removeEventListener() {}
		}))
	);
	appStore.streams = [...FIXTURE_STREAMS];
	appStore.bootstrap = {
		...FIXTURE_BOOTSTRAP,
		owner: true,
		capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, edit: true, media_upload: true }
	};
});

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	document.body.replaceChildren();
});

describe('QuickAddFab', () => {
	it('opens the M3 Expressive FAB menu and routes New note and Audio straight to Wiki', async () => {
		const openWiki = vi.spyOn(appStore, 'openWiki').mockImplementation(() => {});
		const startRec = vi.spyOn(appStore, 'startRecording').mockImplementation(() => {});

		component = mount(QuickAddFab, { target: document.body });
		flushSync();

		const trigger = document.querySelector<HTMLButtonElement>('[aria-label="New record"]')!;
		expect(trigger).toBeTruthy();
		trigger.click();
		flushSync();

		const menu = document.querySelector('[role="menu"][aria-label="New record"]');
		expect(menu).toBeTruthy();

		const newNoteBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')).find(
			(btn) => btn.textContent?.trim() === 'New note'
		)!;
		expect(newNoteBtn).toBeTruthy();
		newNoteBtn.click();
		expect(openWiki).toHaveBeenCalledWith({ createNote: true });

		// Audio shortcut
		trigger.click();
		flushSync();
		const audioBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')).find(
			(btn) => btn.textContent?.trim() === 'Audio'
		)!;
		audioBtn.click();
		flushSync();
		expect(startRec).toHaveBeenCalledWith('audio');
	});

	it('excludes time_entries (Track time) from the FAB menu', () => {
		appStore.streams = [
			{
				...FIXTURE_STREAMS[0],
				id: 'time_entries',
				label: 'Time entries'
			},
			...FIXTURE_STREAMS
		];
		component = mount(QuickAddFab, { target: document.body });
		flushSync();

		document.querySelector<HTMLButtonElement>('[aria-label="New record"]')!.click();
		flushSync();

		const labels = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')).map(
			(btn) => btn.textContent?.trim()
		);
		expect(labels).not.toContain('Track time');
		expect(labels).not.toContain('Active timer');
		expect(labels).not.toContain('New time entry');
		expect(labels).not.toContain('New hypothesis');
		expect(labels.filter((l) => l === 'New note')).toHaveLength(1);
	});

	it('hides the FAB from read-only visitors', () => {
		appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: false };
		component = mount(QuickAddFab, { target: document.body });
		flushSync();
		expect(document.querySelector('[aria-label="New record"]')).toBeNull();
	});

	it('excludes mood from the FAB menu since MoodButton lives next to stopwatch', () => {
		const moodStream = {
			...FIXTURE_STREAMS[0],
			id: 'mood',
			label: 'Mood',
			schema_ref: 'mood.v1'
		};
		appStore.streams = [moodStream, ...FIXTURE_STREAMS];
		component = mount(QuickAddFab, { target: document.body });
		flushSync();

		document.querySelector<HTMLButtonElement>('[aria-label="New record"]')!.click();
		flushSync();

		const menuLabels = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]')).map(
			(btn) => btn.textContent?.trim()
		);
		expect(menuLabels).not.toContain('Log mood');
		expect(menuLabels).not.toContain('New mood');
	});
});

describe('MoodButton', () => {
	it('shows last selected mood name and opens Gloria Willcox Feeling Wheel to log a new feeling', async () => {
		const moodStream = {
			...FIXTURE_STREAMS[0],
			id: 'mood',
			label: 'Mood',
			schema_ref: 'mood.v1'
		};
		appStore.streams = [moodStream, ...FIXTURE_STREAMS];
		appStore.setLatestMood({ emotion: 'serene', title: 'Serene', color: '#BBF7D0' });

		const submitOp = vi.spyOn(appStore, 'submitOperation').mockResolvedValue({
			operation_id: 'op-1',
			status: 'accepted',
			revision: 'op-1'
		});
		const notify = vi.spyOn(appStore, 'notify').mockImplementation(() => {});

		component = mount(MoodButton, { target: document.body });
		flushSync();

		const trigger = document.querySelector<HTMLButtonElement>('.mood-pill-btn')!;
		expect(trigger.textContent?.trim()).toBe('Serene');
		trigger.click();
		flushSync();

		const saveBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('dialog.mood-dialog button')).find(
			(btn) => btn.textContent?.trim() === 'Save'
		)!;
		expect(saveBtn.disabled).toBe(true);

		document.querySelector<SVGGElement>('[data-emotion-id="relaxed"]')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
		document.querySelector<SVGGElement>('[data-emotion-id="hopeful"]')!.dispatchEvent(new MouseEvent('click', { bubbles: true }));
		flushSync();
		expect(saveBtn.disabled).toBe(false);

		const textarea = document.querySelector<HTMLTextAreaElement>('dialog.mood-dialog textarea')!;
		textarea.value = 'Ready to build';
		textarea.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		saveBtn.click();
		await Promise.resolve();
		await Promise.resolve();
		flushSync();

		expect(submitOp).toHaveBeenCalledTimes(1);
		const call = submitOp.mock.calls[0][0];
		expect(call.kind).toBe('item.create');
		expect(call.payload.stream_id).toBe('mood');
		const fields = call.payload.fields as Record<string, unknown>;
		expect(fields.emotion).toBe('relaxed');
		expect(fields.core).toBe('peaceful');
		expect(fields.secondary).toBe('content');
		expect(fields.ring).toBe(3);
		expect(fields.emotions).toEqual(['relaxed', 'hopeful']);
		expect(fields.title).toBe('Relaxed + Hopeful');
		expect(call.payload.body).toBe('Ready to build');
		expect(appStore.latestMood?.title).toBe('Relaxed + Hopeful');
		expect(trigger.textContent?.trim()).toBe('Relaxed + Hopeful');
		expect(notify).toHaveBeenCalledWith('Logged: Relaxed + Hopeful', 'success');
	});
});

describe('RecordNavBar', () => {
	it('switches between Recent and authored collections in 1 tap', () => {
		const openSidebar = vi.spyOn(appStore, 'openSidebar').mockImplementation(() => {});
		component = mount(RecordNavBar, { target: document.body, props: { route: { kind: 'search' } } });
		flushSync();

		const chips = Array.from(document.querySelectorAll<HTMLButtonElement>('nav.record-nav button'));
		const labels = chips.map((c) => c.textContent?.trim());
		expect(labels).toContain('Recent');
		expect(labels).toContain('Notes');
		expect(labels).not.toContain('Hypotheses');

		chips.find((c) => c.textContent?.trim() === 'Notes')!.click();
		expect(openSidebar).toHaveBeenCalledWith({ kind: 'collection', streamId: 'notes' });
	});
});
