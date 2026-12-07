import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Brain, Braces, History, Plus, Search, Settings2, SlidersHorizontal, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { fddApi, type FddEquipment, type FddEquipmentInput, type FddRuleInstance } from '@/api/buildings';
import { gatewaysApi } from '@/api/gateways';
import FddRuleDialog from '@/components/buildings/FddRuleDialog';
import { MachineSelect, TagSelect } from '@/components/mes/common';
import { EmptyState } from '@/components/ui/empty-state';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { confirmAction } from '@/lib/confirm';
import { persistenceParts } from '@/lib/fddParams';
import { Tile } from '@/components/buildings/common';
import { apiError, money, num, parseRoles } from '@/lib/buildings';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { PageHeader } from '@/components/ui/page-header';

// The units FDD watches: template, roles bound to tags, nominal power; each
// rule of the template on the unit (on/off, severity, persistence, status in
// the rules engine); the learned model; the settings.

function UnitForm({ unit, onClose }: { unit?: FddEquipment; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const templates = useQuery({ queryKey: ['fdd-templates'], queryFn: fddApi.templates });
    const gateways = useQuery({ queryKey: ['gateways', 'all'], queryFn: () => gatewaysApi.getAll() });
    const [name, setName] = useState(unit?.name ?? '');
    const [template, setTemplate] = useState(unit?.template ?? 'ahu');
    const [roles, setRoles] = useState<Record<string, number>>(unit?.roles ?? {});
    const [rolesText, setRolesText] = useState<string | null>(null);
    const [nominal, setNominal] = useState(String(unit?.nominal_kw ?? 0));
    const [fan, setFan] = useState(String(unit?.fan_kw ?? 0));
    const [asset, setAsset] = useState(unit?.asset_id ? String(unit.asset_id) : '');
    const [learning, setLearning] = useState(unit?.learning ?? true);
    const [gw, setGw] = useState('');
    const [prefix, setPrefix] = useState('');
    const tpl = templates.data?.find(x => x.id === template);
    const match = useMutation({
        mutationFn: () => fddApi.match(Number(gw), prefix, template),
        onSuccess: r => {
            setRoles(Object.fromEntries(r.match.assigned.map(a => [a.role, a.tag_id])));
            setRolesText(null);
            toast.success(t('bld.fdd.matched', { n: r.match.assigned.length }));
        },
        onError: e => toast.error(apiError(e)),
    });
    const save = useMutation({
        mutationFn: () => {
            const body: FddEquipmentInput = { name, template, roles: rolesText !== null ? parseRoles(rolesText) : roles, nominal_kw: Number(nominal) || 0, fan_kw: Number(fan) || 0,
                asset_id: asset ? Number(asset) : null, learning };
            return unit ? fddApi.updateUnit(unit.id, body) : fddApi.createUnit(body);
        },
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['fdd-equipment'] });
            onClose();
        },
        onError: e => toast.error(apiError(e)),
    });
    const en = i18n.language.startsWith('en');
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{unit ? unit.name : t('bld.fdd.new_unit')}</DialogTitle></DialogHeader>
                <div className="grid grid-cols-2 gap-3 text-sm">
                    <div className="col-span-2"><Label>{t('bld.name')}</Label><Input value={name} onChange={e => setName(e.target.value)} /></div>
                    <div>
                        <Label>{t('bld.fdd.template')}</Label>
                        <select className="w-full rounded-md border bg-background p-2" value={template} onChange={e => setTemplate(e.target.value)}>
                            {(templates.data ?? []).map(x => <option key={x.id} value={x.id}>{en ? x.en : x.it}</option>)}
                        </select>
                    </div>
                    <div><Label>{t('bld.fdd.machine')}</Label><MachineSelect value={asset ? Number(asset) : ''} onChange={v => setAsset(v === '' ? '' : String(v))} /></div>
                    <div><Label>{t('bld.fdd.nominal_kw')}</Label><Input type="number" value={nominal} onChange={e => setNominal(e.target.value)} /></div>
                    <div><Label>{t('bld.fdd.fan_kw')}</Label><Input type="number" value={fan} onChange={e => setFan(e.target.value)} /></div>
                    <div className="col-span-2 flex items-end gap-2">
                        <div className="flex-1"><Label>{t('bld.fdd.gateway')}</Label>
                            <select className="h-9 w-full rounded-md border bg-background px-2" value={gw} onChange={e => setGw(e.target.value)}>
                                <option value="">—</option>
                                {(gateways.data ?? []).map(g => <option key={g.id} value={g.id}>{g.name}</option>)}
                            </select></div>
                        <div className="flex-1"><Label>{t('bld.fdd.prefix')}</Label><Input value={prefix} onChange={e => setPrefix(e.target.value)} placeholder="1001/" /></div>
                        <Button variant="outline" onClick={() => match.mutate()} disabled={!gw || match.isPending}><Search className="h-4 w-4 mr-1" />{t('bld.fdd.recognize')}</Button>
                    </div>
                    <div className="col-span-2 space-y-2">
                        <div className="flex items-center justify-between">
                            <Label>{t('bld.fdd.roles')}</Label>
                            <Button type="button" variant="ghost" size="sm" className="gap-1" onClick={() => {
                                if (rolesText === null) setRolesText(Object.entries(roles).map(([k, v]) => `${k}=${v}`).join('\n'));
                                else { setRoles(parseRoles(rolesText)); setRolesText(null); }
                            }}><Braces className="h-3.5 w-3.5" /> {rolesText === null ? t('vx.advanced') : t('vx.show_form')}</Button>
                        </div>
                        {rolesText !== null ? (
                            <>
                                <Textarea rows={7} value={rolesText} onChange={e => setRolesText(e.target.value)} className="font-mono text-xs" aria-label={t('bld.fdd.roles')} />
                                {tpl && <p className="text-xs text-muted-foreground">{t('bld.fdd.roles_hint')}: {tpl.roles.map(r => r.id).join(', ')}</p>}
                            </>
                        ) : (
                            <div className="grid max-h-72 gap-2 overflow-y-auto pr-1 sm:grid-cols-2">
                                {(tpl?.roles ?? []).map(r => (
                                    <div key={r.id} className="grid gap-1">
                                        <Label className="text-xs" htmlFor={`role-${r.id}`}>{en ? r.en : r.it}{r.required && <span className="text-status-critical"> *</span>}</Label>
                                        <TagSelect id={`role-${r.id}`} value={roles[r.id] ?? ''} onChange={v => {
                                            const next = { ...roles };
                                            if (v === '') delete next[r.id]; else next[r.id] = v;
                                            setRoles(next);
                                        }} />
                                    </div>
                                ))}
                                <p className="text-xs text-muted-foreground sm:col-span-2">{t('vx.fdd.roles_form_hint')}</p>
                            </div>
                        )}
                    </div>
                    <label className="col-span-2 flex items-center gap-2"><Switch checked={learning} onCheckedChange={setLearning} />{t('bld.fdd.learning')}</label>
                </div>
                <DialogFooter><Button onClick={() => save.mutate()} disabled={!name || save.isPending}>{t('bld.save')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function UnitDetail({ id, isAdmin }: { id: number; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const unit = useQuery({ queryKey: ['fdd-unit', id], queryFn: () => fddApi.unit(id) });
    const library = useQuery({ queryKey: ['fdd-rules'], queryFn: fddApi.rules, staleTime: 300_000 });
    const [edit, setEdit] = useState(false);
    const [ruleOpen, setRuleOpen] = useState<FddRuleInstance | null>(null);
    const update = useMutation({
        mutationFn: (a: { key: string; s: { enabled?: boolean; for_s?: number; severity?: string; params?: Record<string, number> } }) => fddApi.updateRule(id, a.key, a.s),
        onSuccess: u => { qc.setQueryData(['fdd-unit', id], u); setRuleOpen(null); toast.success(t('bld.saved')); },
        onError: e => toast.error(apiError(e)),
    });
    const replay = useMutation({
        mutationFn: () => fddApi.replay(id, 24),
        onSuccess: r => toast.info(t('bld.fdd.replayed', { n: r.rules.reduce((s, x) => s + x.episodes.length, 0) })),
        onError: e => toast.error(apiError(e)),
    });
    const learn = useMutation({
        mutationFn: () => fddApi.learn(id),
        onSuccess: r => {
            toast.info(r.model ? t('bld.fdd.learned_model', { r2: num(r.model.r2, i18n.language, 2), n: r.model.n }) : t('bld.fdd.not_enough'));
            qc.invalidateQueries({ queryKey: ['fdd-unit', id] });
        },
        onError: e => toast.error(apiError(e)),
    });
    const remove = useMutation({
        mutationFn: () => fddApi.deleteUnit(id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['fdd-equipment'] }),
        onError: e => toast.error(apiError(e)),
    });
    const u = unit.data;
    if (unit.isLoading) return <PageSkeleton variant="table" rows={4} />;
    if (unit.error || !u) return <ErrorState error={unit.error} onRetry={() => void unit.refetch()} />;
    const en = i18n.language.startsWith('en');
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {u.name} <Badge variant="outline">{u.template}</Badge>
                    {u.model && <Badge variant="secondary">{t('bld.fdd.model', { r2: num(u.model.r2, i18n.language, 2) })}</Badge>}
                    <span className="ml-auto flex gap-1">
                        <Button size="sm" variant="outline" onClick={() => replay.mutate()} disabled={replay.isPending}><History className="h-4 w-4 mr-1" />{t('bld.fdd.replay')}</Button>
                        {isAdmin && <Button size="sm" variant="outline" onClick={() => learn.mutate()} disabled={learn.isPending}><Brain className="h-4 w-4 mr-1" />{t('bld.fdd.learn')}</Button>}
                        {isAdmin && <Button size="sm" variant="outline" onClick={() => setEdit(true)}>{t('bld.edit')}</Button>}
                        {isAdmin && <Button size="sm" variant="ghost" aria-label={t('bld.delete')} onClick={async () => {
                            if (await confirmAction({ title: t('vx.fdd.delete_unit', { name: u.name }), destructive: true })) remove.mutate();
                        }}><Trash2 className="h-4 w-4" /></Button>}
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent>
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('bld.fdd.rule')}</TableHead>
                            <TableHead>{t('bld.fdd.on')}</TableHead>
                            <TableHead>{t('vx.fdd.persistence')}</TableHead>
                            <TableHead>{t('bld.fdd.status')}</TableHead>
                            <TableHead>{t('bld.fdd.state')}</TableHead>
                            <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {(u.rules ?? []).map(r => (
                            <TableRow key={r.id}>
                                <TableCell title={r.condition}>{en ? r.name_en : r.name_it}</TableCell>
                                <TableCell><Switch checked={r.enabled} disabled={!isAdmin} onCheckedChange={v => update.mutate({ key: r.rule_key, s: { enabled: v } })} /></TableCell>
                                <TableCell className="tabular-nums">{persistenceParts(r.for_s).value} {t(persistenceParts(r.for_s).unit === 'min' ? 'vx.fdd.minutes' : 'vx.fdd.seconds')}</TableCell>
                                <TableCell>
                                    <StatusBadge tone={r.status === 'ok' ? 'good' : r.status === 'disabled' ? 'neutral' : 'warning'}>
                                        {r.status === 'ok' ? t('bld.fdd.running') : r.status === 'disabled' ? t('bld.fdd.disabled') : r.status.startsWith('missing') ? t('vx.fdd.missing', { roles: r.status.replace(/^missing:\s*/, '') }) : r.status}
                                    </StatusBadge>
                                </TableCell>
                                <TableCell>{r.state ? t(`bld.fdd.rule_state.${r.state}`, { defaultValue: r.state }) : '—'}</TableCell>
                                <TableCell className="text-right">
                                    <Button size="sm" variant="outline" className="gap-1" onClick={() => setRuleOpen(r)}>
                                        <SlidersHorizontal className="h-3.5 w-3.5" /> {isAdmin ? t('vx.fdd.params') : t('vx.fdd.view')}
                                    </Button>
                                </TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </CardContent>
            {edit && <UnitForm unit={u} onClose={() => { setEdit(false); qc.invalidateQueries({ queryKey: ['fdd-unit', id] }); }} />}
            {ruleOpen && (
                <FddRuleDialog rule={ruleOpen} def={library.data?.find(x => x.key === ruleOpen.rule_key)} canEdit={isAdmin} saving={update.isPending}
                    onClose={() => setRuleOpen(null)} onSave={s => update.mutate({ key: ruleOpen.rule_key, s })} />
            )}
        </Card>
    );
}

export default function FddEquipmentPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const [creating, setCreating] = useState(false);
    const [picked, setPicked] = useState<number | null>(null);
    const units = useQuery({ queryKey: ['fdd-equipment', selectedOrgId], queryFn: fddApi.equipment, enabled: !!selectedOrgId });
    const listError = units.error;
    const settings = useQuery({ queryKey: ['fdd-settings', selectedOrgId], queryFn: fddApi.settings, enabled: !!selectedOrgId });
    const [price, setPrice] = useState<string | null>(null);
    const saveSettings = useMutation({
        mutationFn: () => {
            if (!settings.data) throw new Error('settings not loaded');
            return fddApi.saveSettings({ ...settings.data, price_eur_kwh: Number(price ?? settings.data.price_eur_kwh) });
        },
        onSuccess: () => {
            toast.success(t('bld.saved'));
            qc.invalidateQueries({ queryKey: ['fdd-settings'] });
        },
        onError: e => toast.error(apiError(e)),
    });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('bld.pick_org')}</p>;
    const list = units.data ?? [];
    return (
        <div className="space-y-4">
            <PageHeader
                title={t('bld.fdd.units_title')}
                icon={Settings2}
                description={t('vx.fdd.units_help')}
                breadcrumbs={[{ label: t('bld.fdd.title'), to: '/fdd' }, { label: t('bld.fdd.units_title') }]}
                actions={<>
                {isAdmin && <Button className="ml-auto" onClick={() => setCreating(true)}><Plus className="h-4 w-4 mr-1" />{t('bld.fdd.new_unit')}</Button>}
                </>}
            />
            <div className="grid grid-cols-2 md:grid-cols-4 gap-3">
                <Tile label={t('bld.fdd.units')} value={String(list.length)} />
                <Tile label={t('bld.fdd.active_cost')} value={money(list.reduce((s, u) => s + u.cost_per_hour, 0), i18n.language)} unit="/h" />
                {settings.data && (
                    <div className="rounded-lg border bg-card p-3 col-span-2 flex items-end gap-2">
                        <div className="flex-1">
                            <Label className="text-xs">{t('bld.fdd.price')}</Label>
                            <Input type="number" step="0.01" disabled={!isAdmin} value={price ?? String(settings.data.price_eur_kwh)} onChange={e => setPrice(e.target.value)} />
                        </div>
                        {isAdmin && <Button variant="outline" onClick={() => saveSettings.mutate()}>{t('bld.save')}</Button>}
                    </div>
                )}
            </div>
            <p className="text-xs text-muted-foreground">{t('bld.fdd.price_hint')}</p>
            {units.isLoading ? <PageSkeleton variant="table" rows={3} /> : listError ? <ErrorState error={listError} onRetry={() => void units.refetch()} /> : list.length === 0 ? (
                <EmptyState icon={Settings2} title={t('vx.fdd.no_units')} description={t('vx.fdd.no_units_hint')}
                    action={isAdmin ? <Button onClick={() => setCreating(true)}><Plus className="mr-1 h-4 w-4" />{t('bld.fdd.new_unit')}</Button> : undefined} />
            ) : (
            <Card>
                <CardContent className="pt-4">
                    <p className="mb-2 text-xs text-muted-foreground">{t('vx.fdd.pick_unit')}</p>
                    <Table>
                        <TableHeader>
                            <TableRow>
                                <TableHead>{t('bld.name')}</TableHead>
                                <TableHead>{t('bld.fdd.template')}</TableHead>
                                <TableHead className="text-right">{t('bld.fdd.nominal_kw')}</TableHead>
                                <TableHead className="text-right">{t('bld.fdd.active')}</TableHead>
                                <TableHead className="text-right">{t('bld.fdd.cost_hour')}</TableHead>
                            </TableRow>
                        </TableHeader>
                        <TableBody>
                            {list.map(u => (
                                <TableRow key={u.id} className="cursor-pointer" onClick={() => setPicked(u.id)} data-state={picked === u.id ? 'selected' : undefined}>
                                    <TableCell><span className="font-medium">{u.name}</span>{!u.enabled && <StatusBadge tone="neutral" className="ml-2">{t('bld.fdd.disabled')}</StatusBadge>}</TableCell>
                                    <TableCell>{u.template}</TableCell>
                                    <TableCell className="text-right tabular-nums">{num(u.nominal_kw, i18n.language)}</TableCell>
                                    <TableCell className="text-right">{u.active_faults ? <StatusBadge tone="critical">{u.active_faults}</StatusBadge> : <span className="tabular-nums text-muted-foreground">0</span>}</TableCell>
                                    <TableCell className="text-right tabular-nums">{money(u.cost_per_hour, i18n.language)}</TableCell>
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </CardContent>
            </Card>
            )}
            {picked && <UnitDetail key={picked} id={picked} isAdmin={isAdmin} />}
            {creating && <UnitForm onClose={() => setCreating(false)} />}
        </div>
    );
}
