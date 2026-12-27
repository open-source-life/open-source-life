"""Agent delivery shares the canonical writer; a receipt commits with its records."""
import copy
import hashlib
import json
from record_store import Store, canonical, utc_stamp
from worker_paths import DATA

def prepare(source, payload, checked):
    if not isinstance(payload,dict):raise ValueError('Expected a payload object')
    if source['schema']!='osl.raw.v2':raise ValueError('Unsupported ingestion schema')
    rows=payload.get('records')
    if not isinstance(rows,list) or len(rows)>500:raise ValueError('Expected records array, at most 500 per batch')
    rows=copy.deepcopy(rows)
    ids=set()
    for row in rows:
        if not isinstance(row,dict) or row.get('schema')!='osl.raw.v2':raise ValueError('Expected osl.raw.v2 record')
        if row.get('source')!=source['source']:raise ValueError('Record source does not match registration')
        if not isinstance(row.get('id'),str) or not row['id'] or len(row['id'])>500:raise ValueError('Stable string record ID is required')
        if not isinstance(row.get('text'),str) or not isinstance(row.get('fields',{}),dict):raise ValueError('Record requires text and object fields')
        group=row.setdefault('group',source['id'])
        if not isinstance(group,str) or len(group)>200:raise ValueError('Invalid record group')
        row['timestamp']=utc_stamp(row['timestamp'])
        from record_store import identity
        key=identity(row)
        if key in ids:raise ValueError('Duplicate record identity in batch')
        ids.add(key)
    return rows

def ingest(request):
    config=request['config'];source=config['source'];batch=config['batch']
    try:
        checked=utc_stamp(batch['checked_at'])
        rows=prepare(source,batch['payload'],checked)
        digest=hashlib.sha256(canonical(batch).encode()).hexdigest()
        receipt={'source_id':source['id'],'batch_id':batch['batch_id'],'digest':digest,
                 'checked_at':checked,'complete':batch['complete'],'agent_id':config['agent']}
        result=Store(DATA).commit(rows,receipt=receipt)
        replayed=result.pop('_replayed',False)
        return {'changed':0 if replayed else result['added']+result['updated'],
                'checked_at':result['checked_at'] if result['complete'] else '',
                'detail':'Agent completed source check' if result['complete'] else 'Partial agent delivery; current coverage unconfirmed',
                'receipt':result}
    except BatchConflict as exc:return {'status':'error','error_code':'operation_reused','detail':str(exc)}
    except (ValueError,KeyError,TypeError) as exc:return {'status':'error','error_code':'invalid_request','detail':str(exc)[:250]}

class BatchConflict(ValueError): pass
