// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import Page from '../routes/+page.svelte';
import Sidebar from './components/Sidebar.svelte';
import SidebarContent from './components/SidebarContent.svelte';
import type { SidebarRoute } from './state/url';
import { appStore } from './state/store.svelte';
import { defaultPreferences } from './timeline/preferences';
import { FIXTURE_BOOTSTRAP, FIXTURE_ITEMS, FIXTURE_RECORDS, FIXTURE_STREAMS } from './api/fixtures';

// Fail the first network request, then import the real component on retry.
const attempt = vi.hoisted(() => vi.fn());
vi.mock('./lazy-view.svelte', async (original) => {
	const { lazyView } = await original<typeof import('./lazy-view.svelte')>();
	return { lazyView: (load: () => Promise<unknown>) => lazyView(() => attempt(load)) };
});

let component: ReturnType<typeof mount>;
beforeEach(() => {
	attempt.mockReset().mockImplementation(load => load()).mockRejectedValueOnce(new Error('chunk unavailable'));
	vi.spyOn(appStore, 'init').mockResolvedValue();
	vi.spyOn(appStore, 'loadTimelineRange').mockResolvedValue();
	vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: null });
	appStore.bootstrap = { ...FIXTURE_BOOTSTRAP, owner: true };
	appStore.ready = true;
	appStore.streams = FIXTURE_STREAMS;
	appStore.preferences = defaultPreferences();
});
afterEach(async () => {
	if (component) await unmount(component);
	appStore.bootstrap = null;
	appStore.ready = false;
	appStore.streams = [];
	appStore.sidebarStack = [];
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

async function retryView(container: string, label: string, skeleton: string) {
	const alert = () => document.querySelector(`${container} [role="alert"]`);
	await vi.waitFor(() => expect(alert()?.textContent).toContain(label));
	expect(attempt).toHaveBeenCalledTimes(1);
	const retry = alert()!.querySelector('button')!;
	retry.click();
	retry.click();
	flushSync();
	expect(attempt).toHaveBeenCalledTimes(2);
	expect(alert()).toBeNull();
	expect(document.querySelector(`${container} ${skeleton}`)).not.toBeNull();
}

describe('lazy views', () => {
	it('keeps the sidebar open after a failed panel import', async () => {
		appStore.sidebarStack = [{ kind: 'streams' }];
		component = mount(Sidebar, { target: document.body });
		flushSync();
		await retryView('.sb-body', 'this panel', '.sk-rows');
		await vi.waitFor(() => expect(document.querySelector('.sb-body .streams-panel')).not.toBeNull());
		expect(appStore.sidebar.kind).toBe('streams');
	});

	it.each(['timeline', 'columns'] as const)('shares %s prefetch and recovers in the current workspace', async view => {
		appStore.preferences.view = view;
		component = mount(Page, { target: document.body });
		flushSync();
		const panel = '.pager-slide[aria-hidden="false"]';
		await retryView(panel, view === 'timeline' ? 'Timeline' : 'Columns', view === 'timeline' ? '.sk-feed' : '.sk-columns');
		const target = view === 'timeline' ? '.timeline-feed' : '.osl-tl-viewport';
		await vi.waitFor(() => expect(document.querySelector(`${panel} ${target}`)).not.toBeNull(), { timeout: 4000 });
		expect(appStore.init).toHaveBeenCalledOnce();
		expect(appStore.preferences.view).toBe(view);
	});

	it.each(['item', 'record'] as const)('keeps the requested %s through a failed detail import', async kind => {
		const item = FIXTURE_ITEMS[0], record = FIXTURE_RECORDS[0];
		const getItem = vi.spyOn(appStore.api, 'getItem').mockResolvedValue(item);
		const getRecord = vi.spyOn(appStore.api, 'getRecord').mockResolvedValue(record);
		vi.spyOn(appStore.api, 'getItemHistory').mockResolvedValue({ items: [], next_cursor: null });
		vi.spyOn(appStore.api, 'getRecordHistory').mockResolvedValue({ items: [], next_cursor: null });
		const route: SidebarRoute = kind === 'item'
			? { kind, itemId: item.id }
			: { kind, recordId: record.id, streamId: record.stream_id };
		component = mount(SidebarContent, { target: document.body, props: { route } });
		flushSync();
		await retryView('body', 'details', '.sk-detail');
		const read = kind === 'item' ? getItem : getRecord;
		await vi.waitFor(() => expect(read.mock.calls[0]?.[0]).toBe(kind === 'item' ? item.id : record.id), { timeout: 4000 });
	});
});
