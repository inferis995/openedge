#!/usr/bin/env node
// Draws the icons of the installable app, the favicon and the picture shown
// when a link is shared from the mark in src/components/Logo.tsx. Run it by
// hand when the mark changes: it needs Playwright, which is not a dependency
// of the app, and its results are in the repository.
//
//   node scripts/brand-icons.mjs
import { createRequire } from 'node:module';
import { mkdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

const { chromium } = createRequire(import.meta.url)('playwright');
const PUBLIC = join(new URL('../', import.meta.url).pathname, 'public');
const ICONS = join(PUBLIC, 'icons');
mkdirSync(ICONS, { recursive: true });
const GRAPHITE = '#242e32';
const paths = [...readFileSync(new URL('../src/components/Logo.tsx', import.meta.url), 'utf8').matchAll(/<path d="[^"]+" \/>/g)].map((m) => m[0]).join('');
const mark = (size, colour = '#fff') =>
    `<svg width="${size}" height="${size}" viewBox="0 0 32 32" fill="none" stroke="${colour}" stroke-width="4.5">${paths}</svg>`;

const browser = await chromium.launch();
const page = await browser.newPage();
async function draw(file, w, h, body, transparent = false) {
    await page.setViewportSize({ width: w, height: h });
    await page.setContent(`<style>*{margin:0;box-sizing:border-box}body{width:${w}px;height:${h}px}</style>${body}`);
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: file, omitBackground: transparent });
}
// A plate with the mark on it. `radius` and `fill` are parts of the side.
const plate = (size, fill, radius) =>
    `<div style="width:${size}px;height:${size}px;border-radius:${size * radius}px;background:${GRAPHITE};display:grid;place-items:center">${mark(size * fill)}</div>`;

await draw(join(ICONS, 'favicon-32.png'), 32, 32, plate(32, 0.72, 0.16), true);
for (const s of [48, 72, 96, 128, 144, 152, 192, 256, 384, 512]) await draw(join(ICONS, `icon-${s}.png`), s, s, plate(s, 0.62, 0.16), true);
// iOS and Android cut the corners themselves; the maskable safe area is a circle of 80%.
await draw(join(ICONS, 'apple-touch-icon.png'), 180, 180, plate(180, 0.6, 0));
for (const s of [192, 512]) await draw(join(ICONS, `maskable-${s}.png`), s, s, plate(s, 0.5, 0));
// The status bar of Android keeps only the shape.
await draw(join(ICONS, 'badge-96.png'), 96, 96, `<div style="width:96px;height:96px;display:grid;place-items:center">${mark(84)}</div>`, true);

const font = readFileSync(new URL('../src/assets/fonts/sofia-sans-latin-wght-normal.woff2', import.meta.url)).toString('base64');
await draw(join(PUBLIC, 'og.png'), 1200, 630, `<style>@font-face{font-family:Sofia;src:url(data:font/woff2;base64,${font});font-weight:1 1000}</style>
<div style="width:1200px;height:630px;background:${GRAPHITE};color:#f1f4f3;font-family:Sofia;display:flex;align-items:center;padding-left:120px;gap:48px">
${mark(190)}<div style="font-size:128px;font-weight:660;line-height:1">OpenEdge</div></div>`);
await browser.close();
