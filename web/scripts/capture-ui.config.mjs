/** Open Source Life preset. The runner itself is app-independent. */
import { readFile } from 'node:fs/promises';
import { homedir } from 'node:os';
import { join } from 'node:path';

const dataDir = process.env.OSL_CAPTURE_DATA_DIR || join(homedir(), 'Library/Application Support/open-source-life');
const serviceURL = async () => (await readFile(join(dataDir, 'service-url'), 'utf8')).trim();
const query = params => `/?${new URLSearchParams({ workspace: 'main', ...params })}`;
const panel = (id, params, extra = {}) => ({ id, path: query(params), scroll: ['.sb-body'],
  ready: page => page.locator('.sidebar.is-open .sb-body > :visible').first().waitFor(), ...extra });
const streamPanel = (id, title) => panel(id, { view: 'streams' }, {
  async prepare(page) {
    const section = page.locator('.sb-body summary').filter({ has: page.getByText(title, { exact: true }) }).first();
    await section.waitFor();
    if (!await section.evaluate(el => el.parentElement.open)) await section.click();
    await section.evaluate(el => el.scrollIntoView({ block: 'start' }));
  }
});
const json = async (context, path, baseURL) => {
  let response;
  try { response = await context.request.get(new URL(path, baseURL).href, { timeout: 20000 }); }
  catch (error) { throw new Error(`${path.split('?')[0]}: ${error.message.split('\n')[0]}`); }
  if (!response.ok()) throw new Error(`${path}: HTTP ${response.status()}`);
  return response.json();
};

export default {
  timeout: 45000,
  settleTimeout: 5000,
  resolveBaseURL: async () => {
    try { return await serviceURL(); }
    catch { throw new Error('Start Open Source Life, or pass --url http://localhost:5173 with its API running.'); }
  },
  notes: [
    'Coverage: all workspace and sidebar route kinds, calendar/zoom menus, each authored collection and one existing item per collection, sampled source renderers.',
    'Live invalidation events are suppressed during each still capture; initial API reads use real data.',
    'Owner access is reused only for the matching local service (or explicitly OSL_CAPTURE_OWNER=1). Browser writes are blocked; no notes, recordings, questions, exports or settings are submitted.',
    'Empty/error/loading/conflict/permission states and every data record are not exhaustively generated. Add explicit scenes for them. Mobile/tablet profiles emulate browser layout, not native iOS/Android UI.'
  ],
  async setup(context, { baseURL, note }) {
    let local;
    try { local = await serviceURL(); } catch {}
    if (local && ['localhost', '127.0.0.1', '[::1]'].includes(new URL(baseURL).hostname)
        && (new URL(baseURL).origin === new URL(local).origin || process.env.OSL_CAPTURE_OWNER === '1')) {
      const capability = (await readFile(join(dataDir, 'private/local-capability'), 'utf8')).trim();
      const response = await context.request.get(new URL(`/auth/local?capability=${encodeURIComponent(capability)}`, local).href);
      if (!response.ok()) throw new Error('Local owner authentication failed.');
    }
    const boot = await json(context, '/api/v1/bootstrap', baseURL);
    note(`Captured access: ${boot.owner ? 'owner' : 'visitor'}.`);
  },
  async beforeContext(context, { theme }) {
    await context.addInitScript(theme => {
      localStorage.setItem('osl:theme:v1', theme);
      localStorage.setItem('osl:view:prefs:v1', JSON.stringify({ theme }));
    }, theme);
    await context.route('**/*', route => {
      // Freeze live invalidations during each still capture; initial GETs remain real.
      if (new URL(route.request().url()).pathname === '/api/v1/events') return route.fulfill({
        status: 200, contentType: 'text/event-stream', body: ': UI capture snapshot\n\n'
      });
      if (!['GET', 'HEAD', 'OPTIONS'].includes(route.request().method())) return route.abort('blockedbyclient');
      return route.continue();
    });
  },
  async ready(page) {
    await page.locator('.toolbar').waitFor({ state: 'visible' });
    await page.locator('.error-overlay, .app-shell[data-ready="true"]').first().waitFor();
    await page.locator('.sb-body [aria-label="Loading panel"]').waitFor({ state: 'hidden' });
    if (await page.locator('.error-overlay').count()) throw new Error(await page.locator('.error-overlay').innerText());
  },
  async screens(context, { baseURL, note }) {
    const boot = await json(context, '/api/v1/bootstrap', baseURL);
    const registry = await json(context, '/api/v1/streams', baseURL);
    const screens = [
      { id: 'main', path: query({}), scroll: ['.research-panel'] },
      { id: 'timeline', path: query({ workspace: 'timeline' }) },
      { id: 'columns', path: query({ workspace: 'columns' }) },
      ...['search', 'streams', 'sync'].map(view => panel(view, { view })),
      panel('search-filters', { view: 'search' }, {
        prepare: page => page.getByRole('button', { name: 'Toggle filters' }).click()
      }),
      streamPanel('stream-columns', 'Timeline columns'),
      ...(boot.coverage?.length ? [streamPanel('sources', 'Sources')] : []),
      ...(boot.owner ? [
        streamPanel('processing', 'Processing'),
        streamPanel('agents', 'Agents'),
        { id: 'quick-add', path: query({}),
          prepare: page => page.getByRole('button', { name: 'New record', exact: true }).click(),
          ready: page => page.getByRole('menu', { name: 'New record' }).waitFor() }
      ] : []),
      panel('search-results', { view: 'search', q: 'life' }),
      panel('search-empty', { view: 'search', q: 'zz-ui-capture-no-result-92f7' }),
      { id: 'calendar', path: query({ workspace: 'timeline' }),
        prepare: page => page.locator('.date-btn').click(),
        ready: page => page.getByRole('dialog', { name: 'Jump to date' }).waitFor() },
      { id: 'zoom-menu', path: query({ workspace: 'columns' }),
        prepare: page => page.getByRole('button', { name: 'Zoom level:' }).click(),
        ready: page => page.getByRole('menu', { name: 'Zoom level', exact: true }).waitFor() }
    ];
    for (const stream of registry.streams.filter(s => s.capabilities?.includes('list'))) {
      screens.push(panel(`collection-${stream.id}`, { view: 'collection', stream: stream.id }));
      let result;
      try { result = await json(context, `/api/v1/collections/${encodeURIComponent(stream.id)}/items?limit=1`, baseURL); }
      catch (error) { note(`Item discovery unavailable for ${stream.id}: ${error.message}`); continue; }
      const item = result.items?.[0];
      if (!item) { note(`No item available for detail/editor/history in ${stream.id}.`); continue; }
      const params = { view: 'item', item: item.id };
      screens.push(panel(`item-${stream.id}`, params));
      screens.push(panel(`history-${stream.id}`, params, {
        prepare: page => page.getByRole('tab', { name: /^History/ }).click()
      }));
      if (boot.owner && stream.capabilities.includes('update')) screens.push(panel(`editor-${stream.id}`, params, {
        prepare: page => page.getByRole('button', { name: 'Edit', exact: true }).click(),
        ready: page => page.locator('.editor-view').waitFor({ state: 'visible' })
      }));
    }
    // Sample actual records for each declared renderer instead of hard-coding record IDs.
    const latest = boot.timeline_bounds?.end || new Date().toISOString();
    const endMs = Math.min(Date.parse(latest), Date.now());
    let timeline = { items: [] };
    try { timeline = await json(context, `/api/v1/timeline?${new URLSearchParams({
      start: new Date(endMs - 30 * 86400000).toISOString(), end: new Date(endMs + 86400000).toISOString(),
      resolution: 'records', limit: '200', timezone: 'UTC'
    })}`, baseURL); } catch (error) {
      note(`Source detail discovery unavailable: ${error.message.split('\n')[0]}`);
    }
    const renderers = new Set();
    const definitions = new Map(registry.streams.map(s => [s.id, s]));
    for (const record of timeline.items || []) {
      const renderer = definitions.get(record.stream_id)?.display?.renderer || 'structured';
      if (renderers.has(renderer)) continue;
      renderers.add(renderer);
      screens.push(panel(`record-${renderer}`, { view: 'record', record: record.id, stream: record.stream_id }));
    }
    note(`Source detail samples: ${[...renderers].join(', ') || 'none'} from up to 200 recent records. Other data variants require additional scenes.`);
    return screens;
  }
};
