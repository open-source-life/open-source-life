import { describe, expect, it } from 'vitest';
import type { TimelineRecord } from '../api/types';
import { FIXTURE_RECORDS } from '../api/fixtures';
import { visibleTimelineRecords } from './records';
import { buildTimelineColumns } from './columns';

const at = Date.parse('2026-11-24T10:00:00Z');
function record(id: string, seconds = 0, payload: Record<string, unknown> = {}, stream = 'source'): TimelineRecord {
 return { ...FIXTURE_RECORDS[0], id, stream_id: stream, event_time: new Date(at + seconds * 1000).toISOString(),
  end_time: null, media: [], payload };
}

describe('Timeline record visibility', () => {
 it('selects one stable representative for equal-time entity revisions, even when the revision matches', () => {
  const state = { entity: 'task:1', kind: 'state', revision: 'same', observed: '2026-11-24T10:00:00Z' };
  const a = record('a', 0, state, 'tasks'), b = record('b', 0, state, 'tasks');
  expect(visibleTimelineRecords([b, a]).map(r => r.id)).toEqual(['a']);
  expect(visibleTimelineRecords([a, b]).map(r => r.id)).toEqual(['a']);
 });
 it('deduplicates record identities within a column, preserving equal-looking independent events', () => {
  const one = record('one', 0, { title: 'Same title' });
  const updated = { ...one, revision: 'new', payload: { title: 'Updated' } };
  const rows = [one, record('two', 0, one.payload), { ...one, stream_id: 'other' }, updated];
  const result = visibleTimelineRecords(rows);
  expect(result).toHaveLength(3);
  expect(result.find(r => r.stream_id === 'source' && r.id === 'one')).toBe(updated);
 });
 it('hides superseded entity snapshots before projecting any source or location column', () => {
  const snapshot = (id: string, observed: string) => record(id, 0, {
   entity: 'task:1', kind: 'state', revision: id, observed, latitude: 55, longitude: 37
  }, 'tasks');
  const rows = [snapshot('old', '2026-11-23T00:00:00Z'), snapshot('new', '2026-11-24T00:00:00Z'),
   record('observation', 0, { entity: 'task:1', kind: 'observation' }, 'tasks')];
  const result = buildTimelineColumns([], rows, []);
  expect(result.records.filter(r => r.stream_id === 'tasks').map(r => r.id).sort()).toEqual(['new', 'observation']);
  expect(result.records.filter(r => r.stream_id === 'geo').map(r => r.id)).toEqual(['new']);
 });
});
