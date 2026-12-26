import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BarChart3 } from '@/components/icons';

import { occupancyApi, type Utilization } from '@/api/occupancy';
import { Card } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { RangeBar } from '@/components/ui/range-bar';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { InfoTip, Section } from '@/components/verticals/kit';
import { PickOrg } from '@/components/buildings/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { toLocalInput } from '@/lib/buildings';
import { heatStyle } from '@/lib/occupancy';
import { fmtNum } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Utilization of the spaces (docs/modules/OCCUPANCY.md): occupancy against
// the observed and the working hours, average and peak count against
// capacity, no-shows, the weekday × hour heatmap, kWh per occupant.

const day = (offset: number) => toLocalInput(new Date(Date.now() + offset * 86400_000)).slice(0, 10);
/** The API wants the first day left out; the page asks for the last one counted. */
const dayAfter = (d: string) => (d ? new Date(Date.parse(d) + 86400_000).toISOString().slice(0, 10) : '');

function Figure({ v, unit, digits = 1 }: { v: number | null | undefined; unit?: string; digits?: number }) {
    if (v === null || v === undefined) return <span className="text-muted-foreground">–</span>;
    return <span className="whitespace-nowrap">{fmtNum(v, digits)}{unit && <span className="text-muted-foreground"> {unit}</span>}</span>;
}

/** A percentage with its bar: the eye runs down the column and finds the empty rooms. */
function Share({ v }: { v: number }) {
    return <div className="ml-auto w-20"><Figure v={v} unit="%" digits={0} /><RangeBar value={v} className="mt-1 h-1.5" /></div>;
}

function Heatmap({ u }: { u: Utilization }) {
    const { t } = useTranslation();
    const days = t('occ.weekdays').split(',');
    const [at, setAt] = useState<{ d: number; h: number } | null>(null);
    const words = (d: number, h: number) => {
        const v = u.heatmap[d]?.[h];
        return t('occ.cell', { day: days[d], from: h, to: h + 1, value: v === null || v === undefined ? t('occ.not_observed') : t('occ.cell_pct', { pct: fmtNum(v) }) });
    };
    return (
        <div className="min-w-0 p-4">
            <div className="mb-2 flex items-baseline justify-between gap-4">
                <h3 className="min-w-0 truncate font-semibold">{u.name}</h3>
                <span className="shrink-0 text-xs text-muted-foreground">{at ? words(at.d, at.h) : ''}</span>
            </div>
            {/* design-ok: a map of 7 by 24 cells, not a list of rows: on a phone it must stay a grid. */}
            <table className="w-full table-fixed border-separate border-spacing-px text-xs" aria-label={t('occ.heatmap_of', { name: u.name })} onMouseLeave={() => setAt(null)}>
                <thead>
                    <tr>
                        <th className="w-8" />
                        {/* A figure every three hours, over the cells of its three. */}
                        {Array.from({ length: 8 }, (_, i) => <th key={i} colSpan={3} className="text-left font-normal text-muted-foreground">{i * 3}</th>)}
                    </tr>
                </thead>
                <tbody>
                    {u.heatmap.map((row, d) => (
                        <tr key={d}>
                            <th className="text-left font-normal text-muted-foreground">{days[d]}</th>
                            {row.map((v, h) => (
                                <td key={h} className={cn('h-5 rounded-[2px]', v === null && 'bg-muted/60')} style={v === null ? undefined : heatStyle(v)}
                                    title={words(d, h)} onMouseEnter={() => setAt({ d, h })} onClick={() => setAt({ d, h })}>
                                    <span className="sr-only">{v === null ? '' : `${Math.round(v)} %`}</span>
                                </td>
                            ))}
                        </tr>
                    ))}
                </tbody>
            </table>
        </div>
    );
}

/** What the shades say, once for all the maps. */
function HeatScale() {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
            <span className="inline-flex items-center gap-1.5"><span className="size-3 rounded-[2px] border bg-muted/60" aria-hidden />{t('occ.not_observed')}</span>
            <span className="inline-flex items-center gap-1.5">0 %
                <span className="inline-flex gap-px" aria-hidden>{[0, 25, 50, 75, 100].map((v) => <span key={v} className="size-3 rounded-[2px]" style={heatStyle(v)} />)}</span>
                100 %</span>
        </div>
    );
}

export default function OccupancyAnalyticsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [site, setSite] = useState(0);
    const [from, setFrom] = useState(() => day(-28));
    const [last, setLast] = useState(() => day(0));
    const to = dayAfter(last);
    const q = useQuery({ queryKey: ['occupancy-analytics', selectedOrgId, site, from, to], queryFn: () => occupancyApi.analytics({ site_id: site || undefined, from, to }),
        enabled: !!selectedOrgId && from < to });
    if (!selectedOrgId) return <PickOrg title={t('occ.analytics_title')} />;
    const rows = q.data?.spaces ?? [];
    return (
        <div className="space-y-6">
            <PageHeader title={t('occ.analytics_title')} description={t('occ.analytics_hint')}
                breadcrumbs={[{ label: t('occ.title'), to: '/occupancy' }, { label: t('occ.analytics_title') }]} />
            <Toolbar>
                <SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" />
                <div className="flex items-center gap-2 text-sm text-muted-foreground max-sm:w-full">
                    <Input type="date" aria-label={t('tb.from')} className="w-40 text-foreground max-sm:min-w-0 max-sm:flex-1 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0" value={from} onChange={(e) => setFrom(e.target.value)} />
                    <span>{t('occ.to')}</span>
                    <Input type="date" aria-label={t('occ.to')} className="w-40 text-foreground max-sm:min-w-0 max-sm:flex-1 max-sm:px-2 max-sm:[&::-webkit-calendar-picker-indicator]:ms-0" value={last} onChange={(e) => setLast(e.target.value)} />
                </div>
                {from >= to && <p role="alert" className="text-sm font-medium text-status-critical">{t('occ.bad_period')}</p>}
            </Toolbar>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                {rows.length === 0 ? <Card><EmptyState icon={BarChart3} title={t('occ.no_data')} description={t('occ.no_data_hint')} /></Card> : (
                    <>
                        <Section title={<span className="inline-flex items-center gap-1">{t('occ.by_space')}<InfoTip>{t('occ.zone_note', { zone: q.data?.zone })}</InfoTip></span>}>
                            <div className="overflow-hidden rounded-lg border bg-card">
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
                                                <TableCell><span className="flex flex-wrap items-center gap-2"><span className="font-medium">{u.name}</span>{u.underused && <StatusBadge tone="warning" dot={false}>{t('occ.underused')}</StatusBadge>}</span></TableCell>
                                                <TableCell className="text-right"><Share v={u.occupancy_pct} /></TableCell>
                                                <TableCell className="text-right"><Share v={u.work_occupancy_pct} /></TableCell>
                                                <TableCell className="text-right"><div><Figure v={u.avg_count} />{u.avg_util_pct !== null && <span className="block text-xs text-muted-foreground">{t('occ.of_seats', { pct: fmtNum(u.avg_util_pct) })}</span>}</div></TableCell>
                                                <TableCell className="text-right"><div><Figure v={u.peak_count} />{u.peak_util_pct !== null && <span className="block text-xs text-muted-foreground">{t('occ.of_seats', { pct: fmtNum(u.peak_util_pct) })}</span>}</div></TableCell>
                                                <TableCell className="text-right"><Figure v={u.person_hours} /></TableCell>
                                                <TableCell className="text-right"><Figure v={u.no_show_h} unit="h" /></TableCell>
                                                <TableCell className="text-right"><Figure v={u.kwh_per_occupant} unit="kWh" /></TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </div>
                        </Section>
                        <Section title={t('occ.when_used')} description={t('occ.when_used_hint')} actions={<HeatScale />}>
                            {/* One panel, ruled: each map draws the lines on its right and below, and the panel hides the outer ones. */}
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <div className="-mb-px -mr-px grid grid-cols-[minmax(0,1fr)] xl:grid-cols-2 *:border-b *:border-r">
                                    {rows.map((u) => <Heatmap key={u.space_id} u={u} />)}
                                </div>
                            </div>
                        </Section>
                    </>
                )}
            </QueryState>
        </div>
    );
}
