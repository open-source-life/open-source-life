import {describe,it,expect} from 'vitest';
import {loadStreamPages, loadTimelinePages, uncoveredTimelineRanges} from './load';

describe('complete Timeline interval reuse', () => {
 it('requests only newly exposed edges', () => {
  expect(uncoveredTimelineRanges(0, 30, { start: 10, end: 20 })).toEqual([{ start: 0, end: 10 }, { start: 20, end: 30 }]);
  expect(uncoveredTimelineRanges(10, 30, { start: 10, end: 20 })).toEqual([{ start: 20, end: 30 }]);
 });
 it('does not request an already complete interval', () => {
  expect(uncoveredTimelineRanges(10, 20, { start: 10, end: 20 })).toEqual([]);
  expect(uncoveredTimelineRanges(12, 18, { start: 10, end: 20 })).toEqual([]);
 });
 it('loads disconnected intervals and unvalidated snapshots in full', () => {
  expect(uncoveredTimelineRanges(20, 30, { start: 10, end: 20 })).toEqual([{ start: 20, end: 30 }]);
  expect(uncoveredTimelineRanges(20, 30)).toEqual([{ start: 20, end: 30 }]);
 });
});
describe('complete source paging',()=>{
 it('reaches every source and every page',async()=>{
  const seen:string[]=[];const received:string[]=[];
  await loadStreamPages(['dense','quiet','third','fourth','fifth'],new AbortController().signal,async(stream,cursor)=>{seen.push(stream+':'+(cursor||'first'));return {items:[stream+':'+(cursor||'first')],next_cursor:stream==='dense'&&!cursor?'second':undefined}},(_s,items)=>received.push(...items));
  expect(seen.indexOf('fifth:first')).toBeLessThan(seen.indexOf('dense:second'));expect(received).toHaveLength(6);
 });
 it('restarts an expired stream without failing other columns',async()=>{
  let expired=false;const pages:unknown[]=[];
  await loadStreamPages(['one','two'],new AbortController().signal,async(stream,cursor)=>{if(stream==='one'&&cursor&&!expired){expired=true;throw {code:'cursor_expired'}}return {items:[stream],next_cursor:stream==='one'&&!cursor?'next':undefined}},(stream,_items,first)=>pages.push([stream,first]));
  expect(pages).toContainEqual(['two',true]);expect(pages.filter(p=>JSON.stringify(p)===JSON.stringify(['one',true]))).toHaveLength(2);
 });
 it('does not publish a response after cancellation',async()=>{
  const c=new AbortController();let published=false;
  await loadStreamPages(['one'],c.signal,async()=>{c.abort();return {items:[1]}},()=>published=true);expect(published).toBe(false);
 });
});


describe('grouped timeline requests', () => {
 it('publishes the priority sources first and reconciles every member of paged responses', async () => {
  const ids = ['pinned', 'visible', 'dense', 'sparse', 'empty', 'quiet'];
  const requests: string[][] = [];
  const received: unknown[] = [];
  await loadTimelinePages(ids, new AbortController().signal, async (group, cursor) => {
   requests.push(group);
   if (group.length === 1) return { items: [{ stream_id: group[0] }] };
   return cursor ? { items: [{ stream_id: 'sparse' }] } : { items: [{ stream_id: 'dense' }], next_cursor: 'older' };
  }, (id, items, first, complete) => received.push([id, items.length, first, complete]));
  expect(requests).toEqual([['pinned'], ['visible'], ids.slice(2), ids.slice(2)]);
  expect(received).toContainEqual(['sparse', 0, true, false]);
  expect(received).toContainEqual(['sparse', 1, false, true]);
  expect(received).toContainEqual(['empty', 0, false, true]);
  expect(received).toContainEqual(['dense', 1, true, false]);
 });

 it('bounds group sizes and completes each source exactly once', async () => {
  const ids = Array.from({ length: 41 }, (_, i) => String(i));
  const complete: string[] = [];
  let reads = 0;
  await loadTimelinePages(ids, new AbortController().signal, async (group) => {
   reads++;
   expect(group.length).toBeLessThanOrEqual(8);
   return { items: [] };
  }, (id, _items, _first, done) => { if (done) complete.push(id); });
  expect(reads).toBe(7);
  expect(complete.sort()).toEqual(ids.sort());
 });
});
