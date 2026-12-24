import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Camera as CameraIcon, ExternalLink, ShieldAlert } from '@/components/icons';

import { specialSystemsApi, type Camera, type PointView } from '@/api/specialSystems';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { EmptyState } from '@/components/ui/empty-state';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { safeLink, stateTone } from '@/lib/specialSystems';
import { severityTone } from '@/lib/status';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The special systems of a site at a glance (docs/modules/SPECIAL_SYSTEMS.md):
// what is in alarm or fault (fire first), what is excluded, each system's
// worst state, the latest events, the camera of each point. Supervision
// only: the certified panel stays in charge.

function CameraLinks({ cam }: { cam?: Camera }) {
    const { t } = useTranslation();
    if (!cam) return null;
    const snap = safeLink(cam.snapshot_url);
    const vms = safeLink(cam.vms_url);
    const stream = safeLink(cam.stream_url);
    return (
        <div className="flex flex-col gap-1">
            {snap && <img src={snap} alt={t('ss.snapshot_of', { name: cam.name })} className="max-h-28 w-auto rounded border" loading="lazy" referrerPolicy="no-referrer" />}
            <span className="flex flex-wrap items-center gap-2 text-xs">
                <CameraIcon size={16} aria-hidden />{cam.name}
                {vms && <a className="inline-flex items-center gap-1 underline" href={vms} target="_blank" rel="noopener noreferrer">{t('ss.open_vms')}<ExternalLink size={10} aria-hidden /></a>}
                {stream && <a className="inline-flex items-center gap-1 underline" href={stream} target="_blank" rel="noopener noreferrer">{t('ss.live')}<ExternalLink size={10} aria-hidden /></a>}
            </span>
        </div>
    );
}

function PointsTable({ rows, empty }: { rows: PointView[]; empty: string }) {
    const { t, i18n } = useTranslation();
    if (rows.length === 0) return <p className="text-sm text-muted-foreground">{empty}</p>;
    return (
        <Table>
            <TableHeader><TableRow>
                <TableHead>{t('ss.system')}</TableHead><TableHead>{t('ss.point')}</TableHead><TableHead>{t('ss.state')}</TableHead>
                <TableHead>{t('ss.since')}</TableHead><TableHead>{t('ss.camera')}</TableHead>
            </TableRow></TableHeader>
            <TableBody>
                {rows.map((p) => (
                    <TableRow key={p.id}>
                        <TableCell className="text-xs"><span className="font-medium">{t(`ss.kind.${p.system_kind}`)}</span><br />{p.system}</TableCell>
                        <TableCell className="text-sm">{p.name}{p.location && <span className="block text-xs text-muted-foreground">{p.location}</span>}</TableCell>
                        <TableCell>
                            <StatusBadge tone={p.severity ? severityTone(p.severity) : stateTone(p.state)} pulse={p.state === 'alarm'}>{t(`ss.state_${p.state ?? 'unknown'}`)}</StatusBadge>
                            {p.state_text && <span className="block text-xs text-muted-foreground mt-1">{p.state_text}</span>}
                        </TableCell>
                        <TableCell className="text-xs">{p.since ? new Date(p.since).toLocaleString(i18n.language) : '—'}</TableCell>
                        <TableCell><CameraLinks cam={p.camera} /></TableCell>
                    </TableRow>
                ))}
            </TableBody>
        </Table>
    );
}

export default function SpecialSystemsPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const [site, setSite] = useState(0);
    const dash = useQuery({ queryKey: ['special-dashboard', selectedOrgId, site], queryFn: () => specialSystemsApi.dashboard(site || undefined),
        enabled: !!selectedOrgId, refetchInterval: 5_000 });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    const d = dash.data;
    return (
        <div className="space-y-4">
            <PageHeader title={t('ss.title')} icon={ShieldAlert} description={t('ss.hint')} actions={<SiteSelect value={site} onChange={setSite} allowAll />} />
            <p className="text-xs text-muted-foreground">{t('ss.disclaimer')}</p>
            <QueryState isLoading={dash.isLoading} error={dash.error} onRetry={() => void dash.refetch()} skeleton="cards">
                {!d || d.systems.length === 0 ? <EmptyState icon={ShieldAlert} title={t('ss.no_systems')} description={t('ss.no_systems_hint')} /> : (
                    <>
                        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                            {d.systems.map((s) => (
                                <Card key={s.id}>
                                    <CardHeader className="pb-2">
                                        <CardTitle className="text-sm flex items-center gap-2">
                                            {s.name}
                                            <StatusBadge tone={stateTone(s.worst)} className="ml-auto" pulse={s.worst === 'alarm'}>{t(`ss.state_${s.worst}`)}</StatusBadge>
                                        </CardTitle>
                                    </CardHeader>
                                    <CardContent className="text-xs text-muted-foreground space-y-1">
                                        <p>{t(`ss.kind.${s.kind}`)}{s.vendor ? ` · ${s.vendor}` : ''}{!s.enabled && ` · ${t('ss.disabled_system')}`}</p>
                                        <p>{Object.entries(s.counts ?? {}).map(([k, n]) => `${t(`ss.state_${k}`)}: ${n}`).join(' · ') || t('ss.no_points')}</p>
                                    </CardContent>
                                </Card>
                            ))}
                        </div>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('ss.active')} ({d.active.length})</CardTitle></CardHeader>
                            <CardContent><PointsTable rows={d.active} empty={t('ss.no_active')} /></CardContent>
                        </Card>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('ss.excluded')} ({d.excluded.length})</CardTitle></CardHeader>
                            <CardContent><PointsTable rows={d.excluded} empty={t('ss.no_excluded')} /></CardContent>
                        </Card>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-base">{t('ss.recent')}</CardTitle></CardHeader>
                            <CardContent>
                                <Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('ss.when')}</TableHead><TableHead>{t('ss.system')}</TableHead><TableHead>{t('ss.point')}</TableHead>
                                        <TableHead>{t('ss.change')}</TableHead><TableHead>{t('ss.source')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>
                                        {d.recent.map((e) => (
                                            <TableRow key={e.id}>
                                                <TableCell className="text-xs">{new Date(e.at).toLocaleString(i18n.language)}</TableCell>
                                                <TableCell className="text-xs">{e.system}</TableCell>
                                                <TableCell className="text-xs">{e.point}</TableCell>
                                                <TableCell className="text-xs">
                                                    {t(`ss.state_${e.prev}`)} → <StatusBadge tone={stateTone(e.state)} dot={false}>{t(`ss.state_${e.state}`)}</StatusBadge>
                                                    {e.text && <span className="block text-muted-foreground">{e.text}</span>}
                                                </TableCell>
                                                <TableCell className="text-xs">{e.source}</TableCell>
                                            </TableRow>
                                        ))}
                                    </TableBody>
                                </Table>
                            </CardContent>
                        </Card>
                    </>
                )}
            </QueryState>
        </div>
    );
}
