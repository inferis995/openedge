// What the server makes of a raw reading (internal/scaling), to show it while
// the conversion is being written. The server converts the real ones.
import type { Tag } from '@/types';

export type Conversion = Pick<Tag, 'scaling_enabled' | 'scaling_mode' | 'scaling_raw_min' | 'scaling_raw_max' | 'scaling_eu_min' | 'scaling_eu_max'
    | 'scaling_clamp' | 'scaling_cutoff' | 'scaling_table' | 'raw_fault_low' | 'raw_fault_high'>;

export interface Converted {
    /** null: the reading is not a measurement. */
    value: number | null;
    reason?: 'sensor_failure' | 'config_error' | 'out_of_range';
}

/** How far beyond its range a transmitter may read and still be measuring. */
const OVERRANGE = 0.05;

/** The converted range, low end first. */
export function euRange(c: Conversion): [number, number] {
    const ends = c.scaling_mode === 'table' && c.scaling_table?.length ? c.scaling_table.map(([, eu]) => eu) : [c.scaling_eu_min, c.scaling_eu_max];
    return [Math.min(...ends), Math.max(...ends)];
}

/** The converted value, and where the reading stands in the raw range: 0 at its start, 1 at its end. */
function forward(raw: number, c: Conversion): { eu: number; at: number } | null {
    if (c.scaling_mode === 'table') {
        const t = c.scaling_table ?? [];
        if (t.length < 2 || t.some(([r], i) => i > 0 && !(r > t[i - 1][0]))) return null;
        const next = t.findIndex(([r]) => r >= raw);
        const i = Math.max(1, next < 0 ? t.length - 1 : next);
        const [r0, e0] = t[i - 1], [r1, e1] = t[i];
        return { eu: e0 + ((raw - r0) / (r1 - r0)) * (e1 - e0), at: (raw - t[0][0]) / (t[t.length - 1][0] - t[0][0]) };
    }
    const span = c.scaling_raw_max - c.scaling_raw_min;
    if (!span) return null;
    const at = (raw - c.scaling_raw_min) / span;
    const x = c.scaling_mode === 'sqrt' ? Math.sqrt(Math.max(at, 0)) : at;
    return { eu: x * (c.scaling_eu_max - c.scaling_eu_min) + c.scaling_eu_min, at };
}

export function convert(raw: number, c: Conversion): Converted {
    const { raw_fault_low: low, raw_fault_high: high } = c;
    if ((low !== null && raw < low) || (high !== null && raw > high)) return { value: null, reason: 'sensor_failure' };
    if (!c.scaling_enabled) return { value: raw };
    const f = forward(raw, c);
    if (!f || !Number.isFinite(f.eu)) return { value: null, reason: 'config_error' };
    const [lo, hi] = euRange(c);
    const start = c.scaling_mode === 'table' ? c.scaling_table![0][1] : c.scaling_eu_min;
    const eu = c.scaling_cutoff > 0 && Math.abs(f.eu - start) < (c.scaling_cutoff / 100) * (hi - lo) ? start : f.eu;
    if (!c.scaling_clamp || (eu >= lo && eu <= hi)) return { value: eu };
    const beyond = low === null && high === null && (f.at < -OVERRANGE || f.at > 1 + OVERRANGE);
    return { value: Math.max(lo, Math.min(hi, eu)), reason: beyond ? 'out_of_range' : undefined };
}

/** Whether a table can be read backwards: a value to write needs one raw value only. */
export function reversible(t: readonly (readonly [number, number])[]): boolean {
    const up = t.every(([, eu], i) => i === 0 || eu > t[i - 1][1]);
    return t.length > 1 && (up || t.every(([, eu], i) => i === 0 || eu < t[i - 1][1]));
}
