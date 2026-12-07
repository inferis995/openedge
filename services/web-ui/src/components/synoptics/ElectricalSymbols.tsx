// Single-line diagram symbols in the style of IEC 60617: circuit breaker,
// disconnector, two-winding transformer, busbar, line, meter. Each one is
// drawn in the colour of its state: energized (or closed), de-energized (or
// open), unknown (no value, or a bad one).

export type ElectricalState = 'energized' | 'deenergized' | 'unknown';

/** Default colours of the three states: the usual control-room convention. */
export const ELECTRICAL_COLORS: Record<ElectricalState, string> = {
    energized: '#ef4444',
    deenergized: '#22c55e',
    unknown: '#d946ef',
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

interface SymProps { state: ElectricalState; color: string }

/** Circuit breaker: a switch whose fixed contact carries a cross. */
export function BreakerSymbol({ state, color }: SymProps) {
    const closed = state === 'energized';
    return (
        <svg viewBox="0 0 60 100" className="w-full h-full" data-state={state}>
            <line x1="30" y1="0" x2="30" y2="24" stroke={color} strokeWidth="4" />
            <line x1="22" y1="16" x2="38" y2="32" stroke={color} strokeWidth="3" />
            <line x1="38" y1="16" x2="22" y2="32" stroke={color} strokeWidth="3" />
            <line x1="30" y1="76" x2={closed ? 30 : 12} y2={closed ? 24 : 34} stroke={color} strokeWidth="4" strokeLinecap="round" />
            <line x1="30" y1="76" x2="30" y2="100" stroke={color} strokeWidth="4" />
            {state === 'unknown' && <text x="44" y="56" fontSize="16" fill={color}>?</text>}
        </svg>
    );
}

/** Disconnector: a switch whose fixed contact is a bar. */
export function DisconnectorSymbol({ state, color }: SymProps) {
    const closed = state === 'energized';
    return (
        <svg viewBox="0 0 60 100" className="w-full h-full" data-state={state}>
            <line x1="30" y1="0" x2="30" y2="24" stroke={color} strokeWidth="4" />
            <line x1="18" y1="24" x2="42" y2="24" stroke={color} strokeWidth="4" />
            <line x1="30" y1="76" x2={closed ? 30 : 12} y2={closed ? 24 : 34} stroke={color} strokeWidth="4" strokeLinecap="round" />
            <line x1="30" y1="76" x2="30" y2="100" stroke={color} strokeWidth="4" />
            {state === 'unknown' && <text x="44" y="56" fontSize="16" fill={color}>?</text>}
        </svg>
    );
}

/** Two-winding transformer: two overlapping circles. */
export function TransformerSymbol({ state, color }: SymProps) {
    return (
        <svg viewBox="0 0 60 100" className="w-full h-full" data-state={state}>
            <line x1="30" y1="0" x2="30" y2="18" stroke={color} strokeWidth="4" />
            <circle cx="30" cy="38" r="20" fill="none" stroke={color} strokeWidth="4" />
            <circle cx="30" cy="62" r="20" fill="none" stroke={color} strokeWidth="4" />
            <line x1="30" y1="82" x2="30" y2="100" stroke={color} strokeWidth="4" />
        </svg>
    );
}

/** Busbar: a thick bar. */
export function BusbarSymbol({ state, color }: SymProps) {
    return (
        <svg viewBox="0 0 200 20" className="w-full h-full" preserveAspectRatio="none" data-state={state}>
            <rect x="0" y="5" width="200" height="10" fill={color} />
        </svg>
    );
}

/** Line: a conductor, dashed while its state is unknown. */
export function LineSymbol({ state, color }: SymProps) {
    return (
        <svg viewBox="0 0 200 20" className="w-full h-full" preserveAspectRatio="none" data-state={state}>
            <line x1="0" y1="10" x2="200" y2="10" stroke={color} strokeWidth="4" strokeDasharray={state === 'unknown' ? '10 8' : undefined} />
        </svg>
    );
}

/** Meter: a circle with what it measures. */
export function MeterSymbol({ state, color, text }: SymProps & { text: string }) {
    return (
        <svg viewBox="0 0 80 80" className="w-full h-full" data-state={state}>
            <circle cx="40" cy="40" r="34" fill="#0f172a" stroke={color} strokeWidth="4" />
            <text x="40" y="46" fontSize="16" textAnchor="middle" fill="#e2e8f0">{text}</text>
        </svg>
    );
}
