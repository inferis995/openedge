// Symbols of the systems drawn with a state: a lighting circuit and a
// conveyor. The drawing says on or off, the mark over it says what is
// wrong: a shape, so the state does not rest on the colour alone.

import { SYSTEM_COLORS, type SystemState } from '@/lib/systemState';
import { cn } from '@/lib/utils';

interface Props { on: boolean; color: string }

const ANIM_CSS = `@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
@keyframes belt { from { stroke-dashoffset: 0; } to { stroke-dashoffset: -20; } }`;

/** Three pendant lamps on one line, with their light when the circuit is on. */
export function LightingSymbol({ on, color }: Props) {
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <line x1="4" y1="8" x2="96" y2="8" stroke={color} strokeWidth="4" strokeLinecap="round" />
            {[18, 50, 82].map((x) => (
                <g key={x}>
                    {on && <path d={`M${x - 9} 44 L${x - 16} 92 H${x + 16} L${x + 9} 44 Z`} fill={color} opacity="0.3" />}
                    <line x1={x} y1="8" x2={x} y2="28" stroke={color} strokeWidth="3" />
                    <circle cx={x} cy="44" r="6" fill={on ? '#fef9c3' : '#1e293b'} stroke={color} strokeWidth="2" />
                    <path d={`M${x - 13} 44 A13 16 0 0 1 ${x + 13} 44 Z`} fill={color} stroke="#0f172a" strokeWidth="1.5" />
                </g>
            ))}
        </svg>
    );
}

/** A belt on its rollers, moving while it runs. */
export function ConveyorSymbol({ on, color }: Props) {
    return (
        <svg viewBox="0 0 160 60" className="w-full h-full" preserveAspectRatio="none">
            <rect x="14" y="16" width="132" height="28" rx="14" fill="#1e293b" stroke={color} strokeWidth="3"
                strokeDasharray="10 10" style={on ? { animation: 'belt 0.6s linear infinite' } : {}} />
            {[30, 80, 130].map((x) => (
                <g key={x} style={on ? { transformOrigin: `${x}px 30px`, animation: 'spin 1.2s linear infinite' } : {}}>
                    <circle cx={x} cy="30" r="9" fill="#0f172a" stroke={color} strokeWidth="2" />
                    <line x1={x} y1="22" x2={x} y2="38" stroke={color} strokeWidth="2" />
                </g>
            ))}
            <line x1="14" y1="54" x2="146" y2="54" stroke="#475569" strokeWidth="3" />
            <style>{ANIM_CSS}</style>
        </svg>
    );
}

/** A triangle for a warning, a cross for a fault, a question mark for unknown; nothing when all is well. */
export function StateMark({ state, className }: { state: SystemState; className: string }) {
    if (state === 'ok') return null;
    const fill = SYSTEM_COLORS[state];
    return (
        <svg viewBox="0 0 24 24" className={cn('absolute aspect-square h-[45%] max-w-[45%]', className)}>
            {state === 'warning'
                ? <path d="M12 2.5 L22.5 21 H1.5 Z" fill={fill} stroke="#0f172a" strokeWidth="2" strokeLinejoin="round" />
                : <circle cx="12" cy="12" r="10.5" fill={fill} stroke="#0f172a" strokeWidth="2" />}
            {state === 'fault'
                ? <path d="M8 8 L16 16 M16 8 L8 16" stroke="#fff" strokeWidth="3" strokeLinecap="round" />
                : <text x="12" y={state === 'warning' ? 18.5 : 17.5} fontSize={state === 'warning' ? 13 : 16} fontWeight="bold" textAnchor="middle" fill="#0f172a">
                    {state === 'warning' ? '!' : '?'}
                </text>}
        </svg>
    );
}
