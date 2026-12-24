import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BarChart3 } from '@/components/icons';

import { occupancyApi, type Utilization } from '@/api/occupancy';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { heatStyle } from '@/lib/occupancy';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Utilization of the spaces (docs/modules/OCCUPANCY.md): occupancy against
// the observed and the working hours, average and peak count against
// capacity, no-shows, the weekday × hour heatmap, kWh per occupant.

const iso = (d: Date) => d.toISOString().slice(0, 10);
const fmt = (v: number | null | undefined, unit = '') => (v === null || v === undefined ? '—' : `${v}${unit}`);

function Heatmap({ u }: { u: Utilization }) {
    const { t } = useTranslation();
    const days = t('occ.weekdays').split(',');
    return (
        <div className="overflow-x-auto">
            <table className="text-xs border-separate border-spacing-px" aria-label={t('occ.heatmap_of', { name: u.name })}>
                <thead><tr><th />{Array.from({ length: 24 }, (_, h) => <th key={h} className="font-normal text-muted-foreground w-6">{h}</th>)}</tr></thead>
                <tbody>
                    {u.heatmap.map((row, d) => (
                        <tr key={d}>
                            <th className="font-normal text-muted-foreground pr-1 text-left">{days[d]}</th>
                            {row.map((v, h) => <td key={h} className="h-5 w-6 text-center rounded-sm border" style={heatStyle(v)} title={v === null ? t('occ.not_observed') : `${v} %`}>{v === null ? '' : Math.round(v)}</td>)}
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}

export default function OccupancyAnalyticsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [site, setSite] = useState(0);
    const [from, setFrom] = useState(() => iso(new Date(Date.now() - 28 * 86400_000)));
    const [to, setTo] = useState(() => iso(new Date(Date.now() + 86400_000)));
    const q = useQuery({ queryKey: ['occupancy-analytics', selectedOrgId, site, from, to], queryFn: () => occupancyApi.analytics({ site_id: site || undefined, from, to }),
        enabled: !!selectedOrgId && from < to });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    const rows = q.data?.spaces ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('occ.analytics_title')} icon={BarChart3} description={t('occ.analytics_hint')}
                breadcrumbs={[{ label: t('occ.title'), to: '/occupancy' }, { label: t('occ.analytics_title') }]}
                actions={<div className="flex flex-wrap gap-2">
                    <SiteSelect value={site} onChange={setSite} allowAll />
                    <Input type="date" aria-label={t('tb.from')} className="w-40" value={from} onChange={(e) => setFrom(e.target.value)} />
                    <Input type="date" aria-label={t('tb.to')} className="w-40" value={to} onChange={(e) => setTo(e.target.value)} />
                </div>} />
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <EmptyState icon={BarChart3} title={t('occ.no_data')} description={t('occ.no_data_hint')} /> : (
                    <>
                        <Card>
                            <CardContent className="pt-4">
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('occ.space')}</TableHead><TableHead className="text-right">{t('occ.occupancy_pct')}</TableHead>
                                        <TableHead className="text-right">{t('occ.work_pct')}</TableHead><TableHead className="text-right">{t('occ.avg_count')}</TableHead>
                                        <TableHead className="text-right">{t('occ.peak')}</TableHead><TableHead className="text-right">{t('occ.person_hours')}</TableHead>
                                        <TableHead className="text-right">{t('occ.no_show_h')}</TableHead><TableHead className="text-right">{t('occ.kwh_per_occupant')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {rows.map((u) => (
                                            <TableRow key={u.space_id}>
                                                <TableCell className="text-sm">{u.name} {u.underused && <StatusBadge tone="warning" dot={false}>{t('occ.underused')}</StatusBadge>}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.occupancy_pct, ' %')}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.work_occupancy_pct, ' %')}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.avg_count)}{u.avg_util_pct !== null ? ` (${u.avg_util_pct} %)` : ''}</TableCell>
                                                <TableCell className="text-right tabular-nums">{u.peak_count}{u.peak_util_pct !== null ? ` (${u.peak_util_pct} %)` : ''}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.person_hours)}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.no_show_h)}</TableCell>
                                                <TableCell className="text-right tabular-nums">{fmt(u.kwh_per_occupant)}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </CardContent>
                        </Card>
                        <div className="grid gap-3 xl:grid-cols-2">
                            {rows.map((u) => (
                                <Card key={u.space_id}>
                                    <CardHeader className="pb-2"><CardTitle className="text-sm">{u.name}</CardTitle></CardHeader>
                                    <CardContent><Heatmap u={u} /></CardContent>
                                </Card>
                            ))}
                        </div>
                        <p className="text-xs text-muted-foreground">{t('occ.zone_note', { zone: q.data?.zone })}</p>
                    </>
                )}
            </QueryState>
        </div>
    );
}
