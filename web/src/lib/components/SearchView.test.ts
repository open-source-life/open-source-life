// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { ApiClientError } from '../api/client';
import { FIXTURE_BOOTSTRAP, FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import { appStore } from '../state/store.svelte';
import SearchView from './SearchView.svelte';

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
		timeline_bounds: { start: '2026-11-24T00:00:00Z', end: '2026-11-24T09:00:00Z' }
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

describe('SearchView', () => {
	it('exposes opening a record and jumping to its time as separate actions', async () => {
		const record = { ...FIXTURE_RECORDS[0], event_time: '2026-11-24T08:30:00Z' };
		vi.spyOn(appStore.api, 'getTimeline').mockResolvedValue({ items: [record], next_cursor: null });
		const open = vi.spyOn(appStore, 'openRecordFromTimeline').mockImplementation(() => {});
		const jump = vi.spyOn(appStore, 'jumpTo').mockImplementation(() => {});
		component = mount(SearchView, { target: document.body });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.result-card')).toBeTruthy());
		const buttons = document.querySelectorAll<HTMLButtonElement>('.result-card button');
		expect(buttons).toHaveLength(2);
		expect(document.querySelector('.result-card [role="button"], button button')).toBeNull();
		buttons[0].click();
		expect(open).toHaveBeenCalledWith(record);
		expect(jump).not.toHaveBeenCalled();
		buttons[1].click();
		expect(jump).toHaveBeenCalledWith(Date.parse(record.event_time), expect.any(Number));
		expect(open).toHaveBeenCalledTimes(1);
	});

	it('immediately loads recent previous records when opened without a search query', async () => {
		const getTimeline = vi.spyOn(appStore.api, 'getTimeline').mockResolvedValue({
			items: [FIXTURE_RECORDS[0], FIXTURE_RECORDS[1]],
			next_cursor: null
		});
		const search = vi.spyOn(appStore.api, 'search').mockResolvedValue({
			items: [FIXTURE_RECORDS[0]],
			next_cursor: null
		});

		component = mount(SearchView, { target: document.body });
		flushSync();

		await vi.waitFor(() => expect(getTimeline).toHaveBeenCalledTimes(1));
		await vi.waitFor(() => expect(document.querySelectorAll('.result-card')).toHaveLength(2));
		expect(document.body.textContent).toContain('Recent');
		expect(search).not.toHaveBeenCalled();

		const input = document.querySelector<HTMLInputElement>('[data-search-input]')!;
		input.value = 'heart';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();

		expect(document.querySelectorAll('.result-card')).toHaveLength(0);
		expect(document.querySelector('.empty-state')).toBeNull();
		await vi.waitFor(() => expect(search).toHaveBeenCalledTimes(1));
		await vi.waitFor(() => expect(document.querySelectorAll('.result-card')).toHaveLength(1));
	});

	it('keeps the original time range when paging and restarts once on an expired cursor', async () => {
		const now = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-24T08:30:00Z'));
		const timeline = vi.spyOn(appStore.api, 'getTimeline')
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[0]], next_cursor: 'older' })
			.mockRejectedValueOnce(new ApiClientError(409, 'cursor_expired', 'Expired'))
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[1]], next_cursor: null });
		component = mount(SearchView, { target: document.body });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.load-more')).toBeTruthy());
		now.mockReturnValue(Date.parse('2026-11-24T08:31:00Z'));
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		await vi.waitFor(() => expect(timeline).toHaveBeenCalledTimes(3));
		expect(timeline.mock.calls[1][0]).toEqual({ ...timeline.mock.calls[0][0], cursor: 'older' });
		expect(timeline.mock.calls[2][0].cursor).toBeUndefined();
		expect(document.querySelector('.notice-error')).toBeNull();
		expect(document.querySelectorAll('.result-card')).toHaveLength(1);
	});

	it('keeps the previous cursor and its date range together after a failed refresh', async () => {
		const now = vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-11-24T08:30:00Z'));
		const timeline = vi.spyOn(appStore.api, 'getTimeline')
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[0]], next_cursor: 'older' })
			.mockRejectedValueOnce(new Error('Offline'))
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[1]], next_cursor: null });
		component = mount(SearchView, { target: document.body });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.load-more')).toBeTruthy());
		now.mockReturnValue(Date.parse('2026-11-24T08:31:00Z'));
		appStore.refreshSignal++;
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('[role=alert]')).toBeTruthy());
		expect(timeline.mock.calls[1][0].end).not.toBe(timeline.mock.calls[0][0].end);
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		await vi.waitFor(() => expect(document.querySelectorAll('.result-card')).toHaveLength(2));
		expect(timeline.mock.calls[2][0]).toEqual({ ...timeline.mock.calls[0][0], cursor: 'older' });
	});

	it('retries the page that failed without losing earlier results', async () => {
		const timeline = vi.spyOn(appStore.api, 'getTimeline')
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[0]], next_cursor: 'older' })
			.mockRejectedValueOnce(new Error('Offline'))
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[1]], next_cursor: null });
		component = mount(SearchView, { target: document.body });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('.load-more')).toBeTruthy());
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		await vi.waitFor(() => expect(document.querySelector('[role=alert]')).toBeTruthy());
		expect(document.querySelectorAll('.result-card')).toHaveLength(1);
		document.querySelector<HTMLButtonElement>('[role=alert] button')!.click();
		await vi.waitFor(() => expect(timeline).toHaveBeenCalledTimes(3));
		expect(timeline.mock.calls[2][0]).toEqual(timeline.mock.calls[1][0]);
		await vi.waitFor(() => expect(document.querySelectorAll('.result-card')).toHaveLength(2));
	});

	it('shows a single retry state after a failed read and recovers in place', async () => {
		vi.spyOn(appStore.api, 'getTimeline').mockRejectedValueOnce(new Error('Offline'))
			.mockResolvedValueOnce({ items: [FIXTURE_RECORDS[0]], next_cursor: null });
		component = mount(SearchView, { target: document.body });
		flushSync();
		await vi.waitFor(() => expect(document.querySelector('[role=alert]')).toBeTruthy());
		expect(document.querySelector('.empty-state')).toBeNull();
		document.querySelector<HTMLButtonElement>('[role=alert] button')!.click();
		await vi.waitFor(() => expect(document.querySelector('.result-card')).toBeTruthy());
		expect(document.querySelector('[role=alert]')).toBeNull();
	});

	it('clamps recent records queries to one year anchored to now for multi-year archives with future events', async () => {
		const now = Date.parse('2026-12-09T12:00:00Z');
		vi.spyOn(Date, 'now').mockReturnValue(now);
		appStore.bootstrap = {
			...FIXTURE_BOOTSTRAP,
			timeline_bounds: { start: '1970-02-22T21:00:00Z', end: '2027-12-10T02:20:00Z' }
		};
		const getTimeline = vi.spyOn(appStore.api, 'getTimeline').mockResolvedValue({
			items: [FIXTURE_RECORDS[0]],
			next_cursor: null
		});

		component = mount(SearchView, { target: document.body });
		flushSync();

		await vi.waitFor(() => expect(getTimeline).toHaveBeenCalledTimes(1));
		const query = getTimeline.mock.calls[0][0];
		expect(Date.parse(query.end)).toBe(now + 1);
		expect(Date.parse(query.end) - Date.parse(query.start)).toBe(366 * 24 * 60 * 60 * 1000);
	});
});
