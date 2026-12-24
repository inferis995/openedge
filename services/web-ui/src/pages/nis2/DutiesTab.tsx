import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarCheck, Paperclip, Plus } from '@/components/icons';
import { nis2RegistersApi, type CustomDutyInput, type Duty, type DutyInput, type DutyState } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import type { StatusTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
import { DueBadge, Field, FileList, FilterGroup, OwnerSelect, RecordDialog, Refs, UploadButton } from './common';
import { SELECT, today, useDay, useText, useWrite, type TabProps } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

const TONE: Record<DutyState, StatusTone> = {
    overdue: 'critical', open: 'warning', upcoming: 'info', no_date: 'warning', done: 'good', not_applicable: 'neutral',
};
const SETTLED: DutyState[] = ['done', 'not_applicable'];
type Filter = 'todo' | 'overdue' | 'settled' | 'all';

const id = (d: Pick<Duty, 'key' | 'occurrence'>) => `${d.key}/${d.occurrence}`;

/** Adempimenti: the ACN calendar and the organization's own duties. */
export function DutiesTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    const [filter, setFilter] = useState<Filter>('todo');
    const [adding, setAdding] = useState<'change' | 'own' | null>(null);
    const list = useQuery({ queryKey: ['nis2reg', 'duties', org], queryFn: () => nis2RegistersApi.duties(org) });
    const all = list.data ?? [];
    const by: Record<Filter, Duty[]> = {
        todo: all.filter((d) => !SETTLED.includes(d.state)), overdue: all.filter((d) => d.state === 'overdue'),
        settled: all.filter((d) => SETTLED.includes(d.state)), all,
    };
    const rows = by[filter];
    const current = open ? all.find((d) => id(d) === open) : undefined;
    return (
        <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
                <FilterGroup label={t('nis2reg.filter')} value={filter} onChange={setFilter}
                    options={(['todo', 'overdue', 'settled', 'all'] as const).map((k) => ({ key: k, label: t(`nis2reg.duty.filter_${k}`), n: by[k].length }))} />
                {manager && <div className="ml-auto flex flex-wrap gap-2">
                    <Button variant="outline" size="sm" onClick={() => setAdding('change')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.duty.new_change')}</Button>
                    <Button variant="outline" size="sm" onClick={() => setAdding('own')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.duty.new_own')}</Button>
                </div>}
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={CalendarCheck} title={t(filter === 'todo' ? 'nis2reg.duty.empty_todo' : 'nis2reg.duty.empty')} description={t('nis2reg.duty.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.duty.one')}</TableHead><TableHead>{t('nis2reg.state')}</TableHead><TableHead>{t('nis2reg.duty.window')}</TableHead>
                            <TableHead className="hidden md:table-cell">{t('nis2reg.owner')}</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.duty.done')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((d) => (
                            <TableRow key={id(d)} className="cursor-pointer" onClick={() => setOpen(id(d))}>
                                <TableCell className="min-w-72">
                                    <button type="button" className="text-left font-medium hover:underline" onClick={(e) => { e.stopPropagation(); setOpen(id(d)); }}>
                                        {tx(d.title)}{d.rule === 'yearly' ? ` ${d.occurrence}` : ''}</button>
                                    {d.custom_id ? <StatusBadge tone="neutral" className="ml-2">{t('nis2reg.duty.own')}</StatusBadge> : null}
                                    {d.uncertain && <StatusBadge tone="warning" className="ml-2">{t('nis2reg.to_verify')}</StatusBadge>}
                                    {d.event_note && <div className="text-xs text-muted-foreground">{day(d.event_on)} · {d.event_note}</div>}
                                </TableCell>
                                <TableCell><StatusBadge tone={TONE[d.state]}>{t(`nis2reg.duty.state.${d.state}`)}</StatusBadge>
                                    {d.late && <div className="text-xs text-muted-foreground">{t('nis2reg.duty.late')}</div>}</TableCell>
                                <TableCell>{d.from && d.from !== d.due && <div className="text-xs text-muted-foreground">{t('nis2reg.duty.from', { day: day(d.from) })}</div>}
                                    {SETTLED.includes(d.state) ? <span className="text-sm">{day(d.due)}</span> : <DueBadge day={d.due} overdue={d.state === 'overdue'} />}</TableCell>
                                <TableCell className="hidden text-sm md:table-cell">{d.owner_name || '—'}</TableCell>
                                <TableCell className="hidden text-sm md:table-cell">{d.done_on ? `${day(d.done_on)}${d.done_by ? ` · ${d.done_by}` : ''}` : '—'}
                                    {d.receipts.length > 0 && <Paperclip className="ml-1 inline size-3.5 text-muted-foreground" aria-label={t('nis2reg.duty.receipts')} />}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </QueryState>
            {current && <DutyDialog key={id(current)} org={org} manager={manager} meta={meta} duty={current} onClose={() => setOpen('')} />}
            {adding === 'change' && <ChangeDialog org={org} meta={meta} onClose={() => setAdding(null)} />}
            {adding === 'own' && <OwnDutyDialog org={org} meta={meta} onClose={() => setAdding(null)} />}
        </div>
    );
}

function DutyDialog({ org, manager, meta, duty: d, onClose }: { org: number; manager: boolean; meta: TabProps['meta']; duty: Duty; onClose: () => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    const user = useAuthStore((x) => x.user);
    const [f, setF] = useState({ status: d.status, reason: d.reason, owner_id: d.owner_id, done_on: d.done_on, done_by: d.done_by, note: d.note, reference: d.reference });
    const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));
    const [own, setOwn] = useState(false);
    const [confirming, setConfirming] = useState(false);
    const custom = useQuery({ queryKey: ['nis2reg', 'custom', org], queryFn: () => nis2RegistersApi.customDuties(org), enabled: own });
    const save = useWrite(() => {
        const body: DutyInput = { status: f.status, owner_id: f.owner_id ?? 0, note: f.note, reference: f.reference };
        if (f.status === 'not_applicable') body.reason = f.reason;
        if (f.status === 'done') { body.done_on = f.done_on; body.done_by = f.done_by; }
        return nis2RegistersApi.saveDuty(org, d, body);
    }, onClose);
    const attach = useWrite((file: File) => nis2RegistersApi.addReceipt(org, d, file));
    const detach = useWrite((fid: number) => nis2RegistersApi.removeReceipt(org, d, fid));
    const remove = useWrite(() => nis2RegistersApi.removeChange(org, d), onClose);
    const def = custom.data?.find((x) => x.id === d.custom_id);
    if (own && def) return <OwnDutyDialog org={org} meta={meta} duty={def} onClose={onClose} />;
    return (
        <RecordDialog wide title={tx(d.title)} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            description={<div className="space-y-2"><p>{tx(d.description)}</p>
                {d.event_on && <p>{t('nis2reg.duty.happened', { day: day(d.event_on) })}: {d.event_note}</p>}
                <p>{d.due ? t('nis2reg.duty.term', { from: day(d.from), due: day(d.due) }) : t('nis2reg.duty.no_date_help')}</p>
                <Refs refs={d.refs} catalog={meta.catalog} /></div>}
            actions={<>
                {d.custom_id ? <Button type="button" variant="ghost" className="mr-auto" onClick={() => setOwn(true)}>{t('nis2reg.duty.edit_own')}</Button> : null}
                {d.rule === 'event' && d.event_on && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}
            </>}
            after={<section className="space-y-2">
                <div className="flex items-center justify-between"><h3 className="text-sm font-semibold">{t('nis2reg.duty.receipts')}</h3>
                    {manager && <UploadButton label={t('nis2reg.add_file')} pending={attach.isPending} onFile={(x) => attach.mutate(x)} />}</div>
                <FileList files={d.receipts} load={(x) => nis2RegistersApi.receipt(org, d, x.id)} onRemove={manager && d.status === 'todo' ? (x) => detach.mutate(x.id) : undefined} />
                <p className="text-xs text-muted-foreground">{t('nis2reg.files_help')}</p>
            </section>}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.state')}>{(i) => <NativeSelect id={i} className={SELECT} value={f.status} onChange={(e) => {
                    const v = e.target.value as Duty['status'];
                    setF((x) => ({ ...x, status: v, done_on: v === 'done' ? x.done_on || today() : x.done_on,
                        done_by: v === 'done' ? x.done_by || user?.full_name || user?.username || '' : x.done_by }));
                }}>{(['todo', 'done', 'not_applicable'] as const).map((s) => <option key={s} value={s}>{t(`nis2reg.duty.status.${s}`)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                {f.status === 'done' && <>
                    <Field label={t('nis2reg.duty.done_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.done_on} onChange={(e) => set('done_on', e.target.value)} />}</Field>
                    <Field label={t('nis2reg.duty.done_by')}>{(i) => <Input id={i} required value={f.done_by} onChange={(e) => set('done_by', e.target.value)} />}</Field>
                </>}
            </div>
            {f.status === 'not_applicable' && <Field label={t('nis2reg.duty.reason')}>{(i) => <Textarea id={i} required rows={2} value={f.reason} onChange={(e) => set('reason', e.target.value)} />}</Field>}
            <Field label={t('nis2reg.duty.reference')} help={t('nis2reg.duty.reference_help')}>{(i) => <Input id={i} value={f.reference} onChange={(e) => set('reference', e.target.value)} />}</Field>
            <Field label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.duty.delete_change')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}

function ChangeDialog({ org, meta, onClose }: { org: number; meta: TabProps['meta']; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState({ happened_on: today(), note: '', owner_id: null as number | null });
    const save = useWrite(() => nis2RegistersApi.addChange(org, f), onClose);
    return (
        <RecordDialog title={t('nis2reg.duty.new_change')} description={t('nis2reg.duty.change_help')} manager pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.duty.happened_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.happened_on} onChange={(e) => setF({ ...f, happened_on: e.target.value })} />}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => setF({ ...f, owner_id: v })} />}</Field>
            </div>
            <Field label={t('nis2reg.duty.what_changed')}>{(i) => <Textarea id={i} required rows={3} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
        </RecordDialog>
    );
}

function OwnDutyDialog({ org, meta, duty, onClose }: { org: number; meta: TabProps['meta']; duty?: CustomDutyInput & { id: number }; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState<CustomDutyInput>({
        title: duty?.title ?? '', description: duty?.description ?? '', reference: duty?.reference ?? '', recurrence: duty?.recurrence ?? 'once',
        start_on: duty?.start_on ?? '', due_on: duty?.due_on ?? '', owner_id: duty?.owner_id ?? null, ended: duty?.ended ?? false,
    });
    const set = <K extends keyof CustomDutyInput>(k: K, v: CustomDutyInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const [confirming, setConfirming] = useState(false);
    const save = useWrite(() => nis2RegistersApi.saveCustomDuty(org, f, duty?.id), onClose);
    const remove = useWrite(() => nis2RegistersApi.removeCustomDuty(org, duty?.id ?? 0), onClose);
    return (
        <RecordDialog title={duty ? duty.title : t('nis2reg.duty.new_own')} description={t('nis2reg.duty.own_help')} manager pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={duty && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}>
            <Field label={t('nis2reg.title_label')}>{(i) => <Input id={i} required value={f.title} onChange={(e) => set('title', e.target.value)} />}</Field>
            <Field label={t('nis2reg.description')}>{(i) => <Textarea id={i} rows={2} value={f.description} onChange={(e) => set('description', e.target.value)} />}</Field>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.duty.recurrence')}>{(i) => <NativeSelect id={i} className={SELECT} value={f.recurrence} onChange={(e) => set('recurrence', e.target.value as 'once' | 'yearly')}>
                    {(['once', 'yearly'] as const).map((r) => <option key={r} value={r}>{t(`nis2reg.duty.rec.${r}`)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.duty.start_on')}>{(i) => <Input id={i} type="date" value={f.start_on} onChange={(e) => set('start_on', e.target.value)} />}</Field>
                <Field label={t('nis2reg.duty.due_on')} help={f.recurrence === 'yearly' ? t('nis2reg.duty.due_yearly_help') : undefined}>{(i) => <Input id={i} type="date" required value={f.due_on} onChange={(e) => set('due_on', e.target.value)} />}</Field>
            </div>
            <Field label={t('nis2reg.duty.source')}>{(i) => <Input id={i} value={f.reference} onChange={(e) => set('reference', e.target.value)} />}</Field>
            {duty && <label className="flex items-center gap-2 text-sm"><input type="checkbox" checked={f.ended} onChange={(e) => set('ended', e.target.checked)} />{t('nis2reg.duty.ended')}</label>}
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.duty.delete_own')} description={t('nis2reg.duty.delete_own_help')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}
