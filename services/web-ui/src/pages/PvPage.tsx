import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { Plus, Sun, TriangleAlert } from '@/components/icons';
import { toast } from 'sonner';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type Performance, type Plant, type PlantDay } from '@/api/utility';
import { useKnownPlantZone } from '@/hooks/usePlantZone';
import { coverageText, isPartial } from '@/lib/coverage';
import { errorMessage, prVerdict } from '@/lib/waterForm';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { TagSelect } from '@/components/mes/common';
import { FieldGroup } from '@/components/energy/common';
import { dayText } from '@/components/energy/period';
import { KpiGrid, KpiTile, PartNote, Section } from '@/components/verticals/kit';

const TONE = { good: '', fair: 'text-status-warning', poor: 'text-status-critical', none: 'text-muted-foreground' };
const KPI_TONE = { good: undefined, fair: 'warning', poor: 'critical', none: undefined } as const;
const DAYS = { '1d': 1, '7d': 7, '30d': 30 };
type Span = keyof typeof DAYS;

// More than the sun gave: a wrong unit or a wrong tag, not a good plant.
const impossible = (pr: number | null | undefined) => (pr ?? 0) > 1.2;

function DailyEnergy({ days, lang }: { days: PlantDay[]; lang: string }) {
    const { t } = useTranslation();
    const ct = useChartTheme();
    const option = useMemo<EChartsOption>(() => {
        const base = chartBase(ct);
        const n = (v: number) => v.toLocaleString(lang, { maximumFractionDigits: 0 });
        return {
            ...base,
            legend: { show: false },
            tooltip: { ...base.tooltip, trigger: 'axis', axisPointer: { type: 'shadow' }, valueFormatter: (v) => (typeof v === 'number' ? `${n(v)} kWh` : '–') },
            grid: { left: 4, right: 18, top: 12, bottom: 0, containLabel: true },
            xAxis: themedAxis(ct, { type: 'category' as const, data: days.map((d) => dayText(d.day, lang)), axisTick: { show: false } }),
            yAxis: themedAxis(ct, { type: 'value' as const, splitNumber: 4, axisLabel: { formatter: n } }),
            series: [{ name: t('utility.pv.energy'), type: 'bar', barMaxWidth: 28, data: days.map((d) => d.energy_kwh), itemStyle: { color: ct.series[0] } }],
        };
    }, [days, lang, t, ct]);
    return <div role="img" aria-label={t('utility.pv.daily')}><ReactECharts option={option} style={{ height: 220 }} notMerge /></div>;
}

function PlantSection({ p, isAdmin }: { p: Plant; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const [period, setPeriod] = useState<Span>('7d');
    const range = useMemo(() => {
        const to = new Date();
        return { from: new Date(to.getTime() - DAYS[period] * 24 * 3600_000).toISOString(), to: to.toISOString() };
    }, [period]);
    const tz = useKnownPlantZone();
    const perf = useQuery({ queryKey: ['pv-perf', p.id, range.from, tz], queryFn: () => utilityApi.performance(p.id, range.from, range.to, tz), enabled: !!tz });
    const remove = useMutation({
        mutationFn: () => utilityApi.deletePlant(p.id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['pv-plants'] }),
        onError: e => toast.error(errorMessage(e)),
    });
    const n = (v: number | null | undefined, dec = 1) => (v === null || v === undefined ? '–' : v.toLocaleString(lang, { maximumFractionDigits: dec }));
    const whole = (v: number | null | undefined) => n(v, (v ?? 0) >= 1000 ? 0 : 1);
    const perKwp = (v: number | null | undefined) => n(v, (v ?? 0) >= 1000 ? 0 : 2);
    // Beyond 100 000 kWh the figure no longer fits a phone's tile.
    const energy = (kwh: number | null | undefined) => ((kwh ?? 0) >= 100_000 ? figure(n((kwh ?? 0) / 1000, 2), 'MWh') : figure(whole(kwh), 'kWh'));
    // A figure with its unit, or the dash alone.
    const figure = (text: string, unit: string) => ({ value: text, unit: text === '–' ? undefined : unit });
    const ratio = (x?: Performance) => {
        const v = x?.performance_ratio ?? 0;
        const { tone, pct } = prVerdict(v, lang);
        return { tone: impossible(v) ? 'none' as const : tone, text: v >= 10 ? n(100 * v, 0) : pct };
    };
    // No hour of sun, no availability to speak of: 0 % would read as a fault.
    const available = (x?: Performance) => ((x?.sun_hours ?? 0) > 0 ? n(x?.availability_pct) : '–');
    const total = perf.data?.performance;
    const pr = ratio(total);
    const days = perf.data?.days ?? [];
    const none = <span className="text-muted-foreground">–</span>;
    const cell = (text: string) => (text === '–' ? none : text);
    // In a line of the phone's list: the figure with its unit, or nothing.
    const part = (text: string, unit: string) => (text === '–' ? '' : `${text} ${unit}`);
    return (
        <Section title={p.name} description={t('utility.pv.peak', { kwp: n(p.peak_power_kwp, 2) })}
            actions={<>
                <Segmented value={period} onValueChange={setPeriod} label={t('vx.period')} options={(Object.keys(DAYS) as Span[]).map((k) => ({ value: k, label: t(`utility.pv.period.${k}`) }))} />
                {isAdmin && <MoreActions actions={[{
                    id: 'delete', label: t('utility.delete'), destructive: true, onSelect: () => void (async () => {
                        if (await confirmAction({ title: t('vx.pv.delete_confirm', { name: p.name }), destructive: true })) remove.mutate();
                    })(),
                }]} />}
            </>}>
            <QueryState isLoading={perf.isPending} error={perf.error} onRetry={() => void perf.refetch()} skeleton="cards">
                {impossible(total?.performance_ratio) && (
                    <Alert variant="warning"><TriangleAlert aria-hidden /><AlertDescription>{t('utility.pv.impossible')}</AlertDescription></Alert>
                )}
                <KpiGrid className="md:grid-cols-3 xl:grid-cols-5">
                    <KpiTile label={t('utility.pv.pr')} {...figure(pr.text, '%')} tone={KPI_TONE[pr.tone]} help={t('vx.pv.kpi.pr')} className="max-md:col-span-2" />
                    <KpiTile label={t('utility.pv.energy')} {...energy(total?.energy_kwh)} help={t('vx.pv.kpi.energy')}
                        period={isPartial(total?.energy_coverage) && <PartNote coverage={total.energy_coverage} />} />
                    <KpiTile label={t('utility.pv.yield')} {...figure(perKwp(total?.specific_yield_kwh_kwp), 'kWh/kWp')} help={t('vx.pv.kpi.yield')} />
                    <KpiTile label={t('utility.pv.irradiation')} {...figure(n(total?.irradiation_kwh_m2, 2), 'kWh/m²')} help={t('vx.pv.kpi.irradiation')}
                        period={isPartial(total?.irradiation_coverage) && <PartNote coverage={total.irradiation_coverage} />} />
                    <KpiTile label={t('utility.pv.availability')} {...figure(available(total), '%')} help={t('vx.pv.kpi.availability')} />
                </KpiGrid>
                {isPartial(total?.coverage) && total.coverage > 0 && (
                    <p className="text-sm text-status-warning">{t('vx.pv.partial', { value: coverageText(total.coverage, lang) })}</p>
                )}
                <Card className="overflow-hidden">
                    <CardHeader><CardTitle>{t('utility.pv.daily')}</CardTitle></CardHeader>
                    {days.length === 0 ? <p className="px-4 pb-4 text-sm text-muted-foreground">{t('vx.pv.no_days')}</p> : (
                        <>
                            {days.length > 2 && <div className="px-4 pb-4"><DailyEnergy days={days} lang={lang} /></div>}
                            <div className="border-t max-sm:hidden">
                                <Table>
                                    <TableHeader>
                                        <TableRow>
                                            <TableHead>{t('utility.pv.day')}</TableHead>
                                            <TableHead className="text-right">{t('utility.pv.energy')} (kWh)</TableHead>
                                            <TableHead className="text-right">{t('utility.pv.yield')} (kWh/kWp)</TableHead>
                                            <TableHead className="text-right">{t('utility.pv.irradiation')} (kWh/m²)</TableHead>
                                            <TableHead className="text-right">{t('utility.pv.pr')} (%)</TableHead>
                                            <TableHead className="text-right">{t('utility.pv.availability')} (%)</TableHead>
                                        </TableRow>
                                    </TableHeader>
                                    <TableBody>
                                        {[...days].reverse().map(d => {
                                            const r = ratio(d);
                                            return (
                                                <TableRow key={d.day}>
                                                    <TableCell className="whitespace-nowrap">{dayText(d.day, lang, { weekday: 'short', day: 'numeric', month: 'short' })}</TableCell>
                                                    <TableCell className="text-right font-medium">{cell(whole(d.energy_kwh))}</TableCell>
                                                    <TableCell className="text-right">{cell(n(d.specific_yield_kwh_kwp, 2))}</TableCell>
                                                    <TableCell className="text-right">{cell(n(d.irradiation_kwh_m2, 2))}</TableCell>
                                                    <TableCell className={cn('text-right font-medium', TONE[r.tone])}>{cell(r.text)}</TableCell>
                                                    <TableCell className="text-right">{cell(available(d))}</TableCell>
                                                </TableRow>
                                            );
                                        })}
                                    </TableBody>
                                </Table>
                            </div>
                            <ul className="divide-y border-t sm:hidden">
                                {[...days].reverse().map(d => {
                                    const r = ratio(d);
                                    return (
                                        <li key={d.day} className="space-y-0.5 px-4 py-2.5 text-sm">
                                            <div className="flex items-baseline justify-between gap-3">
                                                <span className="font-medium">{dayText(d.day, lang, { weekday: 'short', day: 'numeric', month: 'short' })}</span>
                                                <span className="font-semibold">{cell(whole(d.energy_kwh))}{d.energy_kwh != null && <span className="font-normal text-muted-foreground"> kWh</span>}</span>
                                            </div>
                                            <div className="flex flex-wrap justify-between gap-x-3 text-muted-foreground [&>span]:whitespace-nowrap">
                                                <span>PR <span className={TONE[r.tone]}>{r.text}</span>{r.text !== '–' && ' %'}</span>
                                                <span>{part(perKwp(d.specific_yield_kwh_kwp), 'kWh/kWp')}</span>
                                                <span>{part(n(d.irradiation_kwh_m2, 2), 'kWh/m²')}</span>
                                                {available(d) !== '–' && <span className="basis-full">{t('utility.pv.availability')} {available(d)} %</span>}
                                            </div>
                                        </li>
                                    );
                                })}
                            </ul>
                        </>
                    )}
                </Card>
            </QueryState>
        </Section>
    );
}

const emptyForm = { name: '', kwp: '', energy: '' as number | '', unit: 'kWh', power: '' as number | '', irradiance: '' as number | '' };

/** PV plants: Performance Ratio, yields and availability; adding a plant last. */
export default function PvPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [open, setOpen] = useState(false);
    const [tried, setTried] = useState(false);
    const [form, setForm] = useState(emptyForm);
    const plants = useQuery({ queryKey: ['pv-plants', selectedOrgId], queryFn: utilityApi.plants, enabled: !!selectedOrgId });
    const create = useMutation({
        mutationFn: () => utilityApi.createPlant({
            name: form.name, peak_power_kwp: Number(form.kwp), energy_tag_id: form.energy || null,
            energy_unit: form.unit, power_tag_id: form.power || null, irradiance_tag_id: form.irradiance || null,
        }),
        onSuccess: () => {
            setForm(emptyForm);
            setTried(false);
            setOpen(false);
            qc.invalidateQueries({ queryKey: ['pv-plants'] });
            toast.success(t('utility.pv.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    if (!selectedOrgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('utility.pv.title')} description={t('utility.pv.subtitle')} />
                <Card className="p-4 text-sm text-muted-foreground">{t('utility.select_org')}</Card>
            </div>
        );
    }
    const list = plants.data ?? [];
    const noName = !form.name;
    const noPeak = !Number(form.kwp);
    // The server wants an energy counter or a power tag, and the irradiance.
    const noTag = !form.energy && !form.power;
    const noIrradiance = !form.irradiance;
    const save = () => {
        setTried(true);
        if (!noName && !noPeak && !noTag && !noIrradiance) create.mutate();
    };
    return (
        <div className="space-y-8">
            <PageHeader title={t('utility.pv.title')} description={t('utility.pv.subtitle')}
                actions={isAdmin && list.length > 0 && <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('utility.pv.new')}</Button>} />
            <QueryState isLoading={plants.isLoading} error={plants.error} onRetry={() => void plants.refetch()} skeleton="cards">
                {list.length === 0 ? (
                    <Card>
                        <EmptyState icon={Sun} title={t('vx.pv.empty')} description={t('vx.pv.empty_hint')}
                            action={isAdmin && <Button onClick={() => setOpen(true)}>{t('utility.pv.new')}</Button>} />
                    </Card>
                ) : list.map(p => <PlantSection key={p.id} p={p} isAdmin={isAdmin} />)}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('utility.pv.new')}</DialogTitle></DialogHeader>
                    <FieldGroup>
                        <Field label={t('utility.pv.name')} htmlFor="pv-name" error={tried && noName && t('energy.settings.need_name')}>
                            <Input id="pv-name" value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} />
                        </Field>
                        <Field label={t('vx.pv.kwp')} htmlFor="pv-kwp" error={tried && noPeak && t('utility.pv.need_peak')}>
                            <Input id="pv-kwp" type="number" min={0} step="0.1" className="sm:w-40" value={form.kwp} onChange={e => setForm({ ...form, kwp: e.target.value })} />
                        </Field>
                    </FieldGroup>
                    <FieldGroup title={t('utility.pv.measures')}>
                        <Field label={t('vx.pv.energy_tag')} htmlFor="pv-energy" error={tried && noTag && t('utility.pv.need_tag')}><TagSelect id="pv-energy" value={form.energy} onChange={v => setForm({ ...form, energy: v })} /></Field>
                        <Field label={t('utility.pv.unit')} htmlFor="pv-unit">
                            <NativeSelect id="pv-unit" className="sm:w-40" value={form.unit} onChange={e => setForm({ ...form, unit: e.target.value })}>
                                {['Wh', 'kWh', 'MWh'].map(u => <option key={u} value={u}>{u}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('vx.pv.irradiance_tag')} htmlFor="pv-irr" hint={t('vx.pv.irradiance_hint')} error={tried && noIrradiance && t('utility.pv.need_irradiance')}><TagSelect id="pv-irr" value={form.irradiance} onChange={v => setForm({ ...form, irradiance: v })} /></Field>
                        <Field label={t('vx.pv.power_tag')} htmlFor="pv-power" optional><TagSelect id="pv-power" value={form.power} onChange={v => setForm({ ...form, power: v })} /></Field>
                    </FieldGroup>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={save} disabled={create.isPending}>{t('utility.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
