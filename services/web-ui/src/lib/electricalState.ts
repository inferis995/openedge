// The state of a single-line symbol (components/synoptics/ElectricalSymbols.tsx).

export type ElectricalState = 'energized' | 'deenergized' | 'unknown';

/** Default colours of the three states: the usual control-room convention, red
 *  where there is voltage. On a single-line diagram red is not an alarm. */
export const ELECTRICAL_COLORS: Record<ElectricalState, string> = {
    energized: 'hsl(var(--signal-critical))',
    deenergized: 'hsl(var(--signal-good))',
    unknown: 'hsl(var(--chart-6))',
};

/**
 * The state a tag says. A double point (IEC 104 M_DP, DNP3 double-bit) is
 * 2 on, 1 off and 0 or 3 indeterminate; anything else is on above
 * threshold (default: any value above 0, true).
 */
export function electricalState(value: unknown, quality: number | undefined, opts: { doublePoint?: boolean; threshold?: number } = {}): ElectricalState {
    if (value === undefined || value === null || quality === undefined || quality >= 2) return 'unknown';
    const n = typeof value === 'boolean' ? (value ? 1 : 0) : Number(value);
    if (!Number.isFinite(n)) return 'unknown';
    if (opts.doublePoint) {
        if (n === 2) return 'energized';
        if (n === 1) return 'deenergized';
        return 'unknown';
    }
    return n > (opts.threshold ?? 0) ? 'energized' : 'deenergized';
}
