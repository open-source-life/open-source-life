"""Bounded, restartable media discovery for either canonical source store."""
import json
import sqlite3
from record_store import scan_checkpoint, changed_keys

def discover_source(store,path,table,limit=2000):
    if table not in ('records','messages'):raise ValueError('Unknown source table')
    marker='source-v2:'+path.name
    with store.connect() as target:
        row=target.execute('SELECT value FROM discovery WHERE key=?',(marker,)).fetchone()
    previous=json.loads(row[0]) if row else {}
    source=sqlite3.connect(path.resolve().as_uri()+'?mode=rw',uri=True,timeout=15)
    try:
        source.execute('PRAGMA query_only=ON')
        state = scan_checkpoint(source, previous)
        if not state.get('scanned') or not state['journal']:
            rows=source.execute(f'SELECT rowid,json_extract(record,\'$.text\') FROM {table} WHERE rowid>? ORDER BY rowid LIMIT ?',(state['row'],limit)).fetchall()
            for rowid,text in rows:
                store.discover_text(text or '', 'Data/'+path.name)
                state['row']=rowid
            count = len(rows)
            state['scanned'] = count < limit
            if not state['journal'] and state['scanned']:state['row']=0
        else:
            keys, count = changed_keys(source, state, table, limit)
            if keys:
                texts = source.execute(f"""SELECT json_extract(record,'$.text') FROM {table}
                                           WHERE key IN (SELECT value FROM json_each(?))""", (json.dumps(list(keys)),))
                for (text,) in texts:store.discover_text(text or '', 'Data/'+path.name)
    finally:source.close()
    # Advance only after the referenced media has been queued successfully.
    if state != previous:
        with store.connect() as target:
            target.execute('INSERT OR REPLACE INTO discovery VALUES(?,?)',(marker,json.dumps(state)))
    return count, count == limit
