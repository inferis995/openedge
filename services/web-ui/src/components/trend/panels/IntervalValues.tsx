import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { HistoryFunction, HistorySeries } from '@/api/history';
import { Loader2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { copyText } from '@/lib/copyText';
import { toTabs } from '@/lib/historyAnalysis';
import { historyError } from '@/lib/historyErrors';
import { formatDay, formatFunction, formatInstant, formatNumber, integralUnit, MISSING } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import { BOX_LOADING } from './box';
import { Pager } from './Pager';
import { PenName } from './PenName';
import { ReadingsFrame } from './ReadingsFrame';
import { Instant } from './StoredReadings';
import { PAGE, useIntervalValues, type ReadingsOrder } from './useReadings';

interface Props {
    pens: { id: number; color: string }[];
    period: { from: number; to: number };
    tz: string;
    order: ReadingsOrder;
    interval: string;
    functions: HistoryFunction[];
    onInstant?: (ms: number) => void;
}

/** Of an interval a day long or more, only the day it begins is worth saying. */
const isDays = (interval: string) => /[dwoy]$/.test(interval);

/** The unit of what a function gives: that of the tag, except for a count, a percent and a value times hours. */
function unitOf(f: HistoryFunction, tag: HistorySeries, hours: string): string {
    if (f === 'count' || f === 'percent_good' || !tag.unit) return '';
    return f === 'integral' ? integralUnit(tag.unit, hours).unit : tag.unit;
}

/** What the server calculated for each interval of the period. */
export function IntervalValues({ pens, period, tz, order, interval, functions, onInstant }: Props) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const q = useIntervalValues(pens.map((p) => p.id), period, tz, interval, functions);
    const [at, setAt] = useState({ of: '', page: 0 });
    const { data, error } = q;
    if (error) return <ErrorState title={t('historyTools.readings.values_failed')} error={historyError(error, t)} onRetry={() => void q.refetch()} />;
    if (!data) return <PageSkeleton rows={8} className={BOX_LOADING} />;

    const tags = data.series;
    // Until the answer to the new question comes, the columns are those of the one before.
    const shown = functions.filter((f) => tags.some((g) => g.columns[f]));
    const times = tags[0]?.times ?? [];
    const of = `${pens.map((p) => p.id).join()}|${interval}|${order}`;
    const pages = Math.max(1, Math.ceil(times.length / PAGE));
    const page = at.of === of ? Math.min(at.page, pages - 1) : 0;
    const go = (to: number) => () => setAt({ of, page: to });
    const all = times.map((_, i) => (order === 'newest' ? times.length - 1 - i : i));
    const rows = all.slice(page * PAGE, (page + 1) * PAGE);
    const color = (id: number) => pens.find((p) => p.id === id)?.color;
    const hours = t('historyTools.analysis.hours');
    const name = (f: HistoryFunction) => t(`historyTools.function.${f}.name`);
    const cell = (g: HistorySeries, f: HistoryFunction, i: number) => formatFunction(f, g.columns[f]?.[i], g, lang, g.texts);
    const days = isDays(interval);
    const grouped = tags.length > 1 && shown.length > 1;
    const from = times[Math.min(...rows)], to = times[Math.max(...rows)];
    const instant = (ms: number) => (days ? formatDay(ms, data.tz, lang) : formatInstant(ms, data.tz, lang));

    const copy = async () => {
        const head = [t('historyTools.readings.begins'), ...tags.flatMap((g) => shown.map((f) => {
            const unit = unitOf(f, g, hours);
            return `${g.name}, ${name(f)}${unit && ` (${unit})`}`;
        }))];
        const lines = rows.map((i) => [instant(times[i]), ...tags.flatMap((g) => shown.map((f) => cell(g, f, i)))]);
        if (await copyText(toTabs([head, ...lines]))) toast.success(t('historyTools.analysis.copied'));
        else toast.error(t('historyTools.analysis.not_copied'));
    };

    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-3 in-data-panel:flex in-data-panel:min-h-0 in-data-panel:flex-1 in-data-panel:flex-col">
            <ReadingsFrame busy={q.isPlaceholderData} wide={tags.length * shown.length > 1}>
                <TableHeader>
                    {/* The names of the tags have a line of their own only over more than one calculation each. */}
                    {grouped && (
                        <TableRow>
                            <TableHead className="h-8" />
                            {tags.map((g) => <TableHead key={g.id} colSpan={shown.length} className="h-8 border-l text-left"><PenName tag={g} color={color(g.id)} unit={false} /></TableHead>)}
                        </TableRow>
                    )}
                    <TableRow className={cn(grouped && '[&>th]:top-8!')}>
                        <TableHead>{t('historyTools.readings.begins')}</TableHead>
                        {tags.flatMap((g) => shown.map((f, k) => {
                            const unit = unitOf(f, g, hours);
                            return (
                                <TableHead key={`${g.id}-${f}`} className={cn('whitespace-nowrap text-right', k === 0 && tags.length > 1 && 'border-l')}>
                                    {grouped || tags.length === 1 ? <>{name(f)}{unit && <span className="font-normal">, {unit}</span>}</> : <PenName tag={{ ...g, unit }} color={color(g.id)} className="max-w-56" />}
                                </TableHead>
                            );
                        }))}
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {rows.map((i) => (
                        <TableRow key={times[i]}>
                            <TableCell className="whitespace-nowrap py-1.5">
                                {days ? formatDay(times[i], data.tz, lang) : <Instant ms={times[i]} tz={data.tz} minutes={times[i] % 60_000 === 0} onInstant={onInstant} />}
                            </TableCell>
                            {tags.flatMap((g) => shown.map((f, k) => {
                                const text = cell(g, f, i);
                                return (
                                    <TableCell key={`${g.id}-${f}`} className={cn('whitespace-nowrap py-1.5 text-right tabular-nums', k === 0 && tags.length > 1 && 'border-l', text === MISSING && 'text-muted-foreground')}>
                                        {text}
                                    </TableCell>
                                );
                            }))}
                        </TableRow>
                    ))}
                </TableBody>
            </ReadingsFrame>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <div className="min-w-0 flex-1">
                    <Pager newest={order === 'newest'} previous={page > 0 ? go(page - 1) : undefined} next={page < pages - 1 ? go(page + 1) : undefined}
                        label={rows.length === 0 ? '' : t('historyTools.readings.values_shown', {
                            count: rows.length, n: formatNumber(rows.length, 0, lang), all: formatNumber(times.length, 0, lang), from: instant(from), to: instant(to),
                        })} />
                </div>
                {q.isFetching && <Loader2 size={16} className="animate-spin text-muted-foreground" aria-label={t('common.loading')} />}
                <Button type="button" variant="outline" size="sm" className="max-sm:hidden" onClick={() => void copy()}>{t('historyTools.analysis.copy')}</Button>
            </div>
        </div>
    );
}
