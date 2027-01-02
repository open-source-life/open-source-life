// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import { FIXTURE_BOOTSTRAP, FIXTURE_STREAMS } from '../api/fixtures';
import type { DevicePing, OperationResult, StreamDefinition } from '../api/types';
import {
	defaultIntervalTimer,
	formatIntervalCountdown,
	INTERVAL_TIMER_PREF_KEY,
	parseCaptureActionsParam
} from '../interval-timer';
import { appStore } from '../state/store.svelte';
import { TIME_STREAM_ID } from '../time-tracking';
import DevicePingDialog from './DevicePingDialog.svelte';
import IntervalTimerPanel from './IntervalTimerPanel.svelte';

const TIME_STREAM_DEF: StreamDefinition = {
	id: TIME_STREAM_ID,
	definition_version: 1,
	revision: 'time-def-v1',
	label: 'Time',
	schema_ref: 'time_entry.v1',
	origin: 'authored',
	fields: [
		{ path: 'title', label: 'Description', type: 'string', editable: true },
		{ path: 'start_time', label: 'Start', type: 'datetime', editable: true, required: true },
		{ path: 'end_time', label: 'End', type: 'datetime', editable: true }
	],
	filters: ['text', 'deleted'],
	capabilities: ['list', 'detail', 'history', 'search', 'create', 'update', 'delete', 'export'],
	behaviors: [{ kind: 'document', version: 1 }],
	display: { renderer: 'markdown', title_field: 'title', color: '#8957e5' }
};

let mounted: ReturnType<typeof mount>[] = [];
let savedPref: Record<string, unknown> = {};

beforeEach(() => {
	savedPref = {};
	vi.stubGlobal(
		'matchMedia',
		vi.fn().mockImplementation((query: string) => ({
			matches: query === '(prefers-reduced-motion: reduce)',
			media: query,
			addEventListener() {},
			removeEventListener() {}
		}))
	);

	appStore.ready = true;
	appStore.streams = [...FIXTURE_STREAMS, TIME_STREAM_DEF];
	appStore.registryVersion = FIXTURE_BOOTSTRAP.registry_version;
	appStore.bootstrap = {
		...FIXTURE_BOOTSTRAP,
		owner: true,
		capabilities: { ...FIXTURE_BOOTSTRAP.capabilities, edit: true }
	};
	appStore.timeTracker.reset();
	appStore.timeTracker.intervalTimer = defaultIntervalTimer();

	vi.spyOn(appStore.api, 'getCollectionItems').mockResolvedValue({ items: [], next_cursor: null });
	vi.spyOn(appStore.api, 'getPreferences').mockImplementation(async () => ({ ...savedPref }));
	vi.spyOn(appStore.api, 'applyOperation').mockImplementation(async (op): Promise<OperationResult> => {
		if (op.kind === 'preferences.update' && op.item_id === INTERVAL_TIMER_PREF_KEY) {
			savedPref[INTERVAL_TIMER_PREF_KEY] = { revision: op.id, value: op.payload };
		}
		return { operation_id: op.id, status: 'accepted', revision: op.id };
	});
});

afterEach(async () => {
	for (const c of mounted.splice(0)) {
		await unmount(c);
	}
	appStore.timeTracker.destroy();
	vi.restoreAllMocks();
	vi.unstubAllGlobals();
	document.body.replaceChildren();
});

describe('IntervalTimerPanel & DevicePingDialog', () => {
	it('parses capture combinations ordering note last and formats countdowns', () => {
		expect(parseCaptureActionsParam('note,mood,audio')).toEqual(['audio', 'mood', 'note']);
		expect(parseCaptureActionsParam('video,video,invalid')).toEqual(['video']);
		expect(formatIntervalCountdown(5 * 60_000)).toBe('5:00');
		expect(formatIntervalCountdown(65_000)).toBe('1:05');
	});

	it('lets the user pick any capture combination, set N minutes, start, update live, and stop', async () => {
		mounted.push(mount(IntervalTimerPanel, { target: document.body }));
		flushSync();

		const byText = (label: string) =>
			Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
				(b) => b.textContent?.trim() === label
			)!;

		// Default has Audio selected; add Mood to form Audio + Mood combination.
		expect(byText('Audio').getAttribute('aria-pressed')).toBe('true');
		expect(byText('Mood').getAttribute('aria-pressed')).toBe('false');
		byText('Mood').click();
		flushSync();
		expect(byText('Mood').getAttribute('aria-pressed')).toBe('true');

		// Set custom interval minutes (e.g. 7 minutes).
		const minsInput = document.querySelector<HTMLInputElement>('[aria-label="Interval minutes"]')!;
		minsInput.value = '7';
		minsInput.dispatchEvent(new Event('input', { bubbles: true }));
		minsInput.dispatchEvent(new Event('blur', { bubbles: true }));
		flushSync();

		// Start the infinity interval timer.
		byText('Start').click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.intervalRunning).toBe(true);
			expect(appStore.timeTracker.intervalBusy).toBe(false);
		});
		flushSync();

		expect(appStore.timeTracker.intervalTimer.intervalMinutes).toBe(7);
		expect(appStore.timeTracker.intervalTimer.actions).toEqual(['audio', 'mood']);
		expect(document.body.textContent).toContain('Every 7 min');

		// Switching preset to 5m while running updates the live preference immediately.
		byText('5m').click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.intervalTimer.intervalMinutes).toBe(5);
			expect(appStore.timeTracker.intervalBusy).toBe(false);
		});
		flushSync();

		// Stop disables the infinity timer while remembering the last combination.
		byText('Stop').click();
		await vi.waitFor(() => {
			expect(appStore.timeTracker.intervalRunning).toBe(false);
			expect(appStore.timeTracker.intervalBusy).toBe(false);
		});
		expect(appStore.timeTracker.intervalTimer.actions).toEqual(['audio', 'mood']);
		expect(appStore.timeTracker.intervalTimer.intervalMinutes).toBe(5);
	});

	it('presents incoming interval DevicePing and invokes capture action_path on primary click', async () => {
		const ping: DevicePing = {
			id: 'interval_it_1_1',
			title: 'Audio · Mood',
			message: 'Audio · Mood',
			options: ['Start', 'Skip', 'Stop timer'],
			caller: 'Every 5 min',
			action_path: '/?capture=audio,mood',
			timer_id: 'it_1',
			status: 'ringing',
			active: true,
			duration_seconds: 90,
			created_at: new Date().toISOString(),
			updated_at: new Date().toISOString(),
			expires_at: new Date(Date.now() + 90_000).toISOString()
		};

		vi.spyOn(appStore.api, 'getActivePings').mockResolvedValue({ items: [ping] });
		const respondSpy = vi.spyOn(appStore.api, 'respondDevicePing').mockResolvedValue({
			...ping,
			status: 'acknowledged',
			active: false,
			selected_option: 'Start'
		});
		const onActionPath = vi.fn();

		mounted.push(mount(DevicePingDialog, { target: document.body, props: { onActionPath } }));
		flushSync();

		await vi.waitFor(() => expect(document.body.textContent).toContain('Every 5 min'));
		expect(document.body.textContent).toContain('Audio · Mood');

		const startBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.ping-option-btn')).find(
			(b) => b.textContent?.trim() === 'Start'
		)!;
		startBtn.click();

		await vi.waitFor(() => expect(respondSpy).toHaveBeenCalledTimes(1));
		expect(respondSpy).toHaveBeenCalledWith(
			'interval_it_1_1',
			expect.objectContaining({ status: 'acknowledged', selected_option: 'Start' })
		);
		expect(onActionPath).toHaveBeenCalledWith('/?capture=audio,mood');
	});

	it('requests browser notification permission on interval start and posts/closes notification for pings', async () => {
		const requestPermission = vi.fn().mockResolvedValue('granted');
		const created: Array<{ title: string; options?: NotificationOptions; close: ReturnType<typeof vi.fn> }> = [];
		class MockNotification {
			static permission: NotificationPermission = 'default';
			static requestPermission = requestPermission;
			onclick: (() => void) | null = null;
			close = vi.fn();
			constructor(title: string, options?: NotificationOptions) {
				created.push({ title, options, close: this.close });
			}
		}
		vi.stubGlobal('Notification', MockNotification);

		mounted.push(mount(IntervalTimerPanel, { target: document.body }));
		flushSync();

		const startBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('button')).find(
			(b) => b.textContent?.trim() === 'Start'
		)!;
		startBtn.click();
		await vi.waitFor(() => expect(requestPermission).toHaveBeenCalledTimes(1));

		// Simulate granted permission and an incoming calling/timer ping.
		MockNotification.permission = 'granted';
		const ping: DevicePing = {
			id: 'interval_it_2_1',
			title: 'Audio · Mood',
			message: 'Audio · Mood',
			options: ['Start', 'Skip', 'Stop timer'],
			caller: 'Every 5 min',
			action_path: '/?capture=audio,mood',
			timer_id: 'it_2',
			status: 'ringing',
			active: true,
			duration_seconds: 90,
			created_at: new Date().toISOString(),
			updated_at: new Date().toISOString(),
			expires_at: new Date(Date.now() + 90_000).toISOString()
		};
		vi.spyOn(appStore.api, 'getActivePings').mockResolvedValue({ items: [ping] });
		vi.spyOn(appStore.api, 'respondDevicePing').mockResolvedValue({
			...ping,
			status: 'acknowledged',
			active: false,
			selected_option: 'Skip'
		});

		mounted.push(mount(DevicePingDialog, { target: document.body }));
		flushSync();

		await vi.waitFor(() => expect(created).toHaveLength(1));
		expect(created[0].title).toBe('Every 5 min');
		expect(created[0].options).toEqual(
			expect.objectContaining({
				body: 'Audio · Mood',
				tag: 'interval_it_2_1',
				requireInteraction: true
			})
		);

		const skipBtn = Array.from(document.querySelectorAll<HTMLButtonElement>('.ping-option-btn')).find(
			(b) => b.textContent?.trim() === 'Skip'
		)!;
		skipBtn.click();
		await vi.waitFor(() => expect(created[0].close).toHaveBeenCalledTimes(1));
	});
});
