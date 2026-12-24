import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Download, Plus, Truck, Upload } from '@/components/icons';
import { nis2RegistersApi, type ImportResult, type Outcome, type Relevance, type Supplier, type SupplierInput } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import type { StatusTone } from '@/lib/status';
import { Check, DueBadge, Field, FilterGroup, OwnerSelect, RecordDialog, Refs } from './common';
import { SELECT, today, useDay, useLang, useText, useWrite, type TabProps } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

const OUTCOME_TONE: Record<Outcome, StatusTone> = { acceptable: 'good', actions: 'warning', not_acceptable: 'critical' };
const isRelevant = (s: Pick<Supplier, 'relevance'>) => s.relevance === 'ict' || s.relevance === 'non_fungible';
type Filter = 'all' | 'relevant' | 'unset' | 'overdue' | 'ended';

/** Fornitori: who supplies what, which are relevant for NIS2 and why. */
export function SuppliersTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t } = useTranslation();
    const lang = useLang();
    const day = useDay();
    const tx = useText();
    const [filter, setFilter] = useState<Filter>('all');
    const [q, setQ] = useState('');
    const [importing, setImporting] = useState(false);
    const list = useQuery({ queryKey: ['nis2reg', 'suppliers', org], queryFn: () => nis2RegistersApi.suppliers(org) });
    const all = list.data ?? [];
    const live = all.filter((s) => !s.ended);
    const by: Record<Filter, Supplier[]> = {
        all: live, relevant: live.filter(isRelevant), unset: live.filter((s) => !s.relevance), overdue: live.filter((s) => s.review_overdue), ended: all.filter((s) => s.ended),
    };
    const needle = q.toLowerCase();
    const current = all.find((x) => String(x.id) === open);
    const rows = by[filter].filter((s) => !needle || `${s.name} ${s.tax_code} ${s.vat_number} ${s.services} ${s.cpv_codes.join(' ')}`.toLowerCase().includes(needle));
    const get = async (columns: 'acn' | 'full') => {
        try { download(await nis2RegistersApi.exportSuppliers(org, columns, lang), 'nis2-suppliers.csv'); } catch (e) { showApiError(e, t('nis2reg.download_failed')); }
    };
    const clauses = meta.catalog.clauses.length;
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
                <FilterGroup label={t('nis2reg.filter')} value={filter} onChange={setFilter}
                    options={(['all', 'relevant', 'unset', 'overdue', 'ended'] as const).map((k) => ({ key: k, label: t(`nis2reg.sup.filter_${k}`), n: by[k].length }))} />
                <Input className="w-56" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('nis2reg.search')} aria-label={t('nis2reg.search')} />
                <div className="ml-auto flex flex-wrap gap-2">
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild><Button variant="outline" size="sm"><Download className="mr-1 size-4" aria-hidden />{t('nis2reg.export')}</Button></DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                            <DropdownMenuItem onClick={() => void get('acn')}>{t('nis2reg.sup.export_acn')}</DropdownMenuItem>
                            <DropdownMenuItem onClick={() => void get('full')}>{t('nis2reg.export_full')}</DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                    {manager && <Button variant="outline" size="sm" onClick={() => setImporting(true)}><Upload className="mr-1 size-4" aria-hidden />{t('nis2reg.sup.import')}</Button>}
                    {manager && <Button size="sm" onClick={() => setOpen('new')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.sup.new')}</Button>}
                </div>
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={Truck} title={t('nis2reg.sup.empty')} description={t('nis2reg.sup.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.sup.one')}</TableHead><TableHead>{t('nis2reg.sup.relevance')}</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.sup.remote')}</TableHead>
                            <TableHead className="hidden md:table-cell">{t('nis2reg.sup.clauses')}</TableHead><TableHead className="hidden lg:table-cell">{t('nis2reg.sup.contract_end')}</TableHead>
                            <TableHead>{t('nis2reg.sup.last_review')}</TableHead><TableHead>{t('nis2reg.next_review')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((s) => (
                            <TableRow key={s.id} className="cursor-pointer" onClick={() => setOpen(s.id)}>
                                <TableCell className="min-w-56">
                                    <button type="button" className="text-left font-medium hover:underline" onClick={(e) => { e.stopPropagation(); setOpen(s.id); }}>{s.name}</button>
                                    <div className="text-xs text-muted-foreground">{[s.country, s.vat_number || s.tax_code, s.services].filter(Boolean).join(' · ')}</div>
                                </TableCell>
                                <TableCell>{s.relevance ? <StatusBadge tone={isRelevant(s) ? 'info' : 'neutral'}>{tx(meta.catalog.relevance.find((x) => x.key === s.relevance)?.title)}</StatusBadge>
                                    : <StatusBadge tone="warning">{t('nis2reg.sup.to_assess')}</StatusBadge>}</TableCell>
                                <TableCell className="hidden text-sm md:table-cell">{s.remote_access ? t('common.yes') : t('common.no')}</TableCell>
                                <TableCell className="hidden text-sm tabular-nums md:table-cell">{isRelevant(s) ? `${s.clauses_done}/${clauses}` : '—'}</TableCell>
                                <TableCell className="hidden lg:table-cell"><DueBadge day={s.contract_end} /></TableCell>
                                <TableCell className="text-sm">{s.last_review ? <>{day(s.last_review.reviewed_on)} <StatusBadge tone={OUTCOME_TONE[s.last_review.outcome]}>{t(`nis2reg.sup.outcome.${s.last_review.outcome}`)}</StatusBadge></> : '—'}</TableCell>
                                <TableCell>{s.ended ? '—' : s.review_overdue && !s.next_review_on ? <StatusBadge tone="warning">{t('nis2reg.sup.never_reviewed')}</StatusBadge> : <DueBadge day={s.next_review_on} />}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </QueryState>
            {(open === 'new' || current) && (
                <SupplierDialog key={open} org={org} manager={manager} meta={meta} supplier={current} onClose={() => setOpen('')} />
            )}
            {importing && <ImportDialog org={org} onClose={() => setImporting(false)} />}
        </div>
    );
}

function SupplierDialog({ org, manager, meta, supplier: s, onClose }: { org: number; manager: boolean; meta: TabProps['meta']; supplier?: Supplier; onClose: () => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const [f, setF] = useState<SupplierInput>({
        name: s?.name ?? '', tax_code: s?.tax_code ?? '', vat_number: s?.vat_number ?? '', country: s?.country ?? 'IT', cpv_codes: s?.cpv_codes ?? [], relevance: s?.relevance ?? '',
        relevance_reason: s?.relevance_reason ?? '', services: s?.services ?? '', remote_access: s?.remote_access ?? false, remote_note: s?.remote_note ?? '',
        contact_name: s?.contact_name ?? '', contact_email: s?.contact_email ?? '', contact_phone: s?.contact_phone ?? '', contract_ref: s?.contract_ref ?? '',
        contract_end: s?.contract_end ?? '', clauses: s?.clauses ?? {}, owner_id: s?.owner_id ?? null, next_review_on: s?.next_review_on ?? '', note: s?.note ?? '', ended: s?.ended ?? false,
    });
    const [cpv, setCpv] = useState(f.cpv_codes.join(', '));
    const [assets, setAssets] = useState<number[]>((s?.assets ?? []).map((a) => a.id));
    const [confirming, setConfirming] = useState(false);
    const set = <K extends keyof SupplierInput>(k: K, v: SupplierInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const save = useWrite(() => {
        const body: SupplierInput = { ...f, cpv_codes: cpv.split(/[\s,;]+/).filter(Boolean) };
        // Without the asset inventory the links stay as they are.
        if (meta.assets_on) body.asset_ids = assets;
        return nis2RegistersApi.saveSupplier(org, body, s?.id);
    }, onClose);
    const remove = useWrite(() => nis2RegistersApi.removeSupplier(org, s?.id ?? 0), onClose);
    const rel = meta.catalog.relevance.find((x) => x.key === f.relevance);
    return (
        <RecordDialog wide title={s ? s.name : t('nis2reg.sup.new')} description={t('nis2reg.sup.dialog_help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={s && !s.last_review && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}
            after={s && <Reviews org={org} manager={manager} supplier={s} />}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.sup.name')} className="sm:col-span-2">{(i) => <Input id={i} required value={f.name} onChange={(e) => set('name', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.tax_code')}>{(i) => <Input id={i} value={f.tax_code} onChange={(e) => set('tax_code', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.vat')}>{(i) => <Input id={i} value={f.vat_number} onChange={(e) => set('vat_number', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.country')} help={t('nis2reg.sup.country_help')}>{(i) => <Input id={i} maxLength={2} value={f.country} onChange={(e) => set('country', e.target.value.toUpperCase())} />}</Field>
                <Field label={t('nis2reg.sup.cpv')} help={t('nis2reg.sup.cpv_help')}>{(i) => <Input id={i} value={cpv} onChange={(e) => setCpv(e.target.value)} placeholder="72000000-5" />}</Field>
            </div>
            <Field label={t('nis2reg.sup.services')}>{(i) => <Textarea id={i} rows={2} value={f.services} onChange={(e) => set('services', e.target.value)} />}</Field>
            <Field label={t('nis2reg.sup.relevance')} help={rel && <>{tx(rel.description)}{rel.ref && <Refs refs={[rel.ref]} catalog={meta.catalog} />}</>}>{(i) => (
                <NativeSelect id={i} className={SELECT} value={f.relevance} onChange={(e) => set('relevance', e.target.value as Relevance)}>
                    <option value="">{t('nis2reg.sup.to_assess')}</option>
                    {meta.catalog.relevance.map((x) => <option key={x.key} value={x.key}>{tx(x.title)}</option>)}
                </NativeSelect>)}</Field>
            {f.relevance && <Field label={t('nis2reg.sup.reason')}>{(i) => <Textarea id={i} required rows={2} value={f.relevance_reason} onChange={(e) => set('relevance_reason', e.target.value)} />}</Field>}
            <Check label={t('nis2reg.sup.remote_yes')} checked={f.remote_access} onChange={(v) => set('remote_access', v)} />
            {f.remote_access && <Field label={t('nis2reg.sup.remote_note')} help={t('nis2reg.sup.remote_help')}>{(i) => <Textarea id={i} required rows={2} value={f.remote_note} onChange={(e) => set('remote_note', e.target.value)} />}</Field>}
            {meta.assets_on && <Field label={t('nis2reg.sup.assets')} help={meta.assets.length === 0 ? t('nis2reg.sup.no_assets') : t('nis2reg.sup.assets_help')}>{(i) => (
                <NativeSelect id={i} multiple size={Math.min(6, Math.max(2, meta.assets.length))} className="w-full p-1" value={assets.map(String)}
                    onChange={(e) => setAssets([...e.target.selectedOptions].map((o) => Number(o.value)))}>
                    {meta.assets.map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                </NativeSelect>)}</Field>}
            <h3 className="pt-2 text-sm font-semibold">{t('nis2reg.sup.contact')}</h3>
            <div className="grid gap-3 sm:grid-cols-3">
                <Field label={t('nis2reg.sup.contact_name')}>{(i) => <Input id={i} value={f.contact_name} onChange={(e) => set('contact_name', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contact_email')}>{(i) => <Input id={i} type="email" value={f.contact_email} onChange={(e) => set('contact_email', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contact_phone')}>{(i) => <Input id={i} value={f.contact_phone} onChange={(e) => set('contact_phone', e.target.value)} />}</Field>
            </div>
            <h3 className="pt-2 text-sm font-semibold">{t('nis2reg.sup.contract')}</h3>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.sup.contract_ref')}>{(i) => <Input id={i} value={f.contract_ref} onChange={(e) => set('contract_ref', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contract_end')}>{(i) => <Input id={i} type="date" value={f.contract_end} onChange={(e) => set('contract_end', e.target.value)} />}</Field>
                {meta.catalog.clauses.map((c) => (
                    <Field key={c.key} label={tx(c.title)}>{(i) => <NativeSelect id={i} className={SELECT} value={f.clauses[c.key] ?? ''} onChange={(e) => {
                        const next = { ...f.clauses };
                        if (e.target.value) next[c.key] = e.target.value; else delete next[c.key];
                        set('clauses', next);
                    }}><option value="">{t('nis2reg.sup.clause.unset')}</option>{(['yes', 'no', 'na'] as const).map((v) => <option key={v} value={v}>{t(`nis2reg.sup.clause.${v}`)}</option>)}</NativeSelect>}</Field>
                ))}
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.next_review')}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => set('next_review_on', e.target.value)} />}</Field>
            </div>
            <Field label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            {s && <Check label={t('nis2reg.sup.ended')} checked={f.ended} onChange={(v) => set('ended', v)} />}
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.sup.delete')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}

function Reviews({ org, manager, supplier }: { org: number; manager: boolean; supplier: Supplier }) {
    const { t } = useTranslation();
    const day = useDay();
    const detail = useQuery({ queryKey: ['nis2reg', 'supplier', org, supplier.id], queryFn: () => nis2RegistersApi.supplier(org, supplier.id) });
    const [adding, setAdding] = useState(false);
    const [f, setF] = useState({ reviewed_on: today(), outcome: 'acceptable' as Outcome, note: '', reviewed_by: '', next_review_on: '' });
    const save = useWrite(() => nis2RegistersApi.addReview(org, supplier.id, f), () => setAdding(false));
    return (
        <section className="space-y-2">
            <div className="flex items-center justify-between"><h3 className="text-sm font-semibold">{t('nis2reg.sup.reviews')}</h3>
                {manager && !adding && <Button type="button" variant="outline" size="sm" onClick={() => setAdding(true)}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.sup.new_review')}</Button>}</div>
            {adding && <form className="space-y-3 rounded-md border bg-muted/30 p-3" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
                <div className="grid gap-3 sm:grid-cols-2">
                    <Field label={t('nis2reg.sup.reviewed_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.reviewed_on} onChange={(e) => setF({ ...f, reviewed_on: e.target.value })} />}</Field>
                    <Field label={t('nis2reg.sup.outcome_label')}>{(i) => <NativeSelect id={i} className={SELECT} value={f.outcome} onChange={(e) => setF({ ...f, outcome: e.target.value as Outcome })}>
                        {(['acceptable', 'actions', 'not_acceptable'] as const).map((o) => <option key={o} value={o}>{t(`nis2reg.sup.outcome.${o}`)}</option>)}</NativeSelect>}</Field>
                    <Field label={t('nis2reg.sup.reviewed_by')} help={t('nis2reg.sup.reviewed_by_help')}>{(i) => <Input id={i} value={f.reviewed_by} onChange={(e) => setF({ ...f, reviewed_by: e.target.value })} />}</Field>
                    <Field label={t('nis2reg.next_review')}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => setF({ ...f, next_review_on: e.target.value })} />}</Field>
                </div>
                <Field label={t('nis2reg.note')} help={f.outcome === 'acceptable' ? undefined : t('nis2reg.sup.outcome_note_help')}>{(i) => <Textarea id={i} rows={2} required={f.outcome !== 'acceptable'} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
                <div className="flex justify-end gap-2">
                    <Button type="button" size="sm" variant="outline" onClick={() => setAdding(false)}>{t('common.cancel')}</Button>
                    <Button type="submit" size="sm" disabled={save.isPending}>{t('common.save')}</Button>
                </div>
            </form>}
            {(detail.data?.reviews ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2reg.sup.no_reviews')}</p> : (
                <ul className="divide-y rounded-md border">{(detail.data?.reviews ?? []).map((r) => (
                    <li key={r.id} className="p-2 text-sm">{day(r.reviewed_on)} <StatusBadge tone={OUTCOME_TONE[r.outcome]}>{t(`nis2reg.sup.outcome.${r.outcome}`)}</StatusBadge>
                        <span className="ml-2 text-xs text-muted-foreground">{r.reviewed_by}</span>{r.note && <div className="text-xs">{r.note}</div>}</li>
                ))}</ul>
            )}
        </section>
    );
}

/** Import: first what the file would do, then the writing. */
function ImportDialog({ org, onClose }: { org: number; onClose: () => void }) {
    const { t } = useTranslation();
    const [file, setFile] = useState<File | null>(null);
    const [res, setRes] = useState<ImportResult | null>(null);
    const [checking, setChecking] = useState(false);
    const check = async (x: File | null) => {
        setFile(x);
        setRes(null);
        if (!x) return;
        setChecking(true);
        try { setRes(await nis2RegistersApi.importSuppliers(org, x, true)); } catch (e) { showApiError(e, t('nis2reg.sup.import_failed')); } finally { setChecking(false); }
    };
    const apply = useWrite(() => nis2RegistersApi.importSuppliers(org, file as File, false), onClose);
    const errors = res?.errors ?? [];
    return (
        <RecordDialog title={t('nis2reg.sup.import')} description={t('nis2reg.sup.import_help')} manager pending={!file || !res || errors.length > 0 || apply.isPending} onClose={onClose}
            onSave={() => { if (file && res && errors.length === 0) apply.mutate(); }} saveLabel={t('nis2reg.sup.import_apply')}>
            <Field label={t('nis2reg.sup.csv_file')} help={t('nis2reg.sup.csv_help')}>{(i) => <Input id={i} type="file" accept=".csv,.xlsx,text/csv" onChange={(e) => void check(e.target.files?.[0] ?? null)} />}</Field>
            {checking && <p className="text-sm text-muted-foreground">{t('common.loading')}</p>}
            {res && <div role="status" className="space-y-1 text-sm">
                <p>{t('nis2reg.sup.import_result', { rows: res.rows, created: res.created, updated: res.updated })}</p>
                {(res.ignored ?? []).length > 0 && <p className="text-muted-foreground">{t('nis2reg.sup.import_ignored', { columns: (res.ignored ?? []).join(', ') })}</p>}
                {errors.length > 0 && <><p className="font-medium text-status-critical">{t('nis2reg.sup.import_errors', { count: errors.length })}</p>
                    <ul className="max-h-40 list-disc overflow-y-auto pl-5 text-xs">{errors.map((e) => <li key={`${e.row}${e.error}`}>{t('nis2reg.sup.import_row', { row: e.row })} {e.name && `(${e.name})`}: {e.error}</li>)}</ul></>}
            </div>}
        </RecordDialog>
    );
}
