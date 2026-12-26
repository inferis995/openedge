// What the scheduler plans with, kept by the planner: the machines'
// calendars and speeds, the setup matrix, the blocks.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarOff, Factory, Plus, Save, Trash2 } from 'lucide-react';

import { schedulingApi, type MachineCounters, type MachineRow, type MatrixEntry } from '@/api/scheduling';
import { shiftsApi } from '@/api/shifts';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { NativeSelect, Field } from '@/components/mes/common';
import { MachineCountersDialog } from '@/components/scheduling/MachineCountersDialog';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { fromLocalInput, toLocalInput } from '@/lib/mesFormat';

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
            <TableCell className="font-medium">{m.name}<div className="text-xs text-muted-foreground">{m.line}</div></TableCell>
            <TableCell>
                <Switch checked={d.active} disabled={!canEdit} onCheckedChange={(v) => setD({ ...d, active: v })} aria-label={t('sched.res.active')} />
            </TableCell>
            <TableCell className="min-w-56">
                <NativeSelect value={d.calendar} disabled={!canEdit} aria-label={t('sched.res.calendar')}
                    onChange={(e) => setD({ ...d, calendar: e.target.value as MachineRow['calendar'] })}>
                    <option value="shifts">{t('sched.res.cal_shifts')}</option>
                    <option value="24x7">{t('sched.res.cal_247')}</option>
                </NativeSelect>
                {d.calendar === 'shifts' && shifts.length > 0 && (
                    <div className="mt-1.5 flex flex-wrap gap-1">
                        {shifts.map((s) => (
                            <button key={s.id} type="button" disabled={!canEdit} onClick={() => toggleShift(s.id)} aria-pressed={d.shift_ids.includes(s.id)}
                                className={`rounded-full border px-2 py-0.5 text-xs ${d.shift_ids.includes(s.id) ? 'border-primary bg-primary/10 text-primary' : 'text-muted-foreground'}`}>
                                {s.name}
                            </button>
                        ))}
                        <span className="self-center text-[11px] text-muted-foreground">{d.shift_ids.length === 0 ? t('sched.res.all_shifts') : ''}</span>
                    </div>
                )}
            </TableCell>
            <TableCell className="w-28">
                <Input type="number" min={1} max={1000} value={d.efficiency_pct} disabled={!canEdit} aria-label={t('sched.res.efficiency')}
                    onChange={(e) => setD({ ...d, efficiency_pct: Number(e.target.value) })} />
            </TableCell>
            <TableCell className="w-44">
                <Input value={d.work_center} disabled={!canEdit} placeholder={t('sched.res.work_center_ph')} aria-label={t('sched.res.work_center')}
                    onChange={(e) => setD({ ...d, work_center: e.target.value })} />
            </TableCell>
            <TableCell>
                <Button size="sm" variant="ghost" disabled={!canEdit} onClick={() => setCounters(true)}>{t('sched.res.counters_set', { count: counted })}</Button>
                {counters && <MachineCountersDialog machine={m.name} value={m.counters} saving={saveCounters.isPending}
                    onSave={(v) => saveCounters.mutate(v)} onClose={() => setCounters(false)} />}
            </TableCell>
            <TableCell className="text-right">
                {canEdit && <Button size="sm" disabled={!dirty || save.isPending} onClick={() => save.mutate()} className="gap-1.5"><Save className="size-4" />{t('common.save')}</Button>}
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
            <p className="text-sm text-muted-foreground">{t('sched.res.help')}</p>
            <QueryState isLoading={machines.isLoading} error={machines.error} onRetry={() => void machines.refetch()}>
                {(machines.data ?? []).length === 0 ? <EmptyState icon={Factory} title={t('sched.res.empty')} /> : (
                    <div className="overflow-x-auto rounded-md border">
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
            <p className="text-sm text-muted-foreground">{t('sched.matrix.help')}</p>
            <QueryState isLoading={matrix.isLoading} error={matrix.error} onRetry={() => void matrix.refetch()}>
                <div className="overflow-x-auto rounded-md border">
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
                            {rows.length === 0 && <TableRow><TableCell colSpan={5} className="text-center text-sm text-muted-foreground">{t('sched.matrix.empty')}</TableCell></TableRow>}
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
                                        {canEdit && <Button variant="ghost" size="icon" aria-label={t('common.delete')} onClick={() => setRows(rows.filter((_, k) => k !== i))}><Trash2 className="size-4" /></Button>}
                                    </TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                {canEdit && (
                    <div className="flex gap-2">
                        <Button variant="outline" className="gap-1.5" onClick={() => setRows([...rows, { asset_id: null, from_family: '*', to_family: '', setup_s: 1800 }])}><Plus className="size-4" />{t('sched.matrix.add')}</Button>
                        <Button className="gap-1.5" disabled={save.isPending} onClick={() => save.mutate()}><Save className="size-4" />{t('common.save')}</Button>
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
    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['sched-blocks'] });
        void qc.invalidateQueries({ queryKey: ['sched-plan'] });
    };
    const add = useMutation({
        mutationFn: () => schedulingApi.addBlock({ asset_id: form.asset_id || null, start_at: fromLocalInput(form.start) ?? '', end_at: fromLocalInput(form.end) ?? '', title: form.title, kind: form.kind }),
        onSuccess: () => { showApiSuccess(t('sched.saved')); refresh(); },
        onError: (e) => showApiError(e),
    });
    const del = useMutation({ mutationFn: (id: number) => schedulingApi.deleteBlock(id), onSuccess: refresh, onError: (e) => showApiError(e) });
    const name = (id?: number | null) => (id ? machines.data?.find((m) => m.id === id)?.name ?? `#${id}` : t('sched.blocks.all_machines'));
    return (
        <div className="space-y-4 pt-3">
            <p className="text-sm text-muted-foreground">{t('sched.blocks.help')}</p>
            {canEdit && (
                <form className="grid gap-3 rounded-md border p-3 sm:grid-cols-2 lg:grid-cols-6" onSubmit={(e) => { e.preventDefault(); add.mutate(); }}>
                    <Field label={t('sched.col_machine')}>
                        <NativeSelect value={form.asset_id} onChange={(e) => setForm({ ...form, asset_id: e.target.value ? Number(e.target.value) : '' })}>
                            <option value="">{t('sched.blocks.all_machines')}</option>
                            {(machines.data ?? []).map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('sched.blocks.from')}><Input type="datetime-local" value={form.start} onChange={(e) => setForm({ ...form, start: e.target.value })} required /></Field>
                    <Field label={t('sched.blocks.to')}><Input type="datetime-local" value={form.end} onChange={(e) => setForm({ ...form, end: e.target.value })} required /></Field>
                    <Field label={t('sched.blocks.title')}><Input value={form.title} maxLength={200} onChange={(e) => setForm({ ...form, title: e.target.value })} /></Field>
                    <Field label={t('sched.blocks.kind')}>
                        <NativeSelect value={form.kind} onChange={(e) => setForm({ ...form, kind: e.target.value as 'maintenance' | 'other' })}>
                            <option value="maintenance">{t('sched.blocks.kind_maintenance')}</option>
                            <option value="other">{t('sched.blocks.kind_other')}</option>
                        </NativeSelect>
                    </Field>
                    <div className="flex items-end"><Button type="submit" className="w-full gap-1.5" disabled={add.isPending}><Plus className="size-4" />{t('sched.blocks.add')}</Button></div>
                </form>
            )}
            <QueryState isLoading={blocks.isLoading} error={blocks.error} onRetry={() => void blocks.refetch()}>
                {(blocks.data ?? []).length === 0 ? <EmptyState icon={CalendarOff} title={t('sched.blocks.empty')} /> : (
                    <div className="overflow-x-auto rounded-md border">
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
                                        <TableCell>{name(b.asset_id)}</TableCell>
                                        <TableCell className="whitespace-nowrap">{new Date(b.start_at).toLocaleString()}</TableCell>
                                        <TableCell className="whitespace-nowrap">{new Date(b.end_at).toLocaleString()}</TableCell>
                                        <TableCell>{b.title || t(`sched.blocks.kind_${b.kind}`)}</TableCell>
                                        <TableCell className="text-right">
                                            {canEdit && <Button variant="ghost" size="icon" aria-label={t('common.delete')}
                                                onClick={async () => { if (await confirmAction({ title: t('sched.blocks.delete_q'), destructive: true })) del.mutate(b.id); }}><Trash2 className="size-4" /></Button>}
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
