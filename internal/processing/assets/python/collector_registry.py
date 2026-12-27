"""Universal collector script loader; the Go runner owns scheduling."""
import importlib
import importlib.util
import inspect
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import sys

from sync_http import NeedsConnection, RetryLater
from worker_paths import ARCHIVE, COLLECTORS, DATA, STATE

MODULE_RE = re.compile(r'^[a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z_][a-zA-Z0-9_]*)*$')


def _ensure_collector_paths():
    for candidate in (COLLECTORS, COLLECTORS / 'lib'):
        text = str(candidate)
        if candidate.is_dir() and text not in sys.path:
            sys.path.append(text)


def _resolve_script(rel_path):
    target = (COLLECTORS / rel_path).resolve()
    if not target.is_relative_to(COLLECTORS) or not target.is_file():
        raise NeedsConnection('Collector script not found in collectors directory')
    return target


def _invoke(fn, config, state, request):
    params = list(inspect.signature(fn).parameters.values())
    positional = [
        p for p in params
        if p.kind in (inspect.Parameter.POSITIONAL_ONLY, inspect.Parameter.POSITIONAL_OR_KEYWORD)
    ]
    has_varargs = any(p.kind == inspect.Parameter.VAR_POSITIONAL for p in params)
    if not positional and not has_varargs:
        return fn()
    if len(positional) >= 3 and positional[0].name in ('config', 'cfg', 'manifest'):
        return fn(config, state, request)
    if len(positional) == 1 and not has_varargs:
        return fn(state)
    return fn(state, request)


def _run_command(config, state, request):
    command = list(config['command'])
    if not command or not all(isinstance(part, str) and part for part in command):
        raise ValueError('Collector command must be a non-empty list of strings')
    head = Path(command[0])
    if not head.is_absolute():
        candidate = (COLLECTORS / head).resolve()
        if candidate.is_relative_to(COLLECTORS) and candidate.is_file():
            command[0] = str(candidate)
    payload = {
        'config': config,
        'checkpoint': state,
        'request': request,
        'archive_path': str(ARCHIVE),
        'data_dir': str(STATE),
        'data_root': str(DATA),
        'collectors_dir': str(COLLECTORS),
    }
    timeout = max(1, int(config.get('timeout_seconds') or 120))
    run = subprocess.run(
        command,
        input=json.dumps(payload, ensure_ascii=False),
        text=True,
        capture_output=True,
        cwd=str(COLLECTORS) if COLLECTORS.is_dir() else None,
        timeout=timeout,
    )
    if run.returncode != 0:
        detail = (run.stderr or run.stdout or '').strip().splitlines()
        raise RuntimeError(detail[-1][:250] if detail else f'Collector exited with code {run.returncode}')
    result = json.loads(run.stdout or '{}')
    if not isinstance(result, dict):
        raise ValueError('Collector command must output a JSON object')
    if isinstance(result.get('checkpoint'), dict):
        state.clear()
        state.update(result.pop('checkpoint'))
    status = result.get('status')
    if status == 'connection-required':
        raise NeedsConnection(result.get('detail') or 'Collector connection required')
    if status == 'waiting':
        raise RetryLater(int(result.get('retry_after') or 60), result.get('detail') or 'Collector waiting')
    return result


def collect(config, state, request=None):
    platforms = config.get('platforms') or []
    if platforms:
        current = platform.system().lower()
        allowed = {str(p).lower() for p in platforms}
        if current not in allowed:
            raise NeedsConnection('This collector is configured for ' + ', '.join(sorted(allowed)))

    if config.get('command'):
        return _run_command(config, state, request)

    _ensure_collector_paths()
    entry = config.get('entry') or 'collect'
    if not isinstance(entry, str) or not re.fullmatch(r'[a-zA-Z_][a-zA-Z0-9_]*', entry):
        raise ValueError('Invalid collector entry point')

    if config.get('script'):
        target = _resolve_script(config['script'])
        mod_name = 'osl_user_collector_' + re.sub(r'[^a-zA-Z0-9_]', '_', config['id'])
        spec = importlib.util.spec_from_file_location(mod_name, target)
        if spec is None or spec.loader is None:
            raise RuntimeError('Unable to load collector script')
        module = importlib.util.module_from_spec(spec)
        sys.modules[mod_name] = module
        spec.loader.exec_module(module)
    elif config.get('module'):
        module_name = config['module']
        if not isinstance(module_name, str) or not MODULE_RE.fullmatch(module_name):
            raise ValueError('Invalid collector module name')
        module = importlib.import_module(module_name)
    else:
        raise NeedsConnection('Collector has no script, module, or command configured')

    fn = getattr(module, entry, None)
    if not callable(fn):
        raise ValueError(f'Collector entry point {entry!r} is missing or not callable')
    result = _invoke(fn, config, state, request)
    if not isinstance(result, dict):
        return {'records': 0, 'changed': 0, 'detail': 'Collector completed'}
    return result
