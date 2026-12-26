import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { ListChecks, Plus } from '@/components/icons';
import { incidentsApi, type Action, type Incident, type Phase } from '@/api/incidents';
import { Button } from '@/components/ui/button';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { showApiError } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';

const PHASES: Phase[] = ['containment', 'eradication', 'recovery', 'lessons'];
const DONE: Action['status'][] = ['done', 'cancelled'];

/** What is being done about it, with who and by when; the owner of an action keeps its status. */
export function ActionsTab({ org, x, manager, me }: { org: number; x: Incident; manager: boolean; me: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['nis2', 'actions', org, x.id], queryFn: () => incidentsApi.actions(org, x.id) });
    const people = useQuery({ queryKey: ['nis2', 'people', org], queryFn: () => incidentsApi.people(org), enabled: manager });
    const [phase, setPhase] = useState<Phase>('containment');
    const [title, setTitle] = useState('');
    const save = useMutation({
        mutationFn: ({ body, aid }: { body: Partial<Action>; aid?: number }) => incidentsApi.saveAction(org, x.id, body, aid),
        onSuccess: () => { setTitle(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    const none = <span className="text-muted-foreground">–</span>;
    const rows = list.data ?? [];
    return (
        <div className="overflow-hidden rounded-lg border bg-card">
            {manager && (
                <form className="grid items-end gap-3 border-b p-4 sm:grid-cols-[11rem_minmax(0,1fr)_auto] sm:px-5" onSubmit={(e) => { e.preventDefault(); if (title.trim()) save.mutate({ body: { phase, title } }); }}>
                    <Field label={t('nis2.act.phase')} htmlFor="act-phase">
                        <NativeSelect id="act-phase" className="w-full" value={phase} onChange={(e) => setPhase(e.target.value as Phase)}>
                            {PHASES.map((p) => <option key={p} value={p}>{t(`nis2.act.phases.${p}`)}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('nis2.act.title')} htmlFor="act-title">
                        <Input id="act-title" value={title} onChange={(e) => setTitle(e.target.value)} placeholder={t('nis2.act.placeholder')} />
                    </Field>
                    <Button type="submit" variant="outline" disabled={!title.trim() || save.isPending}><Plus className="size-4" aria-hidden />{t('nis2.act.add')}</Button>
                </form>
            )}
            <QueryState isLoading={list.isLoading} error={list.data ? undefined : list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? <EmptyState icon={ListChecks} title={t('nis2.act.empty')} description={t('nis2.act.help')} /> : (
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('nis2.act.title')}</TableHead><TableHead>{t('nis2.act.phase')}</TableHead><TableHead>{t('nis2.act.owner')}</TableHead>
                            <TableHead>{t('nis2.act.due')}</TableHead><TableHead>{t('nis2.act.status')}</TableHead>
                        </TableRow></TableHeader>
                        <TableBody>{rows.map((a) => (
                            <TableRow key={a.id}>
                                <TableCell className={cn('sm:min-w-64', DONE.includes(a.status) ? 'text-muted-foreground' : 'font-medium')}><div>
                                    {a.title}
                                    {a.overdue && <StatusBadge tone="critical" dot={false} className="ml-2">{t('nis2.act.late')}</StatusBadge>}
                                </div></TableCell>
                                <TableCell className="whitespace-nowrap">{t(`nis2.act.phases.${a.phase}`)}</TableCell>
                                <TableCell>
                                    {manager ? (
                                        <NativeSelect aria-label={t('nis2.act.owner')} className="w-44" value={a.owner_id ?? 0}
                                            onChange={(e) => save.mutate({ aid: a.id, body: { owner_id: Number(e.target.value) } })}>
                                            <option value={0}>{t('nis2.act.nobody')}</option>
                                            {(people.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                                        </NativeSelect>
                                    ) : (a.owner || none)}
                                </TableCell>
                                <TableCell>
                                    {manager ? <Input type="date" className="w-40" value={a.due_at ?? ''} aria-label={t('nis2.act.due')}
                                        onChange={(e) => save.mutate({ aid: a.id, body: { due_at: e.target.value } })} /> : <DueDate day={a.due_at} />}
                                </TableCell>
                                <TableCell>
                                    <NativeSelect aria-label={t('nis2.act.status')} className="w-36" disabled={!manager && a.owner_id !== me}
                                        value={a.status} onChange={(e) => save.mutate({ aid: a.id, body: { status: e.target.value as Action['status'] } })}>
                                        {(['open', 'in_progress', 'done', 'cancelled'] as const).map((s) => <option key={s} value={s}>{t(`nis2.act.statuses.${s}`)}</option>)}
                                    </NativeSelect>
                                </TableCell>
                            </TableRow>
                        ))}</TableBody>
                    </Table>
                )}
            </QueryState>
        </div>
    );
}

function DueDate({ day }: { day?: string }) {
    const { i18n } = useTranslation();
    // A plain day: read at noon, or a zone behind UTC would show the day before.
    return day ? <>{new Date(`${day.slice(0, 10)}T12:00:00`).toLocaleDateString(i18n.language, { dateStyle: 'medium' })}</> : <span className="text-muted-foreground">–</span>;
}
