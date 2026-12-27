// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_ITEMS, FIXTURE_STREAMS } from '../api/fixtures';
import { appStore } from '../state/store.svelte';
import QuickAddFab from './QuickAddFab.svelte';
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
