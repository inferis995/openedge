import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Activity, Plus, Trash2 } from '@/components/icons';

import { mesApi, type Characteristic, type ChartKind } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { QueryState } from '@/components/ui/page-state';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Label } from '@/components/ui/label';
import { MoreActions } from '@/components/ui/more-actions';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid } from '@/components/verticals/kit';
import { ControlChart } from '@/components/mes/ControlChart';
import { Tolerance } from '@/components/mes/Tolerance';
import { Switch } from '@/components/ui/switch';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { confirmAction } from '@/lib/confirm';
import { Field, FieldGroup, Figure, MachineSelect, TagSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { fmtNum, fmtWhen, fromLocalInput, toLocalInput } from '@/lib/mesFormat';
import { SampleForm } from '@/components/mes/SampleForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { useCustomFields } from '@/hooks/useCustomFields';
import { fieldLabel } from '@/lib/customFields';
import { PageHeader } from '@/components/ui/page-header';

const CHARTS: ChartKind[] = ['xbar_r', 'xbar_s', 'imr', 'p', 'np', 'c'];

const SPCPage = () => {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const { data: list = [], isLoading, error, refetch } = useQuery({ queryKey: ['mes-characteristics'], queryFn: mesApi.characteristics });
    const [picked, setSelected] = useState<number | null>(null);
    const selected = picked ?? list[0]?.id ?? null;
    const [edit, setEdit] = useState<Partial<Characteristic> | null>(null);
    const save = useMutation({
        mutationFn: () => mesApi.saveCharacteristic(edit ?? {}),
        onSuccess: (c) => {
            qc.invalidateQueries({ queryKey: ['mes-characteristics'] });
            setSelected(c.id);
            setEdit(null);
        },
        onError: (e) => showApiError(e, t('mes.spc.save_failed')),
    });
    const del = useMutation({
        mutationFn: (id: number) => mesApi.deleteCharacteristic(id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['mes-characteristics'] }); setSelected(null); },
    });
    const openNew = () => setEdit({ chart: 'xbar_r', subgroup_size: 5, sampling: 'manual', enabled: true, decimals: 3, alarm_severity: 'warning', rule_set: 'nelson', interval_s: 0 });
    const current = list.find((c) => c.id === selected) ?? null;
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.spc.title')}
                description={t('mes.spc.subtitle')}
                actions={isAdmin() && list.length > 0 ? <Button onClick={openNew}><Plus size={16} /> {t('mes.spc.new')}</Button> : undefined}
            />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.spc.load_failed')} skeleton="cards">
            {list.length === 0 ? (
                <EmptyState className="rounded-lg border bg-card" icon={Activity} title={t('mes.spc.empty')} description={t('mes.spc.empty_hint')}
                    action={isAdmin() ? <Button onClick={openNew}><Plus size={16} /> {t('mes.spc.new')}</Button> : undefined} />
            ) : (
                <div className="grid grid-cols-[minmax(0,1fr)] gap-6 lg:grid-cols-[17rem_minmax(0,1fr)] lg:items-start">
                    <div className="divide-y overflow-hidden rounded-lg border bg-card">
                        {list.map((c) => (
                            <button key={c.id} type="button" onClick={() => setSelected(c.id)} aria-pressed={c.id === selected}
                                className={cn('block min-h-14 w-full px-4 py-2.5 text-left text-sm focus-visible:-outline-offset-2', c.id === selected ? 'bg-accent shadow-[inset_3px_0_0_hsl(var(--primary))]' : 'hover:bg-accent')}>
                                <span className="block font-medium">{c.name}</span>
                                {c.asset_name && <span className="block truncate text-muted-foreground">{c.asset_name}</span>}
                                {c.alarm_event_id && <State out />}
                            </button>
                        ))}
                    </div>
                    {current && (
                        <CharacteristicView key={current.id} c={current}
                            onEdit={isAdmin() ? () => setEdit(current) : undefined}
                            onDelete={isAdmin() ? async () => {
                                if (await confirmAction({ title: t('mes.spc.delete_confirm', { name: current.name }), destructive: true })) del.mutate(current.id);
                            } : undefined} />
                    )}
                </div>
            )}
            </QueryState>
            <Dialog open={!!edit} onOpenChange={(o) => !o && setEdit(null)}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{edit?.id ? t('mes.spc.edit') : t('mes.spc.new')}</DialogTitle></DialogHeader>
                    {edit && (
                        <div className="space-y-5">
                            <FieldGroup title={t('vx.spc.group_what')}>
                                <Field label={t('mes.spc.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                                <Field label={t('mes.machine')}><MachineSelect value={edit.asset_id ?? ''} onChange={(v) => setEdit({ ...edit, asset_id: v || undefined })} /></Field>
                                <div className="grid grid-cols-3 gap-3 sm:col-span-2 sm:max-w-md">
                                    <Field label={t('vx.spc.min')}><Input type="number" value={edit.lsl ?? ''} onChange={(e) => setEdit({ ...edit, lsl: e.target.value === '' ? undefined : Number(e.target.value) })} /></Field>
                                    <Field label={t('vx.spc.max')}><Input type="number" value={edit.usl ?? ''} onChange={(e) => setEdit({ ...edit, usl: e.target.value === '' ? undefined : Number(e.target.value) })} /></Field>
                                    <Field label={t('mes.spc.unit')}><Input value={edit.unit ?? ''} onChange={(e) => setEdit({ ...edit, unit: e.target.value })} /></Field>
                                </div>
                            </FieldGroup>
                            <FieldGroup title={t('vx.spc.group_how')}>
                                <Field label={t('mes.spc.chart_kind')}>
                                    <NativeSelect value={edit.chart} onChange={(e) => setEdit({ ...edit, chart: e.target.value as ChartKind })}>
                                        {CHARTS.map((c) => <option key={c} value={c}>{t(`mes.spc.chart.${c}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.spc.subgroup_size')}><Input className="w-28" type="number" min={1} max={25} value={edit.subgroup_size ?? 5} onChange={(e) => setEdit({ ...edit, subgroup_size: Number(e.target.value) })} /></Field>
                                <Field label={t('mes.spc.sampling')}>
                                    <NativeSelect value={edit.sampling} onChange={(e) => setEdit({ ...edit, sampling: e.target.value as 'manual' | 'auto' })}>
                                        <option value="manual">{t('mes.spc.sampling_manual')}</option>
                                        <option value="auto">{t('mes.spc.sampling_auto')}</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.spc.interval')}><Input className="w-28" type="number" min={0} value={edit.interval_s ?? 0} onChange={(e) => setEdit({ ...edit, interval_s: Number(e.target.value) })} /></Field>
                                <Field label={t('mes.spc.tag')}><TagSelect value={edit.tag_id ?? ''} onChange={(v) => setEdit({ ...edit, tag_id: v || undefined })} /></Field>
                                <Field label={t('mes.spc.size_tag')}><TagSelect value={edit.size_tag_id ?? ''} onChange={(v) => setEdit({ ...edit, size_tag_id: v || undefined })} /></Field>
                            </FieldGroup>
                            <FieldGroup title={t('vx.spc.group_alarm')} hint={t('mes.spc.tag_hint')}>
                                <Field label={t('mes.spc.rule_set')}>
                                    <NativeSelect value={edit.rule_set ?? 'nelson'} onChange={(e) => setEdit({ ...edit, rule_set: e.target.value as 'nelson' | 'western_electric' })}>
                                        <option value="nelson">Nelson (1–8)</option>
                                        <option value="western_electric">Western Electric</option>
                                    </NativeSelect>
                                </Field>
                                <Field label={t('mes.spc.severity')}>
                                    <NativeSelect value={edit.alarm_severity} onChange={(e) => setEdit({ ...edit, alarm_severity: e.target.value as Characteristic['alarm_severity'] })}>
                                        {['info', 'warning', 'critical'].map((s) => <option key={s} value={s}>{t(`bld.severity.${s}`, { defaultValue: s })}</option>)}
                                    </NativeSelect>
                                </Field>
                                <div className="flex items-center gap-3 sm:col-span-2">
                                    <Switch id="spc-enabled" checked={edit.enabled !== false} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} />
                                    <Label htmlFor="spc-enabled" className="font-normal">{t('vx.spc.enabled')}</Label>
                                </div>
                            </FieldGroup>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!edit?.name || save.isPending} onClick={() => save.mutate()}>{edit?.id ? t('common.save') : t('vx.spc.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

const PANEL = 'overflow-hidden rounded-lg border bg-card';

function State({ out }: { out: boolean }) {
    const { t } = useTranslation();
    return out ? <StatusBadge tone="critical">{t('mes.spc.out_of_control')}</StatusBadge> : <StatusBadge tone="good">{t('vx.spc.in_control')}</StatusBadge>;
}

function CharacteristicView({ c, onEdit, onDelete }: { c: Characteristic; onEdit?: () => void; onDelete?: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['mes-chart', c.id], queryFn: () => mesApi.chart(c.id, { limit: 100 }), refetchInterval: 15_000 });
    const [basing, setBasing] = useState(false);
    const cap = data?.capability;
    const fmt = (v?: number) => fmtNum(v, 2);
    const last = data?.points[data.points.length - 1];
    const lastBroken = data?.points.filter((p) => p.violations.length > 0).slice(-5).reverse() ?? [];
    // The samples' own fields: the last subgroups with their values.
    const sampleFields = useCustomFields('quality_sample');
    const lastSamples = (data?.points ?? []).slice(-10).reverse();
    return (
        <div className="min-w-0 space-y-6">
            <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="space-y-1">
                    <h2 className="flex flex-wrap items-center gap-x-3 text-xl font-semibold">{c.name} {last && <State out={!!c.alarm_event_id || last.violations.length > 0} />}</h2>
                    <p className="text-sm text-muted-foreground"><Tolerance c={c} />. {t(`mes.spc.chart.${c.chart}`)}, {t('vx.spc.per_sample', { count: c.subgroup_size })}. {t(c.sampling === 'auto' ? 'mes.spc.sampling_auto' : 'mes.spc.sampling_manual')}.</p>
                    {c.baseline_from && <p className="text-sm text-muted-foreground">{t('vx.spc.baseline_now', { from: fmtWhen(c.baseline_from), to: fmtWhen(c.baseline_to) })}</p>}
                </div>
                {(onEdit || onDelete) && (
                    <div className="flex gap-2">
                        {onEdit && <Button variant="outline" onClick={onEdit}>{t('common.edit')}</Button>}
                        <MoreActions actions={[
                            onEdit && { id: 'baseline', label: t('vx.spc.set_baseline'), onSelect: () => setBasing(true) },
                            onDelete && { id: 'delete', label: t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, onSelect: onDelete },
                        ]} />
                    </div>
                )}
            </div>
            {data?.trial && (
                <Alert variant="warning" role="status">
                    <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
                        <span className="max-w-3xl">{t('mes.spc.trial_limits')}</span>
                        {onEdit && <Button size="sm" variant="outline" onClick={() => setBasing(true)}>{t('vx.spc.set_baseline')}</Button>}
                    </AlertDescription>
                </Alert>
            )}
            <KpiGrid>
                <Figure label="Cpk" value={fmt(cap?.cpk)} tone={cap?.cpk === undefined || cap.cpk >= 1.33 ? undefined : cap.cpk >= 1 ? 'warn' : 'bad'} help={t('vx.spc.kpi.cpk')} />
                <Figure label="Cp" value={fmt(cap?.cp)} help={t('vx.spc.kpi.cp')} />
                <Figure label="Ppk" value={fmt(cap?.ppk)} help={t('vx.spc.kpi.ppk')} />
                <Figure label="LCL" value={fmt(data?.limits?.lcl)} unit={c.unit} help={t('vx.spc.kpi.ucl')} />
                <Figure label="CL" value={fmt(data?.limits?.cl)} unit={c.unit} help={t('vx.spc.kpi.cl')} />
                <Figure label="UCL" value={fmt(data?.limits?.ucl)} unit={c.unit} help={t('vx.spc.kpi.ucl')} />
            </KpiGrid>
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.spc.chart_failed')} skeleton="cards">
                {data && data.points.length > 0 ? <div className={PANEL}><ControlChart c={c} data={data} /></div>
                    : <EmptyState className="rounded-lg border bg-card" icon={Activity} title={t('vx.spc.no_samples')} description={t(c.sampling === 'auto' ? 'vx.spc.no_samples_auto' : 'vx.spc.no_samples_hint')} />}
            </QueryState>
            <div className={cn('grid gap-6', lastBroken.length > 0 && 'xl:grid-cols-[minmax(0,1fr)_22rem] xl:items-start')}>
                {lastBroken.length > 0 && (
                    <section className="min-w-0 space-y-3">
                        <h3 className="text-base font-semibold">{t('mes.spc.violations')}</h3>
                        <div className={PANEL}>
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('mes.trace.when')}</TableHead><TableHead className="text-right">{t(`mes.spc.point.${c.chart}`)}</TableHead><TableHead>{t('vx.spc.rule_broken')}</TableHead></TableRow></TableHeader>
                                <TableBody>
                                    {lastBroken.map((p) => (
                                        <TableRow key={p.sample_id}>
                                            <TableCell className="whitespace-nowrap">{fmtWhen(p.taken_at)}</TableCell>
                                            <TableCell className="whitespace-nowrap text-right font-medium">{fmt(p.value)} {c.unit}</TableCell>
                                            <TableCell><div>{p.violations.map((r) => <div key={r}>{t(`vx.spc.rules.${r}`, data?.rule_names[String(r)] ?? '')} <span className="whitespace-nowrap text-muted-foreground">({t('mes.spc.rule')} {r})</span></div>)}</div></TableCell>
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    </section>
                )}
                <section className={cn('space-y-3', lastBroken.length === 0 && 'max-w-md')}>
                    <h3 className="text-base font-semibold">{t('mes.spc.add_sample')}</h3>
                    <div className="rounded-lg border bg-card p-4"><SampleForm c={c} onDone={() => qc.invalidateQueries({ queryKey: ['mes-chart', c.id] })} /></div>
                </section>
            </div>
            {sampleFields.defs.length > 0 && lastSamples.length > 0 && (
                <section className="space-y-3">
                    <h3 className="text-base font-semibold">{t('customFields.last_samples')}</h3>
                    <div className={PANEL}>
                        <Table>
                            <TableHeader><TableRow>
                                <TableHead>{t('mes.trace.when')}</TableHead>
                                <TableHead className="text-right">{t(`mes.spc.point.${c.chart}`)}</TableHead>
                                {sampleFields.defs.map((d) => <TableHead key={d.key}>{fieldLabel(d, sampleFields.lang)}</TableHead>)}
                            </TableRow></TableHeader>
                            <TableBody>
                                {lastSamples.map((p) => (
                                    <TableRow key={p.sample_id}>
                                        <TableCell className="whitespace-nowrap">{fmtWhen(p.taken_at)}</TableCell>
                                        <TableCell className="text-right">{fmt(p.value)}</TableCell>
                                        {sampleFields.defs.map((d) => <TableCell key={d.key}><CustomFieldValue def={d} value={p.custom?.[d.key]} lang={sampleFields.lang} /></TableCell>)}
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </section>
            )}
            {basing && <BaselineDialog c={c} onClose={() => setBasing(false)} />}
        </div>
    );
}

/** The period the control limits are computed from. */
function BaselineDialog({ c, onClose }: { c: Characteristic; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [from, setFrom] = useState(() => toLocalInput(new Date(Date.now() - 7 * 86_400_000)));
    const [to, setTo] = useState(() => toLocalInput(new Date()));
    const baseline = useMutation({
        mutationFn: () => mesApi.setBaseline(c.id, fromLocalInput(from) ?? '', fromLocalInput(to) ?? ''),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-chart', c.id] });
            qc.invalidateQueries({ queryKey: ['mes-characteristics'] });
            showApiSuccess(t('mes.spc.baseline_set'));
            onClose();
        },
        onError: (e) => showApiError(e, t('mes.spc.baseline_failed')),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('mes.spc.baseline')}</DialogTitle>
                    <DialogDescription>{t('mes.spc.baseline_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('mes.from')}><Input type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} /></Field>
                    <Field label={t('mes.to')}><Input type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} /></Field>
                    {c.baseline_from && <p className="text-sm text-muted-foreground sm:col-span-2">{t('vx.spc.baseline_now', { from: fmtWhen(c.baseline_from), to: fmtWhen(c.baseline_to) })}</p>}
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={baseline.isPending} onClick={() => baseline.mutate()}>{t('mes.spc.compute_limits')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

export default SPCPage;
