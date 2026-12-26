import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { HistoryReport } from '@/api/history';
import { Copy } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ColumnVisibilityMenu } from '@/components/ui/data-table';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip } from '@/components/verticals/kit';
import { useColumnVisibility } from '@/hooks/useDataTable';
import { copyText } from '@/lib/copyText';
import { shortInstant, statistic, STATISTICS, toTabs, usefulStatistics, type Statistic } from '@/lib/historyAnalysis';
import { formatInstant, formatNumber, MISSING } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import { PenName } from './PenName';

export interface ViewProps {
    report: HistoryReport;
    color: (id: number) => string | undefined;
    tz: string;
    onInstant?: (ms: number) => void;
}

/** What one looks at first. */
const BRIEF: Statistic[] = ['min', 'average', 'max', 'percent_good', 'readings'];

/** A row per tag with its figures over the period: all of them, or in brief. */
export function StatsView({ report, color, tz, onInstant, brief }: ViewProps & { brief?: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const hours = t('historyTools.analysis.hours');
    const useful = usefulStatistics(report.tags, lang);
    const columns = useColumnVisibility('history-statistics', STATISTICS.map((id) => ({ id, label: t(`historyTools.analysis.stat.${id}.name`) })));
    const shown = brief ? BRIEF : useful.filter((id) => columns.isVisible(id));
    const period = { from: report.start, to: report.end };

    const copy = async () => {
        const head = [t('historyTools.analysis.tag'), t('historyTools.analysis.unit'),
            ...shown.flatMap((id) => [t(`historyTools.analysis.stat.${id}.name`), ...(id === 'min' || id === 'max' ? [t(`historyTools.analysis.${id}_at`)] : [])])];
        const rows = report.tags.map((a) => [a.name, a.unit, ...shown.flatMap((id) => {
            const c = statistic(id, a, lang, hours);
            return id === 'min' || id === 'max' ? [c.text, formatInstant(c.at, tz, lang, 'second')] : [c.text];
        })]);
        if (await copyText(toTabs([head, ...rows]))) toast.success(t('historyTools.analysis.copied'));
        else toast.error(t('historyTools.analysis.not_copied'));
    };

    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
            {!brief && <div className="flex flex-wrap items-center justify-end gap-2">
                <InfoTip label={t('historyTools.analysis.meaning')} className="size-8">
                    <dl className="grid gap-2">
                        {shown.map((id) => (
                            <div key={id}>
                                <dt className="font-medium">{t(`historyTools.analysis.stat.${id}.name`)}</dt>
                                <dd className="text-muted-foreground">{t(`historyTools.analysis.stat.${id}.help`)}</dd>
                            </div>
                        ))}
                    </dl>
                </InfoTip>
                <ColumnVisibilityMenu {...columns} columns={columns.columns.filter((c) => (useful as string[]).includes(c.id))} />
                <Button variant="outline" size="sm" onClick={() => void copy()}><Copy size={16} aria-hidden /> {t('historyTools.analysis.copy')}</Button>
            </div>}
            <div className="rounded-lg border bg-card">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('historyTools.analysis.tag')}</TableHead>
                            {shown.map((id) => <TableHead key={id} className="px-2 text-right">{t(`historyTools.analysis.stat.${id}.name`)}</TableHead>)}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {report.tags.map((a) => (
                            <TableRow key={a.id}>
                                <TableCell className="max-w-64 align-top"><PenName tag={a} color={color(a.id)} /></TableCell>
                                {shown.map((id) => {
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
        </div>
    );
}
