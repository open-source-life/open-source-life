// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_STREAMS } from '../api/fixtures';
import type { ProcessingJob, ProcessingStatus } from '../api/types';
import { appStore } from '../state/store.svelte';
import ProcessingPanel from './ProcessingPanel.svelte';

let component: ReturnType<typeof mount> | undefined;

afterEach(async () => {
	if (component) {
		await unmount(component);
		component = undefined;
	}
	vi.restoreAllMocks();
	vi.useRealTimers();
	document.body.replaceChildren();
});

function expand(index = 0) {
	const details = document.querySelectorAll('details')[index];
	details.open = true;
	details.dispatchEvent(new Event('toggle'));
	flushSync();
}

function job(overrides: Partial<ProcessingJob>): ProcessingJob {
	return {
		id: 'j1',
		label: 'Worker',
		kind: 'local',
		state: 'idle',
		detail: '',
		progress: 0,
		paused: false,
		last_success: '2026-11-24T08:03:43Z',
		execution_host: 'ff893e0d39d3ab22ca21b4378cb6aaab',
		daily_limit: 0,
		next_attempt: 0,
		...overrides
	};
}

describe('ProcessingPanel', () => {
	it('stays minimal, hides host hashes and idle clutter, and supports pause/retry', async () => {
		const status: ProcessingStatus = {
			host: 'ff893e0d39d3ab22ca21b4378cb6aaab',
			jobs: [
				job({ id: 'media', label: 'Audio and video discovery', state: 'running', detail: 'Scanning batch' }),
				job({ id: 'zen', label: 'ZenMoney', state: 'connection-required', detail: 'Needs login' }),
				...Array.from({ length: 6 }, (_, i) =>
					job({ id: `idle-${i}`, label: `Source ${i + 1}`, state: 'idle' })
				),
				job({ id: 'summaries', label: 'Summaries', state: 'idle', daily_limit: 12 })
			]
		};

		const read = vi.spyOn(appStore.api, 'getProcessing').mockResolvedValue(status);
		const sources = vi.spyOn(appStore.api, 'getSources').mockResolvedValue({ items: [] });
		const agents = vi.spyOn(appStore.api, 'getAgents').mockResolvedValue({ items: [] });
		const controlSpy = vi.spyOn(appStore.api, 'controlProcessing').mockResolvedValue({});

		component = mount(ProcessingPanel, { target: document.body });
		flushSync();

		await vi.waitFor(() => {
			expect(document.body.textContent).toContain('1 issue');
		});

		const details = document.querySelector('details')!;
		expect(details.open).toBe(false);

		expect(document.body.querySelector('.proc-list')).toBeNull();
		expand();
		expect(read).toHaveBeenCalledTimes(1);
		expect(sources).not.toHaveBeenCalled();
		expect(agents).not.toHaveBeenCalled();

		// Must not display raw hex host ID or repeated "This host" noise
		expect(document.body.textContent).not.toContain('ff893e0d39d3ab22ca21b4378cb6aaab');
		expect(document.body.textContent).not.toContain('This host');
		expect(document.body.textContent).toContain('ZenMoney');
		expect(document.body.textContent).toContain('Audio and video discovery');
		expect(document.body.textContent).toContain('Show 7 idle');

		// Pause running job
		const pauseBtn = document.querySelector<HTMLButtonElement>(
			'button[aria-label="Pause Audio and video discovery"]'
		)!;
		pauseBtn.click();
		flushSync();
		expect(pauseBtn.disabled).toBe(true);
		await vi.waitFor(() => {
			expect(controlSpy).toHaveBeenCalledWith('media', 'pause');
			expect(pauseBtn.disabled).toBe(false);
		});

		// Retry failing job
		const retryBtn = document.querySelector<HTMLButtonElement>('button[aria-label="Retry ZenMoney"]')!;
		retryBtn.click();
		await vi.waitFor(() => {
			expect(controlSpy).toHaveBeenCalledWith('zen', 'retry');
		});
		expand(1);
		expect(sources).toHaveBeenCalledTimes(1);
		expect(agents).toHaveBeenCalledTimes(1);
	});

	it('replaces a failed skeleton with a usable refresh and keeps existing rows after a later error', async () => {
		const read = vi.spyOn(appStore.api, 'getProcessing').mockRejectedValue(new Error('Offline'));
		component = mount(ProcessingPanel, { target: document.body });
		flushSync();
		expand();
		await vi.waitFor(() => expect(document.querySelector('[role=alert]')?.textContent).toContain('Offline'));
		expect(document.querySelector('[aria-label="Loading workers"]')).toBeNull();
		read.mockResolvedValueOnce({ host: '', jobs: [job({ label: 'Discovery' })] });
		document.querySelector<HTMLButtonElement>('[role=alert] button')!.click();
		await vi.waitFor(() => expect(document.body.textContent).toContain('Discovery'));
		document.dispatchEvent(new Event('visibilitychange'));
		await vi.waitFor(() => expect(document.querySelector('[role=alert]')?.textContent).toContain('Offline'));
		expect(document.body.textContent).toContain('Discovery');
	});

	it('does not overlap reads or poll when hidden and cancels pending requests on unmount', async () => {
		vi.useFakeTimers();
		const read = vi.spyOn(appStore.api, 'getProcessing')
			.mockResolvedValueOnce({ host: '', jobs: [] })
			.mockImplementation(() => new Promise(() => {}));
		component = mount(ProcessingPanel, { target: document.body });
		flushSync();
		expand();
		await vi.advanceTimersByTimeAsync(1);
		const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
		await vi.advanceTimersByTimeAsync(10000);
		expect(read).toHaveBeenCalledTimes(1);
		hidden.mockReturnValue(false);
		document.dispatchEvent(new Event('visibilitychange'));
		await vi.advanceTimersByTimeAsync(15000);
		expect(read).toHaveBeenCalledTimes(2);
		const signal = read.mock.calls[1][0];
		await unmount(component);
		component = undefined;
		expect(signal?.aborted).toBe(true);
	});

	it('refreshes an untouched allowance and preserves unsaved input', async () => {
		const status = (daily_limit: number) => ({ host: '', jobs: [job({ id: 'summaries', daily_limit })] });
		vi.spyOn(appStore.api, 'getProcessing')
			.mockResolvedValueOnce(status(9))
			.mockResolvedValueOnce(status(15))
			.mockResolvedValue(status(20));
		component = mount(ProcessingPanel, { target: document.body });
		flushSync();
		expand();
		const input = () => document.querySelector<HTMLInputElement>('#proc-daily-limit')!;
		await vi.waitFor(() => expect(input().value).toBe('9'));
		document.dispatchEvent(new Event('visibilitychange'));
		await vi.waitFor(() => expect(input().value).toBe('15'));
		input().value = '8';
		input().dispatchEvent(new Event('input'));
		document.dispatchEvent(new Event('visibilitychange'));
		await Promise.resolve();
		flushSync();
		expect(input().value).toBe('8');
	});

	it('shows only grantable sources and keeps a newly created key visible if reloading fails', async () => {
		appStore.streams = FIXTURE_STREAMS;
		vi.spyOn(appStore.api, 'getProcessing').mockResolvedValue({ host: '', jobs: [] });
		vi.spyOn(appStore.api, 'getAgents').mockResolvedValueOnce({ items: [] }).mockRejectedValue(new Error('Offline'));
		vi.spyOn(appStore.api, 'getSources').mockResolvedValue({ items: [
			{ id: 'x-posts', name: 'X posts', kind: 'agent', interval: 1800, freshness: 'fresh' },
			{ id: 'calendar', name: 'Calendar', kind: 'collector', interval: 60, freshness: 'fresh' },
			{ id: 'external', name: 'External', kind: 'external', interval: 60, freshness: 'fresh' }
		] });
		const create = vi.spyOn(appStore.api, 'createAgent').mockResolvedValue({ token: 'test-key' });
		component = mount(ProcessingPanel, { target: document.body });
		flushSync();
		expand(1);
		await vi.waitFor(() => expect(document.querySelector('form')).not.toBeNull());
		const input = (id: string) => document.querySelector<HTMLInputElement>(`input[value="${id}"]`);
		expect(input('external')).toBeNull();
		expect(input('x-posts')?.checked).toBe(false);

		// Select all / Clear works for Sources directly without nested accordions
		const selectAllBtns = Array.from(document.querySelectorAll<HTMLButtonElement>('.text-pill'));
		selectAllBtns[0].click();
		flushSync();
		expect(input('x-posts')?.checked).toBe(true);
		expect(input('calendar')?.checked).toBe(true);
		selectAllBtns[0].click();
		flushSync();
		expect(input('x-posts')?.checked).toBe(false);

		const nameInput = document.querySelector<HTMLInputElement>('input[placeholder="Agent name"]')!;
		nameInput.value = 'Assistant';
		nameInput.dispatchEvent(new Event('input'));
		input('calendar')!.click();
		input('notes')!.click();
		flushSync();
		document.querySelector('form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() => expect(document.querySelector('textarea')?.value).toBe('test-key'));
		expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: 'Assistant', sources: ['calendar'], streams: ['notes'] }));
		expect(document.body.textContent).toContain('Offline');
		expect(document.querySelector('form')).toBeNull();

		const mcpDetails = Array.from(document.querySelectorAll('details')).find(el =>
			el.querySelector(':scope > summary')?.textContent?.includes('MCP setup')
		)!;
		expect(mcpDetails).toBeTruthy();
		mcpDetails.open = true;
		mcpDetails.dispatchEvent(new Event('toggle'));
		flushSync();
		expect(mcpDetails.textContent).toContain('/mcp');
		expect(mcpDetails.textContent).toContain('open-source-life');
		expect(mcpDetails.textContent).toContain('test-key');
	});

	it('manages external collector scripts through the Collectors panel with script-defined env vars only', async () => {
		vi.spyOn(appStore.api, 'getProcessing').mockResolvedValue({ host: '', jobs: [] });
		const getCollectors = vi.spyOn(appStore.api, 'getCollectors').mockResolvedValue({
			directory: '/data/collectors',
			items: [
				{ id: 'weather', name: 'Weather', script: 'weather.py', interval: 600, paused: false, suggested_secrets: ['WEATHER_API_KEY'] }
			]
		});
		const reloadCollectors = vi.spyOn(appStore.api, 'reloadCollectors').mockResolvedValue({
			directory: '/data/collectors',
			items: [
				{ id: 'weather', name: 'Weather', script: 'weather.py', interval: 600, paused: false, suggested_secrets: ['WEATHER_API_KEY'] }
			]
		});
		const saveSecrets = vi.spyOn(appStore.api, 'saveCollectorSecrets').mockResolvedValue({
			status: 'saved',
			id: 'weather',
			secret_keys: ['WEATHER_API_KEY']
		});
		const createCollector = vi.spyOn(appStore.api, 'createCollector').mockResolvedValue({
			id: 'notes-sync',
			name: 'Notes Sync',
			script: 'notes-sync.py',
			interval: 300,
			paused: false
		});
		const updateCollector = vi.spyOn(appStore.api, 'updateCollector').mockResolvedValue({
			id: 'weather',
			name: 'Weather',
			script: 'weather.py',
			interval: 600,
			paused: true
		});
		const deleteCollector = vi.spyOn(appStore.api, 'deleteCollector').mockResolvedValue({ status: 'deleted', id: 'weather' });

		component = mount(ProcessingPanel, { target: document.body });
		flushSync();
		expand(2);

		await vi.waitFor(() => expect(document.body.textContent).toContain('Weather'));
		expect(getCollectors).toHaveBeenCalledTimes(1);
		expect(document.body.textContent).toContain('/data/collectors');

		// Secrets panel exposes only script-defined env vars (never a free ENV_VAR_NAME field)
		const secretsBtn = document.querySelector<HTMLButtonElement>('button[aria-label="Secrets for Weather"]')!;
		await vi.waitFor(() => expect(secretsBtn.disabled).toBe(false));
		secretsBtn.click();
		flushSync();
		expect(document.querySelector('input[placeholder="ENV_VAR_NAME"]')).toBeNull();
		expect(document.body.textContent).toContain('WEATHER_API_KEY');
		const secretInput = document.querySelector<HTMLInputElement>('.coll-secrets input[type="password"]')!;
		secretInput.value = 'secret-123';
		secretInput.dispatchEvent(new Event('input', { bubbles: true }));
		flushSync();
		document.querySelector('form.coll-secrets')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() =>
			expect(saveSecrets).toHaveBeenCalledWith('weather', { set: { WEATHER_API_KEY: 'secret-123' } })
		);

		const reloadBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find((b) => b.textContent?.trim() === 'Reload')!;
		await vi.waitFor(() => expect(reloadBtn.disabled).toBe(false));
		reloadBtn.click();
		await vi.waitFor(() => expect(reloadCollectors).toHaveBeenCalledTimes(1));

		const addBtn = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Add')!;
		await vi.waitFor(() => expect(addBtn.disabled).toBe(false));
		addBtn.click();
		flushSync();
		const idInput = document.querySelector<HTMLInputElement>('input[placeholder="my-collector"]')!;
		idInput.value = 'notes-sync';
		idInput.dispatchEvent(new Event('input'));
		const nameInput = document.querySelector<HTMLInputElement>('input[placeholder="My Collector"]')!;
		nameInput.value = 'Notes Sync';
		nameInput.dispatchEvent(new Event('input'));
		flushSync();
		document.querySelector('form.coll-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
		await vi.waitFor(() =>
			expect(createCollector).toHaveBeenCalledWith(
				expect.objectContaining({ id: 'notes-sync', name: 'Notes Sync', interval: 300 })
			)
		);
		await vi.waitFor(() => expect(document.querySelector('form.coll-form')).toBeNull());

		const pauseBtn = document.querySelector<HTMLButtonElement>('button[aria-label="Pause Weather"]')!;
		await vi.waitFor(() => expect(pauseBtn.disabled).toBe(false));
		pauseBtn.click();
		await vi.waitFor(() => expect(updateCollector).toHaveBeenCalledWith('weather', { enabled: false }));

		const removeBtn = document.querySelector<HTMLButtonElement>('button[aria-label="Remove Weather"]')!;
		await vi.waitFor(() => expect(removeBtn.disabled).toBe(false));
		removeBtn.click();
		await vi.waitFor(() => expect(deleteCollector).toHaveBeenCalledWith('weather'));
	});
});
