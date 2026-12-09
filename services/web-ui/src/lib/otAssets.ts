// Pure helpers of the OT asset inventory pages (docs/modules/OT_ASSETS.md): tones,
// the zone diagram's layout and geometry, conduit rules as text, the SVG
// and PNG export of the diagram.
import type { Conduit, Diagram, DiagramAsset, Layout, Rule, Zone } from '@/api/otAssets';
import type { StatusTone } from '@/lib/status';

export const ROLES = ['plc', 'hmi', 'rtu', 'ied', 'scada_server', 'historian', 'engineering_workstation', 'gateway', 'switch', 'router', 'firewall',
    'wireless', 'drive', 'robot', 'safety_controller', 'controller', 'sensor', 'meter', 'ups', 'server', 'workstation', 'printer', 'camera', 'other',
    'unknown'] as const;

export const SOURCES = ['manual', 'identify', 'csv', 'openedge', 'zeek_identity', 'zeek'] as const;

/** The tone of an exposure score (0–100). */
export function exposureTone(x: number): StatusTone {
    if (x >= 70) return 'critical';
    if (x >= 40) return 'warning';
    if (x > 0) return 'info';
    return 'neutral';
}

/** The tone of a CVSS severity band. */
export function severityTone(s: string): StatusTone {
    switch (s) {
        case 'critical': return 'critical';
        case 'high': return 'critical';
        case 'medium': return 'warning';
        case 'low': return 'info';
    }
    return 'neutral';
}

/** The tone of a match's confidence. */
export function confidenceTone(c: number): StatusTone {
    if (c >= 80) return 'good';
    if (c >= 55) return 'info';
    return 'warning';
}

/** A conduit rule as people write it: "s7comm 102/tcp", "https", "any". */
export function ruleText(r: Rule): string {
    const parts: string[] = [];
    if (r.service) parts.push(r.service);
    if (r.port) parts.push(`${r.port}/${r.transport || 'tcp+udp'}`);
    else if (r.transport) parts.push(r.transport);
    return parts.join(' ') || '*';
}

/** Reads "s7comm:102/tcp", "https", "502", ":161/udp", "modbus 502/tcp". */
export function parseRule(s: string): Rule | null {
    const t = s.trim().toLowerCase();
    if (!t) return null;
    const m = t.match(/^([a-z][\w.+-]*)?\s*[: ]?\s*(\d{1,5})?(?:\/(tcp|udp))?$/);
    if (!m) return null;
    const port = m[2] ? Number(m[2]) : 0;
    if (port > 65535) return null;
    const service = m[1] ?? '';
    if (!service && !port && !m[3]) return null;
    return { service, port, transport: m[3] ?? '' };
}

export function rulesText(rules: Rule[], any: string): string {
    return rules.length === 0 ? any : rules.map(ruleText).join(', ');
}

// ---- the diagram -----------------------------------------------------------

export const CHIP_W = 150;
export const CHIP_H = 26;
const PAD = 12;
const HEAD = 44;
const GAP = 60;

/** The size a zone's box needs for n assets, in columns of chips. */
export function boxSize(n: number): { w: number; h: number } {
    const cols = n > 8 ? 3 : n > 3 ? 2 : 1;
    const rows = Math.max(1, Math.ceil(n / cols));
    return { w: Math.max(220, cols * (CHIP_W + 8) + 2 * PAD - 8), h: HEAD + rows * (CHIP_H + 6) + PAD };
}

/**
 * Lays the zones out in rows (left to right, a new row when a row is
 * wider than maxWidth), each box sized for its assets. Zones are taken in
 * the order given: the caller puts the most connected ones first.
 */
export function autoLayout(zones: { id: number; assets: number }[], maxWidth = 1100): Record<number, Layout> {
    const out: Record<number, Layout> = {};
    let x = 0;
    let y = 0;
    let rowH = 0;
    for (const z of zones) {
        const { w, h } = boxSize(z.assets);
        if (x > 0 && x + w > maxWidth) {
            x = 0;
            y += rowH + GAP;
            rowH = 0;
        }
        out[z.id] = { x, y, w, h };
        x += w + GAP;
        rowH = Math.max(rowH, h);
    }
    return out;
}

/** The boxes of the diagram: saved ones, laid out the rest below them. */
export function diagramBoxes(d: Diagram): Record<number, Layout> {
    const count = (z: Zone) => d.assets.filter((a) => a.zone_id === z.id).length;
    const out: Record<number, Layout> = {};
    const unsaved: { id: number; assets: number }[] = [];
    let bottom = 0;
    for (const z of d.zones) {
        const need = boxSize(count(z));
        if (z.layout && z.layout.w > 0) {
            out[z.id] = { ...z.layout, w: Math.max(z.layout.w, 160), h: Math.max(z.layout.h, Math.min(need.h, 80)) };
            bottom = Math.max(bottom, z.layout.y + z.layout.h);
        } else unsaved.push({ id: z.id, assets: count(z) });
    }
    const auto = autoLayout(unsaved);
    const shift = Object.keys(out).length > 0 ? bottom + GAP : 0;
    for (const [id, l] of Object.entries(auto)) out[Number(id)] = { ...l, y: l.y + shift };
    return out;
}

/** Orders zones so that those joined by conduits sit next to each other. */
export function connectedOrder(zones: Zone[], conduits: Conduit[]): Zone[] {
    const degree = new Map<number, number>();
    for (const c of conduits) {
        degree.set(c.zone_a, (degree.get(c.zone_a) ?? 0) + 1);
        degree.set(c.zone_b, (degree.get(c.zone_b) ?? 0) + 1);
    }
    const byId = new Map(zones.map((z) => [z.id, z]));
    const out: Zone[] = [];
    const seen = new Set<number>();
    const start = [...zones].sort((a, b) => (degree.get(b.id) ?? 0) - (degree.get(a.id) ?? 0) || a.name.localeCompare(b.name));
    for (const s of start) {
        if (seen.has(s.id)) continue;
        const queue = [s.id];
        while (queue.length) {
            const id = queue.shift() as number;
            if (seen.has(id)) continue;
            seen.add(id);
            const z = byId.get(id);
            if (z) out.push(z);
            for (const c of conduits) {
                const other = c.zone_a === id ? c.zone_b : c.zone_b === id ? c.zone_a : 0;
                if (other && !seen.has(other)) queue.push(other);
            }
        }
    }
    return out;
}

/** Where the chip of the i-th asset of a zone goes, relative to the box. */
export function chipPosition(box: Layout, i: number): { x: number; y: number } {
    const cols = Math.max(1, Math.floor((box.w - 2 * PAD + 8) / (CHIP_W + 8)));
    return { x: PAD + (i % cols) * (CHIP_W + 8), y: HEAD + Math.floor(i / cols) * (CHIP_H + 6) };
}

/** How many chips fit in a box. */
export function chipCapacity(box: Layout): number {
    const cols = Math.max(1, Math.floor((box.w - 2 * PAD + 8) / (CHIP_W + 8)));
    const rows = Math.max(0, Math.floor((box.h - HEAD - PAD + 6) / (CHIP_H + 6)));
    return cols * rows;
}

/** The point where the line from a box's center towards (tx, ty) leaves it. */
export function edgePoint(b: Layout, tx: number, ty: number): { x: number; y: number } {
    const cx = b.x + b.w / 2;
    const cy = b.y + b.h / 2;
    const dx = tx - cx;
    const dy = ty - cy;
    if (dx === 0 && dy === 0) return { x: cx, y: cy };
    let t = Infinity;
    if (dx !== 0) t = Math.min(t, b.w / 2 / Math.abs(dx));
    if (dy !== 0) t = Math.min(t, b.h / 2 / Math.abs(dy));
    t = Math.min(t, 1);
    return { x: cx + dx * t, y: cy + dy * t };
}

/** The line between two boxes, border to border. */
export function link(a: Layout, b: Layout): { x1: number; y1: number; x2: number; y2: number } {
    const p = edgePoint(a, b.x + b.w / 2, b.y + b.h / 2);
    const q = edgePoint(b, a.x + a.w / 2, a.y + a.h / 2);
    return { x1: p.x, y1: p.y, x2: q.x, y2: q.y };
}

/** The extent of the drawing, with a margin. */
export function extent(boxes: Layout[], margin = 40): { x: number; y: number; w: number; h: number } {
    if (boxes.length === 0) return { x: 0, y: 0, w: 800, h: 400 };
    const minX = Math.min(...boxes.map((b) => b.x));
    const minY = Math.min(...boxes.map((b) => b.y));
    const maxX = Math.max(...boxes.map((b) => b.x + b.w));
    const maxY = Math.max(...boxes.map((b) => b.y + b.h));
    return { x: minX - margin, y: minY - margin, w: maxX - minX + 2 * margin, h: maxY - minY + 2 * margin };
}

/** The zone a point falls in (the last drawn wins), or null. */
export function zoneAt(boxes: Record<number, Layout>, x: number, y: number): number | null {
    let hit: number | null = null;
    for (const [id, b] of Object.entries(boxes)) {
        if (x >= b.x && x <= b.x + b.w && y >= b.y && y <= b.y + b.h) hit = Number(id);
    }
    return hit;
}

/** Assets of a zone, the most exposed first. */
export function assetsOf(assets: DiagramAsset[], zone: number | null): DiagramAsset[] {
    return assets.filter((a) => a.zone_id === zone).sort((a, b) => b.exposure - a.exposure || a.name.localeCompare(b.name));
}

// ---- export ------------------------------------------------------------------

/**
 * The SVG of the diagram as a standalone document: the computed colours of
 * the page (light or dark) are written into it, so it looks the same once
 * downloaded.
 */
export function svgDocument(svg: SVGSVGElement): string {
    const clone = svg.cloneNode(true) as SVGSVGElement;
    const src = svg.querySelectorAll('*');
    const dst = clone.querySelectorAll('*');
    const props = ['fill', 'stroke', 'stroke-width', 'stroke-dasharray', 'font-size', 'font-weight', 'font-family', 'opacity'];
    src.forEach((el, i) => {
        const cs = window.getComputedStyle(el);
        const d = dst[i] as SVGElement;
        for (const p of props) {
            const v = cs.getPropertyValue(p);
            if (v) d.style.setProperty(p, v);
        }
    });
    clone.setAttribute('xmlns', 'http://www.w3.org/2000/svg');
    const bg = window.getComputedStyle(svg).backgroundColor;
    if (bg && bg !== 'rgba(0, 0, 0, 0)') clone.style.background = bg;
    return '<?xml version="1.0" encoding="UTF-8"?>\n' + new XMLSerializer().serializeToString(clone);
}

/** The diagram as a PNG (twice its size on screen). */
export function svgToPng(svgText: string, width: number, height: number, background: string): Promise<Blob> {
    return new Promise((resolve, reject) => {
        const img = new Image();
        const url = URL.createObjectURL(new Blob([svgText], { type: 'image/svg+xml;charset=utf-8' }));
        img.onload = () => {
            const scale = 2;
            const canvas = document.createElement('canvas');
            canvas.width = Math.ceil(width * scale);
            canvas.height = Math.ceil(height * scale);
            const ctx = canvas.getContext('2d');
            if (!ctx) {
                URL.revokeObjectURL(url);
                reject(new Error('no canvas'));
                return;
            }
            ctx.fillStyle = background;
            ctx.fillRect(0, 0, canvas.width, canvas.height);
            ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
            URL.revokeObjectURL(url);
            canvas.toBlob((b) => (b ? resolve(b) : reject(new Error('no PNG'))), 'image/png');
        };
        img.onerror = () => {
            URL.revokeObjectURL(url);
            reject(new Error('the SVG could not be drawn'));
        };
        img.src = url;
    });
}

/** Saves a blob as a file. */
export function download(blob: Blob, name: string) {
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = name;
    document.body.appendChild(a);
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
}
