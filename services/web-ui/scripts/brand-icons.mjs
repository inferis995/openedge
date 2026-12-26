#!/usr/bin/env node
// Draws from the mark in src/components/Logo.tsx the icons of the installable
// app, the favicon, the logo of the README and the pictures shown when a link
// to the app or to the site is shared. Run it by hand when the mark changes,
// or after new screenshots (the site's picture shows the dashboard): it needs
// Playwright, which is not a dependency of the app, and its results are in the
// repository.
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
const type = `<style>@font-face{font-family:Sofia;src:url(data:font/woff2;base64,${font});font-weight:1 1000}body{font-family:Sofia}</style>`;
const name = (size, colour) => `<div style="font-size:${size}px;font-weight:660;line-height:1;color:${colour}">OpenEdge</div>`;
await draw(join(PUBLIC, 'og.png'), 1200, 630, `${type}
<div style="width:1200px;height:630px;background:${GRAPHITE};display:flex;align-items:center;padding-left:120px;gap:48px">
${mark(190)}${name(128, '#f1f4f3')}</div>`);

const REPO = join(new URL('../../../', import.meta.url).pathname);
for (const [file, colour] of [['logo.png', '#1b2428'], ['logo-dark.png', '#f1f4f3']]) {
    await draw(join(REPO, 'docs/img', file), 720, 160, `${type}
<div style="width:720px;height:160px;display:flex;align-items:center;justify-content:center;gap:32px">${mark(128, colour)}${name(112, colour)}</div>`, true);
}
const dashboard = readFileSync(join(REPO, 'docs/img/screenshots/01-dashboard.webp')).toString('base64');
await draw(join(REPO, 'site/img/og-image.jpg'), 1200, 630, `${type}
<div style="position:relative;width:1200px;height:630px;overflow:hidden;background:${GRAPHITE};color:#f1f4f3">
<div style="position:absolute;left:64px;top:64px;display:flex;align-items:center;gap:20px">${mark(72)}${name(56, '#f1f4f3')}</div>
<div style="position:absolute;left:64px;top:196px;width:380px;font-size:46px;font-weight:600;line-height:1.12">Dal PLC alla direzione, lo stesso dato</div>
<div style="position:absolute;left:64px;bottom:64px;width:360px;font-size:25px;line-height:1.35;color:#b4bdc1">SCADA, storico, MES, energia e sicurezza OT. Open source.</div>
<img src="data:image/webp;base64,${dashboard}" style="position:absolute;left:480px;top:64px;width:1100px;border-radius:6px 0 0 0">
</div>`);
await browser.close();
