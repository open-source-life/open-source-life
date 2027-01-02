<script lang="ts">
	import {
		clampIntervalMinutes,
		formatIntervalCountdown,
		INTERVAL_ACTIONS,
		INTERVAL_PRESETS,
		MAX_INTERVAL_MINUTES,
		MIN_INTERVAL_MINUTES,
		type IntervalAction
	} from '../interval-timer';
	import { appStore } from '../state/store.svelte';
	import Icon from './Icon.svelte';

	const tracker = appStore.timeTracker;
	const isAndroidShell =
		typeof navigator !== 'undefined' && navigator.userAgent.includes('open-source-life-android/');

	function requestBrowserNotificationPermission() {
		if (isAndroidShell || typeof window === 'undefined' || typeof window.Notification !== 'function') {
			return;
		}
		if (window.Notification.permission !== 'default') return;
		try {
			void Promise.resolve(window.Notification.requestPermission()).catch(() => {});
		} catch {
			// Ignore browsers/WebViews that reject requestPermission.
		}
	}

	let actions = $state<IntervalAction[]>([...tracker.intervalTimer.actions]);
	let minutesInput = $state<string | number>(tracker.intervalTimer.intervalMinutes);
	let lastSyncedKey = $state('');

	let running = $derived(tracker.intervalRunning);
	let canEdit = $derived(appStore.canEdit);
	let parsedMinutes = $derived.by(() => {
		const raw = String(minutesInput ?? '').trim();
		if (!raw) return null;
		const n = Number(raw);
		return Number.isFinite(n) && n >= MIN_INTERVAL_MINUTES ? clampIntervalMinutes(n) : null;
	});
	let canStart = $derived(canEdit && !tracker.intervalBusy && actions.length > 0 && parsedMinutes !== null);

	$effect(() => {
		const cfg = tracker.intervalTimer;
		const key = `${cfg.id}|${cfg.enabled}|${cfg.intervalMinutes}|${cfg.actions.join(',')}|${cfg.startedAt}`;
		if (key !== lastSyncedKey) {
			lastSyncedKey = key;
			actions = [...cfg.actions];
			minutesInput = String(cfg.intervalMinutes);
		}
	});

	function persistIfRunning(nextActions: IntervalAction[], nextMinutes: number | null) {
		if (!running || !canEdit || nextActions.length === 0 || nextMinutes === null) return;
		void tracker.saveIntervalTimer({
			enabled: true,
			intervalMinutes: nextMinutes,
			actions: nextActions
		});
	}

	function toggleAction(id: IntervalAction) {
		if (!canEdit || tracker.intervalBusy) return;
		const exists = actions.includes(id);
		if (exists && actions.length === 1 && running) return;
		const next = exists ? actions.filter((a) => a !== id) : [...actions, id];
		actions = next;
		persistIfRunning(next, parsedMinutes);
	}

	function selectPreset(mins: number) {
		if (!canEdit || tracker.intervalBusy) return;
		minutesInput = String(mins);
		persistIfRunning(actions, mins);
	}

	function commitMinutesInput() {
		const mins = parsedMinutes;
		if (mins === null) {
			minutesInput = String(tracker.intervalTimer.intervalMinutes);
			return;
		}
		minutesInput = String(mins);
		if (running && mins !== tracker.intervalTimer.intervalMinutes) {
			persistIfRunning(actions, mins);
		}
	}

	async function handleToggleRun() {
		if (!canEdit || tracker.intervalBusy) return;
		if (running) {
			await tracker.stopIntervalTimer();
			return;
		}
		if (!canStart || parsedMinutes === null) return;
		requestBrowserNotificationPermission();
		await tracker.saveIntervalTimer({
			enabled: true,
			intervalMinutes: parsedMinutes,
			actions
		});
	}
</script>

<section class="surface-card interval-card" class:is-running={running} aria-label="Interval timer">
	{#if running}
		<div class="interval-live" role="status" aria-live="polite">
			<span class="interval-dot" aria-hidden="true"></span>
			<span class="interval-live-meta">Every {tracker.intervalTimer.intervalMinutes} min</span>
			<span class="interval-countdown tabular">
				{formatIntervalCountdown(tracker.intervalRemainingMs)}
			</span>
		</div>
	{/if}

	<div class="interval-actions-grid" role="group" aria-label="Capture types">
		{#each INTERVAL_ACTIONS as item (item.id)}
			{@const selected = actions.includes(item.id)}
			<button
				type="button"
				class="interval-choice"
				class:is-selected={selected}
				aria-pressed={selected}
				disabled={!canEdit || tracker.intervalBusy}
				onclick={() => toggleAction(item.id)}
			>
				<Icon name={item.icon} size={17} />
				<span>{item.label}</span>
			</button>
		{/each}
	</div>

	<div class="interval-minutes-row">
		<div class="interval-presets" role="group" aria-label="Interval presets">
			{#each INTERVAL_PRESETS as preset (preset)}
				<button
					type="button"
					class="interval-preset"
					class:is-selected={parsedMinutes === preset}
					aria-pressed={parsedMinutes === preset}
					disabled={!canEdit || tracker.intervalBusy}
					onclick={() => selectPreset(preset)}
				>
					{preset}m
				</button>
			{/each}
		</div>

		<label class="interval-custom">
			<input
				type="number"
				inputmode="numeric"
				min={MIN_INTERVAL_MINUTES}
				max={MAX_INTERVAL_MINUTES}
				step="1"
				aria-label="Interval minutes"
				disabled={!canEdit || tracker.intervalBusy}
				bind:value={minutesInput}
				onblur={commitMinutesInput}
				onkeydown={(e) => {
					if (e.key === 'Enter') {
						e.preventDefault();
						commitMinutesInput();
						if (!running) void handleToggleRun();
					}
				}}
			/>
			<span>min</span>
		</label>
	</div>

	{#if canEdit}
		<button
			type="button"
			class="btn interval-run-btn"
			class:btn-primary={!running}
			class:btn-danger={running}
			disabled={!running && !canStart}
			onclick={() => void handleToggleRun()}
		>
			<Icon name={running ? 'square' : 'play'} size={15} />
			<span>{running ? 'Stop' : 'Start'}</span>
		</button>
	{/if}
</section>

<style>
	.interval-card {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 16px;
		border-radius: var(--radius-xl);
		background: var(--surface-container-low, var(--bg-card));
		transition: background var(--motion-effect-default);
	}

	.interval-card.is-running {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.interval-live {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 13.5px;
		font-weight: 600;
	}

	.interval-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--accent);
		flex-shrink: 0;
		animation: interval-pulse 1.8s ease-in-out infinite;
	}

	.interval-live-meta {
		flex: 1;
		min-width: 0;
	}

	.interval-countdown {
		font-size: 16px;
		font-weight: 700;
		letter-spacing: -0.01em;
	}

	.interval-actions-grid {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: 8px;
	}

	.interval-choice {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 8px;
		min-height: 46px;
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high, var(--bg-control));
		color: var(--text-secondary);
		font: inherit;
		font-size: 14px;
		font-weight: 560;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.interval-card.is-running .interval-choice:not(.is-selected) {
		background: color-mix(in srgb, var(--bg-surface) 70%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.interval-choice:hover:not(:disabled) {
		background: var(--bg-hover);
		color: var(--text-primary);
	}

	.interval-choice.is-selected {
		background: var(--accent);
		color: var(--accent-fg);
		border-radius: var(--radius-pill);
	}

	.interval-choice:active:not(:disabled) {
		transform: scale(0.97);
	}

	.interval-minutes-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-wrap: wrap;
		gap: 8px;
	}

	.interval-presets {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 6px;
	}

	.interval-preset {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 44px;
		height: 36px;
		padding: 0 10px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high, var(--bg-control));
		color: var(--text-secondary);
		font: inherit;
		font-size: 13px;
		font-weight: 600;
		cursor: pointer;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			transform var(--motion-spatial-fast);
	}

	.interval-card.is-running .interval-preset:not(.is-selected) {
		background: color-mix(in srgb, var(--bg-surface) 70%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.interval-preset.is-selected {
		background: var(--accent);
		color: var(--accent-fg);
	}

	.interval-preset:active:not(:disabled) {
		transform: scale(0.96);
	}

	.interval-custom {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 36px;
		padding: 0 12px;
		border-radius: var(--radius-pill);
		background: var(--surface-container-high, var(--bg-control));
		color: var(--text-secondary);
		font-size: 13px;
		font-weight: 500;
	}

	.interval-card.is-running .interval-custom {
		background: color-mix(in srgb, var(--bg-surface) 78%, transparent);
		color: var(--text-primary);
	}

	.interval-custom input {
		width: 44px;
		padding: 0;
		border: 0;
		outline: none;
		background: transparent;
		color: var(--text-primary);
		font: inherit;
		font-size: 14px;
		font-weight: 650;
		text-align: right;
		font-variant-numeric: tabular-nums;
	}

	.interval-run-btn {
		width: 100%;
		min-height: 46px;
		justify-content: center;
		gap: 8px;
		border-radius: var(--radius-pill);
		font-size: 15px;
		font-weight: 600;
	}

	@keyframes interval-pulse {
		0%,
		100% {
			opacity: 1;
			transform: scale(1);
		}
		50% {
			opacity: 0.45;
			transform: scale(0.82);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.interval-dot {
			animation: none;
		}
		.interval-card,
		.interval-choice,
		.interval-preset {
			transition: none;
		}
	}
</style>
