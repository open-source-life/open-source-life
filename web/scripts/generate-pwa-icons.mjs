import { mkdir, writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright';

// Algorithmic responsive PWA icon generator: Euclid Orbits (Reuleaux 3-section pyramid).
// 100% circular arcs from Euclid Prop. 1 centers A, B, C; concentric orbit gaps centered at apex A (gap/R = 10/74).
// Produces purpose-tuned variants:
//   - apple-touch-icon.png (180x180, full-bleed; iOS applies its own squircle mask)
//   - icon-192.png / icon-512.png (purpose: "any", rounded app tile)
//   - icon-maskable-512.png (purpose: "maskable", full-bleed inside 80% safe circle)
//   - icon-monochrome-512.png (purpose: "monochrome", bare mark inside 80% safe circle)
//   - ../../site/avatar-1024.png (1024x1024 full-bleed profile/avatar PNG)

const SQRT3 = Math.sqrt(3);
const GAP_RATIO = 10 / 74;

function euclidOrbitsPath(cx, cy, R) {
  const f = (n) => Number(n.toFixed(2)).toString();
  const hTri = (R * SQRT3) / 2;
  const yA = cy - R / 2;
  const A = [cx, yA];
  const B = [cx + R / 2, yA + hTri];
  const C = [cx - R / 2, yA + hTri];

  function intersectRightFlank(r) {
    const dx = A[0] - C[0];
    const dy = A[1] - C[1];
    const d = Math.hypot(dx, dy);
    const a = (R * R - r * r + d * d) / (2 * d);
    const h = Math.sqrt(Math.max(0, R * R - a * a));
    const mx = C[0] + (a * dx) / d;
    const my = C[1] + (a * dy) / d;
    const p1 = [mx + (h * -dy) / d, my + (h * dx) / d];
    const p2 = [mx - (h * -dy) / d, my - (h * dx) / d];
    return p1[0] >= p2[0] ? p1 : p2;
  }

  const mirrorX = (p) => [2 * cx - p[0], p[1]];
  const gap = R * GAP_RATIO;
  const band = (R - 2 * gap) / 3;
  const r1 = band;
  const r2 = band + gap;
  const r3 = 2 * band + gap;
  const r4 = 2 * band + 2 * gap;

  const p1R = intersectRightFlank(r1), p1L = mirrorX(p1R);
  const p2R = intersectRightFlank(r2), p2L = mirrorX(p2R);
  const p3R = intersectRightFlank(r3), p3L = mirrorX(p3R);
  const p4R = intersectRightFlank(r4), p4L = mirrorX(p4R);

  const arc = (rx, sweep, p) => `A${f(rx)} ${f(rx)} 0 0 ${sweep} ${f(p[0])} ${f(p[1])}`;
  const M = (p) => `M${f(p[0])} ${f(p[1])}`;

  const d1 = M(A) + arc(R, 1, p1R) + arc(r1, 1, p1L) + arc(R, 1, A) + 'Z';
  const d2 = M(p2L) + arc(r2, 0, p2R) + arc(R, 1, p3R) + arc(r3, 1, p3L) + arc(R, 1, p2L) + 'Z';
  const d3 = M(p4L) + arc(r4, 0, p4R) + arc(R, 1, B) + arc(R, 1, C) + arc(R, 1, p4L) + 'Z';
  return d1 + d2 + d3;
}

function buildIconSvg(kind) {
  const mark = euclidOrbitsPath(256, 256, 304);
  if (kind === 'monochrome') {
    return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
      <path fill="#000000" d="${mark}"/>
    </svg>`;
  }
  if (kind === 'fullbleed') {
    return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
      <rect width="512" height="512" fill="#0056d2"/>
      <path fill="#ffffff" d="${mark}"/>
    </svg>`;
  }
  // Rounded tile for purpose: "any" (desktop / browser app lists)
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512">
    <rect x="16" y="16" width="480" height="480" rx="108" fill="#0056d2"/>
    <path fill="#ffffff" d="${mark}"/>
  </svg>`;
}

const directory = new URL('../static/icons/', import.meta.url);
const siteDirectory = new URL('../../site/', import.meta.url);
await mkdir(directory, { recursive: true });
await mkdir(siteDirectory, { recursive: true });
const browser = await chromium
  .launch({ channel: 'chromium' })
  .catch(() => chromium.launch())
  .catch(() => chromium.launch({ channel: 'chrome' }));
try {
  const page = await browser.newPage({ deviceScaleFactor: 1 });
  const targets = [
    [180, new URL('apple-touch-icon.png', directory), 'fullbleed'],
    [192, new URL('icon-192.png', directory), 'rounded'],
    [512, new URL('icon-512.png', directory), 'rounded'],
    [512, new URL('icon-maskable-512.png', directory), 'fullbleed'],
    [512, new URL('icon-monochrome-512.png', directory), 'monochrome'],
    [1024, new URL('avatar-1024.png', siteDirectory), 'fullbleed']
  ];
  for (const [size, outUrl, kind] of targets) {
    const svg = buildIconSvg(kind);
    const dataUrl = await page.evaluate(
      async ({ svgText, px }) => {
        const img = new Image();
        img.src = `data:image/svg+xml;charset=utf-8,${encodeURIComponent(svgText)}`;
        await img.decode();
        const canvas = document.createElement('canvas');
        canvas.width = px;
        canvas.height = px;
        const ctx = canvas.getContext('2d');
        ctx.drawImage(img, 0, 0, px, px);
        return canvas.toDataURL('image/png');
      },
      { svgText: svg, px: size }
    );
    const base64 = dataUrl.slice('data:image/png;base64,'.length);
    await writeFile(fileURLToPath(outUrl), Buffer.from(base64, 'base64'));
  }
} finally {
  await browser.close();
}
