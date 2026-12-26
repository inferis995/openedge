#!/usr/bin/env node
// Keeps the interface one interface: finds what docs/development/UI.md says a
// page must not write by hand. Runs in `npm run lint`; with file names as
// arguments it checks only those.
//
// A line that has a reason to break a rule says it: `design-ok: why`, in a
// comment on the line or on the one above.
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';

const ROOT = new URL('../', import.meta.url).pathname;
const SRC = join(ROOT, 'src');

// Where a colour is data and not style: what people pick for a synoptic or a
// pen, drawn as they picked it.
const COLOUR_IS_DATA = [
    'components/synoptics/', 'pages/SynopticEditorPage.tsx', 'types/', 'lib/color.ts', 'hooks/useChartTheme.ts',
    'hooks/useOrgTheme.ts', 'components/icons/', 'components/historian/PenPanel.tsx',
];
// Trend and history are being written again from scratch: their pages come with
// that work, which empties this list. Named on the command line they are checked.
const PENDING = ['components/trend/', 'components/historian/', 'pages/TrendPage.tsx', 'lib/trendView.ts'];
const PALETTE = 'slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose';

const RULES = [
    { id: 'palette', re: new RegExp(`\\b(?:bg|text|border(?:-[lrtbxy])?|ring|fill|stroke|from|to|via|divide|accent|outline|shadow|decoration)-(?:${PALETTE})-\\d+`),
        say: 'a raw Tailwind colour: use the tokens (status-*, signal-*, primary, muted, chart-*)' },
    { id: 'hex', re: /['"`(:\s]#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})\b/, skip: COLOUR_IS_DATA,
        say: 'a colour written by hand: use a token, or useChartTheme() on a canvas' },
    { id: 'dark', re: /['"`\s]dark:[a-z[]/, say: 'dark: is not needed, the tokens change with the theme' },
    { id: 'caps', re: /['"`\s](?:uppercase|tracking-(?:wide|wider|widest))\b/, say: 'no capitals and no spaced letters for labels' },
    { id: 'weight', re: /\bfont-(?:black|extrabold|bold|light|thin)\b/, say: 'weights are font-medium and font-semibold' },
    { id: 'tiny', re: /\btext-\[(?:[0-9]|1[0-2])px\]|\btext-\[0\.[0-6]\d*rem\]/, say: 'nothing smaller than text-xs (13px)' },
    { id: 'effect', re: /\b(?:bg-gradient-to|bg-linear|bg-radial|backdrop-blur|animate-bounce|animate-ping|drop-shadow)/, say: 'no gradients, blurs or decorative motion' },
    { id: 'icons', re: /from ['"]lucide-react['"]/, say: "icons come from '@/components/icons'" },
    { id: 'icon-size', re: /\bsize=\{(?:[1-9]|1[0-5])\}/, skip: ['components/synoptics/'], say: 'icons are drawn for 16, 20, 24 or 32 pixels' },
    { id: 'select', re: /<select[\s>]/, skip: ['components/ui/'], say: 'use NativeSelect (components/ui/native-select) or Select' },
    { id: 'table', re: /<table[\s>]/, skip: ['components/ui/'], say: 'use Table (components/ui/table): on a phone it becomes cards' },
    { id: 'glyph', re: /[✓✔✗✘✕✖●○◉◦■□▪▫▲△▼▽◆◇►▶◀★☆⚠⏱⏰⚡✨🔔🔒🔑🚀📈📉📊📍🏭🎉👋💡🟢🟡🔴⚪🔵➕➜➔]/u, skip: ['components/synoptics/'], say: 'a drawing typed as a letter: use an icon or a StatusBadge' },
    { id: 'middot', re: / · /, say: 'facts chained with a middle dot: a comma, two lines or two columns' },
];

function* walk(dir) {
    for (const name of readdirSync(dir)) {
        const p = join(dir, name);
        if (statSync(p).isDirectory()) yield* walk(p);
        else if (/\.tsx?$/.test(name) && !/\.(?:test|spec|d)\.tsx?$/.test(name)) yield p;
    }
}

const args = process.argv.slice(2);
const files = args.length ? args.map((a) => (a.startsWith('/') ? a : join(process.cwd(), a))) : [...walk(SRC)];
let found = 0;
for (const file of files) {
    const name = relative(SRC, file).split(sep).join('/');
    if (name.startsWith('test/')) continue;
    if (!args.length && PENDING.some((p) => name.startsWith(p))) continue;
    const lines = readFileSync(file, 'utf8').split('\n');
    let comment = false;
    lines.forEach((line, i) => {
        // A comment is not style.
        if (comment) { comment = !line.includes('*/'); return; }
        if (/^\s*(?:\/\/|\{?\/\*)/.test(line)) { comment = !line.trim().startsWith('//') && !line.includes('*/'); return; }
        const code = line.replace(/\s\/\/ .*$/, '');
        if (/design-ok:/.test(line) || (i > 0 && /design-ok:/.test(lines[i - 1]))) return;
        for (const r of RULES) {
            if (r.skip?.some((s) => name.startsWith(s))) continue;
            const m = code.match(r.re);
            if (!m) continue;
            found++;
            console.log(`src/${name}:${i + 1}  ${r.id}  ${m[0].trim()}  (${r.say})`);
        }
    });
}
if (found) {
    console.error(`\n${found} place${found === 1 ? '' : 's'} to put right. The rules and the pieces to use: docs/development/UI.md`);
    process.exit(1);
}
