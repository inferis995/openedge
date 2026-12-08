import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileJson, RefreshCw, ShieldAlert, Trash2 } from 'lucide-react';
import { otApi, type MatchStatus, type VulnMatch } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { ConfidenceBadge, ExposureBadge, KevBadge, ReportButton, SeverityBadge } from '@/components/ot/common';
import { AdvisoryImportDialog } from '@/components/ot/ImportDialogs';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { exposureTone } from '@/lib/otAssets';
import { cn } from '@/lib/utils';

interface ZoneRow { id: number | null; name: string; sl: number | null; confirmed: number; suggested: number; kev: number; critical: number; maxExposure: number; assets: Set<number> }

/**
 * The vulnerabilities of the inventory: CSAF advisories matched to the
 * assets, each waiting for a person to confirm or dismiss it, grouped by
 * zone with the exposure; the advisories imported.
 */
export default function OtVulnerabilitiesPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const [status, setStatus] = useState('suggested,confirmed');
    const [zone, setZone] = useState<number | 'none' | ''>('');
    const [kev, setKev] = useState(false);
    const [importing, setImporting] = useState(false);
    const list = useQuery({ queryKey: ['ota', 'vulns', org, status, kev], queryFn: () => otApi.vulnerabilities(org as number, { status, kev }), enabled: !!org });
    const zones = useQuery({ queryKey: ['ota', 'zones', org], queryFn: () => otApi.zones(org as number), enabled: !!org, retry: false });
    const advs = useQuery({ queryKey: ['ota', 'advisories', org], queryFn: () => otApi.advisories(org as number), enabled: !!org });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const decide = useMutation({
        mutationFn: ({ m, s }: { m: VulnMatch; s: MatchStatus }) => otApi.decide(org as number, m.id, s),
        onSuccess: refresh, onError: (e) => showApiError(e, t('ota.vuln.decide_failed')),
    });
    const action = useMutation({
        mutationFn: (m: VulnMatch) => otApi.action(org as number, m.id),
        onSuccess: () => { refresh(); showApiSuccess(t('ota.vuln.action_made')); }, onError: (e) => showApiError(e, t('ota.vuln.action_failed')),
    });
    const rematch = useMutation({
        mutationFn: () => otApi.match(org as number),
        onSuccess: (r) => { refresh(); showApiSuccess(t('ota.vuln.rematched', { matches: r.matches, fresh: r.new, removed: r.removed })); },
        onError: (e) => showApiError(e, t('ota.vuln.decide_failed')),
    });
    const rows = useMemo(() => (list.data ?? []).filter((m) => zone === '' || (zone === 'none' ? m.zone_id == null : m.zone_id === zone)), [list.data, zone]);
    const byZone = useMemo(() => {
        const out = new Map<string, ZoneRow>();
        for (const z of zones.data ?? []) out.set(String(z.id), { id: z.id, name: z.name, sl: z.sl_target, confirmed: 0, suggested: 0, kev: 0, critical: 0, maxExposure: 0, assets: new Set() });
        for (const m of list.data ?? []) {
            const k = m.zone_id == null ? 'none' : String(m.zone_id);
            if (!out.has(k)) out.set(k, { id: m.zone_id, name: m.zone_name || t('ota.no_zone'), sl: null, confirmed: 0, suggested: 0, kev: 0, critical: 0, maxExposure: 0, assets: new Set() });
            const r = out.get(k) as ZoneRow;
            if (m.status === 'confirmed') r.confirmed++;
            if (m.status === 'suggested') r.suggested++;
            if (m.kev) r.kev++;
            if (m.severity === 'critical' || m.severity === 'high') r.critical++;
            r.maxExposure = Math.max(r.maxExposure, m.exposure);
            r.assets.add(m.asset_id);
        }
        return [...out.values()].filter((r) => r.confirmed + r.suggested > 0).sort((a, b) => b.maxExposure - a.maxExposure);
    }, [list.data, zones.data, t]);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const all = list.data ?? [];
    const lang = i18n.language;
    return (
        <div className="space-y-4">
            <PageHeader title={t('ota.vuln.title')} icon={ShieldAlert} description={t('ota.vuln.help')} secondaryActions={<>
                <OrgPicker />
                <ReportButton org={org} />
                {writer && <Button variant="outline" size="sm" onClick={() => rematch.mutate()} disabled={rematch.isPending}><RefreshCw className="mr-1 size-4" aria-hidden />{t('ota.vuln.rematch')}</Button>}
            </>} actions={writer ? <Button size="sm" onClick={() => setImporting(true)}><FileJson className="mr-1 size-4" aria-hidden />{t('ota.adv.import')}</Button> : undefined} />
            <KpiGrid>
                <KpiTile label={t('ota.vuln.kpi_suggested')} value={String(all.filter((m) => m.status === 'suggested').length)} help={t('ota.vuln.kpi_suggested_help')} />
                <KpiTile label={t('ota.vuln.kpi_confirmed')} value={String(all.filter((m) => m.status === 'confirmed').length)} />
                <KpiTile label="KEV" value={String(all.filter((m) => m.kev).length)} tone={all.some((m) => m.kev) ? 'critical' : undefined} help={t('ota.kev_help')} />
                <KpiTile label={t('ota.vuln.kpi_no_action')} value={String(all.filter((m) => m.status === 'confirmed' && !m.action_id).length)} help={t('ota.vuln.kpi_no_action_help')} />
            </KpiGrid>
            <Tabs defaultValue="matches">
                <TabsList><TabsTrigger value="matches">{t('ota.vuln.tab_matches')}</TabsTrigger><TabsTrigger value="zones">{t('ota.vuln.tab_zones')}</TabsTrigger>
                    <TabsTrigger value="advisories">{t('ota.vuln.tab_advisories')}</TabsTrigger></TabsList>
                <TabsContent value="matches" className="space-y-3">
                    <div className="flex flex-wrap items-center gap-2">
                        <select aria-label={t('ota.vuln.status')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={status} onChange={(e) => setStatus(e.target.value)}>
                            <option value="suggested,confirmed">{t('ota.vuln.open')}</option>
                            <option value="suggested">{t('ota.vuln.st.suggested')}</option>
                            <option value="confirmed">{t('ota.vuln.st.confirmed')}</option>
                            <option value="dismissed">{t('ota.vuln.st.dismissed')}</option>
                            <option value="">{t('ota.vuln.every')}</option>
                        </select>
                        <select aria-label={t('ota.field.zone')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={String(zone)}
                            onChange={(e) => setZone(e.target.value === '' ? '' : e.target.value === 'none' ? 'none' : Number(e.target.value))}>
                            <option value="">{t('ota.all_zones')}</option><option value="none">{t('ota.no_zone')}</option>
                            {(zones.data ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                        </select>
                        <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={kev} onChange={(e) => setKev(e.target.checked)} />{t('ota.vuln.only_kev')}</label>
                    </div>
                    <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                        {rows.length === 0 ? <EmptyState icon={ShieldAlert} title={t('ota.vuln.empty')} description={t('ota.vuln.empty_help')} /> : (
                            <div className="overflow-x-auto rounded-md border"><Table>
                                <TableHeader><TableRow><TableHead>{t('ota.vuln.asset')}</TableHead><TableHead>CVE</TableHead><TableHead>{t('ota.vuln.severity')}</TableHead>
                                    <TableHead>{t('ota.exposure')}</TableHead><TableHead>{t('ota.vuln.confidence')}</TableHead><TableHead className="hidden lg:table-cell">{t('ota.vuln.remediation')}</TableHead>
                                    <TableHead>{t('ota.vuln.status')}</TableHead><TableHead /></TableRow></TableHeader>
                                <TableBody>{rows.map((m) => (
                                    <TableRow key={m.id} className={cn(m.status === 'dismissed' && 'opacity-60')}>
                                        <TableCell className="min-w-44"><Link className="font-medium hover:underline" to={`/ot/assets/${m.asset_id}`}>{m.asset_name}</Link>
                                            <div className="text-xs text-muted-foreground">{[m.vendor, m.model, m.firmware_version].filter(Boolean).join(' · ')}{m.zone_name ? ` · ${m.zone_name}` : ''}</div></TableCell>
                                        <TableCell className="min-w-44"><div className="font-mono text-xs">{m.cve || '—'}</div><div className="text-xs text-muted-foreground">{m.tracking_id} · {m.title}</div></TableCell>
                                        <TableCell><div className="flex flex-wrap gap-1"><SeverityBadge severity={m.severity} score={m.score} />{m.kev && <KevBadge />}</div></TableCell>
                                        <TableCell><ExposureBadge value={m.exposure} /></TableCell>
                                        <TableCell><ConfidenceBadge value={m.confidence} />
                                            <div className="mt-1 max-w-48 text-[11px] text-muted-foreground">{m.reasons.map((r) => t(`ota.reason.${r.code}`, { defaultValue: r.code })).join(' · ')}</div></TableCell>
                                        <TableCell className="hidden max-w-72 text-xs lg:table-cell">{m.remediations.slice(0, 2).map((r, i) => <div key={i}>{r.details}</div>)}</TableCell>
                                        <TableCell className="text-xs">{t(`ota.vuln.st.${m.status}`)}{m.decided_by && <div className="text-muted-foreground">{m.decided_by}</div>}
                                            {m.action_id && <div><Link className="hover:underline" to="/assessments/actions">{t('ota.vuln.has_action')}</Link></div>}</TableCell>
                                        <TableCell className="whitespace-nowrap">{writer && <div className="flex gap-1">
                                            {m.status !== 'confirmed' && <Button size="sm" variant="outline" onClick={() => decide.mutate({ m, s: 'confirmed' })}>{t('ota.vuln.confirm')}</Button>}
                                            {m.status !== 'dismissed' && <Button size="sm" variant="ghost" onClick={() => decide.mutate({ m, s: 'dismissed' })}>{t('ota.vuln.dismiss')}</Button>}
                                            {m.status === 'confirmed' && !m.action_id && <Button size="sm" onClick={() => action.mutate(m)}>{t('ota.vuln.make_action')}</Button>}
                                        </div>}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </QueryState>
                </TabsContent>
                <TabsContent value="zones">
                    {byZone.length === 0 ? <EmptyState icon={ShieldAlert} title={t('ota.vuln.empty')} description={t('ota.vuln.empty_help')} /> : (
                        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">{byZone.map((z) => (
                            <button key={String(z.id)} type="button" onClick={() => setZone(z.id ?? 'none')}
                                className={cn('rounded-lg border p-4 text-left hover:bg-muted/40', exposureTone(z.maxExposure) === 'critical' && 'border-red-300 dark:border-red-800')}>
                                <div className="flex items-center justify-between gap-2"><span className="font-semibold">{z.name}</span>{z.sl && <span className="text-xs text-muted-foreground">SL-T {z.sl}</span>}</div>
                                <div className="mt-2 grid grid-cols-3 gap-2 text-sm">
                                    <div><div className="text-xs text-muted-foreground">{t('ota.vuln.kpi_confirmed')}</div><div className="tabular-nums">{z.confirmed}</div></div>
                                    <div><div className="text-xs text-muted-foreground">{t('ota.vuln.kpi_suggested')}</div><div className="tabular-nums">{z.suggested}</div></div>
                                    <div><div className="text-xs text-muted-foreground">{t('ota.kpi.assets')}</div><div className="tabular-nums">{z.assets.size}</div></div>
                                </div>
                                <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
                                    <span>{t('ota.vuln.max_exposure')}</span><ExposureBadge value={z.maxExposure} />
                                    {z.kev > 0 && <KevBadge />}{z.critical > 0 && <span className="text-red-700 dark:text-red-400">{t('ota.vuln.critical_high', { count: z.critical })}</span>}
                                </div>
                            </button>
                        ))}</div>
                    )}
                </TabsContent>
                <TabsContent value="advisories">
                    <p className="mb-2 text-sm text-muted-foreground">{t('ota.adv.help', { kev: advs.data?.kev ?? 0 })} <Link className="hover:underline" to="/settings/modules/ot-assets">{t('ota.adv.feeds_link')}</Link></p>
                    <QueryState isLoading={advs.isLoading} error={advs.error} onRetry={() => void advs.refetch()}>
                        {(advs.data?.advisories ?? []).length === 0 ? <EmptyState icon={FileJson} title={t('ota.adv.empty')} description={t('ota.adv.empty_help')} /> : (
                            <div className="overflow-x-auto rounded-md border"><Table>
                                <TableHeader><TableRow><TableHead>{t('ota.adv.id')}</TableHead><TableHead>{t('ota.adv.title')}</TableHead><TableHead>{t('ota.adv.publisher')}</TableHead>
                                    <TableHead className="text-right">{t('ota.adv.vulns')}</TableHead><TableHead className="text-right">CVSS</TableHead><TableHead className="text-right">{t('ota.adv.matches')}</TableHead>
                                    <TableHead>{t('ota.adv.released')}</TableHead><TableHead /></TableRow></TableHeader>
                                <TableBody>{(advs.data?.advisories ?? []).map((a) => (
                                    <TableRow key={a.id}>
                                        <TableCell className="font-mono text-xs">{a.tracking_id}</TableCell>
                                        <TableCell className="min-w-64 text-sm">{a.title}</TableCell>
                                        <TableCell className="text-xs">{a.publisher}{a.source === 'url' && <div className="text-muted-foreground">{t('ota.adv.from_feed')}</div>}</TableCell>
                                        <TableCell className="text-right tabular-nums">{a.vulnerability_count}</TableCell>
                                        <TableCell className="text-right tabular-nums">{a.max_score != null ? new Intl.NumberFormat(lang, { minimumFractionDigits: 1 }).format(a.max_score) : '—'}</TableCell>
                                        <TableCell className="text-right tabular-nums">{a.matches}{a.confirmed ? ` (${a.confirmed} ✓)` : ''}</TableCell>
                                        <TableCell className="text-xs">{a.current_release ? new Date(a.current_release).toLocaleDateString(lang) : '—'}</TableCell>
                                        <TableCell>{writer && <Button size="icon" variant="ghost" aria-label={t('common.delete')} onClick={() => void (async () => {
                                            if (!(await confirmAction({ title: t('ota.adv.delete_q', { id: a.tracking_id }), destructive: true }))) return;
                                            await otApi.removeAdvisory(org, a.id).catch((e) => showApiError(e, t('ota.adv.import_failed')));
                                            refresh();
                                        })()}><Trash2 className="size-4" /></Button>}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </QueryState>
                </TabsContent>
            </Tabs>
            {importing && <AdvisoryImportDialog org={org} onClose={() => setImporting(false)} />}
        </div>
    );
}
