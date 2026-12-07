// The state of an airport system (AGL circuit, BHS line) from its tag, and its
// colour on the synoptic (components/synoptics/AirportSymbols.tsx).

export type AirportState = 'ok' | 'warning' | 'fault' | 'unknown';

export const AIRPORT_COLORS: Record<AirportState, string> = {
    ok: '#22c55e',
    warning: '#f59e0b',
    fault: '#ef4444',
    unknown: '#64748b',
};

/**
 * The state of a system from its tag's value: a fault state, a warning
 * state, any other state is in service. By default 1 is in service, 2 a
 * warning, 3 a fault (the states of an AGL circuit's or a BHS line's
 * multi-state point).
 */
export function airportState(value: unknown, quality: number | undefined, faultValues?: unknown, warnValues?: unknown): AirportState {
    if (value === null || value === undefined || (quality ?? 0) >= 2) return 'unknown';
    const v = typeof value === 'boolean' ? (value ? 1 : 0) : Number(value);
    if (Number.isNaN(v)) return 'unknown';
    const list = (x: unknown, def: number[]) => (Array.isArray(x) ? x.map(Number) : def);
    if (list(faultValues, [3]).includes(v)) return 'fault';
    if (list(warnValues, [2]).includes(v)) return 'warning';
    return 'ok';
}
