// Pure helpers of the occupancy pages (docs/modules/OCCUPANCY.md).
import type { OccState } from '@/api/occupancy';

/** The background of a heatmap cell: transparent for never observed, then deeper with occupancy. */
export function heatStyle(pct: number | null | undefined): { backgroundColor: string; color: string } {
    if (pct === null || pct === undefined) return { backgroundColor: 'transparent', color: 'inherit' };
    const a = Math.max(0.06, Math.min(1, pct / 100));
    return { backgroundColor: `hsl(var(--primary) / ${a.toFixed(2)})`, color: a > 0.55 ? 'hsl(var(--primary-foreground))' : 'inherit' };
}

/** How long ago, in whole minutes, hours or days. */
export function since(iso: string | undefined, now: number = Date.now()): { n: number; unit: 'm' | 'h' | 'd' } {
    if (!iso) return { n: 0, unit: 'm' };
    const min = Math.max(0, Math.floor((now - new Date(iso).getTime()) / 60000));
    if (min < 120) return { n: min, unit: 'm' };
    if (min < 48 * 60) return { n: Math.floor(min / 60), unit: 'h' };
    return { n: Math.floor(min / 1440), unit: 'd' };
}

/** The state of a space in a word for the badge. */
export function spaceStatus(st?: OccState): 'occupied' | 'vacant' | 'booked' | 'stale' | 'unknown' {
    if (!st) return 'unknown';
    if (st.stale) return 'stale';
    if (st.occupied) return 'occupied';
    return st.booked ? 'booked' : 'vacant';
}
