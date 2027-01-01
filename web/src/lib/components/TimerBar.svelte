<script lang="ts">
	import { appStore } from '$lib/state/store.svelte';
	import { consumeKey, plainKey } from '$lib/keyboard';
	import { formatIntervalCountdown } from '$lib/interval-timer';
	import {
		formatTimerClock,
		recentSuggestions,
		TIME_STREAM_ID,
		type TimeEntry
	} from '$lib/time-tracking';
	import Icon from './Icon.svelte';
	import TimerTimeAction from './TimerTimeAction.svelte';

	let description = $state('');
	let inputFocused = $state(false);
	let suggestionsDismissed = $state(false);
	let selectedIdx = $state(-1);
	let inputEl: HTMLInputElement | undefined = $state();

	const activeTimer = $derived(appStore.timeTracker.activeEntry);
	const intervalRunning = $derived(appStore.timeTracker.intervalRunning);
	const canStart = $derived(appStore.canEdit && appStore.streamsById.has(TIME_STREAM_ID));
	const visible = $derived(Boolean(activeTimer) || canStart);

	const suggestions = $derived.by(() => {
		if (!inputFocused || !canStart || activeTimer || suggestionsDismissed) return [];
		return recentSuggestions(appStore.timeTracker.entries, description, 5);
	});

	$effect(() => {
		void description;
		if (selectedIdx >= suggestions.length) selectedIdx = -1;
	});

	function openTimeTracker() {
		if (appStore.recorder.blocksNavigation) return;
		const draft = !activeTimer ? description.trim() : '';
		if (draft) description = '';
		inputFocused = false;
		suggestionsDismissed = true;
		appStore.timeTracker.requestTitleFocus({ draftTitle: draft || undefined });
		appStore.openSidebar({ kind: 'collection', streamId: TIME_STREAM_ID });
	}

	async function startStopwatch(startISO?: string) {
		if (!canStart || appStore.timeTracker.busy) return;
		const nextDescription = description.trim();
		description = '';
		inputFocused = false;
		suggestionsDismissed = true;
		selectedIdx = -1;
		try {
			await appStore.timeTracker.startTimer({ description: nextDescription, startISO });
		} catch {
			if (!description && nextDescription) description = nextDescription;
		}
	}

	async function applySuggestion(entry: TimeEntry) {
		if (!canStart || appStore.timeTracker.busy) return;
		description = '';
		inputFocused = false;
		suggestionsDismissed = true;
		selectedIdx = -1;
		inputEl?.blur();
		await appStore.timeTracker.continueEntry(entry);
	}

	function handleInputKeydown(event: KeyboardEvent) {
		if (suggestions.length === 0) return;
		if (plainKey(event, 'ArrowUp')) {
			consumeKey(event);
			selectedIdx = selectedIdx <= 0 ? suggestions.length - 1 : selectedIdx - 1;
		} else if (plainKey(event, 'ArrowDown')) {
			consumeKey(event);
			selectedIdx = (selectedIdx + 1) % suggestions.length;
		} else if (plainKey(event, 'Escape')) {
			consumeKey(event);
			suggestionsDismissed = true;
			selectedIdx = -1;
		} else if (plainKey(event, 'Enter') && selectedIdx >= 0 && suggestions[selectedIdx]) {
			consumeKey(event);
			void applySuggestion(suggestions[selectedIdx]);
		}
	}
</script>

{#if visible}
	<div class="timer-layer" role="region" aria-label="Stopwatch">
		{#if activeTimer}
			<div class="timer-pill is-running">
				<button
					type="button"
					class="timer-active-open"
					aria-label={`Active timer: ${activeTimer.description || activeTimer.project || 'Timer'} ${formatTimerClock(appStore.timeTracker.elapsedMs)}`}
					title={`${activeTimer.description || activeTimer.project || 'Active timer'} — click to open and edit title`}
					onclick={openTimeTracker}
				>
					<span
						class="timer-live-dot"
						style:background={activeTimer.projectColor || 'var(--tone-accent)'}
						aria-hidden="true"
					></span>
					<span class="timer-active-meta">
						<span class="timer-active-title" class:is-untitled={!activeTimer.description && !activeTimer.project}>
							{activeTimer.description || activeTimer.project || 'Tap to name…'}
						</span>
						{#if activeTimer.description && activeTimer.project}
							<span class="timer-active-project">{activeTimer.project}</span>
						{/if}
					</span>
					<span class="timer-live-clock tabular">{formatTimerClock(appStore.timeTracker.elapsedMs)}</span>
				</button>
				{#if appStore.canEdit}
					<TimerTimeAction
						mode="stop"
						entry={activeTimer}
						nowMs={appStore.timeTracker.nowMs}
						disabled={appStore.timeTracker.busy}
						ariaLabel="Stop active timer"
						onCommit={(endISO) => void appStore.timeTracker.stopTimer(activeTimer, endISO)}
					>
						<Icon name="square" size={14} />
					</TimerTimeAction>
				{/if}
			</div>
		{:else if canStart}
			{#if suggestions.length > 0}
				<div class="timer-bar-suggestions" role="listbox" aria-label="Recent timers">
					{#each suggestions as entry, idx (entry.id)}
						<button
							type="button"
							class="timer-bar-sugg"
							class:is-highlighted={selectedIdx === idx}
							role="option"
							aria-selected={selectedIdx === idx}
							onpointerdown={(e) => {
								e.preventDefault();
								void applySuggestion(entry);
							}}
						>
							<span class="timer-bar-sugg-main">
								<span class="timer-bar-sugg-title">{entry.description || '(no description)'}</span>
								{#if entry.project}
									<span class="timer-bar-sugg-proj">
										<span class="timer-bar-sugg-dot" style:background={entry.projectColor}></span>
										<span>{entry.project}</span>
									</span>
								{/if}
							</span>
							<span class="timer-bar-sugg-play" aria-hidden="true">
								<Icon name="play" size={13} />
							</span>
						</button>
					{/each}
				</div>
			{/if}

			<form
				class="timer-pill"
				onsubmit={(event) => {
					event.preventDefault();
					void startStopwatch();
				}}
			>
				<button
					type="button"
					class="btn btn-icon timer-open-btn"
					class:has-interval={intervalRunning}
					aria-label="Time tracker"
					title={intervalRunning
						? `Interval timer · next in ${formatIntervalCountdown(appStore.timeTracker.intervalRemainingMs)}`
						: 'Open time tracker'}
					onclick={openTimeTracker}
				>
					<Icon name="clock" size={20} />
					{#if intervalRunning}
						<span class="timer-interval-dot" aria-hidden="true"></span>
					{/if}
				</button>
				<input
					bind:this={inputEl}
					bind:value={description}
					type="text"
					maxlength="500"
					aria-label="Stopwatch description"
					placeholder="Start stopwatch…"
					autocomplete="off"
					enterkeyhint="go"
					disabled={appStore.timeTracker.busy}
					oninput={() => {
						suggestionsDismissed = false;
						selectedIdx = -1;
					}}
					onkeydown={handleInputKeydown}
					onfocus={() => {
						inputFocused = true;
						suggestionsDismissed = false;
					}}
					onblur={() => {
						setTimeout(() => {
							inputFocused = false;
							selectedIdx = -1;
						}, 140);
					}}
				/>
				<TimerTimeAction
					mode="start"
					nowMs={appStore.timeTracker.nowMs}
					lastEndMs={appStore.timeTracker.lastEntryEndMs}
					disabled={appStore.timeTracker.busy}
					buttonClass="timer-action-btn"
					ariaLabel="Start stopwatch"
					title="Start stopwatch — hold for earlier start time"
					onCommit={(startISO) => void startStopwatch(startISO)}
				>
					<Icon name="play" size={18} />
				</TimerTimeAction>
			</form>
		{/if}
	</div>
{/if}

<style>
	.timer-layer {
		position: relative;
		flex: 1 1 auto;
		min-width: 0;
		width: 100%;
		max-width: 440px;
		pointer-events: none;
	}

	.timer-bar-suggestions {
		position: absolute;
		bottom: calc(100% + 8px);
		left: 0;
		right: 0;
		z-index: 65;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 6px;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high);
		box-shadow: var(--shadow-md);
		pointer-events: auto;
	}

	.timer-bar-sugg {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		width: 100%;
		min-height: 40px;
		padding: 6px 10px;
		border: 0;
		border-radius: var(--radius-md);
		background: transparent;
		color: var(--text-primary);
		text-align: left;
		transition: background var(--motion-effect-fast);
	}

	.timer-bar-sugg:hover,
	.timer-bar-sugg.is-highlighted {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.timer-bar-sugg:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.timer-bar-sugg-main {
		display: flex;
		flex-direction: column;
		min-width: 0;
		gap: 1px;
	}

	.timer-bar-sugg-title {
		font-size: 13px;
		font-weight: 500;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.timer-bar-sugg-proj {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-size: 11px;
		color: var(--text-muted);
	}

	.timer-bar-sugg-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.timer-bar-sugg-play {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 28px;
		height: 28px;
		border-radius: 50%;
		background: var(--bg-card);
		color: var(--accent);
		flex-shrink: 0;
	}

	.timer-active-title.is-untitled {
		opacity: 0.85;
	}

	.timer-pill {
		display: flex;
		align-items: center;
		gap: 6px;
		width: 100%;
		height: var(--btn-h-md);
		padding: 0 8px;
		border: 0;
		border-radius: var(--radius-pill);
		outline: var(--focus-ring-width) solid transparent;
		outline-offset: var(--focus-ring-inset-offset);
		background: var(--surface-container-high);
		color: var(--text-primary);
		pointer-events: auto;
		transition:
			background var(--motion-effect-default),
			color var(--motion-effect-default),
			outline-color var(--motion-effect-default);
	}

	.timer-pill:not(.is-running):has(input:focus) {
		background: var(--bg-card);
		outline-color: var(--focus-ring);
	}

	.timer-pill.is-running {
		padding: 0 8px 0 0;
		gap: 4px;
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
		overflow: hidden;
	}

	.timer-open-btn {
		position: relative;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border-radius: var(--radius-pill);
		color: var(--text-secondary);
		flex-shrink: 0;
	}

	.timer-interval-dot {
		position: absolute;
		top: 6px;
		right: 6px;
		width: 7px;
		height: 7px;
		border-radius: 50%;
		background: var(--accent);
	}

	.timer-open-btn:hover {
		color: var(--text-primary);
	}

	.timer-pill input {
		display: block;
		flex: 1;
		width: 100%;
		min-width: 0;
		height: 40px;
		min-height: 0;
		padding: 0;
		border: 0;
		outline: none;
		background: transparent;
		color: var(--text-primary);
		font: inherit;
		font-size: 16px;
		line-height: 24px;
	}

	.timer-pill input:focus-visible {
		outline: none;
	}

	.timer-pill input::placeholder {
		color: var(--text-secondary);
		opacity: 1;
	}

	.timer-active-open {
		display: flex;
		align-items: center;
		gap: 10px;
		flex: 1;
		min-width: 0;
		height: 100%;
		padding: 0 10px 0 18px;
		border: 0;
		border-radius: var(--radius-pill) var(--radius-xs) var(--radius-xs) var(--radius-pill);
		background: transparent;
		color: inherit;
		text-align: left;
		transition: background var(--motion-effect-fast);
	}

	.timer-active-open:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.timer-active-open:hover {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 8%, transparent);
	}

	.timer-active-open:active {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 12%, transparent);
	}

	.timer-live-dot {
		width: 9px;
		height: 9px;
		border-radius: 50%;
		flex-shrink: 0;
		animation: osl-timer-pulse 1.8s ease-in-out infinite;
	}

	.timer-active-meta {
		display: flex;
		flex-direction: column;
		justify-content: center;
		min-width: 0;
		flex: 1;
		gap: 1px;
	}

	.timer-active-title {
		font-size: 14px;
		font-weight: 600;
		line-height: 1.25;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.timer-active-project {
		font-size: 12px;
		font-weight: 500;
		line-height: 1.2;
		color: var(--tone-accent-muted);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.timer-live-clock {
		font-size: 15px;
		font-weight: 700;
		letter-spacing: -0.01em;
		color: var(--md-sys-color-on-primary-container);
		flex-shrink: 0;
		white-space: nowrap;
	}

	.timer-pill :global(.timer-action-btn) {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--accent);
		color: var(--accent-fg);
		flex-shrink: 0;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.timer-pill :global(.timer-action-btn:hover:not(:disabled)) {
		background: var(--accent-hover);
	}

	.timer-pill :global(.timer-action-btn:active:not(:disabled)) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.timer-pill :global(.timer-action-btn:disabled) {
		opacity: 0.6;
	}

	@keyframes osl-timer-pulse {
		0%, 100% {
			opacity: 1;
			transform: scale(1);
		}
		50% {
			opacity: 0.45;
			transform: scale(0.82);
		}
	}

	@media (max-width: 399px) {
		.timer-active-open {
			gap: 8px;
			padding: 0 8px 0 14px;
		}
	}

	@media (min-width: 1024px) {
		.timer-layer {
			flex: 0 1 440px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.timer-live-dot {
			animation: none;
		}
		.timer-pill,
		.timer-pill :global(.timer-action-btn) {
			transition: none;
		}
	}
</style>
