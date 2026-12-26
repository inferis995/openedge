import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Truck } from '@/components/icons';
import { importRowError } from '@/lib/importRowError';
import { nis2RegistersApi, type ImportResult, type Outcome, type Relevance, type Supplier, type SupplierInput } from '@/api/nis2Registers';
import { FileField } from '@/components/engineering/FileField';
import { Button } from '@/components/ui/button';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { showApiError } from '@/lib/api-error-handler';
import { download } from '@/lib/otAssets';
import type { StatusTone } from '@/lib/status';
import { Check, DeleteButton, DueDay, Field, FieldGroup, FilterChips, InlineForm, ListHeading, None, OwnerName, OwnerSelect, PickList, RecordDialog, Refs, Register, RowTitle } from './common';
import { inOrder, today, useAskDelete, useDay, useLang, useText, useWrite, type TabProps } from './shared';

const OUTCOME_TONE: Record<Outcome, StatusTone> = { acceptable: 'good', actions: 'warning', not_acceptable: 'critical' };
const isRelevant = (s: Pick<Supplier, 'relevance'>) => s.relevance === 'ict' || s.relevance === 'non_fungible';
const FILTERS = ['overdue', 'unset', 'relevant', 'ended'] as const;
type Filter = 'all' | (typeof FILTERS)[number];

/** Fornitori: who supplies what, which are relevant for NIS2 and why, how risky they are. */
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
    const rows = inOrder(by[filter].filter((s) => !needle || `${s.name} ${s.tax_code} ${s.vat_number} ${s.services} ${s.cpv_codes.join(' ')}`.toLowerCase().includes(needle)),
        (s) => (s.review_overdue ? 0 : !s.relevance ? 1 : isRelevant(s) ? 2 : 3), (s) => s.next_review_on, (s) => s.name);
    const get = async (columns: 'acn' | 'full') => {
        try { download(await nis2RegistersApi.exportSuppliers(org, columns, lang), 'nis2-suppliers.csv'); } catch (e) { showApiError(e, t('nis2reg.download_failed')); }
    };
    const clauses = meta.catalog.clauses.length;
    const importButton = manager && <Button variant="outline" onClick={() => setImporting(true)}>{t('nis2reg.sup.import')}</Button>;
    return (
        <div className="space-y-3">
            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('nis2reg.sup.search')} />
                <FilterChips<Filter> label={t('nis2reg.filter')} value={filter} base="all" onChange={setFilter}
                    options={FILTERS.map((k) => ({ key: k, label: t(`nis2reg.sup.filter_${k}`), n: by[k].length }))} />
                <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                    <MoreActions label={t('nis2reg.export')} actions={[
                        { id: 'acn', label: t('nis2reg.sup.export_acn'), onSelect: () => void get('acn') },
                        { id: 'full', label: t('nis2reg.export_full'), onSelect: () => void get('full') },
                    ]} />
                    {importButton}
                    {manager && <Button onClick={() => setOpen('new')}><Plus className="size-4" aria-hidden />{t('nis2reg.sup.new')}</Button>}
                </div>
            </Toolbar>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Register icon={Truck} empty={rows.length === 0} filtered={!!needle || filter !== 'all'} onClear={() => { setQ(''); setFilter('all'); }}
                    title={t('nis2reg.sup.empty')} help={t('nis2reg.sup.empty_help')}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.sup.one')}</TableHead><TableHead>{t('nis2reg.sup.relevance')}</TableHead><TableHead>{t('nis2reg.sup.last_review')}</TableHead><TableHead>{t('nis2reg.sup.next_review')}</TableHead>
                            <TableHead className="hidden md:table-cell">{t('nis2reg.sup.contract_end')}</TableHead><TableHead className="hidden text-right xl:table-cell">{t('nis2reg.sup.clauses')}</TableHead>
                            <TableHead className="hidden xl:table-cell">{t('nis2reg.sup.remote')}</TableHead><TableHead className="hidden lg:table-cell">{t('nis2reg.owner')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((s) => (
                            <TableRow key={s.id} className="cursor-pointer" onClick={() => setOpen(s.id)}>
                                <TableCell className="sm:min-w-56"><RowTitle onOpen={() => setOpen(s.id)} sub={[s.vat_number || s.tax_code, s.services].filter(Boolean).join(', ')}>{s.name}</RowTitle></TableCell>
                                <TableCell>{!s.relevance ? <StatusBadge tone="warning" dot={false}>{t('nis2reg.sup.to_assess')}</StatusBadge>
                                    : <span className={isRelevant(s) ? undefined : 'text-muted-foreground'}>{tx(meta.catalog.relevance.find((x) => x.key === s.relevance)?.title)}</span>}</TableCell>
                                <TableCell>{s.last_review ? <div><StatusBadge tone={OUTCOME_TONE[s.last_review.outcome]}>{t(`nis2reg.sup.outcome.${s.last_review.outcome}`)}</StatusBadge>
                                    <div className="text-xs text-muted-foreground">{day(s.last_review.reviewed_on)}</div></div> : <None />}</TableCell>
                                <TableCell>{s.ended ? <None /> : s.review_overdue && !s.next_review_on ? <StatusBadge tone="warning">{t('nis2reg.sup.never_reviewed')}</StatusBadge> : <DueDay day={s.next_review_on} />}</TableCell>
                                <TableCell className="hidden md:table-cell"><DueDay day={s.contract_end} settled={s.ended} late={(count) => t('nis2reg.sup.contract_over', { count })} /></TableCell>
                                <TableCell className="hidden text-right xl:table-cell">{isRelevant(s) ? t('nis2reg.sup.clauses_of', { done: s.clauses_done, total: clauses }) : <None />}</TableCell>
                                <TableCell className="hidden xl:table-cell">{s.remote_access ? t('common.yes') : <span className="text-muted-foreground">{t('common.no')}</span>}</TableCell>
                                <TableCell className="hidden lg:table-cell"><OwnerName name={s.owner_name} /></TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                </Register>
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
    const askDelete = useAskDelete();
    const [f, setF] = useState<SupplierInput>({
        name: s?.name ?? '', tax_code: s?.tax_code ?? '', vat_number: s?.vat_number ?? '', country: s?.country ?? 'IT', cpv_codes: s?.cpv_codes ?? [], relevance: s?.relevance ?? '',
        relevance_reason: s?.relevance_reason ?? '', services: s?.services ?? '', remote_access: s?.remote_access ?? false, remote_note: s?.remote_note ?? '',
        contact_name: s?.contact_name ?? '', contact_email: s?.contact_email ?? '', contact_phone: s?.contact_phone ?? '', contract_ref: s?.contract_ref ?? '',
        contract_end: s?.contract_end ?? '', clauses: s?.clauses ?? {}, owner_id: s?.owner_id ?? null, next_review_on: s?.next_review_on ?? '', note: s?.note ?? '', ended: s?.ended ?? false,
    });
    const [cpv, setCpv] = useState(f.cpv_codes.join(', '));
    const [assets, setAssets] = useState<number[]>((s?.assets ?? []).map((a) => a.id));
    const [inlineForm, setInlineForm] = useState(false);
    const set = <K extends keyof SupplierInput>(k: K, v: SupplierInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const save = useWrite(() => {
        const body: SupplierInput = { ...f, cpv_codes: cpv.split(/[\s,;]+/).filter(Boolean) };
        // Without the asset inventory the links stay as they are.
        if (meta.assets_on) body.asset_ids = assets;
        return nis2RegistersApi.saveSupplier(org, body, s?.id);
    }, onClose);
    const remove = useWrite(() => nis2RegistersApi.removeSupplier(org, s?.id ?? 0), onClose, 'supplier');
    const rel = meta.catalog.relevance.find((x) => x.key === f.relevance);
    return (
        <RecordDialog wide title={s ? s.name : t('nis2reg.sup.new')} description={t(s ? 'nis2reg.sup.dialog_help' : 'nis2reg.sup.new_help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()} inlineForm={inlineForm}
            actions={s && !s.last_review && <DeleteButton onClick={() => void askDelete(t('nis2reg.delete_ask', { name: s.name }), () => remove.mutate())} />}
            before={s && <Reviews org={org} manager={manager} supplier={s} onForm={setInlineForm} />}>
            <FieldGroup title={t('nis2reg.sup.supply')}>
                <Field wide label={t('nis2reg.sup.name')}>{(i) => <Input id={i} required value={f.name} onChange={(e) => set('name', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.sup.services')}>{(i) => <Textarea id={i} rows={2} value={f.services} onChange={(e) => set('services', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.vat')}>{(i) => <Input id={i} value={f.vat_number} onChange={(e) => set('vat_number', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.tax_code')}>{(i) => <Input id={i} value={f.tax_code} onChange={(e) => set('tax_code', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.country')} help={t('nis2reg.sup.country_help')}>{(i) => <Input id={i} className="sm:w-20" maxLength={2} value={f.country} onChange={(e) => set('country', e.target.value.toUpperCase())} />}</Field>
                <Field label={t('nis2reg.sup.cpv')} help={t('nis2reg.sup.cpv_help')}>{(i) => <Input id={i} value={cpv} onChange={(e) => setCpv(e.target.value)} placeholder="72000000-5" />}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.sup.next_review')}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => set('next_review_on', e.target.value)} />}</Field>
            </FieldGroup>
            <FieldGroup title={t('nis2reg.sup.relevance_access')}>
                <Field wide label={t('nis2reg.sup.relevance')} help={rel && <>{tx(rel.description)}{rel.ref && <Refs refs={[rel.ref]} catalog={meta.catalog} />}</>}>{(i) => (
                    <NativeSelect id={i} className="w-full" value={f.relevance} onChange={(e) => set('relevance', e.target.value as Relevance)}>
                        <option value="">{t('nis2reg.sup.to_assess')}</option>
                        {meta.catalog.relevance.map((x) => <option key={x.key} value={x.key}>{tx(x.title)}</option>)}
                    </NativeSelect>)}</Field>
                {f.relevance && <Field wide label={t('nis2reg.sup.reason')}>{(i) => <Textarea id={i} required rows={2} value={f.relevance_reason} onChange={(e) => set('relevance_reason', e.target.value)} />}</Field>}
                <Check className="sm:col-span-2" label={t('nis2reg.sup.remote_yes')} checked={f.remote_access} onChange={(v) => set('remote_access', v)} />
                {f.remote_access && <Field wide label={t('nis2reg.sup.remote_note')} help={t('nis2reg.sup.remote_help')}>{(i) => <Textarea id={i} required rows={2} value={f.remote_note} onChange={(e) => set('remote_note', e.target.value)} />}</Field>}
                {meta.assets_on && <PickList label={t('nis2reg.sup.assets')} options={meta.assets} value={assets} onChange={setAssets} empty={t('nis2reg.sup.no_assets')} />}
            </FieldGroup>
            <FieldGroup title={t('nis2reg.sup.contract')}>
                <Field label={t('nis2reg.sup.contract_ref')}>{(i) => <Input id={i} value={f.contract_ref} onChange={(e) => set('contract_ref', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contract_end')}>{(i) => <Input id={i} type="date" value={f.contract_end} onChange={(e) => set('contract_end', e.target.value)} />}</Field>
                {meta.catalog.clauses.map((c) => (
                    <Field key={c.key} label={tx(c.title)}>{(i) => <NativeSelect id={i} className="w-full" value={f.clauses[c.key] ?? ''} onChange={(e) => {
                        const next = { ...f.clauses };
                        if (e.target.value) next[c.key] = e.target.value; else delete next[c.key];
                        set('clauses', next);
                    }}><option value="">{t('nis2reg.sup.clause.unset')}</option>{(['yes', 'no', 'na'] as const).map((v) => <option key={v} value={v}>{t(`nis2reg.sup.clause.${v}`)}</option>)}</NativeSelect>}</Field>
                ))}
            </FieldGroup>
            <FieldGroup title={t('nis2reg.sup.contact')}>
                <Field wide label={t('nis2reg.sup.contact_name')}>{(i) => <Input id={i} value={f.contact_name} onChange={(e) => set('contact_name', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contact_email')}>{(i) => <Input id={i} type="email" value={f.contact_email} onChange={(e) => set('contact_email', e.target.value)} />}</Field>
                <Field label={t('nis2reg.sup.contact_phone')}>{(i) => <Input id={i} type="tel" value={f.contact_phone} onChange={(e) => set('contact_phone', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
                {s && <Check className="sm:col-span-2" label={t('nis2reg.sup.ended')} checked={f.ended} onChange={(v) => set('ended', v)} />}
            </FieldGroup>
        </RecordDialog>
    );
}

function Reviews({ org, manager, supplier, onForm }: { org: number; manager: boolean; supplier: Supplier; onForm: (open: boolean) => void }) {
    const { t } = useTranslation();
    const day = useDay();
    const detail = useQuery({ queryKey: ['nis2reg', 'supplier', org, supplier.id], queryFn: () => nis2RegistersApi.supplier(org, supplier.id) });
    const [adding, setAdding] = useState(false);
    const show = (v: boolean) => { setAdding(v); onForm(v); };
    const [f, setF] = useState({ reviewed_on: today(), outcome: 'acceptable' as Outcome, note: '', reviewed_by: '', next_review_on: '' });
    const save = useWrite(() => nis2RegistersApi.addReview(org, supplier.id, f), () => show(false));
    const reviews = detail.data?.reviews ?? [];
    return (
        <section className="space-y-3">
            <ListHeading title={t('nis2reg.sup.reviews')}>
                {manager && !adding && <Button type="button" variant="outline" size="sm" onClick={() => show(true)}><Plus className="size-4" aria-hidden />{t('nis2reg.sup.new_review')}</Button>}
            </ListHeading>
            {adding && <InlineForm label={t('nis2reg.sup.new_review')} pending={save.isPending} saveLabel={t('nis2reg.sup.save_review')} onSave={() => save.mutate()} onClose={() => show(false)}>
                <Field label={t('nis2reg.sup.outcome_label')}>{(i) => <NativeSelect id={i} className="w-full" value={f.outcome} onChange={(e) => setF({ ...f, outcome: e.target.value as Outcome })}>
                    {(['acceptable', 'actions', 'not_acceptable'] as const).map((o) => <option key={o} value={o}>{t(`nis2reg.sup.outcome.${o}`)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.sup.reviewed_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.reviewed_on} onChange={(e) => setF({ ...f, reviewed_on: e.target.value })} />}</Field>
                <Field wide label={t('nis2reg.note')} help={f.outcome === 'acceptable' ? undefined : t('nis2reg.sup.outcome_note_help')}>{(i) => <Textarea id={i} rows={2} required={f.outcome !== 'acceptable'} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
                <Field label={t('nis2reg.sup.reviewed_by')} help={t('nis2reg.sup.reviewed_by_help')}>{(i) => <Input id={i} value={f.reviewed_by} onChange={(e) => setF({ ...f, reviewed_by: e.target.value })} />}</Field>
                <Field label={t('nis2reg.sup.next_review')}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => setF({ ...f, next_review_on: e.target.value })} />}</Field>
            </InlineForm>}
            <QueryState isLoading={detail.isLoading} error={detail.data ? undefined : detail.error} onRetry={() => void detail.refetch()}>
                {reviews.length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2reg.sup.no_reviews')}</p> : (
                    <ul className="divide-y border-t">{reviews.map((r) => (
                        <li key={r.id} className="grid gap-x-4 gap-y-0.5 py-2 text-sm sm:grid-cols-[7.5rem_minmax(0,1fr)]">
                            <span className="sm:row-span-2">{day(r.reviewed_on)}</span>
                            <span className="flex flex-wrap items-center gap-x-3"><StatusBadge tone={OUTCOME_TONE[r.outcome]}>{t(`nis2reg.sup.outcome.${r.outcome}`)}</StatusBadge><span className="text-muted-foreground">{r.reviewed_by}</span></span>
                            {r.note && <span>{r.note}</span>}
                        </li>
                    ))}</ul>
                )}
            </QueryState>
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
            <FileField label={t('nis2reg.sup.csv_file')} hint={t('nis2reg.sup.csv_help')} accept=".csv,.xlsx,text/csv" file={file} onFile={(x) => void check(x)} />
            {checking && <p role="status" className="text-sm text-muted-foreground">{t('nis2reg.sup.checking')}</p>}
            {res && <div role="status" className="space-y-2 text-sm">
                <p className="font-medium">{t('nis2reg.sup.import_result', { rows: res.rows, created: res.created, updated: res.updated })}</p>
                {(res.ignored ?? []).length > 0 && <p className="text-muted-foreground">{t('nis2reg.sup.import_ignored', { columns: (res.ignored ?? []).join(', ') })}</p>}
                {errors.length > 0 && <><p className="font-medium text-status-critical">{t('nis2reg.sup.import_errors', { count: errors.length })}</p>
                    <ul className="max-h-48 divide-y overflow-y-auto border-y">{errors.map((e) => <li key={`${e.row}${e.error}`} className="grid grid-cols-[5rem_minmax(0,1fr)] gap-3 py-1.5">
                        <span className="text-muted-foreground">{t('nis2reg.sup.import_row', { row: e.row })}</span><span>{e.name && <span className="font-medium">{e.name}: </span>}{importRowError(t, e.error)}</span></li>)}</ul></>}
            </div>}
        </RecordDialog>
    );
}
