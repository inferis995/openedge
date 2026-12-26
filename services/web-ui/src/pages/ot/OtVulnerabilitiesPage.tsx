import { useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CheckCircle2, FileJson, ShieldAlert, Trash2 } from '@/components/icons';
import { otApi, type Advisory, type VulnMatch } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { FilterChip, Segmented, Toolbar } from '@/components/ui/filters';
import { MoreActions } from '@/components/ui/more-actions';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { PriorityMark } from '@/components/ui/priority-mark';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { NativeSelect } from '@/components/ui/native-select';
import { ListDetail } from '@/components/buildings/common';
import { RowActions } from '@/components/table/RowActions';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { ExposureBadge, KevBadge, ReportButton } from '@/components/ot/common';
import { AdvisoryImportDialog } from '@/components/ot/ImportDialogs';
import { useVulnActions } from '@/components/ot/useVulnActions';
import { VulnDetail, VulnStatus } from '@/components/ot/VulnDetail';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtDay } from '@/lib/mesFormat';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';

interface ZoneRow { id: number | null; name: string; sl: number | null; confirmed: number; suggested: number; kev: number; critical: number; maxExposure: number; assets: Set<number> }

const OPEN = 'suggested,confirmed';
const none = <span className="text-muted-foreground">–</span>;

/** Exploited out there first, then the most exposed. */
const worstFirst = (a: VulnMatch, b: VulnMatch) => Number(b.kev) - Number(a.kev) || b.exposure - a.exposure || (b.score ?? 0) - (a.score ?? 0);

/**
 * The vulnerabilities of the inventory: CSAF advisories matched to the
 * assets, each waiting for a person to confirm or dismiss it, grouped by
 * zone with the exposure; the advisories imported.
 */
export default function OtVulnerabilitiesPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { org, writer } = useOtOrg();
    const [tab, setTab] = useState('matches');
    const [status, setStatus] = useState(OPEN);
    const [zone, setZone] = useState<number | 'none' | ''>('');
    const [kev, setKev] = useState(false);
    const [picked, setPicked] = useState<number | null>(null);
    const [importing, setImporting] = useState(false);
    const list = useQuery({ queryKey: ['ota', 'vulns', org, status, kev], queryFn: () => otApi.vulnerabilities(org as number, { status, kev }), enabled: !!org });
    const zones = useQuery({ queryKey: ['ota', 'zones', org], queryFn: () => otApi.zones(org as number), enabled: !!org, retry: false });
    const advs = useQuery({ queryKey: ['ota', 'advisories', org], queryFn: () => otApi.advisories(org as number), enabled: !!org });
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const actions = useVulnActions(org ?? 0);
    const rematch = useMutation({
        mutationFn: () => otApi.match(org as number),
        onSuccess: (r) => { refresh(); showApiSuccess(t('ota.vuln.rematched', { matches: r.matches, fresh: r.new, removed: r.removed })); },
        onError: (e) => showApiError(e, t('ota.vuln.decide_failed')),
    });
    const rows = useMemo(() => (list.data ?? []).filter((m) => zone === '' || (zone === 'none' ? m.zone_id == null : m.zone_id === zone)).sort(worstFirst), [list.data, zone]);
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
    // Not known yet is not zero.
    const count = (is: (m: VulnMatch) => boolean) => (list.data ? all.filter(is).length : none);
    const lang = i18n.language;
    const score = (v: number) => new Intl.NumberFormat(lang, { minimumFractionDigits: 1, maximumFractionDigits: 1 }).format(v);
    // A match decided under the reader leaves the list: the panel goes back to the first.
    const found = rows.find((m) => m.id === picked);
    const shown = found ?? rows[0];
    const advisories = advs.data?.advisories ?? [];
    const filtered = status !== OPEN || zone !== '' || kev;
    const importButton = (variant: 'default' | 'outline') => writer && <Button variant={variant} onClick={() => setImporting(true)}>{t('ota.adv.import')}</Button>;
    const removeAdvisory = async (a: Advisory) => {
        if (!(await confirmAction({ title: t('ota.adv.delete_q', { id: a.tracking_id }), destructive: true }))) return;
        await otApi.removeAdvisory(org, a.id).catch((e) => showApiError(e, t('ota.adv.delete_failed')));
        refresh();
    };
    return (
        <div className="space-y-6">
            <PageHeader title={t('ota.vuln.title')} description={t('ota.vuln.help')} secondaryActions={<>
                <OrgPicker />
                <ReportButton org={org} />
            </>} actions={<>
                {importButton('default')}
                {writer && <MoreActions actions={[{ id: 'rematch', label: t('ota.vuln.rematch'), disabled: rematch.isPending, onSelect: () => rematch.mutate() }]} />}
            </>} />
            <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                <KpiTile label={t('ota.vuln.kpi_kev')} value={count((m) => m.kev)} tone={all.some((m) => m.kev) ? 'critical' : undefined} help={t('ota.kev_help')} />
                <KpiTile label={t('ota.vuln.kpi_suggested')} value={count((m) => m.status === 'suggested')} help={t('ota.vuln.kpi_suggested_help')} />
                <KpiTile label={t('ota.vuln.kpi_confirmed')} value={count((m) => m.status === 'confirmed')} />
                <KpiTile label={t('ota.vuln.kpi_no_action')} value={count((m) => m.status === 'confirmed' && !m.action_id)} help={t('ota.vuln.kpi_no_action_help')} />
            </KpiGrid>
            <Tabs value={tab} onValueChange={setTab}>
                <TabsList>
                    <TabsTrigger value="matches">{t('ota.vuln.tab_matches')}</TabsTrigger>
                    <TabsTrigger value="zones">{t('ota.vuln.tab_zones')}</TabsTrigger>
                    <TabsTrigger value="advisories">{t('ota.vuln.tab_advisories')} ({advisories.length})</TabsTrigger>
                </TabsList>
                <TabsContent value="matches" className="space-y-4">
                    <Toolbar>
                        <Segmented value={status} onValueChange={setStatus} label={t('ota.vuln.status')} options={[
                            { value: OPEN, label: t('ota.vuln.open') },
                            { value: 'suggested', label: t('ota.vuln.st.suggested') },
                            { value: 'confirmed', label: t('ota.vuln.st_many.confirmed') },
                            { value: 'dismissed', label: t('ota.vuln.st_many.dismissed') },
                            { value: '', label: t('ota.vuln.every') },
                        ]} />
                        <NativeSelect aria-label={t('ota.field.zone')} value={String(zone)}
                            onChange={(e) => setZone(e.target.value === '' ? '' : e.target.value === 'none' ? 'none' : Number(e.target.value))}>
                            <option value="">{t('ota.all_zones')}</option><option value="none">{t('ota.no_zone')}</option>
                            {(zones.data ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                        </NativeSelect>
                        <FilterChip pressed={kev} onPressedChange={setKev}>{t('ota.vuln.only_kev')}</FilterChip>
                    </Toolbar>
                    <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                        {!shown ? (
                            <div className="rounded-lg border bg-card">
                                {filtered || advisories.length > 0
                                    ? <EmptyState icon={CheckCircle2} title={filtered ? t('empty.no_match') : t('ota.vuln.empty')} description={filtered ? undefined : t('ota.vuln.empty_matched')}
                                        action={filtered ? <Button variant="outline" onClick={() => { setStatus(OPEN); setZone(''); setKev(false); }}>{t('tagsPage.clear_filters')}</Button> : undefined} />
                                    : <EmptyState icon={ShieldAlert} title={t('ota.vuln.empty')} description={t('ota.vuln.empty_help')} action={importButton('outline')} />}
                            </div>
                        ) : (
                            <ListDetail className="xl:grid-cols-[minmax(0,1fr)_25rem]" picked={found ? found.id : null} onBack={() => setPicked(null)} backLabel={t('ota.vuln.all')} list={(
                                <div className="overflow-hidden rounded-lg border bg-card"><Table>
                                    <TableHeader><TableRow>
                                        <TableHead>{t('ota.vuln.one')}</TableHead><TableHead>{t('ota.vuln.asset')}</TableHead><TableHead className="text-right">CVSS</TableHead>
                                        <TableHead>{t('ota.exposure')}</TableHead><TableHead>{t('ota.vuln.status')}</TableHead>
                                    </TableRow></TableHeader>
                                    <TableBody>{rows.map((m) => (
                                        <TableRow key={m.id} className={cn('cursor-pointer', m.id === shown.id && 'xl:bg-primary/8 xl:hover:bg-primary/8')} onClick={() => setPicked(m.id)}>
                                            <TableCell>
                                                <div className="flex min-w-0 items-start gap-2.5 text-left">
                                                    <PriorityMark level={severityPriority(m.severity)} active={m.status !== 'dismissed'} label={t(`ota.severity.${m.severity}`)} className="mt-0.5 size-[1.125rem]" />
                                                    <div className="min-w-0">
                                                        <button type="button" className="text-left font-medium hover:underline">{m.title || m.tracking_id}</button>
                                                        <span className="mt-0.5 flex flex-wrap items-center gap-2 text-xs text-muted-foreground"><span className="font-mono">{m.cve || m.tracking_id}</span>{m.kev && <KevBadge />}</span>
                                                    </div>
                                                </div>
                                            </TableCell>
                                            <TableCell><div><Link className="hover:underline" to={`/ot/assets/${m.asset_id}`} onClick={(e) => e.stopPropagation()}>{m.asset_name}</Link>
                                                <span className="block text-xs text-muted-foreground">{m.zone_name || t('ota.no_zone')}</span></div></TableCell>
                                            <TableCell className="text-right">{m.score != null ? score(m.score) : none}</TableCell>
                                            <TableCell><ExposureBadge value={m.exposure} plain /></TableCell>
                                            <TableCell><div><VulnStatus m={m} />{m.status === 'confirmed' && <span className="block text-xs text-muted-foreground">{m.action_id ? t('ota.vuln.with_action') : t('ota.vuln.without_action')}</span>}</div></TableCell>
                                        </TableRow>
                                    ))}</TableBody>
                                </Table></div>
                            )}>
                                <div className="rounded-lg border bg-card"><VulnDetail key={shown.id} m={shown} writer={writer} actions={actions} /></div>
                            </ListDetail>
                        )}
                    </QueryState>
                </TabsContent>
                <TabsContent value="zones">
                    <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                        {byZone.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={ShieldAlert} title={t('ota.vuln.empty')} description={t('ota.vuln.empty_help')} /></div> : (
                            <div className="overflow-hidden rounded-lg border bg-card"><Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('ota.field.zone')}</TableHead><TableHead>{t('ota.sl.wanted')}</TableHead><TableHead>{t('ota.vuln.max_exposure')}</TableHead>
                                    <TableHead className="text-right">{t('ota.vuln.critical_high')}</TableHead><TableHead className="text-right">{t('ota.vuln.kpi_suggested')}</TableHead>
                                    <TableHead className="text-right">{t('ota.vuln.kpi_confirmed')}</TableHead><TableHead className="text-right">{t('ota.vuln.assets_hit')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{byZone.map((z) => (
                                    <TableRow key={String(z.id)} className="cursor-pointer" onClick={() => { setZone(z.id ?? 'none'); setTab('matches'); }}>
                                        <TableCell><span className="inline-flex flex-wrap items-center gap-2"><button type="button" className="text-left font-medium hover:underline">{z.name}</button>{z.kev > 0 && <KevBadge />}</span></TableCell>
                                        <TableCell>{z.sl ? `SL ${z.sl}` : none}</TableCell>
                                        <TableCell><ExposureBadge value={z.maxExposure} /></TableCell>
                                        <TableCell className="text-right">{z.critical}</TableCell>
                                        <TableCell className="text-right">{z.suggested}</TableCell>
                                        <TableCell className="text-right">{z.confirmed}</TableCell>
                                        <TableCell className="text-right">{z.assets.size}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </QueryState>
                </TabsContent>
                <TabsContent value="advisories" className="space-y-3">
                    <p className="text-sm text-muted-foreground">{advs.data && (advs.data.kev > 0 ? t('ota.adv.kev_count', { count: advs.data.kev }) : t('ota.adv.no_kev'))} <Link className="font-medium text-primary hover:underline" to="/settings/modules/ot-assets">{t('ota.adv.feeds_link')}</Link></p>
                    <QueryState isLoading={advs.isLoading} error={advs.data ? undefined : advs.error} onRetry={() => void advs.refetch()}>
                        {advisories.length === 0 ? <div className="rounded-lg border bg-card"><EmptyState icon={FileJson} title={t('ota.adv.empty')} description={t('ota.adv.empty_help')} action={importButton('outline')} /></div> : (
                            <div className="overflow-hidden rounded-lg border bg-card"><Table>
                                <TableHeader><TableRow><TableHead>{t('ota.vuln.advisory')}</TableHead><TableHead>{t('ota.adv.publisher')}</TableHead><TableHead>{t('ota.adv.released')}</TableHead>
                                    <TableHead className="text-right">CVE</TableHead><TableHead className="text-right">{t('ota.adv.max_cvss')}</TableHead><TableHead className="text-right">{t('ota.adv.matches')}</TableHead>
                                    {writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                                <TableBody>{advisories.map((a) => (
                                    <TableRow key={a.id}>
                                        <TableCell className="sm:min-w-64"><div><span className="font-medium">{a.title}</span><span className="block font-mono text-xs text-muted-foreground">{a.tracking_id}</span></div></TableCell>
                                        <TableCell><div>{a.publisher}{a.source === 'url' && <span className="block text-xs text-muted-foreground">{t('ota.adv.from_feed')}</span>}</div></TableCell>
                                        <TableCell className="whitespace-nowrap">{fmtDay(a.current_release)}</TableCell>
                                        <TableCell className="text-right max-sm:hidden!">{a.vulnerability_count}</TableCell>
                                        <TableCell className="text-right">{a.max_score != null ? score(a.max_score) : none}</TableCell>
                                        <TableCell className="text-right"><div>{a.matches}{a.confirmed > 0 && <span className="block text-xs text-muted-foreground">{t('ota.adv.confirmed', { count: a.confirmed })}</span>}</div></TableCell>
                                        {writer && <TableCell><RowActions label={a.tracking_id} actions={[{ id: 'delete', label: t('ota.adv.delete'), icon: Trash2, destructive: true, onSelect: () => void removeAdvisory(a) }]} /></TableCell>}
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
