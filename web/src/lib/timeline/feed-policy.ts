import type { StreamDefinition, TimelineRecord } from '../api/types';

const EXCLUDED_STREAM_IDS = new Set(['observations', 'geo']);

export function isFeedStream(stream: StreamDefinition | undefined): boolean {
	if (!stream) return false;
	if (EXCLUDED_STREAM_IDS.has(stream.id)) return false;
	if (stream.origin === 'derived') return false;
	if (stream.display?.renderer === 'metric') return false;
	return true;
}

function hasNumericMetrics(payload: Record<string, unknown>): boolean {
	if (!Array.isArray(payload.metrics)) return false;
	return payload.metrics.some(
		(m) =>
			m &&
			typeof m === 'object' &&
			!Array.isArray(m) &&
			typeof (m as Record<string, unknown>).key === 'string' &&
			typeof (m as Record<string, unknown>).value === 'number' &&
			Number.isFinite((m as Record<string, unknown>).value)
	);
}

/**
 * Decides whether a visible timeline record belongs in the combined feed.
 * Uses only universal stream/payload metadata (no hardcoded third-party source rules).
 */
export function includeRecordInFeed(
	record: TimelineRecord,
	stream: StreamDefinition | undefined
): boolean {
	if (!record.event_time || !Number.isFinite(Date.parse(record.event_time))) return false;
	if (EXCLUDED_STREAM_IDS.has(record.stream_id)) return false;
	if (stream && !isFeedStream(stream)) return false;

	const payload = record.payload || {};
	if (payload.unscheduled || payload.feed === false) return false;
	if (stream?.origin === 'authored') return true;

	// Dense raw metric readings belong in dedicated metric chart columns, not the mixed feed.
	if (payload.dense && hasNumericMetrics(payload) && !payload.skipMetrics) return false;
	if (payload.dense === true) return false;

	return true;
}
