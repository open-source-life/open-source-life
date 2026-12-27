# Screenshot capture for UI review

From the repository root, with Open Source Life running:

```sh
npm --prefix web ci
npm --prefix web exec -- playwright install chromium
npm --prefix web run capture:ui
```

Each run creates a new `screenshots/<timestamp>/` folder containing:

- Full-resolution PNGs organized by viewport and light/dark theme, named after the screen. `screen.png` preserves the viewport; `screen--full.png` captures the full document; `screen--panel-N-full.png` captures the full height of a nested panel at its original width.
- `index.html`: a searchable contact sheet linking to full-size images.
- `manifest.json`: every planned screen, captured URL, dimensions, status, errors, and scroll limits.
- `README.md`: coverage notes and instructions for reviewing.

The folder is gitignored. Captures contain the app's visible data; treat them as private if the app contains private information. Authentication state is never exported into the report.

Default sizes are desktop 1440×1000, laptop 1280×800, tablet 834×1194, mobile 390×844, and small mobile 360×800. All run in both themes. Each state starts in an isolated browser context. The Open Source Life preset discovers collections and samples existing items and source renderers. It includes Main, Timeline, Columns, all sidebar routes, editors, histories, calendar, zoom menu, and the focused question field when authenticated. Browser writes are blocked in this preset.

```sh
# Faster pass
npm --prefix web run capture:ui -- --viewports desktop,mobile --themes light

# Inspect the exact planned states (does not create output)
npm --prefix web run capture:ui -- --list

# Filter screens, use custom sizes, capture longer nested panels
npm --prefix web run capture:ui -- --only collection --viewports 1920x1080,390x844 --scroll-shots 12

# Another running URL / authenticated session
npm --prefix web run capture:ui -- --url https://example.com --config /absolute/path/app.capture.mjs --storage-state /private/auth.json
```

Paths passed as flags are relative to the command's working directory (`web/` when using `npm --prefix web run`). The default output is always the repository's `screenshots/` folder. `--out` must name a new folder, preventing accidental mixing with stale screenshots. `--jobs` controls concurrency (default 2; use 1 for a slow backend). Failed states retain diagnostic screenshots, the rest of the run continues, and the process exits with code 1. Warnings and partial scroll coverage are reported separately.

## Capture current source changes

The default URL comes from the installed app's `service-url`. It captures the installed UI. To capture unbuilt source changes, start Vite against the existing backend in a separate terminal:

```sh
OSL_API_TARGET="$(cat "$HOME/Library/Application Support/open-source-life/service-url")" npm --prefix web run dev
OSL_CAPTURE_OWNER=1 npm --prefix web run capture:ui -- --url http://127.0.0.1:5173
```

`OSL_CAPTURE_OWNER=1` explicitly reuses the local owner's browser cookie for a loopback development URL. Omit it to capture as a visitor. `OSL_CAPTURE_DATA_DIR` selects a different local service's data directory. For remote apps, supply a Playwright `--storage-state` file.

## Reuse for another app

Create `app.capture.mjs`:

```js
export default {
  baseURL: 'http://localhost:3000',
  ready: page => page.getByRole('navigation').waitFor(),
  screens: [
    { id: 'home', path: '/' },
    { id: 'settings', path: '/settings' },
    {
      id: 'profile-menu', path: '/',
      prepare: page => page.getByRole('button', { name: 'Profile' }).click(),
      ready: page => page.getByRole('menu').waitFor()
    },
    { id: 'activity', path: '/activity', scroll: ['.activity-scroll-panel'] }
  ]
};
```

Run with `--config /absolute/path/app.capture.mjs`. A screen has a unique `id`, `path`, optional `prepare(page, { viewport, theme })`, `ready(page)`, and `scroll` selectors. Hooks use ordinary Playwright APIs.

Optional config hooks: `setup(context, { baseURL, note })` runs once for authentication/discovery; `screens` can be an async function with the same arguments returning the list; `beforeContext(context, { baseURL, viewport, theme })` runs before every isolated state. Set `timeout`, `settleTimeout`, `settleMs`, `locale`, or `timezoneId` if necessary. No Open Source Life hooks are used with a custom config.

## Coverage limits

The runner always saves viewport and full-document images. Nested panels also get full-height images by temporarily expanding the panel without changing its width, plus overlapping viewport frames up to `--scroll-shots` (default 4). The Open Source Life preset suppresses live invalidation events during each still capture while initial reads use real app data.

Verify the tool itself with `node --test web/scripts/capture-ui.test.mjs` from the repository root.
