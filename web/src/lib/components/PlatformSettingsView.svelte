<script lang="ts">
	import {
		openAndroidAgentPingSoundSettings,
		openAndroidAppSettings,
		openAndroidConnection,
		openAndroidFullScreenIntentSettings,
		openAndroidLiveNotifications,
		openMacOSSystemSettings,
		readPlatformSettings,
		revealMacOSDataDir,
		setAndroidAgentPings,
		setAndroidTimerNotification,
		setMacOSLaunchAtLogin,
		setMacOSMenuBarStopwatch,
		subscribePlatformSettings,
		testAndroidAgentPing,
		type PlatformSettingsState
	} from '../platform/settings';
	import Icon from './Icon.svelte';
	import Switch from './Switch.svelte';

	const initialPlatform = readPlatformSettings();
	let platformState = $state<PlatformSettingsState | null>(initialPlatform);

	// Mirror booleans for M3 Switch controls so OS-confirmed settings always stay
	// aligned with the real system permission state if the user cancels a dialog.
	let timerNotification = $state(
		initialPlatform?.platform === 'android' ? initialPlatform.timerNotification : false
	);
	let agentPings = $state(
		initialPlatform?.platform === 'android' ? initialPlatform.agentPings : true
	);
	let menuBarStopwatch = $state(
		initialPlatform?.platform === 'macos' ? initialPlatform.menuBarStopwatch : true
	);
	let launchAtLogin = $state(initialPlatform?.platform === 'macos' ? initialPlatform.launchAtLogin : false);

	function syncLocalSwitches(state: PlatformSettingsState | null) {
		if (!state) return;
		if (state.platform === 'android') {
			timerNotification = state.timerNotification;
			agentPings = state.agentPings;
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

	function handleAndroidTimerNotification(next: boolean, event: Event) {
		if (platformState?.platform !== 'android') return;
		timerNotification = platformState.timerNotification;
		revertInputChecked(event, platformState.timerNotification);
		setAndroidTimerNotification(next);
	}

	function handleAndroidAgentPings(next: boolean, event: Event) {
		if (platformState?.platform !== 'android') return;
		agentPings = platformState.agentPings;
		revertInputChecked(event, platformState.agentPings);
		setAndroidAgentPings(next);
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
		</div>

		<div class="m3-group-list">
			<div class="m3-group-item m3-group-switch">
				<Switch
					bind:checked={timerNotification}
					label="Stopwatch notification"
					description="Persistent timer status and quick controls"
					onchange={handleAndroidTimerNotification}
				/>
			</div>

			{#if platformState.timerNotification && platformState.liveNotificationsSupported}
				<button
					type="button"
					class="m3-group-item platform-action-item"
					onclick={openAndroidLiveNotifications}
				>
					<span class="platform-item-copy">
						<span class="platform-item-label">Live notifications</span>
						<span class="platform-item-desc">
							{platformState.liveNotifications
								? 'Allowed · status bar & Now Bar'
								: 'Allow live timer in status bar & Now Bar'}
						</span>
					</span>
					<span class="platform-item-chevron" aria-hidden="true">
						<Icon name="chevron-right" size={16} />
					</span>
				</button>
			{/if}

			<div class="m3-group-item m3-group-switch">
				<Switch
					bind:checked={agentPings}
					label="Agent calls & loud pings"
					description="Ring this device loudly when an authorized AI agent calls"
					onchange={handleAndroidAgentPings}
				/>
			</div>

			{#if platformState.agentPings && platformState.fullScreenIntentSupported && !platformState.fullScreenIntent}
				<button
					type="button"
					class="m3-group-item platform-action-item"
					onclick={openAndroidFullScreenIntentSettings}
				>
					<span class="platform-item-copy">
						<span class="platform-item-label">Full-screen call alerts</span>
						<span class="platform-item-desc">Wake lock screen when an AI agent rings</span>
					</span>
					<span class="platform-item-chevron" aria-hidden="true">
						<Icon name="chevron-right" size={16} />
					</span>
				</button>
			{/if}
		</div>

		<div class="action-row">
			{#if platformState.agentPings}
				<button type="button" class="btn btn-sm" onclick={testAndroidAgentPing}>
					<span>Test ping</span>
				</button>
				<button type="button" class="btn btn-sm" onclick={openAndroidAgentPingSoundSettings}>
					<span>Alert sound</span>
				</button>
			{/if}
			{#if !platformState.localNode}
				<button type="button" class="btn btn-sm" onclick={openAndroidConnection}>
					<span>Connection</span>
				</button>
			{/if}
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
			<div class="m3-group-item m3-group-switch">
				<Switch
					bind:checked={menuBarStopwatch}
					label="Menu bar stopwatch"
					description="Show live timer and controls in the macOS menu bar"
					onchange={handleMacOSMenuBar}
				/>
			</div>

			{#if platformState.launchAtLoginSupported}
				<div class="m3-group-item m3-group-switch">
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
