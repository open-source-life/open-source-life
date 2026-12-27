import assert from 'node:assert/strict';
import { existsSync } from 'node:fs';
import { chromium } from 'playwright';

// Use a disposable browser profile. This test never signs in or writes application data.
const origin = new URL(process.argv[2] || 'http://127.0.0.1:8080').origin;
// Chromium refuses installation in incognito contexts. An empty path creates
// a disposable profile for the real installability check.
const context = await chromium.launchPersistentContext('', {
  ...(existsSync(chromium.executablePath()) ? { channel: 'chromium' } : {}),
  viewport: { width: 390, height: 844 }
});
try {
  const page = await context.newPage();
  const pageErrors = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  page.setDefaultTimeout(15000);
  await page.goto(origin, { waitUntil: 'domcontentloaded' });
  await page.waitForFunction(() => !!navigator.serviceWorker.controller);

  const cdp = await context.newCDPSession(page);
  await cdp.send('Page.enable');
  const manifestResult = await cdp.send('Page.getAppManifest');
  assert.equal(manifestResult.url, `${origin}/manifest.webmanifest`);
  assert.deepEqual(manifestResult.errors, []);
  const manifestResponse = await context.request.get(manifestResult.url);
  assert.match(manifestResponse.headers()['content-type'], /^application\/manifest\+json\b/);
  const manifest = JSON.parse(manifestResult.data);
  assert.equal(manifest.display, 'standalone');
  assert.equal(manifest.id, '/');
  assert.equal(manifest.start_url, '/');
  assert.equal(manifest.scope, '/');
  assert.ok(manifest.icons.some(icon => icon.sizes === '192x192'));
  assert.ok(manifest.icons.some(icon => icon.sizes === '512x512' && icon.purpose === 'maskable'));
  for (const icon of manifest.icons) {
    const dimensions = await page.evaluate(async (src) => {
      const image = new Image();
      image.src = src;
      await image.decode();
      return `${image.naturalWidth}x${image.naturalHeight}`;
    }, icon.src);
    assert.equal(dimensions, icon.sizes);
  }
  const installability = await cdp.send('Page.getInstallabilityErrors');
  assert.deepEqual(installability.installabilityErrors, []);

  const cached = await page.evaluate(async () => {
    const names = (await caches.keys()).filter(name => name.startsWith('open-source-life-static-'));
    const keys = await Promise.all(names.map(async name => (await (await caches.open(name)).keys()).map(request => new URL(request.url).pathname)));
    return keys.flat();
  });
  assert.ok(cached.includes('/offline.html'));
  assert.ok(cached.some(path => path.startsWith('/_app/immutable/')));
  assert.ok(cached.every(path => path.startsWith('/_app/immutable/') || path.startsWith('/icons/') || path.startsWith('/assets/') || ['/offline.html', '/manifest.webmanifest'].includes(path)), `Unexpected cache entry: ${cached}`);

  // API requests must still reach the service, and errors must never become HTML fallback pages.
  const apiResponse = await Promise.all([
    page.waitForResponse(response => new URL(response.url()).pathname === '/api/v1/bootstrap'),
    page.evaluate(() => fetch('/api/v1/bootstrap').then(response => response.json()))
  ]);
  assert.equal(apiResponse[0].fromServiceWorker(), false);

  await context.setOffline(true);
  const offlineRequests = await page.evaluate(async () => {
    return Promise.all(['/api/v1/bootstrap', '/auth/login', '/api/v1/media/pwa-test'].map(async path => {
      try { await fetch(path); return 'unexpected response'; } catch { return 'network error'; }
    }));
  });
  assert.deepEqual(offlineRequests, ['network error', 'network error', 'network error']);
  await page.goto(`${origin}/?workspace=timeline`, { waitUntil: 'load' });
  await page.getByRole('heading', { name: 'Offline' }).waitFor();
  assert.equal(new URL(page.url()).search, '?workspace=timeline');
  assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
  await page.getByRole('button', { name: 'Retry' }).click();
  await page.getByRole('heading', { name: 'Offline' }).waitFor();
  await context.setOffline(false);
  await page.locator('.app-shell').waitFor().catch(async error => {
    console.error('Reconnect failed:', await page.evaluate(() => ({
      online: navigator.onLine, title: document.title, text: document.body.innerText.slice(0, 400)
    })), pageErrors);
    throw error;
  });
  assert.equal(new URL(page.url()).searchParams.get('workspace'), 'timeline');
  assert.deepEqual(pageErrors, []);
  console.log('PASS: installable manifest, icon sizes, static-only cache, API passthrough, offline retry, reconnect, mobile width');
  const desktop = await context.browser().newContext({ userAgent: 'open-source-life-Desktop' });
  const nativePage = await desktop.newPage();
  await nativePage.goto(origin, { waitUntil: 'load' });
  await nativePage.locator('.app-shell').waitFor();
  assert.equal(await nativePage.evaluate(async () => (await navigator.serviceWorker.getRegistrations()).length), 0);
  console.log('PASS: native desktop shell does not register a service worker');
  await desktop.close();
} finally {
  await context.close();
}
