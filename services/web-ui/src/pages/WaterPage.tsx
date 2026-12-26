import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Droplets, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { MiniColumns } from '@/components/ui/range-bar';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type District, type Night } from '@/api/utility';
import { tagsApi } from '@/api/tags';
import { errorMessage } from '@/lib/waterForm';
import { confirmAction } from '@/lib/confirm';
import { coverageText, isPartial } from '@/lib/coverage';
import { formatClock } from '@/lib/historyFormat';
import { cn } from '@/lib/utils';
import TagMultiPicker from '@/components/reports/TagMultiPicker';
import { Qty } from '@/components/energy/common';
import { dayText } from '@/components/energy/period';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';

const clock = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;

/** A night known for less than half says nothing of the district, and raises no alarm. */
const proves = (n: Pick<Night, 'buckets' | 'buckets_expected'>) => 2 * n.buckets >= n.buckets_expected;
const over = (n: Night) => n.over_threshold && proves(n);

/** "Below the threshold" is the verdict of a night: without one, or without a threshold, nobody looked. */
function DistrictState({ d, nights }: { d: District; nights: Night[] | undefined }) {
    const { t } = useTranslation();
    const last = nights?.[0];
    if (d.alarm_event_id) return <StatusBadge tone="critical" pulse>{t('utility.water.leak_alarm')}</StatusBadge>;
    if (last && over(last)) return <StatusBadge tone="critical">{t('utility.water.over')}</StatusBadge>;
    if (d.mnf_threshold_m3h === null) return <StatusBadge tone="neutral">{t('utility.water.no_threshold')}</StatusBadge>;
    if (!nights) return null;
    if (!last || !proves(last)) return <StatusBadge tone="neutral">{t('vx.water.no_verdict')}</StatusBadge>;
    return <StatusBadge tone="good">{t('vx.water.no_leak')}</StatusBadge>;
}

/** The minimum flow of each night against the leak threshold: what is left when nobody draws water. */
function Nights({ nights, threshold, zone, lang }: { nights: Night[]; threshold: number | null; zone: string; lang: string }) {
    const { t } = useTranslation();
    const top = Math.max(threshold ?? 0, ...nights.filter(proves).map((n) => n.mnf_m3h)) * 1.15 || 1;
    if (nights.length === 0) {
        return (
            <Card className="p-4 text-sm">
                <p className="font-medium">{t('utility.water.no_nights')}</p>
                <p className="mt-0.5 text-muted-foreground">{t('vx.water.no_nights_hint')}</p>
            </Card>
        );
    }
    const time = (at: string | null) => (at ? formatClock(Date.parse(at), zone, lang, 'minute') : '–');
    const day = (n: Night) => dayText(n.night, lang, { weekday: 'short', day: 'numeric', month: 'short' });
    const flow = (n: Night) => (
        <span className={cn(over(n) && 'text-status-critical')}>
            <Qty value={n.mnf_m3h} unit="m³/h" decimals={2} lang={lang} strong={proves(n)} />
            {over(n) && <span className="block text-xs font-medium">{t('utility.water.over')}</span>}
            {!proves(n) && <span className="block text-xs text-muted-foreground">{t('vx.water.night_short')}</span>}
            {n.buckets < n.buckets_expected && <span className="block text-xs text-muted-foreground">{t('vx.water.night_part', { known: n.buckets, all: n.buckets_expected })}</span>}
        </span>
    );
    return (
        <Card className="grid lg:grid-cols-2 lg:divide-x max-lg:divide-y">
            <section className="min-w-0">
                <CardHeader className="flex-row flex-wrap items-baseline justify-between gap-2 space-y-0">
                    <CardTitle>{t('vx.water.mnf')}</CardTitle>
                    <span className="text-sm text-muted-foreground">{threshold !== null ? t('utility.water.threshold', { value: threshold.toLocaleString(lang) }) : t('utility.water.no_threshold')}</span>
                </CardHeader>
                    <div className="px-4 pb-4">
                        <MiniColumns height={150} max={top} target={threshold ?? undefined} format={(v) => v.toLocaleString(lang, { maximumFractionDigits: 1 })}
                            items={[...nights].reverse().map((n) => ({
                                key: n.night, label: dayText(n.night, lang, { day: 'numeric' }), value: proves(n) ? n.mnf_m3h : null, tone: over(n) ? 'critical' as const : 'neutral' as const,
                                title: `${dayText(n.night, lang)}: ${proves(n) ? `${n.mnf_m3h.toLocaleString(lang, { maximumFractionDigits: 2 })} m³/h` : t('vx.water.night_short')}`,
                            }))} />
                    </div>
            </section>
            <section className="min-w-0">
                <CardHeader><CardTitle>{t('utility.water.nights')}</CardTitle></CardHeader>
                <div className="border-t max-sm:hidden">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('utility.water.night')}</TableHead>
                                <TableHead className="text-right">{t('utility.water.mnf')}</TableHead>
                                <TableHead className="text-right">{t('utility.water.at')}</TableHead>
                                <TableHead className="text-right">{t('utility.water.avg')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {nights.map((n) => (
                                <TableRow key={n.night}>
                                    <TableCell>{day(n)}</TableCell>
                                    <TableCell className="text-right">{flow(n)}</TableCell>
                                    <TableCell className="text-right text-muted-foreground">{time(n.at)}</TableCell>
                                    <TableCell className="text-right"><Qty value={n.avg_m3h} unit="m³/h" decimals={2} lang={lang} /></TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
                <ul className="divide-y border-t text-sm sm:hidden">
                    {nights.map((n) => (
                        <li key={n.night} className="flex items-baseline justify-between gap-3 px-4 py-2.5">
                            <span>{day(n)}<span className="block text-xs text-muted-foreground">{t('utility.water.min_at', { time: time(n.at) })}</span></span>
                            <span className="text-right">{flow(n)}</span>
                        </li>
                    ))}
                </ul>
            </section>
        </Card>
    );
}

function DistrictSection({ d, isAdmin }: { d: District; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const [range] = useState(() => {
        const to = new Date();
        return { from: new Date(to.getTime() - 24 * 3600_000).toISOString(), to: to.toISOString() };
    });
    const balance = useQuery({ queryKey: ['water-balance', d.id, range.from], queryFn: () => utilityApi.balance(d.id, range.from, range.to) });
    const nights = useQuery({ queryKey: ['water-nights', d.id], queryFn: () => utilityApi.nights(d.id, 14) });
    const evaluate = useMutation({
        mutationFn: () => utilityApi.evaluate(d.id),
        onSuccess: r => {
            const action = !r.flow || !proves(r.flow) ? 'short' : r.action === 'none' && d.mnf_threshold_m3h === null ? 'no_threshold' : r.action;
            toast.success(t('utility.water.evaluated', { mnf: fmt(r.flow?.mnf_m3h, 2), action: t(`utility.water.action.${action}`) }));
            qc.invalidateQueries({ queryKey: ['water-nights', d.id] });
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const remove = useMutation({
        mutationFn: () => utilityApi.deleteDistrict(d.id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['water-districts'] }),
        onError: e => toast.error(errorMessage(e)),
    });
    const fmt = (v: number | null | undefined, dec = 1) => (v === null || v === undefined ? '–' : v.toLocaleString(lang, { maximumFractionDigits: dec }));
    const last = nights.data?.[0];
    const day = t('vx.last_24h');
    // With no outlet metered everything that enters would read as lost.
    const metered = d.outputs.length > 0;
    const loss = metered ? balance.data?.loss_pct : null;
    const unmeasured = balance.data && !metered;
    // A figure with its unit, or the dash alone.
    const figure = (v: number | null | undefined, unit: string, dec = 1) => ({ value: fmt(v, dec), unit: v === null || v === undefined ? undefined : unit });
    const known = balance.data?.coverage;
    return (
        <Section
            title={<span className="flex flex-wrap items-center gap-x-3 gap-y-1">{d.name}
                <DistrictState d={d} nights={nights.data} /></span>}
            description={`${t('utility.water.inlets', { count: d.inputs.length })}, ${metered ? t('utility.water.outlets', { count: d.outputs.length }) : t('utility.water.no_outlets')}. ${t('utility.water.night_window', { from: clock(d.night_start_min), to: clock(d.night_end_min) })}`}
            actions={isAdmin && <>
                <Button size="sm" variant="outline" onClick={() => evaluate.mutate()} disabled={evaluate.isPending}>{t('utility.water.evaluate')}</Button>
                <MoreActions size="sm" actions={[{
                    id: 'delete', label: t('utility.delete'), destructive: true, onSelect: () => void (async () => {
                        if (await confirmAction({ title: t('vx.water.delete_confirm', { name: d.name }), destructive: true })) remove.mutate();
                    })(),
                }]} />
            </>}>
            <QueryState isLoading={balance.isLoading} error={balance.error} onRetry={() => void balance.refetch()} skeleton="cards">
                <KpiGrid className="md:grid-cols-5 xl:grid-cols-5">
                    <KpiTile label={t('vx.water.mnf')} {...figure(last?.mnf_m3h, 'm³/h', 2)} help={t('vx.water.kpi.mnf')} tone={last && over(last) ? 'critical' : undefined}
                        period={last && <>{t('vx.water.night_of', { night: dayText(last.night, lang) })}{!proves(last) && <span className="block">{t('vx.water.night_short')}</span>}</>} className="max-md:col-span-2" />
                    <KpiTile label={t('utility.water.loss_pct')} {...figure(loss, '%')} period={unmeasured ? t('utility.water.need_outlets') : day} help={t('vx.water.kpi.loss_pct')}
                        tone={(loss ?? 0) > 25 ? 'critical' : (loss ?? 0) > 15 ? 'warning' : undefined} />
                    <KpiTile label={t('utility.water.loss')} {...figure(metered ? balance.data?.loss_m3 : null, 'm³')} period={unmeasured ? t('utility.water.need_outlets') : day} help={t('vx.water.kpi.loss')} />
                    <KpiTile label={t('utility.water.input')} {...figure(balance.data?.input_m3, 'm³')} period={day} help={t('vx.water.kpi.input')} />
                    <KpiTile label={t('utility.water.output')} {...figure(metered ? balance.data?.output_m3 : null, 'm³')} period={unmeasured ? t('utility.water.need_outlets') : day} help={t('vx.water.kpi.output')} />
                </KpiGrid>
                {isPartial(known) && (
                    <p className="text-sm text-status-warning">{known > 0 ? t('vx.water.partial', { value: coverageText(known, lang) }) : t('vx.water.unknown')}</p>
                )}
            </QueryState>
            <QueryState isLoading={nights.isLoading} error={nights.error} onRetry={() => void nights.refetch()}>
                <Nights nights={nights.data ?? []} threshold={d.mnf_threshold_m3h} zone={d.time_zone || 'UTC'} lang={lang} />
            </QueryState>
        </Section>
    );
}

/** Water networks: each district's leaks first, then its balance and its nights. */
export default function WaterPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [open, setOpen] = useState(false);
    const [tried, setTried] = useState(false);
    const [form, setForm] = useState<{ name: string; inputs: number[]; outputs: number[]; threshold: string }>({ name: '', inputs: [], outputs: [], threshold: '' });
    const districts = useQuery({ queryKey: ['water-districts', selectedOrgId], queryFn: utilityApi.districts, enabled: !!selectedOrgId });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-with-hierarchy'], queryFn: tagsApi.getAllWithHierarchy, staleTime: 60_000, enabled: open });
    const create = useMutation({
        mutationFn: () => utilityApi.createDistrict({
            name: form.name, inputs: form.inputs, outputs: form.outputs,
            mnf_threshold_m3h: form.threshold === '' ? null : Number(form.threshold),
        }),
        onSuccess: () => {
            setForm({ name: '', inputs: [], outputs: [], threshold: '' });
            setTried(false);
            setOpen(false);
            qc.invalidateQueries({ queryKey: ['water-districts'] });
            toast.success(t('utility.water.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const list = useMemo(() => [...(districts.data ?? [])].sort((a, b) => Number(!!b.alarm_event_id) - Number(!!a.alarm_event_id)), [districts.data]);
    if (!selectedOrgId) {
        return (
            <div className="space-y-6">
                <PageHeader title={t('utility.water.title')} description={t('utility.water.subtitle')} />
                <Card className="p-4 text-sm text-muted-foreground">{t('utility.select_org')}</Card>
            </div>
        );
    }
    const noName = form.name.trim() === '';
    const noInput = form.inputs.length === 0;
    const save = () => {
        setTried(true);
        if (!noName && !noInput) create.mutate();
    };
    return (
        <div className="space-y-8">
            <PageHeader title={t('utility.water.title')} description={t('utility.water.subtitle')}
                actions={isAdmin && list.length > 0 && <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('utility.water.new')}</Button>} />
            <QueryState isLoading={districts.isLoading} error={districts.error} onRetry={() => void districts.refetch()} skeleton="cards">
                {list.length === 0 ? (
                    <Card>
                        <EmptyState icon={Droplets} title={t('vx.water.empty')} description={t('vx.water.empty_hint')}
                            action={isAdmin && <Button onClick={() => setOpen(true)}>{t('utility.water.new')}</Button>} />
                    </Card>
                ) : list.map(d => <DistrictSection key={d.id} d={d} isAdmin={isAdmin} />)}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('utility.water.new')}</DialogTitle></DialogHeader>
                    <div className="grid gap-5">
                        <Field label={t('utility.water.name')} htmlFor="wd-name" error={tried && noName && t('energy.settings.need_name')}>
                            <Input id="wd-name" value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder={t('vx.water.name_placeholder')} />
                        </Field>
                        <Field label={t('vx.water.inputs')} hint={t('vx.water.inputs_hint')} error={tried && noInput && t('utility.water.need_inlet')}>
                            <TagMultiPicker tags={tags} value={form.inputs} onChange={v => setForm({ ...form, inputs: v })} />
                        </Field>
                        <Field label={t('vx.water.outputs')} optional hint={t('utility.water.outlets_hint')}>
                            <TagMultiPicker tags={tags} value={form.outputs} onChange={v => setForm({ ...form, outputs: v })} />
                        </Field>
                        <Field label={t('utility.water.threshold_label')} htmlFor="wd-thr" optional hint={t('vx.water.threshold_hint')}>
                            <Input id="wd-thr" type="number" min={0} step="0.1" className="sm:w-40" value={form.threshold} onChange={e => setForm({ ...form, threshold: e.target.value })} />
                        </Field>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={save} disabled={create.isPending}>{t('utility.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
