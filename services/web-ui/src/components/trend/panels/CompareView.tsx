import { useMemo, useState, type PointerEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis } from '@/api/history';
import { ArrowLeftRight } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { NativeSelect } from '@/components/ui/native-select';
import { InfoTip } from '@/components/verticals/kit';
import { useChartTheme } from '@/hooks/useChartTheme';
import { correlationWord, delayMatters, niceTicks, pairOf, pointsOf } from '@/lib/historyAnalysis';
import { formatDuration, formatInstant, formatNumber, isText, valueDecimals, withUnit } from '@/lib/historyFormat';
import { decimalsIn } from '@/lib/storageSettings';
import type { ViewProps } from './StatsView';

/** Two tags one against the other: whether they move together, and with what delay. */
export function CompareView({ report, tz, onInstant, xy, onXyChange }: ViewProps & {
    xy?: [number, number];
    onXyChange: (xy: [number, number]) => void;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const tags = report.tags.filter((a) => !isText(a) && a.trace.some((v) => v !== null));
    if (tags.length < 2) {
        return <EmptyState icon={ArrowLeftRight} title={t('historyTools.analysis.compare.need_two')} description={t('historyTools.analysis.compare.need_two_help')} />;
    }
    const x = tags.find((a) => a.id === xy?.[0]) ?? tags.find((a) => a.id !== xy?.[1]) ?? tags[0];
    const y = tags.find((a) => a.id === xy?.[1] && a.id !== x.id) ?? tags.find((a) => a.id !== x.id) ?? tags[1];
    const pair = pairOf(report, x.id, y.id);
    const r = pair?.r ?? null;
    const two = (v: number) => formatNumber(v, 2, lang);
    const choose = (which: 0 | 1, id: number) => {
        // Choosing the tag of the other axis swaps them.
        const other = which === 0 ? y.id : x.id, own = which === 0 ? x.id : y.id;
        const rest = id === other ? own : other;
        onXyChange(which === 0 ? [id, rest] : [rest, id]);
    };
    const select = (which: 0 | 1, a: HistoryAnalysis) => (
        <Field label={t(`historyTools.analysis.compare.${which === 0 ? 'x' : 'y'}`)} htmlFor={`compare-${which}`} className="min-w-0 max-sm:flex-1">
            <NativeSelect id={`compare-${which}`} value={a.id} onChange={(e) => choose(which, Number(e.target.value))} className="w-full sm:w-56">
                {tags.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
            </NativeSelect>
        </Field>
    );

    return (
        <div className="grid gap-4">
            <div className="flex items-end gap-2">
                {select(0, x)}
                <IconButton icon={ArrowLeftRight} label={t('historyTools.analysis.compare.swap')} onClick={() => onXyChange([y.id, x.id])} />
                {select(1, y)}
            </div>
            <div className="grid gap-6 lg:grid-cols-[minmax(0,36rem)_minmax(16rem,1fr)]">
                <Scatter report={report} x={x} y={y} tz={tz} onInstant={onInstant} />
                <div className="grid content-start gap-3 text-sm">
                    {r === null ? <p>{t('historyTools.analysis.compare.unknown')}</p> : (
                        <>
                            <div>
                                <p className="flex items-center gap-1 text-base font-semibold">
                                    {t(`historyTools.analysis.compare.${correlationWord(r)}`)}
                                    <InfoTip>{t('historyTools.analysis.compare.help')}</InfoTip>
                                </p>
                                {correlationWord(r) !== 'none' && (
                                    <p>{t(`historyTools.analysis.compare.${r > 0 ? 'same_way' : 'other_way'}`, { x: x.name, y: y.name })}</p>
                                )}
                            </div>
                            <p className="text-muted-foreground">
                                {t('historyTools.analysis.compare.number', { r: two(r), points: formatNumber(pair?.points, 0, lang), interval: t(`historyTools.interval.${report.interval}`, { defaultValue: report.interval }) })}
                            </p>
                            {pair && (delayMatters(pair) || correlationWord(r) !== 'none') && (
                                <p>
                                    {delayMatters(pair)
                                        ? t('historyTools.analysis.compare.delay', {
                                            time: formatDuration(Math.abs(pair.lag), lang), r: two(pair.best_r ?? 0),
                                            first: pair.lag > 0 ? x.name : y.name, then: pair.lag > 0 ? y.name : x.name,
                                        })
                                        : t('historyTools.analysis.compare.no_delay')}
                                </p>
                            )}
                        </>
                    )}
                </div>
            </div>
        </div>
    );
}

function Scatter({ report, x, y, tz, onInstant }: Pick<ViewProps, 'report' | 'tz' | 'onInstant'> & { x: HistoryAnalysis; y: HistoryAnalysis }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const c = useChartTheme();
    const [at, setAt] = useState<number | null>(null);
    const points = useMemo(() => pointsOf(report, x.id, y.id), [report, x.id, y.id]);
    if (points.length === 0) return <p className="text-sm text-muted-foreground">{t('historyTools.analysis.compare.no_points')}</p>;

    const range = (f: (p: (typeof points)[number]) => number) => {
        let lo = Infinity, hi = -Infinity;
        for (const p of points) { lo = Math.min(lo, f(p)); hi = Math.max(hi, f(p)); }
        return niceTicks(lo, hi);
    };
    const tx = range((p) => p.x), ty = range((p) => p.y);
    const share = (v: number, ticks: number[]) => ((v - ticks[0]) / (ticks[ticks.length - 1] - ticks[0])) * 100;
    const first = points[0].time, last = points[points.length - 1].time;
    // From pale to full as time goes: a loop or a drift shows.
    const shade = (time: number) => `color-mix(in oklab, ${c.series[0]} ${Math.round(25 + 75 * (last > first ? (time - first) / (last - first) : 1))}%, ${c.grid})`;
    const label = (v: number, ticks: number[]) => formatNumber(v, Math.min(6, Math.max(...ticks.map(decimalsIn))), lang);
    const value = (v: number, a: HistoryAnalysis) => withUnit(formatNumber(v, Math.max(a.decimals, valueDecimals(a)), lang), a.unit);
    const near = (e: PointerEvent<HTMLElement>): number | null => {
        const box = e.currentTarget.getBoundingClientRect();
        const px = e.clientX - box.left, py = e.clientY - box.top;
        let best = -1, d = 24 * 24;
        points.forEach((p, i) => {
            const dx = (share(p.x, tx) / 100) * box.width - px, dy = (1 - share(p.y, ty) / 100) * box.height - py;
            if (dx * dx + dy * dy < d) { d = dx * dx + dy * dy; best = i; }
        });
        return best < 0 ? null : best;
    };
    const p = at === null ? undefined : points[at];
    return (
        <figure className="grid gap-2">
            <figcaption className="text-xs text-muted-foreground">{y.name}{y.unit && `, ${y.unit}`}</figcaption>
            <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-2">
                <div className="relative w-12 text-right text-xs text-muted-foreground" aria-hidden>
                    {ty.map((v) => <span key={v} className="absolute right-0 translate-y-1/2" style={{ bottom: `${share(v, ty)}%` }}>{label(v, ty)}</span>)}
                </div>
                <div className={onInstant ? 'relative aspect-[4/3] cursor-crosshair' : 'relative aspect-[4/3]'}
                    onPointerMove={(e) => setAt(near(e))} onPointerLeave={() => setAt(null)}
                    onClick={() => { if (p) onInstant?.(p.time); }}>
                    <svg className="absolute inset-0 size-full overflow-visible" role="img"
                        aria-label={t('historyTools.analysis.compare.chart', { x: x.name, y: y.name, count: points.length })}>
                        {ty.map((v) => <line key={`y${v}`} x1="0" x2="100%" y1={`${100 - share(v, ty)}%`} y2={`${100 - share(v, ty)}%`} stroke={c.grid} />)}
                        {tx.map((v) => <line key={`x${v}`} y1="0" y2="100%" x1={`${share(v, tx)}%`} x2={`${share(v, tx)}%`} stroke={c.grid} />)}
                        {points.map((q) => <circle key={q.time} cx={`${share(q.x, tx)}%`} cy={`${100 - share(q.y, ty)}%`} r="3.5" fill={shade(q.time)} />)}
                        {p && <circle cx={`${share(p.x, tx)}%`} cy={`${100 - share(p.y, ty)}%`} r="6" fill="none" stroke={c.text} strokeWidth="2" />}
                    </svg>
                </div>
                <span />
                <div className="relative mt-1 h-5 text-xs text-muted-foreground" aria-hidden>
                    {tx.map((v) => <span key={v} className="absolute -translate-x-1/2" style={{ left: `${share(v, tx)}%` }}>{label(v, tx)}</span>)}
                </div>
                <span />
                <span className="text-right text-xs text-muted-foreground">{x.name}{x.unit && `, ${x.unit}`}</span>
            </div>
            <p className="min-h-10 text-sm sm:min-h-5">
                {p ? <>{formatInstant(p.time, tz, lang, 'minute')}: {x.name} {value(p.x, x)}, {y.name} {value(p.y, y)}</> : (
                    <span className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                        {formatInstant(first, tz, lang, 'minute')}
                        <span className="flex overflow-hidden rounded-sm" aria-hidden>
                            {[0, 0.2, 0.4, 0.6, 0.8, 1].map((k) => <span key={k} className="h-2.5 w-5" style={{ backgroundColor: shade(first + k * (last - first)) }} />)}
                        </span>
                        {formatInstant(last, tz, lang, 'minute')}
                    </span>
                )}
            </p>
        </figure>
    );
}
