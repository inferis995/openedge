import { useState } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, Network, Plus } from '@/components/icons';
import { otApi, type AssetFilter, type OtAsset } from '@/api/otAssets';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DataTablePagination } from '@/components/ui/data-table';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Field } from '@/components/ui/field';
import { FilterChip, SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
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
import { usePagination } from '@/hooks/useDataTable';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { fmtWhen } from '@/lib/mesFormat';
import { download, ROLES } from '@/lib/otAssets';
import { NativeSelect } from '@/components/ui/native-select';
import { cn } from '@/lib/utils';

const none = <span className="text-muted-foreground">–</span>;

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
                <form className="grid gap-4" onSubmit={(e) => { e.preventDefault(); if (name.trim()) save.mutate(); }}>
                    <Field label={t('ota.field.name')} htmlFor="ota-n"><Input id="ota-n" value={name} onChange={(e) => setName(e.target.value)} autoFocus /></Field>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('ota.field.role')} htmlFor="ota-r">
                            <NativeSelect id="ota-r" className="w-full" value={role} onChange={(e) => setRole(e.target.value)}>
                                {ROLES.map((r) => <option key={r} value={r}>{t(`ota.role.${r}`)}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('ota.field.ip')} htmlFor="ota-ip" optional><Input id="ota-ip" value={ip} onChange={(e) => setIp(e.target.value)} placeholder="192.168.10.11" /></Field>
                        <Field label={t('ota.field.vendor')} htmlFor="ota-v" optional><Input id="ota-v" value={vendor} onChange={(e) => setVendor(e.target.value)} /></Field>
                        <Field label={t('ota.field.model')} htmlFor="ota-m" optional><Input id="ota-m" value={model} onChange={(e) => setModel(e.target.value)} /></Field>
                    </div>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => onClose()}>{t('common.cancel')}</Button>
                        <Button type="submit" disabled={!name.trim() || save.isPending}>{t('ota.create')}</Button>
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
    const rows = list.data?.assets ?? [];
    const pager = usePagination(rows, 50);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const lang = i18n.language;
    const set = (patch: Partial<AssetFilter>) => { setF((x) => ({ ...x, ...patch })); pager.setPage(0); };
    const filtered = !!(f.q || f.role || f.zone_id || f.no_zone || f.lifecycle || f.vulnerable || f.pending);
    const blank = list.data?.assets.length === 0 && !filtered;
    // Not known yet is not zero.
    const count = (is: (a: OtAsset) => boolean) => (list.data ? rows.filter(is).length.toLocaleString(lang) : none);
    const kev = rows.filter((a) => a.kev).length;
    const exportCsv = () => void otApi.exportCsv(org, lang.startsWith('en') ? 'en' : 'it').then((b) => download(b, 'ot-assets.csv')).catch((e) => showApiError(e, t('ota.report_failed')));
    return (
        <div className="space-y-6">
            <PageHeader title={t('ota.title')} description={t('ota.help')} secondaryActions={<>
                <OrgPicker />
                <ReportButton org={org} extra={[{ label: t('ota.export_csv'), onSelect: exportCsv }]} />
                {writer && (
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild><Button variant="outline" disabled={sync.isPending}>{t('ota.import_menu')}<ChevronDown className="size-4" aria-hidden /></Button></DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                            <DropdownMenuItem onSelect={() => sync.mutate()}>{t('ota.sync')}</DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => setDialog('csv')}>{t('ota.import_csv')}</DropdownMenuItem>
                            <DropdownMenuItem onSelect={() => setDialog('zeek')}>{t('ota.import_zeek')}</DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                )}
            </>} actions={writer ? <Button variant={blank ? 'outline' : 'default'} onClick={() => setDialog('new')}><Plus className="size-4" aria-hidden />{t('ota.new')}</Button> : undefined} />
            <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                <KpiTile label={t('ota.kpi.assets')} value={list.data ? list.data.total.toLocaleString(lang) : none} />
                <KpiTile label={t('ota.kpi.vulnerable')} value={count((a) => a.vulnerabilities + a.suggested_vulnerabilities > 0)} help={t('ota.kpi.vulnerable_help')}
                    period={kev > 0 ? <span className="font-medium text-status-critical">{t('ota.kpi.kev', { count: kev })}</span> : undefined} />
                <KpiTile label={t('ota.kpi.no_zone')} value={count((a) => !a.zone_id && a.lifecycle !== 'decommissioned')} help={t('ota.kpi.no_zone_help')} />
                <KpiTile label={t('ota.kpi.pending')} value={count((a) => Object.keys(a.pending).length > 0)} help={t('ota.kpi.pending_help')} />
            </KpiGrid>
            <div className="space-y-4">
                {!blank && <Toolbar>
                    <SearchInput placeholder={t('ota.search')} value={f.q ?? ''} onValueChange={(q) => set({ q })} className="sm:w-72" />
                    <NativeSelect aria-label={t('ota.field.role')} className="max-sm:flex-1" value={f.role ?? ''} onChange={(e) => set({ role: e.target.value })}>
                        <option value="">{t('ota.all_roles')}</option>
                        {ROLES.map((r) => <option key={r} value={r}>{t(`ota.role.${r}`)}</option>)}
                    </NativeSelect>
                    <NativeSelect aria-label={t('ota.field.zone')} className="max-sm:flex-1"
                        value={f.no_zone ? 'none' : String(f.zone_id ?? '')} onChange={(e) => set(e.target.value === 'none' ? { no_zone: true, zone_id: undefined } : { no_zone: false, zone_id: Number(e.target.value) || undefined })}>
                        <option value="">{t('ota.all_zones')}</option>
                        <option value="none">{t('ota.no_zone')}</option>
                        {(zones.data?.zones ?? []).map((z) => <option key={z.id} value={z.id}>{z.name}</option>)}
                    </NativeSelect>
                    <NativeSelect aria-label={t('ota.field.lifecycle')} className="max-sm:flex-1" value={f.lifecycle ?? ''} onChange={(e) => set({ lifecycle: e.target.value })}>
                        <option value="">{t('ota.all_lifecycles')}</option>
                        {['in_service', 'spare', 'decommissioned'].map((l) => <option key={l} value={l}>{t(`ota.lifecycle.${l}`)}</option>)}
                    </NativeSelect>
                    <FilterChip pressed={!!f.vulnerable} onPressedChange={(vulnerable) => set({ vulnerable })}>{t('ota.only_vulnerable')}</FilterChip>
                    <FilterChip pressed={!!f.pending} onPressedChange={(pending) => set({ pending })}>{t('ota.only_pending')}</FilterChip>
                </Toolbar>}
                <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                    {rows.length === 0 ? (
                        <div className="rounded-lg border bg-card">
                            {filtered
                                ? <EmptyState icon={Network} title={t('empty.no_match')} action={<Button variant="outline" onClick={() => setF({ lifecycle: '' })}>{t('tagsPage.clear_filters')}</Button>} />
                                : <EmptyState icon={Network} title={t('ota.empty')} description={t('ota.empty_help')} action={writer ? (
                                    <div className="flex flex-wrap justify-center gap-2">
                                        <Button onClick={() => sync.mutate()} disabled={sync.isPending}>{t('ota.start_sync')}</Button>
                                        <Button variant="outline" onClick={() => setDialog('csv')}>{t('ota.start_file')}</Button>
                                    </div>
                                ) : undefined} />}
                        </div>
                    ) : (
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow>
                                    <TableHead>{t('ota.field.name')}</TableHead><TableHead>{t('ota.vendor_model')}</TableHead>
                                    <TableHead>{t('ota.address')}</TableHead><TableHead className="hidden lg:table-cell">{t('ota.field.zone')}</TableHead>
                                    <TableHead className="hidden lg:table-cell">{t('ota.field.criticality')}</TableHead><TableHead className="text-right">{t('ota.vulns')}</TableHead><TableHead>{t('ota.exposure')}</TableHead>
                                    <TableHead className="hidden 2xl:table-cell">{t('ota.sources')}</TableHead><TableHead className="hidden xl:table-cell">{t('ota.last_seen')}</TableHead>
                                </TableRow></TableHeader>
                                <TableBody>{pager.visible.map((a) => {
                                    const vulns = a.vulnerabilities + a.suggested_vulnerabilities;
                                    return (
                                        <TableRow key={a.id} className="cursor-pointer" onClick={() => navigate(`/ot/assets/${a.id}`)}>
                                            <TableCell>
                                                <div className="min-w-0">
                                                    <Link to={`/ot/assets/${a.id}`} className="font-medium hover:underline" onClick={(e) => e.stopPropagation()}>{a.name}</Link>
                                                    <span className="block text-xs text-muted-foreground">{t(`ota.role.${a.role}`, { defaultValue: a.role })}<span className="lg:hidden">{a.zone_name && `, ${a.zone_name}`}</span></span>
                                                    {(a.lifecycle !== 'in_service' || Object.keys(a.pending).length > 0) && (
                                                        <span className="mt-1 flex flex-wrap gap-1 max-sm:justify-end">
                                                            {a.lifecycle !== 'in_service' && <Badge variant="muted">{t(`ota.lifecycle.${a.lifecycle}`)}</Badge>}
                                                            {Object.keys(a.pending).length > 0 && <StatusBadge tone="info"><span title={t('ota.has_pending')}>{t('ota.pending_short')}</span></StatusBadge>}
                                                        </span>
                                                    )}
                                                </div>
                                            </TableCell>
                                            <TableCell className={cn(!a.vendor && !a.model && 'max-sm:hidden!')}>
                                                <div>{[a.vendor, a.model].filter(Boolean).join(' ') || none}
                                                    {a.firmware_version && <span className="block text-xs text-muted-foreground">{t('ota.firmware', { version: a.firmware_version })}</span>}</div>
                                            </TableCell>
                                            <TableCell><div className="font-mono text-xs">{a.ip || none}{a.mac && <span className="block text-muted-foreground sm:max-lg:hidden">{a.mac}</span>}</div></TableCell>
                                            <TableCell className="hidden max-sm:hidden! lg:table-cell">{a.zone_name || none}</TableCell>
                                            <TableCell className="hidden max-sm:hidden! lg:table-cell"><span className="inline-block first-letter:uppercase">{t(`ota.crit.${a.criticality}`, { defaultValue: String(a.criticality) })}</span></TableCell>
                                            <TableCell className={cn('text-right', !vulns && 'max-sm:hidden!')}>
                                                <span className="inline-flex items-center gap-2" title={vulns > 0 ? t('ota.vulns_split', { confirmed: a.vulnerabilities, suggested: a.suggested_vulnerabilities }) : undefined}>
                                                    {a.kev && <KevBadge />}{vulns || none}
                                                </span>
                                            </TableCell>
                                            <TableCell className={cn(!a.exposure && 'max-sm:hidden!')}><ExposureBadge value={a.exposure} /></TableCell>
                                            <TableCell className="hidden max-sm:hidden! 2xl:table-cell"><SourceBadges sources={a.sources} /></TableCell>
                                            <TableCell className="hidden whitespace-nowrap xl:table-cell">{a.last_seen ? fmtWhen(a.last_seen) : none}</TableCell>
                                        </TableRow>
                                    );
                                })}</TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
                <DataTablePagination {...pager} />
            </div>
            {dialog === 'new' && <NewAsset org={org} onClose={(id) => { setDialog(''); if (id) navigate(`/ot/assets/${id}`); }} />}
            {dialog === 'csv' && <CsvImportDialog org={org} onClose={() => setDialog('')} />}
            {dialog === 'zeek' && <ZeekImportDialog org={org} onClose={() => setDialog('')} />}
        </div>
    );
}
