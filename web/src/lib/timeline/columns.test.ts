import {describe,expect,it} from 'vitest';
import type {StreamDefinition,TimelineRecord,OverviewBucket} from '../api/types';
import {buildTimelineColumns,resolveColumnPreferences,sourceRecord} from './columns';

const source:StreamDefinition={id:'health',definition_version:1,label:'Health',schema_ref:'archive.record.v1',origin:'imported',fields:[],filters:[],capabilities:['read'],behaviors:[],display:{renderer:'structured'},calculations:[{id:'preferred-source-per-day',version:1}],metrics:[
 {key:'heart_rate',label:'Heart rate',unit:'bpm',group:'preferred',aggregate:'mean'},
 {key:'sleep_duration',label:'Sleep duration',unit:'min',group:'preferred',aggregate:'sum'}]};
function record(id:string,group:string,metrics:unknown[],extra:Record<string,unknown>={}):TimelineRecord {
 return {id,stream_id:source.id,definition_version:1,schema_version:1,origin:'imported',revision:'original',event_time:'2026-11-22T10:00:00Z',end_time:null,collected_at:null,payload:{group,metrics,dense:true,...extra},provenance:{source:'Health'},media:[]};
}

describe('universal Timeline columns',()=>{
 it('preserves imported metric order, visibility, pins and widths through one alias map',()=>{
  const view=buildTimelineColumns([source],[],[]);
  const old='metric:Health|preferred|heart_rate';const current=view.aliases.get(old)!;
  const prefs=resolveColumnPreferences({columnOrder:[old,current],pinnedColumns:[old],hiddenColumns:[old],columnWidths:{[old]:250},theme:'system'},view.aliases);
  expect(prefs.columnOrder).toEqual([current]);
  expect(prefs.pinnedColumns).toEqual([current]);expect(prefs.hiddenColumns).toEqual([current]);
  expect(prefs.columnWidths).toEqual({[current]:250});
 });
 it('keeps every catalogued column visible without readings in the current range',()=>{
  const view=buildTimelineColumns([source],[],[]);
  expect(view.streams.map(s=>s.label)).toEqual(['Health','Location','Heart rate','Sleep duration']);
 });
 it('separates measurements, prefers one provider stream per day, and preserves detail identities',()=>{
  const readings=[record('wearable','heart · device 123',[{key:'heart_rate',label:'Heart rate',unit:'bpm',value:70}]),
   record('app','heart · device hlth.gen_1',[{key:'heart_rate',label:'Heart rate',unit:'bpm',value:90}]),
   record('sleep','sleep · device 123',[{key:'sleep_duration',label:'Sleep duration',unit:'min',value:480}],{dense:false,title:'Sleep'})];
  const view=buildTimelineColumns([source],readings,[]);
  const heart=view.records.filter(r=>r.stream_id.includes('heart_rate'));
  expect(heart.map(r=>r.payload.value)).toEqual([70]);
  expect(sourceRecord(heart[0]).stream_id).toBe('health');
  expect(sourceRecord(heart[0]).id).toBe('wearable');
  expect(view.records.some(r=>r.stream_id==='health'&&r.id==='sleep')).toBe(true);
  expect(readings).toHaveLength(3);
 });
 it('places simultaneous rollups in separate columns with the same identities as detail',()=>{
  const buckets=source.metrics!.map(m=>({stream_id:'health',start:'2026-11-22T00:00:00Z',end:'2026-11-23T00:00:00Z',count:'1',metric:m.key,group:'preferred',unit:m.unit,value:70,calculation:{id:m.aggregate,version:1,field:m.key},coverage:{}} satisfies OverviewBucket));
  const overview=buildTimelineColumns([source],[],buckets);
  expect(new Set(overview.overview.map(b=>b.stream_id)).size).toBe(2);
  const detail=buildTimelineColumns([source],[record('one','device 123',[{key:'heart_rate',label:'Heart rate',unit:'bpm',value:70}])],[]);
  expect(overview.overview[0].stream_id).toBe(detail.records[0].stream_id);
 });
 it('keeps transaction source columns and routes coordinates from any source into Location',()=>{
  const transaction={...source,id:'bank',label:'Bank · Transactions',metrics:[],calculations:[]};
  const view=buildTimelineColumns([transaction],[{...record('payment','bank',[],{presentation:{kind:'transaction',primary:'−25 RUB'},latitude:55,longitude:37}),stream_id:'bank'}],[]);
  expect(view.streams.some(s=>s.label==='Bank · Transactions')).toBe(true);
  expect(view.records.map(r=>r.stream_id)).toEqual(['bank','geo']);
 });
 it('keeps different currencies and measurement groups separate',()=>{
  const ordinary={...source,calculations:[],metrics:[]};
  const rows=['USD','EUR'].map(unit=>record(unit,'ledger',[{key:'amount',label:'Spending',unit,value:20}]));
  const view=buildTimelineColumns([ordinary],rows,[]);
  expect(new Set(view.records.map(r=>r.stream_id)).size).toBe(2);
 });
});
