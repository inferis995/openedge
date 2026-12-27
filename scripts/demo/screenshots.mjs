// The pictures of the README, of the documentation and of the landing page,
// taken again from the demo plant (see README.md in this folder).
//
//   node scripts/demo/screenshots.mjs [--url http://localhost:3000] [--only 02,16]
//
// Needs Playwright with its Chromium (npm i -g playwright && npx playwright install
// chromium) and the demo plant with live values running (seed -live 30m).
// Everything else, resizing and WebP included, is done by the browser.
import { execFileSync } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const { chromium } = createRequire(import.meta.url)('playwright')
const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const arg = (name, fallback) => { const i = process.argv.indexOf(`--${name}`); return i < 0 ? fallback : process.argv[i + 1] }
const url = arg('url', 'http://localhost:3000')
const only = arg('only', '')?.split(',').filter(Boolean)
const user = arg('user', process.env.DEMO_USER || 'demo')
const password = arg('password', process.env.DEMO_PASSWORD || 'Demo-Plant-2026!')

const DESKTOP = { width: 1440, height: 900 }
const TABLET = { width: 1180, height: 820 }
const PHONE = { width: 390, height: 844 }
// name, route, and what differs from a light desktop. `site`: also on the landing page.
const SHOTS = [
  { name: '01-dashboard', path: '/', site: true },
  { name: '02-synoptic', path: '/synoptics/1', site: true },
  { name: '03-alarms', path: '/alarms', site: true },
  { name: '04-trend', path: '/trend', site: true, pens: ['Portata latte', 'Livello silo latte crudo', 'Potenza attiva generale'] },
  { name: '05-production-orders', path: '/production-orders', site: true },
  { name: '06-scheduling', path: '/scheduling', site: true },
  { name: '07-operator-panel', path: '/operator-panel', view: TABLET, touch: true, site: true, machine: 'Confezionatrice' },
  { name: '08-batch-recipe', path: '/batch-recipes/1', site: true },
  { name: '09-quality', path: '/quality/dashboard', site: true },
  { name: '10-energy', path: '/energy', site: true },
  { name: '11-hvac-fdd', path: '/fdd', site: true },
  { name: '12-ot-assessment', path: '/assessments/1', site: true },
  { name: '13-ot-zones', path: '/ot/zones' },
  { name: '14-modules', path: '/settings/modules' },
  { name: '15-dashboard-dark', path: '/', theme: 'dark' },
  { name: '16-synoptic-dark', path: '/synoptics/1', theme: 'dark', site: true },
  { name: '17-scheduling-dark', path: '/scheduling', theme: 'dark' },
  { name: '18-mobile', path: '/', view: PHONE, touch: true, mobile: true, site: true },
  { name: '19-oee-live', path: '/tv/oee', site: true },
]

const browser = await chromium.launch()
const press = await (await browser.newContext()).newPage()
/** PNG in, WebP out, `width` wide. */
async function save(png, file, width, quality) {
  const data = await press.evaluate(async ({ src, width, quality }) => {
    const img = new Image()
    img.src = src
    await img.decode()
    const c = document.createElement('canvas')
    c.width = width
    c.height = Math.round((img.naturalHeight * width) / img.naturalWidth)
    const g = c.getContext('2d')
    g.imageSmoothingQuality = 'high'
    g.drawImage(img, 0, 0, c.width, c.height)
    return c.toDataURL('image/webp', quality)
  }, { src: `data:image/png;base64,${png.toString('base64')}`, width, quality })
  const path = resolve(root, file)
  mkdirSync(dirname(path), { recursive: true })
  writeFileSync(path, Buffer.from(data.split(',')[1], 'base64'))
}

const login = await fetch(`${url}/api/auth/login`, {
  method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ username: user, password }),
})
if (!login.ok) throw new Error(`sign-in as ${user}: ${login.status}`)
const auth = await login.json()

/** The id of the machine of this name, for the operator panel. */
async function machineOf(name) {
  const machines = await (await fetch(`${url}/api/scheduling/resources`, { headers: { authorization: `Bearer ${auth.token}` } })).json()
  const found = machines.find((m) => m.name === name)
  if (!found) throw new Error(`operator panel: no machine ${name}`)
  return found.asset_id ?? found.id
}

/** The trend's address for the tags of these names. */
async function trendOf(names) {
  const tags = await (await fetch(`${url}/api/tags?limit=500`, { headers: { authorization: `Bearer ${auth.token}` } })).json()
  const pens = names.map((name) => tags.find((t) => t.alias === name)?.id).filter(Boolean)
  if (pens.length < names.length) throw new Error(`trend: not every tag of ${names.join(', ')} exists`)
  return `?pens=${pens.join(',')}&range=24h`
}

async function shoot(shot, lang) {
  const context = await browser.newContext({
    viewport: shot.view ?? DESKTOP, deviceScaleFactor: 2, hasTouch: !!shot.touch, isMobile: !!shot.mobile,
    locale: lang === 'it' ? 'it-IT' : 'en-GB', timezoneId: 'Europe/Rome', reducedMotion: 'reduce', serviceWorkers: 'block',
  })
  await context.addInitScript(({ auth, theme, lang }) => {
    localStorage.setItem('auth-storage', JSON.stringify({ state: { token: auth.token, user: auth.user }, version: 0 }))
    localStorage.setItem('theme-storage', JSON.stringify({ state: { theme, mode: theme }, version: 1 }))
    localStorage.setItem('openedge_cookie_consent', 'accepted')
    localStorage.setItem('i18nextLng', lang)
    localStorage.setItem('navigation-storage', JSON.stringify({ state: { selectedOrgId: auth.user.org_id, selectedSiteId: null, selectedAreaId: null }, version: 0 }))
  }, { auth, theme: shot.theme ?? 'light', lang })
  if (shot.machine) await context.addInitScript((id) => localStorage.setItem('openedge.operator-panel.machine', id), String(await machineOf(shot.machine)))
  const page = await context.newPage()
  await page.goto(url + shot.path + (shot.pens ? await trendOf(shot.pens) : ''))
  await page.waitForLoadState('networkidle').catch(() => {})
  await page.waitForTimeout(4000) // live values, charts
  const png = await page.screenshot()
  await context.close()
  return png
}

for (const shot of SHOTS) {
  if (only?.length && !only.some((o) => shot.name.startsWith(o))) continue
  const phone = shot.view === PHONE
  const it = await shoot(shot, 'it')
  await save(it, `docs/img/screenshots/${shot.name}.webp`, phone ? 780 : (shot.view ?? DESKTOP).width * 2, 0.8)
  if (shot.site) {
    for (const [dir, png] of [['site/img', it], ['site/img/en', await shoot(shot, 'en')]]) {
      await save(png, `${dir}/${shot.name}.webp`, phone ? 600 : 1600, 0.78)
      await save(png, `${dir}/${shot.name}-${phone ? 400 : 800}.webp`, phone ? 400 : 800, 0.74)
    }
  }
  console.log(shot.name)
}
await browser.close()
// The landing's links carry the hash of each picture: a browser then never shows an old one.
execFileSync('bash', [resolve(root, 'scripts/site/version-assets.sh')], { stdio: 'inherit' })
