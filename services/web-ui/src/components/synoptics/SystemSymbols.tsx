// Symbols of the systems drawn with a state: a lighting circuit, and the mark
// that says what is wrong with it or with a conveyor. The drawing says on or
// off, the mark over it is a shape, so the state does not rest on the colour
// alone.

import { SYSTEM_COLORS, type SystemState } from '@/lib/systemState';
import { cn } from '@/lib/utils';
import { PLANT } from './plantColors';
import { Sym } from './PlantSymbols';
import { fixed } from './symbolStyle';

/** Three pendant lamps on one line, with their light when the circuit is on. */
export function LightingSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <path d="M4 8 H96 M18 8 V28 M50 8 V28 M82 8 V28" stroke={PLANT.pipe} strokeWidth="3" strokeLinecap="round" {...fixed} />
            {[18, 50, 82].map((x) => (
                <g key={x}>
                    {on && <path d={`M${x - 9} 44 L${x - 16} 92 H${x + 16} L${x + 9} 44 Z`} fill={color} opacity="0.3" />}
                    <circle cx={x} cy="44" r="6" fill={PLANT.body} stroke={c} {...fixed} />
                    <path d={`M${x - 13} 44 A13 16 0 0 1 ${x + 13} 44 Z`} fill={c} stroke={PLANT.line} {...fixed} />
                </g>
            ))}
        </Sym>
    );
}

/** A triangle for a warning, a cross for a fault, a question mark for unknown; nothing when all is well. */
export function StateMark({ state, className }: { state: SystemState; className: string }) {
    if (state === 'ok') return null;
    const line = { fill: 'none', stroke: PLANT.body, strokeWidth: 3, strokeLinecap: 'round' } as const;
    return (
        <svg viewBox="0 0 24 24" className={cn('absolute aspect-square h-[45%] max-w-[45%]', className)}
            fill={SYSTEM_COLORS[state]} stroke={PLANT.body} strokeWidth="2" strokeLinejoin="round" aria-hidden="true">
            {state === 'warning' && <><path d="M12 2.5 L22.5 21 H1.5 Z" stroke={PLANT.text} /><path d="M12 9 V13.5 M12 17.4 V17.5" {...line} stroke={PLANT.text} strokeWidth="2.5" /></>}
            {state === 'fault' && <><circle cx="12" cy="12" r="10.5" /><path d="M8 8 L16 16 M16 8 L8 16" {...line} /></>}
            {state === 'unknown' && <><circle cx="12" cy="12" r="10.5" /><path d="M9 9.2 A3.1 3.1 0 1 1 12 12.6 V13.6 M12 17.4 V17.5" {...line} strokeWidth="2.5" /></>}
        </svg>
    );
}
