#!/usr/bin/env node
/** Reusable, explicit-state UI capture. See docs/ui-capture.md. */
import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { resolve, join, dirname } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parseArgs } from 'node:util';
import { chromium, firefox, webkit, devices } from 'playwright';

const here = dirname(fileURLToPath(import.meta.url));
const { values: args } = parseArgs({ options: {
  url: { type: 'string' }, config: { type: 'string' }, out: { type: 'string' },
  viewports: { type: 'string' }, themes: { type: 'string' }, only: { type: 'string' },
  browser: { type: 'string', default: 'chromium' }, 'storage-state': { type: 'string' },
  'executable-path': { type: 'string' }, 'scroll-shots': { type: 'string' },
  jobs: { type: 'string', default: '2' }, list: { type: 'boolean' }, headed: { type: 'boolean' }, help: { type: 'boolean' }
} });
const presets = {
  desktop: { viewport: { width: 1440, height: 1000 } },
  laptop: { viewport: { width: 1280, height: 800 } },
  tablet: { ...devices['iPad Pro 11'], viewport: { width: 834, height: 1194 } },
  mobile: { ...devices['iPhone 13'], viewport: { width: 390, height: 844 } },
  'mobile-small': { ...devices['Pixel 5'], viewport: { width: 360, height: 800 } }
};
if (args.help) {
  console.log(`Usage: npm run capture:ui -- [options]
  --url URL                  App origin (default: running local Open Source Life service)
  --config FILE.mjs          Another app's screen definitions
  --out FOLDER               New output folder (default: screenshots/<timestamp>)
  --viewports NAMES          desktop,laptop,tablet,mobile,mobile-small (default: all)
                            Custom sizes also work: 1920x1080,768x1024
  --themes NAMES             light,dark (default: both)
  --only TEXT                Capture screen IDs containing TEXT
  --browser NAME             chromium,webkit,firefox (default: chromium)
  --storage-state FILE       Existing Playwright authentication state
  --executable-path FILE     Use an installed browser executable
  --scroll-shots N           Max vertical frames per scroll area (default: 4)
  --jobs N                   Concurrent captures (default: 2, maximum: 8)
  --list                     Discover and print screen IDs without screenshots
  --headed                   Show capture browser
  --help                     Show this help`);
  process.exit(0);
}
const slug = value => String(value).normalize('NFKD').replace(/[^a-zA-Z0-9._-]+/g, '-').replace(/^-+|-+$/g, '') || 'screen';
const escape = value => String(value).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
const publicURL = value => {
  const url = new URL(value);
  url.username = ''; url.password = '';
  for (const key of [...url.searchParams.keys()]) {
    if (/token|secret|key|password|capability|code/i.test(key)) url.searchParams.set(key, '[redacted]');
  }
  return url.href;
};
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

async function main() {
  const configPath = args.config ? resolve(args.config) : join(here, 'capture-ui.config.mjs');
  const config = (await import(pathToFileURL(configPath).href)).default;
  const baseURL = args.url || process.env.CAPTURE_URL || await config.resolveBaseURL?.() || config.baseURL;
  if (!baseURL || !/^https?:$/.test(new URL(baseURL).protocol)) throw new Error('Set --url to an http(s) app URL.');
  const browserType = { chromium, webkit, firefox }[args.browser];
  if (!browserType) throw new Error('Unknown --browser. Use chromium, webkit, or firefox.');
  const themes = (args.themes || 'light,dark').split(',');
  if (themes.some(t => !['light', 'dark'].includes(t))) throw new Error('--themes accepts light,dark.');
  const viewports = (args.viewports || Object.keys(presets).join(',')).split(',').map(name => {
    const custom = name.match(/^(\d+)x(\d+)$/);
    const options = custom ? { viewport: { width: +custom[1], height: +custom[2] } } : presets[name];
    if (!options || options.viewport.width < 1 || options.viewport.height < 1) throw new Error(`Invalid viewport: ${name}`);
    const { defaultBrowserType, ...contextOptions } = options;
    if (args.browser === 'firefox') delete contextOptions.isMobile;
    return { name, ...contextOptions, deviceScaleFactor: 1 };
  });
  if (new Set(themes).size !== themes.length || new Set(viewports.map(v => v.name)).size !== viewports.length) throw new Error('Duplicate themes or viewport names would overwrite images.');
  const jobs = Number(args.jobs);
  if (!Number.isInteger(jobs) || jobs < 1 || jobs > 8) throw new Error('--jobs must be between 1 and 8.');
  const maxScrollShots = Number(args['scroll-shots'] || config.maxScrollShots || 4);
  if (!Number.isInteger(maxScrollShots) || maxScrollShots < 1) throw new Error('--scroll-shots must be a positive integer.');
  const storageState = args['storage-state'] ? JSON.parse(await readFile(resolve(args['storage-state']), 'utf8')) : undefined;
  const timeout = config.timeout ?? 20000;
  const browser = await browserType.launch({ headless: !args.headed, executablePath: args['executable-path'] });
  const report = { startedAt: new Date().toISOString(), baseURL: publicURL(baseURL), browser: args.browser,
    config: configPath, viewports, themes, maxScrollShots, notes: [...(config.notes || [])], screens: [], captures: [] };
  let output, interrupted = false;
  const interrupt = () => { interrupted = true; };
  process.on('SIGINT', interrupt);
  process.on('SIGTERM', interrupt);
  try {
    const discovery = await browser.newContext({ baseURL, storageState, serviceWorkers: 'block' });
    discovery.setDefaultTimeout(timeout);
    discovery.setDefaultNavigationTimeout(timeout);
    const env = { baseURL, note: message => report.notes.push(message) };
    await config.setup?.(discovery, env);
    let screens = typeof config.screens === 'function' ? await config.screens(discovery, env) : config.screens;
    const auth = await discovery.storageState();
    await discovery.close();
    if (args.only) screens = screens.filter(screen => screen.id.includes(args.only));
    if (!screens?.length) throw new Error('No screens matched.');
    const ids = new Set();
    for (const screen of screens) {
      if (!screen.id || ids.has(slug(screen.id))) throw new Error(`Missing or duplicate screen ID: ${screen.id}`);
      ids.add(slug(screen.id));
    }
    report.screens = screens.map(({ id, path = '/', description = '' }) => ({ id, path: publicURL(new URL(path, baseURL)), description }));
    if (args.list) {
      console.log(screens.map(s => s.id).join('\n'));
      console.log(`\n${screens.length} screens × ${viewports.length} viewports × ${themes.length} themes`);
      for (const note of report.notes) console.log(`Note: ${note}`);
      return;
    }
    output = resolve(args.out || join(here, '../../screenshots', new Date().toISOString().replace(/[:.]/g, '-')));
    // Never mix stale images into a new run, even after a partial previous run.
    await mkdir(dirname(output), { recursive: true });
    await mkdir(output);
    console.log(`Capturing ${screens.length} screens × ${viewports.length} viewports × ${themes.length} themes into ${output}`);
    await writeReport(output, report);
    const tasks = viewports.flatMap(viewport => themes.flatMap(theme => screens.map(screen => ({ viewport, theme, screen }))));
    let nextTask = 0, writes = Promise.resolve();
    const worker = async () => {
      while (!interrupted && nextTask < tasks.length) {
        const { viewport, theme, screen } = tasks[nextTask++];
        const { name, ...device } = viewport;
        const entry = { screen: screen.id, viewport: name, theme, status: 'running', images: [], warnings: [], errors: [] };
        report.captures.push(entry);
        let context, page;
        const folder = join(slug(name), theme);
        await mkdir(join(output, folder), { recursive: true });
        const prefix = join(folder, slug(screen.id));
        try {
          // Each state gets fresh cookies/local storage/IndexedDB to avoid state leaking between screenshots.
          context = await browser.newContext({ ...device, baseURL, storageState: auth,
            colorScheme: theme, reducedMotion: 'reduce', locale: config.locale || 'en-US',
            timezoneId: config.timezoneId || 'Europe/Moscow', serviceWorkers: 'block' });
          context.setDefaultTimeout(timeout);
          context.setDefaultNavigationTimeout(timeout);
          await config.beforeContext?.(context, { ...env, viewport, theme });
          page = await context.newPage();
          const pending = new Set();
          let lastRequest = Date.now();
          page.on('request', request => {
            if (['fetch', 'xhr'].includes(request.resourceType()) && !/\/events(?:\?|$)/.test(request.url())) {
              pending.add(request); lastRequest = Date.now();
            }
          });
          for (const event of ['requestfinished', 'requestfailed']) page.on(event, request => {
            if (pending.delete(request)) lastRequest = Date.now();
          });
          page.on('pageerror', error => entry.errors.push(error.message));
          page.on('response', response => {
            if (response.status() >= 400) entry.errors.push(`HTTP ${response.status()} ${publicURL(response.url())}`);
          });
          const settle = async (budget = config.settleTimeout ?? timeout) => {
            const deadline = Date.now() + budget;
            while (pending.size || Date.now() - lastRequest < 350) {
              if (Date.now() > deadline) { entry.warnings.push(`Data did not settle: ${pending.size} pending requests`); break; }
              await sleep(100);
            }
            const fontsReady = await page.evaluate(() => Promise.race([
              document.fonts.ready.then(() => true), new Promise(resolve => setTimeout(() => resolve(false), 5000))
            ]));
            if (!fontsReady) entry.warnings.push('Fonts did not finish loading within 5 seconds.');
            await page.waitForTimeout(config.settleMs ?? 200);
          };
          const response = await page.goto(new URL(screen.path || '/', baseURL).href, { waitUntil: 'domcontentloaded' });
          if (response && !response.ok()) throw new Error(`Navigation returned HTTP ${response.status()}`);
          if (config.ready) await config.ready(page);
          await settle();
          if (screen.prepare) {
            await screen.prepare(page, { viewport, theme });
            await settle();
          }
          if (screen.ready) await screen.ready(page);
          entry.url = publicURL(page.url());
          entry.title = await page.title();
          const capture = async suffix => {
            const file = `${prefix}${suffix}.png`;
            await page.screenshot({ path: join(output, file), animations: 'disabled', fullPage: false, timeout });
            entry.images.push(file);
          };
          await capture('');
          { // Always provide an explicitly named full-page original, even when the page fits.
            const file = `${prefix}--full.png`;
            await page.screenshot({ path: join(output, file), fullPage: true, animations: 'disabled', timeout });
            entry.images.push(file);
          }
          // Full-page screenshots do not expand nested/virtualized scroll areas.
          for (const [area, selector] of (screen.scroll || []).entries()) {
            const scroller = page.locator(selector);
            await scroller.waitFor({ state: 'visible' });
            await scroller.evaluate(el => { el.scrollTop = 0; });
            let lastTop = 0, truncated = false;
            for (let frame = 1; frame < maxScrollShots; frame++) {
              const next = await scroller.evaluate(el => {
                el.scrollTop += el.clientHeight * 0.8;
                return { top: el.scrollTop, end: el.scrollTop + el.clientHeight >= el.scrollHeight - 2 };
              });
              if (next.top <= lastTop + 1) break;
              await settle(1500);
              await capture(`--scroll-${area + 1}-${frame + 1}`);
              lastTop = next.top;
              if (next.end) break;
            }
            truncated = await scroller.evaluate(el => el.scrollTop + el.clientHeight < el.scrollHeight - 2);
            if (truncated) entry.warnings.push(`Scroll coverage capped at ${maxScrollShots} frames for ${selector}; use --scroll-shots to increase.`);
            // Capture a full-height panel at its original width. Unlike viewport
            // frames this temporarily expands the scroller, retaining its styling.
            // Virtualized content still needs the scrolling frames above.
            const saved = await scroller.evaluate(el => {
              const height = el.scrollHeight, width = el.getBoundingClientRect().width;
              if (height > 60000 || width * height > 100000000) return null;
              const nodes = [];
              for (let node = el; node; node = node.parentElement) {
                nodes.push({ node, style: node.getAttribute('style'), top: node.scrollTop, left: node.scrollLeft });
              }
              // Hide sibling overlays (for example the bottom dock) in the
              // isolated panel image; viewport images retain all overlays.
              const siblings = nodes.flatMap(({ node }) => node.parentElement
                ? [...node.parentElement.children].filter(other => other !== node && other instanceof HTMLElement)
                : []);
              const overlays = [...new Set(siblings)].map(node => ({ node, style: node.getAttribute('style'), top: node.scrollTop, left: node.scrollLeft }));
              window.__uiCaptureRestore = [...nodes, ...overlays];
              for (const { node } of overlays) node.style.setProperty('visibility', 'hidden', 'important');
              el.scrollTop = 0;
              el.style.setProperty('height', `${height}px`, 'important');
              el.style.setProperty('min-height', `${height}px`, 'important');
              el.style.setProperty('max-height', 'none', 'important');
              el.style.setProperty('width', `${width}px`, 'important');
              el.style.setProperty('flex', 'none', 'important');
              for (const { node } of nodes) node.style.setProperty('overflow', 'visible', 'important');
              return { width, height };
            });
            if (!saved) entry.warnings.push(`Full panel ${selector} exceeds the 60,000px / 100MP limit; use the scrolling frames.`);
            else try {
              await settle(1500);
              const file = `${prefix}--panel-${area + 1}-full.png`;
              await scroller.screenshot({ path: join(output, file), animations: 'disabled', timeout });
              entry.images.push(file);
            } finally {
              await page.evaluate(() => {
                for (const { node, style, top, left } of window.__uiCaptureRestore || []) {
                  if (style === null) node.removeAttribute('style'); else node.setAttribute('style', style);
                  node.scrollTop = top; node.scrollLeft = left;
                }
                delete window.__uiCaptureRestore;
              });
            }
          }
          entry.status = entry.errors.length || entry.warnings.length ? 'warning' : 'ok';
        } catch (error) {
          entry.status = 'failed';
          entry.errors.push(String(error.message || error).split('\n')[0]);
          if (page) {
            const file = `${prefix}--FAILED.png`;
            try { await page.screenshot({ path: join(output, file), timeout: 5000 }); entry.images.push(file); } catch {}
          }
        } finally {
          await context?.close().catch(error => entry.warnings.push(`Context cleanup: ${error.message}`));
          console.log(`[${report.captures.filter(c => c.status !== 'running').length}/${screens.length * viewports.length * themes.length}] ${name}/${theme}/${screen.id}: ${entry.status}`);
          writes = writes.then(() => writeReport(output, report));
          await writes;
        }
      }
    };
    await Promise.all(Array.from({ length: Math.min(jobs, tasks.length) }, () => worker()));
    report.finishedAt = new Date().toISOString();
    report.interrupted = interrupted;
    await writeReport(output, report);
    const failed = report.captures.filter(c => c.status === 'failed').length;
    console.log(`Saved ${report.captures.reduce((n, c) => n + c.images.length, 0)} PNGs. ${failed} failed states.\n${join(output, 'index.html')}`);
    if (interrupted) process.exitCode = 130;
    else if (failed) process.exitCode = 1;
  } finally {
    process.off('SIGINT', interrupt); process.off('SIGTERM', interrupt);
    await browser.close();
  }
}

export async function writeReport(output, report) {
  const counts = { ok: 0, warning: 0, failed: 0, running: 0 };
  for (const capture of report.captures) counts[capture.status]++;
  const planned = report.screens.length * report.viewports.length * report.themes.length;
  report.summary = { planned, completed: report.captures.length - counts.running, ...counts };
  await writeFile(join(output, 'manifest.json'), JSON.stringify(report, null, 2) + '\n');
  await writeFile(join(output, 'README.md'), `# UI capture\n\n${report.baseURL}\n\n${JSON.stringify(report.summary)}\n\nOpen index.html to browse. Files ending --full.png are full-page originals; --panel-N-full.png are full-height panel originals at the original width. Panel expansion can reflow layouts and cannot recover unmounted virtualized records. Viewport/scroll frames preserve actual screen geometry.\n\nmanifest.json maps every PNG to its screen, URL, viewport, theme, errors and coverage limits.\n\nThese are browser-rendered states, not native OS screenshots. Dynamic records are representative samples. This is not proof of every possible state or real device behavior. Review warnings and failed states before judging the design.\n\n${report.notes.map(n => '- ' + n).join('\n')}\n\nAgent review: inspect every image; compare responsive layouts, hierarchy, spacing, typography, contrast, clipped content, navigation and overlays. Cite image paths with each finding. Do not infer missing or failed screens as working.\n`);
  await writeFile(join(output, 'index.html'), `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>UI capture</title>
<style>body{font:15px system-ui;margin:24px;background:#f5f5f7;color:#222}header{position:sticky;top:0;background:#f5f5f7;padding:10px 0;z-index:1}input{font:inherit;padding:10px;width:min(90%,500px)}main{display:grid;grid-template-columns:repeat(auto-fill,minmax(300px,1fr));gap:20px}article{background:white;border:1px solid #ddd;border-radius:12px;padding:16px}img{width:100%;max-height:540px;object-fit:contain;object-position:top;background:#eee}h2{font-size:16px;overflow-wrap:anywhere}p{overflow-wrap:anywhere}.failed{border-color:#c33}.warning{border-color:#a80}small{display:block;margin:10px 0}a{color:#2459a3}</style>
<header><h1>UI capture</h1><p>${report.summary.completed}/${planned} states · ${counts.failed} failed · ${counts.warning} with warnings</p><input id="filter" aria-label="Filter screenshots" placeholder="Filter by screen, device, theme…"><p><a href="manifest.json">Manifest</a> · <a href="README.md">Agent instructions and coverage</a></p></header>
<main>${report.captures.map(c => `<article class="${c.status}" data-filter="${escape(`${c.screen} ${c.viewport} ${c.theme} ${c.status}`.toLowerCase())}"><h2>${escape(c.screen)}</h2><p>${escape(c.viewport)} · ${c.theme} · ${c.status}</p>${c.images.map(file => `<a href="${escape(file)}"><img loading="lazy" src="${escape(file)}" alt="${escape(file)}"></a><small>${escape(file)}</small>`).join('')}${[...c.errors, ...c.warnings].map(e => `<p>${escape(e)}</p>`).join('')}</article>`).join('')}</main>
<script>document.querySelector('#filter').addEventListener('input',e=>{for(const card of document.querySelectorAll('article'))card.hidden=!card.dataset.filter.includes(e.target.value.toLowerCase())})</script></html>`);
}
if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch(error => { console.error(String(error.message || error).split('\n')[0]); process.exitCode = 1; });
}
