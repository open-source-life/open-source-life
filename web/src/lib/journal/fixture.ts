import { execFileSync } from 'node:child_process';
import { hydrateJournal, type JournalData, type MeasuredMetric } from './model';
import { buildPreviewPayload } from './editor';

function fixture(input: unknown) {
	return JSON.parse(execFileSync(process.env.OSL_TEST_JOURNAL!, [], {input: JSON.stringify(input), encoding: 'utf8'}));
}

export function parseJournal(data: JournalData, now: Date) {
	return hydrateJournal(fixture({ data, now }));
}

export function buildLiveMetrics(...args: Parameters<typeof buildPreviewPayload>): MeasuredMetric[] {
	return previewFixture(buildPreviewPayload(...args));
}

export function previewFixture({metrics, ...data}: ReturnType<typeof buildPreviewPayload>): MeasuredMetric[] {
	return fixture({data, metrics});
}
