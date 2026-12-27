import test from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdtemp, readFile, writeFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawn } from 'node:child_process';

const runner = fileURLToPath(new URL('./capture-ui.mjs', import.meta.url));
const run = args => new Promise(resolve => {
  const child = spawn(process.execPath, [runner, ...args]);
  let output = '';
  child.stdout.on('data', data => output += data);
  child.stderr.on('data', data => output += data);
  child.on('close', code => resolve({ code, output }));
});

test('real browser: isolated states, responsive PNGs, nested scroll limits, failure recovery and report', { timeout: 120000 }, async () => {
  const temp = await mkdtemp(join(tmpdir(), 'capture-ui-test-'));
  const server = createServer((req, res) => {
    res.setHeader('Content-Type', 'text/html');
    res.end(`<meta name="viewport" content="width=device-width"><style>
      body{margin:0}#panel{height:200px;overflow:auto}.long{height:2000px}
      @media(prefers-color-scheme:dark){body{background:#111;color:#fff}}
      </style><h1>Capture fixture</h1><button onclick="document.querySelector('dialog').showModal();localStorage.setItem('touched','yes')">Open</button>
      <dialog>Menu open</dialog><div id="panel"><div class="long">Scroll content</div></div>`);
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const config = join(temp, 'app.mjs');
    await writeFile(config, `export default {
      baseURL: 'http://127.0.0.1:${server.address().port}', timeout: 1500, settleMs: 0,
      screens: [
        {id:'menu',prepare:async page=>{await page.getByRole('button',{name:'Open'}).click();await page.getByRole('dialog').waitFor()}},
        {id:'long-document',prepare:page=>page.evaluate(()=>document.body.style.minHeight='2400px')},
        {id:'missing',ready:page=>page.locator('#missing').waitFor({timeout:50})},
        {id:'isolated-scroll',scroll:['#panel'],prepare:async(page,{theme})=>{
          const state=await page.evaluate(()=>({touched:localStorage.getItem('touched'),dark:matchMedia('(prefers-color-scheme:dark)').matches,width:innerWidth}));
          if(state.touched || state.dark!==(theme==='dark'))throw new Error('State isolation or theme failed');
          if(state.width!==page.viewportSize().width)throw new Error('Mobile viewport emulation failed');
        }}
      ]
    }`);
    const out = join(temp, 'output');
    const args = ['--config', config, '--out', out, '--viewports', 'desktop,mobile', '--scroll-shots', '2'];
    const result = await run(args);
    assert.equal(result.code, 1, result.output); // intentional missing selector
    const report = JSON.parse(await readFile(join(out, 'manifest.json'), 'utf8'));
    assert.equal(report.summary.planned, 16);
    assert.equal(report.summary.completed, 16);
    assert.equal(report.summary.failed, 4);
    assert.ok(report.finishedAt);
    for (const capture of report.captures) {
      if (capture.screen === 'missing') {
        assert.equal(capture.status, 'failed');
        assert.match(capture.images[0], /FAILED/);
      } else if (capture.screen === 'isolated-scroll') {
        assert.equal(capture.errors.length, 0);
        assert.equal(capture.images.length, 4);
        const full = await readFile(join(out, capture.images.find(f => f.includes("panel-1-full"))));
        assert.ok(full.readUInt32BE(20) >= 2000);
        assert.match(capture.warnings[0], /capped/);
      } else {
        assert.equal(capture.status, 'ok');
        if (capture.screen === 'long-document') {
          const full = await readFile(join(out, capture.images.find(f => f.endsWith('--full.png'))));
          assert.ok(full.readUInt32BE(20) >= 2400);
        }
      }
      const png = await readFile(join(out, capture.images[0]));
      assert.equal(png.readUInt32BE(16), capture.viewport === 'mobile' ? 390 : 1440);
      assert.equal(png.readUInt32BE(20), capture.viewport === 'mobile' ? 844 : 1000);
    }
    assert.match(await readFile(join(out, 'index.html'), 'utf8'), /16\/16 states/);
    const rerun = await run(args);
    assert.equal(rerun.code, 1);
    assert.match(rerun.output, /EEXIST/);
    assert.equal(JSON.parse(await readFile(join(out, 'manifest.json'), 'utf8')).startedAt, report.startedAt);
  } finally {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    await rm(temp, { recursive: true, force: true });
  }
});
