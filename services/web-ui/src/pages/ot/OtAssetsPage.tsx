import { useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AlertTriangle, Boxes, FileSpreadsheet, Network, Plus, RefreshCw, Download } from 'lucide-react';
import { otApi, type AssetFilter } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { PageHeader } from '@/components/ui/page-header';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { OrgPicker } from '@/components/assessment/common';
import { ExposureBadge, KevBadge, ReportButton, SourceBadges } from '@/components/ot/common';
import { CsvImportDialog, ZeekImportDialog } from '@/components/ot/ImportDialogs';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { download, ROLES } from '@/lib/otAssets';

function NewAsset({ org, onClose }: { org: number; onClose: (id?: number) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [name, setName] = useState('');
    const [ip, setIp] = useState('');
    const [role, setRole] = useState('plc');
    const [vendor, setVendor] = useState('');
    const [model, setModel] = useState('');
    const save = useMutation({
        mutationFn: () => otApi.create(org, { name, ip: ip || undefined, role, vendor: vendor || undefined, model: model || undefined }),
        onSuccess: (a) => { void qc.invalidateQueries({ queryKey: ['ota'] }); onClose(a.id); },
        onError: (e) => showApiError(e, t('ota.create_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader><DialogTitle>{t('ota.new')}</DialogTitle><DialogDescription>{t('ota.new_help')}</DialogDescription></DialogHeader>
                <form className="grid gap-3" onSubmit={(e) => { e.preventDefault(); if (name.trim()) save.mutate(); }}>
                    <div className="grid gap-1"><Label htmlFor="ota-n">{t('ota.field.name')}</Label><Input id="ota-n" value={name} onChange={(e) => setName(e.target.value)} autoFocus /></div>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-1"><Label htmlFor="ota-ip">{t('ota.field.ip')}</Label><Input id="ota-ip" value={ip} onChange={(e) => setIp(e.target.value)} placeholder="192.168.10.11" /></div>
                        <div className="grid gap-1"><Label htmlFor="ota-r">{t('ota.field.role')}</Label>
                            <select id="ota-r" className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={role} onChange={(e) => setRole(e.target.value)}>
                                {ROLES.map((r) => <option key={r} value={r}>{t(`ota.role.${r}`)}</option>)}
                            </select></div>
                        <div className="grid gap-1"><Label htmlFor="ota-v">{t('ota.field.vendor')}</Label><Input id="ota-v" value={vendor} onChange={(e) => setVendor(e.target.value)} /></div>
                        <div className="grid gap-1"><Label htmlFor="ota-m">{t('ota.field.model')}</Label><Input id="ota-m" value={model} onChange={(e) => setModel(e.target.value)} /></div>
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!name.trim() || save.isPending}>{t('common.create')}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

/**
 * The OT asset inventory: every asset whatever found it, with where its
 * values came from, its zone, its vulnerabilities and exposure; the
 * discovery (what OpenEdge knows, a CSV/XLSX file, Zeek logs).
 */
export default function OtAssetsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const { org, writer } = useOtOrg();
    const [params] = useSearchParams();
    const [f, setF] = useState<AssetFilter>({ lifecycle: '', zone_id: Number(params.get('zone')) || undefined });
    const [dialog, setDialog] = useState<'' | 'new' | 'csv' | 'zeek'>('');
    const list = useQuery({ queryKey: ['ota', 'assets', org, f], queryFn: () => otApi.list(org as number, { ...f, limit: 2000 }), enabled: !!org });
    const zones = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org as number), enabled: !!org, staleTime: 60_000 });
    const sync = useMutation({
        mutationFn: () => otApi.sync(org as number),
        onSuccess: (s) => { void qc.invalidateQueries({ queryKey: ['ota'] }); showApiSuccess(t('ota.synced', { created: s.created, updated: s.updated })); },
        onError: (e) => showApiError(e, t('ota.sync_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const rows = list.data?.assets ?? [];
    const lang = i18n.language;
    const fmtDate = (s: string | null) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) : '—');
    const set = (patch: Partial<AssetFilter>) => setF((x) => ({ ...x, ...patch }));
    return (
        <div className="space-y-4">
            <PageHeader title={t('ota.title')} icon={Boxes} description={t('ota.help')} secondaryActions={<>
                <OrgPicker />
                <ReportButton org={org} />
                <Button variant="outline" size="sm" onClick={() => void otApi.exportCsv(org, lang.startsWith('en') ? 'en' : 'it').then((b) => download(b, 'ot-assets.csv'))}>
                    <Download className="mr-1 size-4" aria-hidden />CSV</Button>
                {writer && <>
                    <Button variant="outline" size="sm" onClick={() => sync.mutate()} disabled={sync.isPending}>
                        <RefreshCw className="mr-1 size-4" aria-hidden />{t('ota.sync')}</Button>
                    <Button variant="outline" size="sm" onClick={() => setDialog('csv')}><FileSpreadsheet className="mr-1 size-4" aria-hidden />{t('ota.import_csv')}</Button>
                    <Button variant="outline" size="sm" onClick={() => setDialog('zeek')}><Network className="mr-1 size-4" aria-hidden />{t('ota.import_zeek')}</Button>
                </>}
            </>} actions={writer ? <Button size="sm" onClick={() => setDialog('new')}><Plus className="mr-1 size-4" aria-hidden />{t('ota.new')}</Button> : undefined} />
            <KpiGrid>
                <KpiTile label={t('ota.kpi.assets')} value={String(list.data?.total ?? 0)} />
                <KpiTile label={t('ota.kpi.vulnerable')} value={String(rows.filter((a) => a.vulnerabilities + a.suggested_vulnerabilities > 0).length)}
                    tone={rows.some((a) => a.kev) ? 'critical' : undefined} help={t('ota.kpi.vulnerable_help')} />
                <KpiTile label={t('ota.kpi.no_zone')} value={String(rows.filter((a) => !a.zone_id && a.lifecycle !== 'decommissioned').length)} help={t('ota.kpi.no_zone_help')} />
                <KpiTile label={t('ota.kpi.pending')} value={String(rows.filter((a) => Object.keys(a.pending).length > 0).length)} help={t('ota.kpi.pending_help')} />
            </KpiGrid>
            <div className="flex flex-wrap items-end gap-2">
                <Input className="w-64" placeholder={t('ota.search')} aria-label={t('ota.search')} value={f.q ?? ''} onChange={(e) => set({ q: e.target.value })} />
                <select aria-label={t('ota.field.role')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={f.role ?? ''} onChange={(e) => set({ role: e.target.value })}>
                    <option value="">{t('ota.all_roles')}</option>
                    {ROLES.map((r) => <option key={r} value={r}>{t(`ota.role.${r}`)}</option>)}
                </select>
                <select aria-label={t('ota.field.zone')} className="h-9 rounded-md border border-input bg-background px-2 text-sm"
                    value={f.no_zone ? 'none' : String(f.zone_id ?? '')} onChange={(e) => set(e.target.value === 'none' ? { no_zone: true, zone_id: undefined } : { no_zone: false, zone_id: Number(e.target.value) || undefined })}>
                    <option value="">{t('ota.all_zones')}</option>
                    <option value="none">{t('ota.no_zone')}</option>
                    {(zones.data?.zones ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                </select>
                <select aria-label={t('ota.field.lifecycle')} className="h-9 rounded-md border border-input bg-background px-2 text-sm" value={f.lifecycle ?? ''} onChange={(e) => set({ lifecycle: e.target.value })}>
                    <option value="">{t('ota.all_lifecycles')}</option>
                    {['in_service', 'spare', 'decommissioned'].map((l) => <option key={l} value={l}>{t(`ota.lifecycle.${l}`)}</option>)}
                </select>
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={!!f.vulnerable} onChange={(e) => set({ vulnerable: e.target.checked })} />{t('ota.only_vulnerable')}</label>
                <label className="flex min-h-9 items-center gap-2 text-sm"><input type="checkbox" checked={!!f.pending} onChange={(e) => set({ pending: e.target.checked })} />{t('ota.only_pending')}</label>
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? (
                    <EmptyState icon={Boxes} title={t('ota.empty')} description={t('ota.empty_help')}
                        action={writer ? <Button size="sm" onClick={() => sync.mutate()}><RefreshCw className="mr-1 size-4" aria-hidden />{t('ota.sync')}</Button> : undefined} />
                ) : (
                    <div className="overflow-x-auto rounded-md border">
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('ota.field.name')}</TableHead><TableHead>{t('ota.field.role')}</TableHead>
                                <TableHead>{t('ota.vendor_model')}</TableHead><TableHead className="hidden lg:table-cell">{t('ota.field.firmware_version')}</TableHead>
                                <TableHead>{t('ota.address')}</TableHead><TableHead>{t('ota.field.zone')}</TableHead>
                                <TableHead className="text-right">{t('ota.field.criticality')}</TableHead><TableHead>{t('ota.vulns')}</TableHead>
                                <TableHead className="hidden xl:table-cell">{t('ota.sources')}</TableHead><TableHead className="hidden xl:table-cell">{t('ota.last_seen')}</TableHead>
                            </TableRow></TableHeader>
                            <TableBody>{rows.map((a) => (
                                <TableRow key={a.id} className="cursor-pointer" onClick={() => navigate(`/ot/assets/${a.id}`)}>
                                    <TableCell className="min-w-44">
                                        <Link to={`/ot/assets/${a.id}`} className="font-medium hover:underline" onClick={(e) => e.stopPropagation()}>{a.name}</Link>
                                        {a.lifecycle !== 'in_service' && <span className="ml-2 text-xs text-muted-foreground">{t(`ota.lifecycle.${a.lifecycle}`)}</span>}
                                        {Object.keys(a.pending).length > 0 && <AlertTriangle className="ml-1 inline size-3.5 text-amber-600" aria-label={t('ota.has_pending')} />}
                                    </TableCell>
                                    <TableCell className="text-sm">{t(`ota.role.${a.role}`, { defaultValue: a.role })}</TableCell>
                                    <TableCell className="text-sm">{[a.vendor, a.model].filter(Boolean).join(' · ') || '—'}</TableCell>
                                    <TableCell className="hidden text-sm lg:table-cell">{a.firmware_version || '—'}</TableCell>
                                    <TableCell className="font-mono text-xs">{a.ip || '—'}{a.mac && <div className="text-muted-foreground">{a.mac}</div>}</TableCell>
                                    <TableCell className="text-sm">{a.zone_name || <span className="text-muted-foreground">—</span>}</TableCell>
                                    <TableCell className="text-right tabular-nums">{a.criticality}</TableCell>
                                    <TableCell>
                                        <div className="flex flex-wrap items-center gap-1">
                                            {a.vulnerabilities + a.suggested_vulnerabilities > 0
                                                ? <StatusBadge tone={a.vulnerabilities > 0 ? 'critical' : 'warning'}>{a.vulnerabilities + a.suggested_vulnerabilities}</StatusBadge>
                                                : <span className="text-xs text-muted-foreground">—</span>}
                                            {a.kev && <KevBadge />}
                                            <ExposureBadge value={a.exposure} />
                                        </div>
                                    </TableCell>
                                    <TableCell className="hidden xl:table-cell"><SourceBadges sources={a.sources} /></TableCell>
                                    <TableCell className="hidden text-xs xl:table-cell">{fmtDate(a.last_seen)}</TableCell>
                                </TableRow>
                            ))}</TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
            {dialog === 'new' && <NewAsset org={org} onClose={(id) => { setDialog(''); if (id) navigate(`/ot/assets/${id}`); }} />}
            {dialog === 'csv' && <CsvImportDialog org={org} onClose={() => setDialog('')} />}
            {dialog === 'zeek' && <ZeekImportDialog org={org} onClose={() => setDialog('')} />}
        </div>
    );
}
