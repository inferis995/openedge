import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RefreshCw } from '@/components/icons';
import { areasApi } from '@/api/areas';
import { alarmWorkflowApi, formatSeconds, kpiTone, type AlarmKPI, type KPIPoint } from '@/api/alarmWorkflow';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { PriorityLabel, type PriorityLevel } from '@/components/ui/priority-mark';
import { RangeBar } from '@/components/ui/range-bar';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { cn } from '@/lib/utils';

const PERIODS = { '1h': 1, '24h': 24, '7d': 24 * 7, '30d': 24 * 30 };
type Period = keyof typeof PERIODS;
type Verdict = ReturnType<typeof kpiTone>;

const VERDICT_TONE = { good: 'neutral', warn: 'warning', bad: 'critical' } as const;

const Percent = ({ children }: { children: ReactNode }) => <>{children} <span className="text-muted-foreground">%</span></>;

interface Measure {
    id: string;
    label: string;
    hint?: string;
    value: number;
    decimals: number;
    acceptable: number;
    manageable: number;
    percent?: boolean;
    /** Nothing to judge: no alarm in the period. */
    skip?: boolean;
}

/** The figures of the period against the limits of ISA-18.2 and EEMUA 191. */
function StandardTable({ k, num }: { k: AlarmKPI; num: (v: number, d?: number) => string }) {
    const { t } = useTranslation();
    const lim = k.isa_targets;
    const rows: Measure[] = [
        { id: '10m', label: t('alarmwf.kpi.per_10min'), value: k.avg_per_10min, decimals: 2, acceptable: lim.acceptable_per_10min, manageable: lim.manageable_per_10min },
        { id: '1h', label: t('alarmwf.kpi.per_hour'), value: k.avg_per_hour, decimals: 1, acceptable: lim.acceptable_per_hour, manageable: lim.manageable_per_hour },
        { id: '1d', label: t('alarmwf.kpi.per_day'), value: k.avg_per_day, decimals: 0, acceptable: lim.acceptable_per_day, manageable: lim.manageable_per_day },
        {
            id: 'flood', label: t('alarmwf.kpi.flood'), value: k.percent_time_in_flood, decimals: 1, percent: true,
            hint: t('alarmwf.kpi.flood_hint', { n: num(k.flood_intervals), of: num(k.intervals_10min), threshold: k.flood_threshold }),
            acceptable: lim.max_percent_time_in_flood, manageable: lim.max_percent_time_in_flood * 5,
        },
        { id: 'top10', label: t('alarmwf.kpi.top10'), value: k.top10_percent, decimals: 1, percent: true, acceptable: lim.max_top10_percent, manageable: 20, skip: k.total === 0 },
    ];
    const show = (r: Measure, v: number, d = r.decimals) => (r.percent ? <Percent>{num(v, d)}</Percent> : num(v, d));
    return (
        <Card className="overflow-hidden max-sm:border-0 max-sm:bg-transparent">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('alarmwf.kpi.measure')}</TableHead>
                        <TableHead className="text-right">{t('alarmwf.kpi.measured')}</TableHead>
                        <TableHead className="w-[24%]" aria-hidden />
                        <TableHead className="text-right">{t('alarmwf.kpi.acceptable')}</TableHead>
                        <TableHead className="text-right">{t('alarmwf.kpi.manageable')}</TableHead>
                        <TableHead className="w-44">{t('alarmwf.kpi.verdict')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {rows.map((r) => {
                        const verdict: Verdict = kpiTone(r.value, r.acceptable, r.manageable);
                        const tone = r.skip ? 'neutral' : VERDICT_TONE[verdict];
                        return (
                            <TableRow key={r.id}>
                                <TableCell data-label={t('alarmwf.kpi.measure')}>
                                    <div className="max-sm:text-right">
                                        <div className="font-medium">{r.label}</div>
                                        {r.hint && <div className="text-xs text-muted-foreground">{r.hint}</div>}
                                    </div>
                                </TableCell>
                                <TableCell data-label={t('alarmwf.kpi.measured')} className="whitespace-nowrap text-right font-semibold"><span>{show(r, r.value)}</span></TableCell>
                                <TableCell className="max-sm:hidden" aria-hidden>
                                    <RangeBar value={r.value} max={r.manageable * 1.5} target={r.acceptable} tone={tone} />
                                </TableCell>
                                <TableCell data-label={t('alarmwf.kpi.acceptable')} className="whitespace-nowrap text-right text-muted-foreground"><span>{show(r, r.acceptable, 0)}</span></TableCell>
                                <TableCell data-label={t('alarmwf.kpi.manageable')} className="whitespace-nowrap text-right text-muted-foreground"><span>{show(r, r.manageable, 0)}</span></TableCell>
                                <TableCell data-label={t('alarmwf.kpi.verdict')}>
                                    {r.skip ? <span className="text-muted-foreground">–</span> : <StatusBadge tone={tone}>{t(`alarmwf.kpi.verdict_${verdict}`)}</StatusBadge>}
                                </TableCell>
                            </TableRow>
                        );
                    })}
                </TableBody>
            </Table>
        </Card>
    );
}

function PointTable({ title, description, rows, extra, bars, empty }: {
    title: string;
    description?: string;
    rows: KPIPoint[];
    extra?: { label: string; value: (p: KPIPoint) => ReactNode };
    /** Draws each row's share of the total, the longest first. */
    bars?: boolean;
    empty: string;
}) {
    const { t, i18n } = useTranslation();
    const longest = Math.max(1, ...rows.map((p) => p.percent ?? 0));
    return (
        <Section title={title} description={description}>
            {rows.length === 0 ? <p className="rounded-lg border bg-card px-4 py-3 text-sm text-muted-foreground">{empty}</p> : (
                <Card className="overflow-hidden max-sm:border-0 max-sm:bg-transparent">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('alarmwf.kpi.alarm')}</TableHead>
                                {bars && <TableHead className="w-[24%]" aria-hidden />}
                                <TableHead className="text-right">{t('alarmwf.kpi.count')}</TableHead>
                                {extra && <TableHead className="text-right">{extra.label}</TableHead>}
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {rows.map((p) => (
                                <TableRow key={p.point}>
                                    <TableCell data-label={t('alarmwf.kpi.alarm')}>
                                        <div className="min-w-0 max-sm:text-right">
                                            <div className="break-words font-medium">{p.message || p.tag}</div>
                                            {p.message && <div className="break-words text-xs text-muted-foreground">{p.tag}</div>}
                                        </div>
                                    </TableCell>
                                    {bars && (
                                        <TableCell className="max-sm:hidden" aria-hidden>
                                            <div className="mr-auto h-3 rounded-[2px] bg-signal-neutral" style={{ width: `${((p.percent ?? 0) / longest) * 100}%` }} />
                                        </TableCell>
                                    )}
                                    <TableCell data-label={t('alarmwf.kpi.count')} className="text-right font-semibold">{p.count.toLocaleString(i18n.language)}</TableCell>
                                    {extra && <TableCell data-label={extra.label} className="whitespace-nowrap text-right"><span>{extra.value(p)}</span></TableCell>}
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </Card>
            )}
        </Section>
    );
}

export default function AlarmKpiPage() {
    const { t, i18n } = useTranslation();
    const [period, setPeriod] = useState<Period>('24h');
    const [area, setArea] = useState('all');
    const { data: areas = [] } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const { data: k, isLoading, error, refetch, isFetching } = useQuery<AlarmKPI>({
        queryKey: ['alarm-kpi', period, area],
        // The window ends at each fetch, so refreshing brings the last alarms in.
        queryFn: () => {
            const to = new Date();
            return alarmWorkflowApi.kpi(new Date(to.getTime() - PERIODS[period] * 3600_000), to, area === 'all' ? undefined : Number(area));
        },
        refetchInterval: 60_000,
    });
    const num = (v: number, d = 0) => v.toLocaleString(i18n.language, { maximumFractionDigits: d, minimumFractionDigits: d });
    const percent = (v: number) => <Percent>{num(v, 1)}</Percent>;
    const when = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' }) : '–');
    const over = t(`alarmwf.kpi.period_${period}`);

    return (
        <div className="space-y-6">
            <PageHeader title={t('alarmwf.kpi.title')} description={t('alarmwf.kpi.subtitle')} />

            <Toolbar>
                <Segmented value={period} onValueChange={setPeriod} label={t('alarmwf.kpi.period')} className="max-sm:w-full"
                    options={(Object.keys(PERIODS) as Period[]).map((p) => ({ value: p, label: t(`alarmwf.kpi.range_${p}`) }))} />
                <Select value={area} onValueChange={setArea}>
                    <SelectTrigger className="w-56 max-sm:w-auto max-sm:flex-1" aria-label={t('alarmwf.kpi.area')}><SelectValue /></SelectTrigger>
                    <SelectContent>
                        <SelectItem value="all">{t('alarmwf.all_areas')}</SelectItem>
                        {areas.map((a) => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                    </SelectContent>
                </Select>
                <IconButton icon={RefreshCw} label={t('alarmsPage.refresh')} onClick={() => void refetch()} className={cn(isFetching && '[&_svg]:animate-spin')} />
            </Toolbar>

            {isLoading ? <PageSkeleton /> : error || !k ? <ErrorState error={error} onRetry={() => void refetch()} /> : (
                <div className="space-y-8">
                    <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                        <KpiTile label={t('alarmwf.kpi.total')} value={num(k.total)} period={over} />
                        <KpiTile label={t('alarmwf.kpi.standing')} value={num(k.standing_count)} />
                        <KpiTile label={t('alarmwf.kpi.peak_10min')} value={num(k.max_per_10min)} help={t('alarmwf.kpi.peak_help', { n: k.flood_threshold })}
                            tone={k.max_per_10min > k.flood_threshold ? 'warning' : undefined} />
                        <KpiTile label={t('alarmwf.kpi.mtta')} help={t('alarmwf.kpi.mtta_help')} value={formatSeconds(k.mtta_s)}
                            period={k.acked_within_target_pct !== null ? t('alarmwf.kpi.in_target', { pct: num(k.acked_within_target_pct) }) : undefined} />
                        <KpiTile label={t('alarmwf.kpi.mttr')} help={t('alarmwf.kpi.mttr_help')} value={formatSeconds(k.mttr_s)} className="max-md:col-span-2" />
                    </KpiGrid>

                    <Section title={t('alarmwf.kpi.standard_title')} description={t('alarmwf.kpi.standard_desc')}>
                        <StandardTable k={k} num={num} />
                    </Section>

                    <PointTable title={t('alarmwf.kpi.bad_actors')} description={t('alarmwf.kpi.bad_actors_desc')} rows={k.top} bars empty={t('alarmwf.kpi.none_period')}
                        extra={{ label: t('alarmwf.kpi.share'), value: (p) => percent(p.percent ?? 0) }} />

                    <div className="grid gap-8 lg:grid-cols-2 lg:gap-6">
                        <Section title={t('alarmwf.kpi.by_priority')} description={over}>
                            <ul className="divide-y rounded-lg border bg-card">
                                {([1, 2, 3, 4] as PriorityLevel[]).map((p) => {
                                    const n = k.by_priority[String(p)] ?? 0;
                                    return (
                                        <li key={p} className="grid grid-cols-[7rem_3rem_1fr_4rem] items-center gap-2 sm:grid-cols-[9rem_3.5rem_1fr_4.5rem] sm:gap-3 px-4 py-2.5 text-sm">
                                            <PriorityLabel level={p} active={n > 0}>{t(`alarmwf.priority.${p}`)}</PriorityLabel>
                                            <span className={cn('text-right', n ? 'font-semibold' : 'text-muted-foreground')}>{num(n)}</span>
                                            <RangeBar value={k.total ? (n / k.total) * 100 : 0} />
                                            <span className="text-right">{k.total ? percent((n / k.total) * 100) : '–'}</span>
                                        </li>
                                    );
                                })}
                            </ul>
                        </Section>
                        <Section title={t('alarmwf.kpi.state_now')} description={t('alarmwf.kpi.state_now_desc')}>
                            <DetailList className="rounded-lg border bg-card px-4">
                                <DetailItem label={t('alarmwf.kpi.stale')}>{num(k.stale_count)}</DetailItem>
                                <DetailItem label={t('alarmwf.kpi.shelved')}>{num(k.shelved_count)}</DetailItem>
                                <DetailItem label={t('alarmwf.kpi.suppressed')}>{num(k.suppressed_count)}</DetailItem>
                                <DetailItem label={t('alarmwf.kpi.out_of_service')}>{num(k.out_of_service_count)}</DetailItem>
                            </DetailList>
                        </Section>
                    </div>

                    <PointTable title={t('alarmwf.kpi.chattering_list')} description={t('alarmwf.kpi.chattering_desc')} rows={k.chattering} empty={t('alarmwf.kpi.none_chattering')}
                        extra={{ label: t('alarmwf.kpi.max_in_window'), value: (p) => (p.max_in_window === undefined ? '–' : num(p.max_in_window)) }} />
                    <PointTable title={t('alarmwf.kpi.fleeting_list')} description={t('alarmwf.kpi.fleeting_desc')} rows={k.fleeting} empty={t('alarmwf.kpi.none_fleeting')} />
                    <PointTable title={t('alarmwf.kpi.stale_list')} description={t('alarmwf.kpi.stale_desc')} rows={k.stale} empty={t('alarmwf.kpi.none_stale')}
                        extra={{ label: t('alarmwf.kpi.since'), value: (p) => when(p.since) }} />

                    <p className="text-sm text-muted-foreground">{t('alarmwf.kpi.report_hint')}</p>
                </div>
            )}
        </div>
    );
}
