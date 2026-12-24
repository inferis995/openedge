import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Gauge, TrendingUp } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput } from '@/components/ui/filters';
import { ErrorState, QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { oeeForecastApi, type Band, type ForecastOverviewTag, type OEEForecast, type PeriodTotal } from '@/api/forecast';
import { PeriodName, PeriodValue } from '@/components/forecast/PeriodTotals';
import { InfoTip, Section } from '@/components/verticals/kit';
import { gatewayText } from '@/lib/forecastUi';
import { formatLiveValue } from '@/lib/format';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

const PERIODS: PeriodTotal['period'][] = ['shift', 'day', 'month'];

/**
 * Production: where the counters and the OEE will be at the end of the shift,
 * the day and the month — measured so far, forecast for the rest.
 */
export function ProductionSection({ tags, tagsError, onRetryTags }: {
    tags: ForecastOverviewTag[];
    /** Why the tags are missing, when they did not load. */
    tagsError?: unknown;
    onRetryTags?: () => void;
}) {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const { data: oee = [], isLoading, error, refetch } = useQuery({
        queryKey: ['forecast-oee', selectedOrgId],
        queryFn: () => oeeForecastApi.list(),
        refetchInterval: 60_000,
    });
    const [query, setQuery] = useState('');
    const totals = useMemo(() => {
        const q = query.trim().toLowerCase();
        return tags.filter(tg => (tg.periods?.length ?? 0) > 0 && (!q ||
            [tg.alias, tg.gateway_name, tg.area_name, tg.site_name].some(s => s.toLowerCase().includes(q))));
    }, [tags, query]);
    const anyTotals = tags.some(tg => (tg.periods?.length ?? 0) > 0);
    const hasShift = totals.some(tg => tg.periods?.some(p => p.period === 'shift'));
    const cols = PERIODS.filter(p => p !== 'shift' || hasShift);

    return (
        <div className="space-y-8">
            <Section title={<>{t('forecast.oee_title')} <InfoTip>{t('forecast.oee_formula')}</InfoTip></>} description={t('forecast.oee_intro')}>
                <QueryState isLoading={isLoading} error={oee.length ? undefined : error} onRetry={() => void refetch()}>
                    {oee.length === 0
                        ? <EmptyState icon={Gauge} title={t('forecast.oee_empty')} description={t('forecast.oee_empty_desc')}
                            action={<Button asChild variant="outline"><Link to="/settings/modules/oee-profiles">{t('forecast.oee_empty_link')}</Link></Button>} />
                        : <OeeTable rows={oee} />}
                </QueryState>
            </Section>

            <Section title={t('forecast.totals_title')} description={t('forecast.totals_intro')}
                actions={anyTotals && <SearchInput value={query} onValueChange={setQuery} placeholder={t('forecast.search')} aria-label={t('forecast.search')} className="sm:w-72" />}>
                {tagsError ? <ErrorState error={tagsError} onRetry={onRetryTags} />
                    : !anyTotals ? <EmptyState icon={TrendingUp} title={t('forecast.totals_empty')} description={t('forecast.totals_empty_desc')} />
                    : totals.length === 0 ? <EmptyState icon={TrendingUp} title={t('forecast.empty_filtered')} />
                        : (
                            <Card className="overflow-hidden max-sm:border-0 max-sm:bg-transparent">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('forecast.col_tag')}</TableHead>
                                            {cols.map(p => <TableHead key={p} className="text-right"><PeriodName p={{ period: p }} /></TableHead>)}
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {totals.map(tg => (
                                            <TableRow key={tg.tag_id}>
                                                <TableCell data-label={t('forecast.col_tag')}>
                                                    <div className="min-w-0 max-sm:text-right">
                                                        <div className="break-words font-medium">{tg.alias}</div>
                                                        <div className="text-xs text-muted-foreground">{tg.site_name}, {gatewayText(tg.gateway_name)}</div>
                                                    </div>
                                                </TableCell>
                                                {cols.map(c => {
                                                    const p = tg.periods?.find(x => x.period === c);
                                                    return (
                                                        <TableCell key={c} data-label={t(`forecast.period_${c}`)} className="text-right">
                                                            {p ? <PeriodValue p={p} kind={tg.kind} unit={tg.unit} compact /> : <span className="text-muted-foreground">—</span>}
                                                        </TableCell>
                                                    );
                                                })}
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </Card>
                        )}
            </Section>
        </div>
    );
}

function OeeTable({ rows }: { rows: OEEForecast[] }) {
    const { t, i18n } = useTranslation();
    const n = (x: number, d = 0) => formatLiveValue(x, d, i18n.language);
    const pct = (x: number) => <>{n(x)} <span className="font-normal text-muted-foreground">%</span></>;
    const dash = <span className="text-muted-foreground">—</span>;
    const factor = (b: Band | undefined, missing = false) => (!b ? dash : missing ? <span className="text-muted-foreground">{t('forecast.oee_not_forecast')}</span> : pct(b.q50));
    const until = (o: OEEForecast) => {
        if (!o.period || !o.end) return null;
        const at = t('forecast.oee_until', { at: new Date(o.end).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }) });
        return <>{o.period === 'shift' ? <PeriodName p={{ period: 'shift', name: o.period_name }} /> : t('forecast.period_day')}, {at}</>;
    };
    const anyMissing = rows.some(o => o.oee && (o.missing.includes('run_time') || o.missing.includes('good')));
    return (
        <div className="space-y-2">
            <Card className="overflow-hidden max-sm:border-0 max-sm:bg-transparent">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('forecast.oee_profile')}</TableHead>
                            <TableHead className="text-right">{t('forecast.oee_expected')}</TableHead>
                            <TableHead className="w-[16%]" aria-hidden />
                            <TableHead className="text-right">{t('forecast.oee_target')}</TableHead>
                            <TableHead className="text-right">{t('forecast.oee_availability')}</TableHead>
                            <TableHead className="text-right">{t('forecast.oee_performance')}</TableHead>
                            <TableHead className="text-right">{t('forecast.oee_quality')}</TableHead>
                            <TableHead className="text-right">{t('forecast.oee_pieces')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {rows.map(o => {
                            const below = !!o.oee && o.target_oee > 0 && o.oee.q50 < o.target_oee;
                            return (
                                <TableRow key={o.profile_id}>
                                    <TableCell data-label={t('forecast.oee_profile')}>
                                        <div className="min-w-0 max-sm:text-right">
                                            <div className="font-medium">{o.name}</div>
                                            <div className="text-xs text-muted-foreground">
                                                {o.oee ? until(o) : t('forecast.oee_no_pieces')}
                                                {o.oee && o.extrapolated && <span title={t('forecast.period_extrapolated_hint')}> ({t('forecast.period_extrapolated')})</span>}
                                            </div>
                                        </div>
                                    </TableCell>
                                    <TableCell data-label={t('forecast.oee_expected')} className="whitespace-nowrap text-right">
                                        {o.oee ? (
                                            <div>
                                                <div className={cn('text-base font-semibold', below && 'text-status-warning')}>{pct(o.oee.q50)}</div>
                                                <div className="text-xs text-muted-foreground">{t('forecast.period_between', { low: n(o.oee.q10), high: n(o.oee.q90) })}</div>
                                            </div>
                                        ) : dash}
                                    </TableCell>
                                    <TableCell className="max-sm:hidden" aria-hidden>
                                        {o.oee && <RangeBar value={o.oee.q50} target={o.target_oee > 0 ? o.target_oee : undefined} tone={below ? 'warning' : 'neutral'} />}
                                    </TableCell>
                                    <TableCell data-label={t('forecast.oee_target')} className="whitespace-nowrap text-right text-muted-foreground"><span>{o.target_oee > 0 ? pct(o.target_oee) : dash}</span></TableCell>
                                    <TableCell data-label={t('forecast.oee_availability')} className="whitespace-nowrap text-right"><span>{factor(o.availability, o.missing.includes('run_time'))}</span></TableCell>
                                    <TableCell data-label={t('forecast.oee_performance')} className="whitespace-nowrap text-right"><span>{factor(o.performance)}</span></TableCell>
                                    <TableCell data-label={t('forecast.oee_quality')} className="whitespace-nowrap text-right"><span>{factor(o.quality, o.missing.includes('good'))}</span></TableCell>
                                    <TableCell data-label={t('forecast.oee_pieces')} className="whitespace-nowrap text-right">
                                        {o.produced ? (
                                            <div>
                                                <div>{n(o.produced.q50)}</div>
                                                {o.good && <div className="text-xs text-muted-foreground">{t('forecast.oee_good', { value: n(o.good.q50) })}</div>}
                                            </div>
                                        ) : dash}
                                    </TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </Card>
            {anyMissing && <p className="text-xs text-muted-foreground">{t('forecast.oee_missing_note')}</p>}
        </div>
    );
}
