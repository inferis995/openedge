// Symbols of a plant drawing: vessels, machines, valves, pipes.
//
// Drawn the way a control room screen is: a neutral body with a thin outline,
// the state's colour only on the ring and on the part that works. That part
// moves only while the tag says the machine runs, so a stopped fan on the
// drawing is a stopped fan in the plant. Outlines keep their width whatever
// the size of the symbol.

import { useId, type CSSProperties, type ReactNode } from 'react';
import type { SynopticWidget } from '@/api/synoptics';
import { PLANT } from './plantColors';

/** Width of an outline, and of one that carries the state. */
export const LINE = 2;
export const STATE = 3;

const clampPct = (p: number) => Math.max(0, Math.min(100, p));

/** The frame of a symbol: stretch follows the proportions of the widget. */
export function Sym({ box, stretch, children, state }: { box: string; stretch?: boolean; children: ReactNode; state?: string }) {
    return (
        <svg viewBox={box} className="w-full h-full overflow-visible" preserveAspectRatio={stretch ? 'none' : undefined}
            strokeWidth={LINE} strokeLinejoin="round" data-state={state}>
            {children}
        </svg>
    );
}

/** Attributes of an outline whose width does not follow the symbol's size. */
export const fixed = { vectorEffect: 'non-scaling-stroke' } as const;

export const spin = (on: boolean, seconds: number, origin = '50px 50px'): CSSProperties =>
    on ? { transformOrigin: origin, animation: `plant-spin ${seconds}s linear infinite` } : {};

/** The stubs that join a machine to its pipes, on the left and on the right. */
function Stubs({ y = 44, h = 12, left = [0, 14], right = [86, 14] }: { y?: number; h?: number; left?: [number, number] | number[]; right?: [number, number] | number[] }) {
    return (
        <>
            <rect x={left[0]} y={y} width={left[1]} height={h} fill={PLANT.pipe} />
            <rect x={right[0]} y={y} width={right[1]} height={h} fill={PLANT.pipe} />
        </>
    );
}

/** A vessel's outline, its level and the marks at a quarter, a half and three quarters. */
function Vessel({ box, path, top, bottom, left, right, pct, color, horizontal }: {
    box: string; path: string; top: number; bottom: number; left: number; right: number;
    pct: number; color: string; horizontal?: boolean;
}) {
    const clip = `vessel-${useId().replace(/:/g, '')}`;
    const h = (clampPct(pct) / 100) * (bottom - top);
    const w = (clampPct(pct) / 100) * (right - left);
    return (
        <Sym box={box} stretch>
            <defs><clipPath id={clip}><path d={path} /></clipPath></defs>
            <path d={path} fill={PLANT.body} />
            {horizontal
                ? <rect x={left} y={top} width={w} height={bottom - top} fill={color} clipPath={`url(#${clip})`} />
                : <rect x={left} y={bottom - h} width={right - left} height={h} fill={color} clipPath={`url(#${clip})`} />}
            {[25, 50, 75].map((m) => horizontal
                ? <line key={m} x1={left + (m / 100) * (right - left)} x2={left + (m / 100) * (right - left)} y1={bottom - 9} y2={bottom} stroke={PLANT.line} strokeWidth="1" {...fixed} />
                : <line key={m} y1={bottom - (m / 100) * (bottom - top)} y2={bottom - (m / 100) * (bottom - top)} x1={right - 10} x2={right} stroke={PLANT.line} strokeWidth="1" {...fixed} />)}
            <path d={path} fill="none" stroke={PLANT.line} {...fixed} />
        </Sym>
    );
}

export function TankSymbol({ pct, color, horizontal }: { pct: number; color: string; horizontal?: boolean }) {
    return horizontal
        ? <Vessel box="0 0 120 50" path="M16 5 H104 Q117 5 117 25 Q117 45 104 45 H16 Q3 45 3 25 Q3 5 16 5 Z"
            top={5} bottom={45} left={3} right={117} pct={pct} color={color} horizontal />
        : <Vessel box="0 0 100 120" path="M12 18 Q12 5 50 5 Q88 5 88 18 V102 Q88 115 50 115 Q12 115 12 102 Z"
            top={5} bottom={115} left={12} right={88} pct={pct} color={color} />;
}

export function SiloSymbol({ pct, color }: { pct: number; color: string }) {
    return <Vessel box="0 0 100 120" path="M14 12 Q50 0 86 12 V76 L58 114 H42 L14 76 Z"
        top={6} bottom={114} left={14} right={86} pct={pct} color={color} />;
}

export function PumpSymbol({ on, color, spinSpeed }: { on: boolean; color: string; spinSpeed?: string }) {
    const seconds = spinSpeed === 'slow' ? 4 : spinSpeed === 'fast' ? 0.8 : 2;
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <Stubs left={[0, 18]} right={[82, 18]} />
            <circle cx="50" cy="50" r="36" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <g style={spin(on, seconds)} fill={c}>
                {[0, 120, 240].map((a) => (
                    <path key={a} d="M50 50 C46 38 52 25 66 23 C60 31 60 40 50 50 Z" transform={`rotate(${a} 50 50)`} />
                ))}
                <circle cx="50" cy="50" r="6" />
            </g>
        </Sym>
    );
}

export function ValveSymbol({ open, color, valveType, positionPct }: { open: boolean; color: string; valveType?: string; positionPct?: number | null }) {
    // Open: filled with the state's colour. Closed: empty, as on a P&ID the
    // eye looks for what lets the fluid through; red stays for alarms.
    const pct = clampPct(positionPct ?? (open ? 100 : 0));
    const stem = (
        <>
            <line x1="50" y1="50" x2="50" y2="18" stroke={PLANT.line} {...fixed} />
            <path d="M34 18 Q34 6 50 6 Q66 6 66 18 Z" fill={open ? color : PLANT.body} stroke={PLANT.line} {...fixed} />
        </>
    );
    if (valveType === 'gate') {
        return (
            <Sym box="0 0 100 100">
                <Stubs left={[0, 22]} right={[78, 22]} />
                {stem}
                <rect x="22" y="28" width="56" height="44" rx="3" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
                <rect x="27" y={33 + (34 - (34 * pct) / 100)} width="46" height={(34 * pct) / 100} fill={color} />
            </Sym>
        );
    }
    return (
        <Sym box="0 0 100 100">
            <Stubs left={[0, 18]} right={[82, 18]} />
            {stem}
            <path d="M18 30 L50 50 L18 70 Z M82 30 L50 50 L82 70 Z" fill={open ? color : PLANT.body} stroke={PLANT.line} {...fixed} />
            {valveType === 'ball' && (
                <circle cx="50" cy="50" r="13" fill={open ? color : PLANT.body} stroke={PLANT.line} {...fixed} />
            )}
        </Sym>
    );
}

export function MotorSymbol({ on, color }: { on: boolean; color: string }) {
    return (
        <Sym box="0 0 100 100">
            <rect x="84" y="44" width="16" height="12" fill={PLANT.pipe} />
            <rect x="24" y="82" width="44" height="8" fill={PLANT.pipe} />
            <circle cx="46" cy="50" r="38" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <text x="46" y="63" textAnchor="middle" fontSize="38" fontWeight="600" fill={on ? color : PLANT.idle}>M</text>
        </Sym>
    );
}

export function FanSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <circle cx="50" cy="50" r="42" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <g style={spin(on, 1.2)} fill={c}>
                {[0, 90, 180, 270].map((a) => (
                    <path key={a} d="M50 50 C40 42 38 24 50 15 C60 19 61 36 50 50 Z" transform={`rotate(${a} 50 50)`} />
                ))}
            </g>
            <circle cx="50" cy="50" r="6" fill={PLANT.body} stroke={c} {...fixed} />
        </Sym>
    );
}

export function ConveyorSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 160 60" stretch>
            <path d="M30 42 V57 M130 42 V57" stroke={PLANT.pipe} strokeWidth="4" {...fixed} />
            <rect x="4" y="14" width="152" height="28" rx="14" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
            {/* The marks on the belt move with it. */}
            <rect x="4" y="14" width="152" height="28" rx="14" fill="none" stroke={c} strokeWidth="4" strokeDasharray="10 14"
                style={on ? { animation: 'plant-belt 0.8s linear infinite' } : {}} {...fixed} />
            {[20, 60, 100, 140].map((x) => <circle key={x} cx={x} cy="28" r="6" fill={PLANT.body} stroke={PLANT.line} {...fixed} />)}
        </Sym>
    );
}

export function MixerSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 120">
            <path d="M14 34 Q14 22 50 22 Q86 22 86 34 V104 Q86 116 50 116 Q14 116 14 104 Z" fill={PLANT.body} stroke={PLANT.line} {...fixed} />
            <rect x="36" y="2" width="28" height="18" rx="2" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <line x1="50" y1="20" x2="50" y2="90" stroke={c} strokeWidth="3" {...fixed} />
            {/* Seen from the side a turning paddle narrows and widens. */}
            <g style={on ? { transformOrigin: '50px 90px', animation: 'plant-turn 1.6s ease-in-out infinite' } : {}}>
                <path d="M50 90 L24 82 V98 Z M50 90 L76 82 V98 Z" fill={c} />
            </g>
        </Sym>
    );
}

export function CompressorSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : PLANT.idle;
    return (
        <Sym box="0 0 100 100">
            <Stubs left={[0, 14]} right={[86, 14]} />
            <circle cx="50" cy="50" r="38" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <path d="M23 23 L85 38 M23 77 L85 62" stroke={c} strokeWidth="3" {...fixed} />
            {on && (
                <path d="M30 50 H70" stroke={c} strokeWidth="3" strokeDasharray="8 6" style={{ animation: 'plant-flow 0.7s linear infinite' }} {...fixed} />
            )}
        </Sym>
    );
}

export function HeaterSymbol({ on, color }: { on: boolean; color: string }) {
    return (
        <Sym box="0 0 100 100">
            <Stubs left={[0, 10]} right={[90, 10]} />
            <rect x="10" y="22" width="80" height="56" rx="3" fill={PLANT.body} stroke={on ? color : PLANT.line} strokeWidth={on ? STATE : LINE} {...fixed} />
            <path d="M18 50 H24 L30 34 L40 66 L50 34 L60 66 L70 34 L76 50 H82" fill="none" stroke={on ? color : PLANT.idle} strokeWidth="3" {...fixed} />
        </Sym>
    );
}

export function GaugeSymbol({ value, pct, min, max, color, label, cfg }: {
    /** The reading as text; pct is where it falls between min and max. */
    value: string; pct: number | null; min: number; max: number; color: string; label: string;
    cfg?: SynopticWidget['config'];
}) {
    const start = 135, sweep = 270, r = 40;
    const polar = (a: number, radius: number): [number, number] => {
        const rad = (a * Math.PI) / 180;
        return [50 + radius * Math.cos(rad), 50 + radius * Math.sin(rad)];
    };
    const arc = (a0: number, a1: number, radius: number) => {
        const [x0, y0] = polar(a0, radius);
        const [x1, y1] = polar(a1, radius);
        return `M ${x0} ${y0} A ${radius} ${radius} 0 ${a1 - a0 > 180 ? 1 : 0} 1 ${x1} ${y1}`;
    };
    const at = (v: number) => start + (Math.max(0, Math.min(1, (v - min) / ((max - min) || 1)))) * sweep;
    const width = Number(cfg?.arcWidth ?? 8);
    // Where the warning and the alarm begin: a thin mark outside the scale.
    const warn = typeof cfg?.warnAbove === 'number' ? cfg.warnAbove : null;
    const crit = typeof cfg?.critAbove === 'number' ? cfg.critAbove : null;
    const [lx, ly] = polar(start, 28);
    const [hx, hy] = polar(start + sweep, 28);
    const size = value.length > 6 ? 14 : value.length > 4 ? 18 : 22;
    return (
        <Sym box="0 0 100 100">
            <path d={arc(start, start + sweep, r)} fill="none" stroke={PLANT.idle} strokeOpacity="0.4" strokeWidth={width} />
            {pct !== null && pct > 0 && <path d={arc(start, start + pct * sweep, r)} fill="none" stroke={color} strokeWidth={width} />}
            {warn !== null && warn < max && <path d={arc(at(warn), at(crit !== null && crit > warn ? crit : max), r + width / 2 + 2.5)} fill="none" stroke={PLANT.warning} />}
            {crit !== null && crit < max && <path d={arc(at(crit), start + sweep, r + width / 2 + 2.5)} fill="none" stroke={PLANT.alarm} />}
            {cfg?.showTicks && Array.from({ length: 11 }, (_, i) => {
                const [x1, y1] = polar(start + (i / 10) * sweep, r - width / 2 - 1);
                const [x2, y2] = polar(start + (i / 10) * sweep, r - width / 2 - 5);
                return <line key={i} x1={x1} y1={y1} x2={x2} y2={y2} stroke={PLANT.line} strokeWidth="1" />;
            })}
            {cfg?.showMinMax && <>
                <text x={lx} y={ly + 8} textAnchor="middle" fontSize="9" fill={PLANT.muted}>{min}</text>
                <text x={hx} y={hy + 8} textAnchor="middle" fontSize="9" fill={PLANT.muted}>{max}</text>
            </>}
            <text x="50" y={50 + size * 0.34} textAnchor="middle" fontSize={size} className="font-mono" fontWeight="600" fill={PLANT.text}>{value}</text>
            <text x="50" y="96" textAnchor="middle" fontSize="11" fill={PLANT.muted}>{label}</text>
        </Sym>
    );
}

export function PipeSymbol({ color, pipeShape, cfg, flowOn, w, h }: {
    color: string; pipeShape?: string; cfg?: SynopticWidget['config']; flowOn?: boolean; w?: number; h?: number;
}) {
    const sw = Number(cfg?.strokeWidth ?? 20);
    const flowColor = cfg?.flowColor || PLANT.body;
    const shape = pipeShape || 'straight';
    const back = cfg?.flowDirection === 'left' || cfg?.flowDirection === 'up';
    const flow = (d: string, thick: number) => flowOn && (
        <path d={d} fill="none" stroke={flowColor} strokeWidth={Math.max(1.5, thick * 0.35)} strokeDasharray="8 8"
            style={{ animation: 'plant-flow 0.8s linear infinite', animationDirection: back ? 'reverse' : undefined }} />
    );

    // A straight pipe runs the whole length of its box. It was drawn in a
    // square viewBox fitted into the box, so a long thin pipe (120×14) came out
    // as a 14-pixel stub in the middle. The thickness stays what it was:
    // strokeWidth percent of the box's short side.
    if (shape === 'straight' && w && h && w !== h) {
        const horiz = w > h;
        const thick = Math.max(2, (sw / 100) * Math.min(w, h));
        const mid = (horiz ? h : w) / 2;
        const d = horiz ? `M 0 ${mid} L ${w} ${mid}` : `M ${mid} 0 L ${mid} ${h}`;
        return (
            <svg viewBox={`0 0 ${w} ${h}`} className="w-full h-full" preserveAspectRatio="none">
                <path d={d} fill="none" stroke={color} strokeWidth={thick} />
                {flow(d, thick)}
            </svg>
        );
    }

    const d = shape === 'corner' ? 'M 0 50 L 50 50 L 50 100'
        : shape === 'tee' ? 'M 0 50 L 100 50 M 50 0 L 50 50'
            : shape === 'cross' ? 'M 0 50 L 100 50 M 50 0 L 50 100' : 'M 0 50 L 100 50';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full" preserveAspectRatio="xMidYMid meet">
            <path d={d} fill="none" stroke={color} strokeWidth={sw} strokeLinejoin="round" />
            {flow(d, sw)}
        </svg>
    );
}
