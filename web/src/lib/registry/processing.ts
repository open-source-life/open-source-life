import type { ProcessingJob } from '../api/types';
import { formatExactTimestamp } from './formatting';

export type JobTone = 'danger' | 'warning' | 'accent' | 'muted' | 'success';
export type JobCategory = 'issue' | 'active' | 'waiting' | 'paused' | 'idle';

export interface JobPresentation {
	priority: number;
	tone: JobTone;
	category: JobCategory;
	subtitle: string | null;
	retryable: boolean;
	pulsing: boolean;
	tooltip: string;
}

export interface ProcessingSummary {
	sorted: ProcessingJob[];
	priorityJobs: ProcessingJob[];
	idleJobs: ProcessingJob[];
	metaById: ReadonlyMap<string, JobPresentation>;
	summaryLabel: string;
	summaryTone: 'neutral' | 'accent' | 'warning' | 'danger';
}

const RETRYABLE_STATES = new Set(['error', 'waiting', 'connection-required']);

function stateLabel(state: string): string {
	switch (state) {
		case 'connection-required':
			return 'Needs setup';
		case 'running':
			return 'Running';
		case 'queued':
			return 'Queued';
		case 'paused':
			return 'Paused';
		case 'waiting':
			return 'Waiting';
		case 'partial':
			return 'Partial';
		case 'error':
			return 'Error';
		case 'idle':
			return 'Idle';
		default:
			return state || 'Idle';
	}
}

export function presentProcessingJob(job: ProcessingJob, localHost: string): JobPresentation {
	const detail = job.detail?.trim() || '';
	const otherHost = Boolean(job.execution_host && localHost && job.execution_host !== localHost);
	// The service keeps collector and provider deadlines even after a manual retry.
	const scheduled = job.id.startsWith('collect:') || (job.kind !== 'local' && job.state !== 'error');
	const retryable = RETRYABLE_STATES.has(job.state) && !scheduled && !otherHost && !job.paused
		&& job.kind !== 'agent' && job.kind !== 'external';

	let priority: number;
	let tone: JobTone;
	let category: JobCategory;
	let subtitle: string | null = null;
	let pulsing = false;

	if (job.state === 'running') {
		priority = 2;
		tone = 'accent';
		category = 'active';
		pulsing = true;
		subtitle = job.paused ? 'Pausing…' : detail || 'Running';
	} else if (job.paused || job.state === 'paused') {
		priority = 3;
		tone = 'muted';
		category = 'paused';
		subtitle = 'Paused';
	} else if (job.state === 'error' || job.state === 'connection-required') {
		priority = 0;
		tone = 'danger';
		category = 'issue';
		subtitle = detail || stateLabel(job.state);
	} else if (job.state === 'waiting' && scheduled && job.next_attempt > 0 && job.freshness !== 'overdue') {
		// Rate limits and daily budgets have their own retry schedule.
		priority = 3;
		tone = 'muted';
		category = 'waiting';
		subtitle = detail || stateLabel(job.state);
	} else if (job.state === 'waiting' || job.state === 'partial') {
		priority = 1;
		tone = 'warning';
		category = 'issue';
		subtitle = detail || stateLabel(job.state);
	} else if (job.freshness === 'overdue') {
		priority = 1;
		tone = 'warning';
		category = 'issue';
		subtitle = job.checked_at ? `Last checked ${formatExactTimestamp(job.checked_at)}` : 'Overdue';
	} else if (job.state === 'queued') {
		priority = 2;
		tone = 'accent';
		category = 'active';
		subtitle = detail || 'Queued';
	} else {
		priority = 4;
		const awaiting = job.freshness === 'awaiting-data';
		tone = awaiting ? 'muted' : 'success';
		category = 'idle';
		subtitle = awaiting ? detail || 'Waiting for first check'
			: job.checked_at ? `Checked ${formatExactTimestamp(job.checked_at)}` : null;
	}

	if (otherHost) {
		subtitle = subtitle ? `${subtitle} · Other host` : 'Other host';
	} else if (scheduled && RETRYABLE_STATES.has(job.state) && !job.paused && job.next_attempt > 0) {
		subtitle += ` · Retry ${formatExactTimestamp(new Date(job.next_attempt * 1000).toISOString())}`;
	}

	const tooltipParts = [job.label, stateLabel(job.state)];
	if (detail) tooltipParts.push(detail);
	if (job.last_success) tooltipParts.push(`Updated ${formatExactTimestamp(job.last_success)}`);
	if (otherHost) tooltipParts.push('Runs on another host');

	return {
		priority,
		tone,
		category,
		subtitle,
		retryable,
		pulsing,
		tooltip: tooltipParts.join(' · ')
	};
}

export function summarizeProcessing(jobs: ProcessingJob[], localHost: string): ProcessingSummary {
	const metaById = new Map<string, JobPresentation>();
	for (const job of jobs) {
		metaById.set(job.id, presentProcessingJob(job, localHost));
	}

	const sorted = [...jobs].sort((a, b) => {
		const pa = metaById.get(a.id)!.priority;
		const pb = metaById.get(b.id)!.priority;
		if (pa !== pb) return pa - pb;
		return a.label.localeCompare(b.label);
	});

	const priorityJobs: ProcessingJob[] = [];
	const idleJobs: ProcessingJob[] = [];
	let issueCount = 0;
	let dangerCount = 0;
	let activeCount = 0;
	let waitingCount = 0;
	let pausedCount = 0;

	for (const job of sorted) {
		const meta = metaById.get(job.id)!;
		if (meta.category === 'idle') {
			idleJobs.push(job);
		} else {
			priorityJobs.push(job);
		}
		if (meta.category === 'issue') {
			issueCount += 1;
			if (meta.tone === 'danger') dangerCount += 1;
		} else if (meta.category === 'active') {
			activeCount += 1;
		} else if (meta.category === 'waiting') {
			waitingCount += 1;
		} else if (meta.category === 'paused') {
			pausedCount += 1;
		}
	}

	let summaryLabel = '';
	let summaryTone: ProcessingSummary['summaryTone'] = 'neutral';

	if (issueCount > 0) {
		summaryLabel = `${issueCount} ${issueCount === 1 ? 'issue' : 'issues'}`;
		summaryTone = dangerCount > 0 ? 'danger' : 'warning';
	} else if (activeCount > 0) {
		summaryLabel = `${activeCount} ${jobs.some(job => job.state === 'queued') ? 'active' : 'running'}`;
		summaryTone = 'accent';
	} else if (waitingCount > 0) {
		summaryLabel = `${waitingCount} waiting`;
	} else if (jobs.length > 0 && pausedCount === jobs.length) {
		summaryLabel = 'Paused';
		summaryTone = 'neutral';
	} else if (jobs.length > 0) {
		summaryLabel = 'Idle';
		summaryTone = 'neutral';
	}

	return { sorted, priorityJobs, idleJobs, metaById, summaryLabel, summaryTone };
}
