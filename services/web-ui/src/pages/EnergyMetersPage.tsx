import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import ReactECharts from 'echarts-for-react';
import type { EChartsOption } from 'echarts';
import { BarChart3, GitFork, Pencil, Plus, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { Card, CardContent } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { sitesApi } from '@/api/sites';
import { areasApi } from '@/api/areas';
import { tagsApi } from '@/api/tags';
import { energyApi, flattenTree, type Meter } from '@/api/energy';
import { apiError, fmt } from '@/lib/energyFormat';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { PageHeader } from '@/components/ui/page-header';
import { EmptyState } from '@/components/ui/empty-state';
import { QueryState } from '@/components/ui/page-state';
import { DataTableToolbar } from '@/components/ui/data-table';
import { chartBase, themedAxis, useChartTheme } from '@/hooks/useChartTheme';
import { NativeSelect } from '@/components/ui/native-select';
import { formatClock } from '@/lib/historyFormat';

const CARRIERS = ['electricity', 'natural_gas', 'water', 'heat', 'compressed_air', 'steam'] as const;

const empty = (): Partial<Meter> => ({
    name: '', code: '', kind: 'general', carrier: 'electricity', mode: 'counter', multiplier: 1, parent_id: null, area_id: null,
    tag_id: null, power_tag_id: null, cost_center: '', contracted_kw: null, peak_threshold_kw: null, enabled: true, notes: '',
});

const numOrNull = (s: string): number | null => (s.trim() === '' || Number.isNaN(Number(s)) ? null : Number(s));

function ProfileDialog({ meter, onClose }: { meter: Meter; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    // Until one is chosen it is today at the meter's site, which the server knows.
    const [picked, setDay] = useState('');
    const ct = useChartTheme();
    const { data } = useQuery({ queryKey: ['energy-profile', meter.id, picked], queryFn: () => energyApi.profile(meter.id, picked || undefined) });
    const option = useMemo<EChartsOption>(() => {
        const pts = data?.points ?? [];
        const kw = meter.carrier === 'electricity';
        return {
            ...chartBase(ct),
            tooltip: { ...chartBase(ct).tooltip, trigger: 'axis' },
            grid: { left: 50, right: 16, top: 20, bottom: 30 },
            xAxis: themedAxis(ct, { type: 'category' as const, data: pts.map((p) => formatClock(Date.parse(p.start), data?.timezone ?? 'UTC', lang, 'minute')) }),
            yAxis: themedAxis(ct, { type: 'value' as const, name: kw ? 'kW' : '' }),
            series: [{ type: 'bar', data: pts.map((p) => (kw ? p.average_kw : p.quantity)), itemStyle: { color: ct.series[0] } }],
        };
    }, [data, meter, lang, ct]);
    const known = (data?.points ?? []).filter((p) => p.quantity !== null);
    return (
        <Dialog open onOpenChange={(v) => !v && onClose()}>
            <DialogContent className="max-w-4xl">
                <DialogHeader><DialogTitle>{t('energy.meters.profile')}, {meter.name}</DialogTitle></DialogHeader>
                <label className="grid gap-1 text-xs text-muted-foreground w-44">
                    {t('energy.meters.profile_day')}
                    <Input type="date" value={picked || (data?.day ?? '')} onChange={(e) => e.target.value && setDay(e.target.value)} />
                </label>
                <ReactECharts option={option} style={{ height: 320 }} notMerge />
                <p className="text-xs text-muted-foreground">{data?.timezone}, Σ {fmt(known.length > 0 ? known.reduce((s, p) => s + (p.quantity ?? 0), 0) : null, 2, lang)}</p>
            </DialogContent>
        </Dialog>
    );
}

export default function EnergyMetersPage() {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { user } = useAuthStore();
    const isAdmin = user?.role === 'admin';
    const { data: meters = [], isLoading, error, refetch } = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const [search, setSearch] = useState('');
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const { data: areas = [] } = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll() });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all'], queryFn: () => tagsApi.getAllTags() });
    const [edit, setEdit] = useState<Partial<Meter> | null>(null);
    const [profile, setProfile] = useState<Meter | null>(null);
    const flat = useMemo(() => {
        const all = flattenTree(meters);
        const q = search.trim().toLowerCase();
        return q ? all.filter(({ item: m }) => [m.name, m.code, m.cost_center].some((v) => v?.toLowerCase().includes(q))) : all;
    }, [meters, search]);
    const tagName = (id: number | null) => (id ? tags.find((x) => x.id === id)?.alias ?? `#${id}` : '—');
    const siteName = (id: number) => sites.find((s) => s.id === id)?.name ?? `#${id}`;

    const save = useMutation({
        mutationFn: (m: Partial<Meter>) => energyApi.saveMeter(m),
        onSuccess: () => {
            void qc.invalidateQueries({ queryKey: ['energy-meters'] });
            setEdit(null);
            toast.success(t('common.saved'));
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const remove = async (m: Meter) => {
        if (!(await confirmAction({ title: t('energy.meters.delete_confirm', { name: m.name }), destructive: true }))) return;
        try {
            await energyApi.deleteMeter(m.id);
            void qc.invalidateQueries({ queryKey: ['energy-meters'] });
        } catch (e) {
            const status = (e as { response?: { status?: number } })?.response?.status;
            toast.error(status === 409 ? t('energy.meters.in_use') : apiError(e));
        }
    };
    const set = (p: Partial<Meter>) => setEdit((cur) => ({ ...cur, ...p }));
    const parents = edit ? meters.filter((m) => m.id !== edit.id && m.site_id === edit.site_id && m.carrier === edit.carrier) : [];

    return (
        <div className="space-y-4">
            <PageHeader
                title={t('energy.meters.title')}
                icon={GitFork}
                description={t('energy.meters.subtitle')}
                breadcrumbs={[{ label: t('energy.title'), to: '/energy' }, { label: t('energy.meters.title') }]}
                actions={<>
                {isAdmin && (
                    <Button onClick={() => setEdit({ ...empty(), site_id: sites[0]?.id })}><Plus size={16} /> {t('energy.meters.add')}</Button>
                )}
                </>}
            />
            <DataTableToolbar search={search} onSearch={setSearch} searchPlaceholder={t('vx.meters.search')} />
            <QueryState isLoading={isLoading} error={error} onRetry={() => void refetch()} errorTitle={t('vx.meters.load_failed')}>
                {meters.length === 0 ? (
                    <EmptyState icon={GitFork} title={t('vx.energy.no_meters')} description={t('vx.energy.no_meters_hint')}
                        action={isAdmin ? <Button onClick={() => setEdit({ ...empty(), site_id: sites[0]?.id, kind: 'general' })}><Plus size={16} /> {t('vx.energy.create_tree')}</Button> : undefined} />
                ) : (
                <Card>
                    <CardContent className="p-0 overflow-x-auto">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('energy.meters.name')}</TableHead>
                                    <TableHead>{t('energy.meters.kind')}</TableHead>
                                    <TableHead>{t('energy.carrier')}</TableHead>
                                    <TableHead>{t('energy.site')}</TableHead>
                                    <TableHead>{t('energy.meters.tag')}</TableHead>
                                    <TableHead>{t('energy.meters.mode')}</TableHead>
                                    <TableHead>{t('energy.cost_center')}</TableHead>
                                    <TableHead className="text-right">{t('energy.meters.threshold_kw')}</TableHead>
                                    <TableHead />
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {flat.map(({ item: m, depth }) => (
                                    <TableRow key={m.id} className={m.enabled ? '' : 'opacity-50'}>
                                        <TableCell style={{ paddingLeft: 12 + depth * 20 }} className="font-medium">
                                            {depth > 0 && <span className="text-muted-foreground mr-1">└</span>}{m.name}
                                            {m.code && <span className="ml-2 text-xs text-muted-foreground">{m.code}</span>}
                                        </TableCell>
                                        <TableCell>{t(`energy.meters.kinds.${m.kind}`)}</TableCell>
                                        <TableCell>{t(`energy.carriers.${m.carrier}`)}</TableCell>
                                        <TableCell>{siteName(m.site_id)}</TableCell>
                                        <TableCell>{tagName(m.tag_id)}</TableCell>
                                        <TableCell className="text-xs">{t(`energy.meters.modes.${m.mode}`)}</TableCell>
                                        <TableCell>{m.cost_center}</TableCell>
                                        <TableCell className="text-right tabular-nums">{m.peak_threshold_kw ?? m.contracted_kw ?? ''}</TableCell>
                                        <TableCell className="text-right whitespace-nowrap">
                                            <Button variant="ghost" size="icon" className="size-8" title={t('energy.meters.profile')} aria-label={t('energy.meters.profile')} onClick={() => setProfile(m)}><BarChart3 size={16} /></Button>
                                            {isAdmin && (
                                                <>
                                                    <Button variant="ghost" size="icon" className="size-8" title={t('common.edit')} aria-label={t('common.edit')} onClick={() => setEdit({ ...m })}><Pencil size={16} /></Button>
                                                    <Button variant="ghost" size="icon" className="size-8" title={t('common.delete')} aria-label={t('common.delete')} onClick={() => void remove(m)}><Trash2 size={16} /></Button>
                                                </>
                                            )}
                                        </TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </CardContent>
                </Card>
                )}
            </QueryState>

            {edit && (
                <Dialog open onOpenChange={(v) => !v && setEdit(null)}>
                    <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
                        <DialogHeader><DialogTitle>{edit.id ? t('energy.meters.edit') : t('energy.meters.add')}</DialogTitle></DialogHeader>
                        <div className="grid gap-3 md:grid-cols-2">
                            <div className="grid gap-1"><Label>{t('energy.meters.name')}</Label><Input value={edit.name ?? ''} onChange={(e) => set({ name: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.meters.code')}</Label><Input value={edit.code ?? ''} onChange={(e) => set({ code: e.target.value })} /></div>
                            <div className="grid gap-1">
                                <Label>{t('energy.site')}</Label>
                                <NativeSelect value={edit.site_id ?? ''} onChange={(e) => set({ site_id: Number(e.target.value), area_id: null, parent_id: null })}>
                                    {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.meters.area')}</Label>
                                <NativeSelect value={edit.area_id ?? ''} onChange={(e) => set({ area_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.meters.no_area')}</option>
                                    {areas.filter((a) => a.site_id === edit.site_id).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.carrier')}</Label>
                                <NativeSelect value={edit.carrier} onChange={(e) => set({ carrier: e.target.value as Meter['carrier'], parent_id: null })}>
                                    {CARRIERS.map((c) => <option key={c} value={c}>{t(`energy.carriers.${c}`)}</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.meters.kind')}</Label>
                                <NativeSelect value={edit.kind} onChange={(e) => set({ kind: e.target.value as Meter['kind'] })}>
                                    {(['general', 'sub', 'virtual'] as const).map((k) => <option key={k} value={k}>{t(`energy.meters.kinds.${k}`)}</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.meters.parent')}</Label>
                                <NativeSelect value={edit.parent_id ?? ''} onChange={(e) => set({ parent_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.meters.no_parent')}</option>
                                    {parents.map((m) => <option key={m.id} value={m.id}>{m.name}</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.meters.tag')}</Label>
                                <NativeSelect value={edit.tag_id ?? ''} onChange={(e) => set({ tag_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.meters.no_tag')}</option>
                                    {tags.map((x) => <option key={x.id} value={x.id}>{x.alias ?? x.code} (#{x.id})</option>)}
                                </NativeSelect>
                            </div>
                            <div className="grid gap-1">
                                <Label>{t('energy.meters.mode')}</Label>
                                <NativeSelect value={edit.mode} onChange={(e) => set({ mode: e.target.value as Meter['mode'] })}>
                                    {(['counter', 'power'] as const).map((k) => <option key={k} value={k}>{t(`energy.meters.modes.${k}`)}</option>)}
                                </NativeSelect>
                                <p className="text-xs text-muted-foreground">{t('vx.meters.mode_hint')}</p>
                            </div>
                            <div className="grid gap-1"><Label>{t('energy.meters.multiplier')}</Label>
                                <Input type="number" step="any" value={edit.multiplier ?? 1} onChange={(e) => set({ multiplier: Number(e.target.value) })} />
                                <p className="text-xs text-muted-foreground">{t('vx.meters.multiplier_hint')}</p></div>
                            <div className="grid gap-1"><Label>{t('energy.cost_center')}</Label><Input value={edit.cost_center ?? ''} onChange={(e) => set({ cost_center: e.target.value })} /></div>
                            {edit.carrier === 'electricity' && (
                                <>
                                    <div className="grid gap-1">
                                        <Label>{t('energy.meters.power_tag')}</Label>
                                        <NativeSelect value={edit.power_tag_id ?? ''} onChange={(e) => set({ power_tag_id: numOrNull(e.target.value) })}>
                                            <option value="">{t('energy.meters.no_tag')}</option>
                                            {tags.map((x) => <option key={x.id} value={x.id}>{x.alias ?? x.code} (#{x.id})</option>)}
                                        </NativeSelect>
                                    </div>
                                    <div className="grid gap-1"><Label>{t('energy.meters.contracted_kw')}</Label>
                                        <Input type="number" step="any" value={edit.contracted_kw ?? ''} onChange={(e) => set({ contracted_kw: numOrNull(e.target.value) })} /></div>
                                    <div className="grid gap-1"><Label>{t('energy.meters.threshold_kw')}</Label>
                                        <Input type="number" step="any" value={edit.peak_threshold_kw ?? ''} onChange={(e) => set({ peak_threshold_kw: numOrNull(e.target.value) })} /></div>
                                </>
                            )}
                            <label className="flex items-center gap-2 text-sm">
                                <Switch checked={edit.enabled ?? true} onCheckedChange={(v) => set({ enabled: v })} /> {t('energy.meters.enabled')}
                            </label>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.meters.notes')}</Label>
                                <Textarea rows={2} value={edit.notes ?? ''} onChange={(e) => set({ notes: e.target.value })} /></div>
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                            <Button disabled={save.isPending} onClick={() => save.mutate(edit)}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
            {profile && <ProfileDialog meter={profile} onClose={() => setProfile(null)} />}
        </div>
    );
}
