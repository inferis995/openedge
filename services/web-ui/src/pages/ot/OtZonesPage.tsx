import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ArrowLeftRight, Layers, Link2, Plus, Trash2, Unlink } from '@/components/icons';
import { otApi, type Conduit, type Direction, type Layout, type Rule, type Zone } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { OrgPicker } from '@/components/assessment/common';
import { ExposureBadge, ReportButton } from '@/components/ot/common';
import { ZoneDiagram } from '@/components/ot/ZoneDiagram';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { parseRule, ruleText, rulesText } from '@/lib/otAssets';
import { NativeSelect } from '@/components/ui/native-select';

function ZoneEditor({ org, zone, writer, onDone }: { org: number; zone: Zone | null; writer: boolean; onDone: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState(zone?.name ?? '');
    const [sl, setSl] = useState(zone?.sl_target ?? 2);
    const [desc, setDesc] = useState(zone?.description ?? '');
    const azs = useQuery({ queryKey: ['ota', 'assessment-zones', org], queryFn: () => otApi.assessmentZones(org), enabled: !!zone });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const save = useMutation({
        mutationFn: () => otApi.saveZone(org, zone?.id ?? null, { name, sl_target: sl, description: desc }),
        onSuccess: () => { refresh(); showApiSuccess(t('common.saved')); if (!zone) onDone(); },
        onError: (e) => showApiError(e, t('ota.zone.save_failed')),
    });
    const linkZone = useMutation({
        mutationFn: ({ az, unlink }: { az: number; unlink: boolean }) => otApi.link(org, (zone as Zone).id, az, unlink),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.zone.link_failed')),
    });
    const sync = useMutation({
        mutationFn: ({ az, dir }: { az: number; dir: 'to_assessment' | 'from_assessment' }) => otApi.syncSL(org, (zone as Zone).id, az, dir),
        onSuccess: (z) => { setSl(z.sl_target); refresh(); showApiSuccess(t('ota.zone.sl_synced')); },
        onError: (e) => showApiError(e, t('ota.zone.link_failed')),
    });
    const free = (azs.data ?? []).filter((x) => x.zone_ref == null && x.status !== 'frozen');
    return (
        <div className="space-y-3">
            <div className="grid gap-1"><Label htmlFor="otz-n">{t('ota.zone.name')}</Label><Input id="otz-n" value={name} disabled={!writer} onChange={(e) => setName(e.target.value)} /></div>
            <div className="grid gap-1"><Label htmlFor="otz-s">SL-T</Label>
                <NativeSelect id="otz-s" className="w-full" value={sl} disabled={!writer} onChange={(e) => setSl(Number(e.target.value))}>
                    {[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s} · {t(`ota.zone.sl.${s}`)}</option>)}
                </NativeSelect></div>
            <div className="grid gap-1"><Label htmlFor="otz-d">{t('ota.zone.description')}</Label><Textarea id="otz-d" rows={2} value={desc} disabled={!writer} onChange={(e) => setDesc(e.target.value)} /></div>
            {writer && <Button size="sm" onClick={() => save.mutate()} disabled={!name.trim() || save.isPending}>{zone ? t('common.save') : t('common.create')}</Button>}
            {zone && (
                <div className="space-y-2 border-t pt-3">
                    <div className="flex items-center justify-between"><h3 className="text-sm font-semibold">{t('ota.zone.assessments')}</h3>
                        <ExposureBadge value={zone.max_exposure} /></div>
                    <p className="text-xs text-muted-foreground">{t('ota.zone.assessments_help')}</p>
                    {zone.assessments.length === 0 && <p className="text-xs text-muted-foreground">{t('ota.zone.no_assessment')}</p>}
                    <ul className="space-y-2">{zone.assessments.map((l) => (
                        <li key={l.zone_id} className="rounded-md border p-2 text-sm">
                            <Link className="font-medium hover:underline" to={`/assessments/${l.assessment_id}`}>{l.assessment_number}</Link> · {l.zone_name}
                            <span className="ml-1 text-xs text-muted-foreground">SL-T {l.sl_target}{l.status === 'frozen' ? ` · ${t('ota.zone.frozen')}` : ''}</span>
                            {l.sl_target !== zone.sl_target && <StatusBadge tone="warning" className="ml-2">{t('ota.zone.sl_differs')}</StatusBadge>}
                            {writer && l.status !== 'frozen' && (
                                <div className="mt-1 flex flex-wrap gap-1">
                                    <Button size="sm" variant="outline" onClick={() => sync.mutate({ az: l.zone_id, dir: 'to_assessment' })} title={t('ota.zone.to_assessment_help')}>
                                        <ArrowLeftRight className="mr-1 size-4" aria-hidden />{t('ota.zone.to_assessment', { sl: zone.sl_target })}</Button>
                                    <Button size="sm" variant="outline" onClick={() => sync.mutate({ az: l.zone_id, dir: 'from_assessment' })}>
                                        {t('ota.zone.from_assessment', { sl: l.sl_target })}</Button>
                                    <Button size="sm" variant="ghost" onClick={() => linkZone.mutate({ az: l.zone_id, unlink: true })}><Unlink className="mr-1 size-4" aria-hidden />{t('ota.zone.unlink')}</Button>
                                </div>
                            )}
                        </li>
                    ))}</ul>
                    {writer && free.length > 0 && (
                        <label className="flex items-center gap-2 text-sm"><Link2 className="size-4 text-muted-foreground" aria-hidden />
                            <NativeSelect aria-label={t('ota.zone.link')} className="w-full" value="" onChange={(e) => e.target.value && linkZone.mutate({ az: Number(e.target.value), unlink: false })}>
                                <option value="">{t('ota.zone.link')}</option>
                                {free.map((x) => <option key={x.id} value={x.id}>{x.assessment_number} · {x.name} (SL {x.sl_target})</option>)}
                            </NativeSelect></label>
                    )}
                </div>
            )}
        </div>
    );
}

function ConduitEditor({ org, conduit, zones, assets, writer, onDone }: {
    org: number; conduit: Conduit | null; zones: Zone[]; assets: { id: number; name: string; role: string }[]; writer: boolean; onDone: () => void;
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState(conduit?.name ?? '');
    const [a, setA] = useState(conduit?.zone_a ?? zones[0]?.id ?? 0);
    const [b, setB] = useState(conduit?.zone_b ?? zones[1]?.id ?? 0);
    const [dir, setDir] = useState<Direction>(conduit?.direction ?? 'both');
    const [rules, setRules] = useState(conduit ? conduit.rules.map(ruleText).join(', ') : '');
    const [enf, setEnf] = useState(conduit?.enforced_by_asset_id ?? 0);
    const [sl, setSl] = useState(conduit?.sl_target ?? 0);
    const parsed = rules.split(',').map((s) => s.trim()).filter(Boolean).map(parseRule);
    const bad = parsed.some((r) => r === null);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const save = useMutation({
        mutationFn: () => otApi.saveConduit(org, conduit?.id ?? null, {
            name, zone_a: a, zone_b: b, direction: dir, rules: parsed as Rule[], enforced_by_asset_id: enf || null, sl_target: sl || null,
        }),
        onSuccess: () => { refresh(); showApiSuccess(t('common.saved')); onDone(); },
        onError: (e) => showApiError(e, t('ota.conduit.save_failed')),
    });
    const zoneSelect = (id: string, v: number, set: (n: number) => void) => (
        <NativeSelect id={id} className="w-full" value={v} disabled={!writer} onChange={(e) => set(Number(e.target.value))}>
            {zones.map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
        </NativeSelect>
    );
    const firewalls = assets.filter((x) => ['firewall', 'router', 'switch', 'gateway'].includes(x.role));
    return (
        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); if (!bad && a !== b) save.mutate(); }}>
            <div className="grid gap-1"><Label htmlFor="otc-n">{t('ota.conduit.name')}</Label><Input id="otc-n" value={name} disabled={!writer} onChange={(e) => setName(e.target.value)} /></div>
            <div className="grid grid-cols-2 gap-2">
                <div className="grid gap-1"><Label htmlFor="otc-a">{t('ota.conduit.zone_a')}</Label>{zoneSelect('otc-a', a, setA)}</div>
                <div className="grid gap-1"><Label htmlFor="otc-b">{t('ota.conduit.zone_b')}</Label>{zoneSelect('otc-b', b, setB)}</div>
            </div>
            <div className="grid gap-1"><Label htmlFor="otc-d">{t('ota.conduit.direction')}</Label>
                <NativeSelect id="otc-d" className="w-full" value={dir} disabled={!writer} onChange={(e) => setDir(e.target.value as Direction)}>
                    <option value="a_to_b">{t('ota.conduit.dir_a_to_b')}</option><option value="b_to_a">{t('ota.conduit.dir_b_to_a')}</option><option value="both">{t('ota.conduit.dir_both')}</option>
                </NativeSelect><p className="text-xs text-muted-foreground">{t('ota.conduit.direction_help')}</p></div>
            <div className="grid gap-1"><Label htmlFor="otc-r">{t('ota.conduit.rules')}</Label>
                <Input id="otc-r" value={rules} disabled={!writer} onChange={(e) => setRules(e.target.value)} placeholder="s7comm:102/tcp, https, 161/udp" aria-invalid={bad} />
                <p className={bad ? 'text-xs text-destructive' : 'text-xs text-muted-foreground'}>{bad ? t('ota.conduit.rules_bad') : t('ota.conduit.rules_help')}</p></div>
            <div className="grid grid-cols-2 gap-2">
                <div className="grid gap-1"><Label htmlFor="otc-e">{t('ota.conduit.enforced_by')}</Label>
                    <NativeSelect id="otc-e" className="w-full" value={enf} disabled={!writer} onChange={(e) => setEnf(Number(e.target.value))}>
                        <option value={0}>—</option>{(firewalls.length ? firewalls : assets).map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
                    </NativeSelect></div>
                <div className="grid gap-1"><Label htmlFor="otc-s">SL-T</Label>
                    <NativeSelect id="otc-s" className="w-full" value={sl} disabled={!writer} onChange={(e) => setSl(Number(e.target.value))}>
                        <option value={0}>—</option>{[1, 2, 3, 4].map((s) => <option key={s} value={s}>SL {s}</option>)}
                    </NativeSelect></div>
            </div>
            {a === b && <p className="text-xs text-destructive">{t('ota.conduit.same_zone')}</p>}
            {writer && <Button size="sm" type="submit" disabled={bad || a === b || save.isPending}>{conduit ? t('common.save') : t('common.create')}</Button>}
        </form>
    );
}

/**
 * Zones and conduits (IEC 62443-3-2): the diagram to arrange them and put
 * the assets in their zones, the conduits with what they let through, the
 * flows of the imported Zeek logs that break them, the link to the
 * assessments' zones.
 */
export default function OtZonesPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const [sel, setSel] = useState<{ zone?: number; conduit?: number; newZone?: boolean; newConduit?: boolean }>({});
    const d = useQuery({ queryKey: ['ota', 'diagram', org], queryFn: () => otApi.diagram(org as number), enabled: !!org });
    const findings = useQuery({ queryKey: ['ota', 'findings', org], queryFn: () => otApi.findings(org as number), enabled: !!org });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const move = useMutation({
        mutationFn: ({ asset, zone }: { asset: number; zone: number }) => otApi.moveAssets(org as number, [asset], zone),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.zone.move_failed')),
    });
    const layout = useMutation({
        mutationFn: (boxes: Record<number, Layout>) => otApi.saveLayout(org as number, Object.fromEntries(Object.entries(boxes).map(([k, v]) => [k, v]))),
        onError: (e) => showApiError(e, t('ota.zone.layout_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const zones = d.data?.zones ?? [];
    const conduits = d.data?.conduits ?? [];
    const zone = zones.find((z) => z.id === sel.zone) ?? null;
    const conduit = conduits.find((c) => c.id === sel.conduit) ?? null;
    const remove = async (what: 'zone' | 'conduit', id: number, name: string) => {
        if (!(await confirmAction({ title: t(`ota.${what}.delete_q`, { name }), description: t(`ota.${what}.delete_help`), destructive: true }))) return;
        try {
            if (what === 'zone') await otApi.removeZone(org, id);
            else await otApi.removeConduit(org, id);
            setSel({});
            refresh();
        } catch (e) { showApiError(e, t('ota.zone.save_failed')); }
    };
    const lang = i18n.language;
    return (
        <div className="space-y-4">
            <PageHeader title={t('ota.zone.title')} icon={Layers} description={t('ota.zone.help')} secondaryActions={<>
                <OrgPicker /><ReportButton org={org} />
                {writer && zones.length > 1 && <Button variant="outline" size="sm" onClick={() => setSel({ newConduit: true })}><Plus className="mr-1 size-4" aria-hidden />{t('ota.conduit.new')}</Button>}
            </>} actions={writer ? <Button size="sm" onClick={() => setSel({ newZone: true })}><Plus className="mr-1 size-4" aria-hidden />{t('ota.zone.new')}</Button> : undefined} />
            <QueryState isLoading={d.isLoading} error={d.error} onRetry={() => void d.refetch()}>
                {zones.length === 0 && !sel.newZone ? (
                    <EmptyState icon={Layers} title={t('ota.zone.empty')} description={t('ota.zone.empty_help')}
                        action={writer ? <Button size="sm" onClick={() => setSel({ newZone: true })}><Plus className="mr-1 size-4" aria-hidden />{t('ota.zone.new')}</Button> : undefined} />
                ) : (
                    <div className="grid gap-4 xl:grid-cols-[1fr_22rem]">
                        <div className="min-w-0">
                            {d.data && <ZoneDiagram diagram={d.data} writer={writer} selected={sel} onSelect={(s) => setSel(s)}
                                onMoveAsset={(asset, z) => move.mutate({ asset, zone: z })} onSaveLayout={(b) => layout.mutate(b)} />}
                        </div>
                        <aside className="space-y-3 rounded-lg border bg-card p-4">
                            {sel.newZone && <><h2 className="text-sm font-semibold">{t('ota.zone.new')}</h2><ZoneEditor key="new" org={org} zone={null} writer={writer} onDone={() => setSel({})} /></>}
                            {sel.newConduit && <><h2 className="text-sm font-semibold">{t('ota.conduit.new')}</h2>
                                <ConduitEditor key="newc" org={org} conduit={null} zones={zones} assets={d.data?.assets ?? []} writer={writer} onDone={() => setSel({})} /></>}
                            {zone && <>
                                <div className="flex items-center justify-between"><h2 className="text-sm font-semibold">{zone.name}</h2>
                                    {writer && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void remove('zone', zone.id, zone.name)}><Trash2 className="size-4" /></Button>}</div>
                                <p className="text-xs text-muted-foreground">{t('ota.zone.summary', { assets: zone.assets, vulns: zone.vulnerabilities, findings: zone.findings })}
                                    {' '}<Link className="hover:underline" to={`/ot/assets?zone=${zone.id}`}>{t('ota.zone.see_assets')}</Link></p>
                                <ZoneEditor key={zone.id} org={org} zone={zone} writer={writer} onDone={() => setSel({})} />
                            </>}
                            {conduit && <>
                                <div className="flex items-center justify-between"><h2 className="text-sm font-semibold">{conduit.name || `${conduit.zone_a_name} – ${conduit.zone_b_name}`}</h2>
                                    {writer && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void remove('conduit', conduit.id, conduit.name || conduit.zone_a_name)}><Trash2 className="size-4" /></Button>}</div>
                                {conduit.findings > 0 && <StatusBadge tone="critical">{t('ota.diagram.findings', { count: conduit.findings })}</StatusBadge>}
                                <ConduitEditor key={conduit.id} org={org} conduit={conduit} zones={zones} assets={d.data?.assets ?? []} writer={writer} onDone={() => setSel({ conduit: conduit.id })} />
                            </>}
                            {!sel.newZone && !sel.newConduit && !zone && !conduit && <p className="text-sm text-muted-foreground">{t('ota.zone.select_help')}</p>}
                        </aside>
                    </div>
                )}
            </QueryState>
            <Tabs defaultValue="findings">
                <TabsList>
                    <TabsTrigger value="findings">{t('ota.finding.title')} ({findings.data?.length ?? 0})</TabsTrigger>
                    <TabsTrigger value="zones">{t('ota.zone.list')} ({zones.length})</TabsTrigger>
                    <TabsTrigger value="conduits">{t('ota.conduit.list')} ({conduits.length})</TabsTrigger>
                </TabsList>
                <TabsContent value="findings">
                    <p className="mb-2 text-sm text-muted-foreground">{t('ota.finding.help')}</p>
                    {(findings.data ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('ota.finding.none')}</p> : (
                        <div className="overflow-x-auto rounded-md border"><Table>
                            <TableHeader><TableRow><TableHead>{t('ota.flow.from')}</TableHead><TableHead>{t('ota.flow.to')}</TableHead><TableHead>{t('ota.flow.service')}</TableHead>
                                <TableHead>{t('ota.finding.kind')}</TableHead><TableHead className="text-right">{t('ota.flow.connections')}</TableHead><TableHead>{t('ota.last_seen')}</TableHead></TableRow></TableHeader>
                            <TableBody>{(findings.data ?? []).map((f) => (
                                <TableRow key={f.flow_id}>
                                    <TableCell className="text-sm">{f.src_asset_id ? <Link className="hover:underline" to={`/ot/assets/${f.src_asset_id}`}>{f.src_name}</Link> : f.src_ip}
                                        <div className="text-xs text-muted-foreground">{f.src_zone} · {f.src_ip}</div></TableCell>
                                    <TableCell className="text-sm">{f.dst_asset_id ? <Link className="hover:underline" to={`/ot/assets/${f.dst_asset_id}`}>{f.dst_name}</Link> : f.dst_ip}
                                        <div className="text-xs text-muted-foreground">{f.dst_zone} · {f.dst_ip}</div></TableCell>
                                    <TableCell className="text-xs">{f.service || '—'} {f.port}/{f.transport}</TableCell>
                                    <TableCell><StatusBadge tone="critical">{t(`ota.finding.${f.kind}`)}</StatusBadge>{f.conduit && <div className="text-xs text-muted-foreground">{f.conduit}</div>}</TableCell>
                                    <TableCell className="text-right tabular-nums">{f.connections}</TableCell>
                                    <TableCell className="text-xs">{new Date(f.last_seen).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' })}</TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table></div>
                    )}
                </TabsContent>
                <TabsContent value="zones">
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow><TableHead>{t('ota.zone.name')}</TableHead><TableHead>SL-T</TableHead><TableHead className="text-right">{t('ota.kpi.assets')}</TableHead>
                            <TableHead className="text-right">{t('ota.vulns')}</TableHead><TableHead>{t('ota.exposure')}</TableHead><TableHead className="text-right">{t('ota.finding.title')}</TableHead>
                            <TableHead>{t('ota.zone.assessments')}</TableHead></TableRow></TableHeader>
                        <TableBody>{zones.map((z) => (
                            <TableRow key={z.id} className="cursor-pointer" onClick={() => setSel({ zone: z.id })}>
                                <TableCell className="font-medium">{z.name}<div className="text-xs text-muted-foreground">{z.description}</div></TableCell>
                                <TableCell>{z.sl_target}</TableCell><TableCell className="text-right tabular-nums">{z.assets}</TableCell>
                                <TableCell className="text-right tabular-nums">{z.vulnerabilities}{z.kev ? ' · KEV' : ''}</TableCell><TableCell><ExposureBadge value={z.max_exposure} /></TableCell>
                                <TableCell className="text-right tabular-nums">{z.findings}</TableCell>
                                <TableCell className="text-xs">{z.assessments.map((l) => l.assessment_number).join(', ') || '—'}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                </TabsContent>
                <TabsContent value="conduits">
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow><TableHead>{t('ota.conduit.name')}</TableHead><TableHead>{t('ota.conduit.zones')}</TableHead><TableHead>{t('ota.conduit.direction')}</TableHead>
                            <TableHead>{t('ota.conduit.rules')}</TableHead><TableHead>{t('ota.conduit.enforced_by')}</TableHead><TableHead className="text-right">{t('ota.finding.title')}</TableHead></TableRow></TableHeader>
                        <TableBody>{conduits.map((c) => (
                            <TableRow key={c.id} className="cursor-pointer" onClick={() => setSel({ conduit: c.id })}>
                                <TableCell className="font-medium">{c.name || '—'}</TableCell><TableCell className="text-sm">{c.zone_a_name} – {c.zone_b_name}</TableCell>
                                <TableCell className="text-xs">{t(`ota.conduit.dir_${c.direction}`)}</TableCell><TableCell className="text-xs">{rulesText(c.rules, t('ota.any'))}</TableCell>
                                <TableCell className="text-xs">{c.enforced_by_name || '—'}</TableCell><TableCell className="text-right tabular-nums">{c.findings}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                </TabsContent>
            </Tabs>
        </div>
    );
}
