import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge } from '@/components/ui/status-badge';
import type { Peak, PeakForecast } from '@/api/energy';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { usePlantZone } from '@/hooks/usePlantZone';
import { cn } from '@/lib/utils';
import { Qty } from './common';

function Figure({ label, value, lang, strong, critical }: { label: ReactNode; value: number; lang: string; strong?: boolean; critical?: boolean }) {
    return (
        <div className={cn(critical && 'text-status-critical')}>
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd><Qty value={value} unit="kW" decimals={0} lang={lang} strong={strong} /></dd>
        </div>
    );
}

/** The quarter hour in progress against what the contract allows, and the highest ones of the period. */
export function PeakPower({ forecasts, peaks, lang, empty }: { forecasts: PeakForecast[]; peaks: Peak[]; lang: string; empty: ReactNode }) {
    const { t } = useTranslation();
    const timeZone = usePlantZone();
    const when = (at: string) => new Date(at).toLocaleString(lang, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', timeZone });
    const power = (p: Peak) => (
        <span className={cn(p.exceeded && 'text-status-critical')}>
            <Qty value={p.average_kw} unit="kW" decimals={0} lang={lang} strong />
            {p.exceeded && <span className="block text-xs font-medium">{t('energy.peak_over')}</span>}
        </span>
    );
    if (forecasts.length === 0 && peaks.length === 0) return <Card className="p-4 text-sm text-muted-foreground">{empty}</Card>;
    return (
        <Card className="grid lg:grid-cols-2 lg:divide-x max-lg:divide-y">
            <section className="min-w-0">
                <CardHeader><CardTitle>{t('energy.peak_title')}</CardTitle></CardHeader>
                {forecasts.length === 0 ? <div className="px-4 pb-4 text-sm text-muted-foreground">{empty}</div> : (
                    <ul className="divide-y border-t">
                        {forecasts.map((f) => (
                            <li key={f.meter_id} className="space-y-3 px-4 py-3 text-sm">
                                <div className="flex flex-wrap items-center justify-between gap-2">
                                    <span className="font-medium">{f.meter}</span>
                                    {f.over_threshold && <StatusBadge tone="critical" pulse>{t('energy.peak_over')}</StatusBadge>}
                                </div>
                                <RangeBar value={f.forecast.forecast_kw} target={f.threshold_kw} tone={f.over_threshold ? 'critical' : 'neutral'}
                                    max={Math.max(f.threshold_kw * 1.25, f.forecast.forecast_kw * 1.05)} label={`${t('energy.peak_forecast')} ${f.meter}`} />
                                <dl className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                                    <Figure label={t('energy.peak_forecast')} value={f.forecast.forecast_kw} lang={lang} strong critical={f.over_threshold} />
                                    <Figure label={t('energy.peak_threshold')} value={f.threshold_kw} lang={lang} />
                                    <Figure label={t('energy.peak_average')} value={f.forecast.average_kw} lang={lang} />
                                    <Figure label={t('energy.peak_now')} value={f.forecast.current_kw} lang={lang} />
                                </dl>
                            </li>
                        ))}
                    </ul>
                )}
            </section>
            <section className="min-w-0">
                <CardHeader><CardTitle>{t('energy.peaks_history')}</CardTitle></CardHeader>
                {peaks.length === 0 ? <p className="px-4 pb-4 text-sm text-muted-foreground">{t('vx.energy.no_peaks')}</p> : (
                    <>
                        <div className="border-t max-sm:hidden">
                            <Table>
                                <TableHeader>
                                    <TableRow>
                                        <TableHead>{t('energy.quarter')}</TableHead>
                                        <TableHead>{t('energy.meter')}</TableHead>
                                        <TableHead className="text-right">{t('energy.power')}</TableHead>
                                        <TableHead className="text-right">{t('energy.peak_threshold')}</TableHead>
                                    </TableRow>
                                </TableHeader>
                                <TableBody>
                                    {peaks.map((p) => (
                                        <TableRow key={p.meter_id + p.quarter_start}>
                                            <TableCell>{when(p.quarter_start)}</TableCell>
                                            <TableCell className="text-muted-foreground">{p.meter}</TableCell>
                                            <TableCell className="text-right">{power(p)}</TableCell>
                                            <TableCell className="text-right"><Qty value={p.threshold_kw} unit="kW" decimals={0} lang={lang} /></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                        <ul className="divide-y border-t text-sm sm:hidden">
                            {peaks.map((p) => (
                                <li key={p.meter_id + p.quarter_start} className="flex items-baseline justify-between gap-3 px-4 py-2.5">
                                    <span>{when(p.quarter_start)}<span className="block text-xs text-muted-foreground">{p.meter}</span></span>
                                    <span className="text-right">{power(p)}</span>
                                </li>
                            ))}
                        </ul>
                    </>
                )}
            </section>
        </Card>
    );
}
