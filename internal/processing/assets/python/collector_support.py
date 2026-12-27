"""Shared generic collector SDK facade for user collector scripts."""
import asyncio
import errno
import json
import os
import re
import subprocess
import sys
import time
from datetime import datetime, timedelta, timezone
from pathlib import Path
from urllib.parse import quote

from core import ROOT, read_records, rid_of
from structured_archive import archive_files, database, digest, redact, stamp, upsert as save, when
from sync_http import ReadClient, NeedsConnection, RetryLater, PRIVATE, load
from sync_store import Snapshots, utcnow

SCRIPTS = Path(__file__).resolve().parent
COLLECTORS = __import__('worker_paths').COLLECTORS
HOME = Path.home()


def signatures(paths):
    out = {}
    for p in paths:
        try:
            st = p.stat()
            if p.is_file():
                out[str(p)] = [st.st_mtime_ns, st.st_size]
        except OSError:
            pass
    return out


class InventoryTimeout(RuntimeError):
    pass


# Only name standard folders when the entire root is inaccessible. Never
# include arbitrary paths, command arguments or stderr in the status message.
INVENTORY_FOLDERS = ('Desktop', 'Documents', 'Downloads', 'Movies', 'Music', 'Pictures')


def inventory_rows(reader, root, seconds=8):
    """Keep complete rows from a bounded read. Writers run after the timer stops."""
    import signal
    rows, issues = [], set()

    def failed(error):
        at_root = isinstance(error, OSError) and error.filename and Path(error.filename) == root
        if isinstance(error, FileNotFoundError) and at_root:
            return
        if isinstance(error, PermissionError):
            reason = 'denied'
        elif isinstance(error, (InventoryTimeout, TimeoutError, subprocess.TimeoutExpired)):
            reason = 'timeout'
        elif isinstance(error, subprocess.CalledProcessError):
            reason = 'command'
        elif isinstance(error, OSError) and error.errno in (errno.ECANCELED, errno.EINTR):
            reason = 'interrupted'
        else:
            reason = 'unreadable'
        issues.add(reason)
        if at_root and root.parent == HOME and root.name in INVENTORY_FOLDERS:
            issues.add((reason, root.name))

    def expired(*_):
        raise InventoryTimeout()

    previous = signal.signal(signal.SIGALRM, expired)
    try:
        signal.setitimer(signal.ITIMER_REAL, seconds)
        rows.extend(reader([root], onerror=failed))
    except (InventoryTimeout, OSError, subprocess.TimeoutExpired) as error:
        failed(error)
    finally:
        signal.setitimer(signal.ITIMER_REAL, 0)
        signal.signal(signal.SIGALRM, previous)
    return rows, issues
