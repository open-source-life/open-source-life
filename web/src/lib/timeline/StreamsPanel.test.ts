// @vitest-environment happy-dom
import { afterEach, describe, expect, it } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import StreamsPanel from '../components/StreamsPanel.svelte';
import { FIXTURE_STREAMS } from '../api/fixtures';
import { appStore } from '../state/store.svelte';
import { defaultPreferences } from './preferences';

let panel: ReturnType<typeof mount>;
afterEach(async () => {
	await unmount(panel);
	appStore.streams = [];
	appStore.preferences = defaultPreferences();
	document.body.replaceChildren();
});

describe('Timeline column settings', () => {
	it('keeps long lists unmounted outside Columns until the user opens them', () => {
		appStore.streams = FIXTURE_STREAMS;
		panel = mount(StreamsPanel, { target: document.body });
		flushSync();
		expect(document.querySelector('.stream-row')).toBeNull();
		const picker = document.querySelector('details')!;
		picker.open = true;
		picker.dispatchEvent(new Event('toggle'));
		flushSync();
		expect(document.querySelector('[aria-label="Pin Notes"]')).not.toBeNull();
		const search = document.querySelector<HTMLInputElement>('[aria-label="Filter columns"]')!;
		search.value = 'no such column';
		search.dispatchEvent(new Event('input'));
		flushSync();
		expect(document.querySelector('.stream-row')).toBeNull();
		expect(document.querySelector('[role="status"]')?.textContent).toContain('No matching columns');
	});

	it('opens from Columns and accurately shows metrics hidden with their source', () => {
		appStore.streams = [{
			...FIXTURE_STREAMS[0], id: 'watch', label: 'Watch',
			metrics: [{ key: 'heartrate', label: 'Heart rate', group: 'pulse', unit: 'bpm', aggregate: 'mean' }]
		}];
		appStore.preferences = { ...defaultPreferences(), view: 'columns', hiddenColumns: ['watch'] };
		panel = mount(StreamsPanel, { target: document.body });
		flushSync();
		const row = document.querySelector('[aria-label="Pin Heart rate"]')!.closest('li')!;
		const control = row.querySelector('input')!;
		expect(control.disabled).toBe(true);
		expect(control.checked).toBe(false);
		expect(row.textContent).toContain('Watch · Hidden');
		appStore.preferences.hiddenColumns = [];
		flushSync();
		expect(control.disabled).toBe(false);
		expect(control.checked).toBe(true);
	});
});
