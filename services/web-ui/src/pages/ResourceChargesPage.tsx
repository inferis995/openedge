import { useMemo, useState } from 'react';
import { skipToken, useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Receipt } from '@/components/icons';

import { resourcesApi, type ResourceKpis } from '@/api/resources';
import { PickOrg } from '@/components/buildings/common';
import { ChargesTable } from '@/components/resources/ChargesTable';
import { FormField } from '@/components/resources/common';
import { useResourceSettings } from '@/components/resources/useResources';
import { isValidTimeZone } from '@/components/settings/timezones';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, PartNote, Section } from '@/components/verticals/kit';
import { money, num } from '@/lib/buildings';
import { isPartial } from '@/lib/coverage';
import { dayAfter, figuresPeriod, monthOf, today, totals, unitPrice, type PeriodKind } from '@/lib/resources';
import { periodText } from '@/lib/verticals';
import { useNavigationStore } from '@/stores/useNavigationStore';

// What the booked resources cost and save over a period
// (docs/modules/RESOURCES.md): the services charged to each customer, the
// hours not run thanks to the bookings, how much the resources are used.

export default function ResourceChargesPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    // The instant the page was opened: a period that moved with the clock would be computed again at every render.
    const [now] = useState(() => Date.now());
    const [kind, setKind] = useState<PeriodKind>('month');
    const settings = useResourceSettings();
    // The days and the months are the site's, as the monthly report's: from another country the figures are the same.
    // A browser that does not know the zone counts by its own, which the page names.
    const known = settings.data && isValidTimeZone(settings.data.timezone) ? settings.data.timezone : undefined;
    const zone = known ?? (settings.data || settings.error ? Intl.DateTimeFormat().resolvedOptions().timeZone : undefined);
    const day = today(now, zone ?? 'UTC');
    const [chosen, setChosen] = useState<{ first?: string; last?: string }>({});
    const { first = monthOf(day), last = day } = chosen;
    const period = useMemo(() => (zone ? figuresPeriod(kind, first, last, now, zone) : null), [kind, first, last, now, zone]);
    const ask = { enabled: !!selectedOrgId, staleTime: 60_000 };
    const key = (what: string) => ['resources', selectedOrgId, what, period?.from, period?.to];
    const charges = useQuery({ queryKey: key('charges'), queryFn: period ? () => resourcesApi.charges(period) : skipToken, ...ask });
    const savings = useQuery({ queryKey: key('savings'), queryFn: period ? () => resourcesApi.savings(period) : skipToken, ...ask });
    const kpis = useQuery({ queryKey: key('kpis'), queryFn: period ? () => resourcesApi.kpis(period) : skipToken, ...ask });
    if (!selectedOrgId) return <PickOrg title={t('res.ch.title')} />;

    const lang = i18n.language;
    const label = kind === 'free' ? (period ? periodText({ from: first, to: dayAfter(last) }, lang) : undefined)
        : new Date(kind === 'month' ? day : dayAfter(monthOf(day), -1)).toLocaleDateString(lang, { month: 'long', year: 'numeric', timeZone: 'UTC' });
    const c = charges.data;
    const sums = c && totals(c);
    const s = savings.data;
    const k = kpis.data;
    const figure = 'text-right';
    // On a phone two tiles share the line: the sign of the currency stays with its figure.
    const amount = (v: number | undefined, currency?: string) => <span className="whitespace-nowrap max-sm:text-xl">{money(v, lang, currency)}</span>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('res.ch.title')} description={t('res.ch.help')} />
            <Toolbar className="items-end gap-3">
                <FormField id="ch-period" label={t('res.ch.period')} className="max-sm:w-full">
                    <NativeSelect id="ch-period" className="w-full sm:w-44" value={kind} onChange={(e) => setKind(e.target.value as PeriodKind)}>
                        {(['month', 'last_month', 'free'] as const).map((v) => <option key={v} value={v}>{t(`res.ch.${v}`)}</option>)}
                    </NativeSelect>
                </FormField>
                {kind === 'free' && (
                    <>
                        <FormField id="ch-first" label={t('res.ch.first')} className="max-sm:flex-1"><Input id="ch-first" type="date" className="min-w-0 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40" max={day} value={first} onChange={(e) => setChosen({ ...chosen, first: e.target.value })} /></FormField>
                        <FormField id="ch-last" label={t('res.ch.last')} className="max-sm:flex-1"><Input id="ch-last" type="date" className="min-w-0 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0 sm:w-40" max={day} value={last} onChange={(e) => setChosen({ ...chosen, last: e.target.value })} /></FormField>
                    </>
                )}
                {zone && <p className="text-xs text-muted-foreground sm:pb-2">{t('res.ch.zone', { zone })}</p>}
            </Toolbar>
            {zone && !period ? <p role="status" className="text-sm text-muted-foreground">{t('res.ch.no_period')}</p> : (
                <>
                    <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('res.ch.kpi.charged')} value={amount(sums?.charged, c?.currency)} period={label} help={t('res.ch.kpi.charged_help')} />
                        <KpiTile label={t('res.ch.kpi.unattributed')} value={amount(sums?.unattributed, c?.currency)} period={label} tone={sums?.unattributed ? 'warning' : undefined} help={t('res.ch.kpi.unattributed_help')} />
                        <KpiTile label={t('res.ch.kpi.saved')} value={amount(s?.total.saved_cost, s?.currency)} period={s ? `${num(s.total.saved_kwh, lang)} kWh` : label} help={t('res.ch.kpi.saved_help')} />
                        <KpiTile label={t('res.ch.kpi.bookings')} value={num(k?.bookings, lang, 0)} period={k ? t('res.ch.kpi.cancelled', { count: k.cancelled }) : label} help={t('res.ch.kpi.bookings_help')} />
                        <KpiTile label={t('res.ch.kpi.people')} value={num(k?.people, lang, 0)} period={label} />
                        <KpiTile label={t('res.ch.kpi.per_person')} value={num(k?.kwh_per_person, lang)} unit={k?.kwh_per_person != null && 'kWh'} period={k?.kwh_per_person != null && isPartial(k.energy_coverage) ? <PartNote coverage={k.energy_coverage} /> : label} help={t('res.ch.kpi.per_person_help')} />
                        <KpiTile label={t('res.ch.kpi.utilization')} value={num(k?.utilization_mean, lang)} unit={k?.utilization_mean != null && '%'} period={label} help={t('res.ch.kpi.utilization_help')} />
                        <KpiTile label={t('res.ch.kpi.availability')} value={num(k?.availability_mean, lang)} unit={k?.availability_mean != null && '%'} period={label} help={t('res.ch.kpi.availability_help')} />
                    </KpiGrid>

                    <Section title={t('res.ch.by_customer')} description={t('res.ch.by_customer_help')}>
                        <QueryState isLoading={charges.isLoading} error={charges.error} onRetry={() => void charges.refetch()} errorTitle={t('res.ch.load_failed')}>
                            {c && (c.by_customer.length === 0 ? <Card><EmptyState icon={Receipt} title={t('res.ch.none')} description={t('res.ch.none_help')} /></Card> : (
                                <>
                                    <ChargesTable report={c} />
                                    <p className="text-xs text-muted-foreground">
                                        {t(`res.ch.price_${c.price_source}`, { price: unitPrice(c.price_kwh, lang, c.currency) })} {t('res.ch.today_rates')}
                                    </p>
                                </>
                            ))}
                        </QueryState>
                    </Section>

                    <Section title={t('res.ch.savings')} description={t('res.ch.savings_help')}>
                        <QueryState isLoading={savings.isLoading} error={savings.error} onRetry={() => void savings.refetch()} errorTitle={t('res.ch.savings_failed')}>
                            {s && (s.resources.length === 0 ? <Card className="p-4 text-sm text-muted-foreground">{t('res.ch.savings_none')}</Card> : (
                                <>
                                    <div className="overflow-hidden rounded-lg border bg-card">
                                        <Table>
                                            <TableHeader>
                                                <TableRow>
                                                    <TableHead>{t('res.ch.resource')}</TableHead>
                                                    <TableHead className={figure}>{t('res.ch.run_hours')}</TableHead>
                                                    <TableHead className={figure}>{t('res.ch.fixed_hours')}</TableHead>
                                                    <TableHead className={figure}>{t('res.ch.saved_hours')}</TableHead>
                                                    <TableHead className={figure}>{t('res.ch.saved_kwh')}</TableHead>
                                                    <TableHead className={figure}>{t('res.ch.saved_cost')}</TableHead>
                                                    <TableHead>{t('res.ch.basis')}</TableHead>
                                                </TableRow>
                                            </TableHeader>
                                            <TableBody>
                                                {s.resources.map((r) => (
                                                    <TableRow key={r.resource}>
                                                        <TableCell className="font-medium">{r.resource}</TableCell>
                                                        <TableCell className={figure}>{num(r.run_hours, lang)}</TableCell>
                                                        <TableCell className={figure}>{num(r.fixed_hours, lang)}</TableCell>
                                                        <TableCell className={figure}><span>{num(r.saved_hours, lang)} <span className="block text-xs text-muted-foreground">{num(r.saved_pct, lang)}%</span></span></TableCell>
                                                        <TableCell className={figure}>{num(r.saved_kwh, lang)}</TableCell>
                                                        <TableCell className={figure}>{money(r.saved_cost, lang, s.currency)}</TableCell>
                                                        <TableCell>{t(`res.ch.basis_kind.${r.basis}`)}</TableCell>
                                                    </TableRow>
                                                ))}
                                            </TableBody>
                                        </Table>
                                    </div>
                                    {[...new Set(s.resources.map((r) => r.basis))].map((b) => <p key={b} className="text-xs text-muted-foreground">{t(`res.ch.basis_${b}_help`)}</p>)}
                                </>
                            ))}
                        </QueryState>
                    </Section>

                    <Section title={t('res.ch.usage')} description={t('res.ch.usage_help')}>
                        <QueryState isLoading={kpis.isLoading} error={kpis.error} onRetry={() => void kpis.refetch()} errorTitle={t('res.ch.kpis_failed')}>
                            {k && <UsageTable kpis={k} />}
                        </QueryState>
                    </Section>
                </>
            )}
        </div>
    );
}

function UsageTable({ kpis }: { kpis: ResourceKpis }) {
    const { t, i18n } = useTranslation();
    const codes = [...new Set([...Object.keys(kpis.utilization), ...Object.keys(kpis.availability)])].sort((a, b) => a.localeCompare(b, undefined, { numeric: true }));
    if (codes.length === 0) return <Card className="p-4 text-sm text-muted-foreground">{t('res.ch.usage_none')}</Card>;
    const pct = (v: number | undefined) => (v === undefined ? '–' : `${num(v, i18n.language)}%`);
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            <Table>
                <TableHeader>
                    <TableRow>
                        <TableHead>{t('res.ch.resource')}</TableHead>
                        <TableHead className="text-right">{t('res.ch.utilization')}</TableHead>
                        <TableHead className="text-right">{t('res.ch.availability')}</TableHead>
                    </TableRow>
                </TableHeader>
                <TableBody>
                    {codes.map((code) => (
                        <TableRow key={code}>
                            <TableCell className="font-medium">{code}</TableCell>
                            <TableCell className="text-right">{pct(kpis.utilization[code])}</TableCell>
                            <TableCell className="text-right"><span>{pct(kpis.availability[code])}<PartNote coverage={kpis.availability_coverage[code]} /></span></TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}
