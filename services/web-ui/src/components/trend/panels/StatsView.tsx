import { useTranslation } from 'react-i18next';
import type { HistoryReport } from '@/api/history';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { shortInstant, statistic, type Statistic } from '@/lib/historyAnalysis';
import { formatInstant, formatNumber, MISSING } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import { BOX } from './box';
import { PenName } from './PenName';

export interface ViewProps {
    report: HistoryReport;
    color: (id: number) => string | undefined;
    tz: string;
    onInstant?: (ms: number) => void;
}

/** What one looks at first. */
const BRIEF: Statistic[] = ['min', 'average', 'max', 'percent_good', 'readings'];

/** A row per tag with its figures over the period: in brief, or those chosen. */
export function StatsView({ report, color, tz, onInstant, figures = BRIEF }: ViewProps & { figures?: Statistic[] }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const hours = t('historyTools.analysis.hours');
    const period = { from: report.start, to: report.end };

    return (
        <div className={BOX}>
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('historyTools.analysis.tag')}</TableHead>
                        {figures.map((id) => <TableHead key={id} className="px-2 text-right">{t(`historyTools.analysis.stat.${id}.name`)}</TableHead>)}
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {report.tags.map((a) => (
                        <TableRow key={a.id}>
                            <TableCell className="max-w-64 align-top"><PenName tag={a} color={color(a.id)} /></TableCell>
                            {figures.map((id) => {
                                const c = statistic(id, a, lang, hours);
                                return (
                                    <TableCell key={id} className="px-2 text-right align-top tabular-nums">
                                        <div className="grid justify-items-end">
                                            <span className={cn('whitespace-nowrap', c.text === MISSING ? 'text-muted-foreground' : c.warn && 'text-status-warning')}>{c.text}</span>
                                            {c.at !== undefined && (onInstant ? (
                                                <button type="button" onClick={() => onInstant(c.at as number)}
                                                    title={t('historyTools.analysis.show_instant', { time: formatInstant(c.at, tz, lang, 'second') })}
                                                    className="-mx-1 whitespace-nowrap rounded-sm px-1 text-xs text-primary underline-offset-2 hover:underline max-sm:min-h-11 max-sm:min-w-11 max-sm:text-right">
                                                    {shortInstant(c.at, period, tz, lang)}
                                                </button>
                                            ) : <span className="whitespace-nowrap text-xs text-muted-foreground">{shortInstant(c.at, period, tz, lang)}</span>)}
                                            {c.bad !== undefined && (
                                                <span className="whitespace-nowrap text-xs text-status-warning">{t('historyTools.analysis.bad', { count: c.bad, n: formatNumber(c.bad, 0, lang) })}</span>
                                            )}
                                        </div>
                                    </TableCell>
                                );
                            })}
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
