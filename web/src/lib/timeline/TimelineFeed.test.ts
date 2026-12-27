// @vitest-environment happy-dom
import { parseJournal } from '$lib/journal/fixture';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, tick, unmount } from 'svelte';
import { createClassComponent } from 'svelte/legacy';
import { appStore } from '../state/store.svelte';
import { type JournalData } from '../journal/model';
import { journalStore } from '../journal/store.svelte';
import { FIXTURE_ITEMS, FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import { defaultPreferences } from './preferences';
import TimelineFeed from './TimelineFeed.svelte';
import Toolbar from '../components/Toolbar.svelte';

let component: ReturnType<typeof mount> | undefined;
beforeEach(() => {
	vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: null });
	vi.spyOn(journalStore, 'load').mockResolvedValue(null);
});
afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	appStore.ready = false;
	appStore.bootstrap = null;
	appStore.records = [];
	appStore.timelineLoading = false;
	appStore.timelineError = null;
	appStore.sidebarStack = [];
	journalStore.raw = null;
	journalStore.parsed = null;
	journalStore.error = null;
	journalStore.activeWeekId = null;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('Timeline message view', () => {
	it('keeps the mounted feed untouched during Columns loads and resumes on the chosen date', async () => {
		const center = new Date(2026, 10, 25, 12).getTime();
		const next = new Date(2026, 10, 29, 12).getTime();
		const record = { ...FIXTURE_RECORDS[0], stream_id: 'notes', event_time: new Date(center).toISOString() };
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.centerMs = center;
		appStore.records = [record];
		const load = vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const feed = createClassComponent({ component: TimelineFeed, target: document.body, props: { active: true } });
		try {
			flushSync(); await tick();
			const original = document.querySelector('.feed-entry');
			expect(original).not.toBeNull();
			feed.$set({ active: false });
			flushSync();
			appStore.records = [{ ...record, id: 'later', event_time: new Date(next).toISOString() }];
			appStore.centerMs = next;
			appStore.timelineError = 'Columns failed';
			flushSync(); await tick();
			expect(document.querySelector('.feed-entry')).toBe(original);
			expect(document.querySelector('[role="alert"]')).toBeNull();
			expect(load).toHaveBeenCalledTimes(1);
			appStore.timelineError = null;
			appStore.centerMs = center;
			appStore.records = [];
			appStore.timelineLoading = true;
			feed.$set({ active: true });
			flushSync(); await tick();
			expect(document.querySelector('.feed-entry')).toBe(original);
			expect(document.querySelector('.sk-feed')).toBeNull();
			appStore.timelineLoading = false;
			appStore.timelineError = 'Offline';
			flushSync(); await tick();
			expect(document.querySelector('.feed-entry')).toBe(original);
			expect(document.querySelector('[role="alert"]')?.textContent).toContain('Offline');
			feed.$set({ active: false });
			flushSync();
			appStore.timelineError = null;
			appStore.centerMs = next;
			appStore.records = [{ ...record, id: 'later', event_time: new Date(next).toISOString() }];
			feed.$set({ active: true });
			flushSync(); await tick();
			expect(load).toHaveBeenLastCalledWith(appStore.selectedWeekRange.startMs, appStore.selectedWeekRange.endMs);
			expect(document.querySelector('[data-feed-key="notes:later"]')).not.toBeNull();
		} finally { feed.$destroy(); }
	});

	it('shows a skeleton only while empty and keeps retry accessible above retained cards', async () => {
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.centerMs = Date.parse(FIXTURE_RECORDS[0].event_time!);
		appStore.timelineLoading = true;
		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const retry = vi.spyOn(appStore, 'loadMoreTimeline').mockResolvedValue();
		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();
		expect(document.querySelector('.sk-feed')).not.toBeNull();
		appStore.records = [{ ...FIXTURE_RECORDS[0], stream_id: 'notes' }];
		flushSync(); await tick();
		const row = document.querySelector('.feed-entry');
		expect(row).not.toBeNull();
		expect(document.querySelector('.sk-feed')).toBeNull();
		appStore.timelineLoading = false;
		appStore.timelineError = 'Offline';
		flushSync(); await tick();
		expect(document.querySelector('.feed-entry')).toBe(row);
		expect(document.querySelector('.feed-scroll [role="alert"]')).toBeNull();
		document.querySelector<HTMLButtonElement>('[role="alert"] button')!.click();
		expect(retry).toHaveBeenCalledOnce();
	});

	it('does not fetch data for a mounted inactive feed', async () => {
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		const load = vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		component = mount(TimelineFeed, { target: document.body, props: { active: false } });
		flushSync(); await tick();
		expect(load).not.toHaveBeenCalled();
		expect(appStore.api.getCollectionItems).not.toHaveBeenCalled();
		expect(journalStore.load).not.toHaveBeenCalled();
		appStore.refreshSignal += 1;
		flushSync(); await tick();
		expect(load).not.toHaveBeenCalled();
		expect(appStore.api.getCollectionItems).not.toHaveBeenCalled();
		expect(journalStore.load).not.toHaveBeenCalled();
	});

	it('collapses all-day entries across sources before paging and preserves expansion on refresh', async () => {
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		const tasks = { ...notes, id: 'tasks', label: 'Tasks' };
		const day = new Date(2026, 10, 25).getTime();
		const records = Array.from({ length: 120 }, (_, i) => ({
			...FIXTURE_RECORDS[0], id: `all-day-${i}`, stream_id: i % 2 ? tasks.id : notes.id,
			event_time: new Date(day).toISOString(), end_time: null, media: [],
			payload: { title: `Note ${i}`, allDay: true }
		}));
		const timed = { ...records[0], id: 'timed', event_time: new Date(day + 3600000).toISOString(), payload: { title: 'Timed note', allDay: false } };
		appStore.preferences = defaultPreferences();
		appStore.ready = true;
		appStore.streams = [notes, tasks];
		appStore.centerMs = day;
		appStore.records = [...records, timed];
		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const open = vi.spyOn(appStore, 'openRecordFromTimeline').mockImplementation(() => {});
		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();
		const group = document.querySelector<HTMLDetailsElement>('.feed-all-day details')!;
		expect(document.querySelectorAll('.feed-all-day')).toHaveLength(1);
		expect(group.open).toBe(false);
		expect(group.querySelector('summary')?.textContent).toContain('120');
		expect(document.querySelectorAll('.feed-entry')).toHaveLength(1);
		group.open = true; group.dispatchEvent(new Event('toggle'));
		flushSync(); await tick();
		expect(group.querySelectorAll('.feed-entry')).toHaveLength(120);
		expect(document.querySelectorAll('[data-time]')).toHaveLength(2);
		group.querySelector<HTMLButtonElement>('.osl-tl-card')!.click();
		expect(open).toHaveBeenCalledWith(records[0]);
		appStore.records = [...records.map(r => ({ ...r })), timed];
		flushSync(); await tick();
		expect(document.querySelector('.feed-all-day details')).toBe(group);
		expect(group.open).toBe(true);
		expect(group.querySelectorAll('.feed-entry')).toHaveLength(120);
		group.open = false; group.dispatchEvent(new Event('toggle'));
		flushSync(); await tick();
		expect(group.querySelector('.feed-entry')).toBeNull();
		expect(document.querySelectorAll('.feed-entry')).toHaveLength(1);
	});

	it('renders content-sized chronological cards, preserves nodes on refresh, and opens the source record', async () => {
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		const center = new Date(2026, 10, 25, 12).getTime();
		const records = Array.from({ length: 140 }, (_, i) => ({
			...FIXTURE_RECORDS[0], id: `note-${i}`, stream_id: notes.id, end_time: null, media: [],
			event_time: new Date(center + (i - 70) * 60000).toISOString(), payload: { title: `Note ${i}` }
		}));
		appStore.preferences = defaultPreferences();
		appStore.ready = true;
		appStore.streams = [notes];
		appStore.centerMs = center;
		appStore.records = records;
		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const open = vi.spyOn(appStore, 'openRecordFromTimeline').mockImplementation(() => {});
		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();
		const entries = [...document.querySelectorAll<HTMLElement>('[data-time]')];
		expect(entries).toHaveLength(100);
		expect(entries.map(e => Number(e.dataset.time))).toEqual(records.slice(20, 120).map(r => Date.parse(r.event_time)));
		const card = entries[0].querySelector<HTMLButtonElement>('.osl-tl-card')!;
		expect(card.style.height).toBe('');
		expect(card.style.top).toBe('');
		card.click();
		expect(open).toHaveBeenCalledWith(records[20]);
		appStore.records = records.map(r => ({ ...r }));
		flushSync(); await tick();
		expect(document.querySelector('.osl-tl-card')).toBe(card);
		expect(document.querySelector('.osl-tl-card-mark, .osl-tl-type-icon')).toBeNull();
		card.focus();
		const edited = { ...records[20], payload: { title: 'Revised note' } };
		appStore.records = records.map((r, i) => i === 20 ? edited : r);
		flushSync(); await tick();
		expect(document.activeElement).toBe(card);
		expect(card.textContent).toContain('Revised note');
		card.click();
		expect(open).toHaveBeenLastCalledWith(edited);
		expect([...document.querySelectorAll('button')].some(b => /^(Earlier|Later)$/.test(b.textContent || ''))).toBe(false);
		const viewport = document.querySelector<HTMLElement>('.feed-scroll')!;
		Object.defineProperties(viewport, { clientHeight: { value: 600 }, scrollHeight: { value: 10000 } });
		viewport.scrollTop = 0;
		viewport.dispatchEvent(new WheelEvent('wheel', { deltaY: -100 }));
		await vi.waitFor(() => expect(document.querySelector('[data-feed-key]')?.getAttribute('data-feed-key')).toBe('notes:note-0'));
		expect(document.querySelectorAll('[data-time]').length).toBeLessThanOrEqual(150);
		expect(card.isConnected).toBe(true);
		expect(appStore.loadTimelineRange).toHaveBeenCalledTimes(1);
	});

	it('keeps the card being read in place when a backfill pushes it outside the original window', async () => {
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		const center = new Date(2026, 10, 25, 12).getTime();
		const note = (id: string, minutes: number) => ({
			...FIXTURE_RECORDS[0], id, stream_id: notes.id, end_time: null, media: [],
			event_time: new Date(center + minutes * 60000).toISOString(), payload: { title: id }
		});
		const records = Array.from({ length: 140 }, (_, i) => note(`note-${i}`, i - 70));
		appStore.ready = true;
		appStore.preferences = { ...defaultPreferences(), view: 'timeline' };
		appStore.streams = [notes];
		appStore.centerMs = center;
		appStore.records = records;
		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const moved = vi.spyOn(appStore, 'handleViewportChange').mockImplementation(() => {});
		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();
		const viewport = document.querySelector<HTMLElement>('.feed-scroll')!;
		Object.defineProperties(viewport, { clientHeight: { value: 600 }, scrollHeight: { value: 10000 } });
		const reader = viewport.querySelector<HTMLElement>('[data-feed-key="notes:note-40"]')!;
		const rows = () => [...viewport.querySelectorAll<HTMLElement>('[data-feed-key]')];
		vi.spyOn(reader, 'getBoundingClientRect').mockImplementation(() =>
			new DOMRect(0, rows().indexOf(reader) * 100 - viewport.scrollTop, 320, 100));
		viewport.scrollTop = 2000;
		viewport.dispatchEvent(new Event('scroll'));
		await vi.waitFor(() => expect(moved).toHaveBeenCalledWith(center - 30 * 60000, appStore.zoom));
		expect(rows()[0].dataset.feedKey).toBe('notes:note-20');

		// 25 additional rows between note-40 and the original target (note-70).
		appStore.records = [...records, ...Array.from({ length: 25 }, (_, i) => note(`added-${i}`, i - 28.5))];
		flushSync(); await tick();
		expect(reader.isConnected).toBe(true);
		expect(reader.getBoundingClientRect().top).toBe(0);
		expect(rows().length).toBeLessThanOrEqual(100);

		appStore.jumpTo(center);
		flushSync(); await tick();
		expect(reader.isConnected).toBe(false);
		expect(rows()[50].dataset.feedKey).toBe('notes:note-70');
	});

	it('scopes Timeline feed data to the globally selected week and reloads when the week changes', async () => {
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		appStore.ready = true;
		appStore.streams = [notes];
		appStore.preferences = { ...defaultPreferences(), view: 'timeline' };
		appStore.selectWeek('2026-w48');
		const firstRange = appStore.selectedWeekRange;
		appStore.records = [{ ...FIXTURE_RECORDS[0], id: 'anchor', stream_id: notes.id, event_time: new Date(firstRange.startMs + 12 * 3600000).toISOString(), end_time: null, media: [], payload: { title: 'Anchor' } }];
		const load = vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		component = mount(TimelineFeed, { target: document.body }); flushSync(); await tick();
		expect(load).toHaveBeenCalledTimes(1);
		expect(load.mock.calls[0]).toEqual([firstRange.startMs, firstRange.endMs]);

		appStore.selectWeek('2026-w47');
		flushSync(); await tick();
		const secondRange = appStore.selectedWeekRange;
		await vi.waitFor(() => expect(load).toHaveBeenCalledTimes(2));
		expect(load.mock.calls[1]).toEqual([secondRange.startMs, secondRange.endMs]);
	});

	it('keeps the Select week dropdown visible across all tabs and updates all tab state on selection', async () => {
		appStore.preferences = defaultPreferences();
		appStore.selectWeek('2026-w52');
		component = mount(Toolbar, { target: document.body }); flushSync();
		const buttons = () => [...document.querySelectorAll<HTMLButtonElement>('[role="tablist"][aria-label="Workspace view"] [role="tab"]')];
		expect(buttons().map(b => b.textContent?.trim())).toEqual(['Main', 'Wiki', 'Columns', 'Timeline']);
		expect(buttons()[0].getAttribute('aria-selected')).toBe('true');
		expect(document.querySelector('[aria-label="Select week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Previous week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Zoom in"]')).toBeNull();

		buttons()[1].click(); flushSync(); await tick();
		expect(appStore.preferences.view).toBe('wiki');
		expect(document.querySelector('[aria-label="Select week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Zoom in"]')).toBeNull();

		buttons()[2].click(); flushSync(); await tick();
		expect(appStore.preferences.view).toBe('columns');
		expect(document.querySelector('[aria-label="Select week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Zoom in"]')).toBeNull();

		buttons()[3].click(); flushSync(); await tick();
		expect(appStore.preferences.view).toBe('timeline');
		expect(document.querySelector('[aria-label="Select week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Zoom in"]')).toBeNull();

		// Open Select week dropdown, verify week calendar dialog, pick an arbitrary week, and step
		document.querySelector<HTMLButtonElement>('[aria-label="Select week"]')!.click();
		flushSync(); await tick();
		const weekDialog = document.querySelector('[role="dialog"][aria-label="Select week"]');
		expect(weekDialog).not.toBeNull();
		weekDialog!.querySelector<HTMLButtonElement>('[data-week="2026-w50"]')!.click();
		flushSync(); await tick();
		expect(appStore.selectedWeekId).toBe('2026-w50');
		expect(journalStore.activeWeekId).toBe('2026-w50');
		expect(document.querySelector('[role="dialog"][aria-label="Select week"]')).toBeNull();

		document.querySelector<HTMLButtonElement>('[aria-label="Previous week"]')!.click();
		flushSync(); await tick();
		expect(appStore.selectedWeekId).toBe('2026-w49');
		expect(journalStore.activeWeekId).toBe('2026-w49');

		buttons()[0].click(); flushSync(); await tick();
		expect(appStore.preferences.view).toBe('main');
		expect(document.querySelector('[aria-label="Select week"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Zoom in"]')).toBeNull();
	});

	it('pins the viewed week hypothesis above the timeline scroll region and opens that week on click', async () => {
		const sampleJournal: JournalData = {
			site: 'https://open-source-life.com/',
			repository: 'https://github.com/open-source-life/open-source-life',
			author: 'Open Source Life',
			email: 'hello@open-source-life.com',
			days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'],
			timeZone: 'UTC',
			measures: { study: { name: 'Study', unit: 's', summary: 'sum' } },
			weeks: {
				'2026-w51': {
					title: 'Deferred Optimization',
					hypothesis: 'Wait until evening to evaluate study ideas.',
					method: 'Write one sentence and resume.',
					metrics: [{ key: 'study', values: [3600, null, null, null, null, null, null] }]
				},
				'2026-w52': {
					title: 'Morning Blocks',
					hypothesis: 'Protect the first two hours for deep work.',
					method: 'Silence notifications until 11:00.',
					metrics: [{ key: 'study', values: [7200, null, null, null, null, null, null] }]
				}
			}
		};
		journalStore.parsed = parseJournal(sampleJournal, new Date('2026-12-16T12:00:00Z'));
		const navigate = vi.spyOn(journalStore, 'navigateToWeek').mockImplementation(() => {});
		const w51Day = Date.parse('2026-12-16T12:00:00Z');
		const w52Day = Date.parse('2026-12-22T12:00:00Z');
		const outsideDay = Date.parse('2026-11-25T12:00:00Z');
		appStore.preferences = { ...defaultPreferences(), view: 'timeline' };
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.centerMs = w51Day;
		appStore.records = [{ ...FIXTURE_RECORDS[0], stream_id: 'notes', event_time: new Date(w51Day).toISOString() }];
		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();

		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();

		const banner = document.querySelector<HTMLElement>('.week-hypothesis-bar');
		expect(banner).not.toBeNull();
		expect(banner?.dataset.weekId).toBe('2026-w51');
		expect(banner?.textContent).toContain('Deferred Optimization');
		expect(banner?.textContent).toContain('Wait until evening to evaluate study ideas.');
		expect(document.querySelector('.feed-scroll .week-hypothesis-bar')).toBeNull();

		banner!.querySelector<HTMLAnchorElement>('a')!.click();
		expect(navigate).toHaveBeenCalledWith('2026-w51');

		appStore.jumpTo(w52Day);
		flushSync(); await tick();
		expect(document.querySelector<HTMLElement>('.week-hypothesis-bar')?.dataset.weekId).toBe('2026-w52');
		expect(document.querySelector('.week-hypothesis-bar')?.textContent).toContain('Morning Blocks');

		appStore.jumpTo(outsideDay);
		flushSync(); await tick();
		expect(document.querySelector('.week-hypothesis-bar')).toBeNull();
	});

	it('clears old vault hypothesis cards and week banner immediately on vault switch', async () => {
		const sampleJournal: JournalData = {
			site: 'https://open-source-life.com/',
			repository: 'https://github.com/open-source-life/open-source-life',
			author: 'Open Source Life',
			days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'],
			timeZone: 'UTC',
			measures: { study: { name: 'Study', unit: 's', summary: 'sum' } },
			weeks: {
				'2026-w52': {
					title: 'Deferred Optimization',
					hypothesis: 'Old vault week hypothesis.',
					method: 'Old vault method.',
					metrics: [{ key: 'study', values: [3600, null, null, null, null, null, null] }]
				}
			}
		};
		const w52Day = Date.parse('2026-12-27T12:08:00Z');
		appStore.preferences = { ...defaultPreferences(), view: 'timeline' };
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.selectWeek('2026-w52');
		appStore.centerMs = w52Day;
		appStore.records = [{
			...FIXTURE_RECORDS[0],
			id: 'hyp-1',
			item_id: 'hyp-1',
			stream_id: 'hypotheses',
			event_time: new Date(w52Day).toISOString(),
			end_time: null,
			media: [],
			payload: { title: 'Deferred Optimization', status: 'Testing' }
		}];
		journalStore.parsed = parseJournal(sampleJournal, new Date(w52Day));
		journalStore.recordsByWeek = { '2026-w52': { week: '2026-w52', sources: [] } };

		vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		component = mount(TimelineFeed, { target: document.body });
		flushSync(); await tick();

		expect(document.body.textContent).toContain('Deferred Optimization');
		expect(document.querySelector('.week-hypothesis-bar')).not.toBeNull();

		// Simulate switching to a new empty vault.
		journalStore.reset();
		appStore.records = [];
		appStore.vaultEpoch += 1;
		flushSync(); await tick();

		expect(document.body.textContent).not.toContain('Deferred Optimization');
		expect(document.querySelector('.week-hypothesis-bar')).toBeNull();
		expect(journalStore.recordsByWeek).toEqual({});
		expect(document.body.textContent).toContain('No entries in 2026-w52');
	});
});
