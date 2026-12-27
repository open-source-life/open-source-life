"""Persistent local media queue. Transcripts are separate from original source records."""
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import sqlite3
import time
from urllib.parse import unquote, urlsplit

MEDIA = {'.mp3', '.m4a', '.wav', '.ogg', '.flac', '.aac', '.opus', '.aiff', '.aif',
         '.wma', '.amr', '.caf', '.mp4', '.mov', '.m4v', '.webm', '.mkv', '.avi', '.mpeg', '.mpg', '.3gp', '.mts', '.m2ts'}
FINISHED = {'complete', 'no_speech', 'no_audio'}


def targets(text):
    """Linear Markdown link parser, including spaces in angle destinations and parentheses."""
    for line in text.splitlines():
        cursor = 0
        while (start := line.find('](', cursor)) >= 0:
            start += 2
            if line[start:start+1] == '<':
                end = line.find('>)', start+1)
                if end < 0: break
                yield line[start+1:end], True
                cursor = end+2
            else:
                end, depth = start, 1
                while end < len(line) and depth:
                    if line[end] == '\\': end += 2; continue
                    if line[end] == '(': depth += 1
                    if line[end] == ')': depth -= 1
                    if depth: end += 1
                if depth: break
                yield line[start:end], True
                cursor = end+1
        for match in re.finditer(r'!?\[\[([^\]|]+)(?:\|[^\]]*)?\]\]', line):
            yield match[1], False


def resolve(root, target, note='', relative=True):
    root = Path(root).resolve()
    if target.startswith('file:'):
        url = urlsplit(target)
        if url.netloc not in ('', 'localhost'): return None
        target = unquote(url.path)
    if re.match(r'^[a-z][a-z\d+.-]*:', target, re.I) or target.startswith('//'): return None
    candidates = []
    for value in dict.fromkeys([target, unquote(target.split('?', 1)[0].split('#', 1)[0])]):
        path = Path(value)
        if '.partial' in path.suffixes: continue
        if path.suffix.lower() not in MEDIA: continue
        if path.is_absolute(): candidates.append(path)
        elif relative: candidates.extend([root/Path(note).parent/path, root/path])
        else: candidates.extend([root/path, root/Path(note).parent/path])
    candidates = list(dict.fromkeys(p.resolve() for p in candidates))
    return next((p for p in candidates if p.is_file()), candidates[0] if candidates else None)


class Store:
    def __init__(self, root):
        self.root = Path(root).resolve()
        self.path = self.root/'Data/Transcriptions.sqlite'
        self.path.parent.mkdir(parents=True, exist_ok=True)
        with self.connect() as db:
            db.executescript('''
              PRAGMA journal_mode=WAL;
              CREATE TABLE IF NOT EXISTS media(
                path TEXT PRIMARY KEY, size INTEGER NOT NULL, mtime INTEGER NOT NULL,
                status TEXT NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_run REAL NOT NULL DEFAULT 0,
                digest TEXT, error TEXT NOT NULL DEFAULT '', updated REAL NOT NULL, priority REAL NOT NULL DEFAULT 0);
              CREATE INDEX IF NOT EXISTS media_queue ON media(status,next_run,priority);
              CREATE INDEX IF NOT EXISTS media_digest ON media(digest) WHERE digest IS NOT NULL;
              CREATE TABLE IF NOT EXISTS transcripts(
                digest TEXT PRIMARY KEY, status TEXT NOT NULL, text TEXT NOT NULL, segments TEXT NOT NULL,
                language TEXT NOT NULL, model TEXT NOT NULL, duration REAL, created REAL NOT NULL);
              CREATE TABLE IF NOT EXISTS discovery(key TEXT PRIMARY KEY, value TEXT NOT NULL);
              CREATE TABLE IF NOT EXISTS summaries(
                digest TEXT PRIMARY KEY REFERENCES transcripts(digest),status TEXT NOT NULL,
                text TEXT NOT NULL DEFAULT '',attempts INTEGER NOT NULL DEFAULT 0,next_run REAL NOT NULL DEFAULT 0,
                error TEXT NOT NULL DEFAULT '',updated REAL NOT NULL);
              CREATE INDEX IF NOT EXISTS summary_queue ON summaries(status,next_run);
            ''')
        self.path.chmod(0o600)

    @contextmanager
    def connect(self):
        db = sqlite3.connect(self.path, timeout=15, uri=True)
        db.row_factory = sqlite3.Row
        try:
            with db: yield db
        finally: db.close()

    def key(self, path):
        path = Path(path).resolve()
        return str(path.relative_to(self.root)) if path.is_relative_to(self.root) else str(path)

    def absolute(self, key):
        return __import__('worker_paths').resolve_asset(key)

    def enqueue(self, path, priority=False, retry=False):
        key, now = self.key(path), time.time()
        try:
            stat = Path(path).stat()
            size, mtime = stat.st_size, stat.st_mtime_ns
            status = 'queued' if size and now-stat.st_mtime >= 10 else 'waiting_file'
            if '.partial' in Path(path).suffixes: status = 'waiting_file'
        except OSError: size, mtime, status = 0, 0, 'missing'
        with self.connect() as db:
            old = db.execute('SELECT * FROM media WHERE path=?', (key,)).fetchone()
            changed = not old or (size, mtime) != (old['size'], old['mtime'])
            if changed or (old['status'] == 'waiting_file' and status == 'queued') or (status == 'waiting_file' and old['status'] != 'waiting_file'):
                db.execute('''INSERT INTO media(path,size,mtime,status,updated,priority) VALUES(?,?,?,?,?,?)
                    ON CONFLICT(path) DO UPDATE SET size=excluded.size,mtime=excluded.mtime,status=excluded.status,
                    attempts=0,next_run=0,digest=CASE WHEN excluded.status='missing' THEN media.digest ELSE NULL END,
                    error='',updated=excluded.updated,priority=excluded.priority''',
                    (key, size, mtime, status, now, now if priority else 0))
            elif retry and old['status'] != 'running' and status == 'queued':
                db.execute("UPDATE media SET status='queued',attempts=0,next_run=0,error='',updated=? WHERE path=?", (now,key))
            if priority: db.execute('UPDATE media SET priority=? WHERE path=?', (now,key))
        return key

    def get(self, key):
        with self.connect() as db:
            row = db.execute('''SELECT m.*,t.text,t.segments,t.language,t.model,t.duration
                FROM media m LEFT JOIN transcripts t ON m.digest=t.digest WHERE m.path=?''', (key,)).fetchone()
            summary = db.execute('SELECT status,text,error FROM summaries WHERE digest=?',(row['digest'],)).fetchone() if row else None
        if not row: return {'status':'queued'}
        result = dict(row)
        result['segments'] = json.loads(result.get('segments') or '[]')
        result['summary'] = dict(summary) if summary else {'status':'queued' if result.get('text') else 'waiting_transcript'}
        return result

    def status(self):
        with self.connect() as db:
            counts = dict(db.execute('SELECT status,count(*) FROM media GROUP BY status'))
            running = db.execute("SELECT path FROM media WHERE status='running' LIMIT 1").fetchone()
            summaries = dict(db.execute('SELECT status,count(*) FROM summaries GROUP BY status'))
        return {'counts':counts, 'running':running[0] if running else None,'summaries':summaries}

    def claim(self):
        with self.connect() as db:
            db.execute('BEGIN IMMEDIATE')
            row = db.execute("SELECT * FROM media WHERE status='queued' AND next_run<=? ORDER BY priority DESC,mtime DESC LIMIT 1", (time.time(),)).fetchone()
            if row:
                db.execute("UPDATE media SET status='running',attempts=attempts+1,updated=? WHERE path=?", (time.time(),row['path']))
                return dict(row)

    def recover(self):
        with self.connect() as db:
            db.execute("UPDATE media SET status='queued',next_run=0 WHERE status='running'")

    def finish(self, job, result):
        path = self.absolute(job['path'])
        try: stat = path.stat()
        except OSError: self.enqueue(path); return False
        if (stat.st_size, stat.st_mtime_ns) != (job['size'],job['mtime']):
            self.enqueue(path); return False
        with self.connect() as db:
            current = db.execute('SELECT * FROM media WHERE path=?', (job['path'],)).fetchone()
            if not current or current['status'] != 'running' or (current['size'],current['mtime']) != (job['size'],job['mtime']): return False
            if result.get('status') in FINISHED:
                digest = result['digest']
                db.execute('INSERT OR IGNORE INTO transcripts VALUES(?,?,?,?,?,?,?,?)',
                    (digest,result['status'],result.get('text',''),json.dumps(result.get('segments',[]),ensure_ascii=False),
                     result.get('language',''),result.get('model',''),result.get('duration'),time.time()))
                db.execute('UPDATE media SET status=?,digest=?,error=\'\',updated=? WHERE path=?', (result['status'],digest,time.time(),job['path']))
            else:
                again = current['attempts'] < 3 and not result.get('permanent')
                db.execute('UPDATE media SET status=?,error=?,next_run=?,updated=? WHERE path=?',
                    ('queued' if again else 'error',result.get('error','Transcription worker stopped')[:600],
                     time.time()+60*2**current['attempts'],time.time(),job['path']))
        return True

    def cached(self, digest):
        with self.connect() as db: row = db.execute('SELECT * FROM transcripts WHERE digest=?',(digest,)).fetchone()
        if not row: return None
        result = dict(row); result['segments'] = json.loads(result['segments']); return result

    def discover_files(self):
        # Scan actual media and authored links. Exclude dependencies, recovery copies and temporary recordings.
        for base, dirs, files in os.walk(self.root):
            dirs[:] = [d for d in dirs if not d.startswith('.') and d != 'node_modules']
            for name in files:
                path = Path(base)/name
                if path.suffix.lower() in MEDIA and '.partial' not in path.suffixes: self.enqueue(path)
                elif path.suffix.lower() == '.md':
                    try:
                        stat = path.stat(); stamp = f'{stat.st_mtime_ns}:{stat.st_size}'
                        marker = 'note:'+self.key(path)
                        with self.connect() as db: prior = db.execute('SELECT value FROM discovery WHERE key=?',(marker,)).fetchone()
                        if prior and prior[0] == stamp: continue
                        self.discover_text(path.read_text(errors='replace'),str(path.relative_to(self.root)))
                        with self.connect() as db: db.execute('INSERT OR REPLACE INTO discovery VALUES(?,?)',(marker,stamp))
                    except OSError: continue
        with self.connect() as db: paths = [r[0] for r in db.execute('SELECT path FROM media')]
        for key in paths: self.enqueue(self.absolute(key))

    def discover_text(self, text, note):
        for target, relative in targets(text):
            path = resolve(self.root,target,note,relative)
            if path: self.enqueue(path)


def fingerprint(path):
    digest = hashlib.sha256()
    with open(path,'rb') as source:
        for block in iter(lambda:source.read(1024*1024),b''): digest.update(block)
    return digest.hexdigest()
