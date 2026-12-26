// Building services symbols for synoptics: air handling units and the plant
// rooms behind them. Drawn like the plant symbols (PlantSymbols.tsx), so a
// building page and a process page read the same way. Each takes what the tag
// says: running or not, a position in percent, or both.

import { PLANT } from './plantColors';
import { Sym } from './PlantSymbols';
import { LINE, STATE, fixed, spin } from './symbolStyle';

const clampPct = (p: number | null | undefined) => (p === null || p === undefined || Number.isNaN(p) ? null : Math.max(0, Math.min(100, p)));

/** The outline of a machine: in the state's colour while it runs. */
const ring = (on: boolean, color: string) => ({ stroke: on ? color : PLANT.line, strokeWidth: on ? STATE : LINE, ...fixed });

/** Damper: the blades turn with the position (0 closed, 100 open). */
export function DamperSymbol({ open, color, positionPct }: { open: boolean; color: string; positionPct?: number | null }) {
    const pct = clampPct(positionPct) ?? (open ? 100 : 0);
    const angle = 90 - (pct / 100) * 90; // 90° closed (vertical blades), 0° open
    const c = pct > 0 ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <rect x="8" y="4" width="84" height="92" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
            {[21, 50, 79].map((y) => (
                <g key={y}>
                    <g transform={`rotate(${angle} 50 ${y})`}>
                        <rect x="37" y={y - 2.5} width="26" height="5" rx="2.5" fill={c} />
                    </g>
                    <circle cx="50" cy={y} r="3.5" fill={PLANT.body} stroke={c} />
                </g>
            ))}
        </Sym>
    );
}

/** Filter: pleats; red when the tag reports it clogged. */
export function FilterSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? PLANT.alarm : color;
    return (
        <Sym box="0 0 100 100">
            <rect x="24" y="4" width="52" height="92" fill={PLANT.body} stroke={on ? c : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <path d="M30 10 L70 20 L30 30 L70 40 L30 50 L70 60 L30 70 L70 80 L30 90" fill="none" stroke={c} strokeWidth="2.5" {...fixed} />
        </Sym>
    );
}

/** Coil: heating or cooling; the fill follows the valve position. */
export function CoilSymbol({ on, coilType, positionPct }: { on: boolean; coilType?: string; positionPct?: number | null }) {
    const heat = coilType !== 'cooling';
    const base = heat ? PLANT.hot : PLANT.cold;
    const pct = clampPct(positionPct) ?? (on ? 100 : 0);
    const c = pct > 0 ? base : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <rect x="20" y="4" width="60" height="92" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
            <rect x="22" y={94 - (88 * pct) / 100} width="56" height={(88 * pct) / 100} fill={base} opacity="0.3" />
            {/* The coil's diagonal, and what it does to the air: + heats, − cools. */}
            <path d="M20 96 L80 4" stroke={c} strokeWidth="2.5" {...fixed} />
            <path d={heat ? 'M56 72 H72 M64 64 V80' : 'M56 72 H72'} stroke={c} strokeWidth="3.5" {...fixed} />
        </Sym>
    );
}

/** Heat recovery wheel: turns while running. */
export function RecoverySymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <rect x="6" y="6" width="88" height="88" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
            <g style={spin(on, 4)}>
                <circle cx="50" cy="50" r="36" fill="none" stroke={c} strokeWidth="3" {...fixed} />
                {[0, 45, 90, 135].map((a) => (
                    <line key={a} x1="50" y1="14" x2="50" y2="86" stroke={c} strokeWidth="1.5" transform={`rotate(${a} 50 50)`} {...fixed} />
                ))}
            </g>
        </Sym>
    );
}

/** Humidifier: drops fall while it runs. */
export function HumidifierSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <rect x="16" y="4" width="68" height="92" fill={PLANT.body} {...ring(on, color)} />
            <path d="M26 20 H74 M34 20 V28 M50 20 V28 M66 20 V28" fill="none" stroke={c} strokeWidth="3" {...fixed} />
            {[34, 50, 66].map((x, i) => (
                <path key={x} d={`M${x} 40 C${x - 8} 52 ${x - 6} 60 ${x} 60 C${x + 6} 60 ${x + 8} 52 ${x} 40 Z`} fill={c}
                    style={on ? { animation: `plant-drip 1.4s ${i * 0.35}s ease-in infinite` } : {}} />
            ))}
        </Sym>
    );
}

/** Chiller: a snowflake, with the chilled water on the left and the condenser on the right. */
export function ChillerSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <rect x="0" y="32" width="8" height="10" fill={PLANT.cold} />
            <rect x="0" y="58" width="8" height="10" fill={PLANT.hot} />
            <rect x="92" y="32" width="8" height="10" fill={PLANT.pipe} />
            <rect x="92" y="58" width="8" height="10" fill={PLANT.pipe} />
            <rect x="8" y="18" width="84" height="64" rx="3" fill={PLANT.body} {...ring(on, color)} />
            <g stroke={c} strokeWidth="3" strokeLinecap="round" fill="none">
                {[0, 60, 120].map((a) => (
                    <path key={a} d="M50 28 V72 M45 33 L50 38 L55 33 M45 67 L50 62 L55 67" transform={`rotate(${a} 50 50)`} />
                ))}
            </g>
        </Sym>
    );
}

/** Boiler: the burner's flame while firing. */
export function BoilerSymbol({ on, color }: { on: boolean; color: string }) {
    return (
        <Sym box="0 0 100 100">
            <rect x="40" y="0" width="20" height="10" fill={PLANT.pipe} />
            <rect x="16" y="10" width="68" height="86" rx="3" fill={PLANT.body} {...ring(on, color)} />
            <circle cx="50" cy="58" r="24" fill="none" stroke={PLANT.line} {...fixed} />
            <path d="M50 74 C38 72 38 60 46 50 C47 55 50 56 51 44 C62 52 64 70 50 74 Z" fill={on ? PLANT.warning : PLANT.idle} />
            <line x1="28" y1="22" x2="72" y2="22" stroke={PLANT.line} {...fixed} />
        </Sym>
    );
}

/** Duct: an air duct section; the air moves while the flow tag says so. */
export function DuctSymbol({ flowOn, color, supply }: { flowOn: boolean; color: string; supply?: boolean }) {
    const c = !flowOn ? PLANT.idle : supply === false ? PLANT.extract : color;
    return (
        <Sym box="0 0 160 60" stretch>
            <rect x="0" y="4" width="160" height="52" fill={PLANT.body} />
            <path d="M0 4 H160 M0 56 H160" stroke={PLANT.line} {...fixed} />
            <line x1="8" y1="30" x2="142" y2="30" stroke={c} strokeWidth="3" strokeDasharray="8 8"
                style={flowOn ? { animation: 'plant-flow 0.8s linear infinite' } : {}} {...fixed} />
            <path d="M142 20 L156 30 L142 40 Z" fill={c} />
        </Sym>
    );
}
