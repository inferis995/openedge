import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { DoorOpen, PlaneLanding, PlaneTakeoff, Plane, Receipt } from '@/components/icons';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { DataTablePagination, DataTableToolbar } from '@/components/ui/data-table';
import { usePagination } from '@/hooks/useDataTable';
import { airportApi, type Flight } from '@/api/buildings';
import { Tile } from '@/components/buildings/common';
import AodbConnectors from '@/components/buildings/AodbConnectors';
import { KpiGrid, Section } from '@/components/verticals/kit';
import { lastDays, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';
import { NativeSelect } from '@/components/ui/native-select';

// The airport's board: the day's KPIs, the flights from the AODB, the AGL
// and BHS systems, then where the plan comes from (the AODB connectors).

const CANCELLED = ['CNL', 'CX', 'X', 'CANCELLED', 'CANCELED', 'CANCELLATO'];

function time(s: string | undefined, lang: string): string {
    return s ? new Date(s).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' }) : '';
}

function FlightRow({ f }: { f: Flight }) {
    const { t, i18n } = useTranslation();
    const delayMin = f.estimated ? Math.round((Date.parse(f.estimated) - Date.parse(f.scheduled)) / 60_000) : 0;
    const cancelled = CANCELLED.includes(f.status.toUpperCase());
    return (
        <TableRow className={cancelled ? 'opacity-60' : ''}>
            <TableCell>
                {f.direction === 'A'
                    ? <PlaneLanding className="size-4" aria-label={t('vx.airport.arrival')} />
                    : <PlaneTakeoff className="size-4" aria-label={t('vx.airport.departure')} />}
            </TableCell>
            <TableCell className={`font-medium ${cancelled ? 'line-through' : ''}`}>{f.flight}</TableCell>
            <TableCell>{f.airline}</TableCell>
            <TableCell className="font-medium">{f.gate || f.stand}</TableCell>
            <TableCell className="tabular-nums">{time(f.scheduled, i18n.language)}</TableCell>
            <TableCell className="tabular-nums">{time(f.estimated, i18n.language)}{delayMin > 5 && <StatusBadge tone="warning" className="ml-2">+{delayMin} min</StatusBadge>}</TableCell>
            <TableCell className="tabular-nums">{time(f.actual, i18n.language)}</TableCell>
            <TableCell className="text-right tabular-nums">{f.passengers ?? ''}</TableCell>
            <TableCell>
                {cancelled ? <StatusBadge tone="critical">{t('bld.air.cancelled')}</StatusBadge>
                    : f.actual ? <StatusBadge tone="good">{f.direction === 'A' ? t('vx.airport.landed') : t('vx.airport.departed')}</StatusBadge>
                        : <StatusBadge tone="info">{f.status || t('vx.airport.scheduled')}</StatusBadge>}
            </TableCell>
        </TableRow>
    );
}

export default function AirportPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [search, setSearch] = useState('');
    const [dir, setDir] = useState<'' | 'A' | 'D'>('');
    const flights = useQuery({ queryKey: ['airport-flights', selectedOrgId], queryFn: () => airportApi.flights(), enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const day = lastDays(1);
    const kpis = useQuery({ queryKey: ['airport-kpis', selectedOrgId], queryFn: () => airportApi.kpis(day.from, day.to), enabled: !!selectedOrgId });
    const systems = useQuery({ queryKey: ['airport-systems', selectedOrgId], queryFn: airportApi.systems, enabled: !!selectedOrgId, refetchInterval: 10_000 });
    const rows = useMemo(() => {
        const q = search.trim().toLowerCase();
        return (flights.data ?? []).filter((f) => (!dir || f.direction === dir)
            && (!q || [f.flight, f.airline, f.gate, f.stand, f.status].some((v) => v?.toLowerCase().includes(q))));
    }, [flights.data, search, dir]);
    const page = usePagination(rows, 20);
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const k = kpis.data;
    const period = t('vx.last_24h');
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('bld.air.title')}
                icon={Plane}
                description={t('vx.airport.help')}
                actions={<div className="flex flex-wrap gap-2">
                    <Button asChild variant="outline" size="sm" className="gap-1"><Link to="/airport/gates"><DoorOpen className="size-4" />{t('bld.air.gates')}</Link></Button>
                    <Button asChild variant="outline" size="sm" className="gap-1"><Link to="/airport/chargeback"><Receipt className="size-4" />{t('bld.air.chargeback')}</Link></Button>
                </div>}
            />
            <KpiGrid className="xl:grid-cols-5">
                <Tile label={t('bld.air.movements')} value={String(k?.movements ?? '—')} period={period} help={t('vx.airport.kpi.movements')} />
                <Tile label={t('bld.air.passengers')} value={String(k?.passengers ?? '—')} period={period} />
                <Tile label={t('bld.air.kwh_pax')} value={num(k?.kwh_per_passenger, i18n.language, 2)} unit="kWh" period={period} help={t('vx.airport.kpi.kwh_pax')} />
                <Tile label={t('bld.air.availability')} value={num(k?.availability_mean, i18n.language, 1)} unit="%" period={period} help={t('vx.airport.kpi.availability')} />
                <Tile label={t('bld.air.ack')} value={num(k?.ack_minutes, i18n.language, 1)} unit="min" period={period} help={t('vx.airport.kpi.ack')} />
            </KpiGrid>

            <Section title={t('bld.air.board')} description={t('vx.airport.board_help')}>
                <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.airport.search')}
                    filters={<NativeSelect value={dir} aria-label={t('vx.airport.direction')}
                        onChange={(e) => setDir(e.target.value as '' | 'A' | 'D')}>
                        <option value="">{t('vx.airport.all_flights')}</option>
                        <option value="A">{t('vx.airport.arrivals')}</option>
                        <option value="D">{t('vx.airport.departures')}</option>
                    </NativeSelect>} />
                <QueryState isLoading={flights.isLoading} error={flights.error} onRetry={() => void flights.refetch()} errorTitle={t('vx.airport.load_failed')}>
                    {(flights.data ?? []).length === 0 ? (
                        <EmptyState icon={Plane} title={t('vx.airport.no_flights')} description={isAdmin ? t('vx.airport.no_flights_hint') : t('vx.airport.no_flights_user')} className="rounded-lg border" />
                    ) : (
                        <>
                            <div className="overflow-x-auto rounded-md border">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead><span className="sr-only">{t('vx.airport.direction')}</span></TableHead>
                                            <TableHead>{t('bld.air.flight')}</TableHead>
                                            <TableHead>{t('bld.air.airline')}</TableHead>
                                            <TableHead>{t('bld.air.gate')}</TableHead>
                                            <TableHead>{t('bld.air.scheduled')}</TableHead>
                                            <TableHead>{t('bld.air.estimated')}</TableHead>
                                            <TableHead>{t('bld.air.actual')}</TableHead>
                                            <TableHead className="text-right">{t('bld.air.pax')}</TableHead>
                                            <TableHead>{t('bld.air.status')}</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>{page.visible.map(f => <FlightRow key={f.id} f={f} />)}</TableBody>
                                </Table>
                            </div>
                            <DataTablePagination {...page} />
                        </>
                    )}
                </QueryState>
            </Section>

            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.air.systems')}</CardTitle></CardHeader>
                <CardContent className="flex flex-wrap gap-2">
                    {(systems.data ?? []).length === 0 && <p className="text-sm text-muted-foreground">{t('bld.air.no_systems')}</p>}
                    {(systems.data ?? []).map(s => (
                        <div key={s.id} className={`min-w-48 rounded-lg border-2 p-3 ${s.fault ? 'border-status-critical/60' : 'border-border'}`}>
                            <div className="text-xs uppercase text-muted-foreground">{s.kind}</div>
                            <div className="font-medium">{s.name}</div>
                            <StatusBadge tone={s.fault ? 'critical' : 'good'} pulse={!!s.fault}>{s.state_text ?? '—'}</StatusBadge>
                        </div>
                    ))}
                </CardContent>
            </Card>

            {isAdmin && <AodbConnectors />}
        </div>
    );
}
