"""Explicit application-owned paths."""
import os
from pathlib import Path

ARCHIVE = Path(os.environ['OSL_ARCHIVE_PATH']).resolve()
STATE = Path(os.environ['OSL_DATA_DIR']).resolve()
DATA = ARCHIVE / 'Data'
RUNTIMES = Path(os.environ.get('OSL_RUNTIME_PATH', str(STATE / 'runtimes')))
PRIVATE = STATE / 'private' / 'collectors'
COLLECTORS = Path(os.environ.get('OSL_COLLECTORS_DIR', str(STATE / 'collectors'))).resolve()
INBOX = STATE / 'inbox'


def database_path(name):
    return DATA / name


def resolve_asset(target):
    target = Path(target)
    if target.is_absolute():
        return target
    return ARCHIVE / target
