import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, RefreshCw, RotateCcw, SlidersHorizontal, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { Card, CardContent } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { sitesApi } from '@/api/sites';
import { tagsApi } from '@/api/tags';
import { reportsApi } from '@/api/reports';
import {
    energyApi, type Baseline, type EnergySettings, type EnPI, type Factor, type Tariff, type Variable,
} from '@/api/energy';
import { apiError, fmt, selectClass } from '@/lib/energyFormat';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { EmptyState } from '@/components/ui/empty-state';
import { SaveBar, SettingsField } from '@/components/settings/SettingsForm';

const CARRIERS = ['electricity', 'natural_gas', 'water', 'heat', 'compressed_air', 'steam'] as const;
const numOrNull = (s: string): number | null => (s.trim() === '' || Number.isNaN(Number(s)) ? null : Number(s));
const today = () => new Date().toISOString().slice(0, 10);

function useCalendars() {
    const { data } = useQuery({ queryKey: ['report-calendars'], queryFn: reportsApi.calendars });
    const options: { value: string; label: string; bands: string[] }[] = [];
    for (const [k, p] of Object.entries(data?.presets ?? {})) options.push({ value: k, label: p.name, bands: p.calendar.bands.map((b) => b.key) });
    for (const c of data?.calendars ?? []) options.push({ value: `calendar:${c.id}`, label: c.name, bands: c.definition.bands.map((b) => b.key) });
    return options;
}

function TariffsTab({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { data: tariffs = [] } = useQuery({ queryKey: ['energy-tariffs'], queryFn: energyApi.tariffs });
    const { data: sites = [] } = useQuery({ queryKey: ['sites'], queryFn: () => sitesApi.getAll() });
    const calendars = useCalendars();
    const [edit, setEdit] = useState<Tariff | null>(null);
    const bands = calendars.find((c) => c.value === edit?.calendar)?.bands ?? Object.keys(edit?.prices ?? {});
    const save = useMutation({
        mutationFn: (x: Tariff) => energyApi.saveTariff(x),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['energy-tariffs'] }); setEdit(null); toast.success(t('common.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    return (
        <Card>
            <CardContent className="p-0">
                {admin && (
                    <div className="p-3 border-b">
                        <Button size="sm" className="gap-1" onClick={() => setEdit({ name: '', site_id: null, carrier: 'electricity', calendar: 'it-arera-f123', valid_from: '', valid_to: '', prices: {}, fixed_per_unit: 0, currency: 'EUR' })}>
                            <Plus size={14} /> {t('energy.settings.tariff')}
                        </Button>
                    </div>
                )}
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('energy.meters.name')}</TableHead>
                            <TableHead>{t('energy.carrier')}</TableHead>
                            <TableHead>{t('energy.site')}</TableHead>
                            <TableHead>{t('energy.settings.calendar')}</TableHead>
                            <TableHead>{t('energy.settings.prices')}</TableHead>
                            <TableHead>{t('energy.settings.valid_from')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {tariffs.map((x) => (
                            <TableRow key={x.id}>
                                <TableCell className="font-medium">{x.name}</TableCell>
                                <TableCell>{t(`energy.carriers.${x.carrier}`)}</TableCell>
                                <TableCell>{x.site_id ? sites.find((s) => s.id === x.site_id)?.name : t('energy.settings.all_sites')}</TableCell>
                                <TableCell>{calendars.find((c) => c.value === x.calendar)?.label ?? x.calendar}</TableCell>
                                <TableCell className="tabular-nums text-xs">
                                    {Object.entries(x.prices).map(([k, v]) => `${k} ${fmt(v, 4, lang)}`).join(' · ')}
                                    {x.fixed_per_unit > 0 && ` + ${fmt(x.fixed_per_unit, 4, lang)}`}
                                </TableCell>
                                <TableCell className="text-xs">{x.valid_from || '…'} → {x.valid_to || '…'}</TableCell>
                                <TableCell className="text-right whitespace-nowrap">
                                    {admin && (
                                        <>
                                            <Button variant="ghost" size="icon" className="size-7" onClick={() => setEdit({ ...x })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" onClick={async () => {
                                                if (!(await confirmAction({ title: `${t('common.delete')} ${x.name}?`, destructive: true }))) return;
                                                await energyApi.deleteTariff(x.id as number);
                                                void qc.invalidateQueries({ queryKey: ['energy-tariffs'] });
                                            }}><Trash2 size={14} /></Button>
                                        </>
                                    )}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
                {tariffs.length === 0 && (
                    <EmptyState icon={SlidersHorizontal} title={t('settingsUx.energy.no_tariffs')} description={t('settingsUx.energy.no_tariffs_desc')} />
                )}
            </CardContent>
            {edit && (
                <Dialog open onOpenChange={(v) => !v && setEdit(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader><DialogTitle>{t('energy.settings.tariff')}</DialogTitle></DialogHeader>
                        <div className="grid gap-3 md:grid-cols-2">
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.meters.name')}</Label><Input value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.carrier')}</Label>
                                <select className={selectClass} value={edit.carrier} onChange={(e) => setEdit({ ...edit, carrier: e.target.value as Tariff['carrier'] })}>
                                    {CARRIERS.map((c) => <option key={c} value={c}>{t(`energy.carriers.${c}`)}</option>)}
                                </select></div>
                            <div className="grid gap-1"><Label>{t('energy.site')}</Label>
                                <select className={selectClass} value={edit.site_id ?? ''} onChange={(e) => setEdit({ ...edit, site_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.settings.all_sites')}</option>
                                    {sites.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
                                </select></div>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.settings.calendar')}</Label>
                                <select className={selectClass} value={edit.calendar} onChange={(e) => setEdit({ ...edit, calendar: e.target.value })}>
                                    {calendars.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                                </select></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.valid_from')}</Label><Input type="date" value={edit.valid_from} onChange={(e) => setEdit({ ...edit, valid_from: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.valid_to')}</Label><Input type="date" value={edit.valid_to} onChange={(e) => setEdit({ ...edit, valid_to: e.target.value })} /></div>
                            <div className="md:col-span-2 grid gap-1">
                                <Label>{t('energy.settings.prices')}</Label>
                                <div className="flex flex-wrap gap-2">
                                    {bands.map((b) => (
                                        <label key={b} className="grid gap-1 text-xs w-28">{b}
                                            <Input type="number" step="any" value={edit.prices[b] ?? ''} onChange={(e) => {
                                                const prices = { ...edit.prices };
                                                const v = numOrNull(e.target.value);
                                                if (v === null) delete prices[b]; else prices[b] = v;
                                                setEdit({ ...edit, prices });
                                            }} />
                                        </label>
                                    ))}
                                </div>
                            </div>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.settings.fixed')}</Label>
                                <Input type="number" step="any" value={edit.fixed_per_unit} onChange={(e) => setEdit({ ...edit, fixed_per_unit: Number(e.target.value) })} /></div>
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                            <Button disabled={save.isPending} onClick={() => save.mutate(edit)}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </Card>
    );
}

function FactorsTab({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { data: factors = [] } = useQuery({ queryKey: ['energy-factors'], queryFn: energyApi.factors });
    const [edit, setEdit] = useState<Factor | null>(null);
    const save = useMutation({
        mutationFn: (f: Factor) => energyApi.saveFactor(f),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['energy-factors'] }); setEdit(null); },
        onError: (e) => toast.error(apiError(e)),
    });
    const field = (k: keyof Factor, label: string) => (
        <div className="grid gap-1"><Label>{label}</Label>
            <Input type="number" step="any" value={(edit?.[k] as number | null | undefined) ?? ''}
                onChange={(e) => edit && setEdit({ ...edit, [k]: numOrNull(e.target.value) ?? (k === 'co2_market_kg' ? null : 0) })} /></div>
    );
    return (
        <Card>
            <CardContent className="p-0 overflow-x-auto">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('energy.carrier')}</TableHead>
                            <TableHead>{t('energy.settings.factor_year')}</TableHead>
                            <TableHead className="text-right">kWh/u</TableHead>
                            <TableHead className="text-right">fP</TableHead>
                            <TableHead className="text-right">TEP/u</TableHead>
                            <TableHead className="text-right">kg CO₂/u (loc.)</TableHead>
                            <TableHead className="text-right">kg CO₂/u (mkt)</TableHead>
                            <TableHead>{t('energy.settings.scope')}</TableHead>
                            <TableHead>{t('energy.settings.source')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {factors.map((f) => (
                            <TableRow key={f.id}>
                                <TableCell>{t(`energy.carriers.${f.carrier}`)}</TableCell>
                                <TableCell>{f.year} <span className="text-xs text-muted-foreground">{f.org_id ? t('energy.settings.own') : t('energy.settings.default')}</span></TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(f.kwh_per_unit, 3, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(f.primary_factor, 2, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(f.tep_per_unit, 6, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(f.co2_location_kg, 4, lang)}</TableCell>
                                <TableCell className="text-right tabular-nums">{fmt(f.co2_market_kg, 4, lang)}</TableCell>
                                <TableCell>{f.scope}</TableCell>
                                <TableCell className="text-xs text-muted-foreground max-w-md">{f.source}</TableCell>
                                <TableCell className="whitespace-nowrap">
                                    {admin && (
                                        <>
                                            <Button variant="ghost" size="sm" onClick={() => setEdit({ ...f, id: undefined })}>{t('energy.settings.override')}</Button>
                                            {f.org_id && (
                                                <Button variant="ghost" size="icon" className="size-7" title={t('energy.settings.reset')}
                                                    onClick={async () => { await energyApi.deleteFactor(f.id as number); void qc.invalidateQueries({ queryKey: ['energy-factors'] }); }}>
                                                    <RotateCcw size={14} />
                                                </Button>
                                            )}
                                        </>
                                    )}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
            {edit && (
                <Dialog open onOpenChange={(v) => !v && setEdit(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader><DialogTitle>{t(`energy.carriers.${edit.carrier}`)} · {edit.year}</DialogTitle></DialogHeader>
                        <div className="grid gap-3 md:grid-cols-2">
                            <div className="grid gap-1"><Label>{t('energy.settings.factor_year')}</Label>
                                <Input type="number" value={edit.year} onChange={(e) => setEdit({ ...edit, year: Number(e.target.value) })} /></div>
                            {field('kwh_per_unit', t('energy.settings.kwh_per_unit'))}
                            {field('primary_factor', t('energy.settings.primary_factor'))}
                            {field('tep_per_unit', t('energy.settings.tep_per_unit'))}
                            {field('co2_location_kg', t('energy.settings.co2_location'))}
                            {field('co2_market_kg', t('energy.settings.co2_market'))}
                            <div className="grid gap-1"><Label>{t('energy.settings.scope')}</Label>
                                <select className={selectClass} value={edit.scope} onChange={(e) => setEdit({ ...edit, scope: Number(e.target.value) })}>
                                    {[0, 1, 2].map((s) => <option key={s} value={s}>{s}</option>)}
                                </select></div>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.settings.source')}</Label>
                                <Textarea rows={3} value={edit.source} onChange={(e) => setEdit({ ...edit, source: e.target.value })} /></div>
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                            <Button onClick={() => save.mutate(edit)}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </Card>
    );
}

function VariablesTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: vars = [] } = useQuery({ queryKey: ['energy-variables'], queryFn: energyApi.variables });
    const { data: tags = [] } = useQuery({ queryKey: ['tags-all'], queryFn: () => tagsApi.getAllTags() });
    const [edit, setEdit] = useState<Variable | null>(null);
    const [values, setValues] = useState<{ id: number; text: string } | null>(null);
    const save = useMutation({
        mutationFn: (v: Variable) => energyApi.saveVariable(v),
        onSuccess: () => { void qc.invalidateQueries({ queryKey: ['energy-variables'] }); setEdit(null); },
        onError: (e) => toast.error(apiError(e)),
    });
    const putValues = async () => {
        if (!values) return;
        const rows = values.text.split('\n').map((l) => l.trim()).filter(Boolean).map((l) => {
            const [day, v] = l.split(/[\s;,]+/);
            return { day, value: Number(String(v).replace(',', '.')) };
        });
        try {
            await energyApi.putValues(values.id, rows);
            setValues(null);
            toast.success(t('common.saved'));
        } catch (e) {
            toast.error(apiError(e));
        }
    };
    return (
        <Card>
            <CardContent className="p-0">
                {admin && (
                    <div className="p-3 border-b">
                        <Button size="sm" className="gap-1" onClick={() => setEdit({ name: '', unit: '', source: 'manual', tag_id: null, aggregate: 'delta', base_temp: null })}>
                            <Plus size={14} /> {t('energy.settings.variable')}
                        </Button>
                    </div>
                )}
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('energy.meters.name')}</TableHead>
                            <TableHead>{t('energy.settings.unit')}</TableHead>
                            <TableHead>{t('energy.settings.source_kind')}</TableHead>
                            <TableHead>{t('energy.meters.tag')}</TableHead>
                            <TableHead />
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {vars.map((v) => (
                            <TableRow key={v.id}>
                                <TableCell className="font-medium">{v.name}</TableCell>
                                <TableCell>{v.unit}</TableCell>
                                <TableCell>{t(`energy.settings.sources.${v.source}`)}{v.base_temp !== null && ` (${v.base_temp} °C)`}</TableCell>
                                <TableCell>{v.tag_id ? tags.find((x) => x.id === v.tag_id)?.alias ?? `#${v.tag_id}` : '—'}</TableCell>
                                <TableCell className="text-right whitespace-nowrap">
                                    {admin && (
                                        <>
                                            {v.source === 'manual' && <Button variant="ghost" size="sm" onClick={() => setValues({ id: v.id as number, text: `${today()} ` })}>{t('energy.settings.values')}</Button>}
                                            <Button variant="ghost" size="icon" className="size-7" onClick={() => setEdit({ ...v })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" onClick={async () => {
                                                if (!(await confirmAction({ title: `${t('common.delete')} ${v.name}?`, destructive: true }))) return;
                                                await energyApi.deleteVariable(v.id as number);
                                                void qc.invalidateQueries({ queryKey: ['energy-variables'] });
                                            }}><Trash2 size={14} /></Button>
                                        </>
                                    )}
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
            {edit && (
                <Dialog open onOpenChange={(v) => !v && setEdit(null)}>
                    <DialogContent className="max-w-lg">
                        <DialogHeader><DialogTitle>{t('energy.settings.variable')}</DialogTitle></DialogHeader>
                        <div className="grid gap-3">
                            <div className="grid gap-1"><Label>{t('energy.meters.name')}</Label><Input value={edit.name} onChange={(e) => setEdit({ ...edit, name: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.unit')}</Label><Input value={edit.unit} onChange={(e) => setEdit({ ...edit, unit: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.source_kind')}</Label>
                                <select className={selectClass} value={edit.source} onChange={(e) => setEdit({ ...edit, source: e.target.value as Variable['source'] })}>
                                    {(['manual', 'tag', 'hdd', 'cdd'] as const).map((s) => <option key={s} value={s}>{t(`energy.settings.sources.${s}`)}</option>)}
                                </select></div>
                            {edit.source !== 'manual' && (
                                <div className="grid gap-1"><Label>{t('energy.meters.tag')}</Label>
                                    <select className={selectClass} value={edit.tag_id ?? ''} onChange={(e) => setEdit({ ...edit, tag_id: numOrNull(e.target.value) })}>
                                        <option value="">{t('energy.meters.no_tag')}</option>
                                        {tags.map((x) => <option key={x.id} value={x.id}>{x.alias ?? x.code} (#{x.id})</option>)}
                                    </select></div>
                            )}
                            {edit.source === 'tag' && (
                                <div className="grid gap-1"><Label>{t('energy.settings.aggregate')}</Label>
                                    <select className={selectClass} value={edit.aggregate} onChange={(e) => setEdit({ ...edit, aggregate: e.target.value })}>
                                        {['delta', 'integral', 'avg', 'sum', 'max', 'min', 'last'].map((a) => <option key={a} value={a}>{a}</option>)}
                                    </select></div>
                            )}
                            {(edit.source === 'hdd' || edit.source === 'cdd') && (
                                <div className="grid gap-1"><Label>{t('energy.settings.base_temp')}</Label>
                                    <Input type="number" step="any" value={edit.base_temp ?? ''} onChange={(e) => setEdit({ ...edit, base_temp: numOrNull(e.target.value) })} /></div>
                            )}
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setEdit(null)}>{t('common.cancel')}</Button>
                            <Button onClick={() => save.mutate(edit)}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
            {values && (
                <Dialog open onOpenChange={(v) => !v && setValues(null)}>
                    <DialogContent className="max-w-md">
                        <DialogHeader><DialogTitle>{t('energy.settings.values')}</DialogTitle></DialogHeader>
                        <p className="text-xs text-muted-foreground">{t('energy.settings.values_hint')}</p>
                        <Textarea rows={8} className="font-mono" value={values.text} onChange={(e) => setValues({ ...values, text: e.target.value })} />
                        <DialogFooter>
                            <Button variant="outline" onClick={() => setValues(null)}>{t('common.cancel')}</Button>
                            <Button onClick={() => void putValues()}>{t('common.save')}</Button>
                        </DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </Card>
    );
}

function EnPITab({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language?.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const { data: enpis = [] } = useQuery({ queryKey: ['energy-enpis'], queryFn: energyApi.enpis });
    const { data: baselines = [] } = useQuery({ queryKey: ['energy-baselines'], queryFn: energyApi.baselines });
    const { data: meters = [] } = useQuery({ queryKey: ['energy-meters'], queryFn: energyApi.meters });
    const { data: vars = [] } = useQuery({ queryKey: ['energy-variables'], queryFn: energyApi.variables });
    const [enpi, setEnpi] = useState<EnPI | null>(null);
    const [bl, setBl] = useState<Baseline | null>(null);
    const toggle = (ids: number[], id: number) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);
    const refresh = () => {
        void qc.invalidateQueries({ queryKey: ['energy-enpis'] });
        void qc.invalidateQueries({ queryKey: ['energy-baselines'] });
    };
    const saveEnPI = async () => {
        if (!enpi) return;
        try { await energyApi.saveEnPI(enpi); setEnpi(null); refresh(); } catch (e) { toast.error(apiError(e)); }
    };
    const saveBl = async () => {
        if (!bl) return;
        try {
            const out = await energyApi.saveBaseline(bl);
            setBl(null);
            refresh();
            if (out.accepted) toast.success(t('energy.settings.accepted')); else toast.warning(`${t('energy.settings.rejected')}: ${out.reason}`);
        } catch (e) { toast.error(apiError(e)); }
    };
    const meterChecks = (ids: number[], set: (ids: number[]) => void) => (
        <div className="flex flex-wrap gap-2 max-h-40 overflow-y-auto">
            {meters.map((m) => (
                <label key={m.id} className="flex items-center gap-1 text-sm border rounded px-2 py-1">
                    <input type="checkbox" checked={ids.includes(m.id)} onChange={() => set(toggle(ids, m.id))} /> {m.name}
                </label>
            ))}
        </div>
    );
    return (
        <div className="space-y-4">
            <Card>
                <CardContent className="p-0">
                    {admin && <div className="p-3 border-b"><Button size="sm" className="gap-1" onClick={() => setEnpi({ name: '', description: '', meter_ids: [], variable_id: null, unit: '', baseline_id: null })}><Plus size={14} /> {t('energy.settings.enpi')}</Button></div>}
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('energy.settings.enpi')}</TableHead><TableHead>{t('energy.settings.enpi_meters')}</TableHead>
                            <TableHead>{t('energy.settings.enpi_variable')}</TableHead><TableHead>{t('energy.baseline')}</TableHead><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {enpis.map((e) => (
                                <TableRow key={e.id}>
                                    <TableCell className="font-medium">{e.name} <span className="text-xs text-muted-foreground">{e.unit}</span></TableCell>
                                    <TableCell className="text-xs">{e.meter_ids.map((id) => meters.find((m) => m.id === id)?.name ?? `#${id}`).join(', ')}</TableCell>
                                    <TableCell>{vars.find((v) => v.id === e.variable_id)?.name ?? '—'}</TableCell>
                                    <TableCell>{baselines.find((b) => b.id === e.baseline_id)?.name ?? '—'}</TableCell>
                                    <TableCell className="text-right whitespace-nowrap">{admin && (
                                        <>
                                            <Button variant="ghost" size="icon" className="size-7" onClick={() => setEnpi({ ...e })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" aria-label={t('common.delete')} onClick={async () => {
                                                if (!(await confirmAction({ title: `${t('common.delete')} ${e.name}?`, destructive: true }))) return;
                                                try { await energyApi.deleteEnPI(e.id as number); refresh(); } catch (err) { toast.error(apiError(err)); }
                                            }}><Trash2 size={14} /></Button>
                                        </>
                                    )}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            <Card>
                <CardContent className="p-0">
                    {admin && <div className="p-3 border-b"><Button size="sm" className="gap-1" onClick={() => setBl({ name: '', meter_ids: [], variable_ids: [], train_from: '', train_to: '', report_from: '' })}><Plus size={14} /> {t('energy.baseline')}</Button></div>}
                    <Table>
                        <TableHeader><TableRow>
                            <TableHead>{t('energy.baseline')}</TableHead><TableHead>{t('energy.settings.train_from')}</TableHead>
                            <TableHead>{t('energy.settings.model')}</TableHead><TableHead>R²</TableHead><TableHead>CV(RMSE)</TableHead><TableHead /><TableHead />
                        </TableRow></TableHeader>
                        <TableBody>
                            {baselines.map((b) => (
                                <TableRow key={b.id}>
                                    <TableCell className="font-medium">{b.name}</TableCell>
                                    <TableCell className="text-xs">{b.train_from} → {b.train_to} · {t('energy.settings.report_from')} {b.report_from}</TableCell>
                                    <TableCell className="text-xs tabular-nums">{b.model ? `${fmt(b.model.intercept, 2, lang)} ${b.model.coef.map((c, i) => `+ ${fmt(c, 3, lang)}·${vars.find((v) => v.id === b.variable_ids[i])?.name ?? 'x' + (i + 1)}`).join(' ')} (n ${b.model.n})` : b.reason}</TableCell>
                                    <TableCell className="tabular-nums">{fmt(b.model?.r2, 3, lang)}</TableCell>
                                    <TableCell className="tabular-nums">{b.model ? `${fmt(b.model.cv_rmse * 100, 1, lang)} %` : '—'}</TableCell>
                                    <TableCell className={b.accepted ? 'text-status-good' : 'text-status-warning'}>{b.accepted ? t('energy.settings.accepted') : t('energy.settings.rejected')}</TableCell>
                                    <TableCell className="text-right whitespace-nowrap">{admin && (
                                        <>
                                            <Button variant="ghost" size="icon" className="size-7" title={t('energy.settings.refit')} onClick={() => setBl({ ...b })}><Pencil size={14} /></Button>
                                            <Button variant="ghost" size="icon" className="size-7" aria-label={t('common.delete')} onClick={async () => {
                                                if (!(await confirmAction({ title: `${t('common.delete')} ${b.name}?`, destructive: true }))) return;
                                                try { await energyApi.deleteBaseline(b.id as number); refresh(); } catch (err) { toast.error(apiError(err)); }
                                            }}><Trash2 size={14} /></Button>
                                        </>
                                    )}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            {enpi && (
                <Dialog open onOpenChange={(v) => !v && setEnpi(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader><DialogTitle>{t('energy.settings.enpi')}</DialogTitle></DialogHeader>
                        <div className="grid gap-3">
                            <div className="grid gap-1"><Label>{t('energy.meters.name')}</Label><Input value={enpi.name} onChange={(e) => setEnpi({ ...enpi, name: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.enpi_meters')}</Label>{meterChecks(enpi.meter_ids, (ids) => setEnpi({ ...enpi, meter_ids: ids }))}</div>
                            <div className="grid gap-1"><Label>{t('energy.settings.enpi_variable')}</Label>
                                <select className={selectClass} value={enpi.variable_id ?? ''} onChange={(e) => setEnpi({ ...enpi, variable_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.settings.none')}</option>
                                    {vars.map((v) => <option key={v.id} value={v.id}>{v.name}</option>)}
                                </select></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.unit')}</Label><Input value={enpi.unit} placeholder="kWh/pz" onChange={(e) => setEnpi({ ...enpi, unit: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.baseline')}</Label>
                                <select className={selectClass} value={enpi.baseline_id ?? ''} onChange={(e) => setEnpi({ ...enpi, baseline_id: numOrNull(e.target.value) })}>
                                    <option value="">{t('energy.settings.none')}</option>
                                    {baselines.map((b) => <option key={b.id} value={b.id}>{b.name}</option>)}
                                </select></div>
                        </div>
                        <DialogFooter><Button variant="outline" onClick={() => setEnpi(null)}>{t('common.cancel')}</Button><Button onClick={() => void saveEnPI()}>{t('common.save')}</Button></DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
            {bl && (
                <Dialog open onOpenChange={(v) => !v && setBl(null)}>
                    <DialogContent className="max-w-xl">
                        <DialogHeader><DialogTitle>{t('energy.baseline')}</DialogTitle></DialogHeader>
                        <div className="grid gap-3 md:grid-cols-2">
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.meters.name')}</Label><Input value={bl.name} onChange={(e) => setBl({ ...bl, name: e.target.value })} /></div>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.settings.enpi_meters')}</Label>{meterChecks(bl.meter_ids, (ids) => setBl({ ...bl, meter_ids: ids }))}</div>
                            <div className="grid gap-1 md:col-span-2"><Label>{t('energy.settings.variables')}</Label>
                                <div className="flex flex-wrap gap-2">
                                    {vars.map((v) => (
                                        <label key={v.id} className="flex items-center gap-1 text-sm border rounded px-2 py-1">
                                            <input type="checkbox" checked={bl.variable_ids.includes(v.id as number)} onChange={() => setBl({ ...bl, variable_ids: toggle(bl.variable_ids, v.id as number) })} /> {v.name}
                                        </label>
                                    ))}
                                </div></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.train_from')}</Label><Input type="date" value={bl.train_from} onChange={(e) => setBl({ ...bl, train_from: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.train_to')}</Label><Input type="date" value={bl.train_to} onChange={(e) => setBl({ ...bl, train_to: e.target.value })} /></div>
                            <div className="grid gap-1"><Label>{t('energy.settings.report_from')}</Label><Input type="date" value={bl.report_from} onChange={(e) => setBl({ ...bl, report_from: e.target.value })} /></div>
                        </div>
                        <DialogFooter><Button variant="outline" onClick={() => setBl(null)}>{t('common.cancel')}</Button><Button onClick={() => void saveBl()}>{t('common.save')}</Button></DialogFooter>
                    </DialogContent>
                </Dialog>
            )}
        </div>
    );
}

function GeneralTab({ admin }: { admin: boolean }) {
    const { data } = useQuery({ queryKey: ['energy-settings'], queryFn: energyApi.settings });
    if (!data) return null;
    return <GeneralForm admin={admin} initial={data} />;
}

function GeneralForm({ admin, initial }: { admin: boolean; initial: EnergySettings }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const calendars = useCalendars();
    const [s, setS] = useState<EnergySettings>(initial);
    const [from, setFrom] = useState(() => new Date(Date.now() - 30 * 86400_000).toISOString().slice(0, 10));
    const [to, setTo] = useState(today);
    const [busy, setBusy] = useState(false);
    const [saving, setSaving] = useState(false);
    // Seed again when the saved settings change (after a save, another tab).
    const [seeded, setSeeded] = useState(initial);
    if (seeded !== initial) {
        setSeeded(initial);
        setS(initial);
    }
    const dirty = JSON.stringify(s) !== JSON.stringify(initial);
    const errors: Partial<Record<keyof EnergySettings, string>> = {};
    if (!(s.r2_min >= 0 && s.r2_min <= 1)) errors.r2_min = t('settingsUx.energy.err_r2');
    if (!(s.cv_rmse_max > 0)) errors.cv_rmse_max = t('settingsUx.energy.err_positive');
    if (!(s.peak_min_elapsed_s >= 0) || !Number.isInteger(s.peak_min_elapsed_s)) errors.peak_min_elapsed_s = t('settingsUx.energy.err_seconds');
    for (const k of ['hdd_base', 'cdd_base'] as const) if (!Number.isFinite(s[k])) errors[k] = t('settingsUx.energy.err_number');
    const valid = Object.keys(errors).length === 0;
    const save = async () => {
        if (!valid) return;
        setSaving(true);
        try {
            await energyApi.saveSettings(s);
            void qc.invalidateQueries({ queryKey: ['energy-settings'] });
            toast.success(t('settingsUx.energy.saved'));
        } catch (e) {
            toast.error(apiError(e));
        } finally {
            setSaving(false);
        }
    };
    const num = (k: keyof EnergySettings, label: string, help: string, step = 'any') => (
        <SettingsField id={`en-${k}`} label={label} help={help}>
            <Input id={`en-${k}`} type="number" step={step} disabled={!admin} className="max-w-[10rem]" aria-invalid={!!errors[k]}
                value={Number.isFinite(s[k] as number) ? (s[k] as number) : ''}
                onChange={(e) => setS({ ...s, [k]: e.target.value === '' ? NaN : Number(e.target.value) })} />
            {errors[k] && <p className="mt-1 text-xs text-destructive" role="alert">{errors[k]}</p>}
        </SettingsField>
    );
    return (
        <div className="grid gap-6">
            <SettingsCard title={t('settingsUx.energy.general_title')} description={t('settingsUx.energy.general_desc')}
                footer={admin ? <SaveBar className="w-full" dirty={dirty} valid={valid} saving={saving}
                    onSave={() => void save()} onReset={() => setS(initial)} /> : undefined}>
                <div className="divide-y">
                    <SettingsField id="en-calendar" label={t('energy.settings.default_calendar')} help={t('settingsUx.energy.calendar_help')}>
                        <select id="en-calendar" className={selectClass + ' max-w-sm'} disabled={!admin} value={s.calendar} onChange={(e) => setS({ ...s, calendar: e.target.value })}>
                            {calendars.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                        </select>
                    </SettingsField>
                    {num('hdd_base', t('energy.settings.hdd_base'), t('settingsUx.energy.hdd_help'))}
                    {num('cdd_base', t('energy.settings.cdd_base'), t('settingsUx.energy.cdd_help'))}
                    {num('r2_min', t('energy.settings.r2_min'), t('settingsUx.energy.r2_help'))}
                    {num('cv_rmse_max', t('energy.settings.cv_max'), t('settingsUx.energy.cv_help'))}
                    <SettingsField id="en-peak" label={t('energy.settings.peak_enabled')} help={t('settingsUx.energy.peak_help')}>
                        <Switch id="en-peak" disabled={!admin} checked={s.peak_enabled} onCheckedChange={(v) => setS({ ...s, peak_enabled: v })} />
                    </SettingsField>
                    {num('peak_min_elapsed_s', t('energy.settings.peak_min_elapsed'), t('settingsUx.energy.peak_elapsed_help'), '1')}
                </div>
            </SettingsCard>
            {admin && (
                <Card>
                    <CardContent className="p-4 grid gap-3">
                        <h3 className="font-semibold">{t('energy.settings.backfill')}</h3>
                        <p className="text-sm text-muted-foreground">{t('energy.settings.backfill_hint')}</p>
                        <div className="flex flex-wrap gap-2 items-end">
                            <label className="grid gap-1 text-xs">{t('energy.from')}<Input type="date" value={from} onChange={(e) => setFrom(e.target.value)} /></label>
                            <label className="grid gap-1 text-xs">{t('energy.settings.valid_to')}<Input type="date" value={to} onChange={(e) => setTo(e.target.value)} /></label>
                            <Button className="gap-1" disabled={busy} onClick={async () => {
                                setBusy(true);
                                try {
                                    const r = await energyApi.backfill(from, to);
                                    toast.success(t('energy.settings.backfill_done', { days: r.days, rows: r.rows }));
                                    void qc.invalidateQueries();
                                } catch (e) { toast.error(apiError(e)); } finally { setBusy(false); }
                            }}><RefreshCw size={14} className={busy ? 'animate-spin' : ''} /> {t('energy.settings.backfill')}</Button>
                        </div>
                    </CardContent>
                </Card>
            )}
        </div>
    );
}

export default function EnergySettingsPage() {
    const { t } = useTranslation();
    const { user } = useAuthStore();
    const admin = user?.role === 'admin';
    return (
        <div className="space-y-6">
            <SettingsPageHeader
                title={t('energy.settings.title')}
                icon={SlidersHorizontal}
                description={t('energy.settings.subtitle')}
            />
            <Tabs defaultValue="tariffs">
                <TabsList>
                    {(['tariffs', 'factors', 'variables', 'enpi', 'general'] as const).map((k) => <TabsTrigger key={k} value={k}>{t(`energy.settings.tabs.${k}`)}</TabsTrigger>)}
                </TabsList>
                <TabsContent value="tariffs"><TariffsTab admin={admin} /></TabsContent>
                <TabsContent value="factors"><FactorsTab admin={admin} /></TabsContent>
                <TabsContent value="variables"><VariablesTab admin={admin} /></TabsContent>
                <TabsContent value="enpi"><EnPITab admin={admin} /></TabsContent>
                <TabsContent value="general"><GeneralTab admin={admin} /></TabsContent>
            </Tabs>
        </div>
    );
}
