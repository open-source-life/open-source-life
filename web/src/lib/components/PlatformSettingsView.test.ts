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

	it('renders Android controls, toggles default home app via AndroidBridge, and syncs live OS updates', () => {
		let androidState = {
			platform: 'android',
			defaultHome: false,
			favoriteAppsCount: 2,
			favoriteAppsMax: 5,
			timerNotification: true,
			liveNotificationsSupported: true,
			liveNotifications: false,
			usageAccess: false,
			localNode: true
		};

		const bridge = {
			getPlatformState: vi.fn(() => JSON.stringify(androidState)),
			toggleDefaultHome: vi.fn(),
			openHomeApps: vi.fn(),
			setTimerNotificationEnabled: vi.fn(),
			openLiveNotificationSettings: vi.fn(),
			openUsageAccessSettings: vi.fn(),
			openLauncher: vi.fn(),
			openConnectionSettings: vi.fn(),
			openAppSettings: vi.fn()
		};
		win.AndroidBridge = bridge;

		component = mount(PlatformSettingsView, { target: document.body });
		flushSync();

		const section = document.querySelector('section[aria-label="Android"]');
		expect(section).not.toBeNull();
		expect(section?.textContent).toContain('Default home app');
		expect(section?.textContent).toContain('2 of 5 chosen');
		expect(section?.querySelector('.pill')).toBeNull();

		const switches = Array.from(document.querySelectorAll<HTMLInputElement>('input[role="switch"]'));
		expect(switches).toHaveLength(3);
		const [homeSwitch, timerSwitch, usageSwitch] = switches;
		expect(homeSwitch.checked).toBe(false);
		expect(timerSwitch.checked).toBe(true);
		expect(usageSwitch.checked).toBe(false);

		// Clicking Default home app launches Android chooser without faking active state before OS confirms.
		homeSwitch.click();
		flushSync();
		expect(bridge.toggleDefaultHome).toHaveBeenCalledTimes(1);
		expect(homeSwitch.checked).toBe(false);

		// When Android confirms the role change, the toggle and status pill update immediately.
		androidState = { ...androidState, defaultHome: true, favoriteAppsCount: 4 };
		win.__oslPlatformStateChanged?.(androidState);
		flushSync();
		expect(homeSwitch.checked).toBe(true);
		expect(section?.querySelector('.pill')?.textContent?.trim()).toBe('Home app');
		expect(section?.textContent).toContain('4 of 5 chosen');

		// Stopwatch notification toggle forwards desired boolean.
		timerSwitch.click();
		flushSync();
		expect(bridge.setTimerNotificationEnabled).toHaveBeenCalledWith(false);

		// Usage access toggle opens Android settings.
		usageSwitch.click();
		flushSync();
		expect(bridge.openUsageAccessSettings).toHaveBeenCalledTimes(1);

		// Action rows & buttons invoke corresponding AndroidBridge methods.
		const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>('button'));
		buttons.find((b) => b.textContent?.includes('Home apps'))!.click();
		buttons.find((b) => b.textContent?.includes('Live notifications'))!.click();
		buttons.find((b) => b.textContent?.includes('Open launcher'))!.click();
		buttons.find((b) => b.textContent?.includes('Connection'))!.click();
		buttons.find((b) => b.textContent?.includes('App settings'))!.click();

		expect(bridge.openHomeApps).toHaveBeenCalledTimes(1);
		expect(bridge.openLiveNotificationSettings).toHaveBeenCalledTimes(1);
		expect(bridge.openLauncher).toHaveBeenCalledTimes(1);
		expect(bridge.openConnectionSettings).toHaveBeenCalledTimes(1);
		expect(bridge.openAppSettings).toHaveBeenCalledTimes(1);

		// Once Live notifications / Now Bar permission is granted, the extra setup row hides cleanly.
		androidState = { ...androidState, liveNotifications: true };
		win.__oslPlatformStateChanged?.(androidState);
		flushSync();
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
