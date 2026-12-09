import { useEffect, useRef, useState, useId } from 'react';
import { SynopticWidget } from '@/api/synoptics';
import { cn } from '@/lib/utils';
import { useTranslation } from 'react-i18next';
import HtmlWidget, { type HtmlBinding, type HtmlCommand, type HtmlCommandResult, type HtmlRequest, type HtmlRequestResult, valueLabel } from './HtmlWidget';
import { BoilerSymbol, ChillerSymbol, CoilSymbol, DamperSymbol, DuctSymbol, FilterSymbol, HumidifierSymbol, RecoverySymbol } from './HvacSymbols';
import { BreakerSymbol, BusbarSymbol, DisconnectorSymbol, LineSymbol, MeterSymbol, TransformerSymbol } from './ElectricalSymbols';
import { AglSymbol, BhsSymbol } from './AirportSymbols';
import { AIRPORT_COLORS, airportState } from '@/lib/airportState';
import { ELECTRICAL_COLORS, electricalState } from '@/lib/electricalState';

export interface LiveValue {
    value: unknown;
    quality: number;
    /** Epoch ms of the sample itself — NOT the render time. Undefined when the
     *  tag has never reported. Used to show how old the reading really is. */
    timestamp?: number;
}

const num = (v: unknown): number | null => {
    if (v === null || v === undefined || v === '') return null;
    if (typeof v === 'boolean') return v ? 1 : 0;
    // A BOOL can arrive as text from some drivers; "true" used to read as NaN,
    // so a running machine showed as stopped.
    if (typeof v === 'string') {
        const s = v.trim().toLowerCase();
        if (s === 'true' || s === 'on') return 1;
        if (s === 'false' || s === 'off') return 0;
    }
    const n = Number(v);
    return Number.isFinite(n) ? n : null;
};

/**
 * Whether a state tag reads as "on".
 *
 * With the default onValue (1) anything from 1 up is on: a BOOL, or a speed
 * where any running speed counts. An explicit other onValue is a state code
 * and must match exactly — with ">=" a state tag whose "running" is 2 showed
 * fault (3) as running, and onValue 0 made every value on.
 */
const isOn = (n: number | null, cfg: SynopticWidget['config']): boolean => {
    if (n === null) return false;
    const target = typeof cfg?.onValue === 'number' && Number.isFinite(cfg.onValue) ? cfg.onValue : 1;
    return target === 1 ? n >= 1 : n === target;
};

/** Decimal places that toFixed accepts. A -1 or 101 typed in the editor threw
 *  a RangeError and blanked the whole page, the operator's view included. */
const dp = (d: unknown, fallback = 1): number => {
    const n = Math.trunc(Number(d ?? fallback));
    return Number.isFinite(n) ? Math.min(10, Math.max(0, n)) : fallback;
};

// Resolve color for NUMERIC widgets: colorBands → warnAbove/critAbove → default
// If inAlarm: always returns '#ef4444' (red reserved for alarms)
const resolveNumericColor = (
    n: number | null,
    cfg: SynopticWidget['config'],
    inAlarm: boolean,
): string => {
    if (inAlarm) return '#ef4444';
    if (n === null) return '#64748b';
    const bands = cfg?.colorBands;
    if (bands && bands.length > 0) {
        const sorted = [...bands].sort((a, b) => b.above - a.above);
        for (const band of sorted) {
            if (n >= band.above) return band.color;
        }
        // Below every band: the widget's own colour. It used to be the same
        // grey as "no data", so a low reading looked like a missing one.
        return cfg?.color || '#10b981';
    }
    // Legacy warnAbove/critAbove
    if (cfg?.critAbove !== undefined && n >= cfg.critAbove) return '#ef4444';
    if (cfg?.warnAbove !== undefined && n >= cfg.warnAbove) return '#f59e0b';
    return cfg?.color || '#10b981';
};

// Resolve color for BINARY widgets
const resolveBinaryColor = (
    on: boolean,
    cfg: SynopticWidget['config'],
    inAlarm: boolean,
): string => {
    if (inAlarm) return '#ef4444';
    if (on) return cfg?.colorOn ?? cfg?.color ?? '#10b981';
    return cfg?.colorOff ?? '#475569';
};

/**
 * The largest font size at which `text` still fits the box.
 *
 * Widgets used to take fontSize at its word. The clock did it with no guard at
 * all and ran its digits outside the widget; the value readout clipped instead,
 * which on a plant screen is worse than small — a reading cut from 12345 to
 * 1234 is not obviously wrong, it is just wrong.
 *
 * charRatio is the advance width of a character as a fraction of the em: 0.62
 * for the monospace stacks browsers pick, less for proportional text.
 */
const fitFontSize = (
    text: string,
    boxW: number,
    boxH: number,
    requested: number,
    charRatio = 0.62,
    minSize = 8,
): number => {
    const chars = Math.max(1, text.length);
    return Math.max(minSize, Math.min(requested, boxW / (chars * charRatio), boxH));
};

// ── Industrial SVG symbols ──────────────────────────────────────────────────

function TankSymbol({ pct, color, horizontal }: { pct: number; color: string; horizontal?: boolean }) {
    const clamped = Math.max(0, Math.min(100, pct));
    if (horizontal) {
        const fillW = (clamped / 100) * 84;
        return (
            <svg viewBox="0 0 120 50" className="w-full h-full" preserveAspectRatio="none">
                <rect x="8" y="4" width="104" height="42" rx="8" fill="#1e293b" stroke="#475569" strokeWidth="3" />
                <rect x="11" y="7" width={fillW} height="36" rx="5" fill={color} opacity="0.85" />
                <line x1="47" y1="4" x2="47" y2="46" stroke="#475569" strokeWidth="1" opacity="0.4" />
                <line x1="73" y1="4" x2="73" y2="46" stroke="#475569" strokeWidth="1" opacity="0.4" />
            </svg>
        );
    }
    const fillH = (clamped / 100) * 84;
    return (
        <svg viewBox="0 0 100 120" className="w-full h-full" preserveAspectRatio="none">
            <rect x="14" y="8" width="72" height="104" rx="10" fill="#1e293b" stroke="#475569" strokeWidth="3" />
            <rect x="17" y={11 + (84 - fillH)} width="66" height={fillH} rx="6" fill={color} opacity="0.85" />
            <line x1="14" y1="50" x2="86" y2="50" stroke="#475569" strokeWidth="1" opacity="0.4" />
            <line x1="14" y1="71" x2="86" y2="71" stroke="#475569" strokeWidth="1" opacity="0.4" />
        </svg>
    );
}

function PumpSymbol({ on, color, spinSpeed }: { on: boolean; color: string; spinSpeed?: string }) {
    const dur = spinSpeed === 'slow' ? '4s' : spinSpeed === 'fast' ? '0.8s' : '2s';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <circle cx="50" cy="50" r="38" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <g style={on ? { transformOrigin: '50px 50px', animation: `spin ${dur} linear infinite` } : {}}>
                <polygon points="50,22 50,78 78,50" fill={on ? color : '#64748b'} />
            </g>
            <rect x="2" y="44" width="16" height="12" fill="#475569" />
            <rect x="82" y="44" width="16" height="12" fill="#475569" />
            <style>{`@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }`}</style>
        </svg>
    );
}

function ValveSymbol({ open, color, valveType, positionPct }: { open: boolean; color: string; valveType?: string; positionPct?: number | null }) {
    const c = open ? color : '#ef4444';
    const pct = positionPct !== null && positionPct !== undefined ? Math.max(0, Math.min(100, positionPct)) : (open ? 100 : 0);
    if (valveType === 'ball') {
        return (
            <svg viewBox="0 0 100 100" className="w-full h-full">
                <rect x="2" y="42" width="20" height="16" fill="#475569" />
                <rect x="78" y="42" width="20" height="16" fill="#475569" />
                <circle cx="50" cy="50" r="24" fill="#1e293b" stroke={c} strokeWidth="4" />
                <rect x="40" y="40" width="20" height="20" rx="3" fill={c} opacity={0.5 + pct / 200} />
                <rect x="46" y="14" width="8" height="20" fill="#475569" />
                <rect x="34" y="8" width="32" height="8" rx="3" fill={c} />
            </svg>
        );
    }
    if (valveType === 'gate') {
        return (
            <svg viewBox="0 0 100 100" className="w-full h-full">
                <rect x="2" y="42" width="22" height="16" fill="#475569" />
                <rect x="76" y="42" width="22" height="16" fill="#475569" />
                <rect x="22" y="28" width="56" height="44" rx="4" fill="#1e293b" stroke={c} strokeWidth="3" />
                <rect x="26" y={28 + (44 - 44 * pct / 100)} width="48" height={44 * pct / 100} rx="2" fill={c} opacity="0.7" />
                <rect x="46" y="8" width="8" height="24" fill="#475569" />
            </svg>
        );
    }
    // butterfly (default)
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="2" y="42" width="20" height="16" fill="#475569" />
            <rect x="78" y="42" width="20" height="16" fill="#475569" />
            <polygon points="22,30 50,50 22,70" fill={c} stroke="#0f172a" strokeWidth="2" />
            <polygon points="78,30 50,50 78,70" fill={c} stroke="#0f172a" strokeWidth="2" />
            <rect x="46" y="14" width="8" height="20" fill="#475569" />
            <rect x="34" y="8" width="32" height="8" rx="3" fill={c} />
        </svg>
    );
}

function MotorSymbol({ on, color, showStatus }: { on: boolean; color: string; showStatus?: boolean }) {
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="12" y="28" width="64" height="44" rx="6" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <text x="44" y="58" textAnchor="middle" fontSize="28" fontWeight="bold" fill={on ? color : '#64748b'}>M</text>
            <rect x="76" y="40" width="14" height="20" fill="#475569" />
            <circle cx="44" cy="80" r="5" fill={on ? color : '#64748b'} className={on ? 'animate-pulse' : ''} />
            {showStatus && (
                <text x="50" y="95" textAnchor="middle" fontSize="8" fill={on ? color : '#64748b'}>{on ? 'RUN' : 'STOP'}</text>
            )}
        </svg>
    );
}

// ── More plant symbols ──────────────────────────────────────────────────────
// Drawn and animated like the pump: the colour follows the running state, and
// the moving part only moves while the tag says the machine runs, so a stopped
// fan on the mimic is a stopped fan in the plant.

const SPIN_CSS = `@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
@keyframes belt { from { stroke-dashoffset: 0; } to { stroke-dashoffset: -20; } }`;

function FanSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <circle cx="50" cy="50" r="42" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <g style={on ? { transformOrigin: '50px 50px', animation: 'spin 1s linear infinite' } : {}}>
                {[0, 120, 240].map((a) => (
                    <ellipse key={a} cx="50" cy="28" rx="9" ry="20" fill={c} transform={`rotate(${a} 50 50)`} />
                ))}
            </g>
            <circle cx="50" cy="50" r="6" fill="#0f172a" stroke={c} strokeWidth="2" />
            <style>{SPIN_CSS}</style>
        </svg>
    );
}

function ConveyorSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 160 60" className="w-full h-full" preserveAspectRatio="none">
            <rect x="14" y="16" width="132" height="28" rx="14" fill="#1e293b" stroke={c} strokeWidth="3"
                strokeDasharray="10 10" style={on ? { animation: 'belt 0.6s linear infinite' } : {}} />
            {[30, 80, 130].map((x) => (
                <g key={x} style={on ? { transformOrigin: `${x}px 30px`, animation: 'spin 1.2s linear infinite' } : {}}>
                    <circle cx={x} cy="30" r="9" fill="#0f172a" stroke={c} strokeWidth="2" />
                    <line x1={x} y1="22" x2={x} y2="38" stroke={c} strokeWidth="2" />
                </g>
            ))}
            <line x1="14" y1="54" x2="146" y2="54" stroke="#475569" strokeWidth="3" />
            <style>{SPIN_CSS}</style>
        </svg>
    );
}

function MixerSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 120" className="w-full h-full">
            <rect x="40" y="2" width="20" height="14" rx="2" fill="#475569" />
            <text x="50" y="13" textAnchor="middle" fontSize="9" fontWeight="bold" fill="#0f172a">M</text>
            <path d="M14 22 H86 V96 Q86 114 68 114 H32 Q14 114 14 96 Z" fill="#1e293b" stroke="#475569" strokeWidth="3" />
            <line x1="50" y1="16" x2="50" y2="92" stroke={c} strokeWidth="4" />
            <g style={on ? { transformOrigin: '50px 92px', animation: 'spin 1.4s linear infinite' } : {}}>
                <rect x="30" y="88" width="40" height="8" rx="3" fill={c} />
            </g>
            <style>{SPIN_CSS}</style>
        </svg>
    );
}

function CompressorSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <circle cx="50" cy="50" r="38" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4"
                className={on ? 'animate-pulse' : ''} />
            <line x1="22" y1="28" x2="78" y2="40" stroke={c} strokeWidth="4" />
            <line x1="22" y1="72" x2="78" y2="60" stroke={c} strokeWidth="4" />
            <rect x="2" y="44" width="14" height="12" fill="#475569" />
            <rect x="84" y="44" width="14" height="12" fill="#475569" />
        </svg>
    );
}

function HeaterSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="10" y="20" width="80" height="60" rx="6" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <path d="M18 50 L28 34 L38 66 L48 34 L58 66 L68 34 L78 66 L84 50" fill="none" stroke={c} strokeWidth="4"
                strokeLinejoin="round" className={on ? 'animate-pulse' : ''}
                style={on ? { filter: `drop-shadow(0 0 4px ${color})` } : {}} />
        </svg>
    );
}

function SiloSymbol({ pct, color }: { pct: number; color: string }) {
    // Body 10..80, cone 80..112. The fill is clipped to the silo's outline.
    const top = 112 - (Math.max(0, Math.min(100, pct)) / 100) * 102;
    const clipId = `silo-${useId().replace(/:/g, '')}`;
    return (
        <svg viewBox="0 0 100 120" className="w-full h-full" preserveAspectRatio="none">
            <defs>
                <clipPath id={clipId}><path d="M18 10 H82 V80 L56 112 H44 L18 80 Z" /></clipPath>
            </defs>
            <path d="M18 10 H82 V80 L56 112 H44 L18 80 Z" fill="#1e293b" />
            <rect x="0" y={top} width="100" height={120 - top} fill={color} opacity="0.85" clipPath={`url(#${clipId})`} />
            <path d="M18 10 H82 V80 L56 112 H44 L18 80 Z" fill="none" stroke="#475569" strokeWidth="3" />
            <path d="M18 10 Q50 -2 82 10" fill="#1e293b" stroke="#475569" strokeWidth="3" />
        </svg>
    );
}

function GaugeSymbol({ n, min, max, color, label, decimals, cfg }: {
    n: number | null; min: number; max: number; color: string; label: string; decimals?: number;
    cfg?: SynopticWidget['config'];
}) {
    const range = max - min || 1;
    const pct = n === null ? 0 : Math.max(0, Math.min(1, (n - min) / range));
    const startA = 135, sweep = 270;
    const endA = startA + pct * sweep;
    const polar = (a: number, r: number) => {
        const rad = (a * Math.PI) / 180;
        return [50 + r * Math.cos(rad), 50 + r * Math.sin(rad)];
    };
    const arc = (a0: number, a1: number, r: number) => {
        const [x0, y0] = polar(a0, r);
        const [x1, y1] = polar(a1, r);
        const large = a1 - a0 > 180 ? 1 : 0;
        return `M ${x0} ${y0} A ${r} ${r} 0 ${large} 1 ${x1} ${y1}`;
    };
    const aw = cfg?.arcWidth ?? 9;
    const showTicks = cfg?.showTicks;
    const showMinMax = cfg?.showMinMax;
    const ticks = showTicks ? Array.from({ length: 11 }, (_, i) => i / 10) : [];
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <path d={arc(startA, startA + sweep, 38)} fill="none" stroke="#334155" strokeWidth={aw} strokeLinecap="round" />
            {n !== null && <path d={arc(startA, endA, 38)} fill="none" stroke={color} strokeWidth={aw} strokeLinecap="round" />}
            {ticks.map((t, i) => {
                const a = startA + t * sweep;
                const [x1, y1] = polar(a, 32);
                const [x2, y2] = polar(a, 38);
                return <line key={i} x1={x1} y1={y1} x2={x2} y2={y2} stroke="#475569" strokeWidth="1" />;
            })}
            {showMinMax && <>
                <text x={polar(startA, 28)[0]} y={polar(startA, 28)[1]} textAnchor="middle" fontSize="7" fill="#94a3b8">{min}</text>
                <text x={polar(startA + sweep, 28)[0]} y={polar(startA + sweep, 28)[1]} textAnchor="middle" fontSize="7" fill="#94a3b8">{max}</text>
            </>}
            <text x="50" y="52" textAnchor="middle" fontSize="20" fontWeight="bold" fill="#e2e8f0">
                {n === null ? '—' : n.toFixed(dp(decimals))}
            </text>
            <text x="50" y="68" textAnchor="middle" fontSize="9" fill="#94a3b8">{label}</text>
        </svg>
    );
}

function BargraphSymbol({ pct, color, vertical, showBarValue, value, decimals, unit }: {
    pct: number; color: string; vertical: boolean;
    showBarValue?: boolean; value?: number | null; decimals?: number; unit?: string;
}) {
    const clamped = Math.max(0, Math.min(100, pct));
    const txt = showBarValue && value !== null && value !== undefined
        ? `${value.toFixed(dp(decimals))}${unit ? ` ${unit}` : ''}` : '';
    return vertical ? (
        <svg viewBox="0 0 30 100" className="w-full h-full" preserveAspectRatio="none">
            <rect x="4" y="2" width="22" height="96" rx="4" fill="#1e293b" stroke="#475569" strokeWidth="2" />
            <rect x="6" y={2 + (96 - (clamped / 100) * 92)} width="18" height={(clamped / 100) * 92} rx="2" fill={color} opacity="0.9" />
            {txt && <text x="15" y="52" textAnchor="middle" fontSize="6" fill="#e2e8f0" transform="rotate(-90,15,52)">{txt}</text>}
        </svg>
    ) : (
        <svg viewBox="0 0 100 30" className="w-full h-full" preserveAspectRatio="none">
            <rect x="2" y="4" width="96" height="22" rx="4" fill="#1e293b" stroke="#475569" strokeWidth="2" />
            <rect x="4" y="6" width={(clamped / 100) * 92} height="18" rx="2" fill={color} opacity="0.9" />
            {txt && <text x="50" y="19" textAnchor="middle" fontSize="8" fill="#e2e8f0">{txt}</text>}
        </svg>
    );
}

function PipeSymbol({ color, pipeShape, cfg, flowOn, w, h }: {
    color: string; pipeShape?: string; cfg?: SynopticWidget['config']; flowOn?: boolean; w?: number; h?: number;
}) {
    const stroke = color || '#475569';
    const sw = cfg?.strokeWidth ?? 20;
    const flowColor = cfg?.flowColor || '#ffffff';
    const shape = pipeShape || 'straight';
    const animDir = cfg?.flowDirection ?? 'right';
    const animOffset = animDir === 'left' || animDir === 'up' ? '0;20' : '20;0';
    // The name carries the direction: two corner pipes flowing opposite ways
    // shared one @keyframes name and the last one drawn won.
    const animId = `flow-${shape}-${animDir}`;

    const flowPath = (() => {
        if (shape === 'corner') return 'M 0 50 L 50 50 L 50 100';
        if (shape === 'tee') return 'M 0 50 L 100 50 M 50 0 L 50 50';
        if (shape === 'cross') return 'M 0 50 L 100 50 M 50 0 L 50 100';
        return 'M 0 50 L 100 50';
    })();

    // A straight pipe runs the whole length of its box. It was drawn in a
    // square viewBox fitted into the box, so a long thin pipe (120×14) came out
    // as a 14-pixel stub in the middle. The thickness stays what it was:
    // strokeWidth percent of the box's short side.
    if (shape === 'straight' && w && h && w !== h) {
        const horiz = w > h;
        const len = horiz ? w : h;
        const thick = Math.max(2, (sw / 100) * Math.min(w, h));
        const mid = (horiz ? h : w) / 2;
        const d = horiz ? `M 0 ${mid} L ${len} ${mid}` : `M ${mid} 0 L ${mid} ${len}`;
        const pipeId = `pipe-${animDir}`;
        return (
            <svg viewBox={`0 0 ${w} ${h}`} className="w-full h-full" preserveAspectRatio="none">
                <path d={d} fill="none" stroke={stroke} strokeWidth={thick} strokeLinecap="round" />
                {flowOn && (
                    <>
                        <style>{`@keyframes ${pipeId} { from { stroke-dashoffset: ${animOffset.split(';')[0]}; } to { stroke-dashoffset: ${animOffset.split(';')[1]}; } }`}</style>
                        <path d={d} fill="none" stroke={flowColor} strokeWidth={thick * 0.4}
                            strokeDasharray="8 8" strokeLinecap="round" opacity="0.7"
                            style={{ animation: `${pipeId} 0.8s linear infinite` }} />
                    </>
                )}
            </svg>
        );
    }

    return (
        <svg viewBox="0 0 100 100" className="w-full h-full" preserveAspectRatio="xMidYMid meet">
            {shape === 'corner' && <path d="M 0 50 L 50 50 L 50 100" fill="none" stroke={stroke} strokeWidth={sw} strokeLinecap="round" />}
            {shape === 'tee' && <path d="M 0 50 L 100 50 M 50 0 L 50 50" fill="none" stroke={stroke} strokeWidth={sw} strokeLinecap="round" />}
            {shape === 'cross' && <path d="M 0 50 L 100 50 M 50 0 L 50 100" fill="none" stroke={stroke} strokeWidth={sw} strokeLinecap="round" />}
            {shape === 'straight' && <rect x="0" y={50 - sw / 2} width="100" height={sw} rx={sw / 2} fill={stroke} />}
            {flowOn && (
                <>
                    <style>{`@keyframes ${animId} { from { stroke-dashoffset: ${animOffset.split(';')[0]}; } to { stroke-dashoffset: ${animOffset.split(';')[1]}; } }`}</style>
                    <path d={flowPath} fill="none" stroke={flowColor} strokeWidth={sw * 0.4}
                        strokeDasharray="8 8" strokeLinecap="round" opacity="0.7"
                        style={{ animation: `${animId} 0.8s linear infinite` }} />
                </>
            )}
        </svg>
    );
}

function ButtonWidget({ widget, active, color, preview, stateKnown, onWrite, onNavigate }: {
    widget: SynopticWidget; active: boolean; color: string;
    preview: boolean;
    /** The tag's state is known (a value of good quality). */
    stateKnown: boolean;
    onWrite?: (v: number) => Promise<void>;
    onNavigate?: () => void;
}) {
    const { t } = useTranslation();
    const [sending, setSending] = useState(false);
    const [feedback, setFeedback] = useState<'ok' | 'err' | null>(null);
    const [confirmPending, setConfirmPending] = useState(false);
    const cfg = widget.config || {};
    const isPreview = preview;
    const isMomentary = !!cfg.momentary;
    // A toggle writes the opposite of what it reads. With no reading (no data,
    // bad quality) it wrote Start to a machine that might already be running.
    const blocked = !isPreview && !isMomentary && !!onWrite && !stateKnown;
    // Momentary: the OFF write must follow the ON write, and must happen
    // however the press ends. pressed says whether an ON went out unanswered.
    const pressed = useRef(false);
    const chain = useRef<Promise<unknown>>(Promise.resolve());
    const bShape = cfg.buttonShape as string | undefined;
    const radius = bShape === 'rect' ? 2 : bShape === 'circle' ? '50%' : 6;

    const doWrite = async (value: number) => {
        if (!onWrite || isPreview) return;
        setSending(true);
        try {
            await onWrite(value);
            setFeedback('ok');
        } catch {
            setFeedback('err');
        } finally {
            setSending(false);
            setTimeout(() => setFeedback(null), 1500);
        }
    };

    const getWriteVal = () => active ? (cfg.writeOffValue ?? 0) : (cfg.writeValue ?? 1);

    const handleClick = async (e: React.MouseEvent) => {
        e.stopPropagation();
        if (isMomentary) return;
        if (!onWrite && onNavigate) { if (!isPreview) onNavigate(); return; }
        if (!onWrite || isPreview || blocked) return;
        if (cfg.requireConfirm && !confirmPending) { setConfirmPending(true); return; }
        setConfirmPending(false);
        await doWrite(getWriteVal());
    };

    const handlePointerDown = (e: React.PointerEvent) => {
        e.stopPropagation();
        if (!isMomentary || isPreview || !onWrite || pressed.current) return;
        (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
        pressed.current = true;
        chain.current = chain.current.then(() => doWrite(cfg.writeValue ?? 1));
    };
    // Release, cancel (a touch turned into a scroll) and a lost capture (the
    // window lost focus) all end the press. Only pointerup used to, and the
    // button was disabled while the ON write was in flight, so a release could
    // be missed altogether: a jog output stayed on.
    const release = (e: React.PointerEvent) => {
        e.stopPropagation();
        if (!isMomentary || !pressed.current) return;
        pressed.current = false;
        chain.current = chain.current.then(() => doWrite(cfg.writeOffValue ?? 0));
    };

    const borderColor = active ? color : '#475569';
    const bgColor = active ? `${color}22` : 'rgba(15,23,42,0.8)';
    const textColor = active ? color : '#94a3b8';

    if (confirmPending && !isMomentary) {
        const confirmMsg = cfg.confirmText || t('synopticWidget.confirm_default');
        return (
            <div style={{ width: '100%', height: '100%', display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', gap: 4, borderRadius: radius, border: '2px solid #f59e0b', background: 'rgba(245,158,11,0.1)' }}>
                <span style={{ fontSize: 9, color: '#f59e0b', fontWeight: 600 }}>{confirmMsg}</span>
                <div style={{ display: 'flex', gap: 4 }}>
                    <button type="button" style={{ fontSize: 9, padding: '2px 8px', borderRadius: 4, background: '#10b981', color: 'white', border: 'none', cursor: 'pointer' }}
                        disabled={sending}
                        onClick={(e) => { e.stopPropagation(); if (sending) return; setConfirmPending(false); void doWrite(getWriteVal()); }}>{t('common.yes')}</button>
                    <button type="button" style={{ fontSize: 9, padding: '2px 8px', borderRadius: 4, background: '#475569', color: 'white', border: 'none', cursor: 'pointer' }}
                        onClick={(e) => { e.stopPropagation(); setConfirmPending(false); }}>{t('common.no')}</button>
                </div>
            </div>
        );
    }

    const iconMap: Record<string, string> = { play: '▶', stop: '■', power: '⏻', reset: '↺' };
    const iconChar = cfg.buttonIcon ? (iconMap[cfg.buttonIcon as string] ?? '') : '';

    return (
        <button onClick={handleClick} onPointerDown={handlePointerDown} onPointerUp={release}
            onPointerCancel={release} onLostPointerCapture={release}
            // A momentary button is never disabled mid-press: a disabled
            // control may not get the pointerup that sends OFF.
            disabled={isPreview || blocked || (sending && !isMomentary)}
            title={blocked ? t('synopticWidget.state_unknown') : undefined}
            className={cn('w-full h-full flex flex-col items-center justify-center gap-0.5 border-2 transition-all duration-150 font-medium select-none touch-none',
                !isPreview && !sending && !blocked && 'hover:brightness-110 active:scale-95',
                (sending || blocked) && 'opacity-60')}
            style={{ borderColor, background: bgColor, color: textColor, fontSize: cfg.fontSize ?? 13, borderRadius: radius }}>
            {feedback === 'ok' ? <span className="text-emerald-400 text-xs">✓</span>
                : feedback === 'err' ? <span className="text-red-400 text-xs">✗</span>
                : <>
                    {iconChar && <span style={{ fontSize: '1.2em' }}>{iconChar}</span>}
                    <span className="truncate px-1 leading-tight">{widget.label || t('synopticWidget.button_default')}</span>
                    {!isPreview && onWrite && <span className="text-[9px] opacity-60 leading-tight">{stateKnown ? (active ? 'ON' : 'OFF') : '?'}</span>}
                </>}
        </button>
    );
}

function ClockWidget({ widget }: { widget: SynopticWidget }) {
    const { i18n } = useTranslation();
    const cfg = widget.config ?? {};
    const [now, setNow] = useState(new Date());
    useEffect(() => {
        const id = setInterval(() => setNow(new Date()), 1000);
        return () => clearInterval(id);
    }, []);
    const use12h = cfg.clockFormat === '12h';
    const timeStr = now.toLocaleTimeString(use12h ? 'en-US' : i18n.language, {
        hour: '2-digit', minute: '2-digit', second: '2-digit',
        hour12: use12h,
    });
    const dateStr = now.toLocaleDateString(i18n.language, { weekday: 'short', day: '2-digit', month: '2-digit', year: '2-digit' });
    const showDate = cfg.showDate !== false;
    const textColor = cfg.color || '#e2e8f0';

    // Fit the text to the box instead of assuming it fits.
    //
    // The default was a fixed 22px in a 130x56 widget. "14:32:05" is eight
    // monospace characters — about 106px — so it just fitted; switch to 12-hour
    // and it becomes "02:32:05 PM", eleven characters and 145px, which ran
    // straight out of the widget. Raising fontSize did the same at any format.
    //
    // 0.62em is the advance width of a digit in the monospace stacks browsers
    // pick, and the height budget leaves room for the date line underneath.
    const padding = 16;
    const usableW = Math.max(24, widget.w - padding);
    const usableH = Math.max(16, widget.h - (showDate ? 18 : 8));
    const timeSize = fitFontSize(timeStr, usableW, usableH * (showDate ? 0.62 : 0.9),
        (cfg.fontSize as number) ?? 22);
    const dateSize = fitFontSize(dateStr, usableW, timeSize * 0.5,
        Math.round(timeSize * 0.5), 0.58);

    return (
        <div className="w-full h-full flex flex-col items-center justify-center overflow-hidden
                        bg-slate-900/80 border border-slate-700 rounded-md px-2">
            <span style={{
                fontSize: timeSize, color: textColor, fontFamily: 'monospace',
                fontWeight: 700, lineHeight: 1.1, whiteSpace: 'nowrap',
            }}>{timeStr}</span>
            {showDate && (
                <span style={{
                    fontSize: dateSize, color: '#94a3b8', marginTop: 2, whiteSpace: 'nowrap',
                }}>{dateStr}</span>
            )}
        </div>
    );
}

function SetpointWidget({ widget, live, preview, onWrite, onRelease }: {
    widget: SynopticWidget; live?: LiveValue; preview: boolean; onWrite?: (v: number) => Promise<void>;
    /** BACnet: give the command back (the point returns to a lower priority). */
    onRelease?: () => Promise<void>;
}) {
    const { t } = useTranslation();
    const cfg = widget.config ?? {};
    const current = num(live?.value);
    const [input, setInput] = useState('');
    const [sending, setSending] = useState(false);
    const [feedback, setFeedback] = useState<'ok' | 'err' | null>(null);
    const [confirmPending, setConfirmPending] = useState<number | null>(null);
    const [errMsg, setErrMsg] = useState<string | null>(null);
    const isPreview = preview;
    const lim = (v: unknown): number | undefined => (typeof v === 'number' && Number.isFinite(v) ? v : undefined);
    const spMin = lim(cfg.spMin), spMax = lim(cfg.spMax);

    const doWrite = async (v: number) => {
        if (!onWrite || sending) return;
        setSending(true);
        setErrMsg(null);
        try {
            await onWrite(v);
            setInput('');
            setFeedback('ok');
        } catch (e) {
            // Say why: a bare ✗ left the operator guessing whether the PLC
            // refused, the permission was missing, or the network failed.
            const ax = e as { response?: { data?: { error?: string } }; message?: string };
            setErrMsg(ax.response?.data?.error ?? ax.message ?? null);
            setFeedback('err');
        } finally {
            setSending(false);
            setConfirmPending(null);
            setTimeout(() => setFeedback(null), 1500);
        }
    };

    const handleSend = async () => {
        if (!onWrite || isPreview) return;
        const v = parseFloat(input);
        if (!Number.isFinite(v)) return;
        // Limits that are not numbers are ignored rather than compared: NaN
        // made every comparison false, so a broken limit let any value through.
        if ((spMin !== undefined && v < spMin) || (spMax !== undefined && v > spMax)) {
            setErrMsg(t('synopticWidget.out_of_range', { min: spMin ?? '—', max: spMax ?? '—' }));
            setFeedback('err'); setTimeout(() => setFeedback(null), 2500); return;
        }
        if (cfg.confirmWrite) { setConfirmPending(v); return; }
        await doWrite(v);
    };

    const rangeHint = (spMin !== undefined || spMax !== undefined)
        ? `[${spMin ?? '—'} … ${spMax ?? '—'}]`
        : null;

    return (
        // relative: the confirmation overlay below is absolute and must cover
        // this widget, not whatever positioned ancestor happens to be above it.
        <div className="relative w-full h-full flex flex-col items-center justify-center gap-1 bg-slate-900/80 border border-slate-700 rounded-md px-2 overflow-hidden">
            {confirmPending !== null && (
                <div className="absolute inset-0 z-10 flex flex-col items-center justify-center gap-1 bg-slate-950/95 rounded-md px-2">
                    <span className="text-[10px] text-amber-400 text-center">{t('synopticWidget.confirm_write', { value: `${confirmPending}${cfg.unit ? ` ${cfg.unit}` : ''}` })}</span>
                    <div className="flex gap-1">
                        <button type="button" disabled={sending} onClick={() => void doWrite(confirmPending)} className="h-5 px-2 text-[10px] rounded bg-green-600 text-white disabled:opacity-50">✓ {t('common.yes')}</button>
                        <button type="button" onClick={() => setConfirmPending(null)} className="h-5 px-2 text-[10px] rounded bg-slate-600 text-white">✗ {t('common.no')}</button>
                    </div>
                </div>
            )}
            {widget.label && <span className="text-[10px] text-slate-400 truncate w-full text-center">{widget.label}</span>}
            <span className="text-xs text-slate-400">
                PV: <span className="text-slate-200 font-mono">
                    {current !== null ? current.toFixed(dp(cfg.decimals)) : '—'}{cfg.unit ? ` ${cfg.unit}` : ''}
                </span>
            </span>
            {feedback === 'err' && errMsg
                ? <span className="text-[9px] text-red-400 truncate w-full text-center" title={errMsg}>{errMsg}</span>
                : rangeHint && <span className="text-[9px] text-slate-500">{rangeHint}</span>}
            <div className="flex gap-1 w-full">
                <input type="number"
                    value={input}
                    onChange={e => setInput(e.target.value)}
                    disabled={isPreview || sending}
                    step={cfg.spStep ?? 1 as number}
                    min={spMin}
                    max={spMax}
                    onKeyDown={e => { if (e.key === 'Enter') void handleSend(); }}
                    className="flex-1 h-9 sm:h-6 bg-slate-800 border border-slate-600 rounded text-xs text-center text-white px-1 min-w-0"
                    placeholder={cfg.unit ? String(cfg.unit) : 'SP'} />
                <button type="button" onClick={() => void handleSend()}
                    disabled={isPreview || sending || input === ''}
                    className="h-9 sm:h-6 px-2 text-xs rounded bg-primary text-primary-foreground disabled:opacity-40 shrink-0">
                    {feedback === 'ok' ? '✓' : feedback === 'err' ? '✗' : sending ? '…' : '↵'}
                </button>
            </div>
            {onRelease && !isPreview && (
                <button type="button" disabled={sending}
                    onClick={() => {
                        setSending(true);
                        onRelease().then(() => setFeedback('ok'), (e: unknown) => {
                            const ax = e as { response?: { data?: { error?: string } }; message?: string };
                            setErrMsg(ax.response?.data?.error ?? ax.message ?? null);
                            setFeedback('err');
                        }).finally(() => { setSending(false); setTimeout(() => setFeedback(null), 1500); });
                    }}
                    className="text-[9px] text-slate-400 hover:text-slate-200 underline disabled:opacity-40">
                    {t('synopticWidget.release')}
                </button>
            )}
        </div>
    );
}

function ImageWidget({ cfg }: { cfg: SynopticWidget['config'] }) {
    const { t } = useTranslation();
    const url = cfg?.imageUrl;
    const opacity = cfg?.opacity !== undefined ? cfg.opacity / 100 : 1;
    if (!url) {
        return (
            <div style={{ width: '100%', height: '100%', display: 'flex', alignItems: 'center', justifyContent: 'center', border: '2px dashed #475569', borderRadius: 4, background: 'rgba(15,23,42,0.5)' }}>
                <span style={{ fontSize: 11, color: '#64748b' }}>{t('synopticWidget.image_placeholder')}</span>
            </div>
        );
    }
    return (
        <img src={url} alt=""
            style={{ width: '100%', height: '100%', objectFit: (cfg?.imageObjectFit as 'fill' | 'contain' | 'cover') ?? 'fill', display: 'block', opacity }}
            draggable={false} />
    );
}

// ── Widget dispatcher ───────────────────────────────────────────────────────

interface WidgetProps {
    widget: SynopticWidget;
    live?: LiveValue;
    /** All live values on the canvas, for multi-tag widgets (html). */
    liveMap?: Map<number, LiveValue>;
    onWrite?: (value: number) => Promise<void>;
    inAlarm?: boolean;
    liveSecondary?: LiveValue;
    onNavigate?: () => void;
    /** html widgets: alarm state (ACTIVE / ACKNOWLEDGED) and value labels by
     *  tag, and how to carry out the page's commands. */
    alarmStates?: Map<number, string>;
    valueLabels?: Map<number, Record<string, string> | undefined>;
    onHtmlCommand?: (binding: HtmlBinding, command: HtmlCommand) => Promise<HtmlCommandResult>;
    /** html widgets: the page's history, alarm and acknowledge requests, and
     *  a counter bumped whenever an alarm of the synoptic changes. */
    onHtmlRequest?: (request: HtmlRequest) => Promise<HtmlRequestResult>;
    alarmRevision?: number;
    /** Gives back a BACnet command on the widget's tag; offered by setpoint
     *  and button widgets when set. */
    onRelease?: () => Promise<void>;
    /**
     * Drawing the widget for the editor or the palette, with sample values.
     * Omitted, it is inferred from the absence of a live value — which is why
     * it is passed explicitly now: a pipe or a label has no main tag, so in
     * the operator's view it was taken for a preview, its flow never animated
     * and its {{value}} was never filled in.
     */
    preview?: boolean;
}

// Widgets whose drawing already says what the reading is worth, or that show
// no reading at all.
const SHOWS_OWN_QUALITY = new Set(['value', 'setpoint', 'label', 'clock', 'image', 'pipe', 'button', 'html']);

export function SynopticWidgetView(props: WidgetProps) {
    const { t } = useTranslation();
    const { widget, live } = props;
    const isPreview = props.preview ?? live === undefined;
    const body = <WidgetBody {...props} preview={isPreview} />;
    // A symbol drawn from a bad or missing reading must not look like the
    // plant. A pump fed {v:1, q:2} spun green as RUN, and a tank at q:3 showed
    // its last level in the normal colour: 18 of the 20 widget types ignored
    // the quality the value widget already showed.
    if (isPreview || widget.tagId == null || live === undefined || SHOWS_OWN_QUALITY.has(widget.type)) return body;
    const bad = live.quality >= 2;
    const uncertain = live.quality === 1;
    if (!bad && !uncertain) return body;
    return (
        <div className="relative w-full h-full" title={t(bad ? 'synopticWidget.quality_bad' : 'synopticWidget.quality_uncertain')}>
            <div className="w-full h-full" style={{ filter: bad ? 'grayscale(1) opacity(.45)' : 'saturate(.5) opacity(.8)' }}>{body}</div>
            <span className={cn('absolute top-0 left-0 rounded px-1 text-[8px] font-bold uppercase leading-tight',
                bad ? 'bg-red-600/90 text-white' : 'bg-amber-500/90 text-black')}>
                {bad ? t('synopticWidget.quality_bad') : '?'}
            </span>
        </div>
    );
}

function WidgetBody({ widget, live, liveMap, onWrite, inAlarm, liveSecondary, onNavigate, preview, alarmStates, valueLabels, onHtmlCommand, onHtmlRequest, alarmRevision, onRelease }: WidgetProps & { preview: boolean }) {
    const { t, i18n } = useTranslation();
    const cfg = widget.config || {};
    const n = num(live?.value);
    const badQuality = live !== undefined && live.quality >= 2;
    // Quality 1 is UNCERTAIN (stale OPC-UA sample, partially-failed Modbus read).
    // It used to render as an ordinary trustworthy number here, even though the
    // tag list shows it with a yellow dot — so the same reading looked suspect
    // on one screen and perfectly normal on the SCADA mimic the operator watches.
    const uncertainQuality = live !== undefined && live.quality === 1;
    const alarm = inAlarm ?? false;
    const blinkClass = alarm && cfg.blinkOnAlarm ? 'animate-pulse' : '';

    switch (widget.type) {
        case 'value': {
            const color = resolveNumericColor(n, cfg, alarm);
            const decimals = dp(cfg.decimals);
            const noDataText = (cfg.noDataText as string | undefined) ?? '—';
            // A multi-state or binary point shows its state's name ("Comfort")
            // where the tag has one, not the number.
            const stateText = widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null;
            const txt = stateText ?? (n === null ? (preview ? '123.4' : noDataText) : n.toFixed(decimals));
            const prefix = cfg.prefix as string | undefined;
            const n2 = num(liveSecondary?.value);
            const bgColor = (cfg.bgColor as string | undefined) ?? undefined;
            const borderColor = alarm ? '#ef4444' : undefined;
            return (
                <div className={cn('w-full h-full flex flex-col items-center justify-center rounded-md border border-slate-700 px-2 overflow-hidden', blinkClass)}
                    style={{ background: bgColor ?? 'rgba(15,23,42,0.8)', borderColor }}>
                    {widget.label && <span className="text-[10px] text-slate-400 truncate w-full text-center leading-tight">{widget.label}</span>}
                    <span className="font-mono font-bold tabular-nums leading-none whitespace-nowrap"
                        style={{
                            color,
                            // Shrink rather than clip: overflow-hidden on the box
                            // meant a long reading lost its leading digits, which
                            // reads as a smaller number rather than as an error.
                            fontSize: fitFontSize(
                                `${prefix ?? ''}${txt}${cfg.unit ?? ''}`,
                                widget.w - 16,
                                (widget.h - (widget.label ? 14 : 4)) * 0.8,
                                cfg.fontSize ?? 22,
                            ),
                        }}>
                        {prefix ? <span className="text-slate-400 text-[0.6em] mr-0.5">{prefix}</span> : null}
                        {txt}{cfg.unit ? <span className="text-slate-400 text-[0.6em] ml-0.5">{cfg.unit}</span> : null}
                    </span>
                    {n2 !== null && <span className="text-[9px] text-slate-500 font-mono">SP: {n2.toFixed(decimals)}</span>}
                    {badQuality && <span className="text-[11px] text-red-500">{t('synopticWidget.quality_bad')}</span>}
                    {uncertainQuality && <span className="text-[11px] text-amber-500">{t('synopticWidget.quality_uncertain')}</span>}
                    {cfg.showTimestamp && live !== undefined && (
                        // The SAMPLE's timestamp, not the wall clock. This used
                        // to render new Date(), so it ticked forward even while
                        // the value was frozen — actively convincing the
                        // operator that a dead feed was live, which is the exact
                        // opposite of what this option is for.
                        <span className="text-[8px] text-slate-600">
                            {live.timestamp ? new Date(live.timestamp).toLocaleTimeString(i18n.language) : '--:--:--'}
                        </span>
                    )}
                </div>
            );
        }
        case 'indicator': {
            const on = isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const shape = cfg.indicatorShape as string | undefined;
            const borderR = shape === 'square' ? '4px' : shape === 'diamond' ? '0' : '50%';
            const transform = shape === 'diamond' ? 'rotate(45deg)' : undefined;
            const labelPos = cfg.labelPosition as string | undefined;
            const dot = (
                <span className={cn(on && !alarm && 'animate-pulse')}
                    style={{ width: '55%', height: '55%', maxWidth: 40, maxHeight: 40, background: color, boxShadow: `0 0 12px ${color}`, borderRadius: borderR, transform, display: 'block' }} />
            );
            if (labelPos === 'right') {
                return (
                    <div className={cn('w-full h-full flex items-center gap-2 px-2', blinkClass)}>
                        {dot}
                        {widget.label && <span className="text-[9px] text-slate-300 truncate">{widget.label}</span>}
                    </div>
                );
            }
            if (labelPos === 'left') {
                return (
                    <div className={cn('w-full h-full flex items-center gap-2 px-2', blinkClass)}>
                        {widget.label && <span className="text-[9px] text-slate-300 truncate">{widget.label}</span>}
                        {dot}
                    </div>
                );
            }
            return (
                <div className={cn('w-full h-full flex flex-col items-center justify-center gap-1', blinkClass)}>
                    {dot}
                    {widget.label && <span className="text-[9px] text-slate-300 truncate w-full text-center">{widget.label}</span>}
                </div>
            );
        }
        case 'gauge': {
            const color = resolveNumericColor(n, cfg, alarm);
            return (
                <div className={blinkClass} style={{ width: '100%', height: '100%' }}>
                    <GaugeSymbol n={n} min={cfg.min ?? 0} max={cfg.max ?? 100} color={color}
                        label={widget.label || (cfg.showUnit ? (cfg.unit ?? '') : '')}
                        decimals={cfg.decimals ?? 1} cfg={cfg} />
                </div>
            );
        }
        case 'tank': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const color = resolveNumericColor(n, cfg, alarm);
            const pct = n === null ? (preview ? 60 : 0) : ((n - min) / ((max - min) || 1)) * 100;
            const clamped = Math.max(0, Math.min(100, pct));
            const showPct = cfg.showPercentage;
            const showVal = cfg.showValue;
            const isHoriz = cfg.tankOrientation === 'horizontal';
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 relative">
                        <TankSymbol pct={clamped} color={color} horizontal={isHoriz} />
                        {(showPct || showVal) && n !== null && (
                            <span className="absolute inset-0 flex items-center justify-center text-xs text-white font-mono font-bold">
                                {showPct ? `${clamped.toFixed(0)}%` : `${n.toFixed(dp(cfg.decimals))}${cfg.unit ? ` ${cfg.unit}` : ''}`}
                            </span>
                        )}
                    </div>
                    {widget.label && <span className="text-[9px] text-slate-300 text-center truncate -mt-1">{widget.label}</span>}
                </div>
            );
        }
        case 'pump': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1"><PumpSymbol on={on} color={color} spinSpeed={cfg.spinSpeed as string | undefined} /></div>
                    {cfg.showStatus && <span className="text-[9px] text-center" style={{ color }}>{on ? 'RUN' : 'STOP'}</span>}
                </div>
            );
        }
        case 'valve': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const posTag = num(liveSecondary?.value);
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1">
                        <ValveSymbol open={on} color={color} valveType={cfg.valveType as string | undefined}
                            positionPct={cfg.tagPosition != null ? posTag : null} />
                    </div>
                    {cfg.showPosition && posTag !== null && (
                        <span className="text-[9px] text-center text-slate-300">{posTag.toFixed(0)}%</span>
                    )}
                </div>
            );
        }
        case 'motor': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            return (
                <div className={cn('w-full h-full', blinkClass)}>
                    <MotorSymbol on={on} color={color} showStatus={cfg.showStatus as boolean | undefined} />
                </div>
            );
        }
        case 'fan':
        case 'conveyor':
        case 'mixer':
        case 'compressor':
        case 'heater': {
            const on = preview ? true : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const Sym = { fan: FanSymbol, conveyor: ConveyorSymbol, mixer: MixerSymbol, compressor: CompressorSymbol, heater: HeaterSymbol }[widget.type];
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0"><Sym on={on} color={color} /></div>
                    {(cfg.showStatus || widget.label) && (
                        <span className="text-[9px] text-center truncate" style={{ color: cfg.showStatus ? color : '#cbd5e1' }}>
                            {widget.label}{widget.label && cfg.showStatus ? ' · ' : ''}{cfg.showStatus ? (on ? 'RUN' : 'STOP') : ''}
                        </span>
                    )}
                </div>
            );
        }
        case 'damper':
        case 'coil': {
            // The position: a separate tag, or the main one when it is a
            // number (a valve or damper output in %); a true/false tag is
            // open or closed.
            const raw = live?.value;
            const position = cfg.tagPosition != null ? num(liveSecondary?.value)
                : typeof raw === 'number' ? raw : null;
            const on = preview ? true : !badQuality && (position !== null ? position > 0 : isOn(n, cfg));
            const color = resolveBinaryColor(on, cfg, alarm);
            const pos = preview ? 60 : position;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0">
                        {widget.type === 'damper'
                            ? <DamperSymbol open={on} color={color} positionPct={pos} />
                            : <CoilSymbol on={on} coilType={cfg.coilType as string | undefined} positionPct={pos} />}
                    </div>
                    {(widget.label || (cfg.showPosition && pos !== null)) && (
                        <span className="text-[9px] text-center truncate text-slate-300">
                            {widget.label}{widget.label && cfg.showPosition && pos !== null ? ' · ' : ''}{cfg.showPosition && pos !== null ? `${pos.toFixed(0)}%` : ''}
                        </span>
                    )}
                </div>
            );
        }
        case 'filter':
        case 'recovery':
        case 'humidifier':
        case 'chiller':
        case 'boiler': {
            const on = preview ? widget.type !== 'filter' : !badQuality && isOn(n, cfg);
            const color = resolveBinaryColor(on, cfg, alarm);
            const Sym = { filter: FilterSymbol, recovery: RecoverySymbol, humidifier: HumidifierSymbol, chiller: ChillerSymbol, boiler: BoilerSymbol }[widget.type];
            const state = widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 min-h-0"><Sym on={on} color={color} /></div>
                    {(cfg.showStatus || widget.label) && (
                        <span className="text-[9px] text-center truncate" style={{ color: cfg.showStatus ? color : '#cbd5e1' }}>
                            {widget.label}{widget.label && cfg.showStatus ? ' · ' : ''}{cfg.showStatus ? (state ?? (on ? 'ON' : 'OFF')) : ''}
                        </span>
                    )}
                </div>
            );
        }
        case 'breaker':
        case 'disconnector':
        case 'transformer':
        case 'busbar':
        case 'line':
        case 'meter': {
            // Single-line diagram: energized (closed), de-energized (open) or
            // unknown, from the tag; a double point with doublePoint.
            const state = preview ? 'energized' : electricalState(live?.value, live?.quality,
                { doublePoint: cfg.doublePoint === true, threshold: typeof cfg.energizedAbove === 'number' ? cfg.energizedAbove : 0 });
            const color = state === 'energized' ? ((cfg.colorOn as string | undefined) ?? ELECTRICAL_COLORS.energized)
                : state === 'deenergized' ? ((cfg.colorOff as string | undefined) ?? ELECTRICAL_COLORS.deenergized)
                    : ELECTRICAL_COLORS.unknown;
            if (widget.type === 'meter') {
                const text = n === null ? (cfg.unit as string | undefined) ?? 'M' : `${n.toFixed(dp(cfg.decimals, 0))}${cfg.unit ? ` ${cfg.unit}` : ''}`;
                return <div className={cn('w-full h-full', blinkClass)} title={widget.label}><MeterSymbol state={state} color={color} text={text} /></div>;
            }
            const Sym = { breaker: BreakerSymbol, disconnector: DisconnectorSymbol, transformer: TransformerSymbol,
                busbar: BusbarSymbol, line: LineSymbol }[widget.type];
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)} title={widget.label}>
                    <div className="flex-1 min-h-0"><Sym state={state} color={color} /></div>
                    {widget.label && (widget.type === 'breaker' || widget.type === 'disconnector' || widget.type === 'transformer') && (
                        <span className="text-[9px] text-center truncate text-slate-300">{widget.label}</span>
                    )}
                </div>
            );
        }
        case 'agl':
        case 'bhs': {
            // Airport systems: the state of the tag, never a command.
            const state = preview ? 'ok' : airportState(live?.value, live?.quality, cfg.faultValues, cfg.warnValues);
            const Sym = widget.type === 'agl' ? AglSymbol : BhsSymbol;
            const text = widget.tagId != null ? valueLabel(valueLabels?.get(widget.tagId), live?.value) : null;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)} title={widget.label}>
                    <div className="flex-1 min-h-0"><Sym state={state} color={AIRPORT_COLORS[state]} /></div>
                    {(widget.label || text) && (
                        <span className="text-[9px] text-center truncate" style={{ color: AIRPORT_COLORS[state] }}>
                            {widget.label}{widget.label && text ? ' · ' : ''}{text ?? ''}
                        </span>
                    )}
                </div>
            );
        }
        case 'duct': {
            const flowTag = cfg.tagFlow != null ? liveSecondary : live;
            const flowOn = preview || (flowTag !== undefined && flowTag.quality < 2 && isOn(num(flowTag.value), cfg));
            const color = (cfg.colorOn as string | undefined) ?? '#38bdf8';
            return (
                <div className="w-full h-full">
                    <DuctSymbol flowOn={flowOn} color={color} supply={cfg.ductType !== 'extract'} />
                </div>
            );
        }
        case 'silo': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const color = resolveNumericColor(n, cfg, alarm);
            const pct = n === null ? (preview ? 60 : 0) : ((n - min) / ((max - min) || 1)) * 100;
            const clamped = Math.max(0, Math.min(100, pct));
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <div className="flex-1 relative min-h-0">
                        <SiloSymbol pct={clamped} color={color} />
                        {(cfg.showPercentage || cfg.showValue) && n !== null && (
                            <span className="absolute inset-0 flex items-center justify-center text-xs text-white font-mono font-bold">
                                {cfg.showPercentage ? `${clamped.toFixed(0)}%` : `${n.toFixed(dp(cfg.decimals))}${cfg.unit ? ` ${cfg.unit}` : ''}`}
                            </span>
                        )}
                    </div>
                    {widget.label && <span className="text-[9px] text-slate-300 text-center truncate">{widget.label}</span>}
                </div>
            );
        }
        case 'pipe': {
            const flowTagValue = liveSecondary && liveSecondary.quality < 2 ? num(liveSecondary.value) : null;
            const flowOn = cfg.flowEnabled ? (
                cfg.tagFlow != null ? isOn(flowTagValue, cfg) : true
            ) : false;
            return (
                <PipeSymbol color={cfg.color || '#475569'}
                    pipeShape={cfg.pipeShape as string | undefined}
                    cfg={cfg}
                    w={widget.w}
                    h={widget.h}
                    flowOn={preview ? false : flowOn} />
            );
        }
        case 'label': {
            // The bound tag is config.tagBinding, delivered as liveSecondary: a
            // label has no main tag, so reading live left {{value}} unfilled.
            const boundValue = liveSecondary && liveSecondary.quality < 2 ? num(liveSecondary.value) : null;
            const rawText = widget.label || t('synopticWidget.label_default');
            const displayText = cfg.tagBinding != null && !preview
                ? rawText.split('{{value}}').join(boundValue !== null ? boundValue.toFixed(dp(cfg.decimals)) : '—')
                : rawText;
            const align = (cfg.textAlign as 'left' | 'center' | 'right' | undefined) ?? 'center';
            return (
                <div className="w-full h-full flex items-center justify-center"
                    style={{
                        color: cfg.color || '#e2e8f0',
                        fontSize: cfg.fontSize ?? 16,
                        fontWeight: cfg.bold ? 700 : 400,
                        fontStyle: cfg.italic ? 'italic' : 'normal',
                        textAlign: align,
                        background: (cfg.labelBgColor as string | undefined) ?? 'transparent',
                        borderRadius: 4,
                        padding: '2px 4px',
                    }}>
                    <span className="truncate">{displayText}</span>
                </div>
            );
        }
        case 'bargraph': {
            const min = cfg.min ?? 0, max = cfg.max ?? 100;
            const color = resolveNumericColor(n, cfg, alarm);
            const pct = n === null ? (preview ? 50 : 0) : ((n - min) / ((max - min) || 1)) * 100;
            return (
                <div className={cn('w-full h-full flex flex-col', blinkClass)}>
                    <BargraphSymbol pct={pct} color={color} vertical={!!cfg.vertical}
                        showBarValue={cfg.showBarValue as boolean | undefined}
                        value={n} decimals={cfg.decimals ?? 1} unit={cfg.unit as string | undefined} />
                    {widget.label && <span className="text-[9px] text-slate-300 text-center truncate">{widget.label}</span>}
                </div>
            );
        }
        case 'button': {
            const on = isOn(n, cfg);
            const color = alarm ? '#ef4444' : (cfg.color || '#3b82f6');
            return <ButtonWidget widget={widget} active={on} color={color} preview={preview}
                stateKnown={live !== undefined && !badQuality && n !== null}
                onWrite={onWrite} onNavigate={onNavigate} />;
        }
        case 'clock':
            return <ClockWidget widget={widget} />;
        case 'setpoint':
            return <SetpointWidget widget={widget} live={live} preview={preview} onWrite={onWrite} onRelease={onRelease} />;
        case 'image':
            return <ImageWidget cfg={cfg} />;
        case 'html': {
            const bindings = (cfg.bindings as HtmlBinding[] | undefined) ?? [];
            return (
                <HtmlWidget
                    htmlSource={cfg.htmlSource as string | undefined}
                    bindings={bindings}
                    tsProp={cfg.tsProp as string | undefined}
                    liveMap={preview ? undefined : liveMap}
                    alarms={preview ? undefined : alarmStates}
                    labels={valueLabels}
                    onCommand={preview ? undefined : onHtmlCommand}
                    onRequest={preview ? undefined : onHtmlRequest}
                    alarmRevision={alarmRevision}
                    title={widget.label || undefined}
                />
            );
        }
        default:
            return null;
    }
}

// label is an i18n key: render it with t(label). The catalog itself lives in
// ./widgetCatalog.ts so this file only exports components (fast refresh).
