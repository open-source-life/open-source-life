export interface AndroidPlatformState {
	platform: 'android';
	defaultHome: boolean;
	favoriteAppsCount: number;
	favoriteAppsMax: number;
	timerNotification: boolean;
	liveNotificationsSupported: boolean;
	liveNotifications: boolean;
	usageAccess: boolean;
	localNode: boolean;
}

export interface MacOSPlatformState {
	platform: 'macos';
	menuBarStopwatch: boolean;
	launchAtLogin: boolean;
	launchAtLoginSupported: boolean;
	launchAtLoginRequiresApproval: boolean;
	dataDir: string;
}

export type PlatformSettingsState = AndroidPlatformState | MacOSPlatformState;

interface AndroidSettingsBridge {
	getPlatformState?: () => string;
	toggleDefaultHome?: () => void;
	openHomeApps?: () => void;
	setTimerNotificationEnabled?: (enabled: boolean) => void;
	openLiveNotificationSettings?: () => void;
	openUsageAccessSettings?: () => void;
	openLauncher?: () => void;
	openConnectionSettings?: () => void;
	openAppSettings?: () => void;
	ensureMediaAudioRouting?: () => void;
}

interface MacOSMessageHandler {
	postMessage: (message: Record<string, unknown>) => void;
}

interface PlatformWindow {
	AndroidBridge?: AndroidSettingsBridge;
	webkit?: {
		messageHandlers?: {
			oslPlatform?: MacOSMessageHandler;
		};
	};
	__oslPlatformState?: unknown;
	__oslPlatformStateChanged?: (raw: unknown) => void;
	addEventListener: Window['addEventListener'];
	removeEventListener: Window['removeEventListener'];
}

function getPlatformWindow(): PlatformWindow | null {
	if (typeof window === 'undefined') return null;
	return window as unknown as PlatformWindow;
}

export function normalizePlatformState(raw: unknown): PlatformSettingsState | null {
	let data: unknown = raw;
	if (typeof data === 'string') {
		try {
			data = JSON.parse(data);
		} catch {
			return null;
		}
	}
	if (!data || typeof data !== 'object' || Array.isArray(data)) return null;
	const obj = data as Record<string, unknown>;
	if (obj.platform === 'android') {
		return {
			platform: 'android',
			defaultHome: Boolean(obj.defaultHome),
			favoriteAppsCount:
				typeof obj.favoriteAppsCount === 'number' && Number.isFinite(obj.favoriteAppsCount)
					? Math.max(0, Math.floor(obj.favoriteAppsCount))
					: 0,
			favoriteAppsMax:
				typeof obj.favoriteAppsMax === 'number' && Number.isFinite(obj.favoriteAppsMax) && obj.favoriteAppsMax > 0
					? Math.floor(obj.favoriteAppsMax)
					: 5,
			timerNotification: Boolean(obj.timerNotification),
			liveNotificationsSupported: Boolean(obj.liveNotificationsSupported),
			liveNotifications: obj.liveNotifications !== false,
			usageAccess: Boolean(obj.usageAccess),
			localNode: Boolean(obj.localNode)
		};
	}
	if (obj.platform === 'macos') {
		return {
			platform: 'macos',
			menuBarStopwatch: obj.menuBarStopwatch !== false,
			launchAtLogin: Boolean(obj.launchAtLogin),
			launchAtLoginSupported: Boolean(obj.launchAtLoginSupported),
			launchAtLoginRequiresApproval: Boolean(obj.launchAtLoginRequiresApproval),
			dataDir: typeof obj.dataDir === 'string' ? obj.dataDir : ''
		};
	}
	return null;
}

export function readPlatformSettings(): PlatformSettingsState | null {
	const win = getPlatformWindow();
	if (!win) return null;
	const rawAndroid = win.AndroidBridge?.getPlatformState?.();
	if (rawAndroid) {
		const parsed = normalizePlatformState(rawAndroid);
		if (parsed) return parsed;
	}
	const cached = normalizePlatformState(win.__oslPlatformState);
	if (cached) return cached;
	if (win.webkit?.messageHandlers?.oslPlatform) {
		return {
			platform: 'macos',
			menuBarStopwatch: true,
			launchAtLogin: false,
			launchAtLoginSupported: false,
			launchAtLoginRequiresApproval: false,
			dataDir: ''
		};
	}
	return null;
}

function postMacOSAction(payload: Record<string, unknown>): boolean {
	const handler = getPlatformWindow()?.webkit?.messageHandlers?.oslPlatform;
	if (!handler) return false;
	try {
		handler.postMessage(payload);
		return true;
	} catch {
		return false;
	}
}

export function requestPlatformSync(): PlatformSettingsState | null {
	const win = getPlatformWindow();
	if (!win) return null;
	if (win.AndroidBridge?.getPlatformState) {
		return normalizePlatformState(win.AndroidBridge.getPlatformState());
	}
	postMacOSAction({ action: 'sync' });
	return normalizePlatformState(win.__oslPlatformState);
}

export function subscribePlatformSettings(
	onChange: (state: PlatformSettingsState) => void
): () => void {
	const win = getPlatformWindow();
	if (!win) return () => {};

	const prevCallback = win.__oslPlatformStateChanged;
	const handlePush = (raw: unknown) => {
		prevCallback?.(raw);
		const parsed = normalizePlatformState(raw);
		if (parsed) {
			win.__oslPlatformState = parsed;
			onChange(parsed);
		}
	};
	win.__oslPlatformStateChanged = handlePush;

	const syncNow = () => {
		const fresh = requestPlatformSync();
		if (fresh) onChange(fresh);
	};

	const onVisibility = () => {
		if (typeof document !== 'undefined' && document.visibilityState === 'visible') {
			syncNow();
		}
	};

	win.addEventListener('focus', syncNow);
	if (typeof document !== 'undefined') {
		document.addEventListener('visibilitychange', onVisibility);
	}
	syncNow();

	return () => {
		if (win.__oslPlatformStateChanged === handlePush) {
			win.__oslPlatformStateChanged = prevCallback;
		}
		win.removeEventListener('focus', syncNow);
		if (typeof document !== 'undefined') {
			document.removeEventListener('visibilitychange', onVisibility);
		}
	};
}

export function toggleAndroidDefaultHome(): void {
	getPlatformWindow()?.AndroidBridge?.toggleDefaultHome?.();
}

export function openAndroidHomeApps(): void {
	getPlatformWindow()?.AndroidBridge?.openHomeApps?.();
}

export function setAndroidTimerNotification(enabled: boolean): void {
	getPlatformWindow()?.AndroidBridge?.setTimerNotificationEnabled?.(enabled);
}

export function openAndroidLiveNotifications(): void {
	getPlatformWindow()?.AndroidBridge?.openLiveNotificationSettings?.();
}

export function openAndroidUsageAccess(): void {
	getPlatformWindow()?.AndroidBridge?.openUsageAccessSettings?.();
}

export function openAndroidLauncher(): void {
	getPlatformWindow()?.AndroidBridge?.openLauncher?.();
}

export function openAndroidConnection(): void {
	getPlatformWindow()?.AndroidBridge?.openConnectionSettings?.();
}

export function openAndroidAppSettings(): void {
	getPlatformWindow()?.AndroidBridge?.openAppSettings?.();
}

export function ensureNativeMediaAudioRouting(): void {
	getPlatformWindow()?.AndroidBridge?.ensureMediaAudioRouting?.();
}

export function setMacOSMenuBarStopwatch(enabled: boolean): void {
	postMacOSAction({ action: 'setMenuBar', enabled });
}

export function setMacOSLaunchAtLogin(enabled: boolean): void {
	postMacOSAction({ action: 'setLaunchAtLogin', enabled });
}

export function revealMacOSDataDir(): void {
	postMacOSAction({ action: 'revealDataDir' });
}

export function openMacOSSystemSettings(pane: 'loginItems' | 'privacy'): void {
	postMacOSAction({ action: 'openSystemSettings', pane });
}
