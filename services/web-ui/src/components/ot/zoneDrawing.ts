// How the zone drawing is laid out: the Purdue level of a zone, the rows by
// level, and the lines of conduits and flows, drawn at right angles around the
// boxes as on a network drawing. Pure functions, tested on their own.
import type { DiagramAsset, Layout } from '@/api/otAssets';
import { boxSize, link } from '@/lib/otAssets';

// ---- levels ------------------------------------------------------------------

/** Purdue levels from the top of the drawing down; `none` when no asset tells. */
export const LEVELS = ['4', '3.5', '3', '2', '1', '0', 'none'] as const;
export type Level = typeof LEVELS[number];

// Network gear, UPS and cameras sit at any level: they do not vote.
const ROLE_LEVEL: Record<string, Level> = {
    sensor: '0', meter: '0',
    plc: '1', rtu: '1', ied: '1', drive: '1', robot: '1', safety_controller: '1', controller: '1',
    hmi: '2', engineering_workstation: '2', workstation: '2',
    scada_server: '3', historian: '3', server: '3',
    printer: '4',
};

/**
 * The level a zone sits at, read from what it holds: the level most of its
 * assets work at, the lower one when they tie. A DMZ is one by name, or
 * because a firewall is all there is to tell.
 */
export function zoneLevel(name: string, assets: Pick<DiagramAsset, 'role'>[]): Level {
    if (/\bdmz\b/i.test(name)) return '3.5';
    const votes = new Map<Level, number>();
    for (const a of assets) {
        const l = ROLE_LEVEL[a.role];
        if (l) votes.set(l, (votes.get(l) ?? 0) + 1);
    }
    let best: Level = 'none';
    for (const l of LEVELS) {
        const n = votes.get(l) ?? 0;
        if (n > 0 && n >= (votes.get(best) ?? 0)) best = l;
    }
    return best === 'none' && assets.some((a) => a.role === 'firewall') ? '3.5' : best;
}

const COL_GAP = 96;
const ROW_GAP = 84;

/** A row of zones per level, the highest on top, each row centred on the widest. */
export function levelLayout(zones: { id: number; assets: number; level: Level }[], maxWidth = 940): Record<number, Layout> {
    const rows: { id: number; w: number; h: number }[][] = [];
    for (const l of LEVELS) {
        let row: { id: number; w: number; h: number }[] = [];
        let w = 0;
        for (const z of zones.filter((x) => x.level === l)) {
            const size = boxSize(z.assets);
            if (row.length > 0 && w + size.w > maxWidth) {
                rows.push(row);
                row = [];
                w = 0;
            }
            row.push({ id: z.id, ...size });
            w += size.w + COL_GAP;
        }
        if (row.length > 0) rows.push(row);
    }
    const width = (r: { w: number }[]) => r.reduce((s, x) => s + x.w + COL_GAP, -COL_GAP);
    const widest = Math.max(0, ...rows.map(width));
    const out: Record<number, Layout> = {};
    let y = 0;
    for (const r of rows) {
        let x = Math.round((widest - width(r)) / 2);
        for (const b of r) {
            out[b.id] = { x, y, w: b.w, h: b.h };
            x += b.w + COL_GAP;
        }
        y += Math.max(...r.map((b) => b.h)) + ROW_GAP;
    }
    return out;
}

export interface Band { level: Level; top: number; bottom: number }

/**
 * The strips of the levels behind the boxes. Only when the boxes keep to
 * them: a drawing arranged by hand in another way has no strips to show.
 */
export function levelBands(boxes: Record<number, Layout>, levels: Record<number, Level>): Band[] {
    const bands: Band[] = [];
    for (const level of LEVELS) {
        const own = Object.entries(boxes).filter(([id]) => levels[Number(id)] === level).map(([, b]) => b);
        if (own.length === 0) continue;
        bands.push({ level, top: Math.min(...own.map((b) => b.y)), bottom: Math.max(...own.map((b) => b.y + b.h)) });
    }
    for (let i = 1; i < bands.length; i++) if (bands[i].top < bands[i - 1].bottom) return [];
    return bands;
}

// ---- lines -------------------------------------------------------------------

export interface Pt { x: number; y: number }
/** `short`: what to write where the label has no room but over a box. */
export interface LinkSpec { key: string; a: number; b: number; label: string; short?: string }
export interface Route { key: string; points: Pt[]; text: string; label: { x: number; y: number; anchor: 'start' | 'middle' | 'end' }; labelBox: Layout }

type Side = 'top' | 'bottom' | 'left' | 'right';
const LANES = [0, 12, -12, 24, -24];
const OUT = 16;

/** The width a 12px label takes, near enough to keep it off the boxes. */
export const textWidth = (s: string, size = 12) => s.length * size * 0.52;

const hits = (a: Layout, b: Layout) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
const segBox = (p: Pt, q: Pt): Layout => ({ x: Math.min(p.x, q.x), y: Math.min(p.y, q.y), w: Math.abs(p.x - q.x) || 0.1, h: Math.abs(p.y - q.y) || 0.1 });
const grow = (b: Layout, by: number): Layout => ({ x: b.x - by, y: b.y - by, w: b.w + 2 * by, h: b.h + 2 * by });

/** Which sides a line leaves from; null when the boxes overlap. */
function sides(a: Layout, b: Layout, others: Layout[]): [Side, Side] | null {
    if (b.y >= a.y + a.h + OUT) return ['bottom', 'top'];
    if (a.y >= b.y + b.h + OUT) return ['top', 'bottom'];
    const [l, r] = a.x <= b.x ? [a, b] : [b, a];
    if (r.x < l.x + l.w + OUT) return null;
    const between = { x: l.x + l.w, y: Math.max(l.y, r.y), w: r.x - l.x - l.w, h: Math.max(1, Math.min(l.y + l.h, r.y + r.h) - Math.max(l.y, r.y)) };
    // Something stands between them: under the row, not through it.
    if (others.some((o) => hits(o, between))) return ['bottom', 'bottom'];
    return a.x <= b.x ? ['right', 'left'] : ['left', 'right'];
}

const flat = (pts: Pt[]) => pts.filter((p, i) => i === 0 || i === pts.length - 1
    || !((pts[i - 1].x === p.x && p.x === pts[i + 1].x) || (pts[i - 1].y === p.y && p.y === pts[i + 1].y)));

function paths(p: Pt, q: Pt, sa: Side, sb: Side, boxes: Layout[]): Pt[][] {
    if (sa === 'left' || sa === 'right') {
        const mid = (p.x + q.x) / 2;
        return LANES.map((d) => [p, { x: mid + d, y: p.y }, { x: mid + d, y: q.y }, q]);
    }
    if (sa === sb) {
        const low = Math.max(p.y, q.y);
        return [24, 36, 48, 60].map((d) => [p, { x: p.x, y: low + d }, { x: q.x, y: low + d }, q]);
    }
    const down = sa === 'bottom' ? 1 : -1;
    const mid = (p.y + q.y) / 2;
    const out: Pt[][] = LANES.map((d) => [p, { x: p.x, y: mid + d }, { x: q.x, y: mid + d }, q]);
    // Past the rows in between: down a corridor beside their boxes.
    for (const d of [18, 30, 42]) {
        for (const x of boxes.flatMap((b) => [b.x - d, b.x + b.w + d])) {
            const y1 = p.y + down * d;
            const y2 = q.y - down * d;
            out.push([p, { x: p.x, y: y1 }, { x, y: y1 }, { x, y: y2 }, { x: q.x, y: y2 }, q]);
        }
    }
    return out;
}

function cost(pts: Pt[], boxes: Layout[], drawn: [Pt, Pt][]): number {
    let c = (pts.length - 2) * 30;
    for (let i = 1; i < pts.length; i++) {
        const p = pts[i - 1];
        const q = pts[i];
        c += Math.abs(p.x - q.x) + Math.abs(p.y - q.y);
        const s = segBox(p, q);
        // Its own two boxes too: a line only touches their border.
        for (const b of boxes) if (hits(grow(b, -1), s)) c += 5000;
        for (const [r, t] of drawn) {
            const o = segBox(r, t);
            if (!hits(grow(s, 4), o)) continue;
            c += (p.x === q.x) === (r.x === t.x) ? 600 : 25;
        }
    }
    return c;
}

function placeLabel(pts: Pt[], text: string, boxes: Layout[], taken: Layout[], drawn: [Pt, Pt][]): Pick<Route, 'label' | 'labelBox'> & { free: boolean } {
    const w = textWidth(text);
    let best: Pick<Route, 'label' | 'labelBox'> | null = null;
    let bestCost = Infinity;
    for (let i = 1; i < pts.length; i++) {
        const p = pts[i - 1];
        const q = pts[i];
        const len = Math.abs(p.x - q.x) + Math.abs(p.y - q.y);
        for (const f of [0.5, 0.3, 0.7]) {
            const x = p.x + (q.x - p.x) * f;
            const y = p.y + (q.y - p.y) * f;
            const spots = p.y === q.y
                ? [{ x, y: y - 6, anchor: 'middle' as const }, { x, y: y + 15, anchor: 'middle' as const }]
                : [{ x: x + 10, y: y + 4, anchor: 'start' as const }, { x: x - 10, y: y + 4, anchor: 'end' as const }];
            for (const [k, s] of spots.entries()) {
                const box = { x: s.anchor === 'middle' ? s.x - w / 2 : s.anchor === 'end' ? s.x - w : s.x, y: s.y - 11, w, h: 14 };
                let c = k * 3 + Math.abs(f - 0.5) * 10 - Math.min(len, 200) / 10;
                if (p.y === q.y && w > len) c += 40;
                for (const b of boxes) if (hits(b, box)) c += 1000;
                for (const b of taken) if (hits(b, box)) c += 500;
                for (const [m, n] of drawn) if (hits(box, segBox(m, n))) c += 80;
                if (c < bestCost) {
                    bestCost = c;
                    best = { label: s, labelBox: box };
                }
            }
        }
    }
    return { ...(best ?? { label: { x: pts[0].x, y: pts[0].y, anchor: 'start' }, labelBox: { x: pts[0].x, y: pts[0].y, w, h: 14 } }), free: bestCost < 1000 };
}

/** The lines between the boxes: each side shares its links out evenly, and each line takes the free way round. */
export function routes(boxes: Record<number, Layout>, links: LinkSpec[]): Route[] {
    const all = Object.values(boxes);
    const ends = links.filter((l) => boxes[l.a] && boxes[l.b]).map((l) => ({
        ...l, sides: sides(boxes[l.a], boxes[l.b], Object.entries(boxes).filter(([id]) => Number(id) !== l.a && Number(id) !== l.b).map(([, b]) => b)),
    }));
    const port = new Map<string, Pt>();
    const count = new Map<string, number>();
    const across = (s: Side) => s === 'top' || s === 'bottom';
    for (const [id, b] of Object.entries(boxes)) {
        for (const side of ['top', 'bottom', 'left', 'right'] as const) {
            const here = ends.flatMap((l) => (l.sides ? [
                ...(String(l.a) === id && l.sides[0] === side ? [{ k: `${l.key}/a`, o: boxes[l.b] }] : []),
                ...(String(l.b) === id && l.sides[1] === side ? [{ k: `${l.key}/b`, o: boxes[l.a] }] : []),
            ] : [])).sort((p, q) => (across(side) ? p.o.x + p.o.w / 2 - q.o.x - q.o.w / 2 : p.o.y + p.o.h / 2 - q.o.y - q.o.h / 2) || p.k.localeCompare(q.k));
            here.forEach((e, i) => {
                const f = (i + 1) / (here.length + 1);
                count.set(e.k, here.length);
                port.set(e.k, across(side)
                    ? { x: Math.round(b.x + b.w * f), y: side === 'top' ? b.y : b.y + b.h }
                    : { x: side === 'left' ? b.x : b.x + b.w, y: Math.round(b.y + b.h * f) });
            });
        }
    }
    const drawn: [Pt, Pt][] = [];
    const ways: { key: string; label: string; short: string; points: Pt[] }[] = [];
    for (const l of ends) {
        const a = boxes[l.a];
        const b = boxes[l.b];
        let pts: Pt[];
        if (!l.sides) {
            const s = link(a, b);
            pts = [{ x: s.x1, y: s.y1 }, { x: s.x2, y: s.y2 }];
        } else {
            const p = { ...(port.get(`${l.key}/a`) as Pt) };
            const q = { ...(port.get(`${l.key}/b`) as Pt) };
            straighten(p, q, a, b, l.sides, count.get(`${l.key}/a`) === 1, count.get(`${l.key}/b`) === 1);
            const costs = paths(p, q, l.sides[0], l.sides[1], all).map(flat).map((w) => ({ w, c: cost(w, all, drawn) }));
            pts = costs.reduce((m, x) => (x.c < m.c ? x : m)).w;
        }
        for (let i = 1; i < pts.length; i++) drawn.push([pts[i - 1], pts[i]]);
        ways.push({ key: l.key, label: l.label, short: l.short ?? '', points: pts });
    }
    // The labels last, when it is known where every line goes.
    const taken: Layout[] = [];
    return ways.map(({ key, label, short, points }) => {
        let text = label;
        let at = placeLabel(points, text, all, taken, drawn);
        if (!at.free) {
            text = short;
            at = placeLabel(points, text, all, taken, drawn);
        }
        if (text) taken.push(at.labelBox);
        return { key, points, text, label: at.label, labelBox: at.labelBox };
    });
}

/** Two boxes that face each other are joined by a straight line where the ends are free to slide. */
function straighten(p: Pt, q: Pt, a: Layout, b: Layout, s: [Side, Side], freeA: boolean, freeB: boolean) {
    if (s[0] === s[1] || (!freeA && !freeB)) return;
    const [k, size] = s[0] === 'top' || s[0] === 'bottom' ? (['x', 'w'] as const) : (['y', 'h'] as const);
    const from = Math.max(a[k], b[k]) + 12;
    const to = Math.min(a[k] + a[size], b[k] + b[size]) - 12;
    if (to < from) return;
    const at = freeA && freeB ? Math.round((from + to) / 2) : freeA ? q[k] : p[k];
    if (at < from || at > to) return;
    p[k] = at;
    q[k] = at;
}

/** The points as an SVG path, the corners just rounded. */
export function pathOf(pts: Pt[], r = 5): string {
    let d = `M${pts[0].x},${pts[0].y}`;
    for (let i = 1; i < pts.length - 1; i++) {
        const [a, b, c] = [pts[i - 1], pts[i], pts[i + 1]];
        const cut = (from: Pt) => {
            const len = Math.hypot(from.x - b.x, from.y - b.y) || 1;
            const k = Math.min(r, len / 2) / len;
            return `${b.x + (from.x - b.x) * k},${b.y + (from.y - b.y) * k}`;
        };
        d += ` L${cut(a)} Q${b.x},${b.y} ${cut(c)}`;
    }
    const last = pts[pts.length - 1];
    return `${d} L${last.x},${last.y}`;
}

// ---- figures -------------------------------------------------------------------

/** Text cut to the room it has, in pixels. */
export function fitText(s: string, room: number, size = 12): string {
    const n = Math.floor(room / (size * 0.47));
    return s.length <= n ? s : `${s.slice(0, Math.max(1, n - 1)).trimEnd()}…`;
}

