import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { airportApi } from '@/api/buildings';
import { Tile } from '@/components/buildings/common';
import { lastDays, money, num } from '@/lib/buildings';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// PCA and 400 Hz billed to the airlines, and what the flight-driven HVAC
// saved against the fixed schedule, over the last 7 or 30 days.

export default function AirportChargebackPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [days, setDays] = useState(30);
    const p = lastDays(days);
    const cb = useQuery({ queryKey: ['airport-chargeback', selectedOrgId, days], queryFn: () => airportApi.chargeback(p.from, p.to), enabled: !!selectedOrgId });
    const sv = useQuery({ queryKey: ['airport-savings', selectedOrgId, days], queryFn: () => airportApi.savings(p.from, p.to), enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const lang = i18n.language;
    const cur = cb.data?.rates.currency ?? 'EUR';
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.air.chargeback_title')}
                actions={<>
                <span className="ml-auto flex gap-1">
                    {[7, 30].map(d => <Button key={d} size="sm" variant={d === days ? 'default' : 'outline'} onClick={() => setDays(d)}>{t('bld.last_days', { count: d })}</Button>)}
                </span>
                </>}
            />
            <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
                <Tile label={t('bld.air.sessions')} value={String(cb.data?.sessions.length ?? '—')} />
                <Tile label={t('bld.air.charged')} value={money(cb.data?.by_airline.reduce((s, c) => s + c.total, 0), lang, cur)} />
                <Tile label={t('bld.air.saved_kwh')} value={num(sv.data?.total.saved_kwh, lang, 0)} unit="kWh" tone="good" />
                <Tile label={t('bld.air.saved_cost')} value={money(sv.data?.total.saved_cost, lang, cur)} tone="good" />
            </div>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.air.by_airline')}</CardTitle></CardHeader>
                <CardContent>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.air.airline')}</TableHead>
                                <TableHead className="text-right">{t('bld.air.sessions')}</TableHead>
                                <TableHead className="text-right">PCA h</TableHead>
                                <TableHead className="text-right">PCA kWh</TableHead>
                                <TableHead className="text-right">400 Hz h</TableHead>
                                <TableHead className="text-right">400 Hz kWh</TableHead>
                                <TableHead className="text-right">{t('bld.air.energy_cost')}</TableHead>
                                <TableHead className="text-right">{t('bld.air.time_cost')}</TableHead>
                                <TableHead className="text-right">{t('bld.air.total')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(cb.data?.by_airline ?? []).map(c => (
                                <TableRow key={c.airline || '-'}>
                                    <TableCell>{c.airline || t('bld.air.unattributed')}</TableCell>
                                    <TableCell className="text-right">{c.sessions}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(c.pca_hours, lang, 2)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(c.pca_kwh, lang, 1)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(c.gpu_hours, lang, 2)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(c.gpu_kwh, lang, 1)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(c.energy_cost, lang, cur)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(c.time_cost, lang, cur)}</TableCell>
                                    <TableCell className="text-right tabular-nums font-medium">{money(c.total, lang, cur)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                    <p className="text-xs text-muted-foreground mt-2">
                        {t('bld.air.rates', { price: num(cb.data?.rates.eur_kwh, lang, 4), pca: num(cb.data?.rates.pca_per_hour, lang, 2), gpu: num(cb.data?.rates.gpu_per_hour, lang, 2) })}
                    </p>
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.air.savings')}</CardTitle></CardHeader>
                <CardContent>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.air.gate')}</TableHead>
                                <TableHead className="text-right">{t('bld.air.flight_hours')}</TableHead>
                                <TableHead className="text-right">{t('bld.air.fixed_hours')}</TableHead>
                                <TableHead className="text-right">kWh</TableHead>
                                <TableHead className="text-right">{t('bld.air.saved_cost')}</TableHead>
                                <TableHead className="text-right">%</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(sv.data?.gates ?? []).map(g => (
                                <TableRow key={g.gate}>
                                    <TableCell>{g.gate}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(g.flight_hours, lang, 1)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(g.fixed_hours, lang, 1)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(g.saved_kwh, lang, 0)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(g.saved_cost, lang, cur)}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(g.saved_pct, lang, 1)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
        </div>
    );
}
