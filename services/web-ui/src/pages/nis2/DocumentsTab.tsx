import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { FileCheck, Plus } from '@/components/icons';
import { nis2RegistersApi, type ApprovalInput, type DocumentInput, type RegDocument, type Version, type VersionInput } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import type { StatusTone } from '@/lib/status';
import { Check, DueBadge, Field, FileName, FilterGroup, OwnerSelect, RecordDialog, Refs, UploadButton } from './common';
import { SELECT, today, useDay, useText, useWrite, type TabProps } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

const TONE: Record<string, StatusTone> = { approved: 'good', draft: 'warning', superseded: 'neutral' };
type Filter = 'current' | 'approved' | 'draft' | 'overdue' | 'retired';

/** Documenti: what the management bodies approve, version by version. */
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
    const by: Record<Filter, RegDocument[]> = {
        current: live, approved: live.filter((d) => d.state === 'approved'), draft: live.filter((d) => d.versions.some((v) => v.state === 'draft') || !d.state),
        overdue: live.filter((d) => d.review_overdue), retired: all.filter((d) => d.retired),
    };
    const needle = q.toLowerCase();
    const rows = by[filter].filter((d) => !needle || `${d.title} ${typeOf(d)} ${d.measure_codes.join(' ')}`.toLowerCase().includes(needle));
    const missing = meta.catalog.document_types.filter((x) => !live.some((d) => d.doc_type === x.key));
    const current = open ? all.find((d) => String(d.id) === open) : undefined;
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
                <FilterGroup label={t('nis2reg.filter')} value={filter} onChange={setFilter}
                    options={(['current', 'approved', 'draft', 'overdue', 'retired'] as const).map((k) => ({ key: k, label: t(`nis2reg.doc.filter_${k}`), n: by[k].length }))} />
                <Input className="w-56" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('nis2reg.search')} aria-label={t('nis2reg.search')} />
                {manager && <Button size="sm" className="ml-auto" onClick={() => setAdding('')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.doc.new')}</Button>}
            </div>
            {list.data && missing.length > 0 && (
                <details className="rounded-md border p-3 text-sm" open={all.length === 0}>
                    <summary className="cursor-pointer font-medium">{t('nis2reg.doc.missing', { count: missing.length })}</summary>
                    <ul className="mt-2 divide-y">
                        {missing.map((x) => (
                            <li key={x.key} className="flex flex-wrap items-center gap-2 py-1.5">
                                <span>{tx(x.title)}</span><span className="text-xs text-muted-foreground">{x.codes.join(', ')}</span>
                                {manager && <Button variant="ghost" size="sm" className="ml-auto" aria-label={t('nis2reg.doc.add_type', { name: tx(x.title) })} onClick={() => setAdding(x.key)}><Plus className="size-4" aria-hidden /></Button>}
                            </li>
                        ))}
                    </ul>
                    <p className="mt-2 text-xs text-muted-foreground">{t('nis2reg.doc.missing_help')}</p>
                </details>
            )}
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={FileCheck} title={t('nis2reg.doc.empty')} description={t('nis2reg.doc.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.doc.one')}</TableHead><TableHead>{t('nis2reg.state')}</TableHead><TableHead>{t('nis2reg.doc.approval')}</TableHead>
                            <TableHead>{t('nis2reg.next_review')}</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.doc.codes')}</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.owner')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((d) => {
                            const ok = d.versions.find((v) => v.state === 'approved');
                            return (
                                <TableRow key={d.id} className="cursor-pointer" onClick={() => setOpen(d.id)}>
                                    <TableCell className="min-w-64">
                                        <button type="button" className="text-left font-medium hover:underline" onClick={(e) => { e.stopPropagation(); setOpen(d.id); }}>{d.title}</button>
                                        <div className="text-xs text-muted-foreground">{typeOf(d)}</div>
                                    </TableCell>
                                    <TableCell><StatusBadge tone={TONE[d.state] ?? 'neutral'}>{t(`nis2reg.doc.state.${d.state || 'none'}`)}</StatusBadge></TableCell>
                                    <TableCell className="text-sm">{ok ? <>{t('nis2reg.doc.version_n', { v: ok.version })} · {day(ok.approved_on)}<div className="text-xs text-muted-foreground">{ok.approver_name}{ok.approver_role && `, ${ok.approver_role}`}</div></> : '—'}</TableCell>
                                    <TableCell><DueBadge day={d.next_review_on} overdue={d.review_overdue || undefined} /></TableCell>
                                    <TableCell className="hidden text-xs md:table-cell">{d.measure_codes.join(', ') || '—'}</TableCell>
                                    <TableCell className="hidden text-sm md:table-cell">{d.owner_name || '—'}</TableCell>
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table></div>
                )}
            </QueryState>
            {current && <DocumentDialog key={current.id} org={org} manager={manager} meta={meta} doc={current} onClose={() => setOpen('')} onSaved={() => setOpen('')} />}
            {adding !== null && <DocumentDialog org={org} manager={manager} meta={meta} type={adding} onClose={() => setAdding(null)} onSaved={(d) => { setAdding(null); setOpen(d.id); }} />}
        </div>
    );
}

function DocumentDialog({ org, manager, meta, doc, type = '', onClose, onSaved }: {
    org: number; manager: boolean; meta: TabProps['meta']; doc?: RegDocument; type?: string; onClose: () => void; onSaved: (d: RegDocument) => void;
}) {
    const { t } = useTranslation();
    const tx = useText();
    const types = meta.catalog.document_types;
    const first = types.find((x) => x.key === type);
    const [f, setF] = useState<DocumentInput>({
        doc_type: doc?.doc_type ?? first?.key ?? types[0]?.key ?? 'other', type_label: doc?.type_label ?? '', title: doc?.title ?? tx(first?.title), owner_id: doc?.owner_id ?? null,
        measure_codes: doc?.measure_codes ?? (first ?? types[0])?.codes ?? [], next_review_on: doc?.next_review_on ?? '', note: doc?.note ?? '', retired: doc?.retired ?? false,
    });
    const [codes, setCodes] = useState(f.measure_codes.join(', '));
    const [confirming, setConfirming] = useState(false);
    const set = <K extends keyof DocumentInput>(k: K, v: DocumentInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const def = types.find((x) => x.key === f.doc_type);
    const save = useWrite(() => nis2RegistersApi.saveDocument(org, { ...f, measure_codes: codes.split(/[\s,;]+/).filter(Boolean) }, doc?.id), onSaved);
    const remove = useWrite(() => nis2RegistersApi.removeDocument(org, doc?.id ?? 0), onClose);
    return (
        <RecordDialog wide title={doc ? doc.title : t('nis2reg.doc.new')} description={t('nis2reg.doc.dialog_help')} manager={manager} pending={save.isPending}
            onClose={onClose} onSave={() => save.mutate()} saveLabel={doc ? undefined : t('nis2reg.doc.create')}
            actions={doc && !doc.versions.some((v) => v.state !== 'draft') && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}
            after={doc && <Versions org={org} manager={manager && !doc.retired} doc={doc} months={def?.review_months} />}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.doc.type')} help={def && <Refs refs={[def.ref]} catalog={meta.catalog} />}>{(i) => <NativeSelect id={i} className={SELECT} value={f.doc_type} onChange={(e) => {
                    const next = types.find((x) => x.key === e.target.value);
                    set('doc_type', e.target.value);
                    if (next && !doc) { setCodes(next.codes.join(', ')); if (!f.title || types.some((x) => tx(x.title) === f.title)) set('title', tx(next.title)); }
                }}>{types.map((x) => <option key={x.key} value={x.key}>{tx(x.title)}</option>)}<option value="other">{t('nis2reg.doc.other')}</option></NativeSelect>}</Field>
                {f.doc_type === 'other' && <Field label={t('nis2reg.doc.type_label')}>{(i) => <Input id={i} required value={f.type_label} onChange={(e) => set('type_label', e.target.value)} />}</Field>}
            </div>
            <Field label={t('nis2reg.title_label')}>{(i) => <Input id={i} required value={f.title} onChange={(e) => set('title', e.target.value)} />}</Field>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.next_review')} help={def?.review_months ? t('nis2reg.doc.review_months', { count: def.review_months }) : undefined}>{(i) => <Input id={i} type="date" value={f.next_review_on} onChange={(e) => set('next_review_on', e.target.value)} />}</Field>
            </div>
            <Field label={t('nis2reg.doc.codes')} help={t('nis2reg.doc.codes_help')}>{(i) => <Input id={i} value={codes} onChange={(e) => setCodes(e.target.value)} placeholder="GV.PO-01, GV.RR-02" />}</Field>
            <Field label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            {doc && <Check label={t('nis2reg.doc.retired')} checked={f.retired} onChange={(v) => set('retired', v)} />}
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.doc.delete')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}

/** The history of a document: a draft changes, an approved version does not. */
function Versions({ org, manager, doc, months }: { org: number; manager: boolean; doc: RegDocument; months?: number }) {
    const { t } = useTranslation();
    const day = useDay();
    const [editing, setEditing] = useState<Version | 'new' | null>(null);
    const [approving, setApproving] = useState<number | null>(null);
    const file = useWrite((a: { v: number; f: File }) => nis2RegistersApi.putVersionFile(org, doc.id, a.v, a.f));
    const remove = useWrite((v: number) => nis2RegistersApi.removeVersion(org, doc.id, v));
    return (
        <section className="space-y-2">
            <div className="flex items-center justify-between"><h3 className="text-sm font-semibold">{t('nis2reg.doc.versions')}</h3>
                {manager && !editing && <Button type="button" variant="outline" size="sm" onClick={() => setEditing('new')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.doc.new_version')}</Button>}</div>
            {editing && <VersionForm org={org} doc={doc} version={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
            {doc.versions.length === 0 ? <p className="text-sm text-muted-foreground">{t('nis2reg.doc.no_versions')}</p> : (
                <ul className="divide-y rounded-md border">
                    {doc.versions.map((v) => (
                        <li key={v.id} className="space-y-1 p-3 text-sm">
                            <div className="flex flex-wrap items-center gap-2">
                                <span className="font-medium">{t('nis2reg.doc.version_n', { v: v.version })}</span>
                                <StatusBadge tone={TONE[v.state]}>{t(`nis2reg.doc.state.${v.state}`)}</StatusBadge>
                                {manager && v.state === 'draft' && <div className="ml-auto flex flex-wrap gap-1">
                                    <UploadButton label={t(v.file ? 'nis2reg.doc.replace_file' : 'nis2reg.add_file')} pending={file.isPending} onFile={(x) => file.mutate({ v: v.id, f: x })} />
                                    <Button type="button" variant="ghost" size="sm" onClick={() => setEditing(v)}>{t('common.edit')}</Button>
                                    <Button type="button" variant="ghost" size="sm" onClick={() => remove.mutate(v.id)}>{t('common.delete')}</Button>
                                    <Button type="button" size="sm" onClick={() => setApproving(v.id)}>{t('nis2reg.doc.approve')}</Button>
                                </div>}
                            </div>
                            {v.file && <FileName file={v.file} load={() => nis2RegistersApi.versionFile(org, doc.id, v.id)} />}
                            {v.location && <div className="text-xs">{t('nis2reg.doc.location')}: {v.location}</div>}
                            {v.change_note && <div className="text-xs text-muted-foreground">{v.change_note}</div>}
                            {v.state !== 'draft' && <div className="text-xs text-muted-foreground">
                                {t('nis2reg.doc.approved_by', { name: v.approver_name, role: v.approver_role, day: day(v.approved_on) })}
                                {v.approval_kind === 'signature' ? ` · ${t('nis2reg.doc.signed', { name: v.signature_name })}` : ` · ${t('nis2reg.doc.recorded', { name: v.recorded_by })}`}
                                {v.approval_note && ` · ${v.approval_note}`}
                            </div>}
                            {approving === v.id && <ApproveForm org={org} doc={doc.id} version={v.id} months={months} onClose={() => setApproving(null)} />}
                        </li>
                    ))}
                </ul>
            )}
            <p className="text-xs text-muted-foreground">{t('nis2reg.doc.versions_help')} {t('nis2reg.files_help')}</p>
        </section>
    );
}

function VersionForm({ org, doc, version, onClose }: { org: number; doc: RegDocument; version?: Version; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState<VersionInput>({ version: version?.version ?? '', location: version?.location ?? '', change_note: version?.change_note ?? '' });
    const [file, setFile] = useState<File | null>(null);
    const save = useWrite(async () => {
        const v = await nis2RegistersApi.saveVersion(org, doc.id, f, version?.id);
        if (file) await nis2RegistersApi.putVersionFile(org, doc.id, version?.id ?? v.id, file);
    }, onClose);
    return (
        <form className="space-y-3 rounded-md border bg-muted/30 p-3" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.doc.version')}>{(i) => <Input id={i} required value={f.version} placeholder="1.0" onChange={(e) => setF({ ...f, version: e.target.value })} />}</Field>
                {!version && <Field label={t('nis2reg.doc.file')}>{(i) => <Input id={i} type="file" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />}</Field>}
            </div>
            <Field label={t('nis2reg.doc.location')} help={t('nis2reg.doc.location_help')}>{(i) => <Input id={i} value={f.location} onChange={(e) => setF({ ...f, location: e.target.value })} />}</Field>
            <Field label={t('nis2reg.doc.change_note')}>{(i) => <Input id={i} value={f.change_note} onChange={(e) => setF({ ...f, change_note: e.target.value })} />}</Field>
            <div className="flex justify-end gap-2">
                <Button type="button" size="sm" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button type="submit" size="sm" disabled={save.isPending}>{t('common.save')}</Button>
            </div>
        </form>
    );
}

function ApproveForm({ org, doc, version, months, onClose }: { org: number; doc: number; version: number; months?: number; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState<ApprovalInput>({ approver_name: '', approver_role: '', approved_on: today(), note: '', next_review_on: null });
    const save = useWrite(() => nis2RegistersApi.approve(org, doc, version, f), onClose);
    return (
        <form aria-label={t('nis2reg.doc.approve')} className="mt-2 space-y-3 rounded-md border bg-muted/30 p-3" onSubmit={(e) => { e.preventDefault(); save.mutate(); }}>
            <p className="text-xs text-muted-foreground">{t('nis2reg.doc.approve_help')}</p>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.doc.approver')} help={t('nis2reg.doc.approver_help')}>{(i) => <Input id={i} required value={f.approver_name} onChange={(e) => setF({ ...f, approver_name: e.target.value })} />}</Field>
                <Field label={t('nis2reg.doc.approver_role')}>{(i) => <Input id={i} required value={f.approver_role} placeholder={t('nis2reg.doc.approver_role_example')} onChange={(e) => setF({ ...f, approver_role: e.target.value })} />}</Field>
                <Field label={t('nis2reg.doc.approved_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.approved_on} onChange={(e) => setF({ ...f, approved_on: e.target.value })} />}</Field>
                <Field label={t('nis2reg.next_review')} help={months ? t('nis2reg.doc.review_default', { count: months }) : undefined}>{(i) => <Input id={i} type="date" value={f.next_review_on ?? ''} onChange={(e) => setF({ ...f, next_review_on: e.target.value || null })} />}</Field>
            </div>
            <Field label={t('nis2reg.note')} help={t('nis2reg.doc.approve_note_help')}>{(i) => <Input id={i} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
            <div className="flex justify-end gap-2">
                <Button type="button" size="sm" variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                <Button type="submit" size="sm" disabled={save.isPending}>{t('nis2reg.doc.record_approval')}</Button>
            </div>
        </form>
    );
}
