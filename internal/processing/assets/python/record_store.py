"""Canonical SQLite archive for universal collector stream records.

Raw facts occur once per source/group/provider ID. The timeline index is derived
by the universal Python projector, and can be discarded and rebuilt independently.
"""
from contextlib import contextmanager
import hashlib
import json
from pathlib import Path
import re
import sqlite3
from datetime import datetime, timezone

DATABASE = 'Records.sqlite'
INDEX_VERSION = 1
TIMELINE_SOURCE = "coalesce(json_extract(i.data,'$.source'),r.source)"

def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(',', ':'), allow_nan=False)

def identity(row):
    from core import clean
    return hashlib.sha256(canonical([row['source'], clean(row.get('group') or row['source']), row['id']]).encode()).hexdigest()

def utc_stamp(value):
    # Go's RFC3339Nano emits 1–9 digits. Python 3.9/3.10 accept only 3 or 6.
    # Match the microsecond precision used for comparisons in all Python runtimes.
    value = re.sub(r'(?<=\d\d:\d\d:\d\d\.)\d{1,9}(?=Z|[+-]|$)',
                   lambda m: m[0][:6].ljust(6, '0'), value, count=1)
    parsed = datetime.fromisoformat(value.replace('Z', '+00:00'))
    if parsed.tzinfo is None:
        raise ValueError('Source time requires a timezone')
    return parsed.astimezone(timezone.utc).isoformat(timespec='microseconds')

def observation_time(row):
    fields=row.get('fields',{})
    values=[fields[group].get(key) for group,key in [('temporal','recorded_at'),('provenance','captured_at'),('snapshot','observed_at')] if isinstance(fields.get(group),dict)]
    stamps=[]
    for value in values:
        if not isinstance(value,str):continue
        try:
            stamps.append(utc_stamp(value))
        except ValueError:pass
    return max(stamps,default='')

def scan_checkpoint(db, previous):
    """Keep offsets only while they still refer to the same source journal."""
    journal = bool(db.execute("SELECT 1 FROM sqlite_master WHERE name='osl_change_journal'").fetchone())
    epoch, oldest, latest = '', 0, 0
    if journal:
        # Separate MIN and MAX subqueries use the primary-key endpoints even on large archives.
        epoch, oldest, latest = db.execute("""
            SELECT (SELECT value FROM osl_journal_meta WHERE key='epoch'),
                   (SELECT coalesce(min(sequence),0) FROM osl_change_journal),
                   (SELECT coalesce(max(sequence),0) FROM osl_change_journal)""").fetchone()
    # Older projections recorded only journal presence. Preserve their cursor
    # when valid, then persist the epoch alongside the next successful batch.
    if (previous and previous.get('journal', journal) == journal
            and previous.get('epoch', epoch) == epoch and oldest - 1 <= previous['sequence'] <= latest):
        return {**previous, 'journal': journal, 'epoch': epoch}
    return {'row': 0, 'journal': journal, 'epoch': epoch, 'sequence': latest}

def changed_keys(db, state, table, limit):
    rows = db.execute('''SELECT sequence,table_name,key_json FROM osl_change_journal
                         WHERE sequence>? ORDER BY sequence LIMIT ?''', (state['sequence'], limit)).fetchall()
    keys = set()
    for sequence, name, raw in rows:
        state['sequence'] = sequence
        if name == table:
            key = json.loads(raw)
            keys.add(key['key'] if isinstance(key, dict) else key[0])
    return keys, len(rows)

class Store:
    def __init__(self, root):
        self.root=Path(root); self.path=self.root/DATABASE
        self.root.mkdir(parents=True,exist_ok=True)
        with self.connect() as db:
            mode = (db.execute('PRAGMA journal_mode').fetchone() or [''])[0]
            if str(mode).lower() != 'wal':
                db.execute('PRAGMA journal_mode=WAL')
            db.executescript('''
              CREATE TABLE IF NOT EXISTS records(key TEXT PRIMARY KEY,record TEXT NOT NULL CHECK(json_valid(record)),
                source TEXT NOT NULL,group_path TEXT NOT NULL,rid TEXT NOT NULL,month TEXT NOT NULL,
                fingerprint TEXT NOT NULL,UNIQUE(source,group_path,rid));
              CREATE INDEX IF NOT EXISTS record_partition ON records(source,group_path,month);
              CREATE TABLE IF NOT EXISTS versions(key TEXT NOT NULL,fingerprint TEXT NOT NULL,record TEXT NOT NULL,
                PRIMARY KEY(key,fingerprint));
              CREATE TABLE IF NOT EXISTS timeline_index(key TEXT PRIMARY KEY,fingerprint TEXT NOT NULL,version INTEGER NOT NULL,
                start REAL,end REAL,entity TEXT,revision TEXT,observed TEXT,kind TEXT,canonical_id TEXT);
              CREATE INDEX IF NOT EXISTS timeline_dates ON timeline_index(start,end);
              CREATE INDEX IF NOT EXISTS timeline_entities ON timeline_index(entity,observed);
              CREATE INDEX IF NOT EXISTS timeline_canonical ON timeline_index(canonical_id);
              CREATE TABLE IF NOT EXISTS metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL);
              INSERT OR IGNORE INTO metadata VALUES('revision','0');
              CREATE TABLE IF NOT EXISTS migrations(path TEXT PRIMARY KEY,checksum TEXT NOT NULL,records INTEGER NOT NULL);
              CREATE TABLE IF NOT EXISTS ingestion_receipts(source_id TEXT NOT NULL,batch_id TEXT NOT NULL,digest TEXT NOT NULL,receipt TEXT NOT NULL,PRIMARY KEY(source_id,batch_id));
              CREATE TABLE IF NOT EXISTS ingestion_observations(key TEXT PRIMARY KEY,checked_at TEXT NOT NULL);

            ''')
            if 'data' not in {row[1] for row in db.execute('PRAGMA table_info(timeline_index)')}:
                db.execute('ALTER TABLE timeline_index ADD COLUMN data TEXT')
            db.execute("CREATE INDEX IF NOT EXISTS timeline_source ON timeline_index(json_extract(data,'$.source'))")
        self.path.chmod(0o600)

    @contextmanager
    def connect(self):
        db=sqlite3.connect(self.path,timeout=60); db.row_factory=sqlite3.Row
        db.execute('PRAGMA synchronous=FULL'); db.execute('PRAGMA cache_size=-16384')
        try:
            with db: yield db
        finally: db.close()

    def commit(self, rows, update=True, deleted=None, receipt=None):
        from core import clean
        from structured_archive import tombstones,matches
        # Adapters may consult previous records while yielding their writes.
        rows=list(rows)
        blocked=tombstones(self.root); result=dict(added=0,updated=0,moved=0,removed=0,month_files=0)
        partitions=set()
        with self.connect() as db:
            db.execute('BEGIN IMMEDIATE')
            if receipt:
                prior_receipt=db.execute('SELECT digest,receipt FROM ingestion_receipts WHERE source_id=? AND batch_id=?',(receipt['source_id'],receipt['batch_id'])).fetchone()
                if prior_receipt:
                    if prior_receipt['digest']!=receipt['digest']:
                        from ingestion import BatchConflict
                        raise BatchConflict('batch_id already used for different content')
                    return {**json.loads(prior_receipt['receipt']), '_replayed': True}
            for row in rows:
                if row.get('schema')!='osl.raw.v2':raise ValueError('Unsupported record schema')
                if any(matches(row,target) for target in blocked):continue
                key=identity(row); payload=canonical(row); fingerprint=hashlib.sha256(payload.encode()).hexdigest()
                prior=db.execute('SELECT record,fingerprint,month FROM records WHERE key=?',(key,)).fetchone()
                if receipt:
                    observed=db.execute('SELECT checked_at FROM ingestion_observations WHERE key=?',(key,)).fetchone()
                    prior_time=observation_time(json.loads(prior['record'])) if prior else ''
                    if max(observed[0] if observed else '',prior_time)>receipt['checked_at']:
                        db.execute('INSERT OR IGNORE INTO versions VALUES(?,?,?)',(key,fingerprint,payload))
                        continue
                    db.execute('INSERT INTO ingestion_observations VALUES(?,?) ON CONFLICT(key) DO UPDATE SET checked_at=excluded.checked_at',(key,receipt['checked_at']))
                partitions.add((row['source'],row.get('group'),row['timestamp'][:7]))
                if prior and prior['fingerprint']==fingerprint:continue
                if prior and not update:
                    db.execute('INSERT OR IGNORE INTO versions VALUES(?,?,?)',(key,fingerprint,payload));continue
                if not receipt:
                    observed_at=observation_time(row) or datetime.now(timezone.utc).isoformat(timespec='microseconds')
                    db.execute('INSERT INTO ingestion_observations VALUES(?,?) ON CONFLICT(key) DO UPDATE SET checked_at=max(checked_at,excluded.checked_at)',(key,observed_at))
                if prior:
                    db.execute('INSERT OR IGNORE INTO versions VALUES(?,?,?)',(key,prior['fingerprint'],prior['record']))
                    result['updated']+=1;result['moved']+=prior['month']!=row['timestamp'][:7]
                else:result['added']+=1
                # Returning to a previously seen payload must not keep a second
                # identical copy in history. Distinct historical facts are retained.
                db.execute('DELETE FROM versions WHERE key=? AND fingerprint=?',(key,fingerprint))
                db.execute('INSERT INTO records VALUES(?,?,?,?,?,?,?) ON CONFLICT(key) DO UPDATE SET record=excluded.record,month=excluded.month,fingerprint=excluded.fingerprint',
                    (key,payload,row['source'],clean(row.get('group') or row['source']),row['id'],row['timestamp'][:7],fingerprint))
            for source,group,ids in deleted or []:
                for rid in ids:
                    prior=db.execute('SELECT key,record,fingerprint FROM records WHERE source=? AND group_path=? AND rid=?',(source,clean(group or source),rid)).fetchone()
                    if prior:
                        db.execute('INSERT OR IGNORE INTO versions VALUES(?,?,?)',(prior['key'],prior['fingerprint'],prior['record']))
                        db.execute('DELETE FROM records WHERE key=?',(prior['key'],));db.execute('DELETE FROM timeline_index WHERE key=?',(prior['key'],));result['removed']+=1
            if any(result[k] for k in ('added','updated','removed')):db.execute("UPDATE metadata SET value=CAST(value AS INTEGER)+1 WHERE key='revision'")
            revision=db.execute("SELECT value FROM metadata WHERE key='revision'").fetchone()[0]
            if receipt:
                result['month_files']=len(partitions)
                result.update({k:v for k,v in receipt.items() if k!='digest'})
                db.execute('INSERT INTO ingestion_receipts VALUES(?,?,?,?)',(receipt['source_id'],receipt['batch_id'],receipt['digest'],canonical(result)))
        result['month_files']=len(partitions)
        self.notify(revision)
        return result

    def notify(self,revision):
        from archive_io import atomic_text
        marker=self.root/'_records.changed'
        if not marker.exists() or marker.read_text()!=revision:atomic_text(marker,revision)

    def rows(self,source=None,group=None,month=None):
        from core import clean
        where=[];params=[]
        for field,value in [('source',source),('group_path',clean(group or source) if group is not None else None),('month',month)]:
            if value is not None:where.append(field+'=?');params.append(value)
        with self.connect() as db:
            rows=db.execute('SELECT record FROM records'+(' WHERE '+' AND '.join(where) if where else '')+" ORDER BY json_extract(record,'$.timestamp'),rid",params).fetchall()
        return [json.loads(row[0]) for row in rows]

    def partitions(self,source):
        with self.connect() as db:return [tuple(row) for row in db.execute('SELECT DISTINCT group_path,month FROM records WHERE source=? ORDER BY group_path,month',(source,))]

    def pending(self, limit=500, keys=None):
        if keys is not None and not keys:
            return []
        scope = 'r.key IN (SELECT value FROM json_each(?)) AND ' if keys is not None else ''
        params = [json.dumps(list(keys))] if keys is not None else []
        with self.connect() as db:
            rows = db.execute(f'''SELECT r.key,r.fingerprint,r.record
                FROM records r LEFT JOIN timeline_index i ON i.key=r.key
                WHERE {scope}(i.key IS NULL OR i.fingerprint!=r.fingerprint OR i.version!=?)
                LIMIT ?''', (*params, INDEX_VERSION, limit)).fetchall()
        return [dict(key=r['key'],fingerprint=r['fingerprint'],record=json.loads(r['record'])) for r in rows]

    def index(self,items):
        with self.connect() as db:
            for item in items:
                record=db.execute('SELECT source FROM records WHERE key=? AND fingerprint=?',(item['key'],item['fingerprint'])).fetchone()
                if not record:continue
                e=item['entry']; start=None if e.get('unscheduled') else e['start']; end=e.get('end') or start
                if e.get('allDay') and start is not None:end=max(end,start+86400000)
                db.execute('INSERT OR REPLACE INTO timeline_index VALUES(?,?,?,?,?,?,?,?,?,?,?)',
                    (item['key'],item['fingerprint'],INDEX_VERSION,start,end,e.get('entity'),e.get('revision'),e.get('observed'),e.get('kind'),e.get('canonical'),canonical(e)))

    def get(self,key):
        with self.connect() as db:row=db.execute('SELECT record FROM records WHERE key=?',(key,)).fetchone()
        return json.loads(row[0]) if row else None

def database_root(path):
    path=Path(path)
    return next((p for p in path.parents if (p/DATABASE).exists()
        and not any(part.startswith('.') for part in path.relative_to(p).parts)),None)
