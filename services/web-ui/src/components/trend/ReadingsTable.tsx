import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { HISTORY_FUNCTIONS, historyApi, type HistoryFunction } from '@/api/history';
import { ChevronDown, Table2 } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuCheckboxItem, DropdownMenuContent, DropdownMenuLabel, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { Segmented } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { IntervalValues } from '@/components/trend/panels/IntervalValues';
import { StoredReadings } from '@/components/trend/panels/StoredReadings';
import { useTagNames, type ReadingsOrder } from '@/components/trend/panels/useReadings';
import { usePhone } from '@/hooks/usePhone';
import { MAX_ANALYSED } from '@/lib/historyAnalysis';
import { niceInterval, usefulIntervals } from '@/lib/historyExport';
import { browserZone, formatDay, formatNumber, zoneDiffers } from '@/lib/historyFormat';

export interface ReadingsTableProps {
    /** Without a name it is asked for: to choose among them it takes one. */
    pens: { id: number; color: string; name?: string }[];
    period: { from: number; to: number }; // epoch ms
    tz: string;
    onInstant?: (ms: number) => void;
}

/** So many values are still a table that someone goes through. */
const MOST = 5000;

/** The readings as they were stored, or values at an interval: a page at a time. */
export function ReadingsTable({ pens, period, tz, onInstant }: ReadingsTableProps) {
    const { t } = useTranslation();
    const [content, setContent] = useState<'readings' | 'values'>('readings');
    const [order, setOrder] = useState<ReadingsOrder>('newest');
    const phone = usePhone();
    const [chosen, setOnly] = useState<number | null | undefined>();
    const [picked, setPicked] = useState<string | null>(null);
    const [functions, setFunctions] = useState<HistoryFunction[]>(['average', 'min', 'max']);
    const names = useTagNames(pens);
    // Side by side they do not fit on a phone: there it begins with one.
    const only = chosen === undefined ? (phone ? pens[0]?.id ?? null : null) : chosen;

    if (pens.length === 0) {
        return <EmptyState icon={Table2} title={t('historyTools.analysis.no_tags')} description={t('historyTools.readings.no_tags_help')} />;
    }
    const span = period.to - period.from;
    const intervals = usefulIntervals(span, MOST);
    // One chosen for a shorter period may be too fine for this one.
    const interval = picked && intervals.includes(picked) ? picked : niceInterval(span, 200);
    const shown = pens.some((p) => p.id === only) ? pens.filter((p) => p.id === only) : pens.slice(0, MAX_ANALYSED);
    const toggle = (f: HistoryFunction) =>
        setFunctions((v) => (v.includes(f) ? (v.length > 1 ? v.filter((x) => x !== f) : v) : HISTORY_FUNCTIONS.filter((x) => x === f || v.includes(x))));
    const shared = { pens: shown, period, tz, order, onInstant };

    return (
        <div className="grid grid-cols-[minmax(0,1fr)] gap-4 in-data-panel:flex in-data-panel:h-full in-data-panel:flex-col in-data-panel:gap-3">
            <div className="flex flex-wrap items-center gap-2">
                <Segmented label={t('historyTools.readings.what')} value={content} onValueChange={setContent} className="[&>button]:flex-none"
                    options={[{ value: 'readings', label: t('historyTools.readings.stored') }, { value: 'values', label: t('historyTools.readings.values') }]} />
                {pens.length > 1 && (
                    <NativeSelect aria-label={t('historyTools.readings.which')} value={only ?? ''} onChange={(e) => setOnly(e.target.value ? Number(e.target.value) : null)}
                        className="sm:max-w-64 max-sm:min-w-0 max-sm:flex-1 max-sm:basis-[45%]">
                        <option value="">{t('historyTools.readings.all_tags')}</option>
                        {pens.map((p) => <option key={p.id} value={p.id}>{names.get(p.id) ?? `Tag ${p.id}`}</option>)}
                    </NativeSelect>
                )}
                {content === 'values' && (
                    <>
                        <NativeSelect aria-label={t('historyTools.export.interval')} value={interval} onChange={(e) => setPicked(e.target.value)} className="max-sm:min-w-0 max-sm:flex-1 max-sm:basis-[45%]">
                            {intervals.map((iv) => <option key={iv} value={iv}>{t('historyTools.readings.every', { interval: t(`historyTools.each.${iv}`) })}</option>)}
                        </NativeSelect>
                        <DropdownMenu>
                            <DropdownMenuTrigger asChild>
                                <Button type="button" variant="outline" className="max-w-full max-sm:h-11 max-sm:min-w-0 max-sm:flex-1 max-sm:basis-full max-sm:justify-between">
                                    <span className="truncate font-normal">{functions.length > 3 ? t('historyTools.readings.functions', { count: functions.length }) : functions.map((f) => t(`historyTools.function.${f}.name`)).join(', ')}</span>
                                    <ChevronDown size={16} className="text-muted-foreground" aria-hidden />
                                </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="start" className="max-h-[var(--radix-dropdown-menu-content-available-height)] overflow-y-auto">
                                <DropdownMenuLabel>{t('historyTools.export.functions')}</DropdownMenuLabel>
                                {HISTORY_FUNCTIONS.map((f) => (
                                    <DropdownMenuCheckboxItem key={f} checked={functions.includes(f)} onCheckedChange={() => toggle(f)} onSelect={(e) => e.preventDefault()}
                                        title={t(`historyTools.function.${f}.help`)}>
                                        {t(`historyTools.function.${f}.name`)}
                                    </DropdownMenuCheckboxItem>
                                ))}
                            </DropdownMenuContent>
                        </DropdownMenu>
                    </>
                )}
                <Segmented label={t('historyTools.readings.order')} value={order} onValueChange={setOrder} className="[&>button]:flex-none sm:ml-auto"
                    options={[{ value: 'newest', label: t('historyTools.readings.newest_first') }, { value: 'oldest', label: t('historyTools.readings.oldest_first') }]} />
            </div>
            {pens.length > MAX_ANALYSED && only === null && <p className="text-sm text-status-warning">{t('historyTools.readings.first_only', { n: MAX_ANALYSED })}</p>}
            {content === 'readings' && <Kept tag={shown[0].id} from={period.from} tz={tz} />}
            {content === 'readings'
                ? <StoredReadings {...shared} />
                : <IntervalValues {...shared} interval={interval} functions={functions} />}
            {zoneDiffers(tz, period.to) && <p className="text-xs text-muted-foreground">{t('historyTools.period.zone', { zone: tz, mine: browserZone() })}</p>}
        </div>
    );
}

/** Of a period that begins before the oldest readings that are kept: that they are gone, and what is left. */
function Kept({ tag, from, tz }: { tag: number; from: number; tz: string }) {
    const { t, i18n } = useTranslation();
    const [now] = useState(() => Date.now());
    const { data: days } = useQuery({
        queryKey: ['history', 'kept'],
        queryFn: async ({ signal }) => (await historyApi.storage.list({ tag_ids: [tag], limit: 1 }, signal)).retention_days,
        enabled: from < now - 86400e3, staleTime: 10 * 60_000, retry: false,
    });
    const since = days ? now - days * 86400e3 : -Infinity;
    // To the day: "the last year" of readings kept for a year is all there.
    if (from > since - 86400e3) return null;
    return <p className="text-sm text-status-warning">{t('historyTools.readings.kept', { days: formatNumber(days, 0, i18n.language), since: formatDay(since, tz, i18n.language) })}</p>;
}
