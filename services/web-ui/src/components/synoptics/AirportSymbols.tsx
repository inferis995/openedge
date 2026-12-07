// Airport symbols for the synoptics: an AGL circuit (airfield ground
// lighting) and a BHS line (baggage handling). Read only: they show the
// state of their tag, coloured by the configured fault and warning states;
// nothing is ever commanded from them.

import type { AirportState } from '@/lib/airportState';

interface Props { state: AirportState; color: string }

/** AGL: an inset light with its beams. */
export function AglSymbol({ state, color }: Props) {
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full" data-state={state}>
            <rect x="10" y="62" width="80" height="14" rx="4" fill="#1e293b" stroke="#475569" strokeWidth="2" />
            <circle cx="50" cy="56" r="16" fill={color} stroke="#0f172a" strokeWidth="3" />
            {state !== 'unknown' && state !== 'fault' && [-50, -25, 0, 25, 50].map(a => (
                <line key={a} x1="50" y1="34" x2={50 + Math.sin((a * Math.PI) / 180) * 30} y2={34 - Math.cos((a * Math.PI) / 180) * 26}
                    stroke={color} strokeWidth="3" strokeLinecap="round" opacity={state === 'warning' ? 0.5 : 0.9} />
            ))}
            {state === 'fault' && <path d="M38 44 L62 68 M62 44 L38 68" stroke="#0f172a" strokeWidth="5" strokeLinecap="round" />}
            {state === 'unknown' && <text x="50" y="62" fontSize="18" textAnchor="middle" fill="#0f172a">?</text>}
        </svg>
    );
}

/** BHS: a belt conveyor carrying bags. */
export function BhsSymbol({ state, color }: Props) {
    return (
        <svg viewBox="0 0 200 60" className="w-full h-full" preserveAspectRatio="none" data-state={state}>
            <rect x="4" y="34" width="192" height="12" rx="6" fill="#1e293b" stroke={color} strokeWidth="3" />
            <circle cx="14" cy="40" r="5" fill={color} />
            <circle cx="186" cy="40" r="5" fill={color} />
            {[40, 90, 140].map(x => (
                <rect key={x} x={x} y="14" width="26" height="18" rx="3" fill={state === 'fault' ? '#7f1d1d' : '#92400e'} stroke="#0f172a" strokeWidth="2" />
            ))}
            {state === 'fault' && <path d="M84 8 L116 32 M116 8 L84 32" stroke={color} strokeWidth="5" strokeLinecap="round" />}
        </svg>
    );
}
