import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { RefreshCw } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Skeleton } from '@/components/ui/skeleton';
import { cn } from '@/lib/utils';
import { areasApi } from '@/api/areas';
import { alarmWorkflowApi, formatSeconds, kpiTone, type AlarmKPI, type KPIPoint } from '@/api/alarmWorkflow';

const PERIODS: Record<string, number> = { '1h': 1, '24h': 24, '7d': 24 * 7, '30d': 24 * 30 };

const TONE = {
    good: 'text-emerald-600 dark:text-emerald-400',
    warn: 'text-amber-600 dark:text-amber-400',
    bad: 'text-red-600 dark:text-red-400',
    none: '',
};

function Tile({ label, value, hint, tone = 'none' }: { label: string; value: string; hint?: string; tone?: keyof typeof TONE }) {
    return (
        <Card>
            <CardContent className="p-4">
                <div className="text-xs text-muted-foreground">{label}</div>
                <div className={cn('text-2xl font-semibold tabular-nums mt-1', TONE[tone])}>{value}</div>
                {hint && <div className="text-[11px] text-muted-foreground mt-0.5">{hint}</div>}
            </CardContent>
        </Card>
    );
}

function PointTable({ title, rows, extra }: { title: string; rows: KPIPoint[]; extra?: { label: string; value: (p: KPIPoint) => string } }) {
    const { t } = useTranslation();
    return (
        <Card>
            <CardHeader className="pb-2"><CardTitle className="text-base">{title}</CardTitle></CardHeader>
            <CardContent className="p-0">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('alarmwf.kpi.tag')}</TableHead>
                            <TableHead>{t('alarmwf.kpi.message')}</TableHead>
                            <TableHead className="text-right">{t('alarmwf.kpi.count')}</TableHead>
                            {extra && <TableHead className="text-right">{extra.label}</TableHead>}
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.length === 0 && <TableRow><TableCell colSpan={4} className="text-center text-sm text-muted-foreground py-6">{t('alarmwf.kpi.none')}</TableCell></TableRow>}
                        {rows.map(p => (
                            <TableRow key={p.point}>
                                <TableCell className="font-medium">{p.tag}</TableCell>
                                <TableCell className="text-muted-foreground">{p.message}</TableCell>
                                <TableCell className="text-right tabular-nums">{p.count}</TableCell>
                                {extra && <TableCell className="text-right tabular-nums">{extra.value(p)}</TableCell>}
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
        </Card>
    );
}

export default function AlarmKpiPage() {
    const { t, i18n } = useTranslation();
    const [period, setPeriod] = useState('24h');
    const [area, setArea] = useState('all');
    const { data: areas = [] } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const range = useMemo(() => {
        const to = new Date();
        return { from: new Date(to.getTime() - PERIODS[period] * 3600_000), to };
    }, [period]);
    const { data: k, isLoading, refetch, isFetching } = useQuery<AlarmKPI>({
        queryKey: ['alarm-kpi', period, area, range.to.getTime()],
        queryFn: () => alarmWorkflowApi.kpi(range.from, range.to, area === 'all' ? undefined : Number(area)),
        refetchInterval: 60_000,
    });
    const num = (v: number, d = 0) => v.toLocaleString(i18n.language, { maximumFractionDigits: d, minimumFractionDigits: d });

    return (
        <div className="space-y-4">
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div>
                    <h1 className="text-2xl font-semibold tracking-tight">{t('alarmwf.kpi.title')}</h1>
                    <p className="text-sm text-muted-foreground">{t('alarmwf.kpi.subtitle')}</p>
                </div>
                <div className="flex items-center gap-2">
                    <Select value={area} onValueChange={setArea}>
                        <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="all">{t('alarmwf.all_areas')}</SelectItem>
                            {areas.map(a => <SelectItem key={a.id} value={String(a.id)}>{a.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <Select value={period} onValueChange={setPeriod}>
                        <SelectTrigger className="w-36"><SelectValue /></SelectTrigger>
                        <SelectContent>
                            {Object.keys(PERIODS).map(p => <SelectItem key={p} value={p}>{t(`alarmwf.kpi.period_${p}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    <Button variant="outline" size="icon" onClick={() => refetch()} title={t('alarmsPage.refresh')}>
                        <RefreshCw className={cn('h-4 w-4', isFetching && 'animate-spin')} />
                    </Button>
                </div>
            </div>

            {isLoading || !k ? (
                <div className="grid grid-cols-2 md:grid-cols-4 gap-3">{Array.from({ length: 8 }).map((_, i) => <Skeleton key={i} className="h-24" />)}</div>
            ) : (
                <>
                    <div className="grid grid-cols-2 md:grid-cols-4 xl:grid-cols-6 gap-3">
                        <Tile label={t('alarmwf.kpi.total')} value={num(k.total)} />
                        <Tile label={t('alarmwf.kpi.per_10min')} value={num(k.avg_per_10min, 2)}
                            hint={t('alarmwf.kpi.target', { a: k.isa_targets.acceptable_per_10min, m: k.isa_targets.manageable_per_10min })}
                            tone={kpiTone(k.avg_per_10min, k.isa_targets.acceptable_per_10min, k.isa_targets.manageable_per_10min)} />
                        <Tile label={t('alarmwf.kpi.per_hour')} value={num(k.avg_per_hour, 1)}
                            hint={t('alarmwf.kpi.target', { a: k.isa_targets.acceptable_per_hour, m: k.isa_targets.manageable_per_hour })}
                            tone={kpiTone(k.avg_per_hour, k.isa_targets.acceptable_per_hour, k.isa_targets.manageable_per_hour)} />
                        <Tile label={t('alarmwf.kpi.per_day')} value={num(k.avg_per_day, 0)}
                            hint={t('alarmwf.kpi.target', { a: k.isa_targets.acceptable_per_day, m: k.isa_targets.manageable_per_day })}
                            tone={kpiTone(k.avg_per_day, k.isa_targets.acceptable_per_day, k.isa_targets.manageable_per_day)} />
                        <Tile label={t('alarmwf.kpi.peak_10min')} value={num(k.max_per_10min)} />
                        <Tile label={t('alarmwf.kpi.flood')} value={`${num(k.percent_time_in_flood, 1)} %`}
                            hint={t('alarmwf.kpi.flood_hint', { n: k.flood_intervals, of: k.intervals_10min, threshold: k.flood_threshold })}
                            tone={kpiTone(k.percent_time_in_flood, k.isa_targets.max_percent_time_in_flood, k.isa_targets.max_percent_time_in_flood * 5)} />
                        <Tile label={t('alarmwf.kpi.top10')} value={`${num(k.top10_percent, 1)} %`}
                            tone={k.total === 0 ? 'none' : kpiTone(k.top10_percent, k.isa_targets.max_top10_percent, 20)} />
                        <Tile label="MTTA" value={formatSeconds(k.mtta_s)}
                            hint={k.acked_within_target_pct !== null ? t('alarmwf.kpi.in_target', { pct: num(k.acked_within_target_pct, 0) }) : undefined} />
                        <Tile label="MTTR" value={formatSeconds(k.mttr_s)} />
                        <Tile label={t('alarmwf.kpi.standing')} value={num(k.standing_count)} />
                        <Tile label={t('alarmwf.kpi.stale')} value={num(k.stale_count)} tone={k.stale_count > 0 ? 'warn' : 'good'} />
                        <Tile label={t('alarmwf.kpi.chattering')} value={num(k.chattering.length)} tone={k.chattering.length > 0 ? 'warn' : 'good'} />
                        <Tile label={t('alarmwf.kpi.fleeting')} value={num(k.fleeting_count)} />
                        <Tile label={t('alarmwf.state.SHLVD')} value={num(k.shelved_count)} />
                        <Tile label={t('alarmwf.state.DSUPR')} value={num(k.suppressed_count)} />
                        <Tile label={t('alarmwf.state.OOSRV')} value={num(k.out_of_service_count)} />
                        {[1, 2, 3, 4].map(p => <Tile key={p} label={t(`alarmwf.priority.${p}`)} value={num(k.by_priority[String(p)] ?? 0)} />)}
                    </div>
                    <div className="grid grid-cols-1 xl:grid-cols-2 gap-4">
                        <PointTable title={t('alarmwf.kpi.bad_actors')} rows={k.top}
                            extra={{ label: t('alarmwf.kpi.share'), value: p => `${num(p.percent ?? 0, 1)} %` }} />
                        <PointTable title={t('alarmwf.kpi.chattering_list')} rows={k.chattering}
                            extra={{ label: t('alarmwf.kpi.max_in_window'), value: p => String(p.max_in_window ?? '') }} />
                        <PointTable title={t('alarmwf.kpi.fleeting_list')} rows={k.fleeting} />
                        <PointTable title={t('alarmwf.kpi.stale_list')} rows={k.stale}
                            extra={{ label: t('alarmwf.kpi.since'), value: p => (p.since ? new Date(p.since).toLocaleString(i18n.language) : '') }} />
                    </div>
                    <p className="text-xs text-muted-foreground">{t('alarmwf.kpi.report_hint')}</p>
                </>
            )}
        </div>
    );
}
