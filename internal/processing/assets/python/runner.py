"""One JSON request/result per worker invocation. Scheduling belongs to Go."""
import contextlib
import hashlib
import io
import json
import os
import platform
import sqlite3
import sys
import time
from datetime import datetime, timezone
from pathlib import Path
from worker_paths import ARCHIVE, DATA, STATE, RUNTIMES

sys.path.insert(0, str(RUNTIMES / ('macos-' + platform.machine() if platform.system() == 'Darwin' else 'linux-' + platform.machine()) / 'packages'))
os.environ['DATA_ROOT'] = str(DATA)

def database(path):
    db = sqlite3.connect(Path(path).resolve().as_uri() + '?mode=rw', uri=True, timeout=15)
    db.execute("PRAGMA query_only=ON")
    db.row_factory = sqlite3.Row
    return db

def artifact(processor, fingerprint, value):
    return {'id':processor + ':' + fingerprint, 'processor':processor, 'fingerprint':fingerprint, 'value':value}

def _parse_ms(value):
    if isinstance(value, (int, float)):
        return int(value * 1000) if value < 1e11 else int(value)
    if not isinstance(value, str) or not value.strip():
        return None
    raw = value.strip().replace(' ', 'T')
    if len(raw) == 10 and raw[4:5] == '-' and raw[7:8] == '-':
        raw += 'T00:00:00Z'
    if raw.endswith('Z'):
        raw = raw[:-1] + '+00:00'
    try:
        dt = datetime.fromisoformat(raw)
    except ValueError:
        return None
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=timezone.utc)
    return int(dt.timestamp() * 1000)

def project_record(item):
    row = item['record']
    source = str(row.get('source') or '')
    group = str(row.get('group') or source)
    text = str(row.get('text') or '')
    fields = row.get('fields') if isinstance(row.get('fields'), dict) else {}
    first_line = next((line.strip() for line in text.splitlines() if line.strip()), '')
    title = str(fields.get('title') or first_line or row.get('group_title') or group or source)[:240]
    entry = {
        'id': 'record:' + item['key'],
        'dbKey': 'record:' + item['key'],
        'path': 'Data/Records.sqlite',
        'source': source,
        'group': group,
        'title': title,
        'metrics': fields.get('metrics') if isinstance(fields.get('metrics'), list) else [],
    }
    temporal = fields.get('temporal') if isinstance(fields.get('temporal'), dict) else None
    if temporal is not None and 'event_time' in temporal:
        raw_start = temporal.get('event_time')
        start = _parse_ms(raw_start)
        if start is None:
            entry['unscheduled'] = True
            entry['start'] = None
        else:
            entry['start'] = start
            if temporal.get('precision') == 'day' or (isinstance(raw_start, str) and len(raw_start.strip()) == 10):
                entry['allDay'] = True
            end = _parse_ms(temporal.get('end_time'))
            if end is not None:
                entry['end'] = end
        if isinstance(temporal.get('basis'), str):
            entry['basis'] = temporal['basis']
        observed = temporal.get('recorded_at') or temporal.get('observed_at')
        if isinstance(observed, str):
            entry['observed'] = observed
    else:
        start = _parse_ms(row.get('timestamp'))
        if start is None:
            entry['unscheduled'] = True
            entry['start'] = None
        else:
            entry['start'] = start
    snapshot = fields.get('snapshot') if isinstance(fields.get('snapshot'), dict) else None
    if snapshot:
        for src_key, dst_key in [('entity', 'entity'), ('revision', 'revision'), ('observed_at', 'observed'), ('kind', 'kind'), ('canonical_id', 'canonical')]:
            if isinstance(snapshot.get(src_key), str) and snapshot[src_key]:
                entry[dst_key] = snapshot[src_key]
    for key in ('category', 'status', 'mirrorOf'):
        if isinstance(fields.get(key), str) and fields[key]:
            entry[key] = fields[key]
    if isinstance(fields.get('dense'), bool):
        entry['dense'] = fields['dense']
    if isinstance(fields.get('media'), list):
        entry['media'] = fields['media']
    if isinstance(fields.get('presentation'), dict):
        entry['presentation'] = fields['presentation']
    if isinstance(fields.get('facts'), list):
        entry['facts'] = fields['facts']
    location = fields.get('location')
    if isinstance(location, str) and location:
        entry['location'] = location
    elif isinstance(location, dict):
        label = location.get('name') or location.get('label')
        if isinstance(label, str) and label:
            entry['location'] = label
        lat, lon = location.get('latitude'), location.get('longitude')
        if isinstance(lat, (int, float)) and isinstance(lon, (int, float)):
            entry['latitude'] = float(lat)
            entry['longitude'] = float(lon)
    return {'key': item['key'], 'fingerprint': item['fingerprint'], 'entry': entry}

def project(request):
    from record_store import Store, INDEX_VERSION, scan_checkpoint, changed_keys
    store = Store(DATA); state = request.get('checkpoint') or {}; items=[]
    with store.connect() as db:
        version=hashlib.sha256(json.dumps(INDEX_VERSION).encode()).hexdigest()
        state = scan_checkpoint(db, state if state.get('version') == version else {})
        state['version'] = version
        if not state.get('scanned'):
            rows=list(db.execute('SELECT r.rowid,r.key,r.source,r.fingerprint,i.fingerprint indexed_fingerprint,i.version FROM records r LEFT JOIN timeline_index i ON i.key=r.key WHERE r.rowid>? ORDER BY r.rowid LIMIT 2000',(state['row'],)))
            for row in rows:
                state['row']=row['rowid']
                if row['indexed_fingerprint']!=row['fingerprint'] or row['version']!=INDEX_VERSION:
                    raw=db.execute('SELECT record FROM records WHERE key=?',(row['key'],)).fetchone()[0]
                    items.append({'key':row['key'],'fingerprint':row['fingerprint'],'record':json.loads(raw)})
            state['scanned']=len(rows)<2000
            more = not state['scanned']
        elif state['journal']:
            keys, count = changed_keys(db, state, 'records', 1000)
            items = store.pending(1000, keys)
            more = count == 1000
        else:
            items = store.pending(250)
            more = len(items) == 250
    for start in range(0,len(items),250):
        store.index([project_record(item) for item in items[start:start+250]])
    return {'checkpoint':state,'changed':len(items),'more':more,'detail':f'{len(items)} records projected'}

def collect(request):
    from collector_registry import collect
    from sync_http import NeedsConnection, RetryLater
    state = request.get('checkpoint') or {}
    config = request['config']
    try:
        result = collect(config,state)
        if config.get('kind') not in ('exports','agent') and config.get('confirms_coverage',True) and not result.get('partial'):
            from datetime import datetime,timezone
            result['checked_at']=datetime.now(timezone.utc).isoformat()
        return {**result,'checkpoint':state,'status':'partial' if result.pop('partial',False) else 'ok'}
    except NeedsConnection as exc: return {'status':'connection-required','detail':str(exc),'retry_after':300}
    except RetryLater as exc: return {'status':'waiting','detail':str(exc),'retry_after':exc.seconds}

def discover(request):
    from transcription_store import Store
    from media_discovery import discover_source
    store=Store(ARCHIVE);checkpoint=request.get('checkpoint') or {};now=time.time()
    if now-checkpoint.get('files_at',0)>3600:
        store.discover_files();checkpoint['files_at']=now
    more=False;scanned=0
    path=__import__('worker_paths').database_path('Records.sqlite')
    if path.exists():
        scanned,more=discover_source(store,path,'records')
    with database(STATE/'open-source-life.sqlite') as app:
        dir_row=app.execute("SELECT value FROM meta WHERE key='wiki_dir'").fetchone()
        wiki_root=Path(dir_row['value']) if dir_row and dir_row['value'] else (STATE/'wiki')
        for row in app.execute("SELECT path,mime,sha256 FROM wiki_files WHERE deleted=0"):
            if not str(row['mime'] or '').startswith(('audio/','video/')):continue
            wiki_path=wiki_root/row['path']
            if not wiki_path.is_file():continue
            key=store.enqueue(wiki_path)
            if row['sha256']:
                with store.connect() as db:
                    db.execute("UPDATE media SET digest=? WHERE path=? AND status!='running' AND digest IS NOT ?",
                               (row['sha256'], key, row['sha256']))
    restore_results(store)
    return {'checkpoint':checkpoint,'more':more,'changed':scanned,'detail':f'{scanned} source rows checked for media; '+('history scan continues' if more else 'caught up')}

def restore_results(store):
    # Check immutable digests before decoding large transcripts. Import transcripts
    # first so an out-of-order summary can be linked during the same pass.
    with store.connect() as db:
        db.execute('ATTACH DATABASE ? AS app', ((STATE/'open-source-life.sqlite').as_uri() + '?mode=ro',))
        db.execute('''INSERT INTO transcripts(digest,status,text,segments,language,model,duration,created)
            SELECT fingerprint, json_extract(json,'$.value.status'), coalesce(json_extract(json,'$.value.text'),''),
                   coalesce(json_extract(json,'$.value.segments'),'[]'), coalesce(json_extract(json,'$.value.language'),''),
                   coalesce(json_extract(json,'$.value.model'),''), json_extract(json,'$.value.duration'), ?
            FROM app.processing_results p WHERE processor='transcript'
            AND NOT EXISTS (SELECT 1 FROM transcripts WHERE digest=p.fingerprint)
            ON CONFLICT(digest) DO NOTHING''', (time.time(),))
        db.execute('''INSERT INTO summaries(digest,status,text,updated)
            SELECT fingerprint,'complete',json_extract(json,'$.value.text'),?
            FROM app.processing_results p WHERE processor='transcript-summary'
            AND EXISTS (SELECT 1 FROM transcripts WHERE digest=p.fingerprint)
            ON CONFLICT(digest) DO UPDATE SET status='complete',text=excluded.text
            WHERE summaries.status!='complete' OR summaries.text!=excluded.text''', (time.time(),))
        db.execute('''UPDATE media SET status=(SELECT status FROM transcripts WHERE digest=media.digest)
            WHERE status NOT IN ('running','missing','waiting_file')
            AND digest IS NOT NULL AND EXISTS (SELECT 1 FROM transcripts
                WHERE digest=media.digest AND status!=media.status AND status IN ('complete','no_speech','no_audio'))''')

def transcribe(request):
    from transcription_store import Store
    store=Store(ARCHIVE);restore_results(store);store.recover()
    job=store.claim()
    if not job:return {'detail':'All available recordings processed'}
    path=store.absolute(job['path']);store.enqueue(path)
    if store.get(job['path'])['status']!='running':return {'detail':'Waiting for completed media','more':True}
    from transcription_worker import perform
    try:result=perform(ARCHIVE,path)
    except Exception as exc:result={'error':'Transcription failed ('+type(exc).__name__+'); source media retained'}
    if not store.finish(job,result):return {'more':True,'detail':'Recording changed during transcription'}
    if result.get('error'):return {'status':'error','detail':result['error']}
    return {'artifacts':[artifact('transcript',result['digest'],result)],'changed':1,'more':True,'detail':'Recording transcribed'}

def import_results(request):
    from transcription_store import Store
    store=Store(ARCHIVE);restore_results(store);artifacts=[];checkpoint=request.get('checkpoint') or {};after=checkpoint.get('row',0);summary_after=checkpoint.get('summary_row',0)
    with store.connect() as db:
        rows=list(db.execute("SELECT rowid,* FROM transcripts WHERE rowid>? AND status IN ('complete','no_speech','no_audio') ORDER BY rowid LIMIT 100",(after,)))
        for row in rows:
            value=dict(row);after=value.pop('rowid');value['segments']=json.loads(value['segments']);artifacts.append(artifact('transcript',value['digest'],value))
        summaries=list(db.execute("SELECT rowid,* FROM summaries WHERE rowid>? AND status IN ('complete','done') ORDER BY rowid LIMIT 100",(summary_after,)))
        for row in summaries:
            summary_after=row['rowid'];artifacts.append(artifact('transcript-summary',row['digest'],{'text':row['text']}))
    return {'artifacts':artifacts,'checkpoint':{'row':after,'summary_row':summary_after},'changed':len(artifacts),'more':len(rows)==100 or len(summaries)==100,'detail':'Existing processing results imported'}

from ingestion import ingest

HANDLERS={'ingest':ingest,'project':project,'collect':collect,'discover':discover,'transcribe':transcribe,'import-results':import_results}
if __name__=='__main__':
    request=json.load(sys.stdin)
    try:
        # Adapters may write diagnostics; keep the JSON transport clean.
        with contextlib.redirect_stdout(sys.stderr):result=HANDLERS[request['operation']](request)
    except Exception as exc:
        result={'status':'error','detail':'Worker failed ('+type(exc).__name__+')'}
        if os.environ.get('OSL_WORKER_DEBUG'):raise
    print(json.dumps(result,ensure_ascii=False,allow_nan=False))
