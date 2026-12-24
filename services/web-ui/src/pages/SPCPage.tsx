import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import { Activity, Plus, Pencil, Trash2 } from '@/components/icons';

import { mesApi, type Characteristic, type ChartKind } from '@/api/mes';
import { useAuthStore } from '@/stores/useAuthStore';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { controlChartOptions } from '@/lib/mes';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { StatusBadge } from '@/components/ui/status-badge';
import { QueryState } from '@/components/ui/page-state';
import { useChartTheme } from '@/hooks/useChartTheme';
import { Switch } from '@/components/ui/switch';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { confirmAction } from '@/lib/confirm';
import { Field, Figure, MachineSelect, TagSelect } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { fmtTime, fromLocalInput, toLocalInput } from '@/lib/mesFormat';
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
    const current = list.find((c) => c.id === selected) ?? null;
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('mes.spc.title')}
                icon={Activity}
                description={t('mes.spc.subtitle')}
                actions={<>
                {isAdmin() && <Button className="gap-2" onClick={() => setEdit({ chart: 'xbar_r', subgroup_size: 5, sampling: 'manual', enabled: true, decimals: 3, alarm_severity: 'warning', rule_set: 'nelson', interval_s: 0 })}><Plus size={16} /> {t('mes.spc.new')}</Button>}
                </>}
            />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.spc.load_failed')} skeleton="cards">
            {list.length === 0 ? <EmptyState icon={Activity} title={t('mes.spc.empty')} description={t('mes.spc.empty_hint')} /> : (
                <div className="grid gap-6 lg:grid-cols-[260px_1fr]">
                    <div className="space-y-1">
                        {list.map((c) => (
                            <button key={c.id} type="button" onClick={() => setSelected(c.id)}
                                aria-pressed={c.id === selected} className={`min-h-11 w-full rounded-md border px-3 py-2 text-left text-sm ${c.id === selected ? 'border-primary bg-primary/5' : 'hover:bg-muted/50'}`}>
                                <div className="flex items-center justify-between gap-2">
                                    <span className="font-medium">{c.name}</span>
                                    {c.alarm_event_id ? <StatusBadge tone="critical" pulse>{t('mes.spc.out_of_control')}</StatusBadge> : <StatusBadge tone="good">{t('vx.spc.in_control')}</StatusBadge>}
                                </div>
                                <div className="text-xs text-muted-foreground">{t(`mes.spc.chart.${c.chart}`)} · {c.asset_name || '—'} · {t(`mes.spc.sampling_${c.sampling}`)}</div>
                            </button>
                        ))}
                    </div>
                    {current && (
                        <CharacteristicView c={current}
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
                        <div className="grid gap-3 sm:grid-cols-2">
                            <Field label={t('mes.spc.name')}><Input value={edit.name ?? ''} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></Field>
                            <Field label={t('mes.machine')}><MachineSelect value={edit.asset_id ?? ''} onChange={(v) => setEdit({ ...edit, asset_id: v || undefined })} /></Field>
                            <Field label={t('mes.spc.chart_kind')}>
                                <NativeSelect className="w-full" value={edit.chart} onChange={(e) => setEdit({ ...edit, chart: e.target.value as ChartKind })}>
                                    {CHARTS.map((c) => <option key={c} value={c}>{t(`mes.spc.chart.${c}`)}</option>)}
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.spc.subgroup_size')}><Input type="number" min={1} max={25} value={edit.subgroup_size ?? 5} onChange={(e) => setEdit({ ...edit, subgroup_size: Number(e.target.value) })} /></Field>
                            <Field label={t('mes.spc.sampling')}>
                                <NativeSelect className="w-full" value={edit.sampling} onChange={(e) => setEdit({ ...edit, sampling: e.target.value as 'manual' | 'auto' })}>
                                    <option value="manual">{t('mes.spc.sampling_manual')}</option>
                                    <option value="auto">{t('mes.spc.sampling_auto')}</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.spc.interval')}><Input type="number" min={0} value={edit.interval_s ?? 0} onChange={(e) => setEdit({ ...edit, interval_s: Number(e.target.value) })} /></Field>
                            <Field label={t('mes.spc.tag')}><TagSelect value={edit.tag_id ?? ''} onChange={(v) => setEdit({ ...edit, tag_id: v || undefined })} /></Field>
                            <Field label={t('mes.spc.size_tag')}><TagSelect value={edit.size_tag_id ?? ''} onChange={(v) => setEdit({ ...edit, size_tag_id: v || undefined })} /></Field>
                            <Field label="LSL"><Input type="number" value={edit.lsl ?? ''} onChange={(e) => setEdit({ ...edit, lsl: e.target.value === '' ? undefined : Number(e.target.value) })} /></Field>
                            <Field label="USL"><Input type="number" value={edit.usl ?? ''} onChange={(e) => setEdit({ ...edit, usl: e.target.value === '' ? undefined : Number(e.target.value) })} /></Field>
                            <Field label={t('mes.spc.unit')}><Input value={edit.unit ?? ''} onChange={(e) => setEdit({ ...edit, unit: e.target.value })} /></Field>
                            <Field label={t('mes.spc.rule_set')}>
                                <NativeSelect className="w-full" value={edit.rule_set ?? 'nelson'} onChange={(e) => setEdit({ ...edit, rule_set: e.target.value as 'nelson' | 'western_electric' })}>
                                    <option value="nelson">Nelson (1–8)</option>
                                    <option value="western_electric">Western Electric</option>
                                </NativeSelect>
                            </Field>
                            <Field label={t('mes.spc.severity')}>
                                <NativeSelect className="w-full" value={edit.alarm_severity} onChange={(e) => setEdit({ ...edit, alarm_severity: e.target.value as Characteristic['alarm_severity'] })}>
                                    {['info', 'warning', 'critical'].map((s) => <option key={s} value={s}>{t(`bld.severity.${s}`, { defaultValue: s })}</option>)}
                                </NativeSelect>
                            </Field>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={edit.enabled !== false} onCheckedChange={(v) => setEdit({ ...edit, enabled: v })} /> {t('mes.active')}</label>
                            <p className="text-xs text-muted-foreground sm:col-span-2">{t('mes.spc.tag_hint')}</p>
                        </div>
                    )}
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                        <Button disabled={!edit?.name || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
};

function CharacteristicView({ c, onEdit, onDelete }: { c: Characteristic; onEdit?: () => void; onDelete?: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data } = useQuery({ queryKey: ['mes-chart', c.id], queryFn: () => mesApi.chart(c.id, { limit: 100 }), refetchInterval: 15_000 });
    const [baseFrom, setBaseFrom] = useState(() => toLocalInput(new Date(Date.now() - 7 * 86_400_000)));
    const [baseTo, setBaseTo] = useState(() => toLocalInput(new Date()));
    const baseline = useMutation({
        mutationFn: () => mesApi.setBaseline(c.id, fromLocalInput(baseFrom) ?? '', fromLocalInput(baseTo) ?? ''),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['mes-chart', c.id] });
            qc.invalidateQueries({ queryKey: ['mes-characteristics'] });
            showApiSuccess(t('mes.spc.baseline_set'));
        },
        onError: (e) => showApiError(e, t('mes.spc.baseline_failed')),
    });
    const ct = useChartTheme();
    const opts = useMemo(() => data ? controlChartOptions(data, {
        ucl: 'UCL', cl: 'CL', lcl: 'LCL', value: t(`mes.spc.point.${c.chart}`), dispersion: t(`mes.spc.disp.${c.chart}`),
    }, ct) : null, [data, c.chart, t, ct]);
    const cap = data?.capability;
    const fmt = (v?: number) => (v === undefined ? '—' : v.toFixed(2));
    const lastBroken = data?.points.filter((p) => p.violations.length > 0).slice(-5).reverse() ?? [];
    // The samples' own fields: the last subgroups with their values.
    const sampleFields = useCustomFields('quality_sample');
    const lastSamples = (data?.points ?? []).slice(-10).reverse();
    return (
        <div className="space-y-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                    <h2 className="text-lg font-semibold">{c.name}</h2>
                    <p className="text-sm text-muted-foreground">{t(`mes.spc.chart.${c.chart}`)} · n={c.subgroup_size} · LSL {c.lsl ?? '—'} · USL {c.usl ?? '—'} {c.unit}</p>
                </div>
                <div className="flex gap-1">
                    {onEdit && <Button size="icon" variant="ghost" onClick={onEdit} aria-label={t('common.edit')}><Pencil size={16} /></Button>}
                    {onDelete && <Button size="icon" variant="ghost" onClick={onDelete} aria-label={t('common.delete')}><Trash2 size={16} /></Button>}
                </div>
            </div>
            {data?.trial && <p className="rounded-md bg-status-warning/10 p-2 text-sm text-status-warning">{t('mes.spc.trial_limits')}</p>}
            <div className="grid grid-cols-2 gap-3 md:grid-cols-6">
                <Figure label="CL" value={fmt(data?.limits?.cl)} unit={c.unit} help={t('vx.spc.kpi.cl')} />
                <Figure label="UCL" value={fmt(data?.limits?.ucl)} unit={c.unit} help={t('vx.spc.kpi.ucl')} />
                <Figure label="LCL" value={fmt(data?.limits?.lcl)} unit={c.unit} help={t('vx.spc.kpi.ucl')} />
                <Figure label="Cp" value={fmt(cap?.cp)} help={t('vx.spc.kpi.cp')} />
                <Figure label="Cpk" value={fmt(cap?.cpk)} tone={cap?.cpk === undefined ? undefined : cap.cpk >= 1.33 ? 'good' : cap.cpk >= 1 ? 'warn' : 'bad'} help={t('vx.spc.kpi.cpk')} />
                <Figure label="Ppk" value={fmt(cap?.ppk)} help={t('vx.spc.kpi.ppk')} />
            </div>
            {opts && <ReactECharts style={{ height: 300 }} option={opts.main} notMerge />}
            {opts?.disp && <ReactECharts style={{ height: 160 }} option={opts.disp} notMerge />}
            {lastBroken.length > 0 && (
                <div className="space-y-1 text-sm">
                    <h3 className="font-semibold">{t('mes.spc.violations')}</h3>
                    {lastBroken.map((p) => (
                        <div key={p.sample_id}>{fmtTime(p.taken_at)}: {p.violations.map((r) => `${t('mes.spc.rule')} ${r} — ${data?.rule_names[String(r)] ?? ''}`).join('; ')}</div>
                    ))}
                </div>
            )}
            {sampleFields.defs.length > 0 && lastSamples.length > 0 && (
                <div className="space-y-1">
                    <h3 className="text-sm font-semibold">{t('customFields.last_samples')}</h3>
                    <div className="overflow-x-auto rounded-md border">
                        <table className="w-full text-sm">
                            <thead><tr className="border-b text-left text-xs text-muted-foreground">
                                <th className="px-3 py-2 font-medium">{t('mes.trace.when')}</th>
                                <th className="px-3 py-2 text-right font-medium">{t(`mes.spc.point.${c.chart}`)}</th>
                                {sampleFields.defs.map((d) => <th key={d.key} className="px-3 py-2 font-medium">{fieldLabel(d, sampleFields.lang)}</th>)}
                            </tr></thead>
                            <tbody>
                                {lastSamples.map((p) => (
                                    <tr key={p.sample_id} className="border-b last:border-0">
                                        <td className="whitespace-nowrap px-3 py-2 text-xs">{fmtTime(p.taken_at)}</td>
                                        <td className="px-3 py-2 text-right tabular-nums">{fmt(p.value)}</td>
                                        {sampleFields.defs.map((d) => <td key={d.key} className="px-3 py-2"><CustomFieldValue def={d} value={p.custom?.[d.key]} lang={sampleFields.lang} /></td>)}
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                </div>
            )}
            <div className="grid gap-4 lg:grid-cols-2">
                <div className="space-y-2 rounded-md border p-3">
                    <h3 className="font-semibold">{t('mes.spc.add_sample')}</h3>
                    <SampleForm c={c} onDone={() => qc.invalidateQueries({ queryKey: ['mes-chart', c.id] })} />
                </div>
                <div className="space-y-2 rounded-md border p-3">
                    <h3 className="font-semibold">{t('mes.spc.baseline')}</h3>
                    <p className="text-xs text-muted-foreground">{t('mes.spc.baseline_hint')}</p>
                    <div className="grid gap-2 sm:grid-cols-2">
                        <Field label={t('mes.from')}><Input type="datetime-local" value={baseFrom} onChange={(e) => setBaseFrom(e.target.value)} /></Field>
                        <Field label={t('mes.to')}><Input type="datetime-local" value={baseTo} onChange={(e) => setBaseTo(e.target.value)} /></Field>
                    </div>
                    <Button variant="outline" disabled={!onEdit || baseline.isPending} onClick={() => baseline.mutate()}>{t('mes.spc.compute_limits')}</Button>
                    {c.baseline_from && <p className="text-xs text-muted-foreground">{t('mes.spc.current_baseline')}: {fmtTime(c.baseline_from)} → {fmtTime(c.baseline_to)}</p>}
                </div>
            </div>
        </div>
    );
}

export default SPCPage;
