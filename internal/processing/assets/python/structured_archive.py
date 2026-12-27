"""Shared typed source adapters for canonical SQLite records.

Explicit import readers normalize source records through the same writer.
Collectors use virtual partitions backed by SQLite, not monthly export files.
"""
import contextlib
import hashlib
import json
import os
import re
import shutil
import sqlite3
import tempfile
import time
from pathlib import Path
from datetime import datetime
from zoneinfo import ZoneInfo
from archive_io import atomic_text, archive_lock, atomic_json, locked_writer

ZONE = ZoneInfo(os.environ.get('OSL_TIMEZONE', 'UTC'))


def digest(value):
    return hashlib.sha256(str(value).encode()).hexdigest()[:20]


def redact(text):
    """Exclude recognizable credentials from personal history, not ordinary prose."""
    text = str(text or '').replace('[credential omitted]', '[REDACTED]')
    text = re.sub(r'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----.*?-----END (?:RSA |EC |OPENSSH )?PRIVATE KEY-----', '[private key omitted]', text, flags=re.S)
    text = re.sub(r'\b(?:npk_[0-9a-fA-F]{48}|sk-(?:proj-|ant-)?[A-Za-z0-9_-]{20,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{15,})\b', '[REDACTED]', text)
    text = re.sub(r'\b(?:\d{7,12}:AA[A-Za-z0-9_-]{25,}|AIza[A-Za-z0-9_-]{30,}|AKIA[A-Z0-9]{16}|ya29\.[A-Za-z0-9._-]{20,})\b', '[REDACTED]', text)
    text = re.sub(r'\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b', '[REDACTED]', text)
    text = re.sub(r'(?i)(https?://)[^\s/@:]+:[^\s/@]+@', r'\1[credentials omitted]@', text)
    text = re.sub(r'(?i)(\bBearer\s+)[A-Za-z0-9._~+/-]{15,}', r'\1[REDACTED]', text)
    text = re.sub(r'(?i)([?&](?:access_token|refresh_token|token|key|api_key|code|sidt|rapt|part|signature|auth|secret|password)=)[^\s&#<>]+', r'\1[REDACTED]', text)
    text = re.sub(r'''(?im)(\b(?:[A-Z0-9_]*(?:API_KEY|API_HASH|TOKEN|SESSION_STRING|SECRET|PASSWORD)|api[_-]?key|api[_-]?hash|access[_-]?token|refresh[_-]?token)\s*[=:]\s*["']?)([^\s"',;}&]{8,})''', r'\1[REDACTED]', text)
    return text


def stamp(value):
    if isinstance(value, (int, float)):
        return datetime.fromtimestamp(value, ZONE)
    d = datetime.fromisoformat(str(value).replace('Z', '+00:00'))
    return d.astimezone(ZONE) if d.tzinfo else d.replace(tzinfo=ZONE)


def when(value):
    return stamp(value).strftime('%Y-%m-%d %H:%M')


@contextlib.contextmanager
def database(path, backup_timeout=8, lock_timeout=3):
    """Read a consistent SQLite snapshot, including WAL; never open source writable."""
    path = Path(path).resolve()
    conn = sqlite3.connect(':memory:')
    with tempfile.TemporaryDirectory(prefix='vault-db-') as tmp:
        try:
            src = sqlite3.connect(path.as_uri() + '?mode=ro', uri=True, timeout=lock_timeout)
            try:
                deadline = time.monotonic() + backup_timeout
                def progress(status, remaining, total):
                    if time.monotonic() > deadline:
                        raise TimeoutError('SQLite online backup timed out')
                src.backup(conn, pages=1000, progress=progress, sleep=0.05)
            finally:
                src.close()
        except (sqlite3.OperationalError, TimeoutError):
            candidates = [path, Path(str(path) + '-wal'), Path(str(path) + '-shm')]
            for _ in range(3):
                existing = [p for p in candidates if p.exists()]
                before = {str(p): (p.stat().st_size, p.stat().st_mtime_ns) for p in existing}
                for p in existing:
                    shutil.copyfile(p, Path(tmp) / p.name)
                after = {str(p): (p.stat().st_size, p.stat().st_mtime_ns) for p in candidates if p.exists()}
                if before == after:
                    break
            else:
                raise RuntimeError('Source changed while copying SQLite files')
            src = sqlite3.connect(str(Path(tmp) / path.name))
            try:
                src.backup(conn)
            finally:
                src.close()
        conn.row_factory = sqlite3.Row
        if conn.execute('PRAGMA quick_check').fetchone()[0] != 'ok':
            raise RuntimeError('SQLite integrity check failed')
        try:
            yield conn
        finally:
            conn.close()


def upsert(source, rows, titles=None, deleted=None):
    """Stable IDs; atomically insert/update records belonging to a collector."""
    from core import ROOT
    from record_store import Store
    with archive_lock(ROOT):
        result = save_rows(ROOT, source, ((group, ts, rid, redact(body)) for group, ts, rid, body in permitted_rows(ROOT, source, rows)), titles)
        if deleted:
            removed = Store(ROOT).commit([], deleted=[(source, group, ids) for group, ids in deleted.items()])
            result['removed'] = removed['removed']
    print(json.dumps(result), flush=True)
    return result

SCHEMA = 'osl.raw.v2'

def encode(raw, source, group, title=None):
    match = re.match(r'^- (\d{4}-\d{2}-\d{2} \d{2}:\d{2}) ([\s\S]*?) \^([A-Za-z0-9-]+)\s*$', raw)
    if not match:
        raise ValueError('Invalid legacy record; migration stopped without discarding it')
    stamp, content, ident = match.groups()
    content = re.sub(r'^  ', '', content, flags=re.M)
    fields, prose = {}, []
    for line in content.split('\n'):
        field = re.match(r'^([a-z_]+): (.+)$', line)
        if field and field[1] not in fields:
            try:
                value = json.loads(field[2])
                if isinstance(value, (dict, list)):
                    fields[field[1]] = value
                    continue
            except ValueError:
                pass
        prose.append(line)
    return dict(schema=SCHEMA, id=ident, source=source, group=group,
                group_title=title or group or source, timestamp=stamp.replace(' ', 'T') + ':00+00:00',
                timestamp_precision='minute', text='\n'.join(prose), fields=fields)

def decode(row):
    if row.get('schema') != SCHEMA:
        raise ValueError('Unsupported archive schema')
    lines = row['text'].split('\n')
    lines += [key + ': ' + json.dumps(value, ensure_ascii=False, separators=(',', ':')) for key, value in row['fields'].items()]
    body = [f"- {row['timestamp'][:16].replace('T', ' ')} {lines[0]}"]
    body += ['  ' + line if line.strip() else '' for line in lines[1:]]
    return '\n'.join(body) + ' ^' + row['id']

def read_rows(path):
    from record_store import Store,database_root
    root=database_root(path)
    if root:
        parts=Path(path).relative_to(root).parts
        return Store(root).rows(parts[0],'/'.join(parts[1:-1]),Path(path).stem)
    if not path.exists():
        return []
    if path.suffix == '.jsonl':
        rows = [json.loads(line) for line in path.read_text().splitlines() if line.strip()]
        if any(row.get('schema') != SCHEMA for row in rows):
            raise ValueError('Unsupported archive schema')
        return rows
    from core import read_records
    title = path.read_text().split('\n', 1)[0].removeprefix('# ').rsplit(' — ', 1)[0]
    # Source is resolved by the caller for general paths (including backup paths).
    return [encode(raw, path.parent.parent.name, path.parent.name, title) for raw in read_records(path)]

def write_rows(path, rows):
    from record_store import Store,database_root
    root=database_root(path)
    if root:
        rows=list(rows);parts=Path(path).relative_to(root).parts;source=parts[0];group='/'.join(parts[1:-1])
        store=Store(root);prior=store.rows(source,group,Path(path).stem);ids={r['id'] for r in rows}
        store.commit(rows,deleted=[(source,group,[r['id'] for r in prior if r['id'] not in ids])]);return
    atomic_text(path, ''.join(json.dumps(row, ensure_ascii=False, separators=(',', ':'), allow_nan=False) + '\n'
                            for row in sorted(rows, key=lambda row: (row['timestamp'], row['id']))))

def archive_files(folder, pattern='*'):
    from record_store import Store,database_root
    root=database_root(Path(folder)/'_partition')
    if root:
        relative=Path(folder).relative_to(root);source=relative.parts[0]
        paths=[root/source/(group if group!=source else '')/(month+'.jsonl') for group,month in Store(root).partitions(source)]
        return sorted(p for p in paths if p.is_relative_to(folder) and p.relative_to(folder).match(pattern+'.jsonl'))
    return sorted(set(folder.glob(pattern + '.md')) | set(folder.glob(pattern + '.jsonl')))

def tombstones(root):
    path = __import__('worker_paths').STATE / 'deletions/tombstones.json'
    return json.loads(path.read_text()) if path.exists() else []

def matches(row, target):
    if row['source'] != target['source']:
        return False
    fields = row.get('fields', {}); meta = fields.get('snapshot', {})
    if target.get('entity') and meta.get('entity') == target['entity']:
        return True
    if row['id'] in target.get('ids', []):
        from core import clean
        group = '/'.join(clean(part) for part in row.get('group', '').split('/') if part)
        if group == target.get('group_path', group):
            return True
    return False

def permitted_rows(root, source, rows):
    deleted = [target for target in tombstones(root) if target['source'] == source]
    if not deleted:
        yield from rows
        return
    from core import record
    for group, stamp, ident, text in rows:
        item = encode(record(stamp, ident, text), source, group)
        if not any(matches(item, target) for target in deleted):
            yield group, stamp, ident, text

def save_rows(root, source, rows, titles=None, update=True):
    """Every current collector writes the same SQLite record contract."""
    from core import record
    from record_store import Store
    records=(encode(record(ts,rid,text),source,group,(titles or {}).get(group)) for group,ts,rid,text in rows)
    return dict(source=source,**Store(root).commit(records,update=update))

