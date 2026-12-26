import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarCheck, Paperclip, Plus } from '@/components/icons';
import { nis2RegistersApi, type CustomDutyInput, type Duty, type DutyInput, type DutyState } from '@/api/nis2Registers';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Segmented, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import type { StatusTone } from '@/lib/status';
import { useAuthStore } from '@/stores/useAuthStore';
import { Check, DeleteButton, DueDay, Field, FieldGroup, FileList, None, OwnerName, OwnerSelect, RecordDialog, Refs, Register, RowTitle } from './common';
import { daysTo, inOrder, today, useAskDelete, useDay, useText, useWrite, type TabProps } from './shared';

const TONE: Record<DutyState, StatusTone> = {
    overdue: 'critical', open: 'info', upcoming: 'neutral', no_date: 'warning', done: 'good', not_applicable: 'neutral',
};
const RANK: Record<DutyState, number> = { overdue: 0, open: 1, no_date: 2, upcoming: 3, done: 4, not_applicable: 5 };
const SETTLED: DutyState[] = ['done', 'not_applicable'];
const FILTERS = ['todo', 'overdue', 'settled', 'all'] as const;
type Filter = (typeof FILTERS)[number];

const id = (d: Pick<Duty, 'key' | 'occurrence'>) => `${d.key}/${d.occurrence}`;
/** The window is open: a person's turn, and in amber when it is about to close. */
const tone = (d: Duty): StatusTone => (d.state === 'open' && d.due && daysTo(d.due) <= 30 ? 'warning' : TONE[d.state]);

/** Adempimenti: the ACN calendar and the organization's own duties. */
export function DutiesTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    const [filter, setFilter] = useState<Filter>('todo');
    const [adding, setAdding] = useState<'change' | 'own' | null>(null);
    const list = useQuery({ queryKey: ['nis2reg', 'duties', org], queryFn: () => nis2RegistersApi.duties(org) });
    const all = inOrder(list.data ?? [], (d) => RANK[d.state], (d) => d.due, (d) => tx(d.title));
    const by: Record<Filter, Duty[]> = {
        todo: all.filter((d) => !SETTLED.includes(d.state)), overdue: all.filter((d) => d.state === 'overdue'),
        settled: all.filter((d) => SETTLED.includes(d.state)), all,
    };
    const rows = by[filter];
    const current = open ? all.find((d) => id(d) === open) : undefined;
    // What was done has nothing to show among what is still to do.
    const withDone = filter === 'settled' || filter === 'all';
    return (
        <div className="space-y-3">
            <Toolbar className="justify-between">
                <Segmented<Filter> label={t('nis2reg.filter')} value={filter} onValueChange={setFilter}
                    options={FILTERS.map((k) => ({ value: k, label: <>{t(`nis2reg.duty.filter_${k}`)}{list.data && <span className="opacity-75">{by[k].length}</span>}</> }))} />
                {manager && <div className="flex flex-wrap gap-2">
                    <Button variant="outline" onClick={() => setAdding('change')}>{t('nis2reg.duty.new_change')}</Button>
                    <Button onClick={() => setAdding('own')}><Plus className="size-4" aria-hidden />{t('nis2reg.duty.new_own')}</Button>
                </div>}
            </Toolbar>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Register icon={CalendarCheck} empty={rows.length === 0} filtered={(filter === 'overdue' || filter === 'settled') && all.length > 0} onClear={() => setFilter('todo')}
                    title={t(all.length > 0 ? 'nis2reg.duty.empty_todo' : 'nis2reg.duty.empty')} help={t(all.length > 0 ? 'nis2reg.duty.empty_todo_help' : 'nis2reg.duty.empty_help')}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.duty.one')}</TableHead><TableHead>{t('nis2reg.duty.window')}</TableHead><TableHead>{t('nis2reg.state')}</TableHead>
                            <TableHead>{t('nis2reg.owner')}</TableHead>{withDone && <TableHead>{t('nis2reg.duty.done')}</TableHead>}
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((d) => {
                            const settled = SETTLED.includes(d.state);
                            return (
                                <TableRow key={id(d)} className="cursor-pointer" onClick={() => setOpen(id(d))}>
                                    <TableCell className="sm:min-w-72"><div className="min-w-0">
                                        <RowTitle onOpen={() => setOpen(id(d))} sub={d.event_note ? `${d.event_note}, ${day(d.event_on)}` : undefined}>{tx(d.title)}{d.rule === 'yearly' ? ` ${d.occurrence}` : ''}</RowTitle>
                                        {(d.custom_id || d.uncertain) && <span className="flex flex-wrap gap-1 pt-0.5 max-sm:justify-end">
                                            {d.custom_id ? <Badge variant="outline">{t('nis2reg.duty.own')}</Badge> : null}
                                            {d.uncertain && <Badge variant="outline" title={t('nis2reg.to_verify_help')}>{t('nis2reg.to_verify')}</Badge>}
                                        </span>}
                                    </div></TableCell>
                                    <TableCell><DueDay day={d.due} overdue={d.state === 'overdue'} settled={settled} note={d.state === 'upcoming' && d.from && d.from !== d.due ? t('nis2reg.duty.from', { day: day(d.from) }) : undefined} /></TableCell>
                                    <TableCell><StatusBadge tone={tone(d)}>{t(`nis2reg.duty.state.${d.state}`)}</StatusBadge></TableCell>
                                    <TableCell>{settled && !d.owner_name ? <None /> : <OwnerName name={d.owner_name} />}</TableCell>
                                    {withDone && <TableCell>{d.done_on ? <div>
                                        <span className="whitespace-nowrap">{day(d.done_on)}{d.receipts.length > 0 && <Paperclip className="ml-1.5 inline size-4 text-muted-foreground" role="img" aria-label={t('nis2reg.duty.receipts')} />}</span>
                                        <span className="block text-xs text-muted-foreground">{[d.done_by, d.reference, d.late && t('nis2reg.duty.late')].filter(Boolean).join(', ')}</span>
                                    </div> : <None />}</TableCell>}
                                </TableRow>
                            );
                        })}</TableBody>
                    </Table>
                </Register>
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
    const askDelete = useAskDelete();
    const user = useAuthStore((x) => x.user);
    const [f, setF] = useState({ status: d.status, reason: d.reason, owner_id: d.owner_id, done_on: d.done_on, done_by: d.done_by, note: d.note, reference: d.reference });
    const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => setF((x) => ({ ...x, [k]: v }));
    const [own, setOwn] = useState(false);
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
    const text = tx(d.description);
    return (
        <RecordDialog wide title={`${tx(d.title)}${d.rule === 'yearly' ? ` ${d.occurrence}` : ''}`} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            description={<div className="space-y-2">
                {text && <p>{text}</p>}
                {d.event_on && <p>{t('nis2reg.duty.happened', { day: day(d.event_on) })}: {d.event_note}</p>}
                <p className="font-medium text-foreground">{!d.due ? t('nis2reg.duty.no_date_help') : d.from && d.from !== d.due ? t('nis2reg.duty.term', { from: day(d.from), due: day(d.due) }) : t('nis2reg.duty.term_day', { due: day(d.due) })}</p>
                <Refs refs={d.refs} catalog={meta.catalog} /></div>}
            actions={<>
                {d.custom_id ? <Button type="button" variant="ghost" className="sm:mr-auto" onClick={() => setOwn(true)}>{t('nis2reg.duty.edit_own')}</Button> : null}
                {d.rule === 'event' && d.event_on && <DeleteButton onClick={() => void askDelete(t('nis2reg.duty.delete_change'), () => remove.mutate(), d.event_note)} />}
            </>}
            after={<FileList title={t('nis2reg.duty.receipts')} files={d.receipts} load={(x) => nis2RegistersApi.receipt(org, d, x.id)} adding={attach.isPending}
                onAdd={manager ? (x) => attach.mutate(x) : undefined} onRemove={manager && d.status === 'todo' ? (x) => detach.mutate(x.id) : undefined} />}>
            <FieldGroup>
                <Field label={t('nis2reg.state')}>{(i) => <NativeSelect id={i} className="w-full" value={f.status} onChange={(e) => {
                    const v = e.target.value as Duty['status'];
                    setF((x) => ({ ...x, status: v, done_on: v === 'done' ? x.done_on || today() : x.done_on,
                        done_by: v === 'done' ? x.done_by || user?.full_name || user?.username || '' : x.done_by }));
                }}>{(['todo', 'done', 'not_applicable'] as const).map((s) => <option key={s} value={s}>{t(`nis2reg.duty.status.${s}`)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                {f.status === 'done' && <>
                    <Field label={t('nis2reg.duty.done_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.done_on} onChange={(e) => set('done_on', e.target.value)} />}</Field>
                    <Field label={t('nis2reg.duty.done_by')}>{(i) => <Input id={i} required value={f.done_by} onChange={(e) => set('done_by', e.target.value)} />}</Field>
                </>}
                {f.status === 'not_applicable' && <Field wide label={t('nis2reg.duty.reason')}>{(i) => <Textarea id={i} required rows={2} value={f.reason} onChange={(e) => set('reason', e.target.value)} />}</Field>}
                <Field wide label={t('nis2reg.duty.reference')} help={t('nis2reg.duty.reference_help')}>{(i) => <Input id={i} value={f.reference} onChange={(e) => set('reference', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            </FieldGroup>
        </RecordDialog>
    );
}

function ChangeDialog({ org, meta, onClose }: { org: number; meta: TabProps['meta']; onClose: () => void }) {
    const { t } = useTranslation();
    const [f, setF] = useState({ happened_on: today(), note: '', owner_id: null as number | null });
    const save = useWrite(() => nis2RegistersApi.addChange(org, f), onClose);
    return (
        <RecordDialog title={t('nis2reg.duty.new_change')} description={t('nis2reg.duty.change_help')} manager pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}>
            <FieldGroup>
                <Field label={t('nis2reg.duty.happened_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.happened_on} onChange={(e) => setF({ ...f, happened_on: e.target.value })} />}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => setF({ ...f, owner_id: v })} />}</Field>
                <Field wide label={t('nis2reg.duty.what_changed')}>{(i) => <Textarea id={i} required rows={3} value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} />}</Field>
            </FieldGroup>
        </RecordDialog>
    );
}

function OwnDutyDialog({ org, meta, duty, onClose }: { org: number; meta: TabProps['meta']; duty?: CustomDutyInput & { id: number }; onClose: () => void }) {
    const { t } = useTranslation();
    const askDelete = useAskDelete();
    const [f, setF] = useState<CustomDutyInput>({
        title: duty?.title ?? '', description: duty?.description ?? '', reference: duty?.reference ?? '', recurrence: duty?.recurrence ?? 'once',
        start_on: duty?.start_on ?? '', due_on: duty?.due_on ?? '', owner_id: duty?.owner_id ?? null, ended: duty?.ended ?? false,
    });
    const set = <K extends keyof CustomDutyInput>(k: K, v: CustomDutyInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const save = useWrite(() => nis2RegistersApi.saveCustomDuty(org, f, duty?.id), onClose);
    const remove = useWrite(() => nis2RegistersApi.removeCustomDuty(org, duty?.id ?? 0), onClose);
    return (
        <RecordDialog title={duty ? duty.title : t('nis2reg.duty.new_own')} description={t('nis2reg.duty.own_help')} manager pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={duty && <DeleteButton onClick={() => void askDelete(t('nis2reg.delete_ask', { name: duty.title }), () => remove.mutate(), t('nis2reg.duty.delete_own_help'))} />}>
            <FieldGroup>
                <Field wide label={t('nis2reg.title_label')}>{(i) => <Input id={i} required value={f.title} onChange={(e) => set('title', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.description')}>{(i) => <Textarea id={i} rows={2} value={f.description} onChange={(e) => set('description', e.target.value)} />}</Field>
                <Field label={t('nis2reg.duty.recurrence')}>{(i) => <NativeSelect id={i} className="w-full" value={f.recurrence} onChange={(e) => set('recurrence', e.target.value as 'once' | 'yearly')}>
                    {(['once', 'yearly'] as const).map((r) => <option key={r} value={r}>{t(`nis2reg.duty.rec.${r}`)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.owner')}>{(i) => <OwnerSelect id={i} people={meta.people} value={f.owner_id} onChange={(v) => set('owner_id', v)} />}</Field>
                <Field label={t('nis2reg.duty.start_on')}>{(i) => <Input id={i} type="date" value={f.start_on} onChange={(e) => set('start_on', e.target.value)} />}</Field>
                <Field label={t('nis2reg.duty.due_on')} help={f.recurrence === 'yearly' ? t('nis2reg.duty.due_yearly_help') : undefined}>{(i) => <Input id={i} type="date" required value={f.due_on} onChange={(e) => set('due_on', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.duty.source')}>{(i) => <Input id={i} value={f.reference} onChange={(e) => set('reference', e.target.value)} />}</Field>
                {duty && <Check className="sm:col-span-2" label={t('nis2reg.duty.ended')} checked={f.ended} onChange={(v) => set('ended', v)} />}
            </FieldGroup>
        </RecordDialog>
    );
}
