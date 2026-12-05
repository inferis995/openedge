// Building services symbols for synoptics: air handling units and the plant
// rooms behind them. Drawn like the plant symbols (dark body, the state's
// colour on what moves or matters), so a building page and a process page
// read the same way. Each takes what the tag says: running or not, a
// position in percent, or both.

const ANIM_CSS = `@keyframes spin { from { transform: rotate(0deg); } to { transform: rotate(360deg); } }
@keyframes airflow { from { stroke-dashoffset: 0; } to { stroke-dashoffset: -24; } }
@keyframes drip { 0% { transform: translateY(0); opacity: 1; } 100% { transform: translateY(14px); opacity: 0; } }`;

const clampPct = (p: number | null | undefined) => (p === null || p === undefined || Number.isNaN(p) ? null : Math.max(0, Math.min(100, p)));

/** Damper: the blades turn with the position (0 closed, 100 open). */
export function DamperSymbol({ open, color, positionPct }: { open: boolean; color: string; positionPct?: number | null }) {
    const pct = clampPct(positionPct) ?? (open ? 100 : 0);
    const angle = 90 - (pct / 100) * 90; // 90° closed (vertical blades), 0° open
    const c = pct > 0 ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="10" y="10" width="80" height="80" rx="4" fill="#1e293b" stroke="#475569" strokeWidth="4" />
            {[30, 50, 70].map((y) => (
                <g key={y} transform={`rotate(${angle} 50 ${y})`}>
                    <rect x="16" y={y - 3} width="68" height="6" rx="2" fill={c} />
                </g>
            ))}
        </svg>
    );
}

/** Filter: pleats; red when the tag reports it clogged. */
export function FilterSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? '#ef4444' : color;
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="22" y="8" width="56" height="84" rx="3" fill="#1e293b" stroke={on ? c : '#475569'} strokeWidth="4" />
            <path d="M28 14 L72 26 L28 38 L72 50 L28 62 L72 74 L28 86" fill="none" stroke={c} strokeWidth="3" strokeLinejoin="round" />
            {on && <text x="50" y="99" textAnchor="middle" fontSize="10" fontWeight="bold" fill={c}>!</text>}
        </svg>
    );
}

/** Coil: heating (red) or cooling (blue); the fill follows the valve position. */
export function CoilSymbol({ on, coilType, positionPct }: { on: boolean; coilType?: string; positionPct?: number | null }) {
    const heat = coilType !== 'cooling';
    const base = heat ? '#ef4444' : '#3b82f6';
    const pct = clampPct(positionPct) ?? (on ? 100 : 0);
    const c = pct > 0 ? base : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="18" y="8" width="64" height="84" rx="3" fill="#1e293b" stroke="#475569" strokeWidth="4" />
            <rect x="22" y={88 - 76 * pct / 100} width="56" height={76 * pct / 100} fill={base} opacity="0.25" />
            <path d="M26 18 H74 M74 18 Q82 26 74 34 H26 Q18 42 26 50 H74 Q82 58 74 66 H26 Q18 74 26 82 H74" fill="none" stroke={c} strokeWidth="3" />
            <text x="50" y="56" textAnchor="middle" fontSize="16" fontWeight="bold" fill={c}>{heat ? '+' : '−'}</text>
        </svg>
    );
}

/** Heat recovery wheel: turns while running. */
export function RecoverySymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="8" y="8" width="84" height="84" rx="4" fill="#1e293b" stroke="#475569" strokeWidth="4" />
            <g style={on ? { transformOrigin: '50px 50px', animation: 'spin 4s linear infinite' } : {}}>
                <circle cx="50" cy="50" r="32" fill="none" stroke={c} strokeWidth="4" />
                {[0, 45, 90, 135].map((a) => (
                    <line key={a} x1="50" y1="18" x2="50" y2="82" stroke={c} strokeWidth="2" transform={`rotate(${a} 50 50)`} />
                ))}
            </g>
            <style>{ANIM_CSS}</style>
        </svg>
    );
}

/** Humidifier: drops fall while it runs. */
export function HumidifierSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="14" y="8" width="72" height="84" rx="4" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <line x1="24" y1="22" x2="76" y2="22" stroke={c} strokeWidth="4" />
            {[34, 50, 66].map((x, i) => (
                <path key={x} d={`M${x} 34 q-6 10 0 14 q6 -4 0 -14`} fill={c}
                    style={on ? { animation: `drip 1.2s ${i * 0.3}s ease-in infinite` } : {}} />
            ))}
            <style>{ANIM_CSS}</style>
        </svg>
    );
}

/** Chiller: compressor and a snowflake. */
export function ChillerSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="6" y="18" width="88" height="64" rx="6" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <g stroke={c} strokeWidth="3" strokeLinecap="round" className={on ? 'animate-pulse' : ''}>
                {[0, 60, 120].map((a) => (
                    <line key={a} x1="50" y1="32" x2="50" y2="68" transform={`rotate(${a} 50 50)`} />
                ))}
            </g>
            <rect x="0" y="34" width="8" height="10" fill="#3b82f6" />
            <rect x="0" y="56" width="8" height="10" fill="#ef4444" />
            <rect x="92" y="34" width="8" height="10" fill="#475569" />
            <rect x="92" y="56" width="8" height="10" fill="#475569" />
        </svg>
    );
}

/** Boiler: burner flame while firing. */
export function BoilerSymbol({ on, color }: { on: boolean; color: string }) {
    const c = on ? color : '#64748b';
    return (
        <svg viewBox="0 0 100 100" className="w-full h-full">
            <rect x="18" y="6" width="64" height="88" rx="8" fill="#1e293b" stroke={on ? color : '#475569'} strokeWidth="4" />
            <path d="M50 70 C36 60 42 46 50 34 C52 46 62 50 58 62 C62 58 64 54 63 50 C70 60 64 72 50 70 Z"
                fill={on ? '#f97316' : 'none'} stroke={c} strokeWidth="3"
                className={on ? 'animate-pulse' : ''} style={on ? { filter: 'drop-shadow(0 0 4px #f97316)' } : {}} />
            <line x1="30" y1="82" x2="70" y2="82" stroke={c} strokeWidth="3" />
        </svg>
    );
}

/** Duct: an air duct section; the air moves while the flow tag says so. */
export function DuctSymbol({ flowOn, color, supply }: { flowOn: boolean; color: string; supply?: boolean }) {
    const c = supply === false ? '#eab308' : color; // extract air in amber
    return (
        <svg viewBox="0 0 160 60" className="w-full h-full" preserveAspectRatio="none">
            <rect x="0" y="8" width="160" height="44" fill="#1e293b" stroke="#475569" strokeWidth="3" />
            <line x1="6" y1="30" x2="154" y2="30" stroke={flowOn ? c : '#475569'} strokeWidth="3" strokeDasharray="12 12"
                style={flowOn ? { animation: 'airflow 0.8s linear infinite' } : {}} />
            <polygon points="146,22 158,30 146,38" fill={flowOn ? c : '#475569'} />
            <style>{ANIM_CSS}</style>
        </svg>
    );
}
