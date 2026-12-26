import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ExternalLink, ShieldAlert } from '@/components/icons';

import { specialSystemsApi, type Camera, type Dashboard, type PointState, type PointView } from '@/api/specialSystems';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { Toolbar } from '@/components/ui/filters';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { PickOrg } from '@/components/buildings/common';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { usePagination } from '@/hooks/useDataTable';
import { livePoll } from '@/lib/livePoll';
import { fmtWhen } from '@/lib/mesFormat';
import { SYSTEM_KINDS, safeLink } from '@/lib/specialSystems';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { panelTone } from './panelTone';

// The special systems of a site at a glance (docs/modules/SPECIAL_SYSTEMS.md):
// what is in alarm or fault (fire first), then the panel of the systems, what
// is excluded, the latest events, the camera of each point. Supervision only:
// the certified panel stays in charge.

function CameraLinks({ cam }: { cam?: Camera }) {
    const { t } = useTranslation();
    if (!cam) return null;
    const snap = safeLink(cam.snapshot_url);
    const vms = safeLink(cam.vms_url);
    const stream = safeLink(cam.stream_url);
    const link = 'inline-flex items-center gap-1 font-medium text-primary hover:underline';
    return (
        <div className="space-y-1">
            {snap && <img src={snap} alt={t('ss.snapshot_of', { name: cam.name })} className="max-h-28 w-auto rounded border" loading="lazy" referrerPolicy="no-referrer" />}
            <span className="block">{cam.name}</span>
            <span className="flex flex-wrap items-center gap-x-3 max-sm:justify-end">
                {vms && <a className={link} href={vms} target="_blank" rel="noopener noreferrer">{t('ss.open_vms')}<ExternalLink size={16} aria-hidden /></a>}
                {stream && <a className={link} href={stream} target="_blank" rel="noopener noreferrer">{t('ss.live')}<ExternalLink size={16} aria-hidden /></a>}
            </span>
        </div>
    );
}

function PointsTable({ rows, urgent }: { rows: PointView[]; urgent?: boolean }) {
    const { t } = useTranslation();
    return (
        <div className={cn('overflow-hidden rounded-lg border bg-card', urgent && 'sm:border-status-critical/40')}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('ss.state')}</TableHead><TableHead>{t('ss.point')}</TableHead><TableHead>{t('ss.system')}</TableHead>
                    <TableHead>{t('ss.since')}</TableHead><TableHead>{t('ss.camera')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {rows.map((p) => (
                        <TableRow key={p.id}>
                            <TableCell>
                                <div>
                                    <StatusBadge tone={panelTone(p.state)} pulse={p.state === 'alarm'}>{t(`ss.state_${p.state ?? 'unknown'}`)}</StatusBadge>
                                    {p.state_text && p.state_text !== p.last_value && <span className="mt-0.5 block text-xs text-muted-foreground">{p.state_text}</span>}
                                </div>
                            </TableCell>
                            <TableCell><div><span className="font-semibold">{p.name || p.code}</span>{p.location && <span className="block text-muted-foreground">{p.location}</span>}</div></TableCell>
                            <TableCell><div>{p.system}<span className="block text-xs text-muted-foreground">{t(`ss.kind.${p.system_kind}`)}</span></div></TableCell>
                            <TableCell className="whitespace-nowrap">{fmtWhen(p.since)}</TableCell>
                            <TableCell>{p.camera ? <CameraLinks cam={p.camera} /> : <span className="text-muted-foreground">–</span>}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </div>
    );
}

const LAMP: Record<string, string> = { alarm: 'bg-signal-critical', fault: 'bg-signal-warning', disabled: 'bg-signal-info', isolated: 'bg-signal-info', test: 'bg-signal-info' };
const WORST_FIRST: PointState[] = ['alarm', 'fault', 'isolated', 'disabled', 'test', 'unknown', 'normal'];
const LAMPS = 40;

/** One system as a window of the panel: always in the same place, dark until something needs a person. */
function SystemWindow({ s }: { s: Dashboard['systems'][number] }) {
    const { t } = useTranslation();
    const states = WORST_FIRST.map((k) => ({ k, n: s.counts?.[k] ?? 0 })).filter((x) => x.n > 0);
    const total = states.reduce((n, x) => n + x.n, 0);
    const lamps = states.flatMap((x) => Array.from({ length: x.n }, () => x.k));
    const kind = t(`ss.kind.${s.kind}`);
    // Two panels of the same kind are told apart by who made them.
    const about = [s.name !== kind && kind, s.vendor].filter(Boolean).join(', ');
    const edge = s.worst === 'alarm' ? 'border-l-signal-critical' : s.worst === 'fault' ? 'border-l-signal-warning' : 'border-l-transparent';
    return (
        <div className="min-w-0">
            <div className={cn('h-full space-y-2 border-l-4 p-4 pl-3', edge)}>
                <div className="flex items-start justify-between gap-3">
                    <div className="min-w-0">
                        <h3 className="break-words font-semibold leading-snug">{s.name}</h3>
                        {about && <p className="break-words text-sm text-muted-foreground">{about}</p>}
                    </div>
                    <StatusBadge tone={s.enabled ? panelTone(s.worst) : 'neutral'} pulse={s.worst === 'alarm'} className="mt-0.5 text-sm">{s.enabled ? t(`ss.state_${s.worst}`) : t('ss.disabled_system')}</StatusBadge>
                </div>
                {total > 0 && total <= LAMPS && (
                    <div className="flex flex-wrap gap-1" aria-hidden>
                        {lamps.map((k, i) => <span key={i} className={cn('size-3 rounded-[2px]', LAMP[k] ?? 'bg-signal-neutral/40')} />)}
                    </div>
                )}
                <p className="text-sm text-muted-foreground">
                    {total === 0 ? t('ss.no_points') : states.length === 1 && states[0].k === 'normal' ? t('ss.all_normal', { count: total })
                        : states.map((x) => t(`ss.count_${x.k}`, { count: x.n })).join(', ')}
                </p>
            </div>
        </div>
    );
}

export default function SpecialSystemsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    const dash = useQuery({ queryKey: ['special-dashboard', selectedOrgId, site], queryFn: () => specialSystemsApi.dashboard(site || undefined),
        enabled: !!selectedOrgId, refetchInterval: livePoll(5_000) });
    const d = dash.data;
    const pager = usePagination(d?.recent ?? [], 10);
    if (!selectedOrgId) return <PickOrg title={t('ss.title')} />;
    // By kind, then by name: a window never moves, so the eye knows where to look.
    const systems = [...(d?.systems ?? [])].sort((a, b) => SYSTEM_KINDS.indexOf(a.kind) - SYSTEM_KINDS.indexOf(b.kind) || a.name.localeCompare(b.name));
    const config = isAdmin && <Button variant="outline" asChild><Link to="/special-systems/config">{t('ss.configure')}</Link></Button>;
    return (
        <div className="space-y-6">
            <PageHeader title={t('ss.title')} description={t('ss.disclaimer')} actions={systems.length > 0 ? config : undefined} />
            <Toolbar><SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" /></Toolbar>
            <QueryState isLoading={dash.isLoading} error={dash.error} onRetry={() => void dash.refetch()}>
                {!d || systems.length === 0 ? <Card><EmptyState icon={ShieldAlert} title={t('ss.no_systems')} description={t('ss.no_systems_hint')} action={config || undefined} /></Card> : (
                    <>
                        {d.active.length > 0
                            ? <Section title={t('ss.active')}><PointsTable rows={d.active} urgent /></Section>
                            : <Card className="px-4 py-3 text-sm">{t('ss.no_active')}</Card>}
                        <Section title={t('ss.systems')}>
                            <div className="overflow-hidden rounded-lg border bg-card">
                                <div className="-mb-px -mr-px grid grid-cols-[minmax(0,1fr)] sm:grid-cols-2 xl:grid-cols-3 *:border-b *:border-r">
                                    {systems.map((s) => <SystemWindow key={s.id} s={s} />)}
                                </div>
                            </div>
                        </Section>
                        {d.excluded.length > 0 && <Section title={t('ss.excluded')}><PointsTable rows={d.excluded} /></Section>}
                        {pager.total > 0 && (
                            <Section title={t('ss.recent')}>
                                <div className="overflow-hidden rounded-lg border bg-card">
                                    <Table>
                                        <TableHeader><TableRow>
                                            <TableHead>{t('ss.when')}</TableHead><TableHead>{t('ss.point')}</TableHead><TableHead>{t('ss.system')}</TableHead>
                                            <TableHead>{t('ss.change')}</TableHead><TableHead>{t('ss.before')}</TableHead><TableHead>{t('ss.source')}</TableHead>
                                        </TableRow></TableHeader>
                                        <TableBody>
                                            {pager.visible.map((e) => (
                                                <TableRow key={e.id}>
                                                    <TableCell className="whitespace-nowrap">{fmtWhen(e.at)}</TableCell>
                                                    <TableCell className="font-medium">{e.point || e.code}</TableCell>
                                                    <TableCell>{e.system}</TableCell>
                                                    <TableCell>
                                                        <div>
                                                            <StatusBadge tone={panelTone(e.state)}>{t(`ss.state_${e.state}`)}</StatusBadge>
                                                            {e.text && e.state !== 'normal' && <span className="block text-xs text-muted-foreground">{e.text}</span>}
                                                        </div>
                                                    </TableCell>
                                                    <TableCell className="text-muted-foreground">{t(`ss.state_${e.prev}`)}</TableCell>
                                                    <TableCell className="text-muted-foreground">{t(`ss.src_${e.source}`, { defaultValue: e.source })}</TableCell>
                                                </TableRow>
                                            ))}
                                        </TableBody>
                                    </Table>
                                </div>
                                <DataTablePagination {...pager} />
                            </Section>
                        )}
                    </>
                )}
            </QueryState>
        </div>
    );
}
