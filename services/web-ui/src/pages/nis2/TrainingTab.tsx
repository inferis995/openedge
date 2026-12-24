import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BookOpenText, Paperclip, Plus } from '@/components/icons';
import { nis2RegistersApi, type RoleGroup, type Training, type TrainingInput } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { Check, DueBadge, Field, FileList, FilterGroup, RecordDialog, UploadButton } from './common';
import { SELECT, SELECT_FILTER, today, useDay, useText, useWrite, type TabProps } from './shared';
import { NativeSelect } from '@/components/ui/native-select';

type Filter = 'all' | 'valid' | 'expired' | 'left';

/** Formazione: who was trained on what, and whose training still counts. */
export function TrainingTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t } = useTranslation();
    const tx = useText();
    const day = useDay();
    const [filter, setFilter] = useState<Filter>('all');
    const [group, setGroup] = useState('');
    const [q, setQ] = useState('');
    const list = useQuery({ queryKey: ['nis2reg', 'training', org], queryFn: () => nis2RegistersApi.training(org) });
    const cov = useQuery({ queryKey: ['nis2reg', 'coverage', org], queryFn: () => nis2RegistersApi.coverage(org) });
    const groupName = (g: string) => tx(meta.catalog.role_groups.find((x) => x.key === g)?.title);
    const all = list.data ?? [];
    const here = all.filter((x) => !x.left);
    const by: Record<Filter, Training[]> = { all: here, valid: here.filter((x) => x.valid), expired: here.filter((x) => !x.valid), left: all.filter((x) => x.left) };
    const needle = q.toLowerCase();
    const current = all.find((x) => String(x.id) === open);
    const rows = by[filter].filter((x) => (!group || x.role_group === group) && (!needle || `${x.person_name} ${x.course} ${x.provider}`.toLowerCase().includes(needle)));
    const without = cov.data?.without ?? [];
    return (
        <div className="space-y-3">
            {cov.data && <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
                {cov.data.groups.map((g) => (
                    <div key={g.group} className="rounded-md border p-3 text-sm">
                        <div className="text-xs font-medium text-muted-foreground">{tx(g.title)}</div>
                        <div className="text-lg font-semibold tabular-nums">{t('nis2reg.tr.valid_of', { valid: g.valid, people: g.people })}</div>
                        {(g.expired ?? []).length > 0 && <div className="text-xs text-status-warning">{t('nis2reg.tr.expired_people', { names: (g.expired ?? []).join(', ') })}</div>}
                    </div>
                ))}
                <div className="rounded-md border p-3 text-sm">
                    <div className="text-xs font-medium text-muted-foreground">{t('nis2reg.tr.without')}</div>
                    <div className="text-lg font-semibold tabular-nums">{without.length}</div>
                    {without.length > 0 && <details className="text-xs"><summary className="cursor-pointer text-muted-foreground">{t('nis2reg.tr.who')}</summary>{without.join(', ')}</details>}
                </div>
            </div>}
            <div className="flex flex-wrap items-center gap-2">
                <FilterGroup label={t('nis2reg.filter')} value={filter} onChange={setFilter}
                    options={(['all', 'valid', 'expired', 'left'] as const).map((k) => ({ key: k, label: t(`nis2reg.tr.filter_${k}`), n: by[k].length }))} />
                <NativeSelect aria-label={t('nis2reg.tr.group')} className={SELECT_FILTER} value={group} onChange={(e) => setGroup(e.target.value)}>
                    <option value="">{t('nis2reg.tr.all_groups')}</option>
                    {meta.catalog.role_groups.map((g) => <option key={g.key} value={g.key}>{tx(g.title)}</option>)}
                </NativeSelect>
                <Input className="w-56" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('nis2reg.search')} aria-label={t('nis2reg.search')} />
                {manager && <Button size="sm" className="ml-auto" onClick={() => setOpen('new')}><Plus className="mr-1 size-4" aria-hidden />{t('nis2reg.tr.new')}</Button>}
            </div>
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={BookOpenText} title={t('nis2reg.tr.empty')} description={t('nis2reg.tr.empty_help')} /> : (
                    <div className="overflow-x-auto rounded-md border"><Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.tr.person')}</TableHead><TableHead>{t('nis2reg.tr.course')}</TableHead><TableHead>{t('nis2reg.tr.held_on')}</TableHead>
                            <TableHead>{t('nis2reg.tr.expires_on')}</TableHead><TableHead className="hidden md:table-cell">{t('nis2reg.tr.hours')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((x) => (
                            <TableRow key={x.id} className="cursor-pointer" onClick={() => setOpen(x.id)}>
                                <TableCell className="min-w-44">
                                    <button type="button" className="text-left font-medium hover:underline" onClick={(e) => { e.stopPropagation(); setOpen(x.id); }}>{x.person_name}</button>
                                    <div className="text-xs text-muted-foreground">{groupName(x.role_group)}</div></TableCell>
                                <TableCell className="text-sm">{x.course}{x.files.length > 0 && <Paperclip className="ml-1 inline size-3.5 text-muted-foreground" aria-label={t('nis2reg.tr.evidence')} />}
                                    {x.provider && <div className="text-xs text-muted-foreground">{x.provider}</div>}</TableCell>
                                <TableCell className="text-sm">{day(x.held_on)}</TableCell>
                                <TableCell>{x.left ? day(x.expires_on) : x.expires_on ? <DueBadge day={x.expires_on} /> : <StatusBadge tone="neutral">{t('nis2reg.tr.no_expiry')}</StatusBadge>}</TableCell>
                                <TableCell className="hidden text-sm tabular-nums md:table-cell">{x.hours ?? '—'}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table></div>
                )}
            </QueryState>
            {(open === 'new' || current) && (
                <TrainingDialog key={open} org={org} manager={manager} meta={meta} row={current} onClose={() => setOpen('')} />
            )}
        </div>
    );
}

function TrainingDialog({ org, manager, meta, row, onClose }: { org: number; manager: boolean; meta: TabProps['meta']; row?: Training; onClose: () => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const [f, setF] = useState<TrainingInput>({
        user_id: row?.user_id ?? null, person_name: row?.person_name ?? '', role_group: row?.role_group ?? 'staff', course: row?.course ?? '', provider: row?.provider ?? '',
        held_on: row?.held_on ?? today(), expires_on: row?.expires_on ?? '', hours: row?.hours ?? null, verified: row?.verified ?? '', note: row?.note ?? '', left: row?.left ?? false,
    });
    const set = <K extends keyof TrainingInput>(k: K, v: TrainingInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const [confirming, setConfirming] = useState(false);
    const save = useWrite(() => nis2RegistersApi.saveTraining(org, f, row?.id), onClose);
    const remove = useWrite(() => nis2RegistersApi.removeTraining(org, row?.id ?? 0), onClose);
    const attach = useWrite((x: File) => nis2RegistersApi.addTrainingFile(org, row?.id ?? 0, x));
    const detach = useWrite((fid: number) => nis2RegistersApi.removeTrainingFile(org, row?.id ?? 0, fid));
    return (
        <RecordDialog title={row ? `${row.person_name} · ${row.course}` : t('nis2reg.tr.new')} description={t('nis2reg.tr.dialog_help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={row && <Button type="button" variant="ghost" className="mr-auto" onClick={() => setConfirming(true)}>{t('common.delete')}</Button>}
            after={row ? <section className="space-y-2">
                <div className="flex items-center justify-between"><h3 className="text-sm font-semibold">{t('nis2reg.tr.evidence')}</h3>
                    {manager && <UploadButton label={t('nis2reg.add_file')} pending={attach.isPending} onFile={(x) => attach.mutate(x)} />}</div>
                <FileList files={row.files} load={(x) => nis2RegistersApi.trainingFile(org, row.id, x.id)} onRemove={manager ? (x) => detach.mutate(x.id) : undefined} />
                <p className="text-xs text-muted-foreground">{t('nis2reg.files_help')}</p>
            </section> : <p className="text-xs text-muted-foreground">{t('nis2reg.tr.evidence_later')}</p>}>
            <div className="grid gap-3 sm:grid-cols-2">
                <Field label={t('nis2reg.tr.user')}>{(i) => <NativeSelect id={i} className={SELECT} value={f.user_id ?? ''} onChange={(e) => {
                    const p = meta.people.find((x) => x.id === Number(e.target.value));
                    setF((x) => ({ ...x, user_id: p?.id ?? null, person_name: p ? p.name || p.username : '' }));
                }}><option value="">{t('nis2reg.tr.not_a_user')}</option>{meta.people.map((p) => <option key={p.id} value={p.id}>{p.name || p.username}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.tr.name')}>{(i) => <Input id={i} required readOnly={f.user_id !== null} value={f.person_name} onChange={(e) => set('person_name', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.group')}>{(i) => <NativeSelect id={i} className={SELECT} value={f.role_group} onChange={(e) => set('role_group', e.target.value as RoleGroup)}>
                    {meta.catalog.role_groups.map((g) => <option key={g.key} value={g.key}>{tx(g.title)}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.tr.course')}>{(i) => <Input id={i} required value={f.course} onChange={(e) => set('course', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.provider')}>{(i) => <Input id={i} value={f.provider} onChange={(e) => set('provider', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.hours')}>{(i) => <Input id={i} type="number" min={0} step="0.5" value={f.hours ?? ''} onChange={(e) => set('hours', e.target.value === '' ? null : Number(e.target.value))} />}</Field>
                <Field label={t('nis2reg.tr.held_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.held_on} onChange={(e) => set('held_on', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.expires_on')} help={t('nis2reg.tr.expires_help')}>{(i) => <Input id={i} type="date" value={f.expires_on} onChange={(e) => set('expires_on', e.target.value)} />}</Field>
            </div>
            <Field label={t('nis2reg.tr.verified')} help={t('nis2reg.tr.verified_help')}>{(i) => <Input id={i} value={f.verified} onChange={(e) => set('verified', e.target.value)} />}</Field>
            <Field label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
            {row && <Check label={t('nis2reg.tr.left')} checked={f.left} onChange={(v) => set('left', v)} />}
            <ConfirmDialog open={confirming} destructive title={t('nis2reg.tr.delete')} onConfirm={() => remove.mutate()} onCancel={() => setConfirming(false)} />
        </RecordDialog>
    );
}
