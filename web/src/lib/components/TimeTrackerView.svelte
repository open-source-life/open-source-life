<script lang="ts">
	import { onDestroy, onMount, tick } from 'svelte';
	import { appStore } from '../state/store.svelte';
	import { consumeKey, plainKey, popoverKeyboard } from '../keyboard';
	import { springIn } from '../motion';
	import {
		buildTimeSummary,
		entryDurationMs,
		exportEntriesCSV,
		findPreviousEntryEndMs,
		formatCompactDuration,
		formatTimeOfDay,
		formatTimerClock,
		groupEntriesByDay,
		localDateKey,
		parseDurationInput,
		parseTimeOnDate,
		periodBounds,
		recentSuggestions,
		type SummaryPeriod,
		type TimeEntry,
		type TimeProject
	} from '../time-tracking';
	import Chip from './Chip.svelte';
	import DatePicker from './DatePicker.svelte';
	import Icon from './Icon.svelte';
	import IntervalTimerPanel from './IntervalTimerPanel.svelte';
	import ProjectPicker from './ProjectPicker.svelte';
	import SegmentedControl from './SegmentedControl.svelte';
	import Skeleton from './Skeleton.svelte';
	import TimePicker from './TimePicker.svelte';
	import TimerRecentChips from './TimerRecentChips.svelte';
	import TimerTimeAction from './TimerTimeAction.svelte';

	let { initialTab }: { initialTab?: 'timer' | 'interval' | 'summary' } = $props();

	const tracker = appStore.timeTracker;
	const localTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';

	// Active tab: Timer list, Interval repeating calls, or Summary reports
	let tab = $state<'timer' | 'interval' | 'summary'>('timer');
	let summaryPeriod = $state<SummaryPeriod>('week');
	let summaryOffset = $state(0);

	$effect(() => {
		if (initialTab) {
			tab = initialTab;
		}
	});

	// Idle timer draft (or live-synced fields when a timer is running)
	let draftDescription = $state('');
	let draftProject = $state('');
	let draftProjectColor = $state('');
	let lastSyncedActiveId = $state<string | null>(null);
	let descFocused = $state(false);
	let suggestionsDismissed = $state(false);
	let selectedSuggIdx = $state(-1);
	let startAdjustOpen = $state(false);
	let startAdjustTime = $state('');
	let startAdjustError = $state('');
	let confirmDiscard = $state(false);
	let descSaveTimer: ReturnType<typeof setTimeout> | null = null;

	// Focus targets
	let descInputEl: HTMLInputElement | undefined = $state();
	let manualDescEl: HTMLInputElement | undefined = $state();
	let editDescEl: HTMLInputElement | undefined = $state();
	let clockBtnEl: HTMLButtonElement | undefined = $state();
	let clockWrapEl: HTMLDivElement | undefined = $state();

	// Optional project filter (activated from Summary breakdown) & expanded multi-entry groups
	let filterProject = $state('');
	let expandedGroups = $state<Record<string, boolean>>({});

	// Manual entry composer
	let manualOpen = $state(false);
	let manualDescription = $state('');
	let manualProject = $state('');
	let manualProjectColor = $state('');
	let manualDate = $state(localDateKey(Date.now()));
	let manualStart = $state('');
	let manualExactStartMs = $state<number | null>(null);
	let manualEnd = $state('');
	let manualDuration = $state('30m');
	let manualError = $state('');

	// Inline entry editor
	let editingId = $state<string | null>(null);
	let editDescription = $state('');
	let editProject = $state('');
	let editProjectColor = $state('');
	let editDate = $state('');
	let editStart = $state('');
	let editExactStartMs = $state<number | null>(null);
	let editEnd = $state('');
	let editDuration = $state('');
	let editBody = $state('');
	let editError = $state('');
	let confirmDeleteId = $state<string | null>(null);

	let canEdit = $derived(appStore.canEdit);
	let active = $derived(tracker.activeEntry);

	function cancelPendingDescSave() {
		if (descSaveTimer) {
			clearTimeout(descSaveTimer);
			descSaveTimer = null;
		}
	}

	function scheduleActiveDescriptionSave() {
		cancelPendingDescSave();
		if (!active || !canEdit) return;
		const targetId = active.id;
		descSaveTimer = setTimeout(() => {
			descSaveTimer = null;
			const current = tracker.activeEntry;
			if (!current || current.id !== targetId || !canEdit) return;
			const clean = draftDescription.trim();
			if (clean !== current.description) {
				void tracker.updateEntry(current, { description: clean });
			}
		}, 550);
	}

	async function focusTitleField() {
		if (!canEdit) return;
		await tick();
		const el = descInputEl;
		if (!el || el.disabled) return;
		el.focus({ preventScroll: true });
		const len = el.value.length;
		try {
			el.setSelectionRange(len, len);
		} catch {
			// Some environments disallow setSelectionRange on detached inputs.
		}
		if (tracker.consumeShowKeyboard()) {
			const bridge = (window as Window & { AndroidBridge?: { showKeyboard?: () => void } }).AndroidBridge;
			bridge?.showKeyboard?.();
		}
	}

	function applyPendingDraft() {
		const carried = tracker.consumePendingDraftTitle();
		if (carried && !active) {
			draftDescription = carried;
		}
	}

	// Keep the timer card synced with the currently running entry across devices
	$effect(() => {
		const current = active;
		if (current) {
			if (lastSyncedActiveId !== current.id || !descFocused) {
				draftDescription = current.description;
			}
			draftProject = current.project;
			draftProjectColor = current.projectColor;
			lastSyncedActiveId = current.id;
		} else if (lastSyncedActiveId !== null) {
			cancelPendingDescSave();
			draftDescription = '';
			draftProject = '';
			draftProjectColor = '';
			lastSyncedActiveId = null;
			startAdjustOpen = false;
			confirmDiscard = false;
		}
	});

	// Respond to explicit title-focus requests (widget click, notification tap, TimerBar open)
	$effect(() => {
		const seq = tracker.focusTitleSeq;
		if (seq <= 0 || !canEdit) return;
		tab = 'timer';
		suggestionsDismissed = false;
		applyPendingDraft();
		void focusTitleField();
	});

	onMount(() => {
		if (!tracker.loaded && !tracker.loading) {
			void tracker.init();
		}
		applyPendingDraft();
		if (canEdit && initialTab !== 'interval') {
			void focusTitleField();
		}
		const onDocPointerDown = (event: PointerEvent) => {
			if (startAdjustOpen && event.target instanceof Node && !clockWrapEl?.contains(event.target)) {
				startAdjustOpen = false;
				confirmDiscard = false;
			}
		};
		document.addEventListener('pointerdown', onDocPointerDown, true);
		return () => document.removeEventListener('pointerdown', onDocPointerDown, true);
	});

	onDestroy(() => {
		cancelPendingDescSave();
	});

	let suggestions = $derived.by(() => {
		if (!descFocused || !canEdit || suggestionsDismissed) return [];
		const list = recentSuggestions(tracker.entries, draftDescription, 5);
		if (!active) return list;
		const activeTitle = active.description.toLocaleLowerCase();
		const activeProj = active.project.toLocaleLowerCase();
		return list.filter(
			(e) =>
				e.description.toLocaleLowerCase() !== activeTitle ||
				e.project.toLocaleLowerCase() !== activeProj
		);
	});

	$effect(() => {
		void draftDescription;
		if (selectedSuggIdx >= suggestions.length) {
			selectedSuggIdx = -1;
		}
	});

	// Completed entries only — the running timer lives exclusively in the top Timer card.
	let completedEntries = $derived.by(() => {
		const proj = filterProject.trim().toLocaleLowerCase();
		return tracker.entries.filter((e) => {
			if (e.endMs === null) return false;
			if (proj && e.project.toLocaleLowerCase() !== proj) return false;
			return true;
		});
	});

	let dayGroups = $derived(groupEntriesByDay(completedEntries, tracker.nowMs, { groupIdentical: true }));

	let summaryRange = $derived(periodBounds(summaryPeriod, summaryOffset, tracker.nowMs));
	let summary = $derived(
		buildTimeSummary(tracker.entries, summaryRange.startMs, summaryRange.endMs, tracker.nowMs)
	);
	let maxDayMs = $derived(Math.max(1, ...summary.byDay.map((d) => d.durationMs)));

	async function handleCreateProject(proj: TimeProject) {
		await tracker.saveProject(proj);
	}

	async function handleStopActive(endISO?: string) {
		if (!canEdit || tracker.busy || !active) return;
		cancelPendingDescSave();
		if (draftDescription.trim() !== active.description) {
			await tracker.updateEntry(active, { description: draftDescription.trim() });
		}
		await tracker.stopTimer(tracker.activeEntry ?? active, endISO);
	}

	async function handleStartOrStop(startISO?: string) {
		if (!canEdit || tracker.busy) return;
		cancelPendingDescSave();
		if (active) {
			await handleStopActive();
			return;
		}
		await tracker.startTimer({
			description: draftDescription,
			project: draftProject,
			projectColor: draftProjectColor,
			startISO
		});
	}

	async function commitActiveDescription(options: { keepFocus?: boolean } = {}) {
		cancelPendingDescSave();
		if (!options.keepFocus) {
			descFocused = false;
			selectedSuggIdx = -1;
		}
		if (!active || !canEdit) return;
		const clean = draftDescription.trim();
		if (clean !== active.description) {
			await tracker.updateEntry(active, { description: clean });
		}
	}

	async function handleActiveProjectChange(name: string, color: string) {
		draftProject = name;
		draftProjectColor = color;
		if (active && canEdit) {
			await tracker.updateEntry(active, { project: name, projectColor: color });
		}
	}

	async function handleDiscardActive() {
		if (!active || !canEdit) return;
		if (!confirmDiscard) {
			confirmDiscard = true;
			return;
		}
		cancelPendingDescSave();
		confirmDiscard = false;
		startAdjustOpen = false;
		await tracker.deleteEntry(active);
	}

	function openStartAdjust() {
		if (!active || !canEdit) return;
		startAdjustTime = formatTimeOfDay(active.startMs);
		startAdjustError = '';
		confirmDiscard = false;
		startAdjustOpen = !startAdjustOpen;
	}

	async function applyStartAdjust(minutesEarlier?: number, explicitStartMs?: number) {
		if (!active || !canEdit) return;
		startAdjustError = '';
		let nextStart: Date | null = null;
		if (explicitStartMs !== undefined) {
			nextStart = new Date(Math.min(explicitStartMs, Date.now()));
		} else if (minutesEarlier !== undefined) {
			const candidateMs = active.startMs - minutesEarlier * 60_000;
			nextStart = new Date(Math.min(candidateMs, Date.now()));
		} else {
			nextStart = parseTimeOnDate(localDateKey(active.startMs), startAdjustTime);
		}
		if (!nextStart) {
			startAdjustError = 'Use HH:MM.';
			return;
		}
		if (nextStart.getTime() > Date.now()) {
			startAdjustError = 'Cannot be in the future.';
			return;
		}
		await tracker.updateEntry(active, { startISO: nextStart.toISOString() });
		startAdjustTime = formatTimeOfDay(nextStart.getTime());
		if (minutesEarlier === undefined || explicitStartMs !== undefined) startAdjustOpen = false;
	}

	async function applySuggestion(entry: TimeEntry) {
		cancelPendingDescSave();
		descFocused = false;
		suggestionsDismissed = true;
		selectedSuggIdx = -1;
		if (active) {
			draftDescription = entry.description;
			draftProject = entry.project;
			draftProjectColor = entry.projectColor;
			await tracker.updateEntry(active, {
				description: entry.description,
				project: entry.project,
				projectColor: entry.projectColor
			});
			descInputEl?.blur();
			return;
		}
		await tracker.continueEntry(entry);
		descInputEl?.blur();
	}

	function handleDescKeydown(event: KeyboardEvent) {
		if (suggestions.length > 0) {
			if (plainKey(event, 'ArrowDown')) {
				consumeKey(event);
				selectedSuggIdx = (selectedSuggIdx + 1) % suggestions.length;
				return;
			}
			if (plainKey(event, 'ArrowUp')) {
				consumeKey(event);
				selectedSuggIdx = selectedSuggIdx <= 0 ? suggestions.length - 1 : selectedSuggIdx - 1;
				return;
			}
			if (plainKey(event, 'Escape')) {
				consumeKey(event);
				suggestionsDismissed = true;
				selectedSuggIdx = -1;
				return;
			}
			if (plainKey(event, 'Enter') && selectedSuggIdx >= 0 && suggestions[selectedSuggIdx]) {
				consumeKey(event);
				void applySuggestion(suggestions[selectedSuggIdx]);
				return;
			}
		}
	}

	async function toggleManualComposer() {
		manualOpen = !manualOpen;
		if (manualOpen) {
			const now = Date.now();
			const start = now - 30 * 60_000;
			manualDate = localDateKey(start);
			manualStart = formatTimeOfDay(start);
			manualExactStartMs = null;
			manualEnd = formatTimeOfDay(now);
			manualDuration = '30m';
			manualDescription = '';
			manualProject = '';
			manualProjectColor = '';
			manualError = '';
			await tick();
			manualDescEl?.focus({ preventScroll: true });
		}
	}

	function applyManualDurationPreset(preset: string) {
		manualDuration = preset;
		manualExactStartMs = null;
		const durMs = parseDurationInput(preset);
		if (durMs !== null) {
			const endDate = parseTimeOnDate(manualDate, manualEnd) ?? new Date();
			const startMs = endDate.getTime() - durMs;
			manualDate = localDateKey(startMs);
			manualStart = formatTimeOfDay(startMs);
			manualEnd = formatTimeOfDay(endDate.getTime());
		}
	}

	function snapManualStartToLastEnd(endMs: number) {
		manualDate = localDateKey(endMs);
		manualStart = formatTimeOfDay(endMs);
		manualExactStartMs = endMs;
		const endDate = parseTimeOnDate(manualDate, manualEnd);
		if (endDate && endDate.getTime() >= endMs) {
			manualDuration = formatCompactDuration(endDate.getTime() - endMs);
		} else {
			const nowMs = Date.now();
			if (nowMs >= endMs) {
				manualEnd = formatTimeOfDay(nowMs);
				manualDuration = formatCompactDuration(nowMs - endMs);
			}
		}
	}

	function syncManualFromDuration() {
		const durMs = parseDurationInput(manualDuration);
		const startDate =
			manualExactStartMs !== null &&
			manualDate === localDateKey(manualExactStartMs) &&
			manualStart === formatTimeOfDay(manualExactStartMs)
				? new Date(manualExactStartMs)
				: parseTimeOnDate(manualDate, manualStart);
		if (durMs !== null && startDate) {
			manualEnd = formatTimeOfDay(startDate.getTime() + durMs);
		}
	}

	function syncManualFromTimes() {
		const startDate =
			manualExactStartMs !== null &&
			manualDate === localDateKey(manualExactStartMs) &&
			manualStart === formatTimeOfDay(manualExactStartMs)
				? new Date(manualExactStartMs)
				: parseTimeOnDate(manualDate, manualStart);
		const endDate = parseTimeOnDate(manualDate, manualEnd);
		if (startDate && endDate && endDate.getTime() >= startDate.getTime()) {
			manualDuration = formatCompactDuration(endDate.getTime() - startDate.getTime());
		}
	}

	async function submitManualEntry(event: SubmitEvent) {
		event.preventDefault();
		if (!canEdit || tracker.busy) return;
		manualError = '';
		const startDate =
			manualExactStartMs !== null &&
			manualDate === localDateKey(manualExactStartMs) &&
			manualStart === formatTimeOfDay(manualExactStartMs)
				? new Date(manualExactStartMs)
				: parseTimeOnDate(manualDate, manualStart);
		if (!startDate) {
			manualError = 'Invalid start time.';
			return;
		}
		let endDate = parseTimeOnDate(manualDate, manualEnd);
		if (!endDate) {
			const durMs = parseDurationInput(manualDuration);
			if (durMs !== null) {
				endDate = new Date(startDate.getTime() + durMs);
			}
		}
		if (!endDate) {
			manualError = 'Invalid end time or duration.';
			return;
		}
		if (endDate.getTime() < startDate.getTime()) {
			endDate = new Date(endDate.getTime() + 86_400_000);
		}
		try {
			await tracker.addManualEntry({
				description: manualDescription,
				project: manualProject,
				projectColor: manualProjectColor,
				startISO: startDate.toISOString(),
				endISO: endDate.toISOString()
			});
			manualOpen = false;
		} catch (err) {
			manualError = appStore.describeError(err);
		}
	}

	async function beginEdit(entry: TimeEntry) {
		if (!canEdit) {
			appStore.openSidebar({ kind: 'item', itemId: entry.id });
			return;
		}
		if (editingId === entry.id) {
			editingId = null;
			return;
		}
		editingId = entry.id;
		confirmDeleteId = null;
		editDescription = entry.description;
		editProject = entry.project;
		editProjectColor = entry.projectColor;
		editDate = localDateKey(entry.startMs);
		editStart = formatTimeOfDay(entry.startMs);
		editExactStartMs = null;
		editEnd = entry.endMs !== null ? formatTimeOfDay(entry.endMs) : '';
		editDuration = formatCompactDuration(entryDurationMs(entry, tracker.nowMs));
		editBody = entry.body;
		editError = '';
		await tick();
		editDescEl?.focus({ preventScroll: true });
	}

	function openTodaySummary() {
		summaryPeriod = 'today';
		summaryOffset = 0;
		tab = 'summary';
	}

	function escapeForm(node: HTMLElement, onEscape: () => void) {
		const handle = (event: KeyboardEvent) => {
			if (plainKey(event, 'Escape')) {
				consumeKey(event);
				onEscape();
			}
		};
		node.addEventListener('keydown', handle);
		return {
			update(next: () => void) {
				onEscape = next;
			},
			destroy() {
				node.removeEventListener('keydown', handle);
			}
		};
	}

	function syncEditFromDuration() {
		const durMs = parseDurationInput(editDuration);
		const startDate = parseTimeOnDate(editDate, editStart);
		if (durMs !== null && startDate) {
			editEnd = formatTimeOfDay(startDate.getTime() + durMs);
		}
	}

	function syncEditFromTimes() {
		const startDate = parseTimeOnDate(editDate, editStart);
		const endDate = parseTimeOnDate(editDate, editEnd);
		if (startDate && endDate && endDate.getTime() >= startDate.getTime()) {
			editDuration = formatCompactDuration(endDate.getTime() - startDate.getTime());
		}
	}

	function snapEditStartToLastEnd(endMs: number, entry: TimeEntry) {
		editDate = localDateKey(endMs);
		editStart = formatTimeOfDay(endMs);
		editExactStartMs = endMs;
		const endDate = editEnd.trim() ? parseTimeOnDate(editDate, editEnd) : null;
		const effectiveEndMs =
			endDate !== null
				? endDate.getTime() < endMs
					? endDate.getTime() + 86_400_000
					: endDate.getTime()
				: entry.endMs ?? tracker.nowMs;
		if (effectiveEndMs >= endMs) {
			editDuration = formatCompactDuration(effectiveEndMs - endMs);
		}
	}

	async function saveEdit(entry: TimeEntry) {
		if (!canEdit || tracker.busy) return;
		editError = '';
		const startDate =
			editExactStartMs !== null &&
			editDate === localDateKey(editExactStartMs) &&
			editStart === formatTimeOfDay(editExactStartMs)
				? new Date(editExactStartMs)
				: parseTimeOnDate(editDate, editStart);
		if (!startDate) {
			editError = 'Invalid start time.';
			return;
		}
		let endISO: string | null = null;
		if (editEnd.trim() !== '') {
			let endDate = parseTimeOnDate(editDate, editEnd);
			if (!endDate) {
				editError = 'Invalid end time.';
				return;
			}
			if (endDate.getTime() < startDate.getTime()) {
				endDate = new Date(endDate.getTime() + 86_400_000);
			}
			endISO = endDate.toISOString();
		}
		try {
			await tracker.updateEntry(entry, {
				description: editDescription,
				project: editProject,
				projectColor: editProjectColor,
				startISO: startDate.toISOString(),
				endISO,
				body: editBody
			});
			editingId = null;
		} catch (err) {
			editError = appStore.describeError(err);
		}
	}

	async function handleDelete(entry: TimeEntry) {
		if (!canEdit) return;
		if (confirmDeleteId !== entry.id) {
			confirmDeleteId = entry.id;
			return;
		}
		confirmDeleteId = null;
		editingId = null;
		await tracker.deleteEntry(entry);
	}

	function toggleGroup(key: string) {
		expandedGroups = { ...expandedGroups, [key]: !expandedGroups[key] };
	}

	function filterByProject(name: string) {
		filterProject = name === 'No project' ? '' : name;
		tab = 'timer';
	}

	function downloadCSV() {
		const inRange = tracker.entries.filter((e) => {
			const eEnd = e.endMs ?? tracker.nowMs;
			return e.startMs < summaryRange.endMs && eEnd >= summaryRange.startMs;
		});
		const csv = exportEntriesCSV(inRange, tracker.nowMs);
		const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' });
		const url = URL.createObjectURL(blob);
		const a = document.createElement('a');
		a.href = url;
		a.download = `time-${localDateKey(summaryRange.startMs)}.csv`;
		a.click();
		setTimeout(() => URL.revokeObjectURL(url), 1000);
	}
</script>

<div class="time-view">
	{#if canEdit}
		<section class="timer-card" class:is-running={Boolean(active)} aria-label="Time tracker">
			<form
				class="timer-top-row"
				onsubmit={(e) => {
					e.preventDefault();
					if (active) {
						void commitActiveDescription();
						descInputEl?.blur();
					} else {
						void handleStartOrStop();
					}
				}}
			>
				<div class="desc-wrap">
					<input
						bind:this={descInputEl}
						data-autofocus
						type="text"
						class="timer-desc-input"
						aria-label="What are you working on?"
						placeholder={active ? 'Name this timer…' : 'What are you working on?'}
						autocomplete="off"
						enterkeyhint={active ? 'done' : 'go'}
						maxlength="500"
						bind:value={draftDescription}
						oninput={() => {
							suggestionsDismissed = false;
							selectedSuggIdx = -1;
							if (active) scheduleActiveDescriptionSave();
						}}
						onkeydown={handleDescKeydown}
						onfocus={() => {
							descFocused = true;
							suggestionsDismissed = false;
						}}
						onblur={() => {
							setTimeout(() => {
								if (descFocused) void commitActiveDescription();
							}, 140);
						}}
					/>

					{#if suggestions.length > 0}
						<div class="suggestions-popover" role="listbox" aria-label="Recent entries">
							{#each suggestions as s, idx (s.id)}
								<button
									type="button"
									class="suggestion-row"
									class:is-highlighted={selectedSuggIdx === idx}
									role="option"
									aria-selected={selectedSuggIdx === idx}
									onpointerdown={(e) => {
										e.preventDefault();
										void applySuggestion(s);
									}}
								>
									<span class="sugg-main">
										<span class="sugg-title">{s.description || '(no description)'}</span>
										{#if s.project}
											<span class="sugg-proj">
												<span class="dot" style:background={s.projectColor}></span>
												{s.project}
											</span>
										{/if}
									</span>
									<span
										class="sugg-play"
										aria-hidden="true"
										title={active ? 'Apply to running timer' : 'Start timer'}
									>
										<Icon name={active ? 'check' : 'play'} size={14} />
									</span>
								</button>
							{/each}
						</div>
					{/if}
				</div>

				{#if active}
					<TimerTimeAction
						mode="stop"
						entry={active}
						nowMs={tracker.nowMs}
						disabled={tracker.busy}
						ariaLabel="Stop timer"
						onCommit={(endISO) => void handleStopActive(endISO)}
					>
						<Icon name="square" size={18} />
					</TimerTimeAction>
				{:else}
					<TimerTimeAction
						mode="start"
						nowMs={tracker.nowMs}
						lastEndMs={tracker.lastEntryEndMs}
						disabled={tracker.busy}
						buttonClass="timer-action-btn"
						ariaLabel="Start timer"
						title="Start timer — hold for earlier start time"
						onCommit={(startISO) => void handleStartOrStop(startISO)}
					>
						<Icon name="play" size={18} />
					</TimerTimeAction>
				{/if}
			</form>

			<div class="timer-bottom-row">
				<ProjectPicker
					project={draftProject}
					projectColor={draftProjectColor}
					projects={tracker.projects}
					disabled={tracker.busy}
					onTintedSurface={Boolean(active)}
					onProjectChange={(name, color) => void handleActiveProjectChange(name, color)}
					onCreateProject={handleCreateProject}
				/>

				<div class="clock-wrap" bind:this={clockWrapEl}>
					<button
						bind:this={clockBtnEl}
						type="button"
						class="timer-clock tabular"
						class:is-running={Boolean(active)}
						disabled={!active}
						title={active ? `Started at ${formatTimeOfDay(active.startMs)} — click to adjust or discard` : 'Elapsed time'}
						onclick={openStartAdjust}
					>
						{#if active}
							<span class="live-dot" aria-hidden="true"></span>
						{/if}
						<span>{formatTimerClock(tracker.elapsedMs)}</span>
					</button>

					{#if startAdjustOpen && active}
						<div
							class="start-adjust-popover"
							role="dialog"
							aria-label="Adjust running timer"
							use:popoverKeyboard={{
								dismiss: () => {
									startAdjustOpen = false;
									confirmDiscard = false;
								},
								trigger: () => clockBtnEl
							}}
						>
							<div class="adjust-head">
								<span>Started at {formatTimeOfDay(active.startMs)}</span>
								<button
									type="button"
									class="btn btn-icon btn-sm"
									aria-label="Close"
									onclick={() => {
										startAdjustOpen = false;
										confirmDiscard = false;
									}}
								>
									<Icon name="x" size={14} />
								</button>
							</div>
							<div class="adjust-row">
								<input
									type="text"
									class="input adjust-input tabular"
									aria-label="Start time (HH:MM)"
									placeholder="HH:MM"
									bind:value={startAdjustTime}
									onkeydown={(e) => {
										if (e.key === 'Enter') {
											e.preventDefault();
											void applyStartAdjust();
										}
									}}
								/>
								<button type="button" class="btn btn-sm btn-primary" onclick={() => void applyStartAdjust()}>
									Set
								</button>
							</div>
							{#if tracker.lastEntryEndMs !== null}
								<button
									type="button"
									class="quick-chip quick-chip-wide tabular"
									aria-label={`Set start to last entry end (${formatTimeOfDay(tracker.lastEntryEndMs)})`}
									disabled={tracker.busy || tracker.lastEntryEndMs > tracker.nowMs}
									onclick={() => void applyStartAdjust(undefined, tracker.lastEntryEndMs!)}
								>
									<Icon name="clock" size={13} />
									<span>Last end · {formatTimeOfDay(tracker.lastEntryEndMs)}</span>
								</button>
							{/if}
							<div class="adjust-quick">
								{#each [5, 15, 30] as mins (mins)}
									<button
										type="button"
										class="quick-chip"
										onclick={() => void applyStartAdjust(mins)}
									>
										-{mins}m
									</button>
								{/each}
								<button
									type="button"
									class="quick-chip"
									disabled={active.startMs + 5 * 60_000 > tracker.nowMs}
									onclick={() => void applyStartAdjust(-5)}
								>
									+5m
								</button>
							</div>
							{#if startAdjustError}
								<p class="field-err">{startAdjustError}</p>
							{/if}
							<button
								type="button"
								class="btn btn-sm discard-popover-btn"
								class:is-confirm={confirmDiscard}
								disabled={tracker.busy}
								onclick={() => void handleDiscardActive()}
							>
								<Icon name="trash" size={13} />
								<span>{confirmDiscard ? 'Confirm discard' : 'Discard timer'}</span>
							</button>
						</div>
					{/if}
				</div>
			</div>

			<TimerRecentChips
				activities={tracker.quickActivities}
				nowMs={tracker.nowMs}
				lastEndMs={tracker.lastEntryEndMs}
				disabled={tracker.busy}
				onTintedSurface={Boolean(active)}
				onLaunch={(entry, startISO) => void tracker.continueEntry(entry, startISO)}
			/>
		</section>

		{#if tracker.extraRunningEntries.length > 0}
			<div class="extra-running" role="status">
				{#each tracker.extraRunningEntries as extra (extra.id)}
					<div class="extra-running-row">
						<span>
							Also running: <strong>{extra.description || extra.project || '(no description)'}</strong>
							({formatTimerClock(entryDurationMs(extra, tracker.nowMs))})
						</span>
						<button
							type="button"
							class="btn btn-sm btn-danger"
							onclick={() => void tracker.stopTimer(extra)}
						>
							Stop
						</button>
					</div>
				{/each}
			</div>
		{/if}
	{/if}

	<div class="controls-row">
		<div class="mode-switch">
			<SegmentedControl
				items={[
					{ value: 'timer', label: 'Timer' },
					{ value: 'interval', label: tracker.intervalRunning ? 'Interval ●' : 'Interval' },
					{ value: 'summary', label: 'Summary' }
				]}
				value={tab}
				label="Time tracker mode"
				onchange={(v) => (tab = v === 'summary' ? 'summary' : v === 'interval' ? 'interval' : 'timer')}
			/>
		</div>

		{#if tracker.todayTotalMs > 0}
			<button
				type="button"
				class="today-total-pill tabular"
				title="View today’s summary"
				onclick={openTodaySummary}
			>
				Today {formatCompactDuration(tracker.todayTotalMs)}
			</button>
		{/if}

		{#if canEdit}
			<button
				type="button"
				class="manual-add-btn"
				class:is-open={manualOpen}
				aria-expanded={manualOpen}
				aria-label={manualOpen ? 'Close manual entry' : 'Add manual entry'}
				title={manualOpen ? 'Close manual entry' : 'Add manual entry'}
				onclick={() => void toggleManualComposer()}
			>
				<Icon name={manualOpen ? 'x' : 'plus'} size={20} />
			</button>
		{/if}
	</div>

	{#if manualOpen && canEdit}
		<form
			class="manual-card"
			transition:springIn
			onsubmit={submitManualEntry}
			use:escapeForm={() => {
				manualOpen = false;
			}}
		>
			<input
				bind:this={manualDescEl}
				type="text"
				class="input"
				placeholder="Description"
				aria-label="Manual entry description"
				maxlength="500"
				bind:value={manualDescription}
			/>

			<div class="duration-presets" aria-label="Quick duration">
				{#each ['15m', '30m', '1h', '2h'] as preset (preset)}
					<button
						type="button"
						class="quick-chip"
						class:is-active={manualDuration.trim().toLowerCase() === preset}
						onclick={() => applyManualDurationPreset(preset)}
					>
						{preset}
					</button>
				{/each}
				{#if tracker.lastEntryEndMs !== null}
					<button
						type="button"
						class="quick-chip tabular"
						aria-label={`Set start to last entry end (${formatTimeOfDay(tracker.lastEntryEndMs)})`}
						onclick={() => snapManualStartToLastEnd(tracker.lastEntryEndMs!)}
					>
						Last {formatTimeOfDay(tracker.lastEntryEndMs)}
					</button>
				{/if}
			</div>

			<ProjectPicker
				project={manualProject}
				projectColor={manualProjectColor}
				projects={tracker.projects}
				onProjectChange={(name, color) => {
					manualProject = name;
					manualProjectColor = color;
				}}
				onCreateProject={handleCreateProject}
			/>

			<div class="time-fields">
				<div class="tf-item">
					<span class="tf-label">Date</span>
					<DatePicker bind:value={manualDate} ariaLabel="Entry date" timezone={localTimezone} />
				</div>
				<div class="time-fields-row">
					<div class="tf-item">
						<span class="tf-label">Start</span>
						<TimePicker
							bind:value={manualStart}
							ariaLabel="Start time"
							placeholder="09:00"
							onchange={() => {
								manualExactStartMs = null;
								syncManualFromTimes();
							}}
						/>
					</div>
					<div class="tf-item">
						<span class="tf-label">End</span>
						<TimePicker
							bind:value={manualEnd}
							align="right"
							ariaLabel="End time"
							placeholder="09:30"
							onchange={syncManualFromTimes}
						/>
					</div>
					<label class="tf-item">
						<span class="tf-label">Duration</span>
						<input
							type="text"
							class="input tabular"
							placeholder="30m"
							bind:value={manualDuration}
							onblur={syncManualFromDuration}
						/>
					</label>
				</div>
			</div>

			{#if manualError}
				<div class="notice-error" role="alert">{manualError}</div>
			{/if}

			<div class="form-actions">
				<button type="button" class="btn btn-sm" onclick={() => (manualOpen = false)}>Cancel</button>
				<button type="submit" class="btn btn-sm btn-primary" disabled={tracker.busy}>Add entry</button>
			</div>
		</form>
	{/if}

	{#if tracker.error}
		<div class="notice-error" role="alert">
			<span>{tracker.error}</span>
			<button type="button" class="btn btn-sm btn-subtle" onclick={() => void tracker.refresh()}>Retry</button>
		</div>
	{/if}

	{#if tab === 'interval'}
		<IntervalTimerPanel />
	{:else if tracker.loading && !tracker.loaded}
		<div class="list-box">
			<Skeleton variant="collection-rows" count={4} label="Loading time entries" />
		</div>
	{:else if tab === 'timer'}
		{#if filterProject}
			<div class="active-filter-row">
				<Chip
					label={`Project: ${filterProject} ×`}
					selected
					onclick={() => (filterProject = '')}
				/>
			</div>
		{/if}

		{#if dayGroups.length === 0}
			{#if !active}
				<p class="quiet-empty">
					{filterProject
						? `No entries for ${filterProject}.`
						: 'No entries yet.'}
				</p>
			{/if}
		{:else}
			<div class="days-list">
				{#each dayGroups as day (day.dayKey)}
					<section class="day-card" aria-label={day.label}>
						<header class="day-header">
							<h3 class="day-title">{day.label}</h3>
							<span class="day-total tabular">{formatTimerClock(day.totalMs)}</span>
						</header>

						<ul class="entry-list">
							{#each day.groups as group (group.key)}
								{@const isMulti = group.entries.length > 1}
								{@const isExpanded = Boolean(expandedGroups[group.key])}
								{@const primary = group.entries[0]}

								<li class="entry-item">
									<div class="entry-row">
										{#if isMulti}
											<button
												type="button"
												class="group-count-btn tabular"
												aria-expanded={isExpanded}
												aria-label={`Toggle ${group.entries.length} grouped entries`}
												onclick={() => toggleGroup(group.key)}
											>
												{group.entries.length}
											</button>
										{/if}

										<button
											type="button"
											class="entry-main-btn"
											onclick={() => (isMulti ? toggleGroup(group.key) : beginEdit(primary))}
										>
											<span class="entry-desc" class:is-empty={!group.description}>
												{group.description || '(no description)'}
											</span>
											{#if group.project}
												<span class="entry-project">
													<span class="dot" style:background={group.projectColor}></span>
													<span>{group.project}</span>
												</span>
											{/if}
										</button>

										<div class="entry-right">
											<div class="entry-times tabular">
												<span class="entry-duration">{formatTimerClock(group.totalMs)}</span>
												<span class="entry-range">
													{formatTimeOfDay(group.startMs)} – {group.endMs !== null ? formatTimeOfDay(group.endMs) : 'now'}
												</span>
											</div>

											{#if canEdit}
												<TimerTimeAction
													mode="start"
													nowMs={tracker.nowMs}
													lastEndMs={tracker.lastEntryEndMs}
													disabled={tracker.busy}
													buttonClass="row-action-btn"
													ariaLabel={`Continue ${group.description || group.project || 'timer'}`}
													title="Continue — hold for earlier start time"
													onCommit={(startISO) => void tracker.continueEntry(primary, startISO)}
												>
													<Icon name="play" size={14} />
												</TimerTimeAction>
											{/if}
										</div>
									</div>

									{#if !isMulti && editingId === primary.id}
										{@render entryEditor(primary)}
									{/if}

									{#if isMulti && isExpanded}
										<ul class="sub-entries">
											{#each group.entries as sub (sub.id)}
												<li class="sub-entry">
													<div class="sub-row">
														<button
															type="button"
															class="sub-main"
															onclick={() => beginEdit(sub)}
														>
															<span class="sub-range tabular">
																{formatTimeOfDay(sub.startMs)} – {sub.endMs !== null ? formatTimeOfDay(sub.endMs) : 'now'}
															</span>
															<span class="sub-dur tabular">
																{formatTimerClock(entryDurationMs(sub, tracker.nowMs))}
															</span>
														</button>
														{#if canEdit}
															<TimerTimeAction
																mode="start"
																nowMs={tracker.nowMs}
																lastEndMs={tracker.lastEntryEndMs}
																disabled={tracker.busy}
																buttonClass="row-action-btn is-compact"
																ariaLabel="Continue entry"
																title="Continue — hold for earlier start time"
																onCommit={(startISO) => void tracker.continueEntry(sub, startISO)}
															>
																<Icon name="play" size={13} />
															</TimerTimeAction>
														{/if}
													</div>
													{#if editingId === sub.id}
														{@render entryEditor(sub)}
													{/if}
												</li>
											{/each}
										</ul>
									{/if}
								</li>
							{/each}
						</ul>
					</section>
				{/each}
			</div>

			{#if tracker.hasMore}
				<div class="load-more-wrap">
					<button
						type="button"
						class="btn btn-subtle"
						disabled={tracker.loadingMore}
						onclick={() => void tracker.loadMore()}
					>
						{tracker.loadingMore ? 'Loading…' : 'Load more'}
					</button>
				</div>
			{/if}
		{/if}
	{:else}
		<section class="summary-view" aria-label="Time summary">
			<div class="period-controls">
				<div class="period-chips">
					{#each [
						['today', 'Today'],
						['week', 'Week'],
						['month', 'Month'],
						['30d', '30d']
					] as [val, label] (val)}
						<Chip
							{label}
							selected={summaryPeriod === val}
							pressed={summaryPeriod === val}
							onclick={() => {
								summaryPeriod = val as SummaryPeriod;
								summaryOffset = 0;
							}}
						/>
					{/each}
				</div>

				<div class="period-nav">
					<button
						type="button"
						class="period-nav-btn"
						aria-label="Previous period"
						onclick={() => (summaryOffset -= 1)}
					>
						<Icon name="chevron-left" size={16} />
					</button>
					<span class="period-label">{summaryRange.label}</span>
					<button
						type="button"
						class="period-nav-btn"
						aria-label="Next period"
						disabled={summaryOffset >= 0}
						onclick={() => (summaryOffset = Math.min(0, summaryOffset + 1))}
					>
						<Icon name="chevron-right" size={16} />
					</button>
				</div>
			</div>

			<div class="summary-hero">
				<div>
					<div class="hero-label">Total tracked</div>
					<div class="hero-total tabular">{formatTimerClock(summary.totalMs)}</div>
					<div class="hero-meta">
						{summary.entryCount} {summary.entryCount === 1 ? 'entry' : 'entries'}
					</div>
				</div>
				{#if summary.entryCount > 0}
					<button type="button" class="btn btn-sm btn-subtle" onclick={downloadCSV}>
						<Icon name="download" size={14} />
						<span>CSV</span>
					</button>
				{/if}
			</div>

			{#if summary.byDay.length > 1 && summary.totalMs > 0}
				<div class="chart-card">
					<div class="chart-title">Daily activity</div>
					<div class="bar-chart" role="list" aria-label="Daily tracked hours">
						{#each summary.byDay as day (day.dayKey)}
							{@const pct = Math.round((day.durationMs / maxDayMs) * 100)}
							<div
								class="bar-col"
								role="listitem"
								title={`${day.label}: ${formatCompactDuration(day.durationMs)}`}
							>
								<div class="bar-track">
									<div
										class="bar-fill"
										class:is-today={day.dayKey === localDateKey(tracker.nowMs)}
										style:height={`${day.durationMs > 0 ? Math.max(6, pct) : 0}%`}
									></div>
								</div>
								{#if summary.byDay.length <= 10}
									<span class="bar-label">{day.label.split(',')[0]}</span>
								{/if}
							</div>
						{/each}
					</div>
				</div>
			{/if}

			{#if summary.byProject.length > 0}
				<div class="breakdown-card">
					<div class="chart-title">By project</div>
					<ul class="breakdown-list">
						{#each summary.byProject as proj (proj.name)}
							<li>
								<button
									type="button"
									class="breakdown-row"
									onclick={() => filterByProject(proj.name)}
								>
									<div class="breakdown-head">
										<span class="breakdown-name">
											<span class="dot" style:background={proj.color}></span>
											<span>{proj.name}</span>
										</span>
										<span class="breakdown-val tabular">
											{formatCompactDuration(proj.durationMs)}
											<span class="breakdown-pct">{proj.percent}%</span>
										</span>
									</div>
									<div class="progress-track">
										<div
											class="progress-fill"
											style:width={`${Math.max(3, proj.percent)}%`}
											style:background={proj.color}
										></div>
									</div>
								</button>
							</li>
						{/each}
					</ul>
				</div>
			{/if}

			{#if summary.entryCount === 0}
				<p class="quiet-empty">No entries in {summaryRange.label.toLowerCase()}.</p>
			{/if}
		</section>
	{/if}
</div>

{#snippet entryEditor(entry: TimeEntry)}
	{@const prevEndMs = findPreviousEntryEndMs(tracker.entries, {
		excludeId: entry.id,
		beforeStartMs: entry.startMs,
		maxEndMs: entry.endMs ?? tracker.nowMs
	})}
	<form
		class="inline-editor"
		onsubmit={(e) => {
			e.preventDefault();
			void saveEdit(entry);
		}}
		use:escapeForm={() => {
			editingId = null;
			confirmDeleteId = null;
		}}
	>
		<input
			bind:this={editDescEl}
			type="text"
			class="input"
			placeholder="Description"
			aria-label="Edit description"
			maxlength="500"
			bind:value={editDescription}
		/>

		<ProjectPicker
			project={editProject}
			projectColor={editProjectColor}
			projects={tracker.projects}
			onProjectChange={(name, color) => {
				editProject = name;
				editProjectColor = color;
			}}
			onCreateProject={handleCreateProject}
		/>

		<div class="time-fields">
			<div class="tf-item">
				<span class="tf-label">Date</span>
				<DatePicker bind:value={editDate} ariaLabel="Edit date" timezone={localTimezone} />
			</div>
			<div class="time-fields-row">
				<div class="tf-item">
					<span class="tf-label">Start</span>
					<TimePicker
						bind:value={editStart}
						ariaLabel="Edit start time"
						placeholder="09:00"
						onchange={() => {
							editExactStartMs = null;
							syncEditFromTimes();
						}}
					/>
				</div>
				<div class="tf-item">
					<span class="tf-label">End</span>
					<TimePicker
						bind:value={editEnd}
						align="right"
						ariaLabel="Edit end time"
						placeholder="Running"
						clearable={true}
						onchange={syncEditFromTimes}
					/>
				</div>
				<label class="tf-item">
					<span class="tf-label">Duration</span>
					<input
						type="text"
						class="input tabular"
						bind:value={editDuration}
						onblur={syncEditFromDuration}
					/>
				</label>
			</div>
			{#if prevEndMs !== null}
				<button
					type="button"
					class="quick-chip quick-chip-wide tabular"
					aria-label={`Set start to last entry end (${formatTimeOfDay(prevEndMs)})`}
					title="Set start time to previous entry end"
					onclick={() => snapEditStartToLastEnd(prevEndMs, entry)}
				>
					<Icon name="clock" size={13} />
					<span>Start = Last end · {formatTimeOfDay(prevEndMs)}</span>
				</button>
			{/if}
		</div>

		<textarea
			class="input notes-area"
			rows="2"
			placeholder="Notes (optional)…"
			aria-label="Entry notes"
			bind:value={editBody}
			onkeydown={(e) => {
				if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
					e.preventDefault();
					void saveEdit(entry);
				}
			}}
		></textarea>

		{#if editError}
			<div class="notice-error" role="alert">{editError}</div>
		{/if}

		<div class="editor-footer">
			<div class="editor-footer-left">
				<button
					type="button"
					class="btn btn-sm"
					class:btn-danger={confirmDeleteId === entry.id}
					onclick={() => void handleDelete(entry)}
				>
					<Icon name="trash" size={13} />
					<span>{confirmDeleteId === entry.id ? 'Confirm delete' : 'Delete'}</span>
				</button>
				<button
					type="button"
					class="btn btn-sm"
					title="View revision history"
					onclick={() => appStore.openSidebar({ kind: 'item', itemId: entry.id })}
				>
					<Icon name="history" size={13} />
					<span>History</span>
				</button>
			</div>
			<div class="editor-footer-right">
				<button type="button" class="btn btn-sm" onclick={() => (editingId = null)}>Cancel</button>
				<button type="submit" class="btn btn-sm btn-primary" disabled={tracker.busy}>Save</button>
			</div>
		</div>
	</form>
{/snippet}

<style>
	.time-view {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding-bottom: 24px;
		min-width: 0;
	}

	/* ── Hero Timer Card (single source of truth for running timer) ── */
	.timer-card {
		position: sticky;
		top: 0;
		z-index: 20;
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
		transition: background var(--motion-effect-default);
	}

	.timer-card.is-running {
		background: var(--md-sys-color-primary-container);
		color: var(--md-sys-color-on-primary-container);
	}

	.timer-card.is-running .timer-desc-input {
		color: var(--md-sys-color-on-primary-container);
		caret-color: var(--md-sys-color-on-primary-container);
	}

	.timer-card.is-running .timer-desc-input::placeholder {
		color: color-mix(in srgb, var(--md-sys-color-on-primary-container) 62%, transparent);
	}

	.timer-top-row {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	.desc-wrap {
		position: relative;
		flex: 1;
		min-width: 0;
	}

	.timer-desc-input {
		width: 100%;
		min-width: 0;
		height: var(--btn-h-sm);
		padding: 0 10px;
		border: 0;
		border-radius: var(--radius-md);
		outline: var(--focus-ring-width) solid transparent;
		outline-offset: var(--focus-ring-inset-offset);
		background: transparent;
		color: var(--text-primary);
		font-size: 16px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			outline-color var(--motion-effect-fast);
	}

	.timer-desc-input:focus,
	.timer-desc-input:focus-visible {
		background: var(--bg-input);
		outline-color: var(--focus-ring);
	}

	.timer-card.is-running .timer-desc-input {
		color: inherit;
	}

	.timer-card.is-running .timer-desc-input:focus {
		background: color-mix(in srgb, var(--bg-card) 65%, transparent);
	}

	.timer-desc-input::placeholder {
		color: var(--text-faint);
		font-weight: 400;
	}

	.timer-card.is-running .timer-desc-input::placeholder {
		color: color-mix(in srgb, currentColor 58%, transparent);
	}

	.timer-card :global(.timer-action-btn) {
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

	.timer-card :global(.timer-action-btn:hover:not(:disabled)) {
		background: var(--accent-hover);
	}

	.timer-card :global(.timer-action-btn:active:not(:disabled)) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.timer-bottom-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		min-width: 0;
	}

	.clock-wrap {
		position: relative;
		flex-shrink: 0;
	}

	.timer-clock {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: var(--btn-h-sm);
		padding: 0 12px;
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-faint);
		font-size: 18px;
		font-weight: 700;
		letter-spacing: -0.02em;
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast);
	}

	.timer-clock.is-running {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 12%, transparent);
		color: var(--md-sys-color-on-primary-container);
	}

	.timer-clock.is-running:hover {
		background: color-mix(in srgb, var(--md-sys-color-on-primary-container) 18%, transparent);
	}

	.timer-clock:disabled {
		opacity: 1;
		cursor: default;
	}

	.live-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--md-sys-color-primary);
		animation: time-live-pulse 1.8s ease-in-out infinite;
	}

	@keyframes time-live-pulse {
		0%, 100% { opacity: 1; transform: scale(1); }
		50% { opacity: 0.4; transform: scale(0.8); }
	}

	@media (prefers-reduced-motion: reduce) {
		.live-dot {
			animation: none;
		}
	}

	/* ── Popovers (tonal elevation, zero borders) ── */
	.suggestions-popover {
		position: absolute;
		top: calc(100% + 8px);
		left: 0;
		right: 0;
		z-index: 85;
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 8px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high);
	}

	.suggestion-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		width: 100%;
		min-height: 42px;
		padding: 8px 12px;
		border: 0;
		border-radius: var(--radius-md);
		background: transparent;
		color: var(--text-primary);
		text-align: left;
		transition: background var(--motion-effect-fast);
	}

	.suggestion-row:hover,
	.suggestion-row.is-highlighted {
		background: var(--state-hover);
	}

	.suggestion-row.is-highlighted {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.suggestion-row:focus-visible {
		outline-offset: var(--focus-ring-inset-offset);
	}

	.sugg-main {
		display: flex;
		flex-direction: column;
		min-width: 0;
		gap: 2px;
	}

	.sugg-title {
		font-size: 14px;
		font-weight: 500;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.sugg-proj {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		color: var(--text-muted);
	}

	.sugg-play {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 30px;
		height: 30px;
		border-radius: 50%;
		background: var(--bg-card);
		color: var(--accent);
		flex-shrink: 0;
	}

	.start-adjust-popover {
		position: absolute;
		top: calc(100% + 8px);
		right: 0;
		z-index: 95;
		width: 232px;
		padding: 14px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--surface-container-high);
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.adjust-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		font-size: 13px;
		font-weight: 600;
		color: var(--text-secondary);
	}

	.adjust-row {
		display: flex;
		gap: 8px;
		align-items: center;
	}

	.adjust-input {
		flex: 1;
		min-width: 0;
		height: 40px;
		min-height: 40px;
		background: var(--bg-card);
	}

	.adjust-quick {
		display: flex;
		gap: 6px;
	}

	.quick-chip {
		flex: 1;
		height: var(--btn-h-xs);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-primary);
		font-size: 13px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.quick-chip-wide {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		flex: 0 0 auto;
		width: 100%;
		padding: 0 12px;
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.quick-chip:hover:not(:disabled),
	.quick-chip.is-active {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.quick-chip-wide:hover:not(:disabled) {
		background: var(--tonal-bg-hover);
	}

	.quick-chip.is-active {
		border-radius: var(--radius-btn-selected-sm);
	}

	.quick-chip:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.quick-chip:disabled {
		opacity: 0.4;
		cursor: default;
	}

	.discard-popover-btn {
		width: 100%;
		justify-content: center;
		color: var(--tone-danger);
		background: var(--bg-card);
	}

	.discard-popover-btn:hover:not(:disabled) {
		background: var(--tone-danger-surface);
		color: var(--tone-danger-on-container);
	}

	.discard-popover-btn.is-confirm {
		background: var(--tone-danger-solid);
		color: var(--tone-danger-solid-fg);
	}

	.today-total-pill {
		display: inline-flex;
		align-items: center;
		height: var(--btn-h-sm);
		padding: 0 14px;
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 13px;
		font-weight: 600;
		white-space: nowrap;
		flex-shrink: 0;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.today-total-pill:hover {
		background: var(--tonal-bg-hover);
	}

	.today-total-pill:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.duration-presets {
		display: flex;
		gap: 6px;
	}

	.field-err {
		margin: 0;
		font-size: 12px;
		color: var(--tone-danger);
	}

	.extra-running {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px 14px;
		border-radius: var(--radius-lg);
		background: var(--tone-warning-surface);
		color: var(--tone-warning-on-container);
		font-size: 13px;
	}

	.extra-running-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
	}

	/* ── Single Controls Row: SegmentedControl + Manual Add Button ── */
	.controls-row {
		display: flex;
		align-items: center;
		gap: 8px;
		width: 100%;
	}

	.mode-switch {
		flex: 1;
		min-width: 0;
	}

	.manual-add-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		flex-shrink: 0;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.manual-add-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.manual-add-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.manual-add-btn.is-open {
		background: var(--bg-control);
		color: var(--text-primary);
		border-radius: var(--radius-btn-selected-sm);
	}

	/* ── Manual Composer & Inline Editor ── */
	.manual-card {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 16px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}

	.inline-editor {
		display: flex;
		flex-direction: column;
		gap: 12px;
		margin-top: 10px;
		padding: 14px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-card);
	}

	.time-fields {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.time-fields-row {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 8px;
	}

	.tf-item {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}

	.tf-label {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
		padding-left: 4px;
	}

	.time-fields :global(.input),
	.time-fields :global(.dp-input-btn),
	.time-fields :global(.tp-input-btn) {
		min-height: var(--btn-h-sm);
		height: var(--btn-h-sm);
		padding: 0 10px;
		font-size: 14px;
	}

	.time-fields :global(.input) {
		border-radius: var(--radius-pill);
	}

	.notes-area {
		min-height: 68px;
		padding: 10px 14px;
		border-radius: var(--radius-md);
		font-size: 14px;
		resize: vertical;
	}

	.form-actions,
	.editor-footer {
		display: flex;
		align-items: center;
		justify-content: flex-end;
		gap: 8px;
		flex-wrap: wrap;
	}

	.editor-footer {
		justify-content: space-between;
		padding-top: 4px;
	}

	.editor-footer-left,
	.editor-footer-right {
		display: flex;
		align-items: center;
		gap: 6px;
	}

	.active-filter-row {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.quiet-empty {
		margin: 12px 0;
		text-align: center;
		font-size: 13px;
		color: var(--text-faint);
	}

	/* ── Daily Entry Cards ── */
	.days-list {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.day-card {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 12px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}

	.day-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 2px 6px 4px;
	}

	.day-title {
		margin: 0;
		font-size: 14px;
		font-weight: 600;
		color: var(--text-secondary);
	}

	.day-total {
		font-size: 13px;
		font-weight: 700;
		color: var(--text-primary);
	}

	.entry-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.entry-item {
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-surface);
		padding: 10px 12px;
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.entry-row {
		display: flex;
		align-items: center;
		gap: 10px;
		min-width: 0;
	}

	.group-count-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: var(--btn-h-xs);
		height: var(--btn-h-xs);
		padding: 0 8px;
		border: 0;
		border-radius: var(--radius-sm);
		background: var(--tonal-bg);
		color: var(--tonal-fg);
		font-size: 12px;
		font-weight: 700;
		flex-shrink: 0;
		transition: background var(--motion-effect-fast);
	}

	.group-count-btn:hover {
		background: var(--tonal-bg-hover);
	}

	.entry-main-btn {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: 3px;
		padding: 2px 4px;
		margin: 0 -4px;
		border: 0;
		border-radius: var(--radius-sm);
		background: transparent;
		text-align: left;
		color: var(--text-primary);
	}

	.entry-desc {
		font-size: 14px;
		font-weight: 500;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.entry-desc.is-empty {
		color: var(--text-faint);
		font-weight: 400;
	}

	.entry-project {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
	}

	.dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.entry-right {
		display: flex;
		align-items: center;
		gap: 8px;
		flex-shrink: 0;
	}

	.entry-times {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		gap: 2px;
	}

	.entry-duration {
		font-size: 14px;
		font-weight: 600;
		color: var(--text-primary);
	}

	.entry-range {
		font-size: 11px;
		color: var(--text-faint);
	}

	.days-list :global(.row-action-btn) {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		color: var(--text-secondary);
		flex-shrink: 0;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.days-list :global(.row-action-btn.is-compact) {
		width: var(--btn-h-xs);
		height: var(--btn-h-xs);
	}

	.days-list :global(.row-action-btn:hover:not(:disabled)) {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.days-list :global(.row-action-btn:active:not(:disabled)) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.94);
	}

	/* ── Grouped Sub-entries ── */
	.sub-entries {
		list-style: none;
		margin: 8px 0 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.sub-entry {
		padding: 6px 10px;
		border-radius: var(--radius-sm);
		background: var(--bg-card);
	}

	.sub-row {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.sub-main {
		flex: 1;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 4px 6px;
		margin: 0 -4px;
		border: 0;
		border-radius: var(--radius-xs);
		background: transparent;
		font-size: 13px;
		color: var(--text-secondary);
	}

	.sub-dur {
		font-weight: 600;
		color: var(--text-primary);
	}

	.load-more-wrap {
		display: flex;
		justify-content: center;
		padding-top: 4px;
	}

	/* ── Summary View ── */
	.summary-view {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.period-controls {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.period-chips {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.period-nav {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		padding: 4px;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
	}

	.period-nav-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--btn-h-sm);
		height: var(--btn-h-sm);
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-secondary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.period-nav-btn:hover:not(:disabled) {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.period-nav-btn:active:not(:disabled) {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.95);
	}

	.period-nav-btn:disabled {
		opacity: 0.35;
	}

	.period-label {
		font-size: 14px;
		font-weight: 600;
		color: var(--text-primary);
	}

	.summary-hero {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 12px;
		padding: 20px;
		border: 0;
		border-radius: var(--radius-xl);
		background: var(--bg-card);
	}

	.hero-label {
		font-size: 12px;
		font-weight: 500;
		color: var(--text-muted);
	}

	.hero-total {
		font-size: 30px;
		font-weight: 700;
		letter-spacing: -0.025em;
		color: var(--text-primary);
		line-height: 1.15;
		margin-top: 2px;
	}

	.hero-meta {
		font-size: 13px;
		color: var(--text-muted);
		margin-top: 4px;
	}

	.chart-card,
	.breakdown-card {
		display: flex;
		flex-direction: column;
		gap: 12px;
		padding: 16px;
		border: 0;
		border-radius: var(--radius-lg);
		background: var(--bg-card);
	}

	.chart-title {
		font-size: 13px;
		font-weight: 600;
		color: var(--text-secondary);
	}

	.bar-chart {
		display: flex;
		align-items: flex-end;
		gap: 6px;
		height: 120px;
		padding-top: 6px;
	}

	.bar-col {
		flex: 1;
		min-width: 0;
		height: 100%;
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 6px;
	}

	.bar-track {
		flex: 1;
		width: 100%;
		display: flex;
		align-items: flex-end;
		justify-content: center;
		border-radius: var(--radius-sm);
		background: var(--bg-surface);
		overflow: hidden;
	}

	.bar-fill {
		width: 100%;
		border-radius: var(--radius-sm);
		background: var(--tone-accent-muted);
		transition: height var(--motion-spatial-default);
	}

	.bar-fill.is-today {
		background: var(--accent);
	}

	.bar-label {
		font-size: 11px;
		color: var(--text-faint);
		white-space: nowrap;
	}

	.breakdown-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.breakdown-row {
		width: 100%;
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 12px;
		border: 0;
		border-radius: var(--radius-md);
		background: var(--bg-surface);
		text-align: left;
		color: var(--text-primary);
		transition: background var(--motion-effect-fast);
	}

	.breakdown-row:hover {
		background: var(--bg-card-hover);
	}

	.breakdown-row:active {
		background: var(--bg-card-active);
	}

	.breakdown-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 8px;
		font-size: 14px;
	}

	.breakdown-name {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-weight: 500;
		min-width: 0;
	}

	.breakdown-val {
		font-weight: 600;
		flex-shrink: 0;
	}

	.breakdown-pct {
		margin-left: 6px;
		font-weight: 500;
		color: var(--text-muted);
		font-size: 12px;
	}

	.progress-track {
		height: 8px;
		width: 100%;
		border-radius: var(--radius-pill);
		background: var(--bg-card);
		overflow: hidden;
	}

	.progress-fill {
		height: 100%;
		border-radius: var(--radius-pill);
	}
</style>
