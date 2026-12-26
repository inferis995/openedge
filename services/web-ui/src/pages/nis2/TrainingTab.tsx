import { useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { BookOpenText, Plus } from '@/components/icons';
import { nis2RegistersApi, type RoleGroup, type Training, type TrainingInput } from '@/api/nis2Registers';
import { Button } from '@/components/ui/button';
import { SearchInput, Toolbar } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { KpiGrid } from '@/components/verticals/kit';
import { Check, DeleteButton, DueDay, Field, FieldGroup, FileList, FilterChips, None, RecordDialog, Register, RowTitle } from './common';
import { inOrder, today, useAskDelete, useDay, useText, useWrite, type TabProps } from './shared';

const FILTERS = ['expired', 'valid', 'left'] as const;
type Filter = 'all' | (typeof FILTERS)[number];

/** Formazione: who was trained on what, and whose training still counts. */
export function TrainingTab({ org, manager, meta, open, setOpen }: TabProps) {
    const { t, i18n } = useTranslation();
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
    const rows = inOrder(by[filter].filter((x) => (!group || x.role_group === group) && (!needle || `${x.person_name} ${x.course} ${x.provider}`.toLowerCase().includes(needle))),
        (x) => (x.valid ? 1 : 0), (x) => x.expires_on, (x) => x.person_name);
    const without = cov.data?.without ?? [];
    const hours = new Intl.NumberFormat(i18n.language, { maximumFractionDigits: 1 });
    const add = manager && <Button onClick={() => setOpen('new')}><Plus className="size-4" aria-hidden />{t('nis2reg.tr.new')}</Button>;
    return (
        <div className="space-y-3">
            {cov.data && <KpiGrid className="grid-cols-1 sm:grid-cols-2 md:grid-cols-2 lg:grid-cols-4 xl:grid-cols-4">
                {cov.data.groups.map((g) => (
                    <Coverage key={g.group} title={tx(g.title)} note={(g.expired ?? []).length > 0 && <span className="font-medium text-status-warning">{t('nis2reg.tr.expired_people', { names: (g.expired ?? []).join(', ') })}</span>}>
                        {g.people > 0 ? t('nis2reg.tr.valid_of', { valid: g.valid, people: g.people }) : <span className="font-normal text-muted-foreground">{t('nis2reg.tr.nobody')}</span>}
                    </Coverage>
                ))}
                <Coverage title={t('nis2reg.tr.without')} note={without.length > 0 && without.join(', ')}>{without.length}</Coverage>
            </KpiGrid>}
            <Toolbar>
                <SearchInput value={q} onValueChange={setQ} placeholder={t('nis2reg.tr.search')} />
                <NativeSelect aria-label={t('nis2reg.tr.group')} className="max-sm:w-full" value={group} onChange={(e) => setGroup(e.target.value)}>
                    <option value="">{t('nis2reg.tr.all_groups')}</option>
                    {meta.catalog.role_groups.map((g) => <option key={g.key} value={g.key}>{tx(g.title)}</option>)}
                </NativeSelect>
                <FilterChips<Filter> label={t('nis2reg.filter')} value={filter} base="all" onChange={setFilter}
                    options={FILTERS.map((k) => ({ key: k, label: t(`nis2reg.tr.filter_${k}`), n: by[k].length }))} />
                {add && <div className="sm:ml-auto">{add}</div>}
            </Toolbar>
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                <Register icon={BookOpenText} empty={rows.length === 0} filtered={!!needle || !!group || filter !== 'all'} onClear={() => { setQ(''); setGroup(''); setFilter('all'); }}
                    title={t('nis2reg.tr.empty')} help={t('nis2reg.tr.empty_help')}>
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2reg.tr.person')}</TableHead><TableHead>{t('nis2reg.tr.expires_on')}</TableHead><TableHead>{t('nis2reg.tr.course')}</TableHead><TableHead>{t('nis2reg.tr.held_on')}</TableHead>
                            <TableHead className="hidden text-right md:table-cell">{t('nis2reg.tr.hours')}</TableHead><TableHead className="hidden lg:table-cell">{t('nis2reg.tr.verified')}</TableHead><TableHead className="hidden text-right md:table-cell">{t('nis2reg.tr.certificates')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((x) => (
                            <TableRow key={x.id} className="cursor-pointer" onClick={() => setOpen(x.id)}>
                                <TableCell className="sm:min-w-44"><RowTitle onOpen={() => setOpen(x.id)} sub={groupName(x.role_group)}>{x.person_name}</RowTitle></TableCell>
                                <TableCell>{x.expires_on ? <DueDay day={x.expires_on} settled={x.left} late={(count) => t('nis2reg.tr.expired_since', { count })} /> : <span className="text-muted-foreground">{t('nis2reg.tr.no_expiry')}</span>}</TableCell>
                                <TableCell><div>{x.course}{x.provider && <div className="text-xs text-muted-foreground">{x.provider}</div>}</div></TableCell>
                                <TableCell className="whitespace-nowrap">{day(x.held_on)}</TableCell>
                                <TableCell className="hidden text-right md:table-cell">{x.hours === null ? <None /> : hours.format(x.hours)}</TableCell>
                                <TableCell className="hidden lg:table-cell">{x.verified || <None />}</TableCell>
                                <TableCell className="hidden text-right md:table-cell">{x.files.length || <None />}</TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                </Register>
            </QueryState>
            {(open === 'new' || current) && (
                <TrainingDialog key={open} org={org} manager={manager} meta={meta} row={current} onClose={() => setOpen('')} />
            )}
        </div>
    );
}

/** How a group of people stands, in one cell of the strip. */
function Coverage({ title, note, children }: { title: string; note?: ReactNode; children: ReactNode }) {
    return (
        <div className="min-w-0 space-y-0.5 px-4 py-3">
            <div className="text-sm text-muted-foreground">{title}</div>
            <div className="font-semibold">{children}</div>
            {note && <div className="text-xs text-muted-foreground">{note}</div>}
        </div>
    );
}

function TrainingDialog({ org, manager, meta, row, onClose }: { org: number; manager: boolean; meta: TabProps['meta']; row?: Training; onClose: () => void }) {
    const { t } = useTranslation();
    const tx = useText();
    const askDelete = useAskDelete();
    const [f, setF] = useState<TrainingInput>({
        user_id: row?.user_id ?? null, person_name: row?.person_name ?? '', role_group: row?.role_group ?? 'staff', course: row?.course ?? '', provider: row?.provider ?? '',
        held_on: row?.held_on ?? today(), expires_on: row?.expires_on ?? '', hours: row?.hours ?? null, verified: row?.verified ?? '', note: row?.note ?? '', left: row?.left ?? false,
    });
    const set = <K extends keyof TrainingInput>(k: K, v: TrainingInput[K]) => setF((x) => ({ ...x, [k]: v }));
    const save = useWrite(() => nis2RegistersApi.saveTraining(org, f, row?.id), onClose);
    const remove = useWrite(() => nis2RegistersApi.removeTraining(org, row?.id ?? 0), onClose);
    const attach = useWrite((x: File) => nis2RegistersApi.addTrainingFile(org, row?.id ?? 0, x));
    const detach = useWrite((fid: number) => nis2RegistersApi.removeTrainingFile(org, row?.id ?? 0, fid));
    return (
        <RecordDialog wide title={row ? `${row.person_name}, ${row.course}` : t('nis2reg.tr.new')} description={t('nis2reg.tr.dialog_help')} manager={manager} pending={save.isPending} onClose={onClose} onSave={() => save.mutate()}
            actions={row && <DeleteButton onClick={() => void askDelete(t('nis2reg.tr.delete'), () => remove.mutate(), `${row.person_name}, ${row.course}`)} />}
            after={row ? <FileList title={t('nis2reg.tr.evidence')} files={row.files} load={(x) => nis2RegistersApi.trainingFile(org, row.id, x.id)} adding={attach.isPending}
                onAdd={manager ? (x) => attach.mutate(x) : undefined} onRemove={manager ? (x) => detach.mutate(x.id) : undefined} />
                : <p className="text-sm text-muted-foreground">{t('nis2reg.tr.evidence_later')}</p>}>
            <FieldGroup title={t('nis2reg.tr.person')}>
                <Field label={t('nis2reg.tr.user')}>{(i) => <NativeSelect id={i} className="w-full" value={f.user_id ?? ''} onChange={(e) => {
                    const p = meta.people.find((x) => x.id === Number(e.target.value));
                    setF((x) => ({ ...x, user_id: p?.id ?? null, person_name: p ? p.name || p.username : '' }));
                }}><option value="">{t('nis2reg.tr.not_a_user')}</option>{meta.people.map((p) => <option key={p.id} value={p.id}>{p.name || p.username}</option>)}</NativeSelect>}</Field>
                <Field label={t('nis2reg.tr.name')}>{(i) => <Input id={i} required readOnly={f.user_id !== null} value={f.person_name} onChange={(e) => set('person_name', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.tr.group')}>{(i) => <NativeSelect id={i} className="w-full" value={f.role_group} onChange={(e) => set('role_group', e.target.value as RoleGroup)}>
                    {meta.catalog.role_groups.map((g) => <option key={g.key} value={g.key}>{tx(g.title)}</option>)}</NativeSelect>}</Field>
            </FieldGroup>
            <FieldGroup title={t('nis2reg.tr.course')}>
                <Field wide label={t('nis2reg.tr.course_title')}>{(i) => <Input id={i} required value={f.course} onChange={(e) => set('course', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.provider')}>{(i) => <Input id={i} value={f.provider} onChange={(e) => set('provider', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.hours')}>{(i) => <Input id={i} type="number" className="sm:w-24" min={0} step="0.5" value={f.hours ?? ''} onChange={(e) => set('hours', e.target.value === '' ? null : Number(e.target.value))} />}</Field>
                <Field label={t('nis2reg.tr.held_on')}>{(i) => <Input id={i} type="date" required max={today()} value={f.held_on} onChange={(e) => set('held_on', e.target.value)} />}</Field>
                <Field label={t('nis2reg.tr.expires_on')} help={t('nis2reg.tr.expires_help')}>{(i) => <Input id={i} type="date" value={f.expires_on} onChange={(e) => set('expires_on', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.tr.verified')} help={t('nis2reg.tr.verified_help')}>{(i) => <Input id={i} value={f.verified} onChange={(e) => set('verified', e.target.value)} />}</Field>
                <Field wide label={t('nis2reg.note')}>{(i) => <Textarea id={i} rows={2} value={f.note} onChange={(e) => set('note', e.target.value)} />}</Field>
                {row && <Check className="sm:col-span-2" label={t('nis2reg.tr.left')} checked={f.left} onChange={(v) => set('left', v)} />}
            </FieldGroup>
        </RecordDialog>
    );
}
