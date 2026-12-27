import { describe, expect, it } from 'vitest';
import type { AuthoredItem } from './api/types';
import {
	buildTimeSummary,
	entryDurationMs,
	exportEntriesCSV,
	extractSavedProjects,
	formatCompactDuration,
	formatTimerClock,
	groupEntriesByDay,
	mergeProjects,
	parseDurationInput,
	parseTimeEntry,
	parseTimeOnDate,
	periodBounds,
	recentSuggestions,
	TIME_PROJECTS_PREF_KEY,
	TIME_STREAM_ID
} from './time-tracking';

function makeItem(id: string, fields: Record<string, unknown>, body = ''): AuthoredItem {
	return {
		id,
		stream_id: TIME_STREAM_ID,
		definition_version: 1,
		revision: `rev-${id}`,
		fields,
		body,
		deleted: false,
		sync_status: 'synced',
		source_owned: false,
		protected: false
	};
}

describe('time-tracking pure domain logic', () => {
	it('parses running and completed entries and computes clamped durations', () => {
		const running = parseTimeEntry(
			makeItem('r1', {
				title: 'Focus',
				start_time: '2026-12-27T10:00:00Z',
				end_time: null,
				project: 'open-source-life',
				project_color: '#0b57d0'
			})
		)!;
		expect(running).toBeTruthy();
		expect(running.endMs).toBeNull();
		expect(running.project).toBe('open-source-life');
		expect(formatCompactDuration(0)).toBe('0m');
		// Clock skew before start clamps to 0
		expect(entryDurationMs(running, Date.parse('2026-12-27T09:59:58Z'))).toBe(0);
		expect(entryDurationMs(running, Date.parse('2026-12-27T11:25:05Z'))).toBe((85 * 60 + 5) * 1000);
		expect(formatTimerClock(entryDurationMs(running, Date.parse('2026-12-27T11:25:05Z')))).toBe('1:25:05');
		expect(formatCompactDuration(entryDurationMs(running, Date.parse('2026-12-27T11:25:05Z')))).toBe('1h 25m');
	});

	it('parses human-friendly Toggl duration inputs and local date/time strings', () => {
		expect(parseDurationInput('1h 30m')).toBe(90 * 60_000);
		expect(parseDurationInput('45m')).toBe(45 * 60_000);
		expect(parseDurationInput('1.5h')).toBe(90 * 60_000);
		expect(parseDurationInput('1:30')).toBe(90 * 60_000);
		expect(parseDurationInput('0:05:15')).toBe(315_000);
		expect(parseDurationInput('25')).toBe(25 * 60_000);
		expect(parseDurationInput('invalid')).toBeNull();
		expect(parseDurationInput('1:99')).toBeNull();

		const dt = parseTimeOnDate('2026-12-27', '14:30');
		expect(dt).not.toBeNull();
		expect(dt!.getFullYear()).toBe(2026);
		expect(dt!.getMonth()).toBe(11);
		expect(dt!.getDate()).toBe(27);
		expect(dt!.getHours()).toBe(14);
		expect(dt!.getMinutes()).toBe(30);
		expect(parseTimeOnDate('2026-02-31', '10:00')).toBeNull();
	});

	it('groups identical completed entries per day while keeping running entries standalone', () => {
		const nowMs = Date.parse('2026-12-27T15:00:00Z');
		const entries = [
			parseTimeEntry(makeItem('e1', { title: 'Deep work', project: 'open-source-life', start_time: '2026-12-27T09:00:00Z', end_time: '2026-12-27T10:00:00Z' }))!,
			parseTimeEntry(makeItem('e2', { title: 'Deep work', project: 'open-source-life', start_time: '2026-12-27T11:00:00Z', end_time: '2026-12-27T11:30:00Z' }))!,
			parseTimeEntry(makeItem('e3', { title: 'Deep work', project: 'open-source-life', start_time: '2026-12-27T14:00:00Z', end_time: null }))!
		];

		const grouped = groupEntriesByDay(entries, nowMs, { groupIdentical: true });
		expect(grouped).toHaveLength(1);
		// Running entry stays separate; the two completed identical entries merge into one group.
		expect(grouped[0].groups).toHaveLength(2);
		expect(grouped[0].groups[0].endMs).toBeNull();
		expect(grouped[0].groups[1].entries).toHaveLength(2);
		expect(grouped[0].groups[1].totalMs).toBe(90 * 60_000);
		expect(grouped[0].totalMs).toBe(150 * 60_000);

		const flat = groupEntriesByDay(entries, nowMs, { groupIdentical: false });
		expect(flat[0].groups).toHaveLength(3);
	});

	it('builds accurate summary breakdowns, merges projects, suggests recents, and exports CSV', () => {
		const nowMs = new Date(2026, 11, 27, 16, 0, 0).getTime();
		const s1 = new Date(2026, 11, 27, 9, 0, 0).toISOString();
		const e1 = new Date(2026, 11, 27, 11, 0, 0).toISOString();
		const s2 = new Date(2026, 11, 27, 12, 0, 0).toISOString();
		const e2 = new Date(2026, 11, 27, 13, 0, 0).toISOString();

		const entries = [
			parseTimeEntry(makeItem('a', { title: 'Build, "sync"', project: 'open-source-life', project_color: '#0b57d0', start_time: s1, end_time: e1 }))!,
			parseTimeEntry(makeItem('b', { title: 'Run', project: 'Health', project_color: '#146c2e', start_time: s2, end_time: e2 }))!
		];

		const bounds = periodBounds('today', 0, nowMs);
		const summary = buildTimeSummary(entries, bounds.startMs, bounds.endMs, nowMs);
		expect(summary.totalMs).toBe(3 * 3_600_000);
		expect(summary.entryCount).toBe(2);
		expect(summary.byProject[0]).toMatchObject({ name: 'open-source-life', percent: 67 });
		expect(summary.byProject[1]).toMatchObject({ name: 'Health', percent: 33 });

		const saved = extractSavedProjects({
			[TIME_PROJECTS_PREF_KEY]: {
				revision: 'pref-1',
				value: { projects: [{ name: 'Research', color: '#8957e5' }] }
			}
		});
		expect(saved.revision).toBe('pref-1');
		const merged = mergeProjects(saved.projects, entries);
		expect(merged.map((p) => p.name)).toEqual(['Research', 'open-source-life', 'Health']);

		expect(recentSuggestions(entries, 'sync')).toHaveLength(1);

		const csv = exportEntriesCSV(entries, nowMs);
		expect(csv).toContain('Description,Project,Start date,Start time,End date,End time,Duration');
		expect(csv).toContain('"Build, ""sync""",open-source-life,2026-12-27');
		expect(csv).toContain('2:00:00');
	});
});
