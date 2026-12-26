import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis } from '@/api/history';
import { BarChart3 } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { InfoTip } from '@/components/verticals/kit';
import { useChartTheme } from '@/hooks/useChartTheme';
import { formatDuration, formatLocale, formatNumber, valueDecimals, withUnit } from '@/lib/historyFormat';
import { decimalsIn } from '@/lib/storageSettings';
import { cn } from '@/lib/utils';
import { DRAWING_BOX } from './box';
import { PenName } from './PenName';
import type { ViewProps } from './StatsView';

/** For how long each tag was at each value. */
export function DistributionView({ report, color }: ViewProps) {
    const { t } = useTranslation();
    const tags = report.tags.filter((a) => a.histogram && a.histogram.hours.length > 0 && a.percentiles);
    if (tags.length === 0) {
        return <EmptyState icon={BarChart3} title={t('historyTools.analysis.distribution.none')} description={t('historyTools.analysis.distribution.none_help')} />;
    }
    return (
        <div className="grid gap-3">
            <p className="flex items-center gap-1 text-sm text-muted-foreground">
                {t('historyTools.analysis.distribution.intro')}
                <InfoTip>{t('historyTools.analysis.distribution.help')}</InfoTip>
            </p>
            <div className="grid gap-4 in-data-panel:gap-x-8 in-data-panel:gap-y-0 lg:grid-cols-2">
                {tags.map((a) => <Distribution key={a.id} a={a} color={color(a.id)} />)}
            </div>
        </div>
    );
}

function Distribution({ a, color }: { a: HistoryAnalysis; color?: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const c = useChartTheme();
    const [at, setAt] = useState<number | null>(null);
    const { edges, hours } = a.histogram ?? { edges: [], hours: [] };
    const total = hours.reduce((x, y) => x + y, 0), top = Math.max(...hours);
    const lo = edges[0], hi = edges[edges.length - 1];
    const of = (v: number) => `${Math.min(100, Math.max(0, ((v - lo) / (hi - lo)) * 100))}%`;
    const decimals = Math.min(6, Math.max(...edges.map(decimalsIn)));
    const edge = (v: number) => formatNumber(v, decimals, lang);
    const value = (v: number | null | undefined) => withUnit(formatNumber(v, Math.max(a.decimals, valueDecimals(a)), lang), a.unit);
    const p = a.percentiles ?? {};

    if (a.range === 0) {
        return (
            <section className={cn(DRAWING_BOX, 'p-4 in-data-panel:px-0')}>
                <PenName tag={a} color={color} />
                <p className="mt-1 text-sm">{t('historyTools.analysis.distribution.constant', { value: value(a.min), time: formatDuration(a.good_seconds, lang) })}</p>
            </section>
        );
    }
    const [from, to] = [value(p.p25), value(p.p75)];
    const summary = from === to ? t('historyTools.analysis.distribution.half_same', { value: to }) : t('historyTools.analysis.distribution.half', { from, to });
    const bin = (i: number) => t('historyTools.analysis.distribution.bin', {
        from: edge(edges[i]), to: withUnit(edge(edges[i + 1]), a.unit), time: formatDuration(hours[i] * 3600, lang),
        percent: ((100 * hours[i]) / total).toLocaleString(formatLocale(lang), { maximumFractionDigits: 1 }),
    });
    const every = Math.ceil(edges.length / 7);
    const find = (x: number, box: DOMRect) => setAt(Math.min(hours.length - 1, Math.max(0, Math.floor(((x - box.left) / box.width) * hours.length))));
    const marks = ([['p5', p.p5], ['p50', p.p50], ['p95', p.p95]] as const).filter((m): m is readonly ['p5' | 'p50' | 'p95', number] => typeof m[1] === 'number');

    return (
        <section className={cn(DRAWING_BOX, 'p-4 in-data-panel:px-0')}>
            <PenName tag={a} color={color} />
            <p className="mt-1 text-sm">{summary}</p>
            <div className="relative mt-7 h-40 border-b" role="img" aria-label={summary}
                onPointerMove={(e) => find(e.clientX, e.currentTarget.getBoundingClientRect())}
                onPointerDown={(e) => find(e.clientX, e.currentTarget.getBoundingClientRect())}
                onPointerLeave={(e) => { if (e.pointerType === 'mouse') setAt(null); }}>
                <span className="absolute -top-5 right-0 text-xs text-muted-foreground">{formatDuration(top * 3600, lang)}</span>
                <div className="absolute inset-x-0 top-0 border-t border-dashed" />
                {hours.map((h, i) => (
                    <div key={edges[i]} className="absolute bottom-0 px-px" style={{ left: `${(i / hours.length) * 100}%`, width: `${100 / hours.length}%`, height: '100%' }}>
                        <div className="absolute inset-x-px bottom-0" style={{ height: h > 0 ? `max(2px, ${(h / top) * 100}%)` : 0, backgroundColor: color ?? c.series[0], opacity: at === null || at === i ? 1 : 0.45 }} />
                    </div>
                ))}
                {marks.map(([id, v]) => (
                    <div key={id} className="pointer-events-none absolute inset-y-0 border-l border-dashed" style={{ left: of(v), borderColor: c.text }} />
                ))}
            </div>
            <div className="relative h-5 text-xs text-muted-foreground" aria-hidden>
                {edges.map((e, i) => i % every === 0 && (
                    <span key={e} className="absolute top-1 -translate-x-1/2 whitespace-nowrap first:translate-x-0" style={{ left: of(e) }}>{edge(e)}</span>
                ))}
            </div>
            <p className="mt-2 min-h-5 text-sm text-muted-foreground" aria-live="off">{at === null ? t('historyTools.analysis.distribution.point') : bin(at)}</p>
            <dl className="mt-2 grid grid-cols-3 gap-2 border-t pt-3 text-sm">
                {marks.map(([id, v]) => (
                    <div key={id}>
                        <dt className="text-xs text-muted-foreground">{t(`historyTools.analysis.distribution.${id}`)}</dt>
                        <dd className="font-medium tabular-nums">{value(v)}</dd>
                    </div>
                ))}
            </dl>
            <ul className="sr-only">{hours.map((_, i) => <li key={edges[i]}>{bin(i)}</li>)}</ul>
        </section>
    );
}
