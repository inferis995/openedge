import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Sun, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type Plant } from '@/api/utility';
import { coverageText, isPartial } from '@/lib/coverage';
import { errorMessage, prVerdict } from '@/lib/waterForm';
import { confirmAction } from '@/lib/confirm';
import { PageHeader } from '@/components/ui/page-header';
import { TagSelect } from '@/components/mes/common';
import { KpiTile } from '@/components/verticals/kit';

const TONE = { good: 'text-status-good', fair: 'text-status-warning', poor: 'text-status-critical', none: '' };
const KPI_TONE = { good: 'good', fair: 'warning', poor: 'critical', none: undefined } as const;
const DAYS: Record<string, number> = { '1d': 1, '7d': 7, '30d': 30 };

function PlantCard({ p, isAdmin }: { p: Plant; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [period, setPeriod] = useState('7d');
    const range = useMemo(() => {
        const to = new Date();
        return { from: new Date(to.getTime() - DAYS[period] * 24 * 3600_000).toISOString(), to: to.toISOString() };
    }, [period]);
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const perf = useQuery({ queryKey: ['pv-perf', p.id, range.from], queryFn: () => utilityApi.performance(p.id, range.from, range.to, tz) });
    const remove = useMutation({
        mutationFn: () => utilityApi.deletePlant(p.id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['pv-plants'] }),
        onError: e => toast.error(errorMessage(e)),
    });
    const n = (v: number | null | undefined, dec = 1) => (v === null || v === undefined ? '—' : v.toLocaleString(i18n.language, { maximumFractionDigits: dec }));
    const total = perf.data?.performance;
    const pr = prVerdict(total?.performance_ratio, i18n.language);
    const periodLabel = t(`utility.pv.period.${period}`);
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="flex flex-wrap items-center gap-2 text-base">
                    {p.name}
                    <span className="text-xs font-normal text-muted-foreground">{n(p.peak_power_kwp, 2)} kWp</span>
                    <span className="ml-auto flex items-center gap-2">
                        <Select value={period} onValueChange={setPeriod}>
                            <SelectTrigger className="w-32" aria-label={t('vx.period')}><SelectValue /></SelectTrigger>
                            <SelectContent>{Object.keys(DAYS).map(k => <SelectItem key={k} value={k}>{t(`utility.pv.period.${k}`)}</SelectItem>)}</SelectContent>
                        </Select>
                        {isAdmin && (
                            <Button size="sm" variant="ghost" aria-label={t('utility.delete')} onClick={async () => {
                                if (await confirmAction({ title: t('vx.pv.delete_confirm', { name: p.name }), destructive: true })) remove.mutate();
                            }}><Trash2 className="size-4" /></Button>
                        )}
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
                <QueryState isLoading={perf.isLoading} error={perf.error} onRetry={() => void perf.refetch()} skeleton="cards">
                    <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
                        <KpiTile label={t('utility.pv.pr')} value={pr.pct} unit={pr.tone !== 'none' ? '%' : undefined} tone={KPI_TONE[pr.tone]} period={periodLabel} help={t('vx.pv.kpi.pr')} />
                        <KpiTile label={t('utility.pv.energy')} value={n(total?.energy_kwh)} unit="kWh" period={periodLabel} help={t('vx.pv.kpi.energy')} />
                        <KpiTile label={t('utility.pv.yield')} value={n(total?.specific_yield_kwh_kwp, 2)} unit="kWh/kWp" period={periodLabel} help={t('vx.pv.kpi.yield')} />
                        <KpiTile label={t('utility.pv.irradiation')} value={n(total?.irradiation_kwh_m2, 2)} unit="kWh/m²" period={periodLabel} help={t('vx.pv.kpi.irradiation')} />
                        <KpiTile label={t('utility.pv.availability')} value={n(total?.availability_pct)} unit="%" period={periodLabel} help={t('vx.pv.kpi.availability')} />
                    </div>
                    {isPartial(total?.coverage) && total.coverage > 0 && (
                        <p className="mt-2 text-sm text-status-warning">{t('vx.pv.partial', { value: coverageText(total.coverage, i18n.language) })}</p>
                    )}
                    <div className="overflow-x-auto">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('utility.pv.day')}</TableHead>
                                    <TableHead className="text-right">{t('utility.pv.energy')} (kWh)</TableHead>
                                    <TableHead className="text-right">{t('utility.pv.irradiation')} (kWh/m²)</TableHead>
                                    <TableHead className="text-right">{t('utility.pv.yield')} (kWh/kWp)</TableHead>
                                    <TableHead className="text-right">PR (%)</TableHead>
                                    <TableHead className="text-right">{t('utility.pv.availability')} (%)</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {(perf.data?.days ?? []).length === 0 && (
                                    <TableRow><TableCell colSpan={6} className="py-6 text-center text-sm text-muted-foreground">{t('vx.pv.no_days')}</TableCell></TableRow>
                                )}
                                {(perf.data?.days ?? []).map(d => (
                                    <TableRow key={d.day}>
                                        <TableCell>{d.day}</TableCell>
                                        <TableCell className="text-right tabular-nums">{n(d.energy_kwh)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{n(d.irradiation_kwh_m2, 2)}</TableCell>
                                        <TableCell className="text-right tabular-nums">{n(d.specific_yield_kwh_kwp, 2)}</TableCell>
                                        <TableCell className={cn('text-right font-medium tabular-nums', TONE[prVerdict(d.performance_ratio).tone])}>{prVerdict(d.performance_ratio, i18n.language).pct}</TableCell>
                                        <TableCell className="text-right tabular-nums">{n(d.availability_pct)}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                </QueryState>
            </CardContent>
        </Card>
    );
}

/** PV plants: Performance Ratio, yields and availability; adding a plant last. */
export default function PvPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [open, setOpen] = useState(false);
    const [form, setForm] = useState<{ name: string; kwp: string; energy: number | ''; unit: string; power: number | ''; irradiance: number | '' }>(
        { name: '', kwp: '', energy: '', unit: 'kWh', power: '', irradiance: '' });
    const plants = useQuery({ queryKey: ['pv-plants', selectedOrgId], queryFn: utilityApi.plants, enabled: !!selectedOrgId });
    const create = useMutation({
        mutationFn: () => utilityApi.createPlant({
            name: form.name, peak_power_kwp: Number(form.kwp), energy_tag_id: form.energy || null,
            energy_unit: form.unit, power_tag_id: form.power || null, irradiance_tag_id: form.irradiance || null,
        }),
        onSuccess: () => {
            setForm({ name: '', kwp: '', energy: '', unit: 'kWh', power: '', irradiance: '' });
            setOpen(false);
            qc.invalidateQueries({ queryKey: ['pv-plants'] });
            toast.success(t('utility.pv.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    if (!selectedOrgId) {
        return <div className="p-6 text-sm text-muted-foreground">{t('utility.select_org')}</div>;
    }
    const list = plants.data ?? [];
    const newButton = isAdmin ? <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('utility.pv.new')}</Button> : undefined;
    return (
        <div className="space-y-6">
            <PageHeader title={t('utility.pv.title')} icon={Sun} description={t('utility.pv.subtitle')} actions={newButton} />
            <QueryState isLoading={plants.isLoading} error={plants.error} onRetry={() => void plants.refetch()} skeleton="cards">
                {list.length === 0 ? (
                    <EmptyState icon={Sun} title={t('vx.pv.empty')} description={t('vx.pv.empty_hint')} action={newButton} />
                ) : list.map(p => <PlantCard key={p.id} p={p} isAdmin={isAdmin} />)}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('utility.pv.new')}</DialogTitle></DialogHeader>
                    <div className="grid gap-3 sm:grid-cols-2">
                        <div className="grid gap-1 sm:col-span-2"><Label htmlFor="pv-name">{t('utility.pv.name')}</Label><Input id="pv-name" value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} /></div>
                        <div className="grid gap-1"><Label htmlFor="pv-kwp">{t('vx.pv.kwp')}</Label><Input id="pv-kwp" type="number" min={0} step="0.1" value={form.kwp} onChange={e => setForm({ ...form, kwp: e.target.value })} /></div>
                        <div className="grid gap-1"><Label>{t('vx.pv.energy_tag')}</Label><TagSelect value={form.energy} onChange={v => setForm({ ...form, energy: v })} /></div>
                        <div className="grid gap-1"><Label>{t('utility.pv.unit')}</Label>
                            <Select value={form.unit} onValueChange={v => setForm({ ...form, unit: v })}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>{['Wh', 'kWh', 'MWh'].map(u => <SelectItem key={u} value={u}>{u}</SelectItem>)}</SelectContent>
                            </Select></div>
                        <div className="grid gap-1"><Label>{t('vx.pv.power_tag')}</Label><TagSelect value={form.power} onChange={v => setForm({ ...form, power: v })} /></div>
                        <div className="grid gap-1 sm:col-span-2"><Label>{t('vx.pv.irradiance_tag')}</Label><TagSelect value={form.irradiance} onChange={v => setForm({ ...form, irradiance: v })} />
                            <p className="text-xs text-muted-foreground">{t('vx.pv.irradiance_hint')}</p></div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => create.mutate()} disabled={!form.name || !Number(form.kwp) || create.isPending}>{t('utility.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
