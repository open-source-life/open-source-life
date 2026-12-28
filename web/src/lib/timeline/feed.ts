import type { StreamDefinition, TimelineRecord } from '../api/types';
import { projectStreamCards, type StreamCard } from './layout';
import { includeRecordInFeed } from './feed-policy';
import { visibleTimelineRecords } from './records';
import { dateTimeFormatter } from '../registry/formatting';
import { splitAllDayEntries, type AllDayGroup } from './all-day';

export type FeedCard = StreamCard & { key: string; stream: StreamDefinition };
export type FeedEntry = FeedCard | AllDayGroup<FeedCard>;

/** Prefer a recent entry over a distant future plan when jumping to Now. */
export function nearestFeedIndex(cards: readonly { startMs: number }[], target: number): number {
	let low = 0, high = cards.length;
	while (low < high) {
		const mid = (low + high) >>> 1;
		if (cards[mid].startMs < target) low = mid + 1;
		else high = mid;
	}
	if (!low) return 0;
	if (low === cards.length || target - cards[low - 1].startMs <= cards[low].startMs - target) return low - 1;
	return low;
}

export function buildFeedEntries(
	streams: StreamDefinition[], records: TimelineRecord[], start: number, end: number, nowMs = Date.now()
): FeedEntry[] {
	const { timed, groups } = splitAllDayEntries(buildFeedCards(streams, records, start, end, nowMs));
	if (!groups.length) return timed;
	return [...timed, ...groups].sort((a, b) => a.startMs - b.startMs ||
		Number('entries' in b) - Number('entries' in a) || a.key.localeCompare(b.key));
}

export function feedDateLabel(ms: number, now = Date.now()): { date: string; weekday: string } {
	const [today, tomorrow] = feedDayWindow(now);
	const yesterday = new Date(today);
	yesterday.setDate(yesterday.getDate() - 1);
	const [day] = feedDayWindow(ms);
	return {
		date: day === today ? 'Today' : day === tomorrow ? 'Tomorrow' : day === yesterday.getTime() ? 'Yesterday'
			: dateTimeFormatter({ day: 'numeric', month: 'short', ...(new Date(ms).getFullYear() === new Date(now).getFullYear() ? {} : { year: 'numeric' }) }).format(ms),
		weekday: dateTimeFormatter({ weekday: 'long' }).format(ms)
	};
}

export function feedDayWindow(ms: number): [number, number] {
	const start = new Date(ms);
	start.setHours(0, 0, 0, 0);
	const end = new Date(start);
	end.setDate(end.getDate() + 1);
	return [start.getTime(), end.getTime()];
}

/** Reuse source presentations and route grouping, without time-based positioning. */
export function buildFeedCards(
	streams: StreamDefinition[], records: TimelineRecord[], start: number, end: number, nowMs = Date.now()
): FeedCard[] {
	const definitions = new Map(streams.map(stream => [stream.id, stream]));
	const groups = new Map<string, TimelineRecord[]>();
	for (const record of visibleTimelineRecords(records)) {
		const time = Date.parse(record.event_time || '');
		const isRunningTimer =
			record.stream_id === 'time_entries' &&
			!record.end_time &&
			(record.payload.status === 'running' ||
				(record.payload.fields && !(record.payload.fields as Record<string, unknown>).end_time));
		const effectiveEnd = record.end_time
			? Date.parse(record.end_time)
			: isRunningTimer && nowMs > time
				? nowMs
				: time;
		const overlaps = time < end && (Number.isFinite(effectiveEnd) ? effectiveEnd : time) >= start;
		if (Number.isNaN(time) || !overlaps || !includeRecordInFeed(record, definitions.get(record.stream_id))) continue;
		const group = groups.get(record.stream_id) || [];
		group.push(record);
		groups.set(record.stream_id, group);
	}
	const cards: FeedCard[] = [];
	for (const [id, group] of groups) {
		const stream = definitions.get(id);
		if (!stream) continue;
		for (const card of projectStreamCards(group, stream, start, 1.2, 640, undefined, nowMs)) {
			cards.push({ ...card, key: `${id}:${card.id}`, stream });
		}
	}
	return cards.sort((a, b) => a.startMs - b.startMs || a.key.localeCompare(b.key));
}
