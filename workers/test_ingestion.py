"""Exercise the actual isolated agent-to-canonical-store protocol."""
import json, os, sqlite3, subprocess, sys, tempfile, unittest
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
class IngestionTests(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory();self.addCleanup(self.temp.cleanup)
        self.root=Path(self.temp.name)
        self.env={**os.environ,'OSL_ARCHIVE_PATH':str(self.root),'OSL_DATA_DIR':str(self.root/'state'),'OSL_WORKER_DEBUG':'1'}
        self.source={'id':'fixture','source':'Fixture','schema':'osl.raw.v2'}
    def send(self,ident,rows,time='2026-11-25T10:00:00Z',complete=True,source=None):
        payload={'records':rows} if source is None else rows
        request={'operation':'ingest','config':{'agent':'fixture-agent','source':source or self.source,'batch':{'batch_id':ident,'checked_at':time,'complete':complete,'payload':payload}}}
        result=subprocess.run([sys.executable,'-B',str(ROOT/'internal/processing/assets/python/runner.py')],input=json.dumps(request),text=True,capture_output=True,env=self.env)
        self.assertEqual(result.returncode,0,result.stderr);return json.loads(result.stdout)
    def row(self,text='first'):
        return {'schema':'osl.raw.v2','id':'one','source':'Fixture','group':'events','timestamp':'2026-11-24T08:00:00Z','text':text,'fields':{}}
    def test_receipt_atomic_replay_conflict_and_ordering(self):
        first=self.send('one',[self.row()]);self.assertEqual(first['receipt']['added'],1)
        replay=self.send('one',[self.row()])
        self.assertEqual(replay['receipt'],first['receipt'])
        self.assertEqual(replay['changed'],0)
        self.assertEqual(self.send('one',[self.row('different')])['error_code'],'operation_reused')
        self.send('two',[self.row('newer')],time='2026-11-25T11:00:00Z')
        self.send('old',[self.row('old')],time='2026-11-25T09:00:00Z')
        with sqlite3.connect(self.root/'Data/Records.sqlite') as db:
            self.assertEqual(json.loads(db.execute('select record from records').fetchone()[0])['text'],'newer')
            self.assertEqual(db.execute('select count(*) from records').fetchone()[0],1)
            self.assertEqual(db.execute('select count(*) from ingestion_receipts').fetchone()[0],3)
        invalid={**self.row(),'id':'two','source':'Other'}
        self.assertEqual(self.send('bad',[self.row('invalid overwrite'),invalid])['status'],'error')
        with sqlite3.connect(self.root/'Data/Records.sqlite') as db:self.assertEqual(json.loads(db.execute('select record from records').fetchone()[0])['text'],'newer')
    def test_first_agent_delivery_respects_existing_source_capture_time(self):
        # Simulate a record already present before the agent API was installed.
        existing=self.row('newer source capture')
        existing['fields']={'temporal':{'recorded_at':'2026-11-25T12:00:00Z'}}
        self.send('seed',[existing],time='2026-11-25T12:00:00Z')
        with sqlite3.connect(self.root/'Data/Records.sqlite') as db:db.execute('DELETE FROM ingestion_observations')
        result=self.send('first-external',[self.row('old capture')],time='2026-11-25T10:00:00Z')
        self.assertEqual(result['receipt']['updated'],0)
        with sqlite3.connect(self.root/'Data/Records.sqlite') as db:self.assertEqual(json.loads(db.execute('select record from records').fetchone()[0])['text'],'newer source capture')

    def test_no_change_and_partial_coverage(self):
        self.assertTrue(self.send('empty',[])['checked_at'])
        self.assertEqual(self.send('partial',[],complete=False)['checked_at'],'')
    def test_fractional_seconds_in_go_receipts_and_source_times(self):
        row = {**self.row(), 'timestamp':'2026-11-25T10:00:00.01+03:00'}
        checked = '2026-11-25T09:00:00.123456789Z'
        first = self.send('fractional', [row], time=checked)
        self.assertEqual(first['checked_at'], '2026-11-25T09:00:00.123456+00:00')
        self.assertEqual(self.send('fractional', [row], time=checked)['changed'], 0)
        with sqlite3.connect(self.root/'Data/Records.sqlite') as db:
            saved = json.loads(db.execute('SELECT record FROM records').fetchone()[0])
        self.assertEqual(saved['timestamp'], '2026-11-25T07:00:00.010000+00:00')
        self.assertEqual(self.send('naive', [], time='2026-11-25T10:00:00.01')['error_code'], 'invalid_request')
if __name__=='__main__':unittest.main()
