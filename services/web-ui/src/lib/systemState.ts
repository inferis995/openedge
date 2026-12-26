// The state of a system on a synoptic (a lighting circuit, a conveyor) from
// its tag (components/synoptics/SystemSymbols.tsx).

export type SystemState = 'ok' | 'warning' | 'fault' | 'unknown';

/** The colour of each state but "ok", which has the widget's own colours. */
export const SYSTEM_COLORS: Record<Exclude<SystemState, 'ok'>, string> = {
    warning: 'hsl(var(--signal-warning))',
    fault: 'hsl(var(--signal-critical))',
    unknown: 'hsl(var(--chart-6))',
};

/**
 * A value among the fault or the warning ones, any other is fine. By default
 * 2 is a warning and 3 a fault, as in the multi-state point of such a system.
 */
export function systemState(value: number | null, quality: number | undefined, faultValues?: unknown, warnValues?: unknown): SystemState {
    if (value === null || (quality ?? 0) >= 2) return 'unknown';
    // The layout is free JSON: what is not a list is as if not given.
    const list = (x: unknown, def: number[]) => (Array.isArray(x) ? x.map(Number) : def);
    if (list(faultValues, [3]).includes(value)) return 'fault';
    if (list(warnValues, [2]).includes(value)) return 'warning';
    return 'ok';
}
