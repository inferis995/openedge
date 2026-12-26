import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import type { HistorySeries, Quality } from '@/api/history';
import { Loader2, Table2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip } from '@/components/verticals/kit';
import { usePhone } from '@/hooks/usePhone';
import { copyText } from '@/lib/copyText';
import { toTabs } from '@/lib/historyAnalysis';
import { historyError } from '@/lib/historyErrors';
import { formatClock, formatDay, formatDuration, formatInstant, formatNumber, formatValue, MISSING, stateName, withUnit } from '@/lib/historyFormat';
import { describeRows, needsMs, type ReadingsPage } from '@/lib/readingsPage';
import { cn } from '@/lib/utils';
import { BOX_LOADING } from './box';
import { Pager } from './Pager';
import { PenName } from './PenName';
import { ReadingsFrame } from './ReadingsFrame';
import { useStoredReadings, type ReadingsOrder } from './useReadings';

interface Props {
    /** One tag, with how long after the one before each reading came; or some, side by side. */
    pens: { id: number; color: string }[];
    period: { from: number; to: number };
    tz: string;
    order: ReadingsOrder;
    onInstant?: (ms: number) => void;
}

/** The readings as they were stored. */
export function StoredReadings({ pens, period, tz, order, onInstant }: Props) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const phone = usePhone();
    const q = useStoredReadings(pens.map((p) => p.id), period, tz, order);
    const { data, error } = q;
    if (error) return <ErrorState title={t('historyTools.readings.failed')} error={historyError(error, t)} onRetry={() => void q.refetch()} />;
    if (!data) return <PageSkeleton rows={8} className={BOX_LOADING} />;

    const one = data.tags.length === 1;
    const ms = needsMs(data.rows);
    const color = (id: number) => pens.find((p) => p.id === id)?.color;
    const beside = one ? describeRows(data, order === 'newest') : [];
    // The value a period begins with stands at the end where the period begins.
    const first = order === 'oldest' ? q.page === 0 : data.next === undefined;
    const before = first && <BeforeRow data={data} columns={!one ? data.tags.length + 1 : phone ? 3 : 4} onInstant={onInstant} />;

    if (data.rows.length === 0 && q.page === 0) return <NoReadings data={data} onInstant={onInstant} />;

    const time = (at: number) => <Instant ms={at} tz={data.tz} precise={ms} onInstant={onInstant} />;
    const rows = data.rows.map((r, i) => (
        <TableRow key={r.time} className={cn(r.cells.every((c) => !c || c.value === null) && 'bg-muted/50')}>
            <TableCell className="whitespace-nowrap py-1.5">{time(r.time)}</TableCell>
            {one ? <OneTag tag={data.tags[0]} cell={r.cells[0]} {...beside[i]} openEnd={beside[i].gapUntil === q.period.to} tz={data.tz} phone={phone} />
                : r.cells.map((c, k) => (
                    <TableCell key={data.tags[k].id} className="whitespace-nowrap py-1.5 text-right">{c && <Value tag={data.tags[k]} value={c.value} quality={c.quality} />}</TableCell>
                ))}
        </TableRow>
    ));

    const shown = data.rows.map((r) => r.time);
    const oldest = Math.min(...shown), newest = Math.max(...shown);
    const precision = ms ? 'ms' : 'second';
    const copy = async () => {
        const words = (c: ReadingsPage['rows'][number]['cells'][number], k: number) =>
            (!c ? '' : c.value === null ? t('historyTools.readings.no_data') : formatValue(c.value, data.tags[k], lang, data.tags[k].texts));
        const head = one
            ? [t('historyTools.readings.time'), heading(data.tags[0]), t('historyTools.readings.quality'), t('historyTools.readings.since')]
            : [t('historyTools.readings.time'), ...data.tags.map(heading)];
        const lines = data.rows.map((r, i) => [formatInstant(r.time, data.tz, lang, precision), ...r.cells.map(words),
            ...(one ? [t(`historyTools.quality.${r.cells[0]?.quality ?? 0}`), formatDuration(beside[i].since, lang)] : [])]);
        if (await copyText(toTabs([head, ...lines]))) toast.success(t('historyTools.analysis.copied'));
        else toast.error(t('historyTools.analysis.not_copied'));
    };

    return (
        <div className={cn('grid grid-cols-[minmax(0,1fr)] gap-3 in-data-panel:flex in-data-panel:min-h-0 in-data-panel:flex-1 in-data-panel:flex-col', one && 'max-w-4xl in-data-panel:max-w-none')}>
            <ReadingsFrame busy={q.isPlaceholderData} wide={!one}>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('historyTools.readings.time')}</TableHead>
                        {one ? (
                            <>
                                <TableHead className="text-right">{withUnit(t('historyTools.readings.value'), data.tags[0].unit && `(${data.tags[0].unit})`)}</TableHead>
                                {!phone && <TableHead>{t('historyTools.readings.quality')}</TableHead>}
                                <TableHead className="text-right">{t('historyTools.readings.since')}</TableHead>
                            </>
                        ) : data.tags.map((g) => <TableHead key={g.id} className="max-w-56 text-right"><PenName tag={g} color={color(g.id)} /></TableHead>)}
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {order === 'oldest' && before}
                    {rows}
                    {order === 'newest' && before}
                </TableBody>
            </ReadingsFrame>
            <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <div className="min-w-0 flex-1">
                    <Pager newest={order === 'newest'} previous={q.previous} next={q.next} busy={q.isPlaceholderData}
                        tip={!one && <InfoTip label={t('historyTools.readings.empty_cell_about')} className="max-sm:size-11">{t('historyTools.readings.empty_cell')}</InfoTip>}
                        label={shown.length === 0 ? '' : t('historyTools.readings.shown', {
                            count: shown.length, n: formatNumber(shown.length, 0, lang),
                            from: formatInstant(oldest, data.tz, lang, 'second'), to: formatInstant(newest, data.tz, lang, 'second'),
                        })} />
                </div>
                {q.isFetching && <Loader2 size={16} className="animate-spin text-muted-foreground" aria-label={t('common.loading')} />}
                <Button type="button" variant="outline" size="sm" className="max-sm:hidden" onClick={() => void copy()}>{t('historyTools.analysis.copy')}</Button>
            </div>
        </div>
    );
}

const heading = (g: HistorySeries) => (g.unit ? `${g.name} (${g.unit})` : g.name);

/** When it was: the day quieter than the hour, and a way to the chart. A phone leaves out the year, which the period says. */
export function Instant({ ms, tz, precise, minutes, onInstant }: { ms: number; tz: string; precise?: boolean; minutes?: boolean; onInstant?: (ms: number) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const day = formatDay(ms, tz, lang);
    const text = (
        <>
            <span className="text-muted-foreground">{day.slice(0, 5)}<span className="max-sm:hidden">{day.slice(5)}</span></span> {formatClock(ms, tz, lang, precise ? 'ms' : minutes ? 'minute' : 'second')}
        </>
    );
    if (!onInstant) return text;
    return (
        <button type="button" onClick={() => onInstant(ms)} title={t('historyTools.analysis.show_instant', { time: formatInstant(ms, tz, lang, precise ? 'ms' : 'second') })}
            className="-mx-1 rounded-sm px-1 text-left underline-offset-2 hover:text-primary hover:underline max-sm:min-h-10">
            {text}
        </button>
    );
}

function Value({ tag, value, quality }: { tag: HistorySeries; value: number | null; quality: Quality }) {
    const { t, i18n } = useTranslation();
    if (value === null) return <span className="text-muted-foreground">{t('historyTools.readings.no_data')}</span>;
    return (
        <span className="inline-grid justify-items-end">
            <span className="tabular-nums" title={stateName(value, tag) ? String(value) : undefined}>{formatValue(value, tag, i18n.language, tag.texts)}</span>
            {quality === 1 && <span className="text-xs text-status-warning">{t('historyTools.quality.1')}</span>}
        </span>
    );
}

/** The cells of a reading of the only tag: a gap says until when there was nothing. */
function OneTag({ tag, cell, since, gapUntil, openEnd, tz, phone }: {
    tag: HistorySeries;
    cell: { value: number | null; quality: Quality } | undefined;
    since: number | null;
    gapUntil: number | null;
    /** The gap goes on beyond the period. */
    openEnd: boolean;
    tz: string;
    /** There the quality has no column: it stands under the value, when there is something to say. */
    phone: boolean;
}) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const value = cell?.value ?? null, quality = cell?.quality ?? 0;
    const gone = <TableCell className="whitespace-nowrap py-1.5 text-right tabular-nums text-muted-foreground">{formatDuration(since, lang)}</TableCell>;
    if (value === null) {
        const until = openEnd ? t('historyTools.readings.gap_open') : t('historyTools.readings.gap', { until: formatInstant(gapUntil, tz, lang, 'second') });
        return (
            <>
                <TableCell className="py-1.5 text-right">
                    <Value tag={tag} value={null} quality={2} />
                    {phone && <span className="block text-xs text-muted-foreground">{until}</span>}
                </TableCell>
                {!phone && <TableCell className="whitespace-nowrap py-1.5 text-muted-foreground">{until}</TableCell>}
                {gone}
            </>
        );
    }
    return (
        <>
            <TableCell className="whitespace-nowrap py-1.5 text-right"><Value tag={tag} value={value} quality={phone ? quality : 0} /></TableCell>
            {!phone && <TableCell className={cn('whitespace-nowrap py-1.5', quality === 0 ? 'text-muted-foreground' : 'text-status-warning')}>{t(`historyTools.quality.${quality}`)}</TableCell>}
            {gone}
        </>
    );
}

/** What each tag was at when the period began: read before it, and still so. */
function BeforeRow({ data, columns, onInstant }: { data: ReadingsPage; columns: number; onInstant?: (ms: number) => void }) {
    const { t } = useTranslation();
    if (!data.before.some(Boolean)) return null;
    const said = (k: number): ReactNode => {
        const b = data.before[k];
        return b ? <Value tag={data.tags[k]} value={b.value} quality={b.quality} /> : <span className="text-muted-foreground">{MISSING}</span>;
    };
    const b = data.before[0];
    return (
        <TableRow className="bg-muted/50">
            {data.tags.length === 1 && b ? (
                <TableCell colSpan={columns} className="py-2">
                    {b.value === null ? <span className="text-muted-foreground">{t('historyTools.readings.before_gap')}</span> : (
                        <>
                            <span className="text-muted-foreground">{t('historyTools.readings.before')}</span> {said(0)}
                            <span className="text-muted-foreground">, {t('historyTools.readings.read_at')}</span>
                        </>
                    )} <Instant ms={b.time} tz={data.tz} onInstant={onInstant} />
                </TableCell>
            ) : (
                <>
                    <TableCell className="py-1.5 text-muted-foreground">{t('historyTools.readings.before')}</TableCell>
                    {data.tags.map((g, k) => <TableCell key={g.id} className="whitespace-nowrap py-1.5 text-right">{said(k)}</TableCell>)}
                </>
            )}
        </TableRow>
    );
}

/** Nothing was read in the period: that is not "no value", when one was read before it. */
function NoReadings({ data, onInstant }: { data: ReadingsPage; onInstant?: (ms: number) => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language;
    const known = data.tags.flatMap((g, k) => { const b = data.before[k]; return b ? [{ g, b }] : []; });
    return (
        <div className="rounded-lg border bg-card in-data-panel:border-0">
            <EmptyState icon={Table2} title={t('historyTools.readings.none')}
                description={known.length ? t('historyTools.readings.none_but') : t(data.tags.some((g) => !g.historize) ? 'historyTools.readings.none_not_stored' : 'historyTools.readings.none_help')}
                action={known.length > 0 && (
                    <ul className="grid gap-1 text-sm">
                        {known.map(({ g, b }) => (
                            <li key={g.id}>
                                <span className="font-medium">{g.name}</span>: {b.value === null ? t('historyTools.readings.no_data') : withUnit(formatValue(b.value, g, lang, g.texts), g.unit)}
                                <span className="text-muted-foreground">, {t('historyTools.readings.read_at')}</span> <Instant ms={b.time} tz={data.tz} onInstant={onInstant} />
                            </li>
                        ))}
                    </ul>
                )} />
        </div>
    );
}
