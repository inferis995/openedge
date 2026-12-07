import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Droplets, Play, Plus, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { utilityApi, type District } from '@/api/utility';
import { errorMessage, parseIds } from '@/lib/waterForm';

function Tile({ label, value, unit }: { label: string; value: string; unit?: string }) {
    return (
        <div className="rounded-lg border bg-card p-3">
            <div className="text-xs text-muted-foreground">{label}</div>
            <div className="text-xl font-semibold tabular-nums">{value}{unit && <span className="text-sm text-muted-foreground"> {unit}</span>}</div>
        </div>
    );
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
            toast.success(t('utility.water.evaluated', { mnf: r.flow?.mnf_m3h.toFixed(2) ?? '—', action: t(`utility.water.action.${r.action}`) }));
            qc.invalidateQueries({ queryKey: ['water-nights', d.id] });
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const remove = useMutation({
        mutationFn: () => utilityApi.deleteDistrict(d.id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['water-districts'] }),
    });
    const fmt = (v: number | undefined, dec = 1) => (v === undefined ? '—' : v.toLocaleString(i18n.language, { maximumFractionDigits: dec }));
    const hh = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`;
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {d.name}
                    {d.alarm_event_id && <Badge variant="destructive">{t('utility.water.leak_alarm')}</Badge>}
                    <span className="text-xs font-normal text-muted-foreground">
                        {t('utility.water.meters', { inputs: d.inputs.length, outputs: d.outputs.length })}
                        {' · '}{t('utility.water.night_window', { from: hh(d.night_start_min), to: hh(d.night_end_min) })}
                        {d.mnf_threshold_m3h !== null && <> {' · '}{t('utility.water.threshold', { value: d.mnf_threshold_m3h })}</>}
                    </span>
                    {isAdmin && (
                        <span className="ml-auto flex gap-1">
                            <Button size="sm" variant="outline" onClick={() => evaluate.mutate()} disabled={evaluate.isPending}>
                                <Play className="h-3.5 w-3.5 mr-1" />{t('utility.water.evaluate')}
                            </Button>
                            <Button size="sm" variant="ghost" onClick={() => remove.mutate()} aria-label={t('utility.delete')}>
                                <Trash2 className="h-4 w-4" />
                            </Button>
                        </span>
                    )}
                </CardTitle>
            </CardHeader>
            <CardContent className="space-y-4">
                <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
                    <Tile label={t('utility.water.input')} value={fmt(balance.data?.input_m3)} unit="m³" />
                    <Tile label={t('utility.water.output')} value={fmt(balance.data?.output_m3)} unit="m³" />
                    <Tile label={t('utility.water.loss')} value={fmt(balance.data?.loss_m3)} unit="m³" />
                    <Tile label={t('utility.water.loss_pct')} value={fmt(balance.data?.loss_pct)} unit="%" />
                </div>
                <div className="text-xs text-muted-foreground">{t('utility.water.last_24h')}</div>
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('utility.water.night')}</TableHead>
                            <TableHead className="text-right">{t('utility.water.mnf')}</TableHead>
                            <TableHead>{t('utility.water.at')}</TableHead>
                            <TableHead className="text-right">{t('utility.water.avg')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {(nights.data ?? []).length === 0 && (
                            <TableRow><TableCell colSpan={5} className="text-center text-sm text-muted-foreground">{t('utility.water.no_nights')}</TableCell></TableRow>
                        )}
                        {(nights.data ?? []).map(n => (
                            <TableRow key={n.night}>
                                <TableCell>{n.night}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(n.mnf_m3h, 2)} m³/h</TableCell>
                                <TableCell className="text-xs">{n.at ? new Date(n.at).toLocaleTimeString(i18n.language) : '—'}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(n.avg_m3h, 2)} m³/h</TableCell>
                                <TableCell>{n.over_threshold && <Badge variant="destructive">{t('utility.water.over')}</Badge>}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
        </Card>
    );
}

export default function WaterPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [form, setForm] = useState({ name: '', inputs: '', outputs: '', threshold: '' });
    const districts = useQuery({ queryKey: ['water-districts', selectedOrgId], queryFn: utilityApi.districts, enabled: !!selectedOrgId });
    const create = useMutation({
        mutationFn: () => utilityApi.createDistrict({
            name: form.name, inputs: parseIds(form.inputs), outputs: parseIds(form.outputs),
            mnf_threshold_m3h: form.threshold === '' ? null : Number(form.threshold),
        }),
        onSuccess: () => {
            setForm({ name: '', inputs: '', outputs: '', threshold: '' });
            qc.invalidateQueries({ queryKey: ['water-districts'] });
            toast.success(t('utility.water.created'));
        },
        onError: e => toast.error(errorMessage(e)),
    });
    const valid = useMemo(() => form.name.trim() !== '' && parseIds(form.inputs).length > 0, [form]);
    if (!selectedOrgId) {
        return <div className="text-sm text-muted-foreground p-6">{t('utility.select_org')}</div>;
    }
    return (
        <div className="space-y-6">
            <div>
                <h1 className="text-2xl font-semibold tracking-tight flex items-center gap-2"><Droplets className="h-6 w-6" />{t('utility.water.title')}</h1>
                <p className="text-sm text-muted-foreground">{t('utility.water.subtitle')}</p>
            </div>
            {isAdmin && (
                <Card>
                    <CardHeader className="pb-2"><CardTitle className="text-base">{t('utility.water.new')}</CardTitle></CardHeader>
                    <CardContent className="grid gap-3 md:grid-cols-5 items-end">
                        <div><Label>{t('utility.water.name')}</Label><Input value={form.name} onChange={e => setForm({ ...form, name: e.target.value })} /></div>
                        <div><Label>{t('utility.water.inputs')}</Label><Input placeholder="12, 13" value={form.inputs} onChange={e => setForm({ ...form, inputs: e.target.value })} /></div>
                        <div><Label>{t('utility.water.outputs')}</Label><Input placeholder="14" value={form.outputs} onChange={e => setForm({ ...form, outputs: e.target.value })} /></div>
                        <div><Label>{t('utility.water.threshold_label')}</Label><Input type="number" value={form.threshold} onChange={e => setForm({ ...form, threshold: e.target.value })} /></div>
                        <Button onClick={() => create.mutate()} disabled={!valid || create.isPending}><Plus className="h-4 w-4 mr-1" />{t('utility.create')}</Button>
                    </CardContent>
                </Card>
            )}
            {(districts.data ?? []).length === 0 && !districts.isLoading && (
                <div className="text-sm text-muted-foreground">{t('utility.water.none')}</div>
            )}
            {(districts.data ?? []).map(d => <DistrictCard key={d.id} d={d} isAdmin={isAdmin} />)}
        </div>
    );
}
