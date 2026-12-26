// What the scheduler plans with, kept by the planner: the machines'
// calendars and speeds, the setup matrix, the blocks.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarOff, Factory, Plus, Trash2 } from '@/components/icons';

import { schedulingApi, type MachineCounters, type MachineRow, type MatrixEntry } from '@/api/scheduling';
import { shiftsApi } from '@/api/shifts';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { FilterChip } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { InfoTip } from '@/components/verticals/kit';
import { MachineCountersDialog } from '@/components/scheduling/MachineCountersDialog';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen, fromLocalInput, toLocalInput } from '@/lib/mesFormat';

const PANEL = 'overflow-hidden rounded-lg border bg-card max-sm:overflow-visible max-sm:border-0 max-sm:bg-transparent';

function MachineEditor({ m, canEdit, shifts }: { m: MachineRow; canEdit: boolean; shifts: { id: number; name: string }[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    // The draft while edited; the server's row otherwise.
    const [draft, setD] = useState<MachineRow | null>(null);
    const d = draft ?? m;
    const dirty = draft !== null && JSON.stringify(draft) !== JSON.stringify(m);
    const save = useMutation({
        mutationFn: () => schedulingApi.saveMachine(m.id, { ...d, counters: undefined }),
        onSuccess: () => {
            setD(null);
            showApiSuccess(t('sched.saved'));
            void qc.invalidateQueries({ queryKey: ['sched-machines'] });
            void qc.invalidateQueries({ queryKey: ['sched-plan'] });
        },
        onError: (e) => showApiError(e),
    });
    // The counters are saved on their own, with the machine as the server has it.
    const [counters, setCounters] = useState(false);
    const counted = [m.counters.good_tag_id, m.counters.total_tag_id, m.counters.scrap_tag_id].filter(Boolean).length;
    const saveCounters = useMutation({
        mutationFn: (v: MachineCounters) => schedulingApi.saveMachine(m.id, { ...m, counters: v }),
        onSuccess: () => {
            setCounters(false);
            showApiSuccess(t('sched.saved'));
            void qc.invalidateQueries({ queryKey: ['sched-machines'] });
        },
        onError: (e) => showApiError(e),
    });
    const toggleShift = (id: number) => setD({ ...d, shift_ids: d.shift_ids.includes(id) ? d.shift_ids.filter((x) => x !== id) : [...d.shift_ids, id] });
    return (
        <TableRow>
            <TableCell><div><div className="font-medium">{m.name}</div>{m.line && <div className="text-xs text-muted-foreground">{m.line}</div>}</div></TableCell>
            <TableCell>
                <Switch checked={d.active} disabled={!canEdit} onCheckedChange={(v) => setD({ ...d, active: v })} aria-label={t('sched.res.active')} />
            </TableCell>
            <TableCell className="min-w-56"><div className="min-w-0">
                <NativeSelect value={d.calendar} disabled={!canEdit} aria-label={t('sched.res.calendar')}
                    onChange={(e) => setD({ ...d, calendar: e.target.value as MachineRow['calendar'] })}>
                    <option value="shifts">{t('sched.res.cal_shifts')}</option>
                    <option value="24x7">{t('sched.res.cal_247')}</option>
                </NativeSelect>
                {d.calendar === 'shifts' && shifts.length > 0 && (
                    <div className="mt-2 flex flex-wrap items-center gap-1.5 max-sm:justify-end">
                        {shifts.map((s) => (
                            <FilterChip key={s.id} className="h-7 px-2 text-xs max-sm:h-10" disabled={!canEdit} pressed={d.shift_ids.includes(s.id)} onPressedChange={() => toggleShift(s.id)}>{s.name}</FilterChip>
                        ))}
                        {d.shift_ids.length === 0 && <span className="text-xs text-muted-foreground">{t('sched.res.all_shifts')}</span>}
                    </div>
                )}
            </div></TableCell>
            <TableCell className="w-28">
                <Input type="number" min={1} max={1000} value={d.efficiency_pct} disabled={!canEdit} aria-label={t('sched.res.efficiency')}
                    onChange={(e) => setD({ ...d, efficiency_pct: Number(e.target.value) })} />
            </TableCell>
            <TableCell className="w-44">
                <Input value={d.work_center} disabled={!canEdit} placeholder={t('sched.res.work_center_ph')} aria-label={t('sched.res.work_center')}
                    onChange={(e) => setD({ ...d, work_center: e.target.value })} />
            </TableCell>
            <TableCell>
                <Button size="sm" variant="ghost" className="-ml-2 text-primary" disabled={!canEdit} onClick={() => setCounters(true)}>{t('sched.res.counters_set', { count: counted })}</Button>
                {counters && <MachineCountersDialog machine={m.name} value={m.counters} saving={saveCounters.isPending}
                    onSave={(v) => saveCounters.mutate(v)} onClose={() => setCounters(false)} />}
            </TableCell>
            <TableCell className="text-right">
                {canEdit && <Button size="sm" variant={dirty ? 'default' : 'outline'} disabled={!dirty || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>}
            </TableCell>
        </TableRow>
    );
}

export function ResourcesTab({ canEdit }: { canEdit: boolean }) {
    const { t } = useTranslation();
    const machines = useQuery({ queryKey: ['sched-machines'], queryFn: schedulingApi.machines });
    const shifts = useQuery({ queryKey: ['shifts'], queryFn: shiftsApi.list, staleTime: 60_000, retry: false });
    return (
        <div className="space-y-3 pt-3">
            <p className="flex items-center text-sm text-muted-foreground">{t('sched.res.help')}<InfoTip className="-my-1">{t('sched.res.help_more')}</InfoTip></p>
            <QueryState isLoading={machines.isLoading} error={machines.error} onRetry={() => void machines.refetch()}>
                {(machines.data ?? []).length === 0 ? <EmptyState className="rounded-lg border bg-card" icon={Factory} title={t('sched.res.empty')} /> : (
                    <div className={PANEL}>
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('sched.col_machine')}</TableHead>
                                    <TableHead>{t('sched.res.active')}</TableHead>
                                    <TableHead>{t('sched.res.calendar')}</TableHead>
                                    <TableHead>{t('sched.res.efficiency')}</TableHead>
                                    <TableHead>{t('sched.res.work_center')}</TableHead>
                                    <TableHead>{t('sched.res.counters')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {(machines.data ?? []).map((m) => (
                                    <MachineEditor key={m.id} m={m} canEdit={canEdit} shifts={(shifts.data ?? []).filter((s) => s.active).map((s) => ({ id: s.id, name: s.name }))} />
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}

export function MatrixTab({ canEdit }: { canEdit: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const matrix = useQuery({ queryKey: ['sched-matrix'], queryFn: schedulingApi.matrix });
    const machines = useQuery({ queryKey: ['sched-machines'], queryFn: schedulingApi.machines });
    const [draft, setRows] = useState<MatrixEntry[] | null>(null);
    const rows = draft ?? matrix.data ?? [];
    const save = useMutation({
        mutationFn: () => schedulingApi.saveMatrix(rows.map((r) => ({ ...r, asset_id: r.asset_id || null }))),
        onSuccess: () => {
            setRows(null);
            showApiSuccess(t('sched.saved'));
            void qc.invalidateQueries({ queryKey: ['sched-matrix'] });
        },
        onError: (e) => showApiError(e),
    });
    const set = (i: number, patch: Partial<MatrixEntry>) => setRows(rows.map((r, k) => (k === i ? { ...r, ...patch } : r)));
    return (
        <div className="space-y-3 pt-3">
            <p className="flex items-center text-sm text-muted-foreground">{t('sched.matrix.help')}<InfoTip className="-my-1">{t('sched.matrix.help_more')}</InfoTip></p>
            <QueryState isLoading={matrix.isLoading} error={matrix.error} onRetry={() => void matrix.refetch()}>
                <div className={PANEL}>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('sched.col_machine')}</TableHead>
                                <TableHead>{t('sched.matrix.from')}</TableHead>
                                <TableHead>{t('sched.matrix.to')}</TableHead>
                                <TableHead>{t('sched.matrix.minutes')}</TableHead>
                                <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {rows.length === 0 && <TableRow><TableCell colSpan={5} className="py-6 text-center text-muted-foreground">{t('sched.matrix.empty')}</TableCell></TableRow>}
                            {rows.map((r, i) => (
                                <TableRow key={i}>
                                    <TableCell className="min-w-44">
                                        <NativeSelect value={r.asset_id ?? ''} disabled={!canEdit} aria-label={t('sched.col_machine')}
                                            onChange={(e) => set(i, { asset_id: e.target.value ? Number(e.target.value) : null })}>
                                            <option value="">{t('sched.matrix.any_machine')}</option>
                                            {(machines.data ?? []).map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                                        </NativeSelect>
                                    </TableCell>
                                    <TableCell><Input value={r.from_family} disabled={!canEdit} aria-label={t('sched.matrix.from')} onChange={(e) => set(i, { from_family: e.target.value })} /></TableCell>
                                    <TableCell><Input value={r.to_family} disabled={!canEdit} aria-label={t('sched.matrix.to')} onChange={(e) => set(i, { to_family: e.target.value })} /></TableCell>
                                    <TableCell className="w-32"><Input type="number" min={0} value={Math.round(r.setup_s / 60)} disabled={!canEdit} aria-label={t('sched.matrix.minutes')}
                                        onChange={(e) => set(i, { setup_s: Math.max(0, Number(e.target.value)) * 60 })} /></TableCell>
                                    <TableCell className="text-right">
                                        {canEdit && <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={() => setRows(rows.filter((_, k) => k !== i))} />}
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                {canEdit && (
                    <div className="mt-3 flex flex-wrap gap-2">
                        <Button variant="outline" onClick={() => setRows([...rows, { asset_id: null, from_family: '*', to_family: '', setup_s: 1800 }])}><Plus className="size-4" />{t('sched.matrix.add')}</Button>
                        <Button variant={draft ? 'default' : 'outline'} disabled={save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </div>
                )}
            </QueryState>
        </div>
    );
}

export function BlocksTab({ canEdit }: { canEdit: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const blocks = useQuery({ queryKey: ['sched-blocks'], queryFn: schedulingApi.blocks });
    const machines = useQuery({ queryKey: ['sched-machines'], queryFn: schedulingApi.machines });
    const [form, setForm] = useState(() => {
        const start = new Date();
        start.setMinutes(0, 0, 0);
        start.setHours(start.getHours() + 1);
        return { asset_id: '' as number | '', start: toLocalInput(start), end: toLocalInput(new Date(start.getTime() + 2 * 3_600_000)), title: '', kind: 'maintenance' as 'maintenance' | 'other' };
    });
    const [adding, setAdding] = useState(false);
    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['sched-blocks'] });
        void qc.invalidateQueries({ queryKey: ['sched-plan'] });
    };
    const add = useMutation({
        mutationFn: () => schedulingApi.addBlock({ asset_id: form.asset_id || null, start_at: fromLocalInput(form.start) ?? '', end_at: fromLocalInput(form.end) ?? '', title: form.title, kind: form.kind }),
        onSuccess: () => { showApiSuccess(t('sched.saved')); setAdding(false); refresh(); },
        onError: (e) => showApiError(e),
    });
    const del = useMutation({ mutationFn: (id: number) => schedulingApi.deleteBlock(id), onSuccess: refresh, onError: (e) => showApiError(e) });
    const name = (id?: number | null) => (id ? machines.data?.find((m) => m.id === id)?.name ?? `#${id}` : t('sched.blocks.all_machines'));
    return (
        <div className="space-y-4 pt-3">
            <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="text-sm text-muted-foreground">{t('sched.blocks.help')}</p>
                {canEdit && <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" />{t('sched.blocks.add')}</Button>}
            </div>
            <Dialog open={adding} onOpenChange={setAdding}>
                <DialogContent className="max-w-xl">
                    <DialogHeader><DialogTitle>{t('sched.blocks.add')}</DialogTitle></DialogHeader>
                    <form id="sched-block" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); add.mutate(); }}>
                        <Field label={t('sched.col_machine')}>
                            <NativeSelect value={form.asset_id} onChange={(e) => setForm({ ...form, asset_id: e.target.value ? Number(e.target.value) : '' })}>
                                <option value="">{t('sched.blocks.all_machines')}</option>
                                {(machines.data ?? []).map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('sched.blocks.kind')}>
                            <NativeSelect value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value as 'maintenance' | 'other' })}>
                                <option value="maintenance">{t('sched.blocks.kind_maintenance')}</option>
                                <option value="other">{t('sched.blocks.kind_other')}</option>
                            </NativeSelect>
                        </Field>
                        <Field label={t('sched.blocks.from')}><Input type="datetime-local" value={form.start} onChange={(e) => setForm({ ...form, start: e.target.value })} required /></Field>
                        <Field label={t('sched.blocks.to')}><Input type="datetime-local" value={form.end} onChange={(e) => setForm({ ...form, end: e.target.value })} required /></Field>
                        <Field label={t('sched.blocks.title')} className="sm:col-span-2"><Input value={form.title} maxLength={200} onChange={(e) => setForm({ ...form, title: e.target.value })} /></Field>
                    </form>
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => setAdding(false)}>{t('common.cancel')}</Button>
                        <Button type="submit" form="sched-block" disabled={add.isPending}>{t('sched.blocks.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            <QueryState isLoading={blocks.isLoading} error={blocks.error} onRetry={() => void blocks.refetch()}>
                {(blocks.data ?? []).length === 0 ? <EmptyState className="rounded-lg border bg-card" icon={CalendarOff} title={t('sched.blocks.empty')} description={t('sched.blocks.empty_hint')} /> : (
                    <div className={PANEL}>
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('sched.col_machine')}</TableHead>
                                    <TableHead>{t('sched.blocks.from')}</TableHead>
                                    <TableHead>{t('sched.blocks.to')}</TableHead>
                                    <TableHead>{t('sched.blocks.title')}</TableHead>
                                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {(blocks.data ?? []).map((b) => (
                                    <TableRow key={b.id}>
                                        <TableCell className="font-medium">{name(b.asset_id)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmtWhen(b.start_at)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{fmtWhen(b.end_at)}</TableCell>
                                        <TableCell>{b.title || t(`sched.blocks.kind_${b.kind}`)}</TableCell>
                                        <TableCell className="text-right">
                                            {canEdit && <IconButton size="sm" icon={Trash2} label={t('common.delete')}
                                                onClick={async () => { if (await confirmAction({ title: t('sched.blocks.delete_q'), destructive: true })) del.mutate(b.id); }} />}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}
            </QueryState>
        </div>
    );
}
