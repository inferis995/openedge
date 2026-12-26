import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { sankeyOf, type Amount, type Balance, type BalanceNode } from '@/api/energy';
import { PartNote } from '@/components/verticals/kit';
import { chartBase, useChartTheme } from '@/hooks/useChartTheme';
import { fmt } from '@/lib/energyFormat';
import { cn } from '@/lib/utils';
import { Qty } from './common';

/** Without an amount the meter has no readings, which is not a zero. */
interface Line { key: string; name: string; depth: number; carrier: string; amount: Amount | null; coverage: number | null; share: number | null; unmetered: boolean }

/** The heaviest consumers on top; a meter switched off that measured nothing is not in the balance. */
const biggestFirst = (nodes: BalanceNode[]) => nodes.filter((n) => n.meter.enabled || n.amount.quantity > 0).sort((a, b) => b.amount.kwh - a.amount.kwh);

/** The meter tree as lines: each with its share of the main meter, what no sub-meter saw after its children. */
function linesOf(roots: BalanceNode[], unmetered: string): Line[] {
    const out: Line[] = [];
    const walk = (n: BalanceNode, depth: number, root: number) => {
        const share = (a: Amount | null) => (a && root > 0 ? (a.quantity / root) * 100 : null);
        const amount = n.amount.days > 0 ? n.amount : null;
        out.push({ key: String(n.meter.id), name: n.meter.name, depth, carrier: n.meter.carrier, amount, coverage: n.amount.coverage, share: share(amount), unmetered: false });
        for (const c of biggestFirst(n.children ?? [])) walk(c, depth + 1, root);
        if (n.unmetered) {
            out.push({ key: `${n.meter.id}-rest`, name: unmetered, depth: depth + 1, carrier: n.meter.carrier, amount: n.unmetered, coverage: n.unmetered.coverage, share: share(n.unmetered), unmetered: true });
        }
    };
    for (const r of biggestFirst(roots)) walk(r, 0, r.amount.quantity);
    return out;
}

function Flow({ balance, lang }: { balance: Balance; lang: string }) {
    const { t } = useTranslation();
    const ct = useChartTheme();
    const rest = t('energy.unmetered');
    const { option, height } = useMemo(() => {
        const s = sankeyOf(balance.roots, rest);
        const linked = new Set(s.links.flatMap((l) => [l.source, l.target]));
        const leaves = new Set(s.links.map((l) => l.target));
        const base = chartBase(ct);
        const o: EChartsOption = {
            ...base,
            tooltip: { ...base.tooltip, trigger: 'item', valueFormatter: (v) => `${fmt(Number(v), 0, lang)} kWh` },
            series: [{
                type: 'sankey', left: 0, right: 150, top: 8, bottom: 8, nodeWidth: 10, nodeGap: 14, links: s.links, emphasis: { focus: 'adjacency' },
                data: s.nodes.filter((n) => linked.has(n.name)).map((n) => ({
                    ...n, itemStyle: { color: n.name.startsWith(`${rest} (`) ? ct.neutral : ct.series[0], borderWidth: 0 },
                })),
                label: { color: ct.text, fontSize: 13, width: 140, overflow: 'break', formatter: (p) => (String(p.name).startsWith(`${rest} (`) ? rest : String(p.name)) },
                lineStyle: { color: ct.series[0], curveness: 0.5, opacity: ct.dark ? 0.3 : 0.16 },
            }],
        };
        return { option: o, height: Math.min(440, Math.max(220, leaves.size * 52)) };
    }, [balance, rest, lang, ct]);
    if (!balance.roots.some((r) => (r.children ?? []).length > 0)) {
        return <p className="text-sm text-muted-foreground">{t('energy.no_flow')}</p>;
    }
    return <div role="img" aria-label={t('energy.sankey')}><ReactECharts option={option} style={{ height }} notMerge /></div>;
}

/** Where the energy goes: the flow from the main meter, who pays for it, every meter with its share. */
export function MeterBalance({ balance, units, lang }: { balance: Balance; units: Record<string, string>; lang: string }) {
    const { t } = useTranslation();
    const bands = balance.bands ?? [];
    const lines = useMemo(() => linesOf(balance.roots, t('energy.unmetered')), [balance, t]);
    const manyCarriers = new Set(lines.map((l) => l.carrier)).size > 1;
    const centers = useMemo(() => Object.entries(balance.cost_centers ?? {})
        .flatMap(([cc, by]) => Object.entries(by).map(([carrier, a]) => ({ cc, carrier, a })))
        .filter((r) => r.a.quantity > 0)
        .sort((x, y) => y.a.cost - x.a.cost || y.a.kwh - x.a.kwh), [balance]);
    const cost = (v = 0) => (v > 0 ? <Qty value={v} unit="€" decimals={2} lang={lang} /> : <span className="text-muted-foreground">–</span>);
    return (
        <div className="space-y-4">
            <Card className="grid lg:grid-cols-[minmax(0,7fr)_minmax(0,5fr)] lg:divide-x max-lg:divide-y">
                <section className="min-w-0">
                    <CardHeader><CardTitle>{t('energy.sankey')}</CardTitle></CardHeader>
                    <div className="px-4 pb-4"><Flow balance={balance} lang={lang} /></div>
                </section>
                <section className="min-w-0">
                    <CardHeader><CardTitle>{t('energy.cost_centers')}</CardTitle></CardHeader>
                    <ul className="divide-y border-t">
                        {centers.map((r) => (
                            <li key={r.cc + r.carrier} className="flex items-baseline justify-between gap-4 px-4 py-2.5 text-sm">
                                <span className="min-w-0">
                                    <span className="font-medium">{r.cc || t('energy.unassigned')}</span>
                                    <span className="block text-muted-foreground">{t(`energy.carriers.${r.carrier}`)}</span>
                                </span>
                                <span className="shrink-0 text-right">
                                    <span className="block font-medium">{cost(r.a.cost)}</span>
                                    <Qty value={r.a.quantity} unit={units[r.carrier]} decimals={0} lang={lang} />
                                </span>
                            </li>
                        ))}
                    </ul>
                </section>
            </Card>
            <Card className="overflow-hidden">
                <CardHeader><CardTitle>{t('energy.balance')}</CardTitle></CardHeader>
                <div className="max-sm:hidden">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('energy.meter')}</TableHead>
                                {manyCarriers && <TableHead>{t('energy.carrier')}</TableHead>}
                                <TableHead className="w-[16%] max-xl:hidden" aria-hidden />
                                <TableHead className="text-right">{t('energy.share')}</TableHead>
                                <TableHead className="text-right">{t('energy.total')}</TableHead>
                                {bands.map((b) => <TableHead key={b} className="text-right">{b}</TableHead>)}
                                <TableHead className="text-right">{t('energy.cost')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {lines.map((l) => (
                                <TableRow key={l.key} className={cn(l.unmetered && 'text-muted-foreground')}>
                                    <TableCell style={{ paddingLeft: 16 + l.depth * 20 }} className={cn(l.depth === 0 && 'font-semibold')}>{l.name}<PartNote coverage={l.coverage} /></TableCell>
                                    {manyCarriers && <TableCell className="text-muted-foreground">{l.unmetered ? '' : t(`energy.carriers.${l.carrier}`)}</TableCell>}
                                    <TableCell className="max-xl:hidden" aria-hidden>
                                        {l.share !== null && <div className={cn('h-2.5 rounded-[2px]', l.unmetered ? 'bg-signal-neutral/50' : 'bg-signal-neutral')} style={{ width: `${Math.min(100, Math.max(0, l.share))}%` }} />}
                                    </TableCell>
                                    <TableCell className="text-right"><Qty value={l.share} unit="%" decimals={1} lang={lang} /></TableCell>
                                    <TableCell className="text-right"><Qty value={l.amount?.quantity} unit={units[l.carrier]} decimals={0} lang={lang} strong={!l.unmetered} /></TableCell>
                                    {bands.map((b) => <TableCell key={b} className="text-right">{fmt(l.amount && (l.amount.by_band?.[b] ?? 0), 0, lang)}</TableCell>)}
                                    <TableCell className="text-right">{cost(l.amount?.cost)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                <ul className="divide-y border-t sm:hidden">
                    {lines.map((l) => (
                        <li key={l.key} className={cn('space-y-1 py-2.5 pr-4 text-sm', l.unmetered && 'text-muted-foreground')} style={{ paddingLeft: 16 + l.depth * 14 }}>
                            <div className="flex items-baseline justify-between gap-3">
                                <span className={cn('min-w-0', l.depth === 0 ? 'font-semibold' : 'font-medium')}>{l.name}<PartNote coverage={l.coverage} /></span>
                                <Qty value={l.amount?.quantity} unit={units[l.carrier]} decimals={0} lang={lang} strong={!l.unmetered} />
                            </div>
                            <div className="flex items-baseline justify-between gap-3 text-muted-foreground">
                                <Qty value={l.share} unit="%" decimals={1} lang={lang} />{cost(l.amount?.cost)}
                            </div>
                            {bands.length > 1 && (
                                <div className="flex flex-wrap gap-x-4 text-xs text-muted-foreground">
                                    {bands.map((b) => <span key={b}>{b} {fmt(l.amount && (l.amount.by_band?.[b] ?? 0), 0, lang)}</span>)}
                                </div>
                            )}
                        </li>
                    ))}
                </ul>
            </Card>
        </div>
    );
}
