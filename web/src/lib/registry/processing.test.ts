import { describe, expect, it } from 'vitest';
import type { ProcessingJob } from '../api/types';
import { presentProcessingJob, summarizeProcessing } from './processing';

function makeJob(overrides: Partial<ProcessingJob>): ProcessingJob {
	return {
		id: 'job-1',
		label: 'Worker',
		kind: 'local',
		state: 'idle',
		detail: '',
		progress: 0,
		paused: false,
		last_success: '',
		execution_host: 'host-a',
		daily_limit: 0,
		next_attempt: 0,
		...overrides
	};
}

describe('processing job presentation and summary', () => {
	it('omits local host and timestamp clutter from idle rows', () => {
		const idle = makeJob({
			label: 'Telegram',
			state: 'idle',
			detail: 'Up to date',
			last_success: '2026-11-24T08:03:43Z'
		});
		const view = presentProcessingJob(idle, 'host-a');
		expect(view.category).toBe('idle');
		expect(view.subtitle).toBeNull();
		expect(view.retryable).toBe(false);
		expect(view.tooltip).toContain('Telegram');
		expect(view.tooltip).toContain('Updated');
	});

	it('surfaces concise status for active, error, and remote-host jobs', () => {
		const running = makeJob({
			id: 'media',
			label: 'Audio and video discovery',
			state: 'running',
			detail: '2001 source rows checked'
		});
		const runningView = presentProcessingJob(running, 'host-a');
		expect(runningView.category).toBe('active');
		expect(runningView.pulsing).toBe(true);
		expect(runningView.subtitle).toBe('2001 source rows checked');

		const broken = makeJob({
			id: 'zenmoney',
			label: 'ZenMoney',
			state: 'connection-required',
			detail: '',
			execution_host: 'host-b'
		});
		const brokenView = presentProcessingJob(broken, 'host-a');
		expect(brokenView.category).toBe('issue');
		expect(brokenView.tone).toBe('danger');
		expect(brokenView.retryable).toBe(false);
		expect(brokenView.subtitle).toBe('Needs setup · Other host');
	});

	it('shows scheduled retries instead of ineffective controls and keeps paused jobs quiet', () => {
		const source = makeJob({
			id: 'collect:calendar', state: 'waiting', kind: 'source', detail: 'Quota reached',
			next_attempt: 1797415200, freshness: 'overdue'
		});
		const waiting = presentProcessingJob(source, 'host-a');
		expect(waiting.category).toBe('issue');
		expect(waiting.retryable).toBe(false);
		expect(waiting.subtitle).toContain('Quota reached · Retry ');
		const paused = presentProcessingJob({ ...source, paused: true }, 'host-a');
		expect(paused.category).toBe('paused');
		expect(paused.subtitle).toBe('Paused');
		const stopping = presentProcessingJob({ ...source, state: 'running', paused: true }, 'host-a');
		expect(stopping.subtitle).toBe('Pausing…');
		expect(presentProcessingJob(makeJob({ state: 'error' }), 'host-a').retryable).toBe(true);
	});

	it('keeps new sources and scheduled waits distinct from failures', () => {
		const first = makeJob({ id: 'first', freshness: 'awaiting-data', detail: 'Waiting for a file' });
		const budget = makeJob({ id: 'summaries', kind: 'shared', state: 'waiting', next_attempt: 1797415200 });
		const summary = summarizeProcessing([first, budget], 'host-a');
		expect(summary.idleJobs).toEqual([first]);
		expect(summary.metaById.get('first')).toMatchObject({ tone: 'muted', subtitle: 'Waiting for a file' });
		expect(summary.priorityJobs).toEqual([budget]);
		expect(summary.summaryLabel).toBe('1 waiting');
		expect(summary.summaryTone).toBe('neutral');
		const broken = makeJob({ id: 'setup', state: 'connection-required', freshness: 'awaiting-data' });
		expect(summarizeProcessing([first, budget, broken], 'host-a').summaryLabel).toBe('1 issue');
	});

	it('sorts issues first, then active, paused, and idle, and computes minimal summary', () => {
		const jobs = [
			makeJob({ id: 'z', label: 'Zen', state: 'idle' }),
			makeJob({ id: 'p', label: 'Paused job', state: 'paused', paused: true }),
			makeJob({ id: 'r', label: 'Discovery', state: 'running', detail: 'Scanning' }),
			makeJob({ id: 'e', label: 'Broken', state: 'error', detail: 'Timeout' })
		];

		const summary = summarizeProcessing(jobs, 'host-a');
		expect(summary.sorted.map((j) => j.id)).toEqual(['e', 'r', 'p', 'z']);
		expect(summary.priorityJobs.map((j) => j.id)).toEqual(['e', 'r', 'p']);
		expect(summary.idleJobs.map((j) => j.id)).toEqual(['z']);
		expect(summary.summaryLabel).toBe('1 issue');
		expect(summary.summaryTone).toBe('danger');

		const runningOnly = summarizeProcessing(
			[
				makeJob({ id: 'r', label: 'Discovery', state: 'running' }),
				makeJob({ id: 'z', label: 'Zen', state: 'idle' })
			],
			'host-a'
		);
		expect(runningOnly.summaryLabel).toBe('1 running');
		expect(runningOnly.summaryTone).toBe('accent');

		const allIdle = summarizeProcessing([makeJob({ id: 'z', label: 'Zen', state: 'idle' })], 'host-a');
		expect(allIdle.summaryLabel).toBe('Idle');
		expect(allIdle.summaryTone).toBe('neutral');
	});
});
