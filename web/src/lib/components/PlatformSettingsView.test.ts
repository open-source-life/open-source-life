// @vitest-environment happy-dom
import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushSync, mount, unmount } from 'svelte';
import PlatformSettingsView from './PlatformSettingsView.svelte';

let component: ReturnType<typeof mount> | undefined;

interface TestWindow {
	AndroidBridge?: Record<string, unknown>;
	webkit?: { messageHandlers?: { oslPlatform?: { postMessage: (msg: Record<string, unknown>) => void } } };
	__oslPlatformState?: unknown;
	__oslPlatformStateChanged?: (raw: unknown) => void;
}

const win = window as unknown as TestWindow;

afterEach(async () => {
	if (component) await unmount(component);
	component = undefined;
	delete win.AndroidBridge;
	delete win.webkit;
	delete win.__oslPlatformState;
	delete win.__oslPlatformStateChanged;
	vi.restoreAllMocks();
	document.body.replaceChildren();
});

describe('PlatformSettingsView', () => {
	it('renders nothing on plain web browsers without a native shell bridge', () => {
		component = mount(PlatformSettingsView, { target: document.body });
		flushSync();
		expect(document.querySelector('section.platform-card')).toBeNull();
	});

	it('renders minimal Android app controls without duplicating launcher settings and syncs live OS updates', () => {
		let androidState = {
			platform: 'android',
			timerNotification: true,
			liveNotificationsSupported: true,
			liveNotifications: false,
			localNode: true
		};

		const bridge = {
			getPlatformState: vi.fn(() => JSON.stringify(androidState)),
			setTimerNotificationEnabled: vi.fn(),
			openLiveNotificationSettings: vi.fn(),
			openConnectionSettings: vi.fn(),
			openAppSettings: vi.fn()
		};
		win.AndroidBridge = bridge;

		component = mount(PlatformSettingsView, { target: document.body });
		flushSync();

		const section = document.querySelector('section[aria-label="Android"]');
		expect(section).not.toBeNull();
		expect(section?.textContent).not.toContain('Default home app');
		expect(section?.textContent).not.toContain('Home apps');
		expect(section?.textContent).not.toContain('App usage access');
		expect(section?.textContent).not.toContain('Open launcher');

		const switches = Array.from(document.querySelectorAll<HTMLInputElement>('input[role="switch"]'));
		expect(switches).toHaveLength(1);
		const [timerSwitch] = switches;
		expect(timerSwitch.checked).toBe(true);

		// Stopwatch notification toggle forwards desired boolean without faking state before OS confirms.
		timerSwitch.click();
		flushSync();
		expect(bridge.setTimerNotificationEnabled).toHaveBeenCalledWith(false);
		expect(timerSwitch.checked).toBe(true);

		// Action rows & buttons invoke corresponding AndroidBridge methods.
		const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>('button'));
		buttons.find((b) => b.textContent?.includes('Live notifications'))!.click();
		buttons.find((b) => b.textContent?.includes('Connection'))!.click();
		buttons.find((b) => b.textContent?.includes('App settings'))!.click();

		expect(bridge.openLiveNotificationSettings).toHaveBeenCalledTimes(1);
		expect(bridge.openConnectionSettings).toHaveBeenCalledTimes(1);
		expect(bridge.openAppSettings).toHaveBeenCalledTimes(1);

		// Once Live notifications / Now Bar permission is granted, the extra setup row hides cleanly.
		androidState = { ...androidState, timerNotification: false, liveNotifications: true };
		win.__oslPlatformStateChanged?.(androidState);
		flushSync();
		expect(timerSwitch.checked).toBe(false);
		expect(section?.textContent).not.toContain('Live notifications');
	});

	it('renders macOS controls and dispatches WebKit messages', () => {
		const postMessage = vi.fn();
		win.webkit = { messageHandlers: { oslPlatform: { postMessage } } };
		win.__oslPlatformState = {
			platform: 'macos',
			menuBarStopwatch: true,
			launchAtLogin: false,
			launchAtLoginSupported: true,
			launchAtLoginRequiresApproval: false,
			dataDir: '/Users/test/Library/Application Support/open-source-life'
		};

		component = mount(PlatformSettingsView, { target: document.body });
		flushSync();

		expect(postMessage).toHaveBeenCalledWith({ action: 'sync' });
		const section = document.querySelector('section[aria-label="macOS"]');
		expect(section).not.toBeNull();
		expect(section?.textContent).toContain('Menu bar stopwatch');
		expect(section?.textContent).toContain('Open at login');

		const [menuBarSwitch, loginSwitch] = Array.from(
			document.querySelectorAll<HTMLInputElement>('input[role="switch"]')
		);
		expect(menuBarSwitch.checked).toBe(true);
		expect(loginSwitch.checked).toBe(false);

		menuBarSwitch.click();
		flushSync();
		expect(postMessage).toHaveBeenCalledWith({ action: 'setMenuBar', enabled: false });

		loginSwitch.click();
		flushSync();
		expect(postMessage).toHaveBeenCalledWith({ action: 'setLaunchAtLogin', enabled: true });

		// macOS approval-needed state surfaces Login Items button.
		win.__oslPlatformStateChanged?.({
			platform: 'macos',
			menuBarStopwatch: false,
			launchAtLogin: false,
			launchAtLoginSupported: true,
			launchAtLoginRequiresApproval: true,
			dataDir: '/Users/test/Library/Application Support/open-source-life'
		});
		flushSync();

		const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>('button'));
		buttons.find((b) => b.textContent?.includes('Login Items'))!.click();
		buttons.find((b) => b.textContent?.includes('Data folder'))!.click();
		buttons.find((b) => b.textContent?.includes('Permissions'))!.click();

		expect(postMessage).toHaveBeenCalledWith({ action: 'openSystemSettings', pane: 'loginItems' });
		expect(postMessage).toHaveBeenCalledWith({ action: 'revealDataDir' });
		expect(postMessage).toHaveBeenCalledWith({ action: 'openSystemSettings', pane: 'privacy' });
	});
});
