import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, SlidersHorizontal, Wrench } from 'lucide-react';
import { toast } from 'sonner';
import { StatusBadge } from '@/components/ui/status-badge';
import { EmptyState } from '@/components/ui/empty-state';
import { InfoTip, TableStateRow } from '@/components/verticals/kit';
import { MachineSelect, TagSelect } from '@/components/mes/common';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cmmsApi, fddApi, type CmmsPlan } from '@/api/buildings';

import { apiError, lastDays, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { CustomFieldsForm } from '@/components/custom-fields/CustomFieldsForm';
import { CustomFieldValue } from '@/components/custom-fields/CustomFieldValue';
import { CustomFieldsCard } from '@/components/custom-fields/CustomFieldsCard';
import { ActiveCustomFilters, CustomFilterMenu, CustomSortHead } from '@/components/custom-fields/CustomListTools';
import { CustomCsvButtons } from '@/components/custom-fields/CustomCsvButtons';
import { useCustomForm } from '@/components/custom-fields/useCustomForm';
import { useCustomList } from '@/components/custom-fields/useCustomList';

// The asset registry (linked to the machines, the HVAC units and the
// resources), its maintenance plans with where each stands, and its
// reliability: MTBF and MTTR over the last 90 days.

export default function CmmsAssetsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    // The assets' own fields: columns, filters, the new asset's form, each asset's card.
    const custom = useCustomList('cmms_asset', !!selectedOrgId);
    const cf = useCustomForm('cmms_asset', { enabled: !!selectedOrgId && isAdmin });
    const [fieldsOf, setFieldsOf] = useState<{ id: number; name: string } | null>(null);
    const assets = useQuery({ queryKey: ['cmms-assets', selectedOrgId, custom.query], queryFn: () => cmmsApi.assets(custom.query), enabled: !!selectedOrgId });
    const plans = useQuery({ queryKey: ['cmms-plans', selectedOrgId], queryFn: cmmsApi.plans, enabled: !!selectedOrgId });
    const p90 = lastDays(90);
    const kpis = useQuery({ queryKey: ['cmms-kpis-90', selectedOrgId], queryFn: () => cmmsApi.kpis(p90.from, p90.to), enabled: !!selectedOrgId });
    const units = useQuery({ queryKey: ['fdd-equipment', selectedOrgId], queryFn: fddApi.equipment, enabled: !!selectedOrgId && isAdmin, retry: false });
    const [code, setCode] = useState('');
    const [name, setName] = useState('');
    const [machine, setMachine] = useState('');
    const [unit, setUnit] = useState('');
    const [runTag, setRunTag] = useState('');
    const addAsset = useMutation({
        mutationFn: () => cmmsApi.saveAsset({ code, name, machine_id: machine ? Number(machine) : null, equipment_id: unit ? Number(unit) : null,
            run_hours_tag_id: runTag ? Number(runTag) : null, custom: cf.payload() }),
        onSuccess: () => { setCode(''); setName(''); cf.reset(); qc.invalidateQueries({ queryKey: ['cmms-assets'] }); },
        onError: e => { if (!cf.serverErrors(e)) toast.error(apiError(e)); },
    });
    const [plan, setPlan] = useState<Partial<CmmsPlan>>({ kind: 'calendar', interval_days: 30, priority: 'medium', enabled: true, checklist: [] });
    const addPlan = useMutation({
        mutationFn: () => cmmsApi.savePlan(plan),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['cmms-plans'] }),
        onError: e => toast.error(apiError(e)),
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const lang = i18n.language;
    const rel = new Map((kpis.data?.reliability ?? []).map(r => [r.asset_id, r]));
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.cmms.assets_title')}
                icon={Wrench}
                description={t('vx.cmms.assets_help')}
                breadcrumbs={[{ label: t('bld.cmms.title'), to: '/cmms' }, { label: t('bld.cmms.assets_title') }]}
            />
            <Card>
                <CardContent className="pt-4 space-y-3">
                    {custom.defs.length > 0 && (
                        <div className="flex flex-wrap items-center gap-2">
                            <CustomFilterMenu list={custom} />
                            <CustomCsvButtons entity="cmms_asset" query={custom.query} canImport={isAdmin} onImported={() => void assets.refetch()} />
                            <ActiveCustomFilters list={custom} />
                        </div>
                    )}
                    <div className="overflow-x-auto">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.cmms.code')}</TableHead>
                                <TableHead>{t('bld.name')}</TableHead>
                                <TableHead>{t('bld.cmms.criticality')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.run_hours')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.open_wos')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.failures')}</TableHead>
                                <TableHead className="text-right"><span className="inline-flex items-center gap-1">MTBF (h)<InfoTip>{t('vx.downtime.kpi.mtbf')}</InfoTip></span></TableHead>
                                <TableHead className="text-right"><span className="inline-flex items-center gap-1">MTTR (h)<InfoTip>{t('vx.downtime.kpi.mttr')}</InfoTip></span></TableHead>
                                {custom.defs.map(d => <CustomSortHead key={d.key} d={d} list={custom} />)}
                                {custom.defs.length > 0 && <TableHead />}
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(assets.isLoading || assets.error) && <TableStateRow colSpan={8} loading={assets.isLoading} error={assets.error} onRetry={() => void assets.refetch()} />}
                            {assets.data?.length === 0 && <TableRow><TableCell colSpan={8}><EmptyState icon={Wrench} title={t('vx.cmms.no_assets')} description={t('vx.cmms.no_assets_hint')} className="py-6" /></TableCell></TableRow>}
                            {(assets.data ?? []).map(a => {
                                const r = rel.get(a.id);
                                return (
                                    <TableRow key={a.id}>
                                        <TableCell className="font-mono text-xs">{a.code}</TableCell>
                                        <TableCell className="font-medium">{a.name}</TableCell>
                                        <TableCell><StatusBadge tone={a.criticality >= 4 ? 'critical' : a.criticality >= 3 ? 'warning' : 'neutral'}>{t('vx.cmms.criticality', { n: a.criticality })}</StatusBadge></TableCell>
                                        <TableCell className="text-right tabular-nums">{num(a.run_hours, lang, 1)}</TableCell>
                                        <TableCell className="text-right">{a.open_work_orders}</TableCell>
                                        <TableCell className="text-right">{r?.failures ?? 0}</TableCell>
                                        <TableCell className="text-right tabular-nums">{num(r?.mtbf_hours, lang, 0)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{num(r?.mttr_hours, lang, 1)}</TableCell>
                                        {custom.defs.map(d => <TableCell key={d.key}><CustomFieldValue def={d} value={a.custom?.[d.key]} lang={custom.lang} /></TableCell>)}
                                        {custom.defs.length > 0 && (
                                            <TableCell><Button variant="ghost" size="icon" className="size-9" onClick={() => setFieldsOf({ id: a.id, name: a.name })}
                                                aria-label={t('customFields.card_title') + ' — ' + a.name}><SlidersHorizontal className="size-4" /></Button></TableCell>
                                        )}
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                    </div>
                    {isAdmin && (
                        <div className="space-y-2 border-t pt-3"><h3 className="text-sm font-semibold">{t('vx.cmms.add_asset')}</h3>
                        <div className="grid grid-cols-2 md:grid-cols-6 gap-2 items-end text-sm">
                            <div><Label>{t('bld.cmms.code')}</Label><Input value={code} onChange={e => setCode(e.target.value)} /></div>
                            <div className="md:col-span-2"><Label>{t('bld.name')}</Label><Input value={name} onChange={e => setName(e.target.value)} /></div>
                            <div><Label>{t('bld.cmms.machine')}</Label><MachineSelect value={machine ? Number(machine) : ''} onChange={v => setMachine(v === '' ? '' : String(v))} /></div>
                            <div><Label>{t('bld.cmms.hvac_unit')}</Label>
                                <select className="h-9 w-full rounded-md border bg-background px-2" value={unit} onChange={e => setUnit(e.target.value)}>
                                    <option value="">—</option>
                                    {(units.data ?? []).map(u => <option key={u.id} value={u.id}>{u.name}</option>)}
                                </select></div>
                            <div className="flex gap-2">
                                <div className="flex-1"><Label>{t('bld.cmms.run_hours_tag')}</Label><TagSelect value={runTag ? Number(runTag) : ''} onChange={v => setRunTag(v === '' ? '' : String(v))} /></div>
                                <Button onClick={() => { if (cf.validate()) addAsset.mutate(); }} disabled={!code || !name} aria-label={t('vx.cmms.add_asset')}><Plus className="h-4 w-4" /></Button>
                            </div>
                        </div>
                        {cf.has && <CustomFieldsForm {...cf.formProps} idPrefix="asset-cf" />}
                        </div>
                    )}
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.cmms.plans')}</CardTitle>
                    <p className="text-sm text-muted-foreground">{t('vx.cmms.plans_help')}</p></CardHeader>
                <CardContent className="space-y-3">
                    {isAdmin && (
                        <div className="grid grid-cols-2 md:grid-cols-6 gap-2 items-end text-sm">
                            <div>
                                <Label>{t('bld.cmms.asset')}</Label>
                                <select className="w-full rounded-md border bg-background p-2" value={plan.asset_id ?? ''} onChange={e => setPlan({ ...plan, asset_id: Number(e.target.value) })}>
                                    <option value="">—</option>
                                    {(assets.data ?? []).map(a => <option key={a.id} value={a.id}>{a.code}</option>)}
                                </select>
                            </div>
                            <div className="md:col-span-2"><Label>{t('bld.cmms.title_field')}</Label><Input value={plan.title ?? ''} onChange={e => setPlan({ ...plan, title: e.target.value })} /></div>
                            <div>
                                <Label>{t('bld.cmms.plan_kind')}</Label>
                                <select className="w-full rounded-md border bg-background p-2" value={plan.kind} onChange={e => setPlan({ ...plan, kind: e.target.value as CmmsPlan['kind'] })}>
                                    {(['calendar', 'run_hours', 'cycles'] as const).map(k => <option key={k} value={k}>{t(`bld.cmms.kind.${k}`)}</option>)}
                                </select>
                            </div>
                            <div>
                                <Label>{plan.kind === 'calendar' ? t('bld.cmms.every_days') : t('bld.cmms.every_value')}</Label>
                                <Input type="number" value={(plan.kind === 'calendar' ? plan.interval_days : plan.interval_value) ?? ''}
                                    onChange={e => setPlan(plan.kind === 'calendar' ? { ...plan, interval_days: Number(e.target.value) } : { ...plan, interval_value: Number(e.target.value) })} />
                            </div>
                            <Button onClick={() => addPlan.mutate()} disabled={!plan.asset_id || !plan.title} aria-label={t('vx.cmms.add_plan')}><Plus className="h-4 w-4" /></Button>
                        </div>
                    )}
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.cmms.title_field')}</TableHead>
                                <TableHead>{t('bld.cmms.asset')}</TableHead>
                                <TableHead>{t('bld.cmms.plan_kind')}</TableHead>
                                <TableHead>{t('bld.cmms.next')}</TableHead>
                                <TableHead />
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {plans.data?.length === 0 && <TableRow><TableCell colSpan={5} className="py-6 text-center text-sm text-muted-foreground">{t('vx.cmms.no_plans')}</TableCell></TableRow>}
                            {(plans.data ?? []).map(p => (
                                <TableRow key={p.id}>
                                    <TableCell>{p.title}</TableCell>
                                    <TableCell>{p.asset}</TableCell>
                                    <TableCell>{t(`bld.cmms.kind.${p.kind}`)}</TableCell>
                                    <TableCell className="tabular-nums">
                                        {p.kind === 'calendar' ? (p.due_at ? new Date(p.due_at).toLocaleDateString(lang) : '—') : t('bld.cmms.remaining', { n: num(p.remaining, lang, 1) })}
                                    </TableCell>
                                    <TableCell>{p.due ? <StatusBadge tone="critical">{t('bld.cmms.due')}</StatusBadge> : <StatusBadge tone="good">{t('vx.cmms.on_time')}</StatusBadge>}{p.open_work_order && <StatusBadge tone="info" className="ml-1">#{p.open_work_order}</StatusBadge>}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            <Dialog open={!!fieldsOf} onOpenChange={o => { if (!o) setFieldsOf(null); }}>
                <DialogContent className="max-h-[90vh] max-w-2xl overflow-y-auto">
                    <DialogHeader><DialogTitle>{fieldsOf?.name}</DialogTitle></DialogHeader>
                    {fieldsOf && <CustomFieldsCard entity="cmms_asset" id={fieldsOf.id} onSaved={() => qc.invalidateQueries({ queryKey: ['cmms-assets'] })} />}
                </DialogContent>
            </Dialog>
        </div>
    );
}
