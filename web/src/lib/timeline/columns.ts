import type { OverviewBucket, StreamDefinition, TimelinePreferences, TimelineRecord } from '../api/types';
import { visibleTimelineRecords } from './records';

type Metric = {key:string; label:string; unit:string; group:string; aggregate:string; value?:number};

const metricId = (source:string, metric:Metric) =>
	`metric:${source}|${metric.group}|${metric.key}|${metric.unit}`;
const asObject = (value:unknown): Record<string,unknown> =>
	value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string,unknown> : {};

/** One view adapter for every collector. Source identity is kept for detail/history. */
export function buildTimelineColumns(streams:StreamDefinition[], records:TimelineRecord[], overview:OverviewBucket[]) {
	records = visibleTimelineRecords(records);
	const definitions = new Map(streams.map(s=>[s.id,s]));
	const columns = new Map<string,StreamDefinition>();
	const output:TimelineRecord[]=[];
	const buckets:OverviewBucket[]=[];
	const parents = new Map<string,string>();
	const aliases = new Map<string,string>();
	const preferred = (id:string) => definitions.get(id)?.calculations?.some(c=>c.id==='preferred-source-per-day');
	function column(source:string, metric:Metric) {
		const parent=definitions.get(source); if(!parent)return source;
		const group=preferred(source)?'preferred':metric.group;
		const id=metricId(source,{...metric,group});
		if(!columns.has(id)) {
			columns.set(id,{...parent,id,revision:undefined,label:metric.label,unit:metric.unit,origin:'derived',metrics:[],
				description:parent.label,display:{renderer:'metric',value_field:'value',title_field:'title'},
				calculations:[{id:metric.aggregate,field:metric.key,unit:metric.unit,version:1}]});
			parents.set(id,source);
			aliases.set(`metric:${parent.label}|${group}|${metric.key}`,id);
		}
		return id;
	}
	for(const stream of streams) for(const metric of stream.metrics||[]) column(stream.id,metric);
	const readings:Array<{record:TimelineRecord;metric:Metric;selection?:string}>=[];
	const winners=new Map<string,string>();
	for(const record of records) {
		const payload=record.payload||{};
		const metrics=(Array.isArray(payload.metrics)?payload.metrics:[]).map(asObject)
			.filter(m=>typeof m.key==='string'&&typeof m.value==='number'&&Number.isFinite(m.value));
		if(!payload.dense||!metrics.length||payload.skipMetrics) output.push(record);
		if(payload.unscheduled||payload.skipMetrics||!record.event_time)continue;
		for(const m of metrics) {
			const metric:Metric={key:String(m.key),label:String(m.label||m.key),unit:String(m.unit||''),group:String(payload.group||''),aggregate:String(m.aggregate||'mean'),value:Number(m.value)};
			column(record.stream_id,metric);
			const selection=preferred(record.stream_id)?[record.stream_id,metric.key,metric.unit,Math.floor(Date.parse(record.event_time)/86400000)].join('|'):undefined;
			if(selection) { const priority=metric.group; if(!winners.has(selection)||priority<winners.get(selection)!)winners.set(selection,priority); }
			readings.push({record,metric,selection});
		}
	}
	for(const {record,metric,selection} of readings) {
		if(selection&&winners.get(selection)!==metric.group)continue;
		output.push({...record,stream_id:column(record.stream_id,metric),
			payload:{...record.payload,value:metric.value,unit:metric.unit,title:metric.label},
			provenance:{...record.provenance,timeline_source_stream:record.stream_id}});
	}
	for(const bucket of overview) {
		const key=bucket.metric||bucket.calculation.field;
		if(!key||bucket.calculation.id==='count'){buckets.push(bucket);continue;}
		const declared=definitions.get(bucket.stream_id)?.metrics?.find(m=>m.key===key&&m.unit===(bucket.unit||bucket.calculation.unit||''));
		const metric:Metric={key,label:declared?.label||key.replaceAll('_',' '),unit:bucket.unit||bucket.calculation.unit||'',group:bucket.group||declared?.group||'',aggregate:bucket.calculation.id};
		buckets.push({...bucket,stream_id:column(bucket.stream_id,metric)});
	}
	const location:StreamDefinition={id:'geo',definition_version:1,label:'Location',origin:'derived',schema_ref:'archive.record.v1',fields:[],filters:[],capabilities:['read'],behaviors:[],display:{renderer:'location'}};
	for(const record of records) {
		const p=record.payload||{};
		if(!p.unscheduled&&record.event_time&&(p.location||(typeof p.latitude==='number'&&typeof p.longitude==='number'))) {
			output.push({...record,stream_id:location.id,provenance:{...record.provenance,timeline_source_stream:record.stream_id}});
		}

	}
	const geoBuckets=new Map<string,OverviewBucket>();
	for(const bucket of overview) {
		if(bucket.calculation.id!=='count'&&bucket.calculation.id!=='slot')continue;
		const def=definitions.get(bucket.stream_id);
		const key=bucket.calculation.id+'|'+bucket.start+'|'+bucket.end;
		if(def?.display.latitude_field) {
			const old=geoBuckets.get(key);
			geoBuckets.set(key,{...bucket,stream_id:'geo',count:String(Number(old?.count||0)+Number(bucket.count))});
		}

	}
	buckets.push(...geoBuckets.values());
	const derived=[...columns.values()].sort((a,b)=>a.label.localeCompare(b.label));
	return {streams:[...streams,location,...derived],records:output,overview:buckets,parents,aliases};
}

export function sourceRecord(record:TimelineRecord):TimelineRecord {
	const source=record.provenance?.timeline_source_stream;
	return typeof source==='string'?{...record,stream_id:source}:record;
}

/** Resolve imported column IDs once for both controls and layout mutations. */
export function resolveColumnPreferences(preferences:TimelinePreferences, aliases:Map<string,string>):TimelinePreferences {
	const id=(value:string)=>aliases.get(value)||value;
	const ids=(values:string[])=>[...new Set(values.map(id))];
	return {...preferences,columnOrder:ids(preferences.columnOrder),pinnedColumns:ids(preferences.pinnedColumns),
		hiddenColumns:ids(preferences.hiddenColumns),
		columnWidths:Object.fromEntries(Object.entries(preferences.columnWidths||{}).map(([key,width])=>[id(key),width]))};
}
