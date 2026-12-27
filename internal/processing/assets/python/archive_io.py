"""One cross-process archive lock and atomic writes for importers and the daemon."""
from contextlib import contextmanager
from pathlib import Path
from functools import wraps
import fcntl
import json
import os
import tempfile
import threading

_lock = threading.RLock()
_held = threading.local()

@contextmanager
def archive_lock(root):
    runtime = __import__('worker_paths').STATE / 'locks'
    runtime.mkdir(parents=True, exist_ok=True)
    key = str(runtime.resolve())
    with _lock:
        active = getattr(_held, 'roots', set())
        if key in active:
            yield
            return
        handle = (runtime / 'archive.lock').open('a')
        fcntl.flock(handle, fcntl.LOCK_EX)
        _held.roots = active | {key}
        try:
            yield
        finally:
            _held.roots = active
            fcntl.flock(handle, fcntl.LOCK_UN)
            handle.close()

def locked_writer(fn):
    @wraps(fn)
    def wrapped(*args, **kwargs):
        with archive_lock(fn.__globals__['ROOT']):
            return fn(*args, **kwargs)
    return wrapped

def atomic_text(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile('w', encoding='utf-8', dir=path.parent, prefix='.write-', delete=False) as f:
        f.write(value)
        f.flush()
        os.fsync(f.fileno())
        temp = f.name
    os.chmod(temp, 0o600)
    os.replace(temp, path)

def atomic_json(path, value):
    atomic_text(path, json.dumps(value, ensure_ascii=False, separators=(',', ':'), allow_nan=False))
