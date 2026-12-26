import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis, TimeInState } from '@/api/history';
import { Layers } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useChartTheme, type ChartTheme } from '@/hooks/useChartTheme';
import { statesInOrder } from '@/lib/historyAnalysis';
import { formatDuration, formatLocale, formatNumber, valueDecimals } from '@/lib/historyFormat';
import { isState, type Trace } from '@/lib/trendData';
import { newPen } from '@/lib/trendView';
import { stateColor } from '../chart/paintStates';
import type { ChartPen } from '../chart/scene';
import { DRAWING_BOX } from './box';
import { PenName } from './PenName';
import type { ViewProps } from './StatsView';

/** How long each tag was in each of its states. */
export function StatesView({ report, color }: ViewProps) {
    const { t } = useTranslation();
    const tags = report.tags.filter((a) => a.states && a.states.length > 0);
    if (tags.length === 0) {
        return <EmptyState icon={Layers} title={t('historyTools.analysis.states.none')} description={t('historyTools.analysis.states.none_help')} />;
    }
    return <div className="grid gap-4 in-data-panel:gap-x-8 xl:grid-cols-2">{tags.map((a) => <States key={a.id} a={a} color={color(a.id)} />)}</div>;
}

/** A state has the colour it has in the chart's band. A tag the chart draws as a curve has none there: its states take theirs in order. */
function stateLook(a: HistoryAnalysis, s: TimeInState, i: number, penColor: string | undefined, theme: ChartTheme) {
    const { series } = theme;
    // After the sixth the colours begin again, paler.
    if (!isState(a)) return { backgroundColor: series[i % series.length], opacity: i < series.length ? 1 : 0.5 };
    const pen: ChartPen = { ...newPen(a.id, Math.max(0, series.indexOf(penColor ?? ''))), tag: a, label: a.name };
    const drawn = stateColor(pen, { texts: [s.label ?? ''] } as Trace, a.data_type === 'STRING' ? 0 : s.value ?? -1, { theme });
    return { backgroundColor: drawn.color, opacity: drawn.quiet ? 0.45 : 1 };
}

function States({ a, color }: { a: HistoryAnalysis; color?: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const c = useChartTheme();
    const states = statesInOrder(a.states ?? []);
    const name = (s: TimeInState) => s.label || (a.data_type === 'STRING' ? t('historyTools.analysis.states.empty') : formatNumber(s.value, valueDecimals(a), lang));
    const percent = (v: number) => `${v.toLocaleString(formatLocale(lang), { maximumFractionDigits: v < 10 ? 1 : 0 })}%`;
    const looks = states.map((s, i) => stateLook(a, s, i, color, c));
    const without = a.known_seconds > 0 ? 100 - (a.percent_good ?? 100) : 0;
    return (
        <section className={DRAWING_BOX}>
            <div className="px-4 pt-4 in-data-panel:px-0">
                <PenName tag={a} color={color} />
                <div className="mt-3 flex h-6 w-full gap-px overflow-hidden rounded-sm" role="img"
                    aria-label={states.map((s) => `${name(s)} ${percent(s.percent)}`).join(', ')}>
                    {states.map((s, i) => <div key={s.value ?? s.label} style={{ width: `${s.percent}%`, ...looks[i] }} title={`${name(s)}, ${percent(s.percent)}, ${formatDuration(s.seconds, lang)}`} />)}
                </div>
                {without >= 1 && <p className="mt-2 text-xs text-muted-foreground">{t('historyTools.analysis.states.partial', { percent: percent(without) })}</p>}
            </div>
            <div className="mt-2">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('historyTools.analysis.states.state')}</TableHead>
                            <TableHead className="text-right">{t('historyTools.analysis.time')}</TableHead>
                            <TableHead className="text-right">{t('historyTools.analysis.percent')}</TableHead>
                            <TableHead className="text-right">{t('historyTools.analysis.times')}</TableHead>
                            <TableHead className="text-right">{t('historyTools.analysis.longest')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {states.map((s, i) => (
                            <TableRow key={s.value ?? s.label}>
                                <TableCell>
                                    <span className="inline-flex items-center gap-2"><span className="size-3 shrink-0 rounded-sm" style={looks[i]} aria-hidden />{name(s)}</span>
                                </TableCell>
                                <TableCell className="text-right tabular-nums">{formatDuration(s.seconds, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{percent(s.percent)}</TableCell>
                                <TableCell className="text-right tabular-nums">{formatNumber(s.entries, 0, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{formatDuration(s.longest_seconds, lang)}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </section>
    );
}
