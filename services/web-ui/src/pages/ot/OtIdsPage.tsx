import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Check, CircleSlash, Eye, Radar, ShieldCheck, Siren, Trash2, X } from 'lucide-react';
import { idsApi, type Detection, type DetectionAction } from '@/api/otIdsRisk';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Textarea } from '@/components/ui/textarea';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { BASELINE_KINDS, DETECTION_KINDS, detectionParams, healthTone, hostLabel, hoursText, severityTone } from '@/lib/otIdsRisk';

const sel = 'h-8 rounded-md border border-input bg-background px-2 text-sm';

/**
 * Sicurezza OT › Rilevamenti di rete: what the passive sensors saw depart
 * from the expected behaviour — new devices, new conversations and
 * protocols, commands that change a device from an unexpected source,
 * flows between zones the conduits do not allow, scans — with the expected
 * behaviour itself and which zones a sensor sees.
 */
export default function OtIdsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const [status, setStatus] = useState('active');
    const [severity, setSeverity] = useState('');
    const [kind, setKind] = useState('');
    const [q, setQ] = useState('');
    const [picked, setPicked] = useState<number[]>([]);
    const [open, setOpen] = useState<Detection | null>(null);
    const summary = useQuery({ queryKey: ['otids', 'summary', org], queryFn: () => idsApi.summary(org as number), enabled: !!org, refetchInterval: 30_000 });
    const list = useQuery({ queryKey: ['otids', 'det', org, status, severity, kind, q], enabled: !!org, refetchInterval: 30_000,
        queryFn: () => idsApi.detections(org as number, { status: status === 'all' ? '' : status, severity, kind, q, limit: 500 }) });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otids'] });
    const bulk = useMutation({
        mutationFn: ({ action, ids }: { action: DetectionAction; ids: number[] }) => idsApi.bulk(org as number, ids, action),
        onSuccess: (r) => { setPicked([]); refresh(); showApiSuccess(t('otids.done', { count: r.done })); },
        onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const endLearning = useMutation({
        mutationFn: () => idsApi.learn(org as number, { days: 0 }),
        onSuccess: refresh, onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const lang = i18n.language;
    const fmt = (s: string | null | undefined) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) : '—');
    const rows = list.data?.detections ?? [];
    const allPicked = rows.length > 0 && rows.every((d) => picked.includes(d.id));
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const s = summary.data?.summary;
    const online = (s?.sensors ?? []).filter((x) => x.health === 'online').length;
    const critical = (s?.by_severity.critical ?? 0) + (s?.by_severity.high ?? 0);
    return (
        <div className="space-y-4">
            <PageHeader title={t('otids.title')} icon={Radar} description={t('otids.help')} secondaryActions={<>
                <OrgPicker />
                <Button variant="outline" size="sm" asChild><Link to="/settings/modules/ot-ids">{t('otids.sensors')}</Link></Button>
            </>} />
            {s?.settings.learning && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-status-info/30 bg-status-info/10 p-3 text-sm" role="status">
                    <Eye className="size-4" aria-hidden />
                    <span className="flex-1">{t('otids.learning_until', { date: fmt(s.settings.learning_until) })}</span>
                    {writer && <Button size="sm" variant="outline" onClick={() => void (async () => {
                        if (await confirmAction({ title: t('otids.end_learning_q'), description: t('otids.end_learning_help') })) endLearning.mutate();
                    })()}>{t('otids.end_learning')}</Button>}
                </div>
            )}
            {s && s.sensors.length === 0 && (
                <EmptyState icon={Radar} title={t('otids.no_sensor')} description={t('otids.no_sensor_help')}
                    action={writer ? <Button asChild size="sm"><Link to="/settings/modules/ot-ids">{t('otids.add_sensor')}</Link></Button> : undefined} />
            )}
            <KpiGrid>
                <KpiTile label={t('otids.kpi.open')} value={s?.open ?? '—'} tone={s?.open ? 'warning' : undefined} icon={Siren} />
                <KpiTile label={t('otids.kpi.critical')} value={s ? critical : '—'} tone={critical ? 'critical' : undefined} />
                <KpiTile label={t('otids.kpi.sensors')} value={s ? `${online}/${s.sensors.length}` : '—'} tone={s && s.sensors.length > online ? 'warning' : 'good'} />
                <KpiTile label={t('otids.kpi.hosts')} value={s?.hosts ?? '—'} help={t('otids.kpi.hosts_help')} />
            </KpiGrid>
            <Tabs defaultValue="detections">
                <TabsList>
                    <TabsTrigger value="detections">{t('otids.tab.detections')}</TabsTrigger>
                    <TabsTrigger value="baseline">{t('otids.tab.baseline')}</TabsTrigger>
                    <TabsTrigger value="coverage">{t('otids.tab.coverage')}</TabsTrigger>
                </TabsList>
                <TabsContent value="detections" className="space-y-3">
                    <div className="flex flex-wrap items-center gap-2">
                        <select aria-label={t('otids.f.status')} className={sel} value={status} onChange={(e) => { setStatus(e.target.value); setPicked([]); }}>
                            {['active', 'open', 'acknowledged', 'whitelisted', 'closed', 'all'].map((x) => <option key={x} value={x}>{t(`otids.status.${x}`)}</option>)}
                        </select>
                        <select aria-label={t('otids.f.severity')} className={sel} value={severity} onChange={(e) => setSeverity(e.target.value)}>
                            <option value="">{t('otids.f.any_severity')}</option>
                            {['warning', 'high', 'critical'].map((x) => <option key={x} value={x}>{t('otids.f.at_least', { s: t(`otids.sev.${x}`) })}</option>)}
                        </select>
                        <select aria-label={t('otids.f.kind')} className={sel} value={kind} onChange={(e) => setKind(e.target.value)}>
                            <option value="">{t('otids.f.any_kind')}</option>
                            {DETECTION_KINDS.map((x) => <option key={x} value={x}>{t(`otids.kind.${x}`)}</option>)}
                        </select>
                        <Input className="h-8 w-56" placeholder={t('otids.f.search')} aria-label={t('otids.f.search')} value={q} onChange={(e) => setQ(e.target.value)} />
                        {writer && picked.length > 0 && (
                            <div className="ml-auto flex flex-wrap gap-2">
                                <span className="self-center text-sm text-muted-foreground">{t('otids.picked', { count: picked.length })}</span>
                                <Button size="sm" variant="outline" onClick={() => bulk.mutate({ action: 'acknowledge', ids: picked })}><Check className="mr-1 size-4" aria-hidden />{t('otids.act.acknowledge')}</Button>
                                <Button size="sm" variant="outline" onClick={() => bulk.mutate({ action: 'whitelist', ids: picked })}><ShieldCheck className="mr-1 size-4" aria-hidden />{t('otids.act.whitelist')}</Button>
                                <Button size="sm" variant="outline" onClick={() => bulk.mutate({ action: 'close', ids: picked })}><X className="mr-1 size-4" aria-hidden />{t('otids.act.close')}</Button>
                            </div>
                        )}
                    </div>
                    <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                        {rows.length === 0 ? <EmptyState icon={ShieldCheck} title={t('otids.none')} description={t('otids.none_help')} /> : (
                            <div className="overflow-x-auto rounded-md border"><Table>
                                <TableHeader><TableRow>
                                    {writer && <TableHead className="w-8"><Checkbox aria-label={t('otids.pick_all')} checked={allPicked}
                                        onCheckedChange={(v) => setPicked(v ? rows.map((d) => d.id) : [])} /></TableHead>}
                                    <TableHead>{t('otids.col.severity')}</TableHead><TableHead>{t('otids.col.what')}</TableHead><TableHead>{t('otids.col.zones')}</TableHead>
                                    <TableHead>{t('otids.col.last')}</TableHead><TableHead className="text-right">{t('otids.col.count')}</TableHead><TableHead>{t('otids.col.status')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{rows.map((d) => (
                                    <TableRow key={d.id} className="cursor-pointer" onClick={() => setOpen(d)}>
                                        {writer && <TableCell onClick={(e) => e.stopPropagation()}><Checkbox aria-label={String(d.id)} checked={picked.includes(d.id)}
                                            onCheckedChange={(v) => setPicked((p) => (v ? [...p, d.id] : p.filter((x) => x !== d.id)))} /></TableCell>}
                                        <TableCell><StatusBadge tone={severityTone(d.severity)}>{t(`otids.sev.${d.severity}`)}</StatusBadge></TableCell>
                                        <TableCell className="max-w-xl text-sm">
                                            <div className="font-medium">{t(`otids.kind.${d.kind}`)}</div>
                                            <div className="text-muted-foreground">{t(`otids.det.${d.kind}`, detectionParams(d))}</div>
                                        </TableCell>
                                        <TableCell className="text-xs">{[d.src_zone_name, d.dst_zone_name].filter(Boolean).join(' → ') || '—'}</TableCell>
                                        <TableCell className="whitespace-nowrap text-xs">{fmt(d.last_seen)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{d.occurrences}</TableCell>
                                        <TableCell><StatusBadge tone={d.status === 'open' ? 'warning' : d.status === 'acknowledged' ? 'info' : 'neutral'}>{t(`otids.status.${d.status}`)}</StatusBadge></TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                        {(list.data?.total ?? 0) > rows.length && <p className="text-xs text-muted-foreground">{t('otids.more', { shown: rows.length, total: list.data?.total })}</p>}
                    </QueryState>
                </TabsContent>
                <TabsContent value="baseline"><BaselineTab org={org} writer={writer} /></TabsContent>
                <TabsContent value="coverage">
                    <p className="mb-2 text-sm text-muted-foreground">{t('otids.coverage_help')}</p>
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow><TableHead>{t('otids.col.zone')}</TableHead><TableHead className="text-right">{t('otids.col.assets')}</TableHead>
                            <TableHead className="text-right">{t('otids.col.seen')}</TableHead><TableHead>{t('otids.col.last')}</TableHead><TableHead>{t('otids.col.covered')}</TableHead></TableRow></TableHeader>
                        <TableBody>{(s?.coverage ?? []).map((c) => (
                            <TableRow key={c.zone_id}>
                                <TableCell className="text-sm">{c.zone_name}</TableCell><TableCell className="text-right tabular-nums">{c.assets}</TableCell>
                                <TableCell className="text-right tabular-nums">{c.seen}</TableCell><TableCell className="text-xs">{fmt(c.last_seen)}</TableCell>
                                <TableCell><StatusBadge tone={c.covered ? 'good' : 'neutral'}>{t(c.covered ? 'otids.covered' : 'otids.not_covered')}</StatusBadge></TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                    <div className="mt-4 flex flex-wrap gap-2">{(s?.sensors ?? []).map((x) => (
                        <StatusBadge key={x.id} tone={healthTone(x.health)}>{x.name}: {t(`otids.health.${x.health}`)}</StatusBadge>
                    ))}</div>
                </TabsContent>
            </Tabs>
            {open && <DetectionDialog org={org} d={open} writer={writer} incidents={!!s?.settings.incidents_available} onClose={() => setOpen(null)} onDone={refresh} />}
        </div>
    );
}

function DetectionDialog({ org, d, writer, incidents, onClose, onDone }: {
    org: number; d: Detection; writer: boolean; incidents: boolean; onClose: () => void; onDone: () => void;
}) {
    const { t, i18n } = useTranslation();
    const [note, setNote] = useState(d.note);
    const act = useMutation({
        mutationFn: (a: DetectionAction) => idsApi.act(org, d.id, a, note),
        onSuccess: () => { onDone(); onClose(); }, onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const incident = useMutation({
        mutationFn: () => idsApi.incident(org, d.id),
        onSuccess: () => { onDone(); showApiSuccess(t('otids.incident_opened')); }, onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    const ev = d.evidence ?? {};
    const lang = i18n.language;
    const fmt = (s: string | null) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'medium' }) : '—');
    const active = d.status === 'open' || d.status === 'acknowledged';
    const ops = Array.isArray(ev.ops) ? (ev.ops as { code: string; name: string; category: string; count: number }[]) : [];
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle className="flex items-center gap-2"><StatusBadge tone={severityTone(d.severity)}>{t(`otids.sev.${d.severity}`)}</StatusBadge>{t(`otids.kind.${d.kind}`)}</DialogTitle>
                    <DialogDescription>{t(`otids.det.${d.kind}`, detectionParams(d))}</DialogDescription>
                </DialogHeader>
                <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
                    <dt className="text-muted-foreground">{t('otids.col.from')}</dt>
                    <dd>{d.src_asset_id ? <Link className="underline" to={`/ot/assets/${d.src_asset_id}`}>{hostLabel(d.src_ip, d.src_asset_name)}</Link> : hostLabel(d.src_ip, d.src_asset_name)}
                        {d.src_zone_name && <span className="text-muted-foreground"> · {d.src_zone_name}</span>}</dd>
                    {d.dst_ip && <><dt className="text-muted-foreground">{t('otids.col.to')}</dt>
                        <dd>{d.dst_asset_id ? <Link className="underline" to={`/ot/assets/${d.dst_asset_id}`}>{hostLabel(d.dst_ip, d.dst_asset_name)}</Link> : hostLabel(d.dst_ip, d.dst_asset_name)}
                            {d.dst_zone_name && <span className="text-muted-foreground"> · {d.dst_zone_name}</span>}</dd></>}
                    {d.protocol && <><dt className="text-muted-foreground">{t('otids.col.protocol')}</dt><dd>{d.protocol} {d.port ? `${d.port}/${d.transport}` : ''}</dd></>}
                    <dt className="text-muted-foreground">{t('otids.col.when')}</dt><dd>{fmt(d.first_seen)} → {fmt(d.last_seen)} · {t('otids.times', { count: d.occurrences })}</dd>
                    <dt className="text-muted-foreground">{t('otids.col.sensor')}</dt><dd>{d.sensor_name || '—'}</dd>
                    {d.alarm_event_id && <><dt className="text-muted-foreground">{t('otids.col.alarm')}</dt><dd><Link className="underline" to="/alarms">#{d.alarm_event_id}</Link></dd></>}
                    {d.incident_id && <><dt className="text-muted-foreground">{t('otids.col.incident')}</dt><dd>#{d.incident_id}</dd></>}
                    {d.acknowledged_by && <><dt className="text-muted-foreground">{t('otids.status.acknowledged')}</dt><dd>{d.acknowledged_by}, {fmt(d.acknowledged_at)}</dd></>}
                    {d.resolved_by && <><dt className="text-muted-foreground">{t(`otids.status.${d.status}`)}</dt><dd>{d.resolved_by}, {fmt(d.resolved_at)}</dd></>}
                </dl>
                {ops.length > 0 && (
                    <div className="rounded-md border p-2 text-xs">
                        <div className="mb-1 font-medium">{t('otids.functions')}</div>
                        {ops.map((o) => <div key={o.code}>{o.name} <span className="text-muted-foreground">({o.code}, {t(`otids.cat.${o.category}`, { defaultValue: o.category })}) × {o.count}</span></div>)}
                    </div>
                )}
                {d.kind === 'cross_zone' && <p className="rounded-md bg-muted p-2 text-sm">{t('otids.cross_zone_hint')} <Link className="underline" to="/ot/zones">{t('otids.to_zones')}</Link></p>}
                <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t('otids.evidence')}</summary>
                    <pre className="mt-1 max-h-56 overflow-auto rounded bg-muted p-2">{JSON.stringify(ev, null, 2)}</pre></details>
                {writer && <Textarea placeholder={t('otids.note')} aria-label={t('otids.note')} value={note} onChange={(e) => setNote(e.target.value)} rows={2} />}
                <DialogFooter className="flex-wrap gap-2">
                    {writer && incidents && !d.incident_id && <Button variant="outline" onClick={() => incident.mutate()} disabled={incident.isPending}><Siren className="mr-1 size-4" aria-hidden />{t('otids.open_incident')}</Button>}
                    {writer && d.status === 'open' && <Button variant="outline" onClick={() => act.mutate('acknowledge')}><Check className="mr-1 size-4" aria-hidden />{t('otids.act.acknowledge')}</Button>}
                    {writer && active && d.kind !== 'sensor_offline' && <Button variant="outline" title={t('otids.act.whitelist_help')} onClick={() => act.mutate('whitelist')}><ShieldCheck className="mr-1 size-4" aria-hidden />{t('otids.act.whitelist')}</Button>}
                    {writer && active && <Button variant="outline" onClick={() => act.mutate('close')}><CircleSlash className="mr-1 size-4" aria-hidden />{t('otids.act.close')}</Button>}
                    {writer && !active && <Button variant="outline" onClick={() => act.mutate('reopen')}>{t('otids.act.reopen')}</Button>}
                    <Button onClick={onClose}>{t('common.close')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function BaselineTab({ org, writer }: { org: number; writer: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [kind, setKind] = useState('');
    const [origin, setOrigin] = useState('');
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['otids', 'baseline', org, kind, origin, q], queryFn: () => idsApi.baseline(org, { kind, origin, q, limit: 1000 }) });
    const rows = useMemo(() => list.data?.entries ?? [], [list.data]);
    const lang = i18n.language;
    return (
        <div className="space-y-3">
            <p className="text-sm text-muted-foreground">{t('otids.baseline_help')}</p>
            <div className="flex flex-wrap gap-2">
                <select aria-label={t('otids.f.kind')} className={sel} value={kind} onChange={(e) => setKind(e.target.value)}>
                    <option value="">{t('otids.f.any_kind')}</option>
                    {BASELINE_KINDS.map((x) => <option key={x} value={x}>{t(`otids.bkind.${x}`)}</option>)}
                </select>
                <select aria-label={t('otids.f.origin')} className={sel} value={origin} onChange={(e) => setOrigin(e.target.value)}>
                    <option value="">{t('otids.f.any_origin')}</option>
                    <option value="learned">{t('otids.origin.learned')}</option><option value="accepted">{t('otids.origin.accepted')}</option>
                </select>
                <Input className="h-8 w-56" placeholder={t('otids.f.search')} aria-label={t('otids.f.search')} value={q} onChange={(e) => setQ(e.target.value)} />
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                <div className="overflow-x-auto rounded-md border"><Table>
                    <TableHeader><TableRow><TableHead>{t('otids.f.kind')}</TableHead><TableHead>{t('otids.col.from')}</TableHead><TableHead>{t('otids.col.to')}</TableHead>
                        <TableHead>{t('otids.col.what')}</TableHead><TableHead>{t('otids.col.hours')}</TableHead><TableHead className="text-right">{t('otids.col.count')}</TableHead>
                        <TableHead>{t('otids.f.origin')}</TableHead><TableHead>{t('otids.col.last')}</TableHead><TableHead /></TableRow></TableHeader>
                    <TableBody>{rows.map((e) => (
                        <TableRow key={e.id}>
                            <TableCell className="text-xs">{t(`otids.bkind.${e.kind}`)}</TableCell>
                            <TableCell className="text-xs">{e.kind === 'device' ? e.key.replace(/^(mac|ip):/, '') : hostLabel(e.src_ip, e.src_name)}</TableCell>
                            <TableCell className="text-xs">{e.dst_ip === '*' ? t('otids.broadcast') : hostLabel(e.dst_ip, e.dst_name)}</TableCell>
                            <TableCell className="text-xs">{[e.protocol, e.port ? `${e.port}/${e.transport}` : '', e.name || e.code].filter(Boolean).join(' · ') || '—'}
                                {e.category && <span className="ml-1 text-muted-foreground">({t(`otids.cat.${e.category}`, { defaultValue: e.category })})</span>}</TableCell>
                            <TableCell className="text-xs">{hoursText(e.hours) || '—'}</TableCell>
                            <TableCell className="text-right tabular-nums text-xs">{e.count}</TableCell>
                            <TableCell><StatusBadge tone={e.origin === 'accepted' ? 'info' : 'neutral'} dot={false}>{t(`otids.origin.${e.origin}`)}</StatusBadge>
                                {e.note && <div className="text-xs text-muted-foreground">{e.note}</div>}</TableCell>
                            <TableCell className="whitespace-nowrap text-xs">{new Date(e.last_seen).toLocaleDateString(lang)}</TableCell>
                            <TableCell>{writer && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void (async () => {
                                if (!(await confirmAction({ title: t('otids.baseline_delete_q'), description: t('otids.baseline_delete_help'), destructive: true }))) return;
                                try { await idsApi.removeBaseline(org, e.id); void qc.invalidateQueries({ queryKey: ['otids'] }); } catch (err) { showApiError(err, t('otids.act_failed')); }
                            })()}><Trash2 className="size-4" /></Button>}</TableCell>
                        </TableRow>
                    ))}</TableBody>
                </Table></div>
                {(list.data?.total ?? 0) > rows.length && <p className="text-xs text-muted-foreground">{t('otids.more', { shown: rows.length, total: list.data?.total })}</p>}
            </QueryState>
        </div>
    );
}
