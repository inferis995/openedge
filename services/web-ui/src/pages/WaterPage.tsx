import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Droplets, Play, Plus, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type District, type Night } from '@/api/utility';
import { tagsApi } from '@/api/tags';
import { coverageText, isPartial } from '@/lib/coverage';
import { errorMessage } from '@/lib/waterForm';
import { confirmAction } from '@/lib/confirm';
import { PageHeader } from '@/components/ui/page-header';
import TagMultiPicker from '@/components/reports/TagMultiPicker';
import { KpiTile } from '@/components/verticals/kit';

/** A night known for less than half says nothing of the district, and raises no alarm. */
const proves = (n: Night) => 2 * n.buckets >= n.buckets_expected;

/** What a night says of the district, against its threshold. */
function NightState({ n, threshold }: { n: Night; threshold: number | null }) {
    const { t } = useTranslation();
    if (!proves(n)) return <StatusBadge tone="neutral">{t('vx.water.night_short')}</StatusBadge>;
    if (n.over_threshold) return <StatusBadge tone="critical">{t('utility.water.over')}</StatusBadge>;
    if (threshold === null) return <StatusBadge tone="neutral">{t('vx.water.no_threshold')}</StatusBadge>;
    return <StatusBadge tone="good">{t('vx.water.under')}</StatusBadge>;
}

/** "No leak" is the verdict of a night: without one, or without a threshold, nobody looked. */
function DistrictState({ d, last }: { d: District; last: Night | undefined }) {
    const { t } = useTranslation();
    if (d.alarm_event_id) return <StatusBadge tone="critical" pulse>{t('utility.water.leak_alarm')}</StatusBadge>;
    if (last?.over_threshold && proves(last)) return <StatusBadge tone="critical">{t('utility.water.over')}</StatusBadge>;
    if (d.mnf_threshold_m3h === null) return <StatusBadge tone="neutral">{t('vx.water.no_threshold')}</StatusBadge>;
    if (!last || !proves(last)) return <StatusBadge tone="neutral">{t('vx.water.no_verdict')}</StatusBadge>;
    return <StatusBadge tone="good">{t('vx.water.no_leak')}</StatusBadge>;
}

function DistrictCard({ d, isAdmin }: { d: District; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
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
            toast.success(t('utility.water.evaluated', { mnf: fmt(r.flow?.mnf_m3h, 2), action: t(`utility.water.action.${r.action}`) }));
            qc.invalidateQueries({ queryKey: ['water-nights', d.id] });
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const remove = useMutation({
        mutationFn: () => utilityApi.deleteDistrict(d.id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['water-districts'] }),
        onError: e => toast.error(errorMessage(e)),
    });
    const fmt = (v: number | null | undefined, dec = 1) => (v === null || v === undefined ? '—' : v.toLocaleString(i18n.language, { maximumFractionDigits: dec }));
    const hh = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
    const last = nights.data?.[0];
    const period24 = t('vx.last_24h');
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="flex flex-wrap items-center gap-2 text-base">
                    {d.name}
                    {nights.isSuccess && <DistrictState d={d} last={last} />}
                    <span className="text-xs font-normal text-muted-foreground">
                        {t('utility.water.meters', { inputs: d.inputs.length, outputs: d.outputs.length })}
                        {' · '}{t('utility.water.night_window', { from: hh(d.night_start_min), to: hh(d.night_end_min) })}
                        {d.mnf_threshold_m3h !== null && <> {' · '}{t('utility.water.threshold', { value: d.mnf_threshold_m3h })}</>}
                    </span>
                    {isAdmin && (
                        <span className="ml-auto flex gap-1">
                            <Button size="sm" variant="outline" onClick={() => evaluate.mutate()} disabled={evaluate.isPending}>
                                <Play className="size-4" />{t('utility.water.evaluate')}
                            </Button>
                            <Button size="sm" variant="ghost" aria-label={t('utility.delete')} onClick={async () => {
                                if (await confirmAction({ title: t('vx.water.delete_confirm', { name: d.name }), destructive: true })) remove.mutate();
                            }}>
                                <Trash2 className="size-4" />
                            </Button>
                        </span>
                    )}
                </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
                <QueryState isLoading={balance.isLoading} error={balance.error} onRetry={() => void balance.refetch()} skeleton="cards">
                    <div className="grid grid-cols-2 gap-3 md:grid-cols-5">
                        <KpiTile label={t('utility.water.input')} value={fmt(balance.data?.input_m3)} unit="m³" period={period24} help={t('vx.water.kpi.input')} />
                        <KpiTile label={t('utility.water.output')} value={fmt(balance.data?.output_m3)} unit="m³" period={period24} help={t('vx.water.kpi.output')} />
                        <KpiTile label={t('utility.water.loss')} value={fmt(balance.data?.loss_m3)} unit="m³" period={period24} help={t('vx.water.kpi.loss')} />
                        <KpiTile label={t('utility.water.loss_pct')} value={fmt(balance.data?.loss_pct)} unit="%" period={period24} help={t('vx.water.kpi.loss_pct')}
                            tone={(balance.data?.loss_pct ?? 0) > 25 ? 'critical' : (balance.data?.loss_pct ?? 0) > 15 ? 'warning' : undefined} />
                        <KpiTile label={t('vx.water.mnf')} value={fmt(last?.mnf_m3h, 2)} unit="m³/h" period={last ? t('vx.water.night_of', { night: last.night }) : undefined}
                            help={t('vx.water.kpi.mnf')} tone={last?.over_threshold ? 'critical' : undefined} />
                    </div>
                    {isPartial(balance.data?.coverage) && (
                        <p className="mt-2 text-sm text-status-warning">
                            {balance.data.coverage > 0 ? t('vx.water.partial', { value: coverageText(balance.data.coverage, i18n.language) }) : t('vx.water.unknown')}
                        </p>
                    )}
                </QueryState>
                <div className="overflow-x-auto">
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('utility.water.night')}</TableHead>
                                <TableHead className="text-right">{t('utility.water.mnf')}</TableHead>
                                <TableHead>{t('utility.water.at')}</TableHead>
                                <TableHead className="text-right">{t('utility.water.avg')}</TableHead>
                                <TableHead>{t('vx.state')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {(nights.data ?? []).length === 0 && (
                                <TableRow><TableCell colSpan={5} className="py-6 text-center text-sm text-muted-foreground">{t('utility.water.no_nights')} {t('vx.water.no_nights_hint')}</TableCell></TableRow>
                            )}
                            {(nights.data ?? []).map(n => (
                                <TableRow key={n.night}>
                                    <TableCell>{n.night}</TableCell>
                                    <TableCell className="text-right tabular-nums">
                                        {fmt(n.mnf_m3h, 2)} m³/h
                                        {n.buckets < n.buckets_expected && <span className="block text-xs text-muted-foreground">{t('vx.water.night_part', { known: n.buckets, all: n.buckets_expected })}</span>}
                                    </TableCell>
                                    <TableCell className="text-xs">{n.at ? new Date(n.at).toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' }) : '—'}</TableCell>
                                    <TableCell className="text-right tabular-nums">{fmt(n.avg_m3h, 2)} m³/h</TableCell>
                                    <TableCell><NightState n={n} threshold={d.mnf_threshold_m3h} /></TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            </CardContent>
        </Card>
    );
}

/** Water networks: each district's balance and minimum night flow; adding a district last. */
export default function WaterPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [open, setOpen] = useState(false);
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
            setOpen(false);
            qc.invalidateQueries({ queryKey: ['water-districts'] });
            toast.success(t('utility.water.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const valid = useMemo(() => form.name.trim() !== '' && form.inputs.length > 0, [form]);
    if (!selectedOrgId) {
        return <div className="p-6 text-sm text-muted-foreground">{t('utility.select_org')}</div>;
    }
    const list = districts.data ?? [];
    const newButton = isAdmin ? <Button onClick={() => setOpen(true)}><Plus className="size-4" />{t('utility.water.new')}</Button> : undefined;
    return (
        <div className="space-y-6">
            <PageHeader title={t('utility.water.title')} icon={Droplets} description={t('utility.water.subtitle')} actions={newButton} />
            <QueryState isLoading={districts.isLoading} error={districts.error} onRetry={() => void districts.refetch()} skeleton="cards">
                {list.length === 0 ? (
                    <EmptyState icon={Droplets} title={t('vx.water.empty')} description={t('vx.water.empty_hint')} action={newButton} />
                ) : list.map(d => <DistrictCard key={d.id} d={d} isAdmin={isAdmin} />)}
            </QueryState>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="max-w-2xl">
                    <DialogHeader><DialogTitle>{t('utility.water.new')}</DialogTitle></DialogHeader>
                    <div className="grid gap-4">
                        <div className="grid gap-1"><Label htmlFor="wd-name">{t('utility.water.name')}</Label><Input id="wd-name" value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} placeholder={t('vx.water.name_placeholder')} /></div>
                        <div className="grid gap-1">
                            <Label>{t('vx.water.inputs')}</Label>
                            <TagMultiPicker tags={tags} value={form.inputs} onChange={v => setForm({ ...form, inputs: v })} />
                            <p className="text-xs text-muted-foreground">{t('vx.water.inputs_hint')}</p>
                        </div>
                        <div className="grid gap-1">
                            <Label>{t('vx.water.outputs')}</Label>
                            <TagMultiPicker tags={tags} value={form.outputs} onChange={v => setForm({ ...form, outputs: v })} />
                        </div>
                        <div className="grid gap-1 sm:max-w-xs">
                            <Label htmlFor="wd-thr">{t('utility.water.threshold_label')}</Label>
                            <Input id="wd-thr" type="number" min={0} step="0.1" value={form.threshold} onChange={e => setForm({ ...form, threshold: e.target.value })} />
                            <p className="text-xs text-muted-foreground">{t('vx.water.threshold_hint')}</p>
                        </div>
                    </div>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setOpen(false)}>{t('common.cancel')}</Button>
                        <Button onClick={() => create.mutate()} disabled={!valid || create.isPending}>{t('utility.create')}</Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </div>
    );
}
