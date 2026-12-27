import { describe, expect, it } from 'vitest';
import type { StreamDefinition, TimelineRecord } from '../api/types';
import { FIXTURE_RECORDS, FIXTURE_STREAMS } from '../api/fixtures';
import { buildTimelineColumns, sourceRecord } from './columns';
import { buildFeedCards, buildFeedEntries, nearestFeedIndex } from './feed';
import { includeRecordInFeed, isFeedStream } from './feed-policy';

function stream(label: string): StreamDefinition {
	return { ...FIXTURE_STREAMS[0], id: label.toLowerCase(), label, origin: 'imported', display: { renderer: 'structured', title_field: 'title' } };
}

function record(source: StreamDefinition, payload: Record<string, unknown> = {}): TimelineRecord {
	return { ...FIXTURE_RECORDS[0], id: 'shared-id', stream_id: source.id, origin: source.origin,
		event_time: '2026-11-25T09:00:00Z', end_time: null, media: [], provenance: { source: source.label },
		payload: { source: source.label, title: 'Useful content', ...payload } };
}

describe('combined Timeline feed', () => {
	it('lands near the selected time, even with a long gap before the next plan', () => {
		const entries = [30, 55, 300, 300, 480].map(startMs => ({ startMs }));
		expect(nearestFeedIndex(entries, 0)).toBe(0);
		expect(nearestFeedIndex(entries, 58)).toBe(1);
		expect(nearestFeedIndex(entries, 299)).toBe(2);
		expect(nearestFeedIndex(entries, 300)).toBe(2);
		expect(nearestFeedIndex(entries, 500)).toBe(4);
		expect(nearestFeedIndex([], 0)).toBe(0);
	});

	it('keeps one all-day group per local date and timed midnight notes separate', () => {
		const notes = stream('Notes'), tasks = stream('Tasks');
		const day = new Date(2026, 10, 25);
		const nextDay = new Date(2026, 10, 26);
		const records = [
			{ ...record(notes, { allDay: true }), id: 'note', event_time: day.toISOString() },
			{ ...record(tasks, { allDay: true }), id: 'task', event_time: new Date(day.getTime() + 3600000).toISOString() },
			{ ...record(notes, { allDay: true }), id: 'tomorrow', event_time: nextDay.toISOString() },
			{ ...record(notes), id: 'timed', event_time: day.toISOString() }
		];
		const entries = buildFeedEntries([notes, tasks], records, 0, Infinity);
		expect(entries).toHaveLength(3);
		expect('entries' in entries[0] && entries[0].entries.map(c => c.record.id)).toEqual(['note', 'task']);
		expect('record' in entries[1] && entries[1].record.id).toBe('timed');
		expect('entries' in entries[2] && entries[2].entries.map(c => c.record.id)).toEqual(['tomorrow']);
		expect(buildFeedEntries([notes, tasks], [...records].reverse(), 0, Infinity)).toEqual(entries);
	});

	it('includes the requested sources and new meaningful sources automatically', () => {
		const sources = ['Toggl', 'Notes', 'Local Notes', 'Recordings', 'Webcam', 'X · Posts', 'OwnTracks',
			'ZenMoney · Transactions', 'Bank Statements · Transactions', 'Spotify', 'Tweek', 'Todoist',
			'Dayflow', 'Habits', 'Principles', 'Issues', 'Google Calendar', 'New source'].map(stream);
		const records = sources.map(s => record(s));
		const view = buildTimelineColumns(sources, records, []);
		const combined = buildFeedCards(sources, records, 0, Infinity).map(card => card.record);
		expect(view.streams.some(s => s.id === 'all')).toBe(false);
		expect(combined.map(r => r.stream_id).sort()).toEqual(sources.map(s => s.id).sort());
		expect(combined.map(sourceRecord).map(r => r.id)).toEqual(records.map(r => r.id));
		expect(records.every(r => r.stream_id !== 'all')).toBe(true);
	});

	it('retains text, audio, video, and photo notes with the original attachments', () => {
		const notes = FIXTURE_STREAMS.find(s => s.id === 'notes')!;
		const records = ['text/plain', 'audio/webm', 'video/mp4', 'image/jpeg'].map((mime, i) => ({
			...record(notes), id: String(i), media: i ? [{ id: `media-${i}`, mime, local: true, remote: false }] : []
		}));
		const view = buildTimelineColumns([notes], records, []);
		const combined = buildFeedCards([notes], records, 0, Infinity).map(card => card.record);
		expect(combined).toHaveLength(4);
		combined.forEach((r, i) => expect(r.media).toBe(records[i].media));
		expect(includeRecordInFeed(record(notes, { source: 'Codex' }), notes)).toBe(true);
	});

	it('excludes derived and metric columns without removing their source records', () => {
		const metric = { ...stream('Sensor'), display: { renderer: 'metric' } };
		const derived = { ...stream('Location'), origin: 'derived' as const };
		expect(isFeedStream(derived)).toBe(false);
		expect(isFeedStream(metric)).toBe(false);
		expect(buildFeedCards([metric, derived], [record(metric), record(derived)], 0, Infinity)).toEqual([]);
	});

	it('filters dense or explicitly excluded entries using generic payload flags', () => {
		const sensor = stream('Wearable');
		expect(includeRecordInFeed(record(sensor, { feed: false }), sensor)).toBe(false);
		expect(includeRecordInFeed(record(sensor, { dense: true }), sensor)).toBe(false);
		expect(includeRecordInFeed(record(sensor, { title: 'Sleep session' }), sensor)).toBe(true);
	});

	it('does not project undated, invalid, or unscheduled records', () => {
		const notes = stream('Notes');
		for (const event_time of [null, 'invalid']) {
			expect(includeRecordInFeed({ ...record(notes), event_time }, notes)).toBe(false);
		}
		expect(includeRecordInFeed(record(notes, { unscheduled: true }), notes)).toBe(false);
	});

	it('sorts records chronologically with stable source identities and keeps station paths', () => {
		const notes = stream('Notes'), troika = stream('Troika');
		const records = [
			{ ...record(notes), id: 'later', event_time: '2026-11-25T11:00:00Z' },
			record(notes),
			{ ...record(troika, { latitude: 55.8, longitude: 37.5, locationType: 'station', presentation: { kind: 'location', primary: 'Station A' } }), id: 'ride-a' },
			{ ...record(troika, { latitude: 55.9, longitude: 37.6, locationType: 'station', presentation: { kind: 'location', primary: 'Station B' } }), id: 'ride-b', event_time: '2026-11-25T18:00:00Z' }
		];
		const cards = buildFeedCards([notes, troika], records, 0, Infinity);
		expect(cards).toHaveLength(3);
		expect(new Set(cards.map(c => c.key)).size).toBe(3);
		expect(cards.map(c => c.startMs)).toEqual([...cards.map(c => c.startMs)].sort((a, b) => a - b));
		expect(cards.find(c => c.stream.id === troika.id)?.mapPoints).toHaveLength(2);
		expect(buildFeedCards([notes], records, Date.parse('2026-11-25T10:00:00Z'), Date.parse('2026-11-26T00:00:00Z')).map(c => c.record.id)).toEqual(['later']);
	});
});
