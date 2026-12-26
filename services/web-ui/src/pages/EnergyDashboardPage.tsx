import { useState, type ReactNode } from 'react';
import { useQueries, useQuery, type UseQueryResult } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';
import { Download, Gauge, TriangleAlert } from '@/components/icons';
import { toast } from 'sonner';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { Skeleton } from '@/components/ui/skeleton';
import { KpiGrid, KpiTile, PartNote, Section } from '@/components/verticals/kit';
import { sitesApi } from '@/api/sites';
import { energyApi, monthPeriod, saveBlob, unmeteredShare, type Period } from '@/api/energy';
import { PeriodPicker, useCarrierUnits } from '@/components/energy/common';
import { Consumption } from '@/components/energy/Consumption';
import { MeterBalance } from '@/components/energy/MeterBalance';
import { PeakPower } from '@/components/energy/PeakPower';
import { BaselineReport } from '@/components/energy/BaselineReport';
import { changePct, previousPeriod } from '@/components/energy/period';
import { apiError, fmt } from '@/lib/energyFormat';
import { localDay } from '@/lib/automation';
import { coverageText, isPartial } from '@/lib/coverage';
import { periodText } from '@/lib/verticals';

/** A block of the page with its own data: "nothing here" is said only once the answer has come. */
function Block({ of, children }: { of: Pick<UseQueryResult, 'data' | 'error' | 'refetch'>[]; children: ReactNode }) {
    const { t } = useTranslation();
    const failed = of.filter((q) => q.data === undefined && q.error);
    if (failed.length > 0) {
        return (
            <Card role="alert" className="flex flex-wrap items-center justify-between gap-3 p-4 text-sm">
                <span className="text-status-critical">{t('shell.state.error_title')}. {apiError(failed[0].error)}</span>
                <Button variant="outline" size="sm" onClick={() => failed.forEach((q) => void q.refetch())}>{t('shell.state.retry')}</Button>
            </Card>
        );
    }
    if (of.some((q) => q.data === undefined)) return <Card className="p-4" aria-busy="true"><Skeleton className="h-16 w-full" /></Card>;
    return children;
}

/** Energy, ISO 50001: what the plant used and what it cost in a period, where it goes, the peaks, the EnPIs, the CO₂. */
export default function EnergyDashboardPage() {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const units = useCarrierUnits();
    const [period, setPeriod] = useState<Period>(() => monthPeriod(new Date()));
    const [siteId, setSiteId] = useState(0);
    const before = previousPeriod(period, localDay());
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const meters = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const { data, isLoading, error, refetch } = useQuery({
        queryKey: ['energy-dashboard', period, siteId],
        queryFn: () => energyApi.dashboard({ ...period, site_id: siteId || undefined }),
    });
    const { data: old } = useQuery({
        queryKey: ['energy-dashboard', before, siteId],
        queryFn: () => energyApi.dashboard({ ...before, site_id: siteId || undefined }),
    });
    const co2Query = useQuery({ queryKey: ['energy-co2', period], queryFn: () => energyApi.co2(period) });
    const co2 = co2Query.data;
    const forecastQuery = useQuery({ queryKey: ['energy-forecast'], queryFn: energyApi.forecast, refetchInterval: 10_000 });
    const peakQuery = useQuery({ queryKey: ['energy-peaks', period], queryFn: () => energyApi.peaks(period, 10) });
    const baselineQuery = useQuery({ queryKey: ['energy-baselines'], queryFn: energyApi.baselines });
    const enpiQuery = useQuery({ queryKey: ['energy-enpis'], queryFn: energyApi.enpis });
    const forecasts = forecastQuery.data ?? [];
    const enpis = enpiQuery.data ?? [];
    const enpiReports = useQueries({
        queries: enpis.filter((e) => e.id).map((e) => ({
            queryKey: ['energy-enpi-series', e.id, period],
            queryFn: () => energyApi.enpiSeries(e.id as number, period),
        })),
    });

    const balance = data?.balance;
    const totals = balance?.totals;
    const was = old?.balance.totals;
    const unmetered = unmeteredShare(balance?.roots ?? []);
    // A plant that was measured and used nothing has its zeros to show.
    const noData = !!balance && !totals?.coverage && !Object.values(balance.by_carrier ?? {}).some((a) => a.quantity > 0);
    const over = forecasts.filter((f) => f.over_threshold);
    // The API gives these for the whole organization: said when one site is chosen above.
    const everySite = siteId ? t('energy.every_site') : undefined;

    // Half a month against a whole one is no change of the plant.
    const comparable = !!was && was.kwh > 0 && !isPartial(was.coverage) && !isPartial(totals?.coverage);
    const change = (now?: number, then?: number) => {
        const pct = comparable ? changePct(now, then) : null;
        return pct === null ? undefined : t('energy.change', { pct: `${pct > 0 ? '+' : ''}${fmt(pct, 1, lang)}` });
    };
    const againstBaseline = (pct: number) => t(pct >= 0 ? 'energy.better' : 'energy.worse', { pct: fmt(Math.abs(pct), 1, lang) });

    const exportCO2 = async (format: 'csv' | 'xlsx') => {
        try {
            saveBlob(await energyApi.co2Export(period, format), `co2-${period.from}-${period.to}.${format}`);
        } catch (e) {
            toast.error(apiError(e));
        }
    };

    const header = (
        <PageHeader
            title={t('energy.title')}
            description={t('vx.energy.help')}
            secondaryActions={<>
                <Button asChild variant="outline"><Link to="/energy/meters">{t('vx.energy.meters_link')}</Link></Button>
                <Button asChild variant="outline"><Link to="/settings/modules/energy">{t('vx.energy.settings_link')}</Link></Button>
            </>}
        />
    );

    if (meters.isSuccess && meters.data.length === 0) {
        return (
            <div className="space-y-6">
                {header}
                <Card>
                    <EmptyState icon={Gauge} title={t('vx.energy.no_meters')} description={t('vx.energy.no_meters_hint')}
                        action={<Button asChild><Link to="/energy/meters">{t('vx.energy.create_tree')}</Link></Button>} />
                </Card>
            </div>
        );
    }

    return (
        <div className="space-y-6">
            {header}
            {over.length > 0 && (
                <Alert variant="destructive">
                    <TriangleAlert aria-hidden />
                    <AlertTitle>{t('energy.over_title')}</AlertTitle>
                    <AlertDescription>
                        {over.map((f) => (
                            <p key={f.meter_id}>{t('energy.over_line', { meter: f.meter, forecast: fmt(f.forecast.forecast_kw, 0, lang), threshold: fmt(f.threshold_kw, 0, lang) })}</p>
                        ))}
                    </AlertDescription>
                </Alert>
            )}
            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-2">
                <PeriodPicker period={period} onPeriod={setPeriod} sites={sites} siteId={siteId} onSite={setSiteId} />
                <div className="text-sm text-muted-foreground">
                    {periodText(period, lang)}{was && `, ${t(comparable ? 'energy.compared' : was.kwh > 0 ? 'energy.compared_partial' : 'energy.not_compared', { period: periodText(before, lang) })}`}
                    {was && was.kwh > 0 && <PartNote coverage={was.coverage} />}
                </div>
            </div>
            {error ? <ErrorState title={t('vx.energy.load_failed')} error={error} onRetry={() => void refetch()} /> : isLoading || !balance ? <PageSkeleton variant="cards" rows={3} /> : noData ? (
                <Card>
                    <EmptyState icon={Gauge} title={t('energy.no_data')} description={t('energy.no_data_hint')}
                        action={<Button asChild variant="outline"><Link to="/settings/modules/energy?tab=general">{t('energy.settings.backfill')}</Link></Button>} />
                </Card>
            ) : (
                <>
                    <KpiGrid>
                        <KpiTile label={t('energy.tiles.cost')} value={fmt(totals?.cost, (totals?.cost ?? 0) >= 1000 ? 0 : 2, lang)} unit="€" period={change(totals?.cost, was?.cost)} help={t('vx.energy.kpi.cost')} />
                        <KpiTile label={t('energy.tiles.energy')} value={fmt((totals?.kwh ?? 0) / 1000, 2, lang)} unit="MWh" period={change(totals?.kwh, was?.kwh)} help={t('vx.energy.kpi.energy')} />
                        <KpiTile label={t('energy.tiles.primary')} value={fmt((totals?.primary_kwh ?? 0) / 1000, 2, lang)} unit="MWh" period={change(totals?.primary_kwh, was?.primary_kwh)} help={t('vx.energy.kpi.primary')} />
                        <KpiTile label={t('energy.tiles.tep')} value={fmt(totals?.tep, 2, lang)} unit={t('energy.tep_unit')} period={change(totals?.tep, was?.tep)} help={t('vx.energy.kpi.tep')} />
                        <KpiTile label={t('energy.tiles.co2')} value={fmt((totals?.co2_location ?? 0) / 1000, 2, lang)} unit="t" period={change(totals?.co2_location, was?.co2_location)} help={t('vx.energy.kpi.co2')} />
                        <KpiTile label={t('energy.tiles.unmetered')} value={fmt(unmetered.pct, 1, lang)} unit="%" period={isPartial(unmetered.coverage) && <PartNote coverage={unmetered.coverage} />} help={t('vx.energy.kpi.unmetered')} />
                    </KpiGrid>
                    {isPartial(totals?.coverage) && <p className="text-sm text-status-warning">{t('vx.energy.partial', { value: coverageText(totals.coverage, lang) })}</p>}
                    <Consumption balance={balance} days={data?.days ?? []} before={old?.days ?? []} units={units} lang={lang} />
                    <Section title={t('vx.energy.where')}><MeterBalance balance={balance} units={units} lang={lang} /></Section>
                </>
            )}

            <Section title={t('vx.energy.power')} description={everySite}>
                <Block of={[forecastQuery, peakQuery]}>
                    <PeakPower forecasts={forecasts} peaks={peakQuery.data ?? []} lang={lang}
                        empty={<>{t('energy.peak_none')} <Link to="/energy/meters" className="font-medium text-primary hover:underline">{t('energy.open_meters')}</Link></>} />
                </Block>
            </Section>

            <Section title={t('vx.energy.enpi')} description={everySite ?? t('vx.energy.enpi_help')}>
                <Block of={[enpiQuery]}>
                    {enpis.length === 0 ? (
                        <Card className="p-4 text-sm text-muted-foreground">
                            {t('vx.energy.no_enpi')} <Link to="/settings/modules/energy?tab=enpi" className="font-medium text-primary hover:underline">{t('energy.create_enpi')}</Link>
                        </Card>
                    ) : (
                        <KpiGrid className="md:grid-cols-3 xl:grid-cols-4">
                            {enpis.map((e, i) => {
                                const r = enpiReports[i]?.data;
                                const against = r && r.value === null && r.known_hours > 0 ? t('energy.no_variable') : r?.improvement_pct != null ? againstBaseline(r.improvement_pct) : null;
                                const partial = isPartial(r?.coverage);
                                return (
                                    <KpiTile key={e.id} label={e.name} value={fmt(r?.value, 3, lang)} unit={r?.value == null ? undefined : e.unit}
                                        period={(against || partial) && <>{against}{partial && <PartNote coverage={r?.coverage} />}</>}
                                        help={t('vx.energy.kpi.enpi', { unit: e.unit || 'kWh' })} />
                                );
                            })}
                        </KpiGrid>
                    )}
                </Block>
            </Section>

            {baselineQuery.data ? <BaselineReport baselines={baselineQuery.data} lang={lang} /> : (
                <Section title={t('energy.enpi_title')}><Block of={[baselineQuery]}>{null}</Block></Section>
            )}

            <Section title={t('energy.co2_title')} description={everySite ?? t('vx.energy.co2_help')}
                actions={<>
                    <Button variant="outline" size="sm" onClick={() => void exportCO2('csv')}><Download size={16} /> CSV</Button>
                    <Button variant="outline" size="sm" onClick={() => void exportCO2('xlsx')}><Download size={16} /> Excel</Button>
                </>}>
                <Block of={[co2Query]}>
                    <KpiGrid className="grid-cols-1 sm:grid-cols-3 md:grid-cols-3 xl:grid-cols-3">
                        <KpiTile label={t('energy.scope1')} value={fmt(co2?.scope1_t, 2, lang)} unit="t CO₂" help={t('vx.energy.kpi.scope1')} />
                        <KpiTile label={t('energy.scope2_location')} value={fmt(co2?.scope2_location_t, 2, lang)} unit="t CO₂" help={t('vx.energy.kpi.scope2_location')} />
                        <KpiTile label={t('energy.scope2_market')} value={fmt(co2?.scope2_market_t, 2, lang)} unit="t CO₂" help={t('vx.energy.kpi.scope2_market')} />
                    </KpiGrid>
                    {/* Of one site the line above speaks of that site alone. */}
                    {siteId > 0 && <p><PartNote coverage={co2?.coverage} /></p>}
                </Block>
            </Section>
        </div>
    );
}
