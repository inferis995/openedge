// The colours of the Gantt's bars, all from the design tokens so that they
// hold in both themes. A bar is a tint of its colour with a solid edge.
import type { CSSProperties } from 'react';

const SERIES = ['var(--chart-1)', 'var(--chart-2)', 'var(--chart-3)', 'var(--chart-4)', 'var(--chart-5)', 'var(--chart-6)'].map((v) => `hsl(${v})`);

export const NEUTRAL = 'hsl(var(--signal-neutral))';

/** Each order's colour: by its place in the plan, so that orders next to each other differ. */
export function orderColors(orders: { id: number }[]): Map<number, string> {
    return new Map(orders.map((o, i) => [o.id, SERIES[i % SERIES.length]]));
}

export const STATUS_COLOR: Record<string, string> = {
    pending: NEUTRAL,
    planned: NEUTRAL,
    ready: 'hsl(var(--signal-info))',
    released: 'hsl(var(--signal-info))',
    running: 'hsl(var(--signal-good))',
    paused: 'hsl(var(--signal-warning))',
    completed: NEUTRAL,
};

const mix = (c: string, pct: number, on: string) => `color-mix(in oklab, ${c} ${pct}%, ${on})`;

export const hatch = (c: string) => `repeating-linear-gradient(135deg, ${c} 0 2px, transparent 2px 7px)`;

export function barStyle(color: string, late?: boolean): CSSProperties {
    const tone = late ? 'hsl(var(--signal-critical))' : color;
    return { background: mix(tone, 20, 'hsl(var(--card))'), borderColor: late ? tone : mix(tone, 50, 'hsl(var(--card))'), borderLeftColor: tone };
}

export const setupStyle = (color: string): CSSProperties => ({ backgroundImage: hatch(mix(color, 45, 'transparent')) });
