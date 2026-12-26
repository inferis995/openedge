import { formatInstant, formatSpan } from '@/lib/trendFormat';
import { xOf, type ChartSpec, type Scene } from './scene';
import type { Mark } from './types';

/** Narrower than this it cannot be hit: what is that close opens together. */
const MIN_WIDTH = 16;

interface Group { x: number; width: number; marks: Mark[] }

/** Marks that would lie on each other become one, which lists them. */
export function grouped(marks: Mark[], scene: Scene, now: number): Group[] {
    const out: Group[] = [];
    const end = scene.left + scene.plotWidth;
    for (const m of [...marks].sort((a, b) => a.from - b.from)) {
        const to = m.to ?? (m.open ? now : m.from);
        if (to < scene.window.from || m.from > scene.window.to) continue;
        const a = Math.max(scene.left, xOf(scene, m.from)), b = Math.min(end, xOf(scene, to));
        const width = Math.max(MIN_WIDTH, b - a), x = Math.min(Math.max(scene.left, b - a < MIN_WIDTH ? (a + b) / 2 - MIN_WIDTH / 2 : a), end - width);
        const last = out[out.length - 1];
        if (last && x < last.x + last.width + 1) {
            last.width = Math.max(last.width, x + width - last.x);
            last.marks.push(m);
        } else out.push({ x, width, marks: [m] });
    }
    return out;
}

/** When it was, and for how long. */
export function when(m: Mark, now: number, spec: Pick<ChartSpec, 'tz' | 'lang'>): string {
    const from = formatInstant(m.from, spec.tz, spec.lang, 'second', now);
    if (m.to === null && !m.open) return from;
    return `${from}, ${formatSpan((m.to ?? now) - m.from, spec.lang)}`;
}
