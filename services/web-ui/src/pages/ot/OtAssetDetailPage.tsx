import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ChevronDown, FileUp, Lock, Paperclip, Pencil, Trash2 } from '@/components/icons';
import { otApi, type AssetFile, type Flow, type OtAsset, type VulnMatch } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { IconButton } from '@/components/ui/icon-button';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { PriorityMark } from '@/components/ui/priority-mark';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { KpiGrid, KpiTile } from '@/components/verticals/kit';
import { AssetFormDialog } from '@/components/ot/AssetForm';
import { KevBadge } from '@/components/ot/common';
import { useVulnActions, type VulnActions } from '@/components/ot/useVulnActions';
import { VulnDetail, VulnStatus } from '@/components/ot/VulnDetail';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtDay, fmtWhen } from '@/lib/mesFormat';
import { download, exposureTone } from '@/lib/otAssets';
import { severityPriority } from '@/lib/status';
import { cn } from '@/lib/utils';

const IDENTITY = ['role', 'vendor', 'model', 'product_family', 'order_number', 'firmware_version', 'hardware_version', 'serial', 'cpe', 'ip', 'mac', 'hostname'] as const;
// Shown elsewhere on the page too: here for where they come from and to give them back to discovery.
const ELSEWHERE = ['name', 'line'] as const;
const MONO = new Set<string>(['cpe', 'ip', 'mac', 'hostname', 'order_number', 'serial']);
const none = <span className="text-muted-foreground">–</span>;

function Panel({ title, note, actions, children, className }: { title: string; note?: ReactNode; actions?: ReactNode; children: ReactNode; className?: string }) {
    return (
        <section className={cn('overflow-hidden rounded-lg border bg-card', className)}>
            <header className="flex min-h-12 flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b px-4 py-2">
                <h2 className="text-base font-semibold">{title}</h2>
                {actions}
                {note && <p className="w-full text-sm text-muted-foreground">{note}</p>}
            </header>
            {children}
        </section>
    );
}

function Thumb({ org, asset, file }: { org: number; asset: number; file: AssetFile }) {
    const [url, setUrl] = useState<string>('');
    useEffect(() => {
        let u = '';
        void otApi.fileBlob(org, asset, file.id).then((b) => { u = URL.createObjectURL(b); setUrl(u); }).catch(() => undefined);
        return () => { if (u) URL.revokeObjectURL(u); };
    }, [org, asset, file.id]);
    return url ? <img src={url} alt={file.filename} className="aspect-[4/3] w-full rounded-md border object-cover" /> : <div className="aspect-[4/3] w-full rounded-md border bg-muted" />;
}

/** What the asset itself, or another source, said differently from the person. */
function PendingValues({ a, writer, busy, onResolve }: {
    a: OtAsset; writer: boolean; busy: boolean; onResolve: (field: string, source: string, action: 'accept' | 'dismiss') => void;
}) {
    const { t } = useTranslation();
    const rows = Object.entries(a.pending).flatMap(([field, list]) => list.map((p) => ({ field, ...p })));
    if (rows.length === 0) return null;
    const now = (f: string) => (f === 'zone' ? a.zone_name : String((a as unknown as Record<string, unknown>)[f] ?? ''));
    return (
        <Panel title={t('ota.pending_title')} note={t('ota.pending_help')}>
            <div aria-live="polite">
                <Table>
                    <TableHeader><TableRow><TableHead>{t('ota.pending_field')}</TableHead><TableHead>{t('ota.pending_current')}</TableHead><TableHead>{t('ota.pending_found')}</TableHead>
                        {writer && <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                    <TableBody>{rows.map((p) => (
                        <TableRow key={p.field + p.source}>
                            <TableCell className="font-medium">{t(`ota.field.${p.field}`, { defaultValue: p.field })}</TableCell>
                            <TableCell>{now(p.field) || none}</TableCell>
                            <TableCell><div><span className="font-medium">{p.value}</span><span className="block text-xs text-muted-foreground">{t(`ota.source.${p.source}`, { defaultValue: p.source })}, {fmtWhen(p.at)}</span></div></TableCell>
                            {writer && <TableCell><div className="flex justify-end gap-2">
                                <Button size="sm" variant="outline" disabled={busy} onClick={() => onResolve(p.field, p.source, 'accept')}>{t('ota.accept')}</Button>
                                <Button size="sm" variant="ghost" disabled={busy} onClick={() => onResolve(p.field, p.source, 'dismiss')}>{t('ota.ignore')}</Button>
                            </div></TableCell>}
                        </TableRow>
                    ))}</TableBody>
                </Table>
            </div>
        </Panel>
    );
}

/** One line per vulnerability, the worst open. */
function Vulnerabilities({ list, writer, actions }: { list: VulnMatch[]; writer: boolean; actions: VulnActions }) {
    const { t, i18n } = useTranslation();
    const rows = useMemo(() => [...list].sort((a, b) => Number(a.status === 'dismissed') - Number(b.status === 'dismissed') || Number(b.kev) - Number(a.kev) || (b.score ?? 0) - (a.score ?? 0)), [list]);
    const [open, setOpen] = useState<number | null>(rows[0]?.status === 'dismissed' ? null : rows[0]?.id ?? null);
    if (rows.length === 0) return <p className="p-4 text-sm text-muted-foreground">{t('ota.vuln.none')}</p>;
    return (
        <ul className="divide-y">
            {rows.map((m) => (
                <li key={m.id}>
                    <button type="button" aria-expanded={open === m.id} onClick={() => setOpen(open === m.id ? null : m.id)}
                        className="flex w-full items-start gap-3 px-4 py-3 text-left text-sm hover:bg-accent focus-visible:-outline-offset-2">
                        <PriorityMark level={severityPriority(m.severity)} active={m.status !== 'dismissed'} label={t(`ota.severity.${m.severity}`)} className="mt-0.5 size-[1.125rem]" />
                        <span className="min-w-0 flex-1">
                            <span className="block font-medium">{m.title || m.tracking_id}</span>
                            <span className="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                                <span className="font-mono">{m.cve || m.tracking_id}</span>
                                {m.score != null && <span>CVSS {new Intl.NumberFormat(i18n.language, { minimumFractionDigits: 1 }).format(m.score)}</span>}
                                {m.kev && <KevBadge />}
                                <span className="sm:hidden"><VulnStatus m={m} /></span>
                            </span>
                        </span>
                        <span className="max-sm:hidden"><VulnStatus m={m} /></span>
                        <ChevronDown className={cn('mt-0.5 size-4 shrink-0 text-muted-foreground transition-transform', open === m.id && 'rotate-180')} aria-hidden />
                    </button>
                    {open === m.id && <VulnDetail m={m} writer={writer} actions={actions} onAsset />}
                </li>
            ))}
        </ul>
    );
}

/** The flows seen on the network, from this asset's side. */
function Flows({ flows, id }: { flows: Flow[]; id: number }) {
    const { t, i18n } = useTranslation();
    if (flows.length === 0) return <p className="p-4 text-sm text-muted-foreground">{t('ota.flows_none')}</p>;
    return (
        <Table>
            <TableHeader><TableRow><TableHead>{t('ota.flow.other')}</TableHead><TableHead>{t('ota.flow.way')}</TableHead><TableHead>{t('ota.flow.service')}</TableHead>
                <TableHead className="text-right">{t('ota.flow.connections')}</TableHead><TableHead>{t('ota.last_seen')}</TableHead></TableRow></TableHeader>
            <TableBody>{flows.map((f) => {
                const out = f.src_asset_id === id;
                const other = out ? { id: f.dst_asset_id, name: f.dst_name, ip: f.dst_ip, zone: f.dst_zone } : { id: f.src_asset_id, name: f.src_name, ip: f.src_ip, zone: f.src_zone };
                return (
                    <TableRow key={f.id}>
                        <TableCell><div>
                            {other.id && other.id !== id ? <Link className="font-medium hover:underline" to={`/ot/assets/${other.id}`}>{other.name || other.ip}</Link> : <span className="font-medium">{other.name || other.ip}</span>}
                            <span className="block text-xs text-muted-foreground">{other.zone}<span className="sm:hidden">{other.zone && ', '}{t(out ? 'ota.flow.out' : 'ota.flow.in').toLowerCase()}</span></span>
                        </div></TableCell>
                        <TableCell className="max-sm:hidden!">{t(out ? 'ota.flow.out' : 'ota.flow.in')}</TableCell>
                        <TableCell><span className="whitespace-nowrap">{f.service && `${f.service} `}<span className="font-mono text-xs text-muted-foreground">{f.port}/{f.transport}</span></span></TableCell>
                        <TableCell className="text-right max-sm:hidden!">{f.connections.toLocaleString(i18n.language)}</TableCell>
                        <TableCell className="whitespace-nowrap">{fmtWhen(f.last_seen)}</TableCell>
                    </TableRow>
                );
            })}</TableBody>
        </Table>
    );
}

export default function OtAssetDetailPage() {
    const { id: idParam } = useParams();
    const id = Number(idParam);
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const { org, writer } = useOtOrg();
    const q = useQuery({ queryKey: ['ota', 'asset', org, id], queryFn: () => otApi.get(org as number, id), enabled: !!org && id > 0 });
    const [editing, setEditing] = useState(false);
    const vulnActions = useVulnActions(org ?? 0);
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const resolve = useMutation({
        mutationFn: ({ field, source, action }: { field: string; source: string; action: 'accept' | 'dismiss' | 'unlock' }) => otApi.resolve(org as number, id, field, source, action),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('ota.save_failed')),
    });
    const upload = useMutation({
        mutationFn: (f: File) => otApi.addFile(org as number, id, f),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('ota.file_failed')),
    });
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const a = q.data?.asset;
    const lang = i18n.language;
    const del = async () => {
        if (!(await confirmAction({ title: t('ota.delete_q'), description: t('ota.delete_help'), destructive: true }))) return;
        try {
            await otApi.remove(org, id);
            // Not the asset itself, still on screen for a moment: it is gone.
            void qc.invalidateQueries({ queryKey: ['ota'], predicate: (x) => x.queryKey[1] !== 'asset' });
            navigate('/ot/assets');
        } catch (e) { showApiError(e, t('ota.save_failed')); }
    };
    const removeFile = async (f: AssetFile) => {
        if (!(await confirmAction({ title: t('ota.file_delete_q', { name: f.filename }), destructive: true }))) return;
        await otApi.removeFile(org, id, f.id).then(refresh).catch((e) => showApiError(e, t('ota.file_delete_failed')));
    };
    // A field a person emptied stays in sight: it is locked, and can be unlocked.
    const fields = a ? [...ELSEWHERE.filter((f) => a.field_sources[f] || a.locked.includes(f)), ...IDENTITY.filter((f) => a[f] || a.locked.includes(f))] : [];
    const unknown = a ? IDENTITY.filter((f) => !a[f] && !a.locked.includes(f)) : [];
    const fieldLabel = (f: string) => t(`ota.field.${f}`, { defaultValue: f });
    const link = (name: string | undefined, to?: string) => name && (to ? <Link className="text-primary hover:underline" to={to}>{name}</Link> : name);
    return (
        <QueryState isLoading={q.isLoading} error={q.data ? undefined : q.error} onRetry={() => void q.refetch()}>
            {a && q.data && (
                <div className="space-y-6">
                    <PageHeader title={a.name} breadcrumbs={[{ label: t('ota.title'), to: '/ot/assets' }, { label: a.name }]}
                        description={[t(`ota.role.${a.role}`, { defaultValue: a.role }), [a.vendor, a.model].filter(Boolean).join(' '), a.zone_name || t('ota.no_zone'), a.lifecycle !== 'in_service' && t(`ota.lifecycle.${a.lifecycle}`)].filter(Boolean).join(', ')}
                        actions={writer ? <>
                            <Button onClick={() => setEditing(true)}><Pencil className="size-4" aria-hidden />{t('common.edit')}</Button>
                            <MoreActions actions={[{ id: 'delete', label: t('ota.delete'), icon: Trash2, destructive: true, onSelect: () => void del() }]} />
                        </> : undefined} />
                    <KpiGrid className="md:grid-cols-4 xl:grid-cols-4">
                        <KpiTile label={t('ota.exposure')} value={a.exposure ? Math.round(a.exposure).toLocaleString(lang) : none} unit={a.exposure ? t('ota.exposure_unit') : undefined} tone={a.exposure && exposureTone(a.exposure) !== 'info' ? exposureTone(a.exposure) : undefined} help={t('ota.exposure_help')} />
                        <KpiTile label={t('ota.max_cvss')} value={a.max_cvss != null ? a.max_cvss.toLocaleString(lang, { minimumFractionDigits: 1 }) : none}
                            period={a.kev ? <span className="font-medium text-status-critical">{t('ota.kev_short')}</span> : undefined} help={t('ota.max_cvss_help')} />
                        <KpiTile label={fieldLabel('criticality')} value={<span className="inline-block first-letter:uppercase">{t(`ota.crit.${a.criticality}`)}</span>} help={t('ota.criticality_help')} />
                        <KpiTile label={t('ota.last_seen')} value={a.last_seen ? fmtWhen(a.last_seen) : none} period={a.first_seen ? t('ota.since', { date: fmtDay(a.first_seen) }) : undefined} />
                    </KpiGrid>

                    <div className="grid items-start gap-6 xl:grid-cols-[minmax(0,1fr)_26rem]">
                        <div className="min-w-0 space-y-6">
                            <PendingValues a={a} writer={writer} busy={resolve.isPending} onResolve={(field, source, action) => resolve.mutate({ field, source, action })} />
                            <Panel title={t('ota.vulns')}><Vulnerabilities key={id} list={q.data.vulnerabilities} writer={writer} actions={vulnActions} /></Panel>
                            <Panel title={t('ota.flows')}><Flows flows={q.data.flows} id={id} /></Panel>
                            <Panel title={t('ota.files')} actions={writer ? (
                                <Button asChild size="sm" variant="outline"><label className="cursor-pointer focus-within:outline-2 focus-within:outline-ring">
                                    <FileUp className="size-4" aria-hidden />{t('ota.add_file')}
                                    <input type="file" className="sr-only" accept="image/*,.pdf,.txt,.csv,.xlsx,.docx,.zip"
                                        onChange={(e) => { const f = e.target.files?.[0]; if (f) upload.mutate(f); e.target.value = ''; }} />
                                </label></Button>) : undefined}>
                                {q.data.files.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{t('ota.files_none')}</p> : (
                                    <ul className="grid grid-cols-2 gap-4 p-4 sm:grid-cols-3 2xl:grid-cols-4">{q.data.files.map((f) => (
                                        <li key={f.id} className="min-w-0 space-y-1.5 text-sm">
                                            {f.content_type.startsWith('image/') ? <Thumb org={org} asset={id} file={f} />
                                                : <div className="flex aspect-[4/3] w-full items-center justify-center rounded-md border bg-muted"><Paperclip className="size-6 text-muted-foreground" aria-hidden /></div>}
                                            <div className="flex items-center gap-1">
                                                <button type="button" className="min-w-0 flex-1 truncate text-left hover:underline" title={f.filename}
                                                    onClick={() => void otApi.fileBlob(org, id, f.id).then((b) => download(b, f.filename)).catch((e) => showApiError(e, t('ota.file_get_failed')))}>{f.filename}</button>
                                                {writer && <IconButton icon={Trash2} size="sm" variant="ghost" label={t('ota.file_delete', { name: f.filename })} onClick={() => void removeFile(f)} />}
                                            </div>
                                        </li>
                                    ))}</ul>
                                )}
                            </Panel>
                        </div>
                        <div className="min-w-0 space-y-6">
                            <Panel title={t('ota.identity')} note={t('ota.identity_note')}>
                                <DetailList className="px-4 py-1">
                                    {fields.map((f) => {
                                        const src = a.field_sources[f];
                                        const locked = a.locked.includes(f);
                                        return (
                                            <DetailItem key={f} label={fieldLabel(f)}>
                                                <span className={cn(MONO.has(f) && 'font-mono text-xs')}>{(f === 'role' ? a.role && t(`ota.role.${a.role}`, { defaultValue: a.role }) : a[f]) || none}</span>
                                                {(src || locked) && (
                                                    <span className="flex items-center justify-end gap-1 text-xs font-normal text-muted-foreground" title={src ? fmtWhen(src.at) : undefined}>
                                                        {src ? t(`ota.source.${src.source}`, { defaultValue: src.source }) : t('ota.locked')}
                                                        {locked && (writer
                                                            ? <IconButton icon={Lock} size="sm" className="-my-1.5 size-7" label={t('ota.unlock_field', { field: fieldLabel(f) })} onClick={() => resolve.mutate({ field: f, source: '', action: 'unlock' })} />
                                                            : <Lock className="size-3.5" aria-label={t('ota.locked')} />)}
                                                    </span>
                                                )}
                                            </DetailItem>
                                        );
                                    })}
                                    {a.protocols.length > 0 && <DetailItem label={t('ota.protocols')}>{a.protocols.join(', ')}</DetailItem>}
                                    {a.ports.length > 0 && <DetailItem label={t('ota.ports')}><ul>{a.ports.map((p) => (
                                        <li key={`${p.port}/${p.transport}`}>{p.service && <span className="font-normal text-muted-foreground">{p.service} </span>}<span className="font-mono text-xs">{p.port}/{p.transport}</span></li>
                                    ))}</ul></DetailItem>}
                                </DetailList>
                                {unknown.length > 0 && <p className="border-t px-4 py-3 text-xs text-muted-foreground">{t('ota.not_known', { fields: unknown.map(fieldLabel).join(', ') })}</p>}
                            </Panel>
                            <Panel title={t('ota.context')}>
                                <DetailList className="px-4 py-1">
                                    <DetailItem label={fieldLabel('zone')}>{link(a.zone_name, '/ot/zones')}</DetailItem>
                                    <DetailItem label={fieldLabel('lifecycle')}>{t(`ota.lifecycle.${a.lifecycle}`)}</DetailItem>
                                    <DetailItem label={fieldLabel('end_of_support')}>{a.end_of_support && <span className={cn(new Date(a.end_of_support) < new Date() && 'text-status-warning')}>{fmtDay(a.end_of_support)}{new Date(a.end_of_support) < new Date() && <span className="block text-xs font-normal">{t('ota.support_over')}</span>}</span>}</DetailItem>
                                    <DetailItem label={t('ota.place')}>{[a.site_name, a.area_name, a.line].filter(Boolean).join(', ')}</DetailItem>
                                    <DetailItem label={fieldLabel('owner')}>{a.owner_name}</DetailItem>
                                    <DetailItem label={fieldLabel('gateway_id')}>{link(a.gateway_name, a.gateway_id ? '/gateways' : undefined)}</DetailItem>
                                    <DetailItem label={fieldLabel('cmms_asset_id')}>{link(a.cmms_asset_name, a.cmms_asset_id ? '/cmms/assets' : undefined)}</DetailItem>
                                    <DetailItem label={fieldLabel('machine_id')}>{link(a.machine_name)}</DetailItem>
                                </DetailList>
                                {a.notes && <div className="border-t px-4 py-3 text-sm"><h3 className="text-muted-foreground">{fieldLabel('notes')}</h3><p className="whitespace-pre-wrap break-words">{a.notes}</p></div>}
                            </Panel>
                            <CustomFieldsCard entity="ot_asset" id={id} />
                            <Panel title={t('ota.sources')}>
                                {q.data.sources.length === 0 ? <p className="p-4 text-sm text-muted-foreground">{t('ota.sources_none')}</p> : (
                                    <ul className="divide-y px-4 text-sm">{q.data.sources.map((s) => (
                                        <li key={s.source + s.source_ref} className="py-2.5">
                                            <span className="flex items-baseline justify-between gap-4"><span className="font-medium" title={t(`ota.source_help.${s.source}`, { defaultValue: '' })}>{t(`ota.source.${s.source}`, { defaultValue: s.source })}</span>
                                                <span className="shrink-0 text-xs text-muted-foreground">{t('ota.confidence', { value: s.confidence })}</span></span>
                                            <span className="block break-words font-mono text-xs text-muted-foreground">{s.source_ref}</span>
                                            <span className="block text-xs text-muted-foreground">{t('ota.seen', { first: fmtDay(s.first_seen), last: fmtWhen(s.last_seen) })}</span>
                                        </li>
                                    ))}</ul>
                                )}
                            </Panel>
                        </div>
                    </div>
                    {editing && <AssetFormDialog org={org} asset={a} onClose={() => setEditing(false)} />}
                </div>
            )}
        </QueryState>
    );
}
