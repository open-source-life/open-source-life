export interface AndroidPlatformState {
	platform: 'android';
	timerNotification: boolean;
	liveNotificationsSupported: boolean;
	liveNotifications: boolean;
	agentPings: boolean;
	fullScreenIntentSupported: boolean;
	fullScreenIntent: boolean;
	localNode: boolean;
	storageAccess: boolean;
	storageRoot: string;
}

export type VaultDirectoryPickResult =
	| { status: 'selected'; path: string }
	| { status: 'cancelled' }
	| { status: 'permission_denied' }
	| { status: 'error'; error: string };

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
	setTimerNotificationEnabled?: (enabled: boolean) => void;
	openLiveNotificationSettings?: () => void;
	setAgentPingsEnabled?: (enabled: boolean) => void;
	openFullScreenIntentSettings?: () => void;
	openAgentPingSoundSettings?: () => void;
	testAgentPing?: () => void;
	openConnectionSettings?: () => void;
	openAppSettings?: () => void;
	openStorageAccessSettings?: () => void;
	pickVaultDirectory?: (currentPath: string) => void;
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
	__oslVaultDirectoryPicked?: (raw: unknown) => void;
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
			timerNotification: Boolean(obj.timerNotification),
			liveNotificationsSupported: Boolean(obj.liveNotificationsSupported),
			liveNotifications: obj.liveNotifications !== false,
			agentPings: obj.agentPings !== false,
			fullScreenIntentSupported: Boolean(obj.fullScreenIntentSupported),
			fullScreenIntent: obj.fullScreenIntent !== false,
			localNode: Boolean(obj.localNode),
			storageAccess: obj.storageAccess !== false,
			storageRoot: typeof obj.storageRoot === 'string' ? obj.storageRoot : ''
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

export function setAndroidTimerNotification(enabled: boolean): void {
	getPlatformWindow()?.AndroidBridge?.setTimerNotificationEnabled?.(enabled);
}

export function openAndroidLiveNotifications(): void {
	getPlatformWindow()?.AndroidBridge?.openLiveNotificationSettings?.();
}

export function setAndroidAgentPings(enabled: boolean): void {
	getPlatformWindow()?.AndroidBridge?.setAgentPingsEnabled?.(enabled);
}

export function openAndroidFullScreenIntentSettings(): void {
	getPlatformWindow()?.AndroidBridge?.openFullScreenIntentSettings?.();
}

export function openAndroidAgentPingSoundSettings(): void {
	getPlatformWindow()?.AndroidBridge?.openAgentPingSoundSettings?.();
}

export function testAndroidAgentPing(): void {
	getPlatformWindow()?.AndroidBridge?.testAgentPing?.();
}

export function openAndroidConnection(): void {
	getPlatformWindow()?.AndroidBridge?.openConnectionSettings?.();
}

export function openAndroidAppSettings(): void {
	getPlatformWindow()?.AndroidBridge?.openAppSettings?.();
}

export function openAndroidStorageAccess(): void {
	getPlatformWindow()?.AndroidBridge?.openStorageAccessSettings?.();
}

function normalizeVaultPickResult(raw: unknown): VaultDirectoryPickResult {
	let data: unknown = raw;
	if (typeof data === 'string') {
		try {
			data = JSON.parse(data);
		} catch {
			return { status: 'error', error: 'Invalid folder picker response.' };
		}
	}
	if (!data || typeof data !== 'object' || Array.isArray(data)) {
		return { status: 'cancelled' };
	}
	const obj = data as Record<string, unknown>;
	if (obj.status === 'selected' && typeof obj.path === 'string' && obj.path.trim()) {
		return { status: 'selected', path: obj.path.trim() };
	}
	if (obj.status === 'permission_denied') {
		return { status: 'permission_denied' };
	}
	if (obj.status === 'error') {
		return {
			status: 'error',
			error: typeof obj.error === 'string' && obj.error.trim() ? obj.error.trim() : 'Could not select folder.'
		};
	}
	return { status: 'cancelled' };
}

let cancelPendingVaultPick: (() => void) | null = null;

export function pickAndroidVaultDirectory(currentPath = ''): Promise<VaultDirectoryPickResult> {
	const win = getPlatformWindow();
	const pick = win?.AndroidBridge?.pickVaultDirectory;
	if (!win || !pick) {
		return Promise.resolve({ status: 'cancelled' });
	}
	cancelPendingVaultPick?.();
	return new Promise((resolve) => {
		let settled = false;
		const finish = (result: VaultDirectoryPickResult) => {
			if (settled) return;
			settled = true;
			if (win.__oslVaultDirectoryPicked === handlePicked) {
				delete win.__oslVaultDirectoryPicked;
			}
			if (cancelPendingVaultPick === cancel) {
				cancelPendingVaultPick = null;
			}
			resolve(result);
		};
		const cancel = () => finish({ status: 'cancelled' });
		const handlePicked = (raw: unknown) => finish(normalizeVaultPickResult(raw));
		cancelPendingVaultPick = cancel;
		win.__oslVaultDirectoryPicked = handlePicked;
		try {
			pick.call(win.AndroidBridge, currentPath);
		} catch {
			finish({ status: 'error', error: 'Could not open folder picker.' });
		}
	});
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
