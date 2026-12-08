import { useEffect, useMemo, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Boxes, Check, FileUp, Lock, Paperclip, Pencil, Trash2, Unlock, X } from 'lucide-react';
import { otApi, type AssetInput, type MatchStatus, type OtAsset, type VulnMatch } from '@/api/otAssets';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ConfidenceBadge, ExposureBadge, KevBadge, SeverityBadge, SourceBadges } from '@/components/ot/common';
import { useOtOrg } from '@/hooks/useOtOrg';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { download, ROLES } from '@/lib/otAssets';

const IDENTITY = ['name', 'vendor', 'model', 'product_family', 'order_number', 'firmware_version', 'hardware_version', 'serial', 'cpe', 'ip', 'mac',
    'hostname', 'role', 'line'] as const;
type IdField = typeof IDENTITY[number];

function Section({ title, children, actions }: { title: string; children: React.ReactNode; actions?: React.ReactNode }) {
    return (
        <section className="rounded-lg border bg-card p-4">
            <div className="mb-3 flex items-center justify-between gap-2"><h2 className="text-sm font-semibold">{title}</h2>{actions}</div>
            {children}
        </section>
    );
}

function Thumb({ org, asset, fid, name }: { org: number; asset: number; fid: number; name: string }) {
    const [url, setUrl] = useState<string>('');
    useEffect(() => {
        let u = '';
        void otApi.fileBlob(org, asset, fid).then((b) => { u = URL.createObjectURL(b); setUrl(u); });
        return () => { if (u) URL.revokeObjectURL(u); };
    }, [org, asset, fid]);
    return url ? <img src={url} alt={name} className="h-28 w-40 rounded border object-cover" /> : <div className="h-28 w-40 rounded border bg-muted" />;
}

export default function OtAssetDetailPage() {
    const { id: idParam } = useParams();
    const id = Number(idParam);
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const { org, writer } = useOtOrg();
    const q = useQuery({ queryKey: ['ota', 'asset', org, id], queryFn: () => otApi.get(org as number, id), enabled: !!org && id > 0 });
    const opts = useQuery({ queryKey: ['ota', 'options', org], queryFn: () => otApi.options(org as number), enabled: !!org && writer, staleTime: 60_000 });
    const [editing, setEditing] = useState(false);
    const [draft, setDraft] = useState<AssetInput>({});
    const refresh = () => void qc.invalidateQueries({ queryKey: ['ota'] });
    const save = useMutation({
        mutationFn: (body: AssetInput) => otApi.update(org as number, id, body),
        onSuccess: () => { setEditing(false); setDraft({}); refresh(); showApiSuccess(t('common.saved')); },
        onError: (e) => showApiError(e, t('ota.save_failed')),
    });
    const resolve = useMutation({
        mutationFn: ({ field, source, action }: { field: string; source: string; action: 'accept' | 'dismiss' | 'unlock' }) => otApi.resolve(org as number, id, field, source, action),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('ota.save_failed')),
    });
    const decide = useMutation({
        mutationFn: ({ m, status }: { m: VulnMatch; status: MatchStatus }) => otApi.decide(org as number, m.id, status),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('ota.vuln.decide_failed')),
    });
    const action = useMutation({
        mutationFn: (m: VulnMatch) => otApi.action(org as number, m.id),
        onSuccess: () => { refresh(); showApiSuccess(t('ota.vuln.action_made')); },
        onError: (e) => showApiError(e, t('ota.vuln.action_failed')),
    });
    const upload = useMutation({
        mutationFn: (f: File) => otApi.addFile(org as number, id, f),
        onSuccess: refresh,
        onError: (e) => showApiError(e, t('ota.file_failed')),
    });
    const a = q.data?.asset;
    const lang = i18n.language;
    const fmt = (s: string | null | undefined) => (s ? new Date(s).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) : '—');
    const val = <K extends keyof OtAsset>(k: K): OtAsset[K] | undefined => (k in draft ? (draft as OtAsset)[k] : a?.[k]);
    const pendingFields = useMemo(() => Object.entries(a?.pending ?? {}), [a]);
    if (!org) return <p className="p-6 text-muted-foreground">{t('asm.pick_org')}</p>;
    const del = async () => {
        if (!(await confirmAction({ title: t('ota.delete_q'), description: t('ota.delete_help'), destructive: true }))) return;
        try {
            await otApi.remove(org, id);
            refresh();
            navigate('/ot/assets');
        } catch (e) { showApiError(e, t('ota.save_failed')); }
    };
    const fieldLabel = (f: string) => t(`ota.field.${f}`, { defaultValue: f });
    const sourceOf = (f: string) => a?.field_sources[f];
    return (
        <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
            {a && q.data && (
                <div className="space-y-4">
                    <PageHeader title={a.name} icon={Boxes} breadcrumbs={[{ label: t('ota.title'), to: '/ot/assets' }, { label: a.name }]}
                        description={[t(`ota.role.${a.role}`, { defaultValue: a.role }), a.zone_name, a.ip].filter(Boolean).join(' · ')}
                        secondaryActions={writer ? <Button variant="ghost" size="sm" onClick={() => void del()}><Trash2 className="mr-1 size-4" aria-hidden />{t('common.delete')}</Button> : undefined}
                        actions={writer && !editing ? <Button size="sm" onClick={() => setEditing(true)}><Pencil className="mr-1 size-4" aria-hidden />{t('common.edit')}</Button> : undefined}>
                        <div className="mt-2 flex flex-wrap items-center gap-2">
                            <StatusBadge tone={a.lifecycle === 'in_service' ? 'good' : 'neutral'}>{t(`ota.lifecycle.${a.lifecycle}`)}</StatusBadge>
                            <SourceBadges sources={a.sources} />
                            {a.kev && <KevBadge />}
                            <ExposureBadge value={a.exposure} />
                            <span className="text-xs text-muted-foreground">{t('ota.seen', { first: fmt(a.first_seen), last: fmt(a.last_seen) })}</span>
                        </div>
                    </PageHeader>

                    {pendingFields.length > 0 && (
                        <section className="rounded-lg border border-amber-300 bg-amber-50 p-4 dark:border-amber-800 dark:bg-amber-950/40" aria-live="polite">
                            <h2 className="text-sm font-semibold">{t('ota.pending_title')}</h2>
                            <p className="mb-2 text-xs text-muted-foreground">{t('ota.pending_help')}</p>
                            <ul className="space-y-2">{pendingFields.flatMap(([f, list]) => list.map((p) => (
                                <li key={f + p.source} className="flex flex-wrap items-center gap-2 text-sm">
                                    <span className="font-medium">{fieldLabel(f)}</span>
                                    <span className="text-muted-foreground">{t('ota.pending_now', { value: f === 'zone' ? a.zone_name : String((a as unknown as Record<string, unknown>)[f] ?? '') || '—' })}</span>
                                    <span>→ <b>{p.value}</b></span>
                                    <span className="text-xs text-muted-foreground">({t(`ota.source.${p.source}`, { defaultValue: p.source })}, {fmt(p.at)})</span>
                                    {writer && <>
                                        <Button size="sm" variant="outline" onClick={() => resolve.mutate({ field: f, source: p.source, action: 'accept' })}><Check className="mr-1 size-3.5" aria-hidden />{t('ota.accept')}</Button>
                                        <Button size="sm" variant="ghost" onClick={() => resolve.mutate({ field: f, source: p.source, action: 'dismiss' })}><X className="mr-1 size-3.5" aria-hidden />{t('ota.ignore')}</Button>
                                    </>}
                                </li>
                            )))}</ul>
                        </section>
                    )}

                    <div className="grid gap-4 xl:grid-cols-2">
                        <Section title={t('ota.identity')} actions={editing ? (
                            <div className="flex gap-2">
                                <Button size="sm" variant="outline" onClick={() => { setEditing(false); setDraft({}); }}>{t('common.cancel')}</Button>
                                <Button size="sm" onClick={() => save.mutate(draft)} disabled={Object.keys(draft).length === 0 || save.isPending}>{t('common.save')}</Button>
                            </div>) : undefined}>
                            <p className="mb-3 text-xs text-muted-foreground">{t('ota.identity_help')}</p>
                            <dl className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
                                {IDENTITY.map((f: IdField) => {
                                    const src = sourceOf(f);
                                    const locked = a.locked.includes(f);
                                    return (
                                        <div key={f} className="min-w-0">
                                            <dt className="flex items-center gap-1 text-xs text-muted-foreground">
                                                {fieldLabel(f)}
                                                {locked && <Lock className="size-3" aria-label={t('ota.locked')} />}
                                                {src && <span title={fmt(src.at)}>· {t(`ota.source.${src.source}`, { defaultValue: src.source })}</span>}
                                                {locked && writer && !editing && (
                                                    <button type="button" className="ml-1 text-muted-foreground hover:text-foreground" title={t('ota.unlock_help')}
                                                        onClick={() => resolve.mutate({ field: f, source: '', action: 'unlock' })}><Unlock className="size-3" aria-label={t('ota.unlock')} /></button>
                                                )}
                                            </dt>
                                            <dd className="text-sm">
                                                {editing ? (f === 'role' ? (
                                                    <select aria-label={fieldLabel(f)} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={String(val('role') ?? '')}
                                                        onChange={(e) => setDraft((d) => ({ ...d, role: e.target.value }))}>
                                                        {ROLES.map((r) => <option key={r} value={r}>{t(`ota.role.${r}`)}</option>)}
                                                    </select>
                                                ) : (
                                                    <Input aria-label={fieldLabel(f)} className="h-8" value={String(val(f) ?? '')} onChange={(e) => setDraft((d) => ({ ...d, [f]: e.target.value }))} />
                                                )) : <span className={f === 'ip' || f === 'mac' ? 'font-mono text-xs' : ''}>{f === 'role' ? t(`ota.role.${a.role}`) : String(a[f] || '—')}</span>}
                                            </dd>
                                        </div>
                                    );
                                })}
                            </dl>
                            <div className="mt-3 text-sm">
                                <span className="text-xs text-muted-foreground">{t('ota.protocols_ports')}: </span>
                                {a.protocols.join(', ') || '—'}{a.ports.length > 0 && ` · ${a.ports.map((p) => `${p.port}/${p.transport}${p.service ? ` ${p.service}` : ''}`).join(', ')}`}
                            </div>
                        </Section>

                        <Section title={t('ota.context')}>
                            <dl className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                                <div><dt className="text-xs text-muted-foreground">{fieldLabel('zone')}</dt><dd className="text-sm">
                                    {editing ? (
                                        <select aria-label={fieldLabel('zone')} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={String(val('zone_id') ?? 0)}
                                            onChange={(e) => setDraft((d) => ({ ...d, zone_id: Number(e.target.value) }))}>
                                            <option value={0}>—</option>
                                            {(opts.data?.zones ?? []).map((z) => <option key={z.id} value={z.id}>{z.name} · SL {z.parent}</option>)}
                                        </select>) : (a.zone_name || '—')}</dd></div>
                                <div><dt className="text-xs text-muted-foreground">{fieldLabel('criticality')}</dt><dd className="text-sm">
                                    {editing ? (
                                        <select aria-label={fieldLabel('criticality')} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={Number(val('criticality'))}
                                            onChange={(e) => setDraft((d) => ({ ...d, criticality: Number(e.target.value) }))}>
                                            {[1, 2, 3, 4, 5].map((n) => <option key={n} value={n}>{n} · {t(`ota.crit.${n}`)}</option>)}
                                        </select>) : `${a.criticality} · ${t(`ota.crit.${a.criticality}`)}`}</dd></div>
                                <div><dt className="text-xs text-muted-foreground">{fieldLabel('lifecycle')}</dt><dd className="text-sm">
                                    {editing ? (
                                        <select aria-label={fieldLabel('lifecycle')} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={String(val('lifecycle'))}
                                            onChange={(e) => setDraft((d) => ({ ...d, lifecycle: e.target.value as OtAsset['lifecycle'] }))}>
                                            {['in_service', 'spare', 'decommissioned'].map((l) => <option key={l} value={l}>{t(`ota.lifecycle.${l}`)}</option>)}
                                        </select>) : t(`ota.lifecycle.${a.lifecycle}`)}</dd></div>
                                <div><dt className="text-xs text-muted-foreground">{fieldLabel('end_of_support')}</dt><dd className="text-sm">
                                    {editing ? <Input type="date" aria-label={fieldLabel('end_of_support')} className="h-8" value={String(val('end_of_support') ?? '')}
                                        onChange={(e) => setDraft((d) => ({ ...d, end_of_support: e.target.value }))} /> : (a.end_of_support ?? '—')}</dd></div>
                                <div><dt className="text-xs text-muted-foreground">{t('ota.place')}</dt><dd className="text-sm">
                                    {editing ? (
                                        <div className="flex gap-2">
                                            <select aria-label={t('common.site')} className="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-sm" value={Number(val('site_id') ?? 0)}
                                                onChange={(e) => setDraft((d) => ({ ...d, site_id: Number(e.target.value) || 0 }))}>
                                                <option value={0}>—</option>{(opts.data?.sites ?? []).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                                            </select>
                                            <select aria-label={t('common.area')} className="h-8 min-w-0 flex-1 rounded-md border border-input bg-background px-2 text-sm" value={Number(val('area_id') ?? 0)}
                                                onChange={(e) => setDraft((d) => ({ ...d, area_id: Number(e.target.value) || 0 }))}>
                                                <option value={0}>—</option>{(opts.data?.areas ?? []).filter((x) => !val('site_id') || x.parent === val('site_id')).map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                                            </select>
                                        </div>) : ([a.site_name, a.area_name, a.line].filter(Boolean).join(' › ') || '—')}</dd></div>
                                <div><dt className="text-xs text-muted-foreground">{fieldLabel('owner')}</dt><dd className="text-sm">
                                    {editing ? (
                                        <select aria-label={fieldLabel('owner')} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={Number(val('owner_id') ?? 0)}
                                            onChange={(e) => setDraft((d) => ({ ...d, owner_id: Number(e.target.value) }))}>
                                            <option value={0}>—</option>{(opts.data?.people ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                        </select>) : (a.owner_name || '—')}</dd></div>
                            </dl>
                            <h3 className="mb-2 mt-4 text-xs font-semibold uppercase tracking-wide text-muted-foreground">{t('ota.links')}</h3>
                            <p className="mb-2 text-xs text-muted-foreground">{t('ota.links_help')}</p>
                            <dl className="grid gap-x-4 gap-y-3 sm:grid-cols-3">
                                {([['gateway_id', 'gateways', a.gateway_name, a.gateway_id ? '/gateways' : ''], ['cmms_asset_id', 'cmms_assets', a.cmms_asset_name, a.cmms_asset_id ? `/cmms/assets` : ''],
                                    ['machine_id', 'machines', a.machine_name, '']] as const).map(([k, list, name, to]) => (
                                    <div key={k}><dt className="text-xs text-muted-foreground">{fieldLabel(k)}</dt><dd className="text-sm">
                                        {editing ? (
                                            <select aria-label={fieldLabel(k)} className="h-8 w-full rounded-md border border-input bg-background px-2 text-sm" value={Number(val(k) ?? 0)}
                                                onChange={(e) => setDraft((d) => ({ ...d, [k]: Number(e.target.value) }))}>
                                                <option value={0}>—</option>{(opts.data?.[list] ?? []).map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                                            </select>) : name ? (to ? <Link className="hover:underline" to={to}>{name}</Link> : name) : '—'}</dd></div>
                                ))}
                            </dl>
                            <div className="mt-3"><Label htmlFor="ota-notes" className="text-xs text-muted-foreground">{fieldLabel('notes')}</Label>
                                {editing ? <Textarea id="ota-notes" value={String(val('notes') ?? '')} onChange={(e) => setDraft((d) => ({ ...d, notes: e.target.value }))} />
                                    : <p className="whitespace-pre-wrap text-sm">{a.notes || '—'}</p>}</div>
                        </Section>
                    </div>

                    <Section title={t('ota.vulns')}>
                        {q.data.vulnerabilities.length === 0 ? <p className="text-sm text-muted-foreground">{t('ota.vuln.none')}</p> : (
                            <div className="overflow-x-auto"><Table>
                                <TableHeader><TableRow><TableHead>CVE</TableHead><TableHead>{t('ota.vuln.severity')}</TableHead><TableHead>{t('ota.vuln.advisory')}</TableHead>
                                    <TableHead>{t('ota.vuln.confidence')}</TableHead><TableHead>{t('ota.vuln.status')}</TableHead><TableHead>{t('ota.vuln.remediation')}</TableHead><TableHead /></TableRow></TableHeader>
                                <TableBody>{q.data.vulnerabilities.map((m) => (
                                    <TableRow key={m.id} className={m.status === 'dismissed' ? 'opacity-60' : ''}>
                                        <TableCell className="min-w-40"><div className="font-mono text-xs">{m.cve || m.tracking_id}</div><div className="text-xs text-muted-foreground">{m.title}</div></TableCell>
                                        <TableCell><div className="flex flex-wrap gap-1"><SeverityBadge severity={m.severity} score={m.score} />{m.kev && <KevBadge />}</div></TableCell>
                                        <TableCell className="text-xs">{m.tracking_id}<div className="text-muted-foreground">{m.product_name}</div></TableCell>
                                        <TableCell><ConfidenceBadge value={m.confidence} /><div className="mt-1 text-[11px] text-muted-foreground">{m.reasons.map((r) => t(`ota.reason.${r.code}`, { defaultValue: r.code })).join(' · ')}</div></TableCell>
                                        <TableCell className="text-xs">{t(`ota.vuln.st.${m.status}`)}{m.action_id ? <div><Link className="hover:underline" to="/assessments/actions">{t('ota.vuln.has_action')}</Link></div> : null}</TableCell>
                                        <TableCell className="max-w-72 text-xs">{m.remediations.map((r, i) => <div key={i}>{r.details}</div>)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{writer && <div className="flex gap-1">
                                            {m.status !== 'confirmed' && <Button size="sm" variant="outline" onClick={() => decide.mutate({ m, status: 'confirmed' })}>{t('ota.vuln.confirm')}</Button>}
                                            {m.status !== 'dismissed' && <Button size="sm" variant="ghost" onClick={() => decide.mutate({ m, status: 'dismissed' })}>{t('ota.vuln.dismiss')}</Button>}
                                            {m.status === 'confirmed' && !m.action_id && <Button size="sm" onClick={() => action.mutate(m)}>{t('ota.vuln.make_action')}</Button>}
                                        </div>}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </Section>

                    <Section title={t('ota.flows')}>
                        {q.data.flows.length === 0 ? <p className="text-sm text-muted-foreground">{t('ota.flows_none')}</p> : (
                            <div className="overflow-x-auto"><Table>
                                <TableHeader><TableRow><TableHead>{t('ota.flow.from')}</TableHead><TableHead>{t('ota.flow.to')}</TableHead><TableHead>{t('ota.flow.service')}</TableHead>
                                    <TableHead className="text-right">{t('ota.flow.connections')}</TableHead><TableHead>{t('ota.last_seen')}</TableHead></TableRow></TableHeader>
                                <TableBody>{q.data.flows.map((f) => (
                                    <TableRow key={f.id}>
                                        <TableCell className="text-xs">{f.src_asset_id && f.src_asset_id !== id ? <Link className="hover:underline" to={`/ot/assets/${f.src_asset_id}`}>{f.src_name}</Link> : (f.src_name || f.src_ip)}
                                            <span className="text-muted-foreground"> {f.src_zone && `(${f.src_zone})`}</span></TableCell>
                                        <TableCell className="text-xs">{f.dst_asset_id && f.dst_asset_id !== id ? <Link className="hover:underline" to={`/ot/assets/${f.dst_asset_id}`}>{f.dst_name}</Link> : (f.dst_name || f.dst_ip)}
                                            <span className="text-muted-foreground"> {f.dst_zone && `(${f.dst_zone})`}</span></TableCell>
                                        <TableCell className="text-xs">{f.service || '—'} {f.port}/{f.transport}</TableCell>
                                        <TableCell className="text-right tabular-nums">{f.connections}</TableCell>
                                        <TableCell className="text-xs">{fmt(f.last_seen)}</TableCell>
                                    </TableRow>
                                ))}</TableBody>
                            </Table></div>
                        )}
                    </Section>

                    <div className="grid gap-4 xl:grid-cols-2">
                        <Section title={t('ota.files')} actions={writer ? (
                            <label className="inline-flex cursor-pointer items-center gap-1 rounded-md border px-2 py-1 text-xs hover:bg-muted">
                                <FileUp className="size-3.5" aria-hidden />{t('ota.add_file')}
                                <input type="file" className="sr-only" accept="image/*,.pdf,.txt,.csv,.xlsx,.docx,.zip" capture="environment"
                                    onChange={(e) => { const f = e.target.files?.[0]; if (f) upload.mutate(f); e.target.value = ''; }} />
                            </label>) : undefined}>
                            {q.data.files.length === 0 ? <p className="text-sm text-muted-foreground">{t('ota.files_none')}</p> : (
                                <div className="flex flex-wrap gap-3">{q.data.files.map((f) => (
                                    <div key={f.id} className="space-y-1">
                                        {f.content_type.startsWith('image/') ? <Thumb org={org} asset={id} fid={f.id} name={f.filename} />
                                            : <div className="flex h-28 w-40 items-center justify-center rounded border bg-muted"><Paperclip className="size-6 text-muted-foreground" aria-hidden /></div>}
                                        <div className="flex w-40 items-center gap-1 text-xs">
                                            <button type="button" className="min-w-0 truncate text-left hover:underline" title={f.filename}
                                                onClick={() => void otApi.fileBlob(org, id, f.id).then((b) => download(b, f.filename))}>{f.filename}</button>
                                            {writer && <button type="button" aria-label={t('common.delete')} className="ml-auto text-muted-foreground hover:text-destructive"
                                                onClick={() => void otApi.removeFile(org, id, f.id).then(refresh)}><Trash2 className="size-3.5" /></button>}
                                        </div>
                                    </div>
                                ))}</div>
                            )}
                        </Section>
                        <Section title={t('ota.sources')}>
                            <ul className="space-y-2">{q.data.sources.map((s) => (
                                <li key={s.source + s.source_ref} className="text-sm">
                                    <span className="font-medium">{t(`ota.source.${s.source}`, { defaultValue: s.source })}</span>
                                    <span className="text-xs text-muted-foreground"> · {s.source_ref} · {t('ota.seen', { first: fmt(s.first_seen), last: fmt(s.last_seen) })} · {s.confidence} %</span>
                                </li>
                            ))}</ul>
                        </Section>
                    </div>
                    <CustomFieldsCard entity="ot_asset" id={id} />
                </div>
            )}
        </QueryState>
    );
}
