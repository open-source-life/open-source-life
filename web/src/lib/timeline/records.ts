import type { TimelineRecord } from '../api/types';

interface TimelineEntry {
	unscheduled?: boolean;
	entity?: string;
	kind?: string;
	revision?: string;
	observed?: string;
}

/** Normalize the complete loaded window before creating source, metric, or location columns. */
export function visibleTimelineRecords(records: TimelineRecord[]): TimelineRecord[] {
	const unique = new Map<string, TimelineRecord>();
	for (let i = 0; i < records.length; i++) {
		const record = records[i];
		unique.set(`${record.stream_id}\0${record.id}`, record);
	}
	const latest = new Map<string, { observed: string; revision: string; id: string }>();
	for (const record of unique.values()) {
		const payload = (record.payload || {}) as TimelineEntry;
		if (payload.entity && payload.kind !== 'observation' && payload.revision) {
			const observed = payload.observed || '';
			const old = latest.get(payload.entity);
			if (!old || observed > old.observed || (observed === old.observed && record.id < old.id)) {
				latest.set(payload.entity, { observed, revision: payload.revision, id: record.id });
			}
		}
	}
	const out: TimelineRecord[] = [];
	for (const record of unique.values()) {
		const payload = (record.payload || {}) as TimelineEntry;
		if (
			!payload.unscheduled &&
			(!payload.entity ||
				payload.kind === 'observation' ||
				!latest.has(payload.entity) ||
				latest.get(payload.entity)!.id === record.id)
		) {
			out.push(record);
		}
	}
	return out;
}
