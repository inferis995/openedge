import { useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { Outlook, OutlookPoint } from '@/api/outlook';
import { amount, dayText, exactly, lastMoment } from '@/lib/outlookUi';
import { cn } from '@/lib/utils';

interface XY { x: number; y: number }
const path = (pts: XY[]) => pts.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(2)},${p.y.toFixed(2)}`).join('');

/**
 * Where a value has been and where it is going: the past as a solid line, the
 * likely future dashed inside its 8-in-10 band, the target across. The drawing
 * stretches with the card; the words over it do not.
 */
export function OutlookChart({ answer, unit, now, compact, className }: {
    answer: Outlook; unit?: string; now: number; compact?: boolean; className?: string;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const clip = useId();
    const [at, setAt] = useState<number | null>(null);
    const plot = useMemo(() => layout(answer), [answer]);
    if (!plot) return null;
    const { x, y, past, ahead, lo, hi, t0, t1 } = plot;

    const all: OutlookPoint[] = [...past, ...ahead];
    const near = at === null ? null : all.reduce((a, b) => (Math.abs(x(b.t) - at) < Math.abs(x(a.t) - at) ? b : a));
    const band = ahead.length > 1
        ? `${path(ahead.map(p => ({ x: x(p.t), y: y(p.q90 ?? p.q50 ?? 0) })))}${path([...ahead].reverse().map(p => ({ x: x(p.t), y: y(p.q10 ?? p.q50 ?? 0) }))).replace('M', 'L')}Z` : '';
    const target = answer.target !== undefined && answer.target >= lo && answer.target <= hi ? answer.target : undefined;
    const joint = ahead.length ? Date.parse(ahead[0].t) : t1;
    // The likely date, on the target line.
    const mark = target !== undefined && answer.p50 && Date.parse(answer.p50) <= t1 ? { x: x(answer.p50), y: y(target) } : undefined;
    // What a day added is drawn at the midnight that ends it: it is still that day's.
    const daily = (ms: number) => ms > t0 && !!answer.period_end && (ms === Date.parse(answer.period_end) || new Date(ms).getHours() + new Date(ms).getMinutes() === 0);
    const day = (ms: number) => dayText(daily(ms) ? lastMoment(new Date(ms).toISOString()) : new Date(ms).toISOString(), lang, now);
    const label = t(past.length ? 'outlook.chart_label' : 'outlook.chart_label_ahead', { from: day(t0), to: day(t1), value: amount(answer.current, unit, lang) });
    const value = (p: OutlookPoint) => (p.v !== undefined ? amount(p.v, unit, lang)
        : `${amount(p.q50, unit, lang)} (${amount(p.q10, '', lang)}–${amount(p.q90, '', lang)})`);

    return (
        <figure className={cn('min-w-0', className)}>
            <div className={cn('relative touch-pan-y text-blue-600 dark:text-blue-400', compact ? 'h-24' : 'h-52')}
                role="img" aria-label={label}
                onPointerMove={e => {
                    const r = e.currentTarget.getBoundingClientRect();
                    setAt((e.clientX - r.left) / r.width * 100);
                }}
                onPointerLeave={() => setAt(null)}>
                <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="absolute inset-0 size-full" aria-hidden="true">
                    <defs><clipPath id={clip}><rect x="0" y="0" width="100" height="100" /></clipPath></defs>
                    <g clipPath={`url(#${clip})`} fill="none" stroke="currentColor" strokeWidth={2} strokeLinejoin="round" strokeLinecap="round">
                        {!compact && [0.25, 0.5, 0.75].map(f => (
                            <line key={f} x1="0" x2="100" y1={f * 100} y2={f * 100} className="text-border" strokeWidth={1} vectorEffect="non-scaling-stroke" />
                        ))}
                        {band && <path d={band} fill="currentColor" fillOpacity={0.15} stroke="none" />}
                        {target !== undefined && (
                            <line x1="0" x2="100" y1={y(target)} y2={y(target)} className="text-foreground/60" strokeWidth={1} strokeDasharray="2 3" vectorEffect="non-scaling-stroke" />
                        )}
                        {ahead.length > 0 && past.length > 0 && <line x1={x(joint)} x2={x(joint)} y1="0" y2="100" className="text-muted-foreground/40" strokeWidth={1} vectorEffect="non-scaling-stroke" />}
                        <path d={path(past.map(p => ({ x: x(p.t), y: y(p.v ?? 0) })))} vectorEffect="non-scaling-stroke" />
                        <path d={path(ahead.map(p => ({ x: x(p.t), y: y(p.q50 ?? 0) })))} strokeDasharray="5 5" vectorEffect="non-scaling-stroke" />
                        {near && <line x1={x(near.t)} x2={x(near.t)} y1="0" y2="100" className="text-foreground/50" strokeWidth={1} vectorEffect="non-scaling-stroke" />}
                    </g>
                </svg>
                {mark && <Dot at={mark} className="size-2.5 bg-foreground" />}
                {near && <Dot at={{ x: x(near.t), y: y(near.v ?? near.q50 ?? 0) }} className="size-2.5 bg-current" />}
                {target !== undefined && (
                    <span className={cn('pointer-events-none absolute left-0 rounded-sm bg-card/80 px-1 text-[11px] leading-4 tabular-nums text-muted-foreground', y(target) < 15 ? 'translate-y-0.5' : '-translate-y-full')}
                        style={{ top: `${y(target)}%` }}>{exactly(target, unit, lang)}</span>
                )}
                {near && (
                    <div className="pointer-events-none absolute top-1 z-10 whitespace-nowrap rounded-md border bg-popover px-2 py-1 text-xs text-popover-foreground shadow-sm"
                        style={x(near.t) > 50 ? { right: `calc(${100 - x(near.t)}% + 10px)` } : { left: `calc(${x(near.t)}% + 10px)` }}>
                        <div className="text-muted-foreground">{day(Date.parse(near.t))}</div>
                        <div className="font-medium tabular-nums">{value(near)}</div>
                    </div>
                )}
            </div>
            <figcaption className="relative mt-1 h-4 text-[11px] text-muted-foreground" aria-hidden="true">
                <span className="absolute left-0">{x(joint) > 18 || !past.length ? day(t0) : ''}</span>
                {x(joint) > 2 && x(joint) < 80 && <span className="absolute -translate-x-1/2" style={{ left: `${x(joint)}%` }}>{t('outlook.today')}</span>}
                <span className="absolute right-0">{ahead.length > 0 || now - t1 > 2 * 86400e3 ? day(t1) : t('outlook.today')}</span>
            </figcaption>
        </figure>
    );
}

function Dot({ at, className }: { at: XY; className: string }) {
    return <span className={cn('pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded-full ring-2 ring-card', className)} style={{ left: `${at.x}%`, top: `${at.y}%` }} />;
}

/** Scales over both halves, with the target in sight unless it would flatten the rest. */
function layout(o: Outlook) {
    const past = (o.past ?? []).filter(p => p.v !== undefined);
    const ahead = (o.ahead ?? []).filter(p => p.q50 !== undefined);
    if (past.length + ahead.length < 2) return null;
    const values = [...past.map(p => p.v as number), ...ahead.flatMap(p => [p.q10, p.q50, p.q90]).filter((v): v is number => v !== undefined)];
    let lo = Math.min(...values), hi = Math.max(...values);
    const span = hi - lo || Math.abs(hi) || 1;
    if (o.target !== undefined && o.target >= lo - 2 * span && o.target <= hi + 2 * span) {
        lo = Math.min(lo, o.target);
        hi = Math.max(hi, o.target);
    }
    const pad = (hi - lo || 1) * 0.08;
    lo -= pad;
    hi += pad;
    const times = [...past, ...ahead].map(p => Date.parse(p.t));
    const t0 = Math.min(...times), t1 = Math.max(...times);
    const x = (when: string | number) => ((typeof when === 'number' ? when : Date.parse(when)) - t0) / (t1 - t0 || 1) * 100;
    const y = (v: number) => (1 - (v - lo) / (hi - lo)) * 100;
    return { x, y, past, ahead, lo, hi, t0, t1 };
}
