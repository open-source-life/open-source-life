/** Exercise the shared UI against a running loopback build. No application writes. */
import assert from 'node:assert/strict';
import { existsSync } from 'node:fs';
import { chromium } from 'playwright';
import config from './capture-ui.config.mjs';

const url = new URL(process.argv[2] || await config.resolveBaseURL());
assert.ok(['localhost', '127.0.0.1', '[::1]'].includes(url.hostname), 'Use a local build');
const baseURL = url.origin;
const browser = await chromium.launch(existsSync(chromium.executablePath()) ? { channel: 'chromium' } : {});
try {
  const session = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  await config.setup(session, { baseURL, note: () => {} });
  const storageState = await session.storageState();
  await session.close();

  for (const [width, height] of [[320, 640], [640, 360], [768, 940], [880, 1180], [1024, 720], [1360, 900]]) {
    const phone = width < 768;
    const overlay = width < 1024;
    const context = await browser.newContext({
      baseURL, storageState, viewport: { width, height }, isMobile: phone, hasTouch: overlay,
      userAgent: overlay ? 'Android open-source-life-android/0.1' : 'open-source-life-Desktop',
      reducedMotion: 'reduce', serviceWorkers: 'block'
    });
    try {
      await config.beforeContext(context, { theme: width === 320 || width === 1024 ? 'dark' : 'light' });
      await context.route('**/*', route =>
        new URL(route.request().url()).origin === baseURL ? route.fallback() : route.abort());
      const page = await context.newPage();
      page.setDefaultTimeout(15000);
      const failures = [];
      page.on('pageerror', e => failures.push(e.name));
      const button = name => page.getByRole('button', { name, exact: true });
      const shelf = page.locator('.sidebar.is-open');
      const waitClosed = async () => {
        await shelf.waitFor({ state: 'hidden' });
        await page.waitForFunction(() => !new URLSearchParams(location.search).has('view'));
      };
      const checkBar = async () => {
        const issues = await page.locator('.toolbar').evaluate(root => {
          const problems = [];
          for (const el of root.querySelectorAll('button')) {
            const rect = el.getBoundingClientRect();
            if (!rect.width || !rect.height) continue;
            const target = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
            if (rect.left < -1 || rect.right > innerWidth + 1 || !el.contains(target) || el.scrollWidth > el.clientWidth + 2)
              problems.push(el.className);
          }
          return problems;
        });
        assert.deepEqual(issues, [], `Toolbar at ${width}px`);
      };
      if (width === 320) {
        await page.route('**/api/v1/bootstrap', route => route.abort(), { times: 1 });
        await page.goto('/?workspace=main');
        await page.locator('.error-overlay button').click();
      } else {
        await page.goto('/?workspace=main');
      }
      await config.ready(page);
      await checkBar();
      if (await button('New record').count()) {
        await button('New record').click();
        const menu = page.getByRole('menu', { name: 'New record' });
        await menu.waitFor();
        const rect = await menu.boundingBox();
        assert.ok(rect.y >= -1 && rect.y + rect.height <= height + 1, 'Menu must fit short screens');
        for (const key of ['', 'End', 'ArrowUp', 'Home']) {
          if (key) await page.keyboard.press(key);
          const visible = await menu.evaluate(root => {
            const focus = document.activeElement;
            if (!root.contains(focus)) return false;
            const item = focus.getBoundingClientRect();
            const bounds = root.getBoundingClientRect();
            return item.top >= bounds.top - 1 && item.bottom <= bounds.bottom + 1;
          });
          assert.ok(visible, `New record focus is hidden at ${width}px after ${key || 'opening'}`);
        }
        await page.keyboard.press('Escape');
        await menu.waitFor({ state: 'hidden' });
      }
      await button('Records and search').click();
      await shelf.locator('[data-search-input]').waitFor();
      if (phone) {
        const historyLength = await page.evaluate(() => history.length);
        const bounds = await shelf.boundingBox();
        const x = width / 2;
        await page.mouse.move(x, bounds.y + 10);
        await page.mouse.down();
        await page.mouse.move(x, bounds.y + bounds.height / 2, { steps: 10 });
        await page.mouse.up();
        await waitClosed();
        await button('Records and search').click();
        await shelf.locator('[data-search-input]').waitFor();
        assert.equal(await page.evaluate(() => history.length), historyLength, 'Dismissed panels must not stack in Back history');
        const reopened = await shelf.boundingBox();
        assert.ok(Math.abs(reopened.y - bounds.y) < 2, 'Drag offset persisted after reopening');
      } else if (overlay) {
        const [scrim, leftPane, rightPane] = await Promise.all([
          page.locator('.sb-scrim.is-open').boundingBox(),
          page.locator('.pager-viewport').boundingBox(),
          shelf.boundingBox()
        ]);
        assert.ok(scrim && scrim.width >= width - 2, `Modal side sheet scrim must cover viewport at ${width}px`);
        assert.ok(leftPane.width >= width - 40, `Main workspace must remain uncrushed behind tablet side sheet at ${width}px`);
        assert.ok(rightPane.x + rightPane.width >= width - 2, `Side sheet must dock to right edge at ${width}px`);
        assert.equal(await page.locator('.sb-resize-handle').isVisible(), false, `Resize handle must stay hidden on tablet overlay at ${width}px`);
      } else {
        const [handle, leftPane, rightPane] = await Promise.all([
          page.locator('.sb-resize-handle').boundingBox(),
          page.locator('.pager-viewport').boundingBox(),
          shelf.boundingBox()
        ]);
        const gapCenter = (leftPane.x + leftPane.width + rightPane.x) / 2;
        const handleCenter = handle.x + handle.width / 2;
        assert.ok(Math.abs(handleCenter - gapCenter) <= 1, `Resize handle must sit between panes at ${width}px`);
      }
      await button('Toggle filters').click();
      await shelf.getByRole('button', { name: 'Time scope' }).waitFor();
      await button('Close sidebar').click();
      await waitClosed();

      if (overlay) {
        await button('Records and search').click();
        await shelf.locator('[data-search-input]').waitFor();
        await page.goBack();
        await waitClosed();
        assert.equal(new URL(page.url()).origin, baseURL, 'Back should dismiss the open panel');
      }

      for (const label of ['Timeline', 'Columns', 'Main']) {
        const destination = width >= 1024 ? page.getByRole('tab', { name: label, exact: true }) : button(label);
        await destination.click();
        await page.waitForFunction(label => document.querySelector('.toolbar [role=tab][aria-selected=true]')?.textContent.trim() === label, label);
        await checkBar();
        if (label === 'Timeline') {
          await page.locator('.date-btn').click();
          await page.getByRole('dialog', { name: 'Jump to date' }).waitFor();
          await page.keyboard.press('Escape');
        }
      }
      assert.deepEqual(failures, [], 'Client errors');
      console.log(`PASS ${width}×${height} navigation, panels, and controls`);
    } finally { await context.close(); }
  }
} finally { await browser.close(); }
