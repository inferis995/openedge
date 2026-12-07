import { useRef } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { PlaneLanding, PlaneTakeoff, Plane, Upload } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { airportApi, type Flight } from '@/api/buildings';
import { Tile } from '@/components/buildings/common';
import { apiError, lastDays, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// The airport's board: flights from the AODB, the day's KPIs, the AGL and
// BHS systems, the plan's import.

function time(s: string | undefined, lang: string): string {
    return s ? new Date(s).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit' }) : '';
}

function FlightRow({ f }: { f: Flight }) {
    const { t, i18n } = useTranslation();
    const late = f.estimated && Date.parse(f.estimated) - Date.parse(f.scheduled) > 5 * 60_000;
    const cancelled = ['CNL', 'CX', 'X', 'CANCELLED', 'CANCELED', 'CANCELLATO'].includes(f.status.toUpperCase());
    return (
        <TableRow className={cancelled ? 'opacity-50 line-through' : ''}>
            <TableCell>{f.direction === 'A' ? <PlaneLanding className="h-4 w-4" /> : <PlaneTakeoff className="h-4 w-4" />}</TableCell>
            <TableCell className="font-medium">{f.flight}</TableCell>
            <TableCell>{f.airline}</TableCell>
            <TableCell>{f.gate || f.stand}</TableCell>
            <TableCell className="tabular-nums">{time(f.scheduled, i18n.language)}</TableCell>
            <TableCell className={`tabular-nums ${late ? 'text-status-warning' : ''}`}>{time(f.estimated, i18n.language)}</TableCell>
            <TableCell className="tabular-nums">{time(f.actual, i18n.language)}</TableCell>
            <TableCell className="text-right tabular-nums">{f.passengers ?? ''}</TableCell>
            <TableCell>{cancelled ? <Badge variant="secondary">{t('bld.air.cancelled')}</Badge> : f.status}</TableCell>
        </TableRow>
    );
}

export default function AirportPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const file = useRef<HTMLInputElement>(null);
    const flights = useQuery({ queryKey: ['airport-flights', selectedOrgId], queryFn: () => airportApi.flights(), enabled: !!selectedOrgId, refetchInterval: 30_000 });
    const day = lastDays(1);
    const kpis = useQuery({ queryKey: ['airport-kpis', selectedOrgId], queryFn: () => airportApi.kpis(day.from, day.to), enabled: !!selectedOrgId });
    const systems = useQuery({ queryKey: ['airport-systems', selectedOrgId], queryFn: airportApi.systems, enabled: !!selectedOrgId, refetchInterval: 10_000 });
    const connectors = useQuery({ queryKey: ['airport-connectors', selectedOrgId], queryFn: airportApi.connectors, enabled: !!selectedOrgId && isAdmin });
    const upload = useMutation({
        mutationFn: (f: File) => {
            const c = connectors.data?.find(x => x.kind === 'csv');
            if (!c) throw new Error('no CSV connector');
            return airportApi.importCsv(c.id, f);
        },
        onSuccess: r => {
            toast.success(t('bld.air.imported', { created: r.created, updated: r.updated, unchanged: r.unchanged, errors: r.errors }));
            qc.invalidateQueries({ queryKey: ['airport-flights'] });
        },
        onError: e => toast.error(apiError(e)),
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const k = kpis.data;
    const csv = connectors.data?.find(c => c.kind === 'csv');
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.air.title')}
                icon={Plane}
                actions={<>
                <span className="ml-auto flex gap-2">
                    <Button asChild variant="outline" size="sm"><Link to="/airport/gates">{t('bld.air.gates')}</Link></Button>
                    <Button asChild variant="outline" size="sm"><Link to="/airport/chargeback">{t('bld.air.chargeback')}</Link></Button>
                    {isAdmin && csv && (
                        <>
                            <input ref={file} type="file" accept=".csv,text/csv" className="hidden" onChange={e => e.target.files?.[0] && upload.mutate(e.target.files[0])} />
                            <Button size="sm" onClick={() => file.current?.click()} disabled={upload.isPending}><Upload className="h-4 w-4 mr-1" />{t('bld.air.import_csv')}</Button>
                        </>
                    )}
                </span>
                </>}
            />
            <div className="grid grid-cols-2 md:grid-cols-5 gap-3">
                <Tile label={t('bld.air.movements')} value={String(k?.movements ?? '—')} />
                <Tile label={t('bld.air.passengers')} value={String(k?.passengers ?? '—')} />
                <Tile label={t('bld.air.kwh_pax')} value={num(k?.kwh_per_passenger, i18n.language, 2)} unit="kWh" />
                <Tile label={t('bld.air.availability')} value={num(k?.availability_mean, i18n.language, 1)} unit="%" />
                <Tile label={t('bld.air.ack')} value={num(k?.ack_minutes, i18n.language, 1)} unit="min" />
            </div>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.air.board')}</CardTitle></CardHeader>
                <CardContent>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead />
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
                        <TableBody>{(flights.data ?? []).map(f => <FlightRow key={f.id} f={f} />)}</TableBody>
                    </Table>
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.air.systems')}</CardTitle></CardHeader>
                <CardContent className="flex flex-wrap gap-2">
                    {(systems.data ?? []).length === 0 && <p className="text-sm text-muted-foreground">{t('bld.air.no_systems')}</p>}
                    {(systems.data ?? []).map(s => (
                        <div key={s.id} className="rounded-lg border p-3 min-w-48">
                            <div className="text-xs text-muted-foreground uppercase">{s.kind}</div>
                            <div className="font-medium">{s.name}</div>
                            <Badge variant={s.fault ? 'destructive' : 'secondary'}>{s.state_text ?? '—'}</Badge>
                        </div>
                    ))}
                </CardContent>
            </Card>
        </div>
    );
}
