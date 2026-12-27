<script lang="ts">
	import { tick } from 'svelte';
	import { canHandleKey, consumeKey } from '../keyboard';
	import {
		DAY_MS,
		isWeekId,
		monday,
		weekId as formatIsoWeekId,
		weekRange
	} from '../journal/model';
	import {
		buildCalendarMonthGrid,
		formatISODate,
		parseISODate,
		shiftISODate,
		type CalendarDayCell
	} from '../registry/formatting';
	import Icon from './Icon.svelte';

	interface Props {
		mode?: 'date' | 'week';
		value?: string;
		timezone?: string;
		clearable?: boolean;
		showJumpInput?: boolean;
		onselect: (value: string) => void;
		onclear?: () => void;
	}

	let {
		mode = 'date',
		value = '',
		timezone,
		clearable = false,
		showJumpInput = false,
		onselect,
		onclear
	}: Props = $props();

	const WEEKDAYS = ['Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa', 'Su'] as const;
	const WEEKDAYS_NARROW = ['M', 'T', 'W', 'T', 'F', 'S', 'S'] as const;
	const MONTHS_SHORT = [
		'Jan',
		'Feb',
		'Mar',
		'Apr',
		'May',
		'Jun',
		'Jul',
		'Aug',
		'Sep',
		'Oct',
		'Nov',
		'Dec'
	] as const;
	const MONTHS_LONG = [
		'January',
		'February',
		'March',
		'April',
		'May',
		'June',
		'July',
		'August',
		'September',
		'October',
		'November',
		'December'
	] as const;

	interface CalendarWeekRow {
		weekId: string;
		weekNum: string;
		range: string;
		days: CalendarDayCell[];
	}

	let todayIso = $derived(formatISODate(new Date(), timezone));

	function weekIdForIso(iso: string): string {
		const parsed = parseISODate(iso);
		if (!parsed) return formatIsoWeekId(Date.UTC(2026, 0, 1));
		const utcDay = Date.UTC(parsed.year, parsed.month - 1, parsed.day);
		const monUtc = utcDay - ((new Date(utcDay).getUTCDay() + 6) % 7) * DAY_MS;
		return formatIsoWeekId(monUtc);
	}

	function partsForWeek(id: string): { year: number; month: number; day: number } | null {
		if (!isWeekId(id)) return null;
		const thu = new Date(monday(id) + 3 * DAY_MS);
		return { year: thu.getUTCFullYear(), month: thu.getUTCMonth() + 1, day: thu.getUTCDate() };
	}

	function valueParts(raw: string): { year: number; month: number; day: number } | null {
		return mode === 'week' ? partsForWeek(raw) : parseISODate(raw);
	}

	let todayWeekId = $derived(weekIdForIso(todayIso));
	let todayParts = $derived(parseISODate(todayIso));
	let selectedParts = $derived(valueParts(value));

	function initialParts() {
		return valueParts(value) ?? parseISODate(todayIso) ?? { year: 2026, month: 1, day: 1 };
	}

	let viewYear = $state(initialParts().year);
	let viewMonth = $state(initialParts().month); // 1..12
	let viewMode = $state<'days' | 'months' | 'years'>('days');

	let jumpText = $state('');
	let jumpInvalid = $state(false);
	let jumpInputEl: HTMLInputElement | undefined = $state();

	$effect(() => {
		const parsed = valueParts(value);
		if (parsed) {
			viewYear = parsed.year;
			viewMonth = parsed.month;
		}
		jumpText = value;
		jumpInvalid = false;
	});

	let focusedIso = $state('');
	let focusedWeekId = $state('');
	let cells = $derived(buildCalendarMonthGrid(viewYear, viewMonth));
	let tabStop = $derived([focusedIso, value, todayIso].find((iso) => cells.some((cell) => cell.iso === iso))
		?? cells.find((cell) => cell.inMonth)!.iso);
	let weekRows = $derived.by<CalendarWeekRow[]>(() => {
		const rows: CalendarWeekRow[] = [];
		for (let i = 0; i < cells.length; i += 7) {
			const days = cells.slice(i, i + 7);
			if (!days.some((day) => day.inMonth)) continue;
			const mon = parseISODate(days[0].iso)!;
			const monUtc = Date.UTC(mon.year, mon.month - 1, mon.day);
			const id = formatIsoWeekId(monUtc);
			rows.push({
				weekId: id,
				weekNum: id.slice(5).toUpperCase(),
				range: weekRange(monUtc),
				days
			});
		}
		return rows;
	});
	let weekTabStop = $derived(
		[focusedWeekId, value, todayWeekId].find((id) => weekRows.some((row) => row.weekId === id))
			?? weekRows[0]?.weekId
			?? ''
	);
	let decadeStart = $derived(Math.floor(viewYear / 12) * 12);
	let decadeYears = $derived(Array.from({ length: 12 }, (_, idx) => decadeStart + idx));

	function stepPrev() {
		if (viewMode === 'days') {
			if (viewMonth === 1) {
				viewMonth = 12;
				viewYear -= 1;
			} else {
				viewMonth -= 1;
			}
		} else if (viewMode === 'months') {
			viewYear -= 1;
		} else {
			viewYear -= 12;
		}
	}

	function stepNext() {
		if (viewMode === 'days') {
			if (viewMonth === 12) {
				viewMonth = 1;
				viewYear += 1;
			} else {
				viewMonth += 1;
			}
		} else if (viewMode === 'months') {
			viewYear += 1;
		} else {
			viewYear += 12;
		}
	}

	function toggleViewMode() {
		if (viewMode === 'days') {
			viewMode = 'months';
		} else if (viewMode === 'months') {
			viewMode = 'years';
		} else {
			viewMode = 'days';
		}
	}

	function pickDay(iso: string) {
		onselect(iso);
	}

	function pickWeek(id: string) {
		onselect(id);
	}

	function pickToday() {
		if (mode === 'week') {
			const parsed = partsForWeek(todayWeekId);
			if (parsed) {
				viewYear = parsed.year;
				viewMonth = parsed.month;
				viewMode = 'days';
			}
			onselect(todayWeekId);
			return;
		}
		const parsed = parseISODate(todayIso);
		if (parsed) {
			viewYear = parsed.year;
			viewMonth = parsed.month;
			viewMode = 'days';
		}
		onselect(todayIso);
	}

	async function handleDayKeyDown(e: KeyboardEvent, iso: string) {
		if (!canHandleKey(e) || e.metaKey || e.ctrlKey || e.altKey) return;
		const root = (e.currentTarget as HTMLElement).closest('.dc-root');
		let targetIso: string;
		const weekday = (new Date(`${iso}T12:00:00Z`).getUTCDay() + 6) % 7;
		switch (e.key) {
			case 'ArrowLeft': targetIso = shiftISODate(iso, -1); break;
			case 'ArrowRight': targetIso = shiftISODate(iso, 1); break;
			case 'ArrowUp': targetIso = shiftISODate(iso, -7); break;
			case 'ArrowDown': targetIso = shiftISODate(iso, 7); break;
			case 'Home': targetIso = shiftISODate(iso, -weekday); break;
			case 'End': targetIso = shiftISODate(iso, 6 - weekday); break;
			case 'PageUp':
			case 'PageDown': {
				const date = new Date(`${iso}T12:00:00Z`);
				const day = date.getUTCDate();
				date.setUTCDate(1);
				date.setUTCMonth(date.getUTCMonth() + (e.key === 'PageUp' ? -1 : 1) * (e.shiftKey ? 12 : 1));
				const lastDay = new Date(Date.UTC(date.getUTCFullYear(), date.getUTCMonth() + 1, 0)).getUTCDate();
				date.setUTCDate(Math.min(day, lastDay));
				targetIso = date.toISOString().slice(0, 10);
				break;
			}
			default: return;
		}
		consumeKey(e);
		const parsed = parseISODate(targetIso)!;
		viewYear = parsed.year;
		viewMonth = parsed.month;
		focusedIso = targetIso;
		await tick();
		root?.querySelector<HTMLButtonElement>(`button[data-iso="${targetIso}"]`)?.focus();
	}

	async function handleWeekKeyDown(e: KeyboardEvent, id: string) {
		if (!canHandleKey(e) || e.metaKey || e.ctrlKey || e.altKey) return;
		const root = (e.currentTarget as HTMLElement).closest('.dc-root');
		let targetWeek = id;
		switch (e.key) {
			case 'ArrowUp':
				targetWeek = formatIsoWeekId(monday(id) - 7 * DAY_MS);
				break;
			case 'ArrowDown':
				targetWeek = formatIsoWeekId(monday(id) + 7 * DAY_MS);
				break;
			case 'Home':
				targetWeek = weekRows[0]?.weekId ?? id;
				break;
			case 'End':
				targetWeek = weekRows.at(-1)?.weekId ?? id;
				break;
			case 'PageUp':
			case 'PageDown': {
				const deltaMonths = (e.key === 'PageUp' ? -1 : 1) * (e.shiftKey ? 12 : 1);
				const dt = new Date(Date.UTC(viewYear, viewMonth - 1 + deltaMonths, 15));
				const rowIdx = Math.max(0, weekRows.findIndex((r) => r.weekId === id));
				consumeKey(e);
				viewYear = dt.getUTCFullYear();
				viewMonth = dt.getUTCMonth() + 1;
				await tick();
				const nextRow = weekRows[Math.min(rowIdx, weekRows.length - 1)] ?? weekRows[0];
				if (nextRow) {
					focusedWeekId = nextRow.weekId;
					await tick();
					root?.querySelector<HTMLButtonElement>(`button[data-week="${nextRow.weekId}"]`)?.focus();
				}
				return;
			}
			default: return;
		}
		consumeKey(e);
		const parsed = partsForWeek(targetWeek);
		if (parsed && !weekRows.some((r) => r.weekId === targetWeek)) {
			viewYear = parsed.year;
			viewMonth = parsed.month;
		}
		focusedWeekId = targetWeek;
		await tick();
		root?.querySelector<HTMLButtonElement>(`button[data-week="${targetWeek}"]`)?.focus();
	}

	function handleGridKeyDown(event: KeyboardEvent) {
		if (!canHandleKey(event) || event.metaKey || event.ctrlKey || event.altKey) return;
		const button = event.target as HTMLButtonElement;
		const buttons = Array.from((event.currentTarget as HTMLElement).querySelectorAll<HTMLButtonElement>('button'));
		const index = buttons.indexOf(button);
		if (index < 0) return;
		let next: number;
		switch (event.key) {
			case 'ArrowLeft': next = index - 1; break;
			case 'ArrowRight': next = index + 1; break;
			case 'ArrowUp': next = index - 3; break;
			case 'ArrowDown': next = index + 3; break;
			case 'Home': next = 0; break;
			case 'End': next = buttons.length - 1; break;
			default: return;
		}
		consumeKey(event);
		buttons[Math.max(0, Math.min(buttons.length - 1, next))]?.focus();
	}

	function handleJumpSubmit(e: SubmitEvent) {
		e.preventDefault();
		const trimmed = jumpText.trim();
		const parsed = parseISODate(trimmed);
		if (!parsed) {
			jumpInvalid = true;
			return;
		}
		jumpInvalid = false;
		viewYear = parsed.year;
		viewMonth = parsed.month;
		viewMode = 'days';
		onselect(trimmed);
	}

	export function focusInput() {
		jumpInputEl?.focus();
		jumpInputEl?.select();
	}
</script>

<div class="dc-root" class:is-week={mode === 'week'}>
	{#if showJumpInput && mode === 'date'}
		<form class="dc-jump" onsubmit={handleJumpSubmit}>
			<input
				bind:this={jumpInputEl}
				type="text"
				inputmode="numeric"
				autocomplete="off"
				spellcheck="false"
				placeholder="YYYY-MM-DD"
				maxlength="10"
				aria-label="Date (YYYY-MM-DD)"
				aria-invalid={jumpInvalid}
				class="input control-sm dc-jump-input tabular"
				class:is-invalid={jumpInvalid}
				bind:value={jumpText}
				oninput={() => {
					jumpInvalid = false;
					const parsed = parseISODate(jumpText.trim());
					if (parsed) {
						viewYear = parsed.year;
						viewMonth = parsed.month;
					}
				}}
			/>
			<button type="submit" class="btn btn-sm btn-primary">Go</button>
		</form>
		{#if jumpInvalid}
			<div class="dc-jump-err text-danger" role="alert">Use YYYY-MM-DD</div>
		{/if}
	{/if}

	<div class="dc-header">
		<button
			type="button"
			class="dc-nav"
			aria-label={viewMode === 'days' ? 'Previous month' : viewMode === 'months' ? 'Previous year' : 'Previous years'}
			onclick={stepPrev}
		>
			<Icon name="chevron-left" size={16} />
		</button>

		<button
			type="button"
			class="dc-title tabular"
			onclick={toggleViewMode}
			aria-label={viewMode === 'days' ? 'Choose month and year' : viewMode === 'months' ? 'Choose year' : mode === 'week' ? 'Back to weeks' : 'Back to days'}
		>
			<span>
				{#if viewMode === 'days'}
					{MONTHS_LONG[viewMonth - 1]} {viewYear}
				{:else if viewMode === 'months'}
					{viewYear}
				{:else}
					{decadeStart}–{decadeStart + 11}
				{/if}
			</span>
			<span class="dc-title-chevron" class:is-open={viewMode !== 'days'} aria-hidden="true">
				<Icon name="chevron-down" size={14} />
			</span>
		</button>

		<button
			type="button"
			class="dc-nav"
			aria-label={viewMode === 'days' ? 'Next month' : viewMode === 'months' ? 'Next year' : 'Next years'}
			onclick={stepNext}
		>
			<Icon name="chevron-right" size={16} />
		</button>
	</div>

	{#if viewMode === 'days' && mode === 'week'}
		<div class="dc-weekdays dc-weekdays-week" aria-hidden="true">
			<span class="dc-weekday"></span>
			{#each WEEKDAYS_NARROW as wd}
				<span class="dc-weekday">{wd}</span>
			{/each}
		</div>

		<div class="dc-week-list" role="group" aria-label={`${MONTHS_LONG[viewMonth - 1]} ${viewYear}`}>
			{#each weekRows as row (row.weekId)}
				{@const isSelected = value === row.weekId}
				{@const isCurrent = todayWeekId === row.weekId}
				<button
					type="button"
					class="dc-week tabular"
					class:is-today={isCurrent}
					class:is-selected={isSelected}
					data-week={row.weekId}
					tabindex={weekTabStop === row.weekId ? 0 : -1}
					onfocus={() => (focusedWeekId = row.weekId)}
					aria-label={`${row.weekId} (${row.range})`}
					aria-pressed={isSelected}
					aria-current={isCurrent ? 'date' : undefined}
					onclick={() => pickWeek(row.weekId)}
					onkeydown={(e) => handleWeekKeyDown(e, row.weekId)}
				>
					<span class="dc-week-num">{row.weekNum}</span>
					{#each row.days as cell (cell.iso)}
						<span
							class="dc-week-day"
							class:is-outside={!cell.inMonth}
							class:is-day-today={cell.iso === todayIso}
						>
							{cell.day}
						</span>
					{/each}
				</button>
			{/each}
		</div>
	{:else if viewMode === 'days'}
		<div class="dc-weekdays" aria-hidden="true">
			{#each WEEKDAYS as wd}
				<span class="dc-weekday">{wd}</span>
			{/each}
		</div>

		<div class="dc-grid" role="group" aria-label={`${MONTHS_LONG[viewMonth - 1]} ${viewYear}`}>
			{#each cells as cell (cell.iso)}
				{@const isSelected = value === cell.iso}
				{@const isToday = todayIso === cell.iso}
				<button
					type="button"
					class="dc-day tabular"
					class:is-outside={!cell.inMonth}
					class:is-today={isToday}
					class:is-selected={isSelected}
					data-iso={cell.iso}
					tabindex={tabStop === cell.iso ? 0 : -1}
					onfocus={() => focusedIso = cell.iso}
					aria-label={cell.iso}
					aria-pressed={isSelected}
					aria-current={isToday ? 'date' : undefined}
					onclick={() => pickDay(cell.iso)}
					onkeydown={(e) => handleDayKeyDown(e, cell.iso)}
				>
					{cell.day}
				</button>
			{/each}
		</div>
	{:else if viewMode === 'months'}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="dc-grid-3" onkeydown={handleGridKeyDown}>
			{#each MONTHS_SHORT as label, idx}
				{@const monthNum = idx + 1}
				<button
					type="button"
					class="dc-cell-lg"
					class:is-selected={selectedParts?.year === viewYear && selectedParts?.month === monthNum}
					class:is-today={todayParts?.year === viewYear && todayParts?.month === monthNum}
					onclick={() => {
						viewMonth = monthNum;
						viewMode = 'days';
					}}
				>
					{label}
				</button>
			{/each}
		</div>
	{:else}
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="dc-grid-3" onkeydown={handleGridKeyDown}>
			{#each decadeYears as yr}
				<button
					type="button"
					class="dc-cell-lg tabular"
					class:is-selected={selectedParts?.year === yr}
					class:is-today={todayParts?.year === yr}
					onclick={() => {
						viewYear = yr;
						viewMode = 'months';
					}}
				>
					{yr}
				</button>
			{/each}
		</div>
	{/if}

	<div class="dc-footer">
		<button
			type="button"
			class="dc-foot-btn"
			class:is-tonal={mode === 'week' && value !== todayWeekId}
			onclick={pickToday}
		>
			{mode === 'week' ? 'This week' : 'Today'}
		</button>
		{#if clearable && value && onclear}
			<button type="button" class="dc-foot-btn dc-clear" onclick={onclear}>Clear</button>
		{/if}
	</div>
</div>

<style>
	.dc-root {
		width: min(316px, calc(100vw - 40px));
		max-width: 100%;
		display: flex;
		flex-direction: column;
		gap: 8px;
		user-select: none;
	}

	.dc-root.is-week {
		width: min(328px, calc(100vw - 40px));
	}

	.dc-jump {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.dc-jump-input {
		flex: 1;
		min-width: 0;
		border-radius: var(--radius-pill);
	}

	.dc-jump-input.is-invalid {
		outline: var(--focus-ring-width) solid var(--tone-danger);
		outline-offset: var(--focus-ring-inset-offset);
	}

	.dc-jump-err {
		font-size: 12px;
		margin-top: -4px;
		padding-left: 12px;
	}

	.dc-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 4px;
	}

	.dc-nav {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		border-radius: var(--radius-pill);
		color: var(--text-secondary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.dc-nav:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}

	.dc-nav:active {
		background: var(--state-pressed);
		border-radius: var(--radius-md);
	}

	.dc-title {
		flex: 1;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: 6px;
		height: 44px;
		padding: 0 12px;
		border-radius: var(--radius-pill);
		font-size: 15px;
		font-weight: 600;
		letter-spacing: -0.01em;
		color: var(--text-primary);
		transition:
			background var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.dc-title:hover {
		background: var(--state-hover);
	}

	.dc-title:active {
		background: var(--state-pressed);
		border-radius: var(--radius-md);
	}

	.dc-title-chevron {
		display: inline-flex;
		align-items: center;
		color: var(--text-secondary);
		transition: transform var(--motion-effect-fast);
	}

	.dc-title-chevron.is-open {
		transform: rotate(180deg);
	}

	.dc-weekdays {
		display: grid;
		grid-template-columns: repeat(7, 1fr);
		gap: 4px;
	}

	.dc-weekdays-week {
		grid-template-columns: 38px repeat(7, 1fr);
		gap: 0;
		padding: 0 4px;
	}

	.dc-weekday {
		text-align: center;
		font-size: 11px;
		font-weight: 600;
		color: var(--text-faint);
		line-height: 24px;
	}

	.dc-week-list {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.dc-week {
		display: grid;
		grid-template-columns: 38px repeat(7, 1fr);
		align-items: center;
		width: 100%;
		height: 44px;
		padding: 0 4px;
		border: 0;
		border-radius: var(--radius-pill);
		background: transparent;
		color: var(--text-primary);
		font-size: 13px;
		font-weight: 500;
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.dc-week:hover:not(.is-selected):not(.is-today) {
		background: var(--state-hover);
	}

	.dc-week:active {
		border-radius: var(--radius-md);
	}

	.dc-week.is-today:not(.is-selected) {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.dc-week.is-today:not(.is-selected):hover {
		background: var(--tonal-bg-hover);
	}

	.dc-week.is-selected {
		background: var(--tone-accent-solid);
		color: var(--tone-accent-solid-fg);
	}

	.dc-week.is-selected:hover {
		background: var(--tone-accent-solid-hover);
	}

	.dc-week-num {
		font-size: 11px;
		font-weight: 600;
		letter-spacing: 0.01em;
		color: var(--text-faint);
		text-align: center;
	}

	.dc-week.is-today .dc-week-num,
	.dc-week.is-selected .dc-week-num {
		color: inherit;
		opacity: 0.78;
	}

	.dc-week-day {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: 36px;
		line-height: 1;
	}

	.dc-week-day.is-outside {
		color: var(--text-faint);
		opacity: 0.65;
	}

	.dc-week.is-selected .dc-week-day.is-outside,
	.dc-week.is-today .dc-week-day.is-outside {
		color: inherit;
		opacity: 0.6;
	}

	.dc-week-day.is-day-today {
		font-weight: 700;
	}

	.dc-week-day.is-day-today::after {
		content: '';
		position: absolute;
		bottom: 4px;
		width: 4px;
		height: 4px;
		border-radius: 50%;
		background: currentColor;
		opacity: 0.85;
	}

	.dc-grid {
		display: grid;
		grid-template-columns: repeat(7, 1fr);
		gap: 4px;
	}

	.dc-day {
		position: relative;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 100%;
		max-width: 48px;
		height: auto;
		aspect-ratio: 1;
		box-sizing: border-box;
		border: 0;
		border-radius: 50%;
		font-size: 13px;
		font-weight: 500;
		color: var(--text-primary);
		transition: background var(--motion-effect-fast), color var(--motion-effect-fast), border-color var(--motion-effect-fast);
	}

	.dc-day:hover:not(.is-selected),
	.dc-cell-lg:hover:not(.is-selected) {
		background: var(--state-hover);
	}

	.dc-day.is-outside {
		color: var(--text-faint);
	}

	.dc-day.is-outside:hover:not(.is-selected) {
		color: var(--text-primary);
	}

	.dc-day.is-today:not(.is-selected),
	.dc-cell-lg.is-today:not(.is-selected) {
		color: var(--tonal-fg);
		background: var(--tonal-bg);
	}

	.dc-day.is-selected,
	.dc-cell-lg.is-selected {
		background: var(--tone-accent-solid);
		color: var(--tone-accent-solid-fg);
	}

	.dc-day.is-selected:hover,
	.dc-cell-lg.is-selected:hover {
		background: var(--tone-accent-solid-hover);
	}

	.dc-grid-3 {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 8px;
		padding: 6px 0;
	}

	.dc-cell-lg {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: 48px;
		box-sizing: border-box;
		border: 0;
		border-radius: var(--radius-pill);
		font-size: 13px;
		font-weight: 500;
		color: var(--text-primary);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape);
	}

	.dc-cell-lg:active {
		border-radius: var(--radius-md);
	}

	.dc-footer {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding-top: 2px;
	}

	.dc-foot-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		height: var(--btn-h-sm);
		padding: 0 16px;
		border-radius: var(--radius-pill);
		font-size: 14px;
		font-weight: 500;
		color: var(--tone-accent);
		transition:
			background var(--motion-effect-fast),
			color var(--motion-effect-fast),
			border-radius var(--motion-shape),
			transform var(--motion-spatial-fast);
	}

	.dc-foot-btn:hover {
		background: var(--state-hover);
	}

	.dc-foot-btn:active {
		border-radius: var(--radius-btn-pressed-xs);
		transform: scale(0.97);
	}

	.dc-foot-btn.is-tonal {
		background: var(--tonal-bg);
		color: var(--tonal-fg);
	}

	.dc-foot-btn.is-tonal:hover {
		background: var(--tonal-bg-hover);
	}

	.dc-clear {
		color: var(--text-muted);
	}

	.dc-clear:hover {
		background: var(--state-hover);
		color: var(--text-primary);
	}
</style>
