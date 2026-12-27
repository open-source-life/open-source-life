// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { ApiClientError } from '../api/client';
import { FIXTURE_ITEMS, FIXTURE_STREAMS } from '../api/fixtures';
import type { ItemPage } from '../api/types';
import { appStore } from '../state/store.svelte';
import CollectionView from './CollectionView.svelte';

let component: ReturnType<typeof mount> | undefined;
const notes = Array.from({ length: 51 }, (_, i) => ({ ...FIXTURE_ITEMS[0], id: 'note-' + i }));

beforeEach(() => {
	appStore.streams = [...FIXTURE_STREAMS];
});

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

function openNotes() {
	component = mount(CollectionView, { target: document.body, props: { streamId: 'notes' } });
	flushSync();
}

describe('CollectionView', () => {
	it('completes Load more in one click even when an import expires the cursor', async () => {
		const read = vi.spyOn(appStore.api, 'getCollectionItems')
			.mockResolvedValueOnce({ items: notes.slice(0, 50), next_cursor: 'older' })
			.mockRejectedValueOnce(new ApiClientError(409, 'cursor_expired', 'Expired'))
			.mockImplementationOnce(async (_, query) => ({
				items: notes.slice(0, query?.limit), next_cursor: null
			}));
		openNotes();
		await vi.waitFor(() => expect(document.querySelector('.load-more')).toBeTruthy());
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(3));
		expect(read.mock.calls[2][1]).toMatchObject({ limit: 100, cursor: undefined });
		expect(document.querySelectorAll('.item-row')).toHaveLength(51);
	});

	it('combines refresh events during Load more and keeps the expanded list', async () => {
		let finish!: (page: ItemPage) => void;
		const read = vi.spyOn(appStore.api, 'getCollectionItems')
			.mockResolvedValueOnce({ items: notes.slice(0, 50), next_cursor: 'older' })
			.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }))
			.mockResolvedValueOnce({ items: notes, next_cursor: 'after-refresh' })
			.mockResolvedValueOnce({ items: [], next_cursor: null });
		openNotes();
		await vi.waitFor(() => expect(document.querySelector('.load-more')).toBeTruthy());
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		appStore.refreshSignal++;
		flushSync();
		appStore.refreshSignal++;
		flushSync();
		expect(read.mock.calls[1][2]?.aborted).toBe(false);
		expect(document.querySelectorAll('.item-row')).toHaveLength(50);
		expect(document.querySelector('.sk-collection-rows')).toBeTruthy();
		expect(document.body.textContent).not.toContain('Loading');
		finish({ items: notes.slice(50), next_cursor: null });
		await vi.waitFor(() => expect(document.querySelectorAll('.item-row')).toHaveLength(51));
		expect(read).toHaveBeenCalledTimes(3);
		expect(read.mock.calls[2][1]).toMatchObject({ limit: 51, cursor: undefined });
		document.querySelector<HTMLButtonElement>('.load-more')!.click();
		expect(read.mock.calls[3][1]).toEqual({ ...read.mock.calls[2][1], cursor: 'after-refresh' });
	});

	it('ignores a late response from a previous filter and cancels pending reads on close', async () => {
		let finish!: (page: ItemPage) => void;
		const read = vi.spyOn(appStore.api, 'getCollectionItems')
			.mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }))
			.mockResolvedValueOnce({ items: [], next_cursor: null })
			.mockImplementationOnce(() => new Promise(() => {}));
		openNotes();
		await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(1));
		const input = document.querySelector<HTMLInputElement>('input[type=search]')!;
		input.value = 'unmatched';
		input.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		expect(read.mock.calls[0][2]?.aborted).toBe(true);
		await vi.waitFor(() => expect(document.querySelector('.empty-state')).toBeTruthy());
		finish({ items: notes, next_cursor: null });
		await Promise.resolve();
		flushSync();
		expect(document.querySelectorAll('.item-row')).toHaveLength(0);
		expect(read.mock.calls[1][1]?.q).toBe('unmatched');
		appStore.refreshSignal++;
		flushSync();
		await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(3));
		await unmount(component!);
		component = undefined;
		expect(read.mock.calls[2][2]?.aborted).toBe(true);
	});
});
