import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cmmsApi, type CmmsPlan } from '@/api/buildings';

import { apiError, lastDays, num } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// The asset registry (linked to the machines, the HVAC units and the
// gates), its maintenance plans with where each stands, and its
// reliability: MTBF and MTTR over the last 90 days.

export default function CmmsAssetsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const assets = useQuery({ queryKey: ['cmms-assets', selectedOrgId], queryFn: cmmsApi.assets, enabled: !!selectedOrgId });
    const plans = useQuery({ queryKey: ['cmms-plans', selectedOrgId], queryFn: cmmsApi.plans, enabled: !!selectedOrgId });
    const p90 = lastDays(90);
    const kpis = useQuery({ queryKey: ['cmms-kpis-90', selectedOrgId], queryFn: () => cmmsApi.kpis(p90.from, p90.to), enabled: !!selectedOrgId });
    const [code, setCode] = useState('');
    const [name, setName] = useState('');
    const [machine, setMachine] = useState('');
    const [unit, setUnit] = useState('');
    const [runTag, setRunTag] = useState('');
    const addAsset = useMutation({
        mutationFn: () => cmmsApi.saveAsset({ code, name, machine_id: machine ? Number(machine) : null, equipment_id: unit ? Number(unit) : null,
            run_hours_tag_id: runTag ? Number(runTag) : null }),
        onSuccess: () => { setCode(''); setName(''); qc.invalidateQueries({ queryKey: ['cmms-assets'] }); },
        onError: e => toast.error(apiError(e)),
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
            />
            <Card>
                <CardContent className="pt-4 space-y-3">
                    {isAdmin && (
                        <div className="grid grid-cols-2 md:grid-cols-6 gap-2 items-end text-sm">
                            <div><Label>{t('bld.cmms.code')}</Label><Input value={code} onChange={e => setCode(e.target.value)} /></div>
                            <div className="md:col-span-2"><Label>{t('bld.name')}</Label><Input value={name} onChange={e => setName(e.target.value)} /></div>
                            <div><Label>{t('bld.cmms.machine')}</Label><Input value={machine} onChange={e => setMachine(e.target.value)} placeholder="id" /></div>
                            <div><Label>{t('bld.cmms.hvac_unit')}</Label><Input value={unit} onChange={e => setUnit(e.target.value)} placeholder="id" /></div>
                            <div className="flex gap-2">
                                <div className="flex-1"><Label>{t('bld.cmms.run_hours_tag')}</Label><Input value={runTag} onChange={e => setRunTag(e.target.value)} placeholder="tag" /></div>
                                <Button onClick={() => addAsset.mutate()} disabled={!code || !name}><Plus className="h-4 w-4" /></Button>
                            </div>
                        </div>
                    )}
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.cmms.code')}</TableHead>
                                <TableHead>{t('bld.name')}</TableHead>
                                <TableHead>{t('bld.cmms.criticality')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.run_hours')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.open_wos')}</TableHead>
                                <TableHead className="text-right">{t('bld.cmms.failures')}</TableHead>
                                <TableHead className="text-right">MTBF h</TableHead>
                                <TableHead className="text-right">MTTR h</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(assets.data ?? []).map(a => {
                                const r = rel.get(a.id);
                                return (
                                    <TableRow key={a.id}>
                                        <TableCell className="font-mono text-xs">{a.code}</TableCell>
                                        <TableCell>{a.name}</TableCell>
                                        <TableCell>{a.criticality}</TableCell>
                                        <TableCell className="text-right tabular-nums">{num(a.run_hours, lang, 1)}</TableCell>
                                        <TableCell className="text-right">{a.open_work_orders}</TableCell>
                                        <TableCell className="text-right">{r?.failures ?? 0}</TableCell>
                                        <TableCell className="text-right tabular-nums">{num(r?.mtbf_hours, lang, 0)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{num(r?.mttr_hours, lang, 1)}</TableCell>
                                    </TableRow>
                                );
                            })}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('bld.cmms.plans')}</CardTitle></CardHeader>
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
                            <Button onClick={() => addPlan.mutate()} disabled={!plan.asset_id || !plan.title}><Plus className="h-4 w-4" /></Button>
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
                            {(plans.data ?? []).map(p => (
                                <TableRow key={p.id}>
                                    <TableCell>{p.title}</TableCell>
                                    <TableCell>{p.asset}</TableCell>
                                    <TableCell>{t(`bld.cmms.kind.${p.kind}`)}</TableCell>
                                    <TableCell className="tabular-nums">
                                        {p.kind === 'calendar' ? (p.due_at ? new Date(p.due_at).toLocaleDateString(lang) : '—') : t('bld.cmms.remaining', { n: num(p.remaining, lang, 1) })}
                                    </TableCell>
                                    <TableCell>{p.due && <Badge variant="destructive">{t('bld.cmms.due')}</Badge>}{p.open_work_order && <Badge variant="outline" className="ml-1">#{p.open_work_order}</Badge>}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
        </div>
    );
}
