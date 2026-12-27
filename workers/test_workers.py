"""Offline acceptance checks for the actual JSON worker bridge."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ASSETS = Path(__file__).resolve().parents[1] / 'internal/processing/assets'
sys.path.insert(0, str(ASSETS / 'python'))
from record_store import Store

class WorkerTests(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        self.env = {**os.environ, 'OSL_ARCHIVE_PATH':str(self.root), 'OSL_DATA_DIR':str(self.root/'state'), 'OSL_WORKER_DEBUG':'1'}
        from unittest.mock import patch
        import importlib
        self.env_patch=patch.dict(os.environ,self.env);self.env_patch.start();self.addCleanup(self.env_patch.stop)
        import worker_paths
        importlib.reload(worker_paths)
        self.store = Store(self.root/'Data')

    def call(self, operation, checkpoint=None):
        run = subprocess.run([sys.executable, '-B', str(ASSETS/'python/runner.py')], input=json.dumps({'operation':operation,'checkpoint':checkpoint}), capture_output=True, text=True, env=self.env, timeout=30)
        self.assertEqual(run.returncode, 0, run.stderr)
        return json.loads(run.stdout)

    def test_projection_restarts_and_reuses_unchanged_records(self):
        record={'schema':'osl.raw.v2','source':'Fixture','id':'one','group':'events','timestamp':'2025-03-04T10:00:00Z','text':'An event','fields':{}}
        self.store.commit([record])
        first=self.call('project')
        self.assertEqual(first['changed'],1)
        second=self.call('project',first['checkpoint'])
        self.assertEqual(second['changed'],0)
        self.store.commit([{**record,'text':'Corrected event'}])
        third=self.call('project',second['checkpoint'])
        self.assertEqual(third['changed'],1)
        with self.store.connect() as db:
            row=db.execute('SELECT r.fingerprint,i.fingerprint indexed_fingerprint,i.data FROM records r JOIN timeline_index i ON i.key=r.key').fetchone()
            self.assertEqual(row['fingerprint'],row['indexed_fingerprint'])
            self.assertIn('Corrected event',row['data'])

    def test_projection_follows_journal_rollover_and_gaps_without_replaying_known_rows(self):
        record = {'schema':'osl.raw.v2','source':'Fixture','id':'one','group':'events',
                  'timestamp':'2026-03-04T10:00:00Z','text':'Original','fields':{}}
        self.store.commit([record])
        first = self.call('project')
        with self.store.connect() as db:
            db.executescript("""
                CREATE TABLE osl_journal_meta(key TEXT,value TEXT);
                INSERT INTO osl_journal_meta VALUES('epoch','one');
                CREATE TABLE osl_change_journal(sequence INTEGER PRIMARY KEY,table_name TEXT,key_json TEXT);
            """)
            key = db.execute('SELECT key FROM records').fetchone()[0]
        installed = self.call('project', first['checkpoint'])
        self.assertEqual(installed['changed'], 0)
        self.assertEqual(installed['checkpoint']['epoch'], 'one')
        self.store.commit([{**record, 'text':'Journal edit'}])
        with self.store.connect() as db:
            db.executemany("INSERT INTO osl_change_journal VALUES(?,'records',?)",
                           [(1,json.dumps([key])), (2,json.dumps({'key':key}))])
        updated = self.call('project', installed['checkpoint'])
        self.assertEqual(updated['changed'], 1)
        self.assertEqual(updated['checkpoint']['sequence'], 2)
        self.store.commit([{**record, 'text':'Replacement'}])
        with self.store.connect() as db:
            db.execute("UPDATE osl_journal_meta SET value='two'")
        replaced = self.call('project', updated['checkpoint'])
        self.assertEqual(replaced['changed'], 1)
        self.assertEqual(replaced['checkpoint']['epoch'], 'two')
        self.store.commit([{**record, 'text':'Missed edit'}])
        with self.store.connect() as db:
            db.execute("DELETE FROM osl_change_journal")
            db.execute("INSERT INTO osl_change_journal VALUES(7,'versions','[]')")
        recovered = self.call('project', replaced['checkpoint'])
        self.assertEqual(recovered['changed'], 1)
        self.assertEqual(self.call('project', recovered['checkpoint'])['changed'], 0)

    def test_universal_projection_preserves_temporal_snapshot_metrics_and_location(self):
        record = {
            'schema': 'osl.raw.v2',
            'source': 'CustomSensor',
            'id': 'reading-1',
            'group': 'walks',
            'timestamp': '2026-11-24T10:00:00Z',
            'text': 'Morning walk\nExtra details',
            'fields': {
                'temporal': {'event_time': '2026-11-24T09:00:00Z', 'end_time': '2026-11-24T09:45:00Z', 'basis': 'Sensor interval'},
                'snapshot': {'entity': 'walk:1', 'revision': 'r1', 'observed_at': '2026-11-24T10:00:00Z', 'kind': 'event', 'canonical_id': 'walk-1'},
                'category': 'Health',
                'location': {'name': 'Central Park', 'latitude': 40.785091, 'longitude': -73.968285},
                'metrics': [{'key': 'steps', 'label': 'Steps', 'value': 4200, 'unit': 'steps', 'aggregate': 'sum'}],
            },
        }
        self.store.commit([record])
        first = self.call('project')
        self.assertEqual(first['changed'], 1)
        with self.store.connect() as db:
            row = db.execute('SELECT entity, kind, data FROM timeline_index').fetchone()
        entry = json.loads(row['data'])
        self.assertEqual(row['entity'], 'walk:1')
        self.assertEqual(row['kind'], 'event')
        self.assertEqual(entry['title'], 'Morning walk')
        self.assertEqual(entry['category'], 'Health')
        self.assertEqual(entry['location'], 'Central Park')
        self.assertAlmostEqual(entry['latitude'], 40.785091)
        self.assertEqual(entry['metrics'][0]['value'], 4200)
        self.assertEqual(self.call('project', first['checkpoint'])['changed'], 0)

    def test_portable_backend_reuses_content_without_loading_a_model(self):
        from unittest.mock import patch
        from transcription_store import Store as Transcripts, fingerprint
        path=self.root/'recording.mp4';path.write_bytes(b'cached recording bytes')
        store=Transcripts(self.root);digest=fingerprint(path)
        with store.connect() as db:
            db.execute('INSERT INTO transcripts VALUES(?,?,?,?,?,?,?,?)',(digest,'no_audio','','[]','','previous-model',0,0))
        with patch.dict(os.environ,self.env):
            from transcription_worker import perform_portable
            result=perform_portable(self.root,path)
        self.assertEqual(result['status'],'no_audio')
        self.assertEqual(result['model'],'previous-model')

    def test_synced_transcripts_restore_once_and_keep_unavailable_media_states(self):
        import sqlite3
        from transcription_store import Store as Transcripts
        store = Transcripts(self.root)
        state = self.root/'state'
        state.mkdir()
        transcript = {'status':'complete', 'text':'Speech', 'segments':[{'start':0, 'text':'Speech'}]}
        with sqlite3.connect(state/'open-source-life.sqlite') as app:
            app.execute('CREATE TABLE processing_results(processor TEXT, fingerprint TEXT, json TEXT)')
            for kind, digest, value in [
                ('transcript-summary', 'clip', {'text':'Short'}),
                ('transcript-summary', 'unknown', {'text':'Orphan'}),
                ('transcript', 'clip', transcript),
                ('transcript', 'silent', {'status':'no_audio'})
            ]:
                app.execute('INSERT INTO processing_results VALUES(?,?,?)', (kind, digest, json.dumps({'value':value})))
        with store.connect() as db:
            for status in ('queued', 'missing', 'running', 'waiting_file'):
                db.execute("INSERT INTO media(path,size,mtime,digest,status,updated) VALUES(?,1,1,'clip',?,0)", (status,status))
        first = self.call('import-results')
        self.assertEqual(first['changed'], 3)
        self.assertEqual(store.cached('clip')['segments'], transcript['segments'])
        self.assertEqual(store.cached('silent')['segments'], [])
        self.assertEqual(store.get('queued')['summary']['text'], 'Short')
        self.assertEqual(store.status()['counts'], {'complete':1,'missing':1,'running':1,'waiting_file':1})
        with store.connect() as db:
            for table in ('media', 'transcripts', 'summaries'):
                db.execute(f"""CREATE TRIGGER reject_{table} BEFORE UPDATE ON {table}
                    BEGIN SELECT RAISE(ABORT, 'unexpected rewrite'); END""")
        self.assertEqual(self.call('import-results', first['checkpoint'])['changed'], 0)

    def test_changed_recording_is_requeued_without_publishing_a_stale_transcript(self):
        from unittest.mock import patch
        from transcription_store import Store as Transcripts
        import runner
        path = self.root/'clip.mp4'
        path.write_bytes(b'old')
        os.utime(path, (1,1))
        store = Transcripts(self.root)
        key = store.enqueue(path)
        def changed(*args):
            path.write_bytes(b'updated')
            return {'status':'complete', 'digest':'old', 'text':'Old transcript'}
        with patch.object(runner, 'ARCHIVE', self.root), patch.object(runner, 'restore_results'), \
                patch('transcription_worker.perform', changed):
            result = runner.transcribe({})
        self.assertNotIn('artifacts', result)
        self.assertEqual(store.get(key)['status'], 'waiting_file')
        self.assertIsNone(store.cached('old'))

    def test_media_discovery_resumes_small_batches_and_catches_journal_edits(self):
        import sqlite3
        from media_discovery import discover_source
        from transcription_store import Store as Transcripts
        store=Transcripts(self.root)
        path=self.root/'Data/fixture.sqlite'
        with sqlite3.connect(path) as db:
            db.executescript("CREATE TABLE records(key TEXT PRIMARY KEY,record TEXT); CREATE TABLE osl_journal_meta(key TEXT,value TEXT); INSERT INTO osl_journal_meta VALUES('epoch','one'); CREATE TABLE osl_change_journal(sequence INTEGER PRIMARY KEY,table_name TEXT,key_json TEXT);")
            for i in range(5):db.execute('INSERT INTO records VALUES(?,?)',(str(i),json.dumps({'text':f'[media](clip-{i}.mp3)'})))
        self.assertEqual(discover_source(store,path,'records',2),(2,True))
        self.assertEqual(discover_source(store,path,'records',2),(2,True))
        self.assertEqual(discover_source(store,path,'records',2),(1,False))
        with store.connect() as db:self.assertEqual(db.execute('SELECT count(*) FROM media').fetchone()[0],5)
        with sqlite3.connect(path) as db:
            db.execute('UPDATE records SET record=? WHERE key=?',(json.dumps({'text':'[new](changed.mp3)'}),'0'))
            db.execute('INSERT INTO osl_change_journal VALUES(1,?,?)',('records',json.dumps({'key':'0'})))
        self.assertEqual(discover_source(store,path,'records',2),(1,False))
        self.assertEqual(discover_source(store,path,'records',2),(0,False))
        with store.connect() as db:self.assertEqual(db.execute('SELECT count(*) FROM media').fetchone()[0],6)

if __name__ == '__main__': unittest.main()
