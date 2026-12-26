import { useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileCheck, Plus } from '@/components/icons';
import { nis2RegistersApi, type ApprovalInput, type DocType, type DocumentInput, type RegDocument, type Version, type VersionInput } from '@/api/nis2Registers';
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
import { InfoTip } from '@/components/verticals/kit';
import type { StatusTone } from '@/lib/status';
import { Check, DeleteButton, DueDay, Field, FieldGroup, FileName, FilterChips, InlineForm, ListHeading, None, OwnerName, OwnerSelect, RecordDialog, Refs, Register, RowTitle, UploadButton } from './common';
import { inOrder, today, useAskDelete, useDay, useText, useWrite, type TabProps } from './shared';

const TONE: Record<string, StatusTone> = { approved: 'good', draft: 'warning', superseded: 'neutral' };
const FILTERS = ['overdue', 'missing', 'draft', 'approved', 'retired'] as const;
type Filter = 'current' | (typeof FILTERS)[number];
type Row = { doc: RegDocument; type?: undefined } | { doc?: undefined; type: DocType };

/** Documenti: what the management bodies approve, version by version, and what is still missing. */
export function DocumentsTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    const [filter, setFilter] = useState<Filter>('current');
    const [q, setQ] = useState('');
    const [adding, setAdding] = useState<string | null>(null);
    const list = useQuery({ queryKey: ['nis2reg', 'documents', org], queryFn: () => nis2RegistersApi.documents(org) });
    const typeOf = (d: Pick<RegDocument, 'doc_type' | 'type_label'>) => tx(meta.catalog.document_types.find((x) => x.key === d.doc_type)?.title) || d.type_label || t('nis2reg.doc.other');
    const all = list.data ?? [];
    const live = all.filter((d) => !d.retired);
    const missing = list.data ? meta.catalog.document_types.filter((x) => !live.some((d) => d.doc_type === x.key)) : [];
    const toApprove = (d: RegDocument) => d.versions.some((v) => v.state === 'draft') || !d.state;
    const of = (docs: RegDocument[]): Row[] => docs.map((doc) => ({ doc }));
    const gaps: Row[] = missing.map((type) => ({ type }));
    const by: Record<Filter, Row[]> = {
        current: [...of(live), ...gaps], approved: of(live.filter((d) => d.state === 'approved')), draft: of(live.filter(toApprove)),
        overdue: of(live.filter((d) => d.review_overdue)), retired: of(all.filter((d) => d.retired)), missing: gaps,
    };
    const needle = q.toLowerCase();
    const words = (r: Row) => (r.doc ? `${r.doc.title} ${typeOf(r.doc)} ${r.doc.measure_codes.join(' ')}` : `${tx(r.type.title)} ${r.type.codes.join(' ')}`);
    const rows = inOrder(by[filter].filter((r) => !needle || words(r).toLowerCase().includes(needle)),
        (r) => (!r.doc ? 1 : r.doc.review_overdue ? 0 : toApprove(r.doc) ? 2 : 3), (r) => r.doc?.next_review_on ?? '', words);
    const withAdd = manager && rows.some((r) => !r.doc);
    const current = open ? all.find((d) => String(d.id) === open) : undefined;
    return (
        <div className="space-y-3">
            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('nis2reg.doc.search')} />
                <FilterChips<Filter> label={t('nis2reg.filter')} value={filter} base="current" onChange={setFilter}
                    options={FILTERS.map((k) => ({ key: k, label: t(`nis2reg.doc.filter_${k}`), n: by[k].length }))} />
                {manager && <Button className="sm:ml-auto" onClick={() => setAdding('')}><Plus className="size-4" aria-hidden />{t('nis2reg.doc.new')}</Button>}
            </Toolbar>
            {missing.length > 0 && <p className="flex items-center gap-1 text-sm text-muted-foreground">{t('nis2reg.doc.missing', { count: missing.length })}
                <InfoTip label={t('nis2reg.doc.missing_about')} className="-my-1">{t('nis2reg.doc.missing_help')}</InfoTip></p>}
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Register icon={FileCheck} empty={rows.length === 0} filtered={!!needle || filter !== 'current'} onClear={() => { setQ(''); setFilter('current'); }}
                    title={t('nis2reg.doc.empty')} help={t('nis2reg.doc.empty_help')} action={manager && <Button variant="outline" onClick={() => setAdding('')}><Plus className="size-4" aria-hidden />{t('nis2reg.doc.new')}</Button>}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.doc.one')}</TableHead><TableHead>{t('nis2reg.state')}</TableHead><TableHead>{t('nis2reg.next_review')}</TableHead>
                            <TableHead>{t('nis2reg.doc.approval')}</TableHead><TableHead className="hidden xl:table-cell">{t('nis2reg.doc.codes')}</TableHead><TableHead className="hidden lg:table-cell">{t('nis2reg.owner')}</TableHead>{withAdd && <TableHead />}
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((r) => {
                            if (!r.doc) return (
                                <TableRow key={r.type.key} className={manager ? 'cursor-pointer' : undefined} onClick={manager ? () => setAdding(r.type.key) : undefined}>
                                    <TableCell className="text-muted-foreground sm:min-w-56">{tx(r.type.title)}</TableCell>
                                    <TableCell><StatusBadge tone="warning">{t('nis2reg.doc.state.missing')}</StatusBadge></TableCell>
                                    <TableCell className="max-sm:hidden!"><None /></TableCell>
                                    <TableCell className="max-sm:hidden!"><None /></TableCell>
                                    <TableCell className="hidden text-muted-foreground xl:table-cell"><Codes codes={r.type.codes} /></TableCell>
                                    <TableCell className="hidden max-sm:hidden! lg:table-cell"><None /></TableCell>
                                    {withAdd && <TableCell className="py-1.5 text-right"><Button variant="outline" size="sm" aria-label={t('nis2reg.doc.add_type', { name: tx(r.type.title) })} onClick={(e) => { e.stopPropagation(); setAdding(r.type.key); }}>{t('common.add')}</Button></TableCell>}
                                </TableRow>
                            );
                            const d = r.doc;
                            const ok = d.versions.find((v) => v.state === 'approved');
                            const draft = d.state === 'draft' ? undefined : d.versions.find((v) => v.state === 'draft');
                            const type = typeOf(d);
                            return (
                                <TableRow key={d.id} className="cursor-pointer" onClick={() => setOpen(d.id)}>
                                    <TableCell className="sm:min-w-56"><RowTitle onOpen={() => setOpen(d.id)} sub={type.toLowerCase() === d.title.toLowerCase() ? undefined : type}>{d.title}</RowTitle></TableCell>
                                    <TableCell><div>
                                        <StatusBadge tone={TONE[d.state] ?? 'warning'}>{t(`nis2reg.doc.state.${d.state || 'none'}`)}</StatusBadge>
                                        {draft && <div className="whitespace-nowrap text-xs font-medium text-status-warning">{t('nis2reg.doc.draft_waiting', { v: draft.version })}</div>}
                                    </div></TableCell>
                                    <TableCell><DueDay day={d.next_review_on} overdue={d.review_overdue || undefined} settled={d.retired} /></TableCell>
                                    <TableCell>{ok ? <div><span className="whitespace-nowrap">{t('nis2reg.doc.version_on', { v: ok.version, day: day(ok.approved_on) })}</span>
                                        <div className="text-xs text-muted-foreground">{ok.approver_name}</div></div> : <None />}</TableCell>
                                    <TableCell className="hidden xl:table-cell"><Codes codes={d.measure_codes} /></TableCell>
                                    <TableCell className="hidden lg:table-cell"><OwnerName name={d.owner_name} /></TableCell>
                                    {withAdd && <TableCell className="max-sm:hidden!" />}
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table>
                </Register>
            </QueryState>
            {current && <DocumentDialog key={current.id} org={org} manager={manager} meta={meta} doc={current} onClose={() => setOpen('')} onSaved={() => setOpen('')} />}
            {adding !== null && <DocumentDialog org={org} manager={manager} meta={meta} type={adding} onClose={() => setAdding(null)} onSaved={(d) => { setAdding(null); setOpen(d.id); }} />}
        </div>
    );
}

/** Codes wrap one by one, never inside one. */
function Codes({ codes }: { codes: string[] }) {
    if (codes.length === 0) return <None />;
    return <span className="flex flex-wrap gap-x-2 max-sm:justify-end">{codes.map((c) => <span key={c} className="whitespace-nowrap">{c}</span>)}</span>;
}

function DocumentDialog({ org, manager, meta, doc, type = '', onClose, onSaved }: {
    org: number; manager: boolean; meta: TabProps['meta']; doc?: RegDocument; type?: string; onClose: () => void; onSaved: (d: RegDocument) => void;
}) {
    const { t } = useTranslation();
    const tx = useText();
    const askDelete = useAskDelete();
    const types = meta.catalog.document_types;
    const first = types.find((x) => x.key === type);
    const [f, setF] = useState<DocumentInput>({
        doc_type: doc?.doc_type ?? first?.key ?? types[0]?.key ?? 'other', type_label: doc?.type_label ?? '', title: doc?.title ?? tx(first?.title), owner_id: doc?.owner_id ?? null,
        measure_codes: doc?.measure_codes ?? (first ?? types[0])?.codes ?? [], next_review_on: doc?.next_review_on ?? '', note: doc?.note ?? '', retired: doc?.retired ?? false,
    });
    const [codes, setCodes] = useState(f.measure_codes.join(', '));
    const [inlineForm, setInlineForm] = useState(false);
    const set = <K extends keyof DocumentInput>(k: K, v: DocumentInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const def = types.find((x) => x.key === f.doc_type);
    const save = useWrite(() => nis2RegistersApi.saveDocument(org, { ...f, measure_codes: codes.split(/[\s,;]+/).filter(Boolean) }, doc?.id), onSaved);
    const remove = useWrite(() => nis2RegistersApi.removeDocument(org, doc?.id ?? 0), onClose);
    return (
        <RecordDialog wide title={doc ? doc.title : t('nis2reg.doc.new')} description={t(doc ? 'nis2reg.doc.dialog_help' : 'nis2reg.doc.new_help')} manager={manager} pending={save.isPending}
            onClose={onClose} onSave={() => save.mutate()} saveLabel={doc ? undefined : t('nis2reg.doc.create')} inlineForm={inlineForm}
            actions={doc && !doc.versions.some((v) => v.state !== 'draft') && <DeleteButton onClick={() => void askDelete(t('nis2reg.delete_ask', { name: doc.title }), () => remove.mutate(), t('nis2reg.doc.delete_help'))} />}
            before={doc && <Versions org={org} manager={manager && !doc.retired} doc={doc} months={def?.review_months} onForm={setInlineForm} />}>
            <FieldGroup title={doc && t('nis2reg.doc.data')}>
                <Field wide={f.doc_type !== 'other'} label={t('nis2reg.doc.type')} help={def && <Refs refs={[def.ref]} catalog={meta.catalog} />}>{(i) => <NativeSelect id={i} className="w-full" value={f.doc_type} onChange={(e) => {
                    const next = types.find((x) => x.key === e.target.value);
                    set('doc_type', e.target.value);
                    if (next && !doc) { setCodes(next.codes.join(', ')); if (!f.title || types.some((x) => tx(x.title) === f.title)) set('title', tx(next.title)); }
                }}>{types.map((x) => <option key={x.key} value={x.key}>{tx(x.title)}</option>)}<option value="other">{t('nis2reg.doc.other')}</option></NativeSelect>}</Field>
                {f.doc_type === 'other' && <Field label={t('nis2reg.doc.type_label')}>{(i) => <Input id={i} required value={f.type_label} onChange={(e) => set('type_label', e.target.value)} />}</Field>}
                <Field wide label={t('nis2reg.title_label')}>{(i) => <Input id={i} required value={f.title} onChange={(e) => set('title', e.target.value)} />}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.next_review')} help={def?.review_months ? t('nis2reg.doc.review_months', { count: def.review_months }) : undefined}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => set('next_review_on', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.doc.codes')} help={t('nis2reg.doc.codes_help')}>{(i) => <Input id={i} value={codes} onChange={(e) => setCodes(e.target.value)} placeholder="GV.PO-01, GV.RR-02" />}</Field>
                <Field wide label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
                {doc && <Check className="sm:col-span-2" label={t('nis2reg.doc.retired')} checked={f.retired} onChange={(v) => set('retired', v)} />}
            </FieldGroup>
        </RecordDialog>
    );
}

/** The history of a document: a draft changes, an approved version does not. */
function Versions({ org, manager, doc, months, onForm }: { org: number; manager: boolean; doc: RegDocument; months?: number; onForm: (open: boolean) => void }) {
    const { t } = useTranslation();
    // One draft at a time (the server refuses a second one), and one form at a time: a version being written ('new' or its id), or the approval of one.
    const [form, setForm] = useState<{ kind: 'edit' | 'approve'; id: number | 'new' } | null>(null);
    const show = (x: typeof form) => { setForm(x); onForm(x !== null); };
    const close = () => show(null);
    return (
        <section className="space-y-3">
            <ListHeading title={t('nis2reg.doc.versions')}>
                {manager && !form && !doc.versions.some((v) => v.state === 'draft') && <Button type="button" variant="outline" size="sm" onClick={() => show({ kind: 'edit', id: 'new' })}><Plus className="size-4" aria-hidden />{t('nis2reg.doc.new_version')}</Button>}
            </ListHeading>
            {form?.id === 'new' && <VersionForm org={org} doc={doc} onClose={close} />}
            {doc.versions.length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2reg.doc.no_versions')}</p> : (
                <ul className="divide-y border-t">
                    {doc.versions.map((v) => (
                        <li key={v.id} className="space-y-3 py-3 text-sm">
                            <VersionRow org={org} doc={doc.id} version={v} manager={manager && !form} onEdit={() => show({ kind: 'edit', id: v.id })} onApprove={() => show({ kind: 'approve', id: v.id })} />
                            {form?.id === v.id && (form.kind === 'edit'
                                ? <VersionForm org={org} doc={doc} version={v} onClose={close} />
                                : <ApproveForm org={org} doc={doc.id} version={v.id} months={months} onClose={close} />)}
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}

function VersionRow({ org, doc, version: v, manager, onEdit, onApprove }: { org: number; doc: number; version: Version; manager: boolean; onEdit: () => void; onApprove: () => void }) {
    const { t } = useTranslation();
    const day = useDay();
    const askDelete = useAskDelete();
    const picker = useRef<HTMLInputElement>(null);
    const file = useWrite((x: File) => nis2RegistersApi.putVersionFile(org, doc, v.id, x));
    const remove = useWrite(() => nis2RegistersApi.removeVersion(org, doc, v.id));
    const by = v.approval_kind === 'signature' ? t('nis2reg.doc.signed', { name: v.signature_name }) : t('nis2reg.doc.recorded', { name: v.recorded_by });
    return (
        <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
            <div className="min-w-0 flex-1 basis-64 space-y-1">
                <div className="flex flex-wrap items-center gap-2"><span className="font-medium">{t('nis2reg.doc.version_n', { v: v.version })}</span>
                    <StatusBadge tone={TONE[v.state]}>{t(`nis2reg.doc.state_v.${v.state}`)}</StatusBadge></div>
                {v.change_note && <p>{v.change_note}</p>}
                {v.state !== 'draft' && <p className="text-muted-foreground">{t('nis2reg.doc.approved_by', { name: v.approver_name, role: v.approver_role, day: day(v.approved_on) })}, {by}{v.approval_note && `. ${v.approval_note}`}</p>}
                {v.location && <p className="text-muted-foreground">{t('nis2reg.doc.location')}: {v.location}</p>}
                {v.file && <FileName file={v.file} load={() => nis2RegistersApi.versionFile(org, doc, v.id)} />}
            </div>
            {manager && v.state === 'draft' && <div className="flex items-center gap-2">
                {!v.file && <UploadButton label={t('nis2reg.add_file')} pending={file.isPending} onFile={(x) => file.mutate(x)} />}
                <Button type="button" variant="outline" size="sm" onClick={onApprove}>{t('nis2reg.doc.approve')}</Button>
                <MoreActions size="sm" actions={[
                    { id: 'edit', label: t('common.edit'), onSelect: onEdit },
                    v.file && { id: 'file', label: t('nis2reg.doc.replace_file'), disabled: file.isPending, onSelect: () => picker.current?.click() },
                    { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void askDelete(t('nis2reg.doc.delete_version', { v: v.version }), () => remove.mutate()) },
                ]} />
                <input ref={picker} type="file" hidden aria-label={t('nis2reg.doc.replace_file')} onChange={(e) => { const x = e.target.files?.[0]; if (x) file.mutate(x); e.target.value = ''; }} />
            </div>}
        </div>
    );
}

function VersionForm({ org, doc, version, onClose }: { org: number; doc: RegDocument; version?: Version; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState<VersionInput>({ version: version?.version ?? '', location: version?.location ?? '', change_note: version?.change_note ?? '' });
    const [file, setFile] = useState<File | null>(null);
    const save = useWrite(async () => {
        const saved = await nis2RegistersApi.saveVersion(org, doc.id, f, version?.id) as Partial<RegDocument>;
        if (!file) return;
        // The answer is the document, not the version: the new one is its only draft.
        const vid = version?.id ?? saved.versions?.find((x) => x.state === 'draft')?.id;
        if (vid) await nis2RegistersApi.putVersionFile(org, doc.id, vid, file);
    }, onClose);
    return (
        <InlineForm label={t(version ? 'common.edit' : 'nis2reg.doc.new_version')} pending={save.isPending} saveLabel={t('nis2reg.doc.save_version')} onSave={() => save.mutate()} onClose={onClose}>
            <Field label={t('nis2reg.doc.version')}>{(i) => <Input id={i} required className="sm:w-32" value={f.version} placeholder="1.0" onChange={(e) => setF({ ...f, version: e.target.value })} />}</Field>
            {!version && <FileField label={t('nis2reg.doc.file')} hint={t('nis2reg.files_help')} accept="" file={file} onFile={setFile} className="sm:col-start-1 sm:col-span-2" />}
            <Field wide label={t('nis2reg.doc.location')} help={t('nis2reg.doc.location_help')}>{(i) => <Input id={i} value={f.location} onChange={(e) => setF({ ...f, location: e.target.value })} />}</Field>
            <Field wide label={t('nis2reg.doc.change_note')}>{(i) => <Input id={i} value={f.change_note} onChange={(e) => setF({ ...f, change_note: e.target.value })} />}</Field>
        </InlineForm>
    );
}

function ApproveForm({ org, doc, version, months, onClose }: { org: number; doc: number; version: number; months?: number; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState<ApprovalInput>({ approver_name: '', approver_role: '', approved_on: today(), note: '', next_review_on: null });
    const save = useWrite(() => nis2RegistersApi.approve(org, doc, version, f), onClose);
    return (
        <InlineForm label={t('nis2reg.doc.approve')} pending={save.isPending} saveLabel={t('nis2reg.doc.record_approval')} onSave={() => save.mutate()} onClose={onClose}>
            <p className="text-sm text-muted-foreground sm:col-span-2">{t('nis2reg.doc.approve_help')} <InfoTip label={t('nis2reg.doc.sign_about')} className="-my-1 align-middle">{t('nis2reg.doc.sign_help')}</InfoTip></p>
            <Field label={t('nis2reg.doc.approver')} help={t('nis2reg.doc.approver_help')}>{(i) => <Input id={i} required value={f.approver_name} onChange={(e) => setF({ ...f, approver_name: e.target.value })} />}</Field>
            <Field label={t('nis2reg.doc.approver_role')}>{(i) => <Input id={i} required value={f.approver_role} placeholder={t('nis2reg.doc.approver_role_example')} onChange={(e) => setF({ ...f, approver_role: e.target.value })} />}</Field>
            <Field label={t('nis2reg.doc.approved_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.approved_on} onChange={(e) => setF({ ...f, approved_on: e.target.value })} />}</Field>
            <Field label={t('nis2reg.next_review')} help={months ? t('nis2reg.doc.review_default', { count: months }) : undefined}>{(i) => <Input id={i} type="date" value={f.next_review_on ?? ''} onChange={(e) => setF({ ...f, next_review_on: e.target.value || null })} />}</Field>
            <Field wide label={t('nis2reg.note')} help={t('nis2reg.doc.approve_note_help')}>{(i) => <Input id={i} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
        </InlineForm>
    );
}
