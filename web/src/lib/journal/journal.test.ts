import { parseJournal, buildLiveMetrics } from '$lib/journal/fixture';
import { describe, expect, it } from 'vitest';
import {
	archiveQuery,
	buildMetricChart,
	buildTimelineModel,
	compactLabel,
	formatValue,
	matchesArchiveQuery,
	monday,
	suggestNextWeekId,
	weekForTimestamp,
	weekId,
	type JournalData,
	type WeekRecordsFile
} from './model';
import {
	createDraftFromWeek,
	isDraftDirty,
	parseDailyTarget,
	parseMetricsDraft,
	parseNumberOrDuration
} from './editor';
import { buildAiPrompt } from './prompt';

const sampleData: JournalData = {
	site: 'https://open-source-life.com/',
	repository: 'https://github.com/open-source-life/open-source-life',
	author: 'Open Source Life',
	email: 'hello@open-source-life.com',
	days: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'],
	updatedAt: '2026-12-14T17:01:22.567Z',
	timeZone: 'Europe/Moscow',
	measures: {
		study: { name: 'Net study time', unit: 's', summary: 'sum' },
		interruptions: { name: 'Task switches', unit: '', summary: 'sum' }
	},
	weeks: {
		'2026-w51': {
			observations: 'assets/records/2026-w51.json',
			title: 'Deferred Optimization',
			hypothesis: 'Wait until evening to evaluate study ideas.',
			method: 'Write one sentence within 15 seconds and resume.',
			metrics: [
				{
					key: 'study',
					dailyTarget: [21600, 21600, 21600, 21600, 21600, 21600, 0],
					values: [21827, null, null, null, null, null, null],
					baseline: [
						[13719, 17359, 17794, 13129, 16458, 0, null],
						[12494, 4868, 0, 0, 0, 0, null],
						[1898, 22125, 22602, 21758, 22656, 22122, null],
						[15020, 21720, 18006, 17127, 1053, 4726, null]
					]
				},
				{
					key: 'interruptions',
					values: [0, null, null, null, null, null, null]
				}
			]
		}
	}
};

describe('journal model', () => {
	it('computes ISO week mondays including week 53 and New Year', () => {
		expect(new Date(monday('2026-w53')).toISOString().slice(0, 10)).toBe('2026-12-28');
		expect(weekId(monday('2026-w53'))).toBe('2026-w53');
		expect(() => monday('2025-w53')).toThrow();
	});

	it('formats durations and recorded zero', () => {









		expect(parseNumberOrDuration('6h')).toBe(21600);
		expect(parseNumberOrDuration('1h30m')).toBe(5400);
		expect(parseNumberOrDuration('45m')).toBe(2700);
		expect(formatValue(21827, { unit: 's' })).toBe('6h 3m 47s');
		expect(formatValue(0, { unit: 's' })).toBe('0s');
		expect(compactLabel(21827, 's')).toBe('6:03');
	});

	it('supports weekly-only metrics, target comparators (<=), and inline formula metric definitions', () => {
		const richData: JournalData = {
			...sampleData,
			weeks: {
				'2026-w51': {
					title: 'Rich Formula Study',
					hypothesis: 'Keep weekly switches <= 5 and hit 30h total study.',
					method: 'Track net study time and commits.',
					metrics: [
						{
							key: 'weekly_commits',
							name: 'Weekly commits',
							unit: 'commits',
							summary: 'count',
							scope: 'weekly',
							formula: 'count("git")',
							target: 10,
							value: 14
						},
						{
							key: 'max_switches',
							name: 'Peak task switches',
							unit: '',
							summary: 'max',
							chart: 'line',
							scope: 'daily',
							formula: 'count("observations", tag="switch")',
							target: 3,
							targetOp: '<=',
							values: [0, 2, 1, null, null, null, null]
						}
					]
				}
			}
		};
		const parsed = parseJournal(richData, new Date('2026-12-16T17:00:00Z'));
		const latest = parsed.latest!;
		expect(latest.metrics).toHaveLength(2);
		expect(latest.metrics[0].scope).toBe('weekly');
		expect(latest.metrics[0].chart).toBe('none');
		expect(latest.metrics[0].value).toBe(14);
		expect(latest.metrics[0].targetMet).toBe(true);
		const weeklyChart = buildMetricChart(latest.metrics[0], undefined, parsed.data.days);
		expect(weeklyChart.chart).toBe('none');
		expect(weeklyChart.bars).toHaveLength(0);
		expect(weeklyChart.comparisonLabel).toBe('Weekly target');

		expect(latest.metrics[1].value).toBe(2);
		expect(latest.metrics[1].targetOp).toBe('<=');
		expect(latest.metrics[1].targetMet).toBe(true);
		const switchesChart = buildMetricChart(latest.metrics[1], undefined, parsed.data.days);
		expect(switchesChart.comparisonPrefix).toBe('≤ ');
	});

	it('parses weeks, daily targets, baseline pages, and labels accurately', () => {
		const parsed = parseJournal(sampleData, new Date('2026-12-14T17:00:00Z'));
		const latest = parsed.latest!;
		expect(latest.id).toBe('2026-w51');
		expect(parsed.label).toBe('This week’s hypothesis');
		expect(latest.metrics[0].daysMet).toBe(1);
		expect(latest.metrics[0].goalDays).toBe(6);
		expect(latest.metrics[0].goal).toBe(21600);
		expect([...parsed.baselinePages.keys()]).toEqual(['2026-w47', '2026-w48', '2026-w49', '2026-w50']);

		const chart = buildMetricChart(latest.metrics[0], undefined, parsed.data.days);
		expect(chart.comparison).toBe(21600);
		expect(chart.comparisonLabel).toBe('Daily goal');
		expect(chart.bars).toHaveLength(7);
		expect(chart.bars[0].unrecorded).toBe(false);
		expect(chart.bars[1].unrecorded).toBe(true);
	});

	it('parses empty journal gracefully without throwing', () => {
		const parsed = parseJournal({ ...sampleData, weeks: {} }, new Date('2026-12-14T17:00:00Z'));
		expect(parsed.weeks).toHaveLength(0);
		expect(parsed.latest).toBeNull();
		expect(parsed.label).toBe('Weekly hypotheses');
	});

	it('suggests current week when free or next open week when occupied', () => {
		const dec14 = new Date('2026-12-14T17:00:00Z'); // 2026-w51 in Europe/Moscow
		expect(suggestNextWeekId({}, 'Europe/Moscow', dec14)).toBe('2026-w51');
		expect(suggestNextWeekId(sampleData.weeks, 'Europe/Moscow', dec14)).toBe('2026-w52');
		expect(suggestNextWeekId({ ...sampleData.weeks, '2026-w52': {} }, 'Europe/Moscow', dec14)).toBe('2026-w53');
	});

	it('tracks draft dirtiness and builds live metric previews safely', () => {
		const base = createDraftFromWeek('2026-w51', sampleData);
		const edited = structuredClone(base);
		expect(isDraftDirty(edited, base)).toBe(false);

		edited.title = 'Updated title';
		expect(isDraftDirty(edited, base)).toBe(true);

		edited.metrics[0].values[1] = '22000';
		const live = buildLiveMetrics(sampleData, edited.metrics, sampleData.weeks['2026-w51']);
		expect(live[0].daysMet).toBe(2);
		expect(live[0].value).toBe(43827);

		// Invalid partial target input never throws during live preview
		edited.metrics[0].dailyTarget = 'not-a-number';
		expect(() => buildLiveMetrics(sampleData, edited.metrics, sampleData.weeks['2026-w51'])).not.toThrow();
		expect(() => parseDailyTarget('not-a-number')).toThrow('Invalid daily target');
	});

	it('recognizes pasted week URLs and keyword queries in archive search', () => {
		const parsed = parseJournal(sampleData, new Date('2026-12-14T17:00:00Z'));
		const latest = parsed.latest!;
		expect(archiveQuery('https://open-source-life.com/2026-w51/').id).toBe('2026-w51');
		expect(matchesArchiveQuery(latest, 'https://open-source-life.com/2026-w51/')).toBe(true);
		expect(matchesArchiveQuery(latest, 'deferred')).toBe(true);
		expect(matchesArchiveQuery(latest, 'unrelated')).toBe(false);
	});

	it('scopes Highlighted data and All data strictly to admin-selected metrics', () => {
		const parsed = parseJournal(sampleData, new Date('2026-12-14T17:00:00Z'));
		const records: WeekRecordsFile = {
			week: '2026-w51',
			sources: [
				{
					name: 'Toggl',
					metric: 'study',
					records: [
						{ day: 1, time: '11:41', title: 'Study', durationSeconds: 1521 },
						{ day: 1, time: '23:40', end: '00:40', title: 'Overnight' }
					]
				},
				{
					name: 'Obsidian review',
					metric: 'interruptions',
					records: [{ day: 1, time: '19:25', title: 'Review', text: 'Done', inferred: 0 }]
				},
				{
					name: 'Sleep · open-source-life',
					metric: 'sleep',
					summary: 'duration',
					records: [{ day: 1, end: '04:54', durationMinutes: 270, title: 'Sleep' }]
				},
				{
					name: 'Private Notes',
					summary: 'count',
					records: [{ day: 1, time: '09:00', title: 'Private' }]
				}
			]
		};
		// By default, only selected week.metrics appear in Highlighted data and All data (sleep & Private Notes excluded).
		const tlDefault = buildTimelineModel(parsed.latest!, parsed.data.days, records, parsed.today, parsed.data.measures);
		expect(tlDefault.startedCalendar).toHaveLength(1);
		expect(tlDefault.hasClock).toBe(true);
		expect(tlDefault.after).toBe(40);
		expect(tlDefault.columns).toHaveLength(2);
		expect(tlDefault.highlightColumns).toHaveLength(2);
		expect(tlDefault.columns[1].cells[0].displayLabel).toBe('0 (inferred)');

		// When admin explicitly selects sleep for Highlighted data and study+sleep for All data:
		const customWeek = {
			...parsed.latest!,
			highlightedMetrics: ['study', 'sleep'],
			allDataMetrics: ['study', 'sleep']
		};
		const tlCustom = buildTimelineModel(customWeek, parsed.data.days, records, parsed.today, {
			...parsed.data.measures,
			sleep: { name: 'Sleep', unit: 's', summary: 'sum', chart: 'bar' }
		});
		expect(tlCustom.highlightColumns.map((c) => c.name)).toEqual(['Toggl', 'Sleep · open-source-life']);
		expect(tlCustom.highlightColumns[1].cells[0].displayLabel).toBe('4h 30m');
		expect(tlCustom.columns.map((c) => c.name)).toEqual(['Toggl', 'Sleep · open-source-life']);
	});

	it('builds AI prompts cleanly without bulk zip download links and allows empty email', () => {
		const parsed = parseJournal({ ...sampleData, email: '' }, new Date('2026-12-14T17:00:00Z'));
		const prompt = buildAiPrompt(parsed.data, parsed.latest!, 'https://open-source-life.com/2026-w51/');
		expect(prompt).toContain('Open Source Life experiment 2026-w51');
		expect(prompt).not.toContain('2026-w51-data.zip');
		expect(prompt).toContain('Full public archive');
	});

	it('resolves the weekly hypothesis for any timestamp using the journal time zone', () => {
		const parsed = parseJournal(sampleData, new Date('2026-12-14T17:00:00Z'));
		// 2026-w51 runs Mon Dec 14 – Sun Dec 20 in Europe/Moscow (UTC+3).
		expect(weekForTimestamp(parsed, Date.parse('2026-12-13T20:59:59Z'))).toBeNull();
		expect(weekForTimestamp(parsed, Date.parse('2026-12-13T21:00:00Z'))?.id).toBe('2026-w51');
		expect(weekForTimestamp(parsed, Date.parse('2026-12-20T20:59:59Z'))?.id).toBe('2026-w51');
		expect(weekForTimestamp(parsed, Date.parse('2026-12-20T21:00:00Z'))).toBeNull();
		expect(weekForTimestamp(null, Date.parse('2026-12-15T12:00:00Z'))).toBeNull();
		expect(weekForTimestamp(parsed, Number.NaN)).toBeNull();
	});

	it('preserves inline metric metadata when saving a week whose measures were synthesized in view data', () => {
		const dataWithSynthesizedMeasure: JournalData = {
			...sampleData,
			measures: {
				...sampleData.measures,
				pre_gate_breaches: { name: 'Pre-gate breaches', unit: 'breaches', summary: 'sum', chart: 'bar' }
			},
			weeks: {
				'2026-w53': {
					title: 'Zero-Input 6h Gate',
					hypothesis: 'Keep phone away before 6h study.',
					method: 'Park phone overnight.',
					metrics: [
						{
							key: 'study',
							name: 'Study (Project: Edu)',
							unit: 's',
							summary: 'sum',
							chart: 'bar',
							dailyTarget: [21600, 21600, 21600, 21600, 21600, 21600, 0],
							values: [null, null, null, null, null, null, null]
						},
						{
							key: 'pre_gate_breaches',
							name: 'Pre-gate breaches',
							unit: 'breaches',
							summary: 'sum',
							chart: 'bar',
							targetOp: '<=',
							dailyTarget: [0, 0, 0, 0, 0, 0, 0],
							values: [null, null, null, null, null, null, null]
						}
					]
				}
			}
		};
		const draft = createDraftFromWeek('2026-w53', dataWithSynthesizedMeasure, []);
		const saved = parseMetricsDraft(draft.metrics, dataWithSynthesizedMeasure, dataWithSynthesizedMeasure.weeks['2026-w53'], []);
		expect(saved[0].name).toBe('Study (Project: Edu)');
		expect(saved[0].unit).toBe('s');
		expect(saved[1].name).toBe('Pre-gate breaches');
		expect(saved[1].unit).toBe('breaches');
		expect(saved[1].targetOp).toBe('<=');
	});
});
