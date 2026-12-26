import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Eye, Radar, ShieldCheck } from '@/components/icons';
import { idsApi, type Detection, type DetectionAction, type IdsSummary } from '@/api/otIdsRisk';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { DataTablePagination } from '@/components/ui/data-table';
import { EmptyState } from '@/components/ui/empty-state';
import { SearchInput, Segmented, Toolbar } from '@/components/ui/filters';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { PageSkeleton, QueryState } from '@/components/ui/page-state';
import { PriorityMark } from '@/components/ui/priority-mark';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { ListDetail } from '@/components/buildings/common';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { BaselineTab } from '@/components/ot/ids/BaselineTab';
import { DetectionDetail, DetectionStatusLabel } from '@/components/ot/ids/DetectionDetail';
import { HostCell } from '@/components/ot/ids/HostCell';
import { usePagination } from '@/hooks/useDataTable';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
import { DETECTION_KINDS, healthTone, protocolLabel } from '@/lib/otIdsRisk';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';

const STATUSES = ['active', 'open', 'acknowledged', 'whitelisted', 'closed', 'all'];
const none = <span className="text-muted-foreground">–</span>;

/** Nothing was ever registered nor seen: the page is only how to begin. */
const neverUsed = (s: IdsSummary) => s.sensors.length === 0 && s.open === 0 && s.hosts === 0 && Object.values(s.baseline ?? {}).every((n) => !n);

/**
 * Sicurezza OT › Rilevamenti di rete: what the passive sensors saw depart
 * from the expected behaviour — new devices, new conversations and
 * protocols, commands that change a device from an unexpected source,
 * flows between zones the conduits do not allow, scans — each to be judged;
 * apart, the expected behaviour itself, the sensors and the zones they see.
 */
export default function OtIdsPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const summary = useQuery({ queryKey: ['otids', 'summary', org], queryFn: () => idsApi.summary(org as number), enabled: !!org, refetchInterval: 30_000 });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['otids'] });
    const endLearning = useMutation({
        mutationFn: () => idsApi.learn(org as number, { days: 0 }),
        onSuccess: refresh, onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const s = summary.data?.summary;
    const on = (s?.sensors ?? []).filter((x) => x.enabled);
    const online = on.filter((x) => x.health === 'online').length;
    const critical = (s?.by_severity.critical ?? 0) + (s?.by_severity.high ?? 0);
    const askEndLearning = async () => {
        if (await confirmAction({ title: t('otids.end_learning_q'), description: t('otids.end_learning_help'), confirmLabel: t('otids.end_learning') })) endLearning.mutate();
    };
    return (
        <div className="space-y-6">
            <PageHeader title={t('otids.title')} description={t('otids.help')} secondaryActions={<>
                <OrgPicker />
                <Button variant="outline" asChild><Link to="/settings/modules/ot-ids">{t('otids.sensors')}</Link></Button>
            </>} />
            {summary.isLoading ? <PageSkeleton /> : s && neverUsed(s) ? (
                <div className="rounded-lg border bg-card">
                    <EmptyState icon={Radar} title={t('otids.no_sensor')} description={t('otids.no_sensor_help')}
                        action={writer ? <Button asChild><Link to="/settings/modules/ot-ids">{t('otids.add_sensor')}</Link></Button> : undefined} />
                </div>
            ) : (
                <>
                    {s?.settings.learning && (
                        <Alert variant="info">
                            <Eye aria-hidden />
                            <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
                                <div className="min-w-0 max-w-[80ch] flex-1 basis-80">
                                    <p className="font-semibold">{t('otids.learning_until', { date: fmtWhen(s.settings.learning_until) })}</p>
                                    <p className="text-muted-foreground">{t('otids.learning_help')}</p>
                                </div>
                                {writer && <Button variant="outline" disabled={endLearning.isPending} onClick={() => void askEndLearning()}>{t('otids.end_learning')}</Button>}
                            </div>
                        </Alert>
                    )}
                    <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('otids.kpi.open')} value={s?.open ?? '–'} />
                        <KpiTile label={t('otids.kpi.critical')} value={s ? critical : '–'} tone={critical ? 'critical' : undefined} />
                        <KpiTile label={t('otids.kpi.sensors')} value={s ? online : '–'} unit={s ? t('otids.kpi.of', { n: on.length }) : undefined} tone={on.length > online ? 'warning' : undefined} />
                        <KpiTile label={t('otids.kpi.hosts')} value={s?.hosts ?? '–'} help={t('otids.kpi.hosts_help')} />
                    </KpiGrid>
                    <Tabs defaultValue="detections">
                        <TabsList>
                            <TabsTrigger value="detections">{t('otids.tab.detections')}</TabsTrigger>
                            <TabsTrigger value="baseline">{t('otids.tab.baseline')}</TabsTrigger>
                            <TabsTrigger value="coverage">{t('otids.tab.coverage')}</TabsTrigger>
                        </TabsList>
                        <TabsContent value="detections"><DetectionsTab key={org} org={org} writer={writer} incidents={!!s?.settings.incidents_available} onChanged={refresh} /></TabsContent>
                        <TabsContent value="baseline"><BaselineTab org={org} writer={writer} /></TabsContent>
                        <TabsContent value="coverage" className="space-y-6">
                            <QueryState isLoading={false} error={s ? undefined : summary.error} onRetry={() => void summary.refetch()}>{s && <SensorsTab s={s} writer={writer} />}</QueryState>
                        </TabsContent>
                    </Tabs>
                </>
            )}
        </div>
    );
}

const isActive = (d: Detection) => d.status === 'open' || d.status === 'acknowledged';

/** The one fact that tells two findings of the same kind apart. */
function useFact() {
    const { t } = useTranslation();
    return (d: Detection): string => {
        const ev = d.evidence ?? {};
        const proto = protocolLabel(d.protocol);
        const flow = [proto, d.port ? t('otids.port', { port: d.port, transport: d.transport.toUpperCase() }) : ''].filter(Boolean).join(', ');
        switch (d.kind) {
            case 'dangerous_op': return [String(ev.function ?? d.code ?? ''), proto].filter(Boolean).join(', ');
            case 'off_hours': return t('otids.fact.hour', { hour: Number(ev.hour ?? 0) });
            case 'scan': return Number(ev.unanswered ?? 0) > 0 ? t('otids.fact.unanswered', { count: Number(ev.unanswered) }) : t('otids.fact.hosts', { count: Number(ev.new_hosts_on_port ?? 0) });
            case 'ip_conflict': return t('otids.fact.macs', { count: Array.isArray(ev.macs) ? ev.macs.length : 2 });
            case 'new_device': return [ev.hostname, ev.mac].filter(Boolean).map(String).join(', ');
            case 'sensor_offline': return '';
        }
        return flow;
    };
}

function DetectionsTab({ org, writer, incidents, onChanged }: { org: number; writer: boolean; incidents: boolean; onChanged: () => void }) {
    const { t } = useTranslation();
    const fact = useFact();
    const [status, setStatus] = useState('active');
    const [severity, setSeverity] = useState('');
    const [kind, setKind] = useState('');
    const [q, setQ] = useState('');
    const [picked, setPicked] = useState<number[]>([]);
    const [open, setOpen] = useState<number | null>(null);
    const list = useQuery({ queryKey: ['otids', 'det', org, status, severity, kind, q], refetchInterval: 30_000,
        queryFn: () => idsApi.detections(org, { status: status === 'all' ? '' : status, severity, kind, q, limit: 500 }), placeholderData: (prev) => prev });
    const rows = useMemo(() => list.data?.detections ?? [], [list.data]);
    const page = usePagination(rows, 25);
    const bulk = useMutation({
        mutationFn: ({ action, ids }: { action: DetectionAction; ids: number[] }) => idsApi.bulk(org, ids, action),
        onSuccess: (r) => { setPicked([]); onChanged(); showApiSuccess(t('otids.done', { count: r.done })); },
        onError: (e) => showApiError(e, t('otids.act_failed')),
    });
    // What a filter hid is not acted on.
    const chosen = rows.filter((d) => picked.includes(d.id)).map((d) => d.id);
    const allPicked = page.visible.length > 0 && page.visible.every((d) => chosen.includes(d.id));
    const found = rows.find((d) => d.id === open);
    const shown = found ?? page.visible[0];
    const filtered = status !== 'active' || !!severity || !!kind || !!q;
    const pickStatus = (v: string) => { setStatus(v); setPicked([]); };
    const toggle = (id: number, on: boolean) => setPicked((p) => (on ? [...p, id] : p.filter((x) => x !== id)));
    const clear = () => { setStatus('active'); setSeverity(''); setKind(''); setQ(''); };
    return (
        <div className="space-y-4">
            <Toolbar className={cn(found && 'max-xl:hidden')}>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('otids.f.search')} />
                <Segmented className="max-sm:hidden" value={status} onValueChange={pickStatus} label={t('otids.f.status')}
                    options={STATUSES.map((x) => ({ value: x, label: t(`otids.many.${x}`) }))} />
                <NativeSelect className="sm:hidden" aria-label={t('otids.f.status')} value={status} onChange={(e) => pickStatus(e.target.value)}>
                    {STATUSES.map((x) => <option key={x} value={x}>{t(`otids.many.${x}`)}</option>)}
                </NativeSelect>
                <NativeSelect aria-label={t('otids.f.severity')} value={severity} onChange={(e) => setSeverity(e.target.value)}>
                    <option value="">{t('otids.f.any_severity')}</option>
                    <option value="warning">{t('otids.f.from_warning')}</option><option value="high">{t('otids.f.from_high')}</option><option value="critical">{t('otids.f.from_critical')}</option>
                </NativeSelect>
                <NativeSelect aria-label={t('otids.f.kind')} value={kind} onChange={(e) => setKind(e.target.value)}>
                    <option value="">{t('otids.f.any_kind')}</option>
                    {DETECTION_KINDS.map((x) => <option key={x} value={x}>{t(`otids.kind.${x}`)}</option>)}
                </NativeSelect>
            </Toolbar>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                {!shown ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={ShieldCheck} title={t(filtered ? 'empty.no_match' : 'otids.none')} description={filtered ? undefined : t('otids.none_help')}
                            action={filtered ? <Button variant="outline" onClick={clear}>{t('tagsPage.clear_filters')}</Button> : undefined} />
                    </div>
                ) : (
                    <ListDetail className="xl:grid-cols-[minmax(0,1fr)_25rem]" picked={found ? found.id : null} onBack={() => setOpen(null)} backLabel={t('otids.all')} list={(
                        <div className="space-y-2">
                            {writer && chosen.length > 0 && (
                                <div className="flex flex-wrap items-center gap-2 rounded-lg border border-primary/40 bg-primary/8 px-4 py-2 text-sm" role="group" aria-label={t('otids.picked', { count: chosen.length })}>
                                    <span className="mr-auto font-medium">{t('otids.picked', { count: chosen.length })}</span>
                                    <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ action: 'acknowledge', ids: chosen })}>{t('otids.act.acknowledge')}</Button>
                                    <Button size="sm" variant="outline" disabled={bulk.isPending} title={t('otids.act.whitelist_help')} onClick={() => bulk.mutate({ action: 'whitelist', ids: chosen })}>{t('otids.act.whitelist')}</Button>
                                    <Button size="sm" variant="outline" disabled={bulk.isPending} onClick={() => bulk.mutate({ action: 'close', ids: chosen })}>{t('otids.act.close')}</Button>
                                </div>
                            )}
                            <ul className="divide-y rounded-lg border bg-card sm:hidden">{page.visible.map((d) => {
                                const name = (ip: string, asset: string) => asset || ip;
                                return (
                                    <li key={d.id} className={cn('flex items-start pr-3', chosen.includes(d.id) && 'bg-primary/8')}>
                                        {writer ? <label className="grid size-12 shrink-0 place-items-center"><Checkbox className="size-5" checked={chosen.includes(d.id)} onCheckedChange={(v) => toggle(d.id, !!v)}
                                            aria-label={t('otids.pick_one', { name: t(`otids.kind.${d.kind}`) })} /></label> : <span className="w-3" />}
                                        <button type="button" className="min-w-0 flex-1 py-3 text-left" onClick={() => setOpen(d.id)}>
                                            <span className="flex items-center gap-2">
                                                <PriorityMark level={severityPriority(d.severity)} active={isActive(d)} label={t(`otids.sev.${d.severity}`)} className="size-[1.125rem]" />
                                                <span className="min-w-0 flex-1 font-medium">{t(`otids.kind.${d.kind}`)}</span>
                                                <span className="text-xs text-muted-foreground">{fmtWhen(d.last_seen)}</span>
                                            </span>
                                            <span className="mt-1 block text-sm">{d.kind === 'sensor_offline' ? d.sensor_name
                                                : d.dst_ip ? t('otids.from_to', { from: name(d.src_ip, d.src_asset_name), to: name(d.dst_ip, d.dst_asset_name) }) : name(d.src_ip, d.src_asset_name)}</span>
                                            <span className="mt-0.5 flex items-center justify-between gap-3 text-xs text-muted-foreground"><span className="min-w-0 break-words">{fact(d)}</span><DetectionStatusLabel status={d.status} /></span>
                                        </button>
                                    </li>
                                );
                            })}</ul>
                            <div className="overflow-hidden rounded-lg border bg-card max-sm:hidden"><Table>
                                <TableHeader><TableRow>
                                    {writer && <TableHead className="w-8"><Checkbox aria-label={t('otids.pick_all')} checked={allPicked}
                                        onCheckedChange={(v) => setPicked((p) => { const here = page.visible.map((d) => d.id); return v ? [...new Set([...p, ...here])] : p.filter((x) => !here.includes(x)); })} /></TableHead>}
                                    <TableHead>{t('otids.col.finding')}</TableHead><TableHead>{t('otids.col.from')}</TableHead><TableHead>{t('otids.col.to')}</TableHead>
                                    <TableHead>{t('otids.last_time')}</TableHead><TableHead>{t('otids.col.status')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{page.visible.map((d) => {
                                    const extra = fact(d);
                                    return (
                                        <TableRow key={d.id} className={cn('cursor-pointer', d.id === shown.id && 'xl:bg-primary/8 xl:hover:bg-primary/8')} onClick={() => setOpen(d.id)}>
                                            {writer && <TableCell onClick={(e) => e.stopPropagation()}><Checkbox aria-label={t('otids.pick_one', { name: t(`otids.kind.${d.kind}`) })} checked={chosen.includes(d.id)}
                                                onCheckedChange={(v) => toggle(d.id, !!v)} /></TableCell>}
                                            <TableCell>
                                                <div className="flex min-w-0 items-start gap-2.5 text-left">
                                                    <PriorityMark level={severityPriority(d.severity)} active={isActive(d)} label={t(`otids.sev.${d.severity}`)} className="mt-0.5 size-[1.125rem]" />
                                                    <div className="min-w-0">
                                                        <button type="button" className="text-left font-medium hover:underline">{t(`otids.kind.${d.kind}`)}</button>
                                                        {extra && <span className="block text-xs text-muted-foreground">{extra}</span>}
                                                    </div>
                                                </div>
                                            </TableCell>
                                            <TableCell>{d.kind === 'sensor_offline' ? d.sensor_name : <HostCell ip={d.src_ip} name={d.src_asset_name} />}</TableCell>
                                            <TableCell><HostCell ip={d.dst_ip} name={d.dst_asset_name} /></TableCell>
                                            <TableCell className="whitespace-nowrap"><div>{fmtWhen(d.last_seen)}{d.occurrences > 1 && <span className="block text-xs text-muted-foreground">{t('otids.times', { count: d.occurrences })}</span>}</div></TableCell>
                                            <TableCell><DetectionStatusLabel status={d.status} /></TableCell>
                                        </TableRow>
                                    );
                                })}</TableBody>
                            </Table></div>
                            <DataTablePagination {...page} />
                            {(list.data?.total ?? 0) > rows.length && <p className="text-xs text-muted-foreground">{t('otids.more', { shown: rows.length, total: list.data?.total })}</p>}
                        </div>
                    )}>
                        <div className="rounded-lg border bg-card"><DetectionDetail key={shown.id} org={org} d={shown} writer={writer} incidents={incidents} onDone={onChanged} /></div>
                    </ListDetail>
                )}
            </QueryState>
        </div>
    );
}

function SensorsTab({ s, writer }: { s: IdsSummary; writer: boolean }) {
    const { t } = useTranslation();
    const learned = s.settings.learning ? t('otids.learning_until', { date: fmtWhen(s.settings.learning_until) })
        : s.settings.learning_until ? t('otids.set.learned_until', { date: fmtWhen(s.settings.learning_until) }) : t('otids.set.not_learning');
    return (
        <>
            <Section title={t('otids.set.sensors')} description={learned}>
                {s.sensors.length === 0 ? (
                    <div className="rounded-lg border bg-card"><EmptyState icon={Radar} title={t('otids.no_sensor')} description={t('otids.no_sensor_help')}
                        action={writer ? <Button variant="outline" asChild><Link to="/settings/modules/ot-ids">{t('otids.add_sensor')}</Link></Button> : undefined} /></div>
                ) : (
                    <div className="overflow-hidden rounded-lg border bg-card"><Table>
                        <TableHeader><TableRow><TableHead>{t('otids.set.name')}</TableHead><TableHead>{t('otids.set.zone')}</TableHead><TableHead>{t('otids.set.last')}</TableHead><TableHead>{t('otids.set.health')}</TableHead></TableRow></TableHeader>
                        <TableBody>{s.sensors.map((x) => (
                            <TableRow key={x.id}>
                                <TableCell className="font-medium">{x.name}</TableCell>
                                <TableCell>{x.zone_name || none}</TableCell>
                                <TableCell>{x.last_seen_at ? fmtWhen(x.last_seen_at) : none}</TableCell>
                                <TableCell><StatusBadge tone={healthTone(x.health)}>{t(`otids.health.${x.health}`)}</StatusBadge></TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </Section>
            <Section title={t('otids.coverage')} description={t('otids.coverage_help')}>
                {s.coverage.length === 0 ? (
                    <div className="rounded-lg border bg-card"><EmptyState icon={Radar} title={t('otids.no_zones')} description={t('otids.no_zones_help')}
                        action={<Button variant="outline" asChild><Link to="/ot/zones">{t('otids.to_zones')}</Link></Button>} /></div>
                ) : (
                    <div className="overflow-hidden rounded-lg border bg-card"><Table>
                        <TableHeader><TableRow><TableHead>{t('otids.col.zone')}</TableHead><TableHead className="text-right">{t('otids.col.assets')}</TableHead>
                            <TableHead className="text-right">{t('otids.col.seen')}</TableHead><TableHead>{t('otids.col.last_traffic')}</TableHead><TableHead>{t('otids.col.covered')}</TableHead></TableRow></TableHeader>
                        <TableBody>{s.coverage.map((c) => (
                            <TableRow key={c.zone_id}>
                                <TableCell className="font-medium">{c.zone_name}</TableCell>
                                <TableCell className="text-right">{c.assets}</TableCell>
                                <TableCell className="text-right">{c.seen}</TableCell>
                                <TableCell>{c.last_seen ? fmtWhen(c.last_seen) : none}</TableCell>
                                <TableCell><StatusBadge tone={c.covered ? 'good' : 'neutral'}>{t(c.covered ? 'otids.covered' : 'otids.not_covered')}</StatusBadge></TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </Section>
        </>
    );
}
