import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Sun, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type Plant } from '@/api/utility';
import { errorMessage, prVerdict } from '@/lib/waterForm';

const TONE = { good: 'text-emerald-600 dark:text-emerald-400', fair: 'text-amber-600 dark:text-amber-400', poor: 'text-red-600 dark:text-red-400', none: '' };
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
    });
    const n = (v: number | undefined, dec = 1) => (v === undefined ? '—' : v.toLocaleString(i18n.language, { maximumFractionDigits: dec }));
    const total = perf.data?.performance;
    const pr = prVerdict(total?.performance_ratio ?? 0);
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {p.name}
                    <span className="text-xs font-normal text-muted-foreground">{n(p.peak_power_kwp, 2)} kWp</span>
                    <span className="ml-auto flex items-center gap-2">
                        <Select value={period} onValueChange={setPeriod}>
                            <SelectTrigger className="h-8 w-24"><SelectValue /></SelectTrigger>
                            <SelectContent>{Object.keys(DAYS).map(k => <SelectItem key={k} value={k}>{t(`utility.pv.period.${k}`)}</SelectItem>)}</SelectContent>
                        </Select>
                        {isAdmin && (
                            <Button size="sm" variant="ghost" onClick={() => remove.mutate()} aria-label={t('utility.delete')}><Trash2 className="h-4 w-4" /></Button>
                        )}
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
                <div className="grid grid-cols-2 md:grid-cols-5 gap-3">
                    <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('utility.pv.pr')}</div>
                        <div className={cn('text-2xl font-semibold tabular-nums', TONE[pr.tone])}>{pr.pct}{pr.tone !== 'none' && ' %'}</div></div>
                    <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('utility.pv.energy')}</div>
                        <div className="text-xl font-semibold tabular-nums">{n(total?.energy_kwh)} kWh</div></div>
                    <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('utility.pv.yield')}</div>
                        <div className="text-xl font-semibold tabular-nums">{n(total?.specific_yield_kwh_kwp, 2)} kWh/kWp</div></div>
                    <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('utility.pv.irradiation')}</div>
                        <div className="text-xl font-semibold tabular-nums">{n(total?.irradiation_kwh_m2, 2)} kWh/m²</div></div>
                    <div className="rounded-lg border p-3"><div className="text-xs text-muted-foreground">{t('utility.pv.availability')}</div>
                        <div className="text-xl font-semibold tabular-nums">{n(total?.availability_pct)} %</div></div>
                </div>
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('utility.pv.day')}</TableHead>
                            <TableHead className="text-right">kWh</TableHead>
                            <TableHead className="text-right">kWh/m²</TableHead>
                            <TableHead className="text-right">kWh/kWp</TableHead>
                            <TableHead className="text-right">PR</TableHead>
                            <TableHead className="text-right">{t('utility.pv.availability')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {(perf.data?.days ?? []).map(d => (
                            <TableRow key={d.day}>
                                <TableCell>{d.day}</TableCell>
                                <TableCell className="text-right tabular-nums">{n(d.energy_kwh)}</TableCell>
                                <TableCell className="text-right tabular-nums">{n(d.irradiation_kwh_m2, 2)}</TableCell>
                                <TableCell className="text-right tabular-nums">{n(d.specific_yield_kwh_kwp, 2)}</TableCell>
                                <TableCell className={cn('text-right tabular-nums', TONE[prVerdict(d.performance_ratio).tone])}>{prVerdict(d.performance_ratio).pct}</TableCell>
                                <TableCell className="text-right tabular-nums">{n(d.availability_pct)}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
        </Card>
    );
}

export default function PvPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [form, setForm] = useState({ name: '', kwp: '', energy: '', unit: 'kWh', irradiance: '' });
    const plants = useQuery({ queryKey: ['pv-plants', selectedOrgId], queryFn: utilityApi.plants, enabled: !!selectedOrgId });
    const create = useMutation({
        mutationFn: () => utilityApi.createPlant({
            name: form.name, peak_power_kwp: Number(form.kwp), energy_tag_id: Number(form.energy) || null,
            energy_unit: form.unit, irradiance_tag_id: Number(form.irradiance) || null,
        }),
        onSuccess: () => {
            setForm({ name: '', kwp: '', energy: '', unit: 'kWh', irradiance: '' });
            qc.invalidateQueries({ queryKey: ['pv-plants'] });
            toast.success(t('utility.pv.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    if (!selectedOrgId) {
        return <div className="text-sm text-muted-foreground p-6">{t('utility.select_org')}</div>;
    }
    return (
        <div className="space-y-6">
            <div>
                <h1 className="text-2xl font-semibold tracking-tight flex items-center gap-2"><Sun className="h-6 w-6" />{t('utility.pv.title')}</h1>
                <p className="text-sm text-muted-foreground">{t('utility.pv.subtitle')}</p>
            </div>
            {isAdmin && (
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('utility.pv.new')}</CardTitle></CardHeader>
                    <CardContent className="grid gap-3 md:grid-cols-6 items-end">
                        <div><Label>{t('utility.pv.name')}</Label><Input value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} /></div>
                        <div><Label>kWp</Label><Input type="number" value={form.kwp} onChange={e => setForm({ ...form, kwp: e.target.value })} /></div>
                        <div><Label>{t('utility.pv.energy_tag')}</Label><Input value={form.energy} onChange={e => setForm({ ...form, energy: e.target.value })} /></div>
                        <div><Label>{t('utility.pv.unit')}</Label>
                            <Select value={form.unit} onValueChange={v => setForm({ ...form, unit: v })}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>{['Wh', 'kWh', 'MWh'].map(u => <SelectItem key={u} value={u}>{u}</SelectItem>)}</SelectContent>
                            </Select></div>
                        <div><Label>{t('utility.pv.irradiance_tag')}</Label><Input value={form.irradiance} onChange={e => setForm({ ...form, irradiance: e.target.value })} /></div>
                        <Button onClick={() => create.mutate()} disabled={!form.name || !Number(form.kwp) || create.isPending}><Plus className="h-4 w-4 mr-1" />{t('utility.create')}</Button>
                    </CardContent>
                </Card>
            )}
            {(plants.data ?? []).length === 0 && !plants.isLoading && <div className="text-sm text-muted-foreground">{t('utility.pv.none')}</div>}
            {(plants.data ?? []).map(p => <PlantCard key={p.id} p={p} isAdmin={isAdmin} />)}
        </div>
    );
}
