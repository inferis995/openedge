import { useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, ChevronLeft, Layers, Plus } from '@/components/icons';
import { otApi, type Finding, type Layout } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { OrgPicker } from '@/components/assessment/common';
import { ExposureBadge, KevBadge, ReportButton } from '@/components/ot/common';
import { useSlReached } from '@/components/ot/useSlReached';
import { ZoneDiagram, type Selection } from '@/components/ot/ZoneDiagram';
import { ConduitDialog, ZoneDialog } from '@/components/ot/ZoneForms';
import { ConduitDirection, ConduitFacts, SlText, UnzonedAssets, ZoneFacts, ZoneList, ZonesToFix } from '@/components/ot/ZonePanels';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
import { rulesText } from '@/lib/otAssets';
import { cn } from '@/lib/utils';

const none = <span className="text-muted-foreground">–</span>;

function FindingsTable({ rows }: { rows: Finding[] }) {
    const { t, i18n } = useTranslation();
    const end = (id: number | null, name: string, ip: string, zone: string) => (
        <div className="min-w-0">
            {id ? <Link className="font-medium hover:underline" to={`/ot/assets/${id}`}>{name}</Link> : <span className="font-mono text-xs">{ip}</span>}
            <span className="block text-xs text-muted-foreground">{zone}</span>
        </div>
    );
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('ota.finding.kind')}</TableHead><TableHead>{t('ota.flow.from')}</TableHead><TableHead>{t('ota.flow.to')}</TableHead><TableHead>{t('ota.flow.service')}</TableHead>
                    <TableHead className="text-right sm:max-lg:hidden">{t('ota.flow.connections')}</TableHead><TableHead>{t('ota.last_seen')}</TableHead>
                </TableRow></TableHeader>
                <TableBody>{rows.map((f) => (
                    <TableRow key={f.flow_id}>
                        <TableCell>
                            <div><span className="font-medium">{t(`ota.finding.${f.kind}`)}</span>{f.conduit && <span className="block text-xs text-muted-foreground">{f.conduit}</span>}</div>
                        </TableCell>
                        <TableCell>{end(f.src_asset_id, f.src_name, f.src_ip, f.src_zone)}</TableCell>
                        <TableCell>{end(f.dst_asset_id, f.dst_name, f.dst_ip, f.dst_zone)}</TableCell>
                        <TableCell><div>{f.service || none} <span className="text-muted-foreground">{f.port}/{f.transport}</span></div></TableCell>
                        <TableCell className="text-right sm:max-lg:hidden">{f.connections.toLocaleString(i18n.language)}</TableCell>
                        <TableCell className="whitespace-nowrap">{fmtWhen(f.last_seen)}</TableCell>
                    </TableRow>
                ))}</TableBody>
            </Table>
        </div>
    );
}

/**
 * Zones and conduits (IEC 62443-3-2): the drawing to arrange them and put
 * the assets in their zones, the conduits with what they let through, the
 * flows of the imported Zeek logs that break them, the link to the
 * assessments' zones.
 */
export default function OtZonesPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const [sel, setSel] = useState<Selection>({});
    const [form, setForm] = useState<'' | 'zone' | 'conduit' | 'new-zone' | 'new-conduit'>('');
    const top = useRef<HTMLDivElement>(null);
    const d = useQuery({ queryKey: ['ota', 'diagram', org], queryFn: () => otApi.diagram(org as number), enabled: !!org });
    const findings = useQuery({ queryKey: ['ota', 'findings', org], queryFn: () => otApi.findings(org as number), enabled: !!org });
    const azs = useQuery({ queryKey: ['ota', 'assessment-zones', org], queryFn: () => otApi.assessmentZones(org as number), enabled: !!org && !!sel.zone });
    const { reached, loading: slLoading } = useSlReached(org ?? 0, d.data?.zones ?? []);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const move = useMutation({
        mutationFn: ({ asset, zone }: { asset: number; zone: number }) => otApi.moveAssets(org as number, [asset], zone),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.zone.move_failed')),
    });
    const layout = useMutation({
        mutationFn: (boxes: Record<number, Layout>) => otApi.saveLayout(org as number, Object.fromEntries(Object.entries(boxes).map(([k, v]) => [k, v]))),
        onError: (e) => showApiError(e, t('ota.zone.layout_failed')),
    });
    const linkZone = useMutation({
        mutationFn: ({ az, unlink }: { az: number; unlink: boolean }) => otApi.link(org as number, sel.zone as number, az, unlink),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.zone.link_failed')),
    });
    const sync = useMutation({
        mutationFn: ({ az, dir }: { az: number; dir: 'to_assessment' | 'from_assessment' }) => otApi.syncSL(org as number, sel.zone as number, az, dir),
        onSuccess: () => { refresh(); showApiSuccess(t('ota.zone.sl_synced')); },
        onError: (e) => showApiError(e, t('ota.zone.link_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const zones = d.data?.zones ?? [];
    const conduits = d.data?.conduits ?? [];
    const zone = zones.find((z) => z.id === sel.zone) ?? null;
    const conduit = conduits.find((c) => c.id === sel.conduit) ?? null;
    const picked = !!zone || !!conduit;
    const remove = async (what: 'zone' | 'conduit', id: number, name: string) => {
        if (!(await confirmAction({ title: t(`ota.${what}.delete_q`, { name }), description: t(`ota.${what}.delete_help`), destructive: true }))) return;
        try {
            if (what === 'zone') await otApi.removeZone(org, id);
            else await otApi.removeConduit(org, id);
            setSel({});
            refresh();
        } catch (e) { showApiError(e, t('ota.zone.save_failed')); }
    };
    const fromTable = (s: Selection) => {
        setSel(s);
        top.current?.scrollIntoView?.({ block: 'start', behavior: 'smooth' });
    };
    const onMoveAsset = (asset: number, z: number) => move.mutate({ asset, zone: z });
    return (
        <div className="space-y-6">
            <PageHeader title={t('ota.zone.title')} description={t('ota.zone.help')} secondaryActions={<>
                <OrgPicker />
                {zones.length > 0 && <ReportButton org={org} />}
                {writer && zones.length > 1 && <Button variant="outline" onClick={() => setForm('new-conduit')}><Plus className="size-4" aria-hidden />{t('ota.conduit.new')}</Button>}
            </>} actions={writer && zones.length > 0 ? <Button onClick={() => setForm('new-zone')}><Plus className="size-4" aria-hidden />{t('ota.zone.new')}</Button> : undefined} />
            <QueryState isLoading={d.isLoading} error={d.data ? undefined : d.error} onRetry={() => void d.refetch()} skeleton="cards">
                {zones.length === 0 || !d.data ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={Layers} title={t('ota.zone.empty')} description={t('ota.zone.empty_help')}
                            action={writer ? <Button onClick={() => setForm('new-zone')}><Plus className="size-4" aria-hidden />{t('ota.zone.new')}</Button> : undefined} />
                    </div>
                ) : (
                    <>
                        <div ref={top} className={cn('scroll-mt-20 md:hidden', picked && 'hidden')}><ZoneList diagram={d.data} reached={reached} onSelect={setSel} /></div>
                        <div className="scroll-mt-20 overflow-hidden rounded-lg border bg-card md:grid md:grid-cols-[minmax(0,1fr)] xl:grid-cols-[minmax(0,1fr)_21rem]">
                            <div className="min-w-0 max-md:hidden">
                                <ZoneDiagram diagram={d.data} writer={writer} selected={sel} reached={reached} onSelect={setSel} onMoveAsset={onMoveAsset} onSaveLayout={(b) => layout.mutate(b)} />
                            </div>
                            <aside className="border-border max-xl:md:border-t xl:border-l">
                                {picked && <Button variant="ghost" className="m-2 mb-0 gap-1 px-2 md:hidden" onClick={() => setSel({})}><ChevronLeft size={16} aria-hidden />{t('ota.zone.all')}</Button>}
                                {zone && <ZoneFacts zone={zone} conduits={conduits} reached={reached[zone.id]} writer={writer}
                                    free={(azs.data ?? []).filter((x) => x.zone_ref == null && x.status !== 'frozen')}
                                    onSelect={setSel} onEdit={() => setForm('zone')} onDelete={() => void remove('zone', zone.id, zone.name)}
                                    onLink={(az, unlink) => linkZone.mutate({ az, unlink })} onSync={(az, dir) => sync.mutate({ az, dir })} />}
                                {conduit && <ConduitFacts conduit={conduit} writer={writer} onSelect={setSel} onEdit={() => setForm('conduit')}
                                    onDelete={() => void remove('conduit', conduit.id, conduit.name || `${conduit.zone_a_name}, ${conduit.zone_b_name}`)} />}
                                {!picked && <>
                                    <ZonesToFix diagram={d.data} reached={reached} loading={slLoading} flows={findings.data?.length ?? 0} />
                                    <UnzonedAssets diagram={d.data} writer={writer} onMoveAsset={onMoveAsset} />
                                </>}
                            </aside>
                        </div>
                        <Tabs defaultValue="findings">
                            <TabsList>
                                <TabsTrigger value="findings">{t('ota.finding.title')} ({findings.data?.length ?? 0})</TabsTrigger>
                                <TabsTrigger value="zones" className="max-md:hidden">{t('ota.zone.list')} ({zones.length})</TabsTrigger>
                                <TabsTrigger value="conduits">{t('ota.conduit.list')} ({conduits.length})</TabsTrigger>
                            </TabsList>
                            <TabsContent value="findings" className="space-y-3">
                                <p className="text-sm text-muted-foreground">{t('ota.finding.help')}</p>
                                {findings.error && !findings.data ? <ErrorState error={findings.error} onRetry={() => void findings.refetch()} />
                                    : (findings.data ?? []).length === 0 ? (
                                        <div className="rounded-lg border bg-card"><EmptyState icon={CheckCircle2} title={t('ota.finding.none')} description={t('ota.finding.none_help')} /></div>
                                    ) : <FindingsTable rows={findings.data ?? []} />}
                            </TabsContent>
                            <TabsContent value="zones">
                                <div className="overflow-hidden rounded-lg border bg-card"><Table>
                                    <TableHeader><TableRow><TableHead>{t('ota.zone.name')}</TableHead><TableHead>{t('ota.sl.column')}</TableHead><TableHead className="text-right">{t('ota.kpi.assets')}</TableHead>
                                        <TableHead className="text-right">{t('ota.vulns')}</TableHead><TableHead>{t('ota.vuln.max_exposure')}</TableHead><TableHead className="text-right">{t('ota.finding.title')}</TableHead>
                                        <TableHead>{t('ota.zone.assessments')}</TableHead></TableRow></TableHeader>
                                    <TableBody>{zones.map((z) => (
                                        <TableRow key={z.id} className={cn('cursor-pointer', sel.zone === z.id && 'bg-primary/8 hover:bg-primary/8')} onClick={() => fromTable({ zone: z.id })}>
                                            <TableCell><div><button type="button" className="text-left font-medium hover:underline">{z.name}</button><span className="block text-xs text-muted-foreground">{z.description}</span></div></TableCell>
                                            <TableCell className="whitespace-nowrap"><SlText target={z.sl_target} reached={reached[z.id]} /></TableCell>
                                            <TableCell className="text-right">{z.assets}</TableCell>
                                            <TableCell className="text-right"><span className="inline-flex items-center gap-2">{z.kev > 0 && <KevBadge />}{z.vulnerabilities}</span></TableCell>
                                            <TableCell><ExposureBadge value={z.max_exposure} /></TableCell>
                                            <TableCell className={cn('text-right', z.findings > 0 && 'font-medium text-status-critical')}>{z.findings}</TableCell>
                                            <TableCell>{z.assessments.map((l) => l.assessment_number).join(', ') || none}</TableCell>
                                        </TableRow>
                                    ))}</TableBody>
                                </Table></div>
                            </TabsContent>
                            <TabsContent value="conduits">
                                {conduits.length === 0 ? (
                                    <div className="rounded-lg border bg-card"><EmptyState icon={Layers} title={t('ota.conduit.empty')} description={t('ota.conduit.empty_help')}
                                        action={writer && zones.length > 1 ? <Button variant="outline" onClick={() => setForm('new-conduit')}>{t('ota.conduit.new')}</Button> : undefined} /></div>
                                ) : (
                                    <div className="overflow-hidden rounded-lg border bg-card"><Table>
                                        <TableHeader><TableRow><TableHead>{t('ota.conduit.zones')}</TableHead><TableHead>{t('ota.conduit.name')}</TableHead><TableHead>{t('ota.conduit.direction')}</TableHead>
                                            <TableHead>{t('ota.conduit.rules')}</TableHead><TableHead>{t('ota.conduit.enforced_by')}</TableHead><TableHead className="text-right">{t('ota.finding.title')}</TableHead></TableRow></TableHeader>
                                        <TableBody>{conduits.map((c) => (
                                            <TableRow key={c.id} className={cn('cursor-pointer', sel.conduit === c.id && 'bg-primary/8 hover:bg-primary/8')} onClick={() => fromTable({ conduit: c.id })}>
                                                <TableCell><button type="button" className="text-left font-medium hover:underline max-sm:text-right">{c.zone_a_name}, {c.zone_b_name}</button></TableCell>
                                                <TableCell className={cn(!c.name && 'max-sm:hidden!')}>{c.name || none}</TableCell>
                                                <TableCell><ConduitDirection conduit={c} /></TableCell>
                                                <TableCell>{rulesText(c.rules, t('ota.any'))}</TableCell>
                                                <TableCell className={cn(!c.enforced_by_name && 'max-sm:hidden!')}>{c.enforced_by_name || none}</TableCell>
                                                <TableCell className={cn('text-right', c.findings > 0 && 'font-medium text-status-critical')}>{c.findings}</TableCell>
                                            </TableRow>
                                        ))}</TableBody>
                                    </Table></div>
                                )}
                            </TabsContent>
                        </Tabs>
                    </>
                )}
            </QueryState>
            {(form === 'new-zone' || (form === 'zone' && zone)) && <ZoneDialog org={org} zone={form === 'zone' ? zone : null} onClose={() => setForm('')} />}
            {(form === 'new-conduit' || (form === 'conduit' && conduit)) && (
                <ConduitDialog org={org} conduit={form === 'conduit' ? conduit : null} zones={zones} assets={d.data?.assets ?? []} onClose={() => setForm('')} />
            )}
        </div>
    );
}
