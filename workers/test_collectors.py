"""Tests for the universal external collector script engine."""
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
RUNNER = ROOT / 'internal/processing/assets/python/runner.py'
PY_ASSETS = ROOT / 'internal/processing/assets/python'


class UniversalCollectorEngineTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.collectors = self.root / 'collectors'
        self.collectors.mkdir(parents=True)
        self.env = {
            **os.environ,
            'OSL_ARCHIVE_PATH': str(self.root / 'archive'),
            'OSL_DATA_DIR': str(self.root / 'state'),
            'OSL_COLLECTORS_DIR': str(self.collectors),
            'OSL_WORKER_DEBUG': '1',
        }

    def run_collector(self, config, checkpoint=None):
        payload = {'operation': 'collect', 'config': config, 'checkpoint': checkpoint or {}}
        res = subprocess.run(
            [sys.executable, '-B', str(RUNNER)],
            input=json.dumps(payload),
            text=True,
            capture_output=True,
            env=self.env,
            timeout=30,
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        return json.loads(res.stdout)

    def test_drop_in_script_saves_canonical_records_and_snapshots(self):
        (self.collectors / 'weather.py').write_text(
            "from collector_support import save, Snapshots, when\n"
            "\n"
            "def collect(state, request=None):\n"
            "    cursor = int(state.get('cursor', 0)) + 1\n"
            "    state['cursor'] = cursor\n"
            "    res = save('Weather', [\n"
            "        ('readings', when('2026-12-01T10:00:00Z'), f'reading-{cursor}', f'Sunny #{cursor}'),\n"
            "    ])\n"
            "    changed = res.get('added', 0) + res.get('updated', 0)\n"
            "    snaps = Snapshots('Weather')\n"
            "    snaps.add('forecast', 'day-1', 'Forecast 22C', {'temp': 22}, observed_at='2026-12-01T10:00:00Z')\n"
            "    changed += snaps.commit()\n"
            "    return {'records': 2, 'changed': changed, 'detail': f'Synced #{cursor}'}\n"
        )
        out = self.run_collector({'id': 'weather', 'name': 'Weather', 'script': 'weather.py'})
        self.assertEqual(out['status'], 'ok')
        self.assertEqual(out['changed'], 2)
        self.assertEqual(out['checkpoint']['cursor'], 1)
        self.assertTrue(out['checked_at'])
        with sqlite3.connect(self.root / 'archive/Data/Records.sqlite') as db:
            count = db.execute("SELECT count(*) FROM records WHERE source='Weather'").fetchone()[0]
        self.assertEqual(count, 2)

    def test_module_collector_with_config_signature(self):
        pkg = self.collectors / 'my_pkg'
        pkg.mkdir()
        (pkg / '__init__.py').write_text('')
        (pkg / 'feed.py').write_text(
            "def sync_now(config, state, request):\n"
            "    tag = (config.get('config') or {}).get('tag', 'none')\n"
            "    state['seen'] = tag\n"
            "    return {'records': 1, 'changed': 0, 'detail': f'tag={tag}'}\n"
        )
        out = self.run_collector({
            'id': 'feed',
            'name': 'Feed',
            'module': 'my_pkg.feed',
            'entry': 'sync_now',
            'config': {'tag': 'alpha'},
        })
        self.assertEqual(out['status'], 'ok')
        self.assertEqual(out['detail'], 'tag=alpha')
        self.assertEqual(out['checkpoint']['seen'], 'alpha')

    def test_external_cli_command_collector(self):
        script = self.collectors / 'cli_tool.py'
        script.write_text(
            "import json, sys\n"
            "req = json.load(sys.stdin)\n"
            "n = int(req.get('checkpoint', {}).get('runs', 0)) + 1\n"
            "print(json.dumps({'records': 3, 'changed': 1, 'checkpoint': {'runs': n}, 'detail': f'CLI run {n}'}))\n"
        )
        out = self.run_collector(
            {'id': 'cli-feed', 'name': 'CLI Feed', 'command': [sys.executable, '-B', 'cli_tool.py']},
            checkpoint={'runs': 4},
        )
        self.assertEqual(out['status'], 'ok')
        self.assertEqual(out['changed'], 1)
        self.assertEqual(out['checkpoint']['runs'], 5)
        self.assertEqual(out['detail'], 'CLI run 5')

    def test_platform_mismatch_and_special_exceptions(self):
        (self.collectors / 'status_demo.py').write_text(
            "from collector_support import NeedsConnection, RetryLater\n"
            "def collect(config, state, request):\n"
            "    mode = (config.get('config') or {}).get('mode')\n"
            "    if mode == 'auth':\n"
            "        raise NeedsConnection('Login required')\n"
            "    if mode == 'retry':\n"
            "        raise RetryLater(45, 'Rate limited')\n"
            "    return {'records': 0, 'changed': 0}\n"
        )
        wrong_os = self.run_collector({
            'id': 'os-only', 'name': 'OS Only', 'script': 'status_demo.py', 'platforms': ['plan9']
        })
        self.assertEqual(wrong_os['status'], 'connection-required')

        needs_auth = self.run_collector({
            'id': 'auth-test', 'name': 'Auth', 'script': 'status_demo.py', 'config': {'mode': 'auth'}
        })
        self.assertEqual(needs_auth['status'], 'connection-required')
        self.assertIn('Login required', needs_auth['detail'])

        retry = self.run_collector({
            'id': 'retry-test', 'name': 'Retry', 'script': 'status_demo.py', 'config': {'mode': 'retry'}
        })
        self.assertEqual(retry['status'], 'waiting')
        self.assertEqual(retry['retry_after'], 45)

    def test_script_path_traversal_rejected(self):
        outside = self.root / 'outside.py'
        outside.write_text("def collect(state): return {'records': 1}\n")
        out = self.run_collector({'id': 'escape', 'name': 'Escape', 'script': '../outside.py'})
        self.assertEqual(out['status'], 'connection-required')

    def test_declarative_auth_json_for_generic_http_client(self):
        (self.collectors / 'auth.json').write_text(json.dumps({
            'demo': {
                'mode': 'static',
                'token_file': 'demo-token.json',
                'header': 'X-Custom-Token',
            },
            'envdemo': {
                'env_var': 'DEMO_COLLECTOR_TOKEN',
                'header': 'X-Env-Key',
            },
        }))
        private_dir = self.root / 'state/private/collectors'
        private_dir.mkdir(parents=True)
        (private_dir / 'demo-token.json').write_text(json.dumps({'token': 'secret-123'}))
        (self.collectors / 'auth_check.py').write_text(
            "from sync_http import auth_headers\n"
            "def collect(state):\n"
            "    tok1, h1 = auth_headers('demo')\n"
            "    tok2, h2 = auth_headers('envdemo')\n"
            "    state['h1'] = h1\n"
            "    state['h2'] = h2\n"
            "    return {'records': 0, 'changed': 0, 'detail': f'{tok1}:{tok2}'}\n"
        )
        self.env['DEMO_COLLECTOR_TOKEN'] = 'env-456'
        out = self.run_collector({'id': 'auth-check', 'name': 'Auth Check', 'script': 'auth_check.py'})
        self.assertEqual(out['status'], 'ok')
        self.assertEqual(out['checkpoint']['h1'], {'X-Custom-Token': 'secret-123'})
        self.assertEqual(out['checkpoint']['h2'], {'X-Env-Key': 'env-456'})

    def test_stdlib_read_client_get_post_errors_and_no_redirects(self):
        from http.server import BaseHTTPRequestHandler, HTTPServer
        import threading

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, format, *args):
                pass

            def do_GET(self):
                if self.headers.get('Authorization') != 'Bearer tok-1':
                    self.send_response(401)
                    self.end_headers()
                    return
                if self.path == '/items?page=1':
                    body = json.dumps({'items': [1, 2]}).encode()
                    self.send_response(200)
                    self.send_header('Content-Type', 'application/json')
                    self.end_headers()
                    self.wfile.write(body)
                elif self.path == '/missing':
                    self.send_response(404)
                    self.end_headers()
                elif self.path == '/redirect':
                    self.send_response(302)
                    self.send_header('Location', '/items?page=1')
                    self.end_headers()
                elif self.path == '/limited':
                    self.send_response(429)
                    self.send_header('Retry-After', '20')
                    self.end_headers()
                else:
                    self.send_response(404)
                    self.end_headers()

            def do_POST(self):
                length = int(self.headers.get('Content-Length', '0'))
                payload = json.loads(self.rfile.read(length).decode())
                body = json.dumps({'echo': payload}).encode()
                self.send_response(200)
                self.send_header('Content-Type', 'application/json')
                self.end_headers()
                self.wfile.write(body)

        srv = HTTPServer(('127.0.0.1', 0), Handler)
        thread = threading.Thread(target=srv.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(srv.shutdown)
        self.addCleanup(srv.server_close)
        base = f'http://127.0.0.1:{srv.server_port}'

        (self.collectors / 'http_check.py').write_text(
            "from sync_http import ReadClient, RetryLater\n"
            "def collect(config, state, request):\n"
            "    base = config['config']['base']\n"
            "    with ReadClient('demo', base) as c:\n"
            "        state['get'] = c.get('/items', params={'page': '1', 'skip': None})\n"
            "        state['missing'] = c.get('/missing', allow_not_found=True)\n"
            "        state['post'] = c.post('/echo', json={'ok': True})\n"
            "        try:\n"
            "            c.get('/redirect')\n"
            "        except RuntimeError as e:\n"
            "            state['redirect_err'] = str(e)\n"
            "        try:\n"
            "            c.get('/limited')\n"
            "        except RetryLater as e:\n"
            "            state['retry_after'] = e.seconds\n"
            "    return {'records': 1, 'changed': 0}\n"
        )
        self.env['DEMO_TOKEN'] = 'tok-1'
        out = self.run_collector({
            'id': 'http-check',
            'name': 'HTTP Check',
            'script': 'http_check.py',
            'config': {'base': base},
        })
        self.assertEqual(out['status'], 'ok')
        self.assertEqual(out['checkpoint']['get'], {'items': [1, 2]})
        self.assertIsNone(out['checkpoint']['missing'])
        self.assertEqual(out['checkpoint']['post'], {'echo': {'ok': True}})
        self.assertEqual(out['checkpoint']['redirect_err'], 'Provider HTTP 302')
        self.assertEqual(out['checkpoint']['retry_after'], 20)


if __name__ == '__main__':
    unittest.main()
