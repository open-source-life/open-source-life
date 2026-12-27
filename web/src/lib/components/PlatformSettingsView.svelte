<script lang="ts">
	import {
		openAndroidAppSettings,
		openAndroidConnection,
		openAndroidHomeApps,
		openAndroidLauncher,
		openAndroidLiveNotifications,
		openAndroidUsageAccess,
		openMacOSSystemSettings,
		readPlatformSettings,
		revealMacOSDataDir,
		setAndroidTimerNotification,
		setMacOSLaunchAtLogin,
		setMacOSMenuBarStopwatch,
		subscribePlatformSettings,
		toggleAndroidDefaultHome,
		type PlatformSettingsState
	} from '../platform/settings';
	import Icon from './Icon.svelte';
	import Switch from './Switch.svelte';

	const initialPlatform = readPlatformSettings();
	let platformState = $state<PlatformSettingsState | null>(initialPlatform);

	// Mirror booleans for M3 Switch controls so OS-confirmed settings always stay
	// aligned with the real system role/permission state if the user cancels a dialog.
	let defaultHome = $state(initialPlatform?.platform === 'android' ? initialPlatform.defaultHome : false);
	let timerNotification = $state(
		initialPlatform?.platform === 'android' ? initialPlatform.timerNotification : false
	);
	let usageAccess = $state(initialPlatform?.platform === 'android' ? initialPlatform.usageAccess : false);
	let menuBarStopwatch = $state(
		initialPlatform?.platform === 'macos' ? initialPlatform.menuBarStopwatch : true
	);
	let launchAtLogin = $state(initialPlatform?.platform === 'macos' ? initialPlatform.launchAtLogin : false);

	function syncLocalSwitches(state: PlatformSettingsState | null) {
		if (!state) return;
		if (state.platform === 'android') {
			defaultHome = state.defaultHome;
			timerNotification = state.timerNotification;
			usageAccess = state.usageAccess;
		} else {
			menuBarStopwatch = state.menuBarStopwatch;
			launchAtLogin = state.launchAtLogin;
		}
	}

	$effect(() => {
		const initial = readPlatformSettings();
		if (initial) {
			platformState = initial;
			syncLocalSwitches(initial);
		}
		return subscribePlatformSettings((next) => {
			platformState = next;
			syncLocalSwitches(next);
		});
	});

	function revertInputChecked(event: Event, value: boolean) {
		const target = event.currentTarget;
		if (target instanceof HTMLInputElement) {
			target.checked = value;
		}
	}

	function handleAndroidDefaultHome(_next: boolean, event: Event) {
		if (platformState?.platform !== 'android') return;
		// Keep synced to the current Android role until the system dialog finishes.
		defaultHome = platformState.defaultHome;
		revertInputChecked(event, platformState.defaultHome);
		toggleAndroidDefaultHome();
	}

	function handleAndroidTimerNotification(next: boolean, event: Event) {
		if (platformState?.platform !== 'android') return;
		timerNotification = platformState.timerNotification;
		revertInputChecked(event, platformState.timerNotification);
		setAndroidTimerNotification(next);
	}

	function handleAndroidUsageAccess(_next: boolean, event: Event) {
		if (platformState?.platform !== 'android') return;
		usageAccess = platformState.usageAccess;
		revertInputChecked(event, platformState.usageAccess);
		openAndroidUsageAccess();
	}

	function handleMacOSMenuBar(next: boolean) {
		if (platformState?.platform !== 'macos') return;
		menuBarStopwatch = next;
		setMacOSMenuBarStopwatch(next);
	}

	function handleMacOSLaunchAtLogin(next: boolean, event: Event) {
		if (platformState?.platform !== 'macos') return;
		launchAtLogin = platformState.launchAtLogin;
		revertInputChecked(event, platformState.launchAtLogin);
		setMacOSLaunchAtLogin(next);
	}
</script>

{#if platformState?.platform === 'android'}
	<section class="surface-card platform-card" aria-label="Android">
		<div class="platform-head">
			<h2>Android</h2>
			{#if platformState.defaultHome}
				<span class="pill pill-success">Home app</span>
			{/if}
		</div>

		<div class="m3-group-list">
			<div class="m3-group-item platform-switch-item">
				<Switch
					bind:checked={defaultHome}
					label="Default home app"
					description={platformState.defaultHome
						? 'Open Source Life is your Android home launcher'
						: 'Use Open Source Life as your home launcher'}
					onchange={handleAndroidDefaultHome}
				/>
			</div>

			<button
				type="button"
				class="m3-group-item platform-action-item"
				onclick={openAndroidHomeApps}
			>
				<span class="platform-item-copy">
					<span class="platform-item-label">Home apps</span>
					<span class="platform-item-desc tabular">
						{#if platformState.favoriteAppsCount > 0}
							{platformState.favoriteAppsCount} of {platformState.favoriteAppsMax} chosen
						{:else}
							Choose up to {platformState.favoriteAppsMax} apps for your launcher
						{/if}
					</span>
				</span>
				<span class="platform-item-chevron" aria-hidden="true">
					<Icon name="chevron-right" size={16} />
				</span>
			</button>

			<div class="m3-group-item platform-switch-item">
				<Switch
					bind:checked={timerNotification}
					label="Stopwatch notification"
					description="Persistent timer status and quick controls"
					onchange={handleAndroidTimerNotification}
				/>
			</div>

			{#if platformState.timerNotification && platformState.liveNotificationsSupported && !platformState.liveNotifications}
				<button
					type="button"
					class="m3-group-item platform-action-item"
					onclick={openAndroidLiveNotifications}
				>
					<span class="platform-item-copy">
						<span class="platform-item-label">Live notifications</span>
						<span class="platform-item-desc">Allow live timer in status bar & Now Bar</span>
					</span>
					<span class="platform-item-chevron" aria-hidden="true">
						<Icon name="chevron-right" size={16} />
					</span>
				</button>
			{/if}

			<div class="m3-group-item platform-switch-item">
				<Switch
					bind:checked={usageAccess}
					label="App usage access"
					description="Show today’s usage time in launcher search"
					onchange={handleAndroidUsageAccess}
				/>
			</div>
		</div>

		<div class="action-row">
			<button type="button" class="btn btn-subtle btn-sm" onclick={openAndroidLauncher}>
				<span>Open launcher</span>
			</button>
			<button type="button" class="btn btn-sm" onclick={openAndroidConnection}>
				<span>Connection</span>
			</button>
			<button type="button" class="btn btn-sm" onclick={openAndroidAppSettings}>
				<span>App settings</span>
			</button>
		</div>
	</section>
{:else if platformState?.platform === 'macos'}
	<section class="surface-card platform-card" aria-label="macOS">
		<div class="platform-head">
			<h2>macOS</h2>
		</div>

		<div class="m3-group-list">
			<div class="m3-group-item platform-switch-item">
				<Switch
					bind:checked={menuBarStopwatch}
					label="Menu bar stopwatch"
					description="Show live timer and controls in the macOS menu bar"
					onchange={handleMacOSMenuBar}
				/>
			</div>

			{#if platformState.launchAtLoginSupported}
				<div class="m3-group-item platform-switch-item">
					<Switch
						bind:checked={launchAtLogin}
						label="Open at login"
						description={platformState.launchAtLoginRequiresApproval
							? 'Needs approval in System Settings → Login Items'
							: 'Start Open Source Life when you sign in'}
						onchange={handleMacOSLaunchAtLogin}
					/>
				</div>
			{/if}
		</div>

		<div class="action-row">
			{#if platformState.launchAtLoginRequiresApproval}
				<button
					type="button"
					class="btn btn-subtle btn-sm"
					onclick={() => openMacOSSystemSettings('loginItems')}
				>
					<span>Login Items</span>
				</button>
			{/if}
			{#if platformState.dataDir}
				<button type="button" class="btn btn-subtle btn-sm" onclick={revealMacOSDataDir}>
					<Icon name="folder-open" size={14} />
					<span>Data folder</span>
				</button>
			{/if}
			<button
				type="button"
				class="btn btn-sm"
				onclick={() => openMacOSSystemSettings('privacy')}
			>
				<span>Permissions</span>
			</button>
		</div>
	</section>
{/if}

<style>
	.platform-card {
		gap: 14px;
	}

	.platform-head {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 8px;
	}

	h2 {
		margin: 0;
		font-size: 18px;
		font-weight: 600;
		line-height: 24px;
		letter-spacing: -0.01em;
	}

	.m3-group-list {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.m3-group-item {
		background: var(--bg-subtle);
		border-radius: var(--radius-xs);
		transition: background var(--motion-effect-fast);
	}

	.m3-group-item:first-child {
		border-top-left-radius: var(--radius-md);
		border-top-right-radius: var(--radius-md);
	}

	.m3-group-item:last-child {
		border-bottom-left-radius: var(--radius-md);
		border-bottom-right-radius: var(--radius-md);
	}

	.platform-switch-item {
		padding: 10px 14px 10px 16px;
	}

	.platform-action-item {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		width: 100%;
		min-height: 58px;
		padding: 12px 14px 12px 16px;
		border: 0;
		text-align: left;
		color: var(--text-primary);
		cursor: pointer;
	}

	.platform-action-item:hover {
		background: var(--bg-hover);
	}

	.platform-action-item:active {
		background: var(--bg-active);
	}

	.platform-item-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
		flex: 1;
	}

	.platform-item-label {
		font-size: 14px;
		font-weight: 500;
		line-height: 20px;
		color: var(--text-primary);
	}

	.platform-item-desc {
		font-size: 12.5px;
		font-weight: 400;
		line-height: 17px;
		color: var(--text-secondary);
	}

	.platform-item-chevron {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		color: var(--text-muted);
		flex-shrink: 0;
	}

	.action-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px;
	}
</style>
