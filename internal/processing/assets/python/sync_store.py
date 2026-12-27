"""Versioned source observations using the shared typed archive contract."""
import hashlib
import json
import re
from datetime import datetime, timezone

from core import ROOT, read_records
from structured_archive import archive_files, redact, upsert as save, when


def digest(value):
    return hashlib.sha256(value.encode()).hexdigest()[:24]


def canonical(value):
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(',', ':'), allow_nan=False)


def utcnow():
    return datetime.now(timezone.utc).isoformat()


class Snapshots:
    """Recoverable revision index; source payloads live in canonical archive storage."""
    def __init__(self, source, root=None):
        self.source = source
        self.root = root or ROOT
        self.latest = {}
        self.pending = []
        for path in archive_files(self.root / source, 'live-*/*'):
            for rec in read_records(path):
                m = re.search(r'^  snapshot: (.+)$', rec, re.M)
                if not m:
                    continue
                try:
                    meta = json.loads(m[1])
                    entity = meta['entity']
                    if meta['observed_at'] >= self.latest.get(entity, {}).get('observed_at', ''):
                        self.latest[entity] = meta
                except (ValueError, KeyError):
                    continue

    def add(self, group, entity, title, payload, context=None, canonical_id=None, observed_at=None, kind='state', temporal=None):
        payload = json.loads(redact(canonical(payload)))
        context = context or {}
        fingerprint = digest(canonical([payload, context] + ([temporal] if temporal is not None else [])))
        prior = self.latest.get(entity)
        if prior and prior['fingerprint'] == fingerprint:
            return False
        at = observed_at or utcnow()
        rid = 'snapshot-' + digest(entity + '\0' + (prior or {}).get('revision', '') + '\0' + fingerprint)
        meta = dict(schema=1, entity=entity, observed_at=at, fingerprint=fingerprint,
                    revision=rid, canonical_id=canonical_id or entity, kind=kind, context=context)
        body = str(title or '(untitled)') + '\n' + 'snapshot: ' + canonical(meta) + '\nsource_json: ' + canonical(payload)
        if temporal is not None:
            body += '\ntemporal: ' + canonical(temporal)
        self.pending.append(('live-' + group, when(at), rid, body))
        self.latest[entity] = meta
        return True

    def commit(self):
        if not self.pending:
            return 0
        count = len(self.pending)
        try:
            save(self.source, self.pending)
        except Exception:
            self.__init__(self.source, self.root)
            raise
        self.pending = []
        return count
