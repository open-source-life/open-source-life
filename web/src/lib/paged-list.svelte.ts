import { onDestroy } from 'svelte';
import { ApiClientError } from './api/client';
import { appStore } from './state/store.svelte';

type ReadPage<T> = (cursor: string | undefined, signal: AbortSignal) =>
	Promise<{ items: T[]; next_cursor: string | null }>;

/** A continuation belongs to the exact request that returned it, including
 * its time bounds and page size. Keep that pair until a replacement succeeds. */
export function pagedList<T>(pageSize: number, prepare: (limit: number) => ReadPage<T>) {
	let items = $state.raw<T[]>([]);
	let next = $state.raw<{ read: ReadPage<T>; cursor: string }>();
	let error = $state<string | null>(null);
	let loading = $state(true);
	let loadingMore = $state(false);
	let failedMore = $state(false);
	let key = '';
	let timer: ReturnType<typeof setTimeout>;
	let active: AbortController | undefined;
	let refreshPending = false;

	function cancel() {
		clearTimeout(timer);
		active?.abort();
		active = undefined;
		refreshPending = false;
	}
	onDestroy(cancel);

	function update(filters: unknown[], text: string) {
		const nextKey = JSON.stringify([text, ...filters]);
		if (key !== nextKey) {
			cancel();
			key = nextKey;
			items = [];
			next = undefined;
			error = null;
			loading = true;
			loadingMore = false;
		} else if (active) {
			// A background event must not interrupt a user paging through the list.
			refreshPending = true;
			return;
		}
		clearTimeout(timer);
		timer = setTimeout(() => load(false), text ? 180 : 0);
	}

	async function load(more: boolean, requested = items.length, showMorePlaceholder = more): Promise<void> {
		const continuation = more ? next : undefined;
		if (active || (more && !continuation)) return;
		clearTimeout(timer);
		const ctrl = new AbortController();
		active = ctrl;
		loading = true;
		loadingMore = showMorePlaceholder;
		error = null;
		failedMore = false;
		try {
			// Split long refreshes evenly to stay within the 500-row API limit.
			const target = Math.max(pageSize, requested);
			const batches = Math.ceil(target / 500);
			const limit = Math.ceil(target / batches);
			const read = continuation?.read ?? prepare(limit);
			let page = await read(continuation?.cursor, ctrl.signal);
			if (ctrl.signal.aborted) return;
			const rows = more ? [...items, ...page.items] : [...page.items];
			for (let offset = limit; !more && offset < target && page.next_cursor; offset += limit) {
				page = await read(page.next_cursor, ctrl.signal);
				if (ctrl.signal.aborted) return;
				rows.push(...page.items);
			}
			items = rows;
			next = page.next_cursor ? { read, cursor: page.next_cursor } : undefined;
		} catch (err) {
			if (ctrl.signal.aborted) return;
			if (more && err instanceof ApiClientError && err.code === 'cursor_expired') {
				active = undefined;
				// Include the requested extra page when starting over.
				return load(false, items.length + pageSize, true);
			}
			failedMore = more;
			error = appStore.describeError(err);
		} finally {
			if (active === ctrl) {
				active = undefined;
				loading = false;
				loadingMore = false;
				if (refreshPending) {
					refreshPending = false;
					void load(false);
				}
			}
		}
	}

	return {
		update,
		more: () => load(true),
		retry: () => load(failedMore),
		get items() { return items; },
		get loading() { return loading; },
		get loadingMore() { return loadingMore; },
		get error() { return error; },
		get canLoadMore() { return Boolean(next) && !failedMore; }
	};
}
