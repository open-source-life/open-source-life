// @vitest-environment happy-dom
import { parseJournal } from '$lib/journal/fixture';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync } from 'svelte';
import { createClassComponent } from 'svelte/legacy';
import { appStore } from '../state/store.svelte';
import { type JournalData } from '../journal/model';
import { journalStore } from '../journal/store.svelte';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import type { TimelineCallbacks } from './controller';
import TimelineCanvas from './TimelineCanvas.svelte';

const mocks = vi.hoisted(() => ({ update: vi.fn(), destroy: vi.fn(), scroll: vi.fn(), callbacks: null as TimelineCallbacks | null }));
vi.mock('./controller', () => ({
	TimelineController: class {
		constructor(_root: HTMLElement, callbacks: TimelineCallbacks) { mocks.callbacks = callbacks; }
		update = mocks.update;
		destroy = mocks.destroy;
		scrollToTimestamp = mocks.scroll;
	}
}));

let component: ReturnType<typeof createClassComponent> | undefined;
beforeEach(() => {
	vi.spyOn(journalStore, 'load').mockResolvedValue(null);
});
afterEach(async () => {
	component?.$destroy();
	component = undefined;
	appStore.ready = false;
	appStore.records = [];
	appStore.overview = [];
	appStore.timelineLoading = false;
	appStore.timelineError = null;
	appStore.streams = [];
	appStore.zoom = 1.2;
	journalStore.raw = null;
	journalStore.parsed = null;
	journalStore.error = null;
	journalStore.activeWeekId = null;
	vi.restoreAllMocks();
	vi.clearAllMocks();
	document.body.replaceChildren();
});

describe('Columns workspace', () => {
	it('reveals exact placeholders or cached summaries as soon as available and distinguishes empty from failed loads', () => {
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.selectWeek('2026-w48');
		appStore.timelineLoading = true;
		component = createClassComponent({ component: TimelineCanvas, target: document.body });
		flushSync();
		expect(document.querySelector('.sk-columns')).not.toBeNull();
		expect(document.querySelector('[aria-label="Columns zoom"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Columns settings"]')).not.toBeNull();
		for (const id of ['slot', 'count']) {
			appStore.overview = [{
				stream_id: 'notes', count: '1', calculation: { id, version: 1 }, coverage: {},
				start: '2026-11-25T09:00:00Z', end: '2026-11-25T10:00:00Z'
			}];
			flushSync();
			expect(document.querySelector('.tl-startup')).toBeNull();
			expect(document.querySelector('.tl-empty-hint')).toBeNull();
		}
		appStore.overview = [];
		appStore.timelineLoading = false;
		flushSync();
		expect(document.querySelector('[role="status"]')?.textContent).toContain('No entries');
		appStore.timelineError = 'Offline';
		flushSync();
		expect(document.querySelector('[role="status"]')).toBeNull();
		expect(document.querySelector('[role="alert"]')?.textContent).toContain('Offline');
	});

	it('preserves its controller without rendering or requesting data until reactivated', () => {
		const props = { active: false };
		appStore.ready = true;
		appStore.bootstrapError = null;
		appStore.streams = FIXTURE_STREAMS;
		appStore.records = FIXTURE_RECORDS;
		const load = vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
		const viewport = vi.spyOn(appStore, 'handleViewportChange').mockImplementation(() => {});
		component = createClassComponent({ component: TimelineCanvas, target: document.body, props });
		flushSync();
		expect(document.querySelector('.sk-columns')).not.toBeNull();
		expect(document.querySelector('[aria-label="Columns zoom"]')).not.toBeNull();
		expect(document.querySelector('[aria-label="Columns settings"]')).not.toBeNull();
		expect(mocks.update).not.toHaveBeenCalled();
		mocks.callbacks!.onRangeNeeded(1, 2, 1, 1);
		mocks.callbacks!.onViewportChange(1, 1);
		expect(load).not.toHaveBeenCalled();
		expect(viewport).not.toHaveBeenCalled();

		component.$set({ active: true });
		flushSync();
		expect(document.querySelector('.sk-columns')).toBeNull();
		expect(mocks.update).toHaveBeenCalledTimes(1);
		mocks.callbacks!.onRangeNeeded(1, 2, 1, 1);
		expect(load).toHaveBeenCalledWith(1, 2);

		component.$set({ active: false });
		flushSync();
		appStore.records = [...FIXTURE_RECORDS];
		flushSync();
		expect(mocks.update).toHaveBeenCalledTimes(1);
		expect(mocks.destroy).not.toHaveBeenCalled();

		component.$set({ active: true });
		flushSync();
		expect(mocks.update).toHaveBeenCalledTimes(2);
		expect(mocks.scroll).toHaveBeenCalledWith(appStore.centerMs, appStore.zoom);
	});

	it('shows the viewed week hypothesis above Columns at day/week zoom and hides it at month+ zoom', () => {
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
				}
			}
		};
		journalStore.parsed = parseJournal(sampleJournal, new Date('2026-12-16T12:00:00Z'));
		appStore.ready = true;
		appStore.streams = FIXTURE_STREAMS;
		appStore.centerMs = Date.parse('2026-12-16T12:00:00Z');
		appStore.zoom = 1.2;

		component = createClassComponent({ component: TimelineCanvas, target: document.body });
		flushSync();
		expect(document.querySelector<HTMLElement>('.week-hypothesis-bar')?.dataset.weekId).toBe('2026-w51');

		appStore.zoom = 0.005; // month resolution
		flushSync();
		expect(document.querySelector('.week-hypothesis-bar')).toBeNull();
	});
});
