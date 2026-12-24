import { useTranslation } from 'react-i18next';
import type { HistoryAnalysis } from '@/api/history';
import { Layers } from '@/components/icons';
import { EmptyState } from '@/components/ui/empty-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useChartTheme } from '@/hooks/useChartTheme';
import { statesInOrder } from '@/lib/historyAnalysis';
import { formatDuration, formatLocale, formatNumber, valueDecimals } from '@/lib/historyFormat';
import { PenName } from './PenName';
import type { ViewProps } from './StatsView';

/** How long each tag was in each of its states. */
export function StatesView({ report, color }: ViewProps) {
    const { t } = useTranslation();
    const tags = report.tags.filter((a) => a.states && a.states.length > 0);
    if (tags.length === 0) {
        return <EmptyState icon={Layers} title={t('historyTools.analysis.states.none')} description={t('historyTools.analysis.states.none_help')} />;
    }
    return <div className="grid gap-4 xl:grid-cols-2">{tags.map((a) => <States key={a.id} a={a} color={color(a.id)} />)}</div>;
}

function States({ a, color }: { a: HistoryAnalysis; color?: string }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const c = useChartTheme();
    const states = statesInOrder(a.states ?? []);
    const name = (s: (typeof states)[number]) => s.label || formatNumber(s.value, valueDecimals(a), lang);
    const percent = (v: number) => `${v.toLocaleString(formatLocale(lang), { maximumFractionDigits: v < 10 ? 1 : 0 })}%`;
    // After the sixth the colours begin again, paler.
    const look = (i: number) => ({ backgroundColor: c.series[i % c.series.length], opacity: i < c.series.length ? 1 : 0.5 });
    const without = a.known_seconds > 0 ? 100 - (a.percent_good ?? 100) : 0;
    return (
        <section className="rounded-lg border bg-card">
            <div className="px-4 pt-4">
                <PenName tag={a} color={color} />
                <div className="mt-3 flex h-6 w-full gap-px overflow-hidden rounded-sm" role="img"
                    aria-label={states.map((s) => `${name(s)} ${percent(s.percent)}`).join(', ')}>
                    {states.map((s, i) => <div key={s.value} style={{ width: `${s.percent}%`, ...look(i) }} title={`${name(s)}, ${percent(s.percent)}, ${formatDuration(s.seconds, lang)}`} />)}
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
                            <TableRow key={s.value}>
                                <TableCell>
                                    <span className="inline-flex items-center gap-2"><span className="size-3 shrink-0 rounded-sm" style={look(i)} aria-hidden />{name(s)}</span>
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
