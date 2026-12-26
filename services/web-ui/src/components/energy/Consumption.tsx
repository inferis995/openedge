import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { Segmented } from '@/components/ui/filters';
import { bandTotals, type Balance, type CarrierKey, type DayCarrier } from '@/api/energy';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { isPartial } from '@/lib/coverage';
import { fmt } from '@/lib/energyFormat';
import { cn } from '@/lib/utils';
import { bandTint, Qty } from './common';
import { dayText } from './period';

/** Which chart colour each carrier takes, the same in every chart of the page. */
const CARRIER_SERIES: Record<CarrierKey, number> = { electricity: 0, natural_gas: 1, water: 2, compressed_air: 3, steam: 4, heat: 5 };

/** Consumption day by day, a colour for each carrier, over the total of the period before. */
function DailyChart({ days, before, metric, lang }: { days: DayCarrier[]; before: DayCarrier[]; metric: 'kwh' | 'cost'; lang: string }) {
    const { t } = useTranslation();
    const ct = useChartTheme();
    const unit = metric === 'kwh' ? 'kWh' : '€';
    const option = useMemo<EChartsOption>(() => {
        const base = chartBase(ct);
        const labels = [...new Set(days.map((d) => d.day))].sort();
        const carriers = [...new Set(days.filter((d) => d[metric] > 0).map((d) => d.carrier))];
        // A day nobody measured is a gap, not a zero.
        const known = (list: DayCarrier[]) => list.filter((x) => x.coverage !== 0);
        // Water alone is no total either: a day counts when all that was used then is known.
        const used = [...new Set(before.filter((d) => d[metric] > 0).map((d) => d.carrier))];
        const old = [...new Set(before.map((d) => d.day))].sort().map((day) => {
            const parts = known(before).filter((x) => x.day === day && used.includes(x.carrier));
            return used.length > 0 && parts.length === used.length ? parts.reduce((s, x) => s + x[metric], 0) : null;
        });
        const compare = old.some((v) => v !== null && v > 0);
        return {
            ...base,
            tooltip: { ...base.tooltip, trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v) => (typeof v === 'number' ? `${fmt(v, metric === 'kwh' ? 0 : 2, lang)} ${unit}` : '–') },
            legend: { ...base.legend, show: carriers.length + (compare ? 1 : 0) > 1, top: 0, left: 0 },
            grid: { left: 4, right: 18, top: carriers.length + (compare ? 1 : 0) > 1 ? 40 : 16, bottom: 0, containLabel: true },
            xAxis: themedAxis(ct, { type: 'category' as const, data: labels.map((d) => dayText(d, lang)), axisTick: { show: false } }),
            yAxis: themedAxis(ct, { type: 'value' as const, splitNumber: 4, axisLabel: { formatter: (v: number) => fmt(v, 0, lang) } }),
            series: [
                ...carriers.map((c) => ({
                    name: t(`energy.carriers.${c}`), type: 'bar' as const, stack: 'day', barMaxWidth: 28, itemStyle: { color: ct.series[CARRIER_SERIES[c] ?? 0] },
                    data: labels.map((d) => {
                        const x = known(days).find((y) => y.day === d && y.carrier === c);
                        return x && isPartial(x.coverage) ? { value: x[metric], itemStyle: { opacity: 0.5 } } : x?.[metric] ?? null;
                    }),
                })),
                ...(compare ? [{
                    name: t('energy.period_before'), type: 'line' as const, symbol: 'none', data: labels.map((_, i) => old[i] ?? null),
                    lineStyle: { color: ct.neutral, width: 1.5, type: 'dashed' as const }, itemStyle: { color: ct.neutral },
                }] : []),
            ],
        };
    }, [days, before, metric, unit, lang, t, ct]);
    return (
        <>
            <div role="img" aria-label={`${t('energy.daily')} (${unit})`}>
                <ReactECharts option={option} style={{ height: 300 }} notMerge />
            </div>
            {days.some((d) => isPartial(d.coverage) && d.coverage > 0) && <p className="mt-2 text-xs text-muted-foreground">{t('vx.energy.partial_days')}</p>}
        </>
    );
}

// A bill keeps its columns on a phone too, where the shared Table would turn into cards.
const row = 'col-span-full grid grid-cols-subgrid items-baseline gap-x-4';

/** What was used and what it cost, line by line, as a bill puts it: each carrier, its bands, the total. */
function Bill({ balance, units, lang }: { balance: Balance; units: Record<string, string>; lang: string }) {
    const { t } = useTranslation();
    const carriers = Object.entries(balance.by_carrier).filter(([, a]) => a.quantity > 0).sort((a, b) => b[1].cost - a[1].cost || b[1].kwh - a[1].kwh);
    const price = (cost: number, quantity: number) => (cost > 0 && quantity > 0 ? fmt(cost / quantity, 4, lang) : '');
    const unmeteredPrice = <span className="text-muted-foreground">{t('energy.no_tariff')}</span>;
    const money = (v: number) => <Qty value={v} unit="€" decimals={2} lang={lang} />;
    return (
        <div role="table" aria-label={t('energy.bill')} className="grid grid-cols-[minmax(0,1fr)_auto_auto] text-sm xl:grid-cols-[minmax(0,1fr)_auto_auto_auto]">
            <div role="row" className={cn(row, 'border-b py-2 text-xs font-semibold text-muted-foreground')}>
                <span role="columnheader">{t('energy.item')}</span>
                <span role="columnheader" className="text-right">{t('energy.quantity')}</span>
                <span role="columnheader" className="text-right max-xl:hidden">{t('energy.unit_price')}</span>
                <span role="columnheader" className="text-right">{t('energy.cost')}</span>
            </div>
            {carriers.map(([c, a]) => {
                const quantities = c === 'electricity' ? bandTotals(balance.roots, 'electricity') : a.by_band ?? {};
                const costs = a.cost_by_band ?? {};
                const bands = (balance.bands ?? []).filter((b) => quantities[b] !== undefined);
                const sum = bands.reduce((s, b) => s + quantities[b], 0);
                const split = bands.length > 1 && sum > 0 && (c === 'electricity' || Object.values(costs).some((v) => v > 0));
                return (
                    <div key={c} role="rowgroup" className={cn(row, 'gap-y-2 border-b py-2.5')}>
                        <div role="row" className={row}>
                            <span role="rowheader" className="font-medium">{t(`energy.carriers.${c}`)}</span>
                            <span role="cell" className="text-right"><Qty value={a.quantity} unit={units[c]} decimals={0} lang={lang} strong /></span>
                            <span role="cell" className="text-right text-muted-foreground max-xl:hidden">{price(a.cost, a.quantity)}</span>
                            <span role="cell" className="text-right font-semibold">{a.cost > 0 ? money(a.cost) : <span className="font-normal">{unmeteredPrice}</span>}</span>
                        </div>
                        {split && (
                            <div aria-hidden className="col-span-full flex h-2.5 gap-0.5 overflow-hidden rounded-[2px]">
                                {bands.map((b, i) => <div key={b} className={bandTint(i)} style={{ width: `${(quantities[b] / sum) * 100}%` }} />)}
                            </div>
                        )}
                        {split && bands.map((b, i) => (
                            <div key={b} role="row" className={row}>
                                <span role="rowheader" className="flex items-baseline gap-2">
                                    <span aria-hidden className={cn('size-2.5 shrink-0 rounded-[2px]', bandTint(i))} />
                                    {b}<span className="whitespace-nowrap text-muted-foreground">{fmt((quantities[b] / sum) * 100, 0, lang)} %</span>
                                </span>
                                <span role="cell" className="text-right"><Qty value={quantities[b]} unit={units[c]} decimals={0} lang={lang} /></span>
                                <span role="cell" className="text-right text-muted-foreground max-xl:hidden">{price(costs[b] ?? 0, quantities[b])}</span>
                                <span role="cell" className="text-right">{costs[b] > 0 ? money(costs[b]) : ''}</span>
                            </div>
                        ))}
                    </div>
                );
            })}
            <div role="row" className={cn(row, 'py-2.5 font-semibold')}>
                <span role="rowheader">{t('energy.total')}</span>
                <span role="cell" className="text-right"><Qty value={balance.totals.kwh} unit="kWh" decimals={0} lang={lang} /></span>
                <span role="cell" className="max-xl:hidden" />
                <span role="cell" className="text-right">{money(balance.totals.cost)}</span>
            </div>
        </div>
    );
}

/** The load curve of the period and, next to it, its bill. */
export function Consumption({ balance, days, before, units, lang }: {
    balance: Balance; days: DayCarrier[]; before: DayCarrier[]; units: Record<string, string>; lang: string;
}) {
    const { t } = useTranslation();
    const [metric, setMetric] = useState<'kwh' | 'cost'>('kwh');
    return (
        <Card className="grid lg:grid-cols-[minmax(0,7fr)_minmax(0,5fr)] lg:divide-x max-lg:divide-y">
            <section className="min-w-0">
                <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 space-y-0">
                    <CardTitle>{t(metric === 'kwh' ? 'energy.daily' : 'energy.daily_cost')}</CardTitle>
                    <Segmented value={metric} onValueChange={setMetric} label={t('energy.daily_in')} options={[{ value: 'kwh', label: 'kWh' }, { value: 'cost', label: '€' }]} />
                </CardHeader>
                <div className="px-4 pb-4"><DailyChart days={days} before={before} metric={metric} lang={lang} /></div>
            </section>
            <section className="min-w-0">
                <CardHeader><CardTitle>{t('energy.bill')}</CardTitle></CardHeader>
                <div className="px-4 pb-2"><Bill balance={balance} units={units} lang={lang} /></div>
            </section>
        </Card>
    );
}
