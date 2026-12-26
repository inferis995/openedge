import type { SynopticWidget } from '@/api/synoptics';

type Arrange = (ws: SynopticWidget[]) => SynopticWidget[];

const left = (ws: SynopticWidget[]) => Math.min(...ws.map((w) => w.x));
const right = (ws: SynopticWidget[]) => Math.max(...ws.map((w) => w.x + w.w));
const top = (ws: SynopticWidget[]) => Math.min(...ws.map((w) => w.y));
const bottom = (ws: SynopticWidget[]) => Math.max(...ws.map((w) => w.y + w.h));

/** Lines up the selected widgets on an edge or on their centre. */
export const ALIGN = {
    left: (ws) => { const x = left(ws); return ws.map((w) => ({ ...w, x })); },
    center_h: (ws) => { const c = (left(ws) + right(ws)) / 2; return ws.map((w) => ({ ...w, x: Math.round(c - w.w / 2) })); },
    right: (ws) => { const r = right(ws); return ws.map((w) => ({ ...w, x: r - w.w })); },
    top: (ws) => { const y = top(ws); return ws.map((w) => ({ ...w, y })); },
    center_v: (ws) => { const c = (top(ws) + bottom(ws)) / 2; return ws.map((w) => ({ ...w, y: Math.round(c - w.h / 2) })); },
    bottom: (ws) => { const b = bottom(ws); return ws.map((w) => ({ ...w, y: b - w.h })); },
} satisfies Record<string, Arrange>;

/** Same gap between the selected widgets, the outer two where they are. */
export const DISTRIBUTE = {
    h: (ws) => {
        const sorted = [...ws].sort((a, b) => a.x - b.x);
        const gap = (sorted[sorted.length - 1].x + sorted[sorted.length - 1].w - sorted[0].x - sorted.reduce((s, w) => s + w.w, 0)) / (sorted.length - 1);
        let at = sorted[0].x;
        return sorted.map((w) => { const moved = { ...w, x: Math.round(at) }; at += w.w + gap; return moved; });
    },
    v: (ws) => {
        const sorted = [...ws].sort((a, b) => a.y - b.y);
        const gap = (sorted[sorted.length - 1].y + sorted[sorted.length - 1].h - sorted[0].y - sorted.reduce((s, w) => s + w.h, 0)) / (sorted.length - 1);
        let at = sorted[0].y;
        return sorted.map((w) => { const moved = { ...w, y: Math.round(at) }; at += w.h + gap; return moved; });
    },
} satisfies Record<string, Arrange>;
