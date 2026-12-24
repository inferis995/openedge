import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Activity, CheckCircle2, ClipboardPlus, Settings2, Thermometer } from '@/components/icons';
import { toast } from 'sonner';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { fddApi, type FddFault } from '@/api/buildings';
import { SeverityBadge, Tile } from '@/components/buildings/common';
import { activeCost, apiError, duration, money, num, sortFaults } from '@/lib/buildings';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { useOrgModules } from '@/hooks/useOrgModules';
import { PageHeader } from '@/components/ui/page-header';

// Diagnostica HVAC: the faults the rules (and the learning detector) found,
// the active ones by hourly energy cost; one click opens a work order.

function FaultDialog({ fault, onClose, cmmsOn }: { fault: FddFault; onClose: () => void; cmmsOn: boolean }) {
    const { t, i18n } = useTranslation();
    const en = i18n.language.startsWith('en');
    const qc = useQueryClient();
    const wo = useMutation({
        mutationFn: () => fddApi.workOrder(fault.id),
        onSuccess: w => {
            toast.success(t('bld.fdd.wo_created', { number: w.number }));
            qc.invalidateQueries({ queryKey: ['fdd-faults'] });
            onClose();
        },
        onError: e => toast.error(apiError(e)),
    });
    const tags = fault.evidence.tags.map(x => x.tag_id).join(',');
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader>
                    <DialogTitle className="flex items-center gap-2">
                        {en ? fault.name_en : fault.name_it} <SeverityBadge severity={fault.severity} />
                    </DialogTitle>
                </DialogHeader>
                <div className="space-y-3 text-sm">
                    <p className="text-muted-foreground">{fault.equipment} · {en ? fault.description_en : fault.description_it}</p>
                    <div className="grid grid-cols-2 md:grid-cols-4 gap-2">
                        <Tile label={t('bld.fdd.cost_hour')} value={money(fault.cost_per_hour, i18n.language, fault.currency)} unit="/h" />
                        <Tile label={t('bld.fdd.cost_so_far')} value={money(fault.cost_so_far, i18n.language, fault.currency)} />
                        <Tile label={t('bld.fdd.waste')} value={num(fault.waste_kw, i18n.language, 1)} unit="kW" />
                        <Tile label={t('bld.fdd.since')} value={duration(fault.hours_active)} />
                    </div>
                    <p className="text-xs text-muted-foreground">
                        {t(`bld.fdd.price_${fault.price_source === 'energy' ? 'energy' : 'configured'}`, { price: num(fault.price_eur_kwh, i18n.language, 4) })}
                        {fault.confidence !== undefined && <> · {t('bld.fdd.confidence', { pct: Math.round(fault.confidence * 100) })}</>}
                    </p>
                    <div>
                        <div className="font-medium">{t('bld.fdd.action')}</div>
                        <p>{en ? fault.action_en : fault.action_it}</p>
                    </div>
                    <div>
                        <div className="font-medium">{t('bld.fdd.evidence')}</div>
                        <ul className="list-disc pl-5">
                            {fault.evidence.tags.map(x => <li key={x.tag_id}><span className="text-muted-foreground">{x.role}:</span> {x.alias} {x.unit && `(${x.unit})`}</li>)}
                        </ul>
                        {fault.evidence.condition && <code className="block mt-1 text-xs break-all bg-muted rounded p-2">{fault.evidence.condition}</code>}
                        {fault.evidence.finding && (
                            <p className="text-xs mt-1">{t('bld.fdd.finding', {
                                actual: num(fault.evidence.finding.actual, i18n.language, 2),
                                expected: num(fault.evidence.finding.expected, i18n.language, 2), z: num(fault.evidence.finding.z, i18n.language, 1),
                            })}</p>
                        )}
                        <Link className="text-xs underline" to={`/trend?tags=${tags}&from=${encodeURIComponent(fault.evidence.from)}`}>{t('bld.fdd.open_trend')}</Link>
                    </div>
                    <div className="flex justify-end gap-2">
                        {fault.work_order_id
                            ? <Button asChild variant="outline"><Link to={`/cmms?wo=${fault.work_order_id}`}>{t('bld.fdd.open_wo')}</Link></Button>
                            : cmmsOn && <Button onClick={() => wo.mutate()} disabled={wo.isPending}><ClipboardPlus className="size-4 mr-1" />{t('bld.fdd.create_wo')}</Button>}
                    </div>
                </div>
            </DialogContent>
        </Dialog>
    );
}

export default function FddPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const mods = useOrgModules(selectedOrgId);
    const [all, setAll] = useState(false);
    const [open, setOpen] = useState<FddFault | null>(null);
    const faults = useQuery({
        queryKey: ['fdd-faults', selectedOrgId, all],
        queryFn: () => fddApi.faults(all ? undefined : 'active'),
        enabled: !!selectedOrgId,
        refetchInterval: 15_000,
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const list = sortFaults(faults.data?.faults ?? []);
    const en = i18n.language.startsWith('en');
    const active = list.filter(f => f.status === 'active');
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.fdd.title')}
                icon={Thermometer}
                description={t('vx.fdd.help')}
                actions={<Button asChild variant="outline" size="sm" className="gap-1"><Link to="/fdd/equipment"><Settings2 className="size-4" />{t('vx.fdd.units_link')}</Link></Button>}
            />
            <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
                <Tile label={t('bld.fdd.active')} value={String(active.length)} tone={active.length ? 'bad' : 'good'} period={t('vx.now')} />
                <Tile label={t('bld.fdd.active_cost')} value={money(activeCost(list), i18n.language)} unit="/h" period={t('vx.now')} help={t('vx.fdd.kpi.cost')} />
                <Tile label={t('bld.fdd.daily_cost')} value={money(activeCost(list) * 24, i18n.language)} unit={t('bld.fdd.per_day')} help={t('vx.fdd.kpi.daily')} />
                <Tile label={t('bld.fdd.learned')} value={String(active.filter(f => f.source === 'learned').length)} help={t('vx.fdd.kpi.learned')} />
            </div>
            <Card>
                <CardHeader className="pb-2 flex flex-row items-center gap-3">
                    <CardTitle className="text-base flex items-center gap-2"><Activity className="size-4" />{t('bld.fdd.faults_by_cost')}</CardTitle>
                    <label className="ml-auto flex min-h-9 items-center gap-2 text-sm"><Switch checked={all} onCheckedChange={setAll} />{t('bld.fdd.show_cleared')}</label>
                </CardHeader>
                <CardContent>
                    {faults.isLoading ? <PageSkeleton variant="table" rows={3} /> : faults.error ? <ErrorState error={faults.error} onRetry={() => void faults.refetch()} /> : list.length === 0 ? (
                        <EmptyState icon={CheckCircle2} title={t('bld.fdd.none')} description={t('vx.fdd.none_hint')}
                            action={<Button asChild variant="outline" size="sm"><Link to="/fdd/equipment">{t('vx.fdd.units_link')}</Link></Button>} />
                    ) : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('bld.fdd.unit')}</TableHead>
                                    <TableHead>{t('bld.fdd.fault')}</TableHead>
                                    <TableHead>{t('bld.fdd.severity')}</TableHead>
                                    <TableHead>{t('bld.fdd.started')}</TableHead>
                                    <TableHead className="text-right">{t('bld.fdd.cost_hour')}</TableHead>
                                    <TableHead className="text-right">{t('bld.fdd.cost_so_far')}</TableHead>
                                    <TableHead>{t('bld.fdd.work_order')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.map(f => (
                                    <TableRow key={f.id} className="cursor-pointer" onClick={() => setOpen(f)}>
                                        <TableCell className="font-medium">{f.equipment}</TableCell>
                                        <TableCell>
                                            {en ? f.name_en : f.name_it}
                                            {f.source === 'learned' && <StatusBadge tone="info" className="ml-2">{t('bld.fdd.learned_badge')}</StatusBadge>}
                                            {f.status === 'cleared' && <StatusBadge tone="neutral" className="ml-2">{t('bld.fdd.cleared')}</StatusBadge>}
                                        </TableCell>
                                        <TableCell><SeverityBadge severity={f.severity} /></TableCell>
                                        <TableCell className="tabular-nums">{new Date(f.started_at).toLocaleString(i18n.language)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{money(f.cost_per_hour, i18n.language, f.currency)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{money(f.cost_so_far, i18n.language, f.currency)}</TableCell>
                                        <TableCell>{f.work_order_id ? <Link className="underline-offset-2 hover:underline" to={`/cmms?wo=${f.work_order_id}`} onClick={(e) => e.stopPropagation()}>#{f.work_order_id}</Link> : '—'}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    )}
                </CardContent>
            </Card>
            {open && <FaultDialog fault={open} onClose={() => setOpen(null)} cmmsOn={!mods || mods.has('cmms')} />}
        </div>
    );
}
