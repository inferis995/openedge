import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { AirVent, Plus } from '@/components/icons';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton } from '@/components/ui/page-state';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { InfoTip } from '@/components/verticals/kit';
import { fddApi, type FddEquipment, type FddEquipmentInput, type FddRuleInstance, type FddSettings } from '@/api/buildings';
import { gatewaysApi } from '@/api/gateways';
import { ListDetail, PickOrg } from '@/components/buildings/common';
import FddRuleDialog from '@/components/buildings/FddRuleDialog';
import { useFddNames } from '@/components/buildings/useFddNames';
import { MissingNote } from '@/components/sequences/common';
import { MachineSelect, TagSelect } from '@/components/mes/common';
import { confirmAction } from '@/lib/confirm';
import { persistenceParts } from '@/lib/fddParams';
import { apiError, money, num, parseRoles } from '@/lib/buildings';
import type { StatusTone } from '@/lib/status';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The units FDD watches: template, roles bound to tags, nominal power; each
// rule of the template on the unit (on/off, severity, persistence, status in
// the rules engine); the learned model; the settings.

function WithUnit({ unit, children }: { unit: string; children: ReactNode }) {
    return (
        <div className="relative">
            {children}
            <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-sm text-muted-foreground">{unit}</span>
        </div>
    );
}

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
    const tpl = templates.data?.find((x) => x.id === template);
    const match = useMutation({
        mutationFn: () => fddApi.match(Number(gw), prefix, template),
        onSuccess: (r) => {
            setRoles(Object.fromEntries(r.match.assigned.map((a) => [a.role, a.tag_id])));
            setRolesText(null);
            toast.success(t('bld.fdd.matched', { n: r.match.assigned.length }));
        },
        onError: (e) => toast.error(apiError(e)),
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
        onError: (e) => toast.error(apiError(e)),
    });
    const en = i18n.language.startsWith('en');
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader>
                    <DialogTitle>{unit ? unit.name : t('bld.fdd.new_unit')}</DialogTitle>
                    <DialogDescription>{t('vx.fdd.form_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('bld.name')} htmlFor="fdd-name"><Input id="fdd-name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
                    <Field label={t('bld.fdd.template')} htmlFor="fdd-template">
                        <NativeSelect id="fdd-template" className="w-full" value={template} onChange={(e) => setTemplate(e.target.value)}>
                            {(templates.data ?? []).map((x) => <option key={x.id} value={x.id}>{en ? x.en : x.it}</option>)}
                        </NativeSelect>
                    </Field>
                    <Field label={t('bld.fdd.machine')} htmlFor="fdd-machine" optional hint={t('bld.fdd.machine_hint')}>
                        <MachineSelect id="fdd-machine" value={asset ? Number(asset) : ''} onChange={(v) => setAsset(v === '' ? '' : String(v))} />
                    </Field>
                    <div className="grid grid-cols-2 gap-4">
                        <Field label={t('bld.fdd.nominal_kw')} htmlFor="fdd-nominal">
                            <WithUnit unit="kW"><Input id="fdd-nominal" type="number" className="pr-10" value={nominal} onChange={(e) => setNominal(e.target.value)} /></WithUnit>
                        </Field>
                        <Field label={t('bld.fdd.fan_kw')} htmlFor="fdd-fan">
                            <WithUnit unit="kW"><Input id="fdd-fan" type="number" className="pr-10" value={fan} onChange={(e) => setFan(e.target.value)} /></WithUnit>
                        </Field>
                    </div>
                </div>

                <section className="space-y-3 border-t pt-4">
                    <div className="flex items-start justify-between gap-4">
                        <div>
                            <h3 className="font-semibold">{t('bld.fdd.points')}</h3>
                            <p className="text-sm text-muted-foreground">{t('vx.fdd.roles_form_hint')}</p>
                        </div>
                        <Button type="button" variant="ghost" size="sm" className="shrink-0" onClick={() => {
                            if (rolesText === null) setRolesText(Object.entries(roles).map(([k, v]) => `${k}=${v}`).join('\n'));
                            else { setRoles(parseRoles(rolesText)); setRolesText(null); }
                        }}>{rolesText === null ? t('vx.fdd.as_text') : t('vx.show_form')}</Button>
                    </div>
                    <div className="grid items-end gap-3 rounded-md bg-muted/60 p-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto]">
                        <Field label={t('bld.fdd.gateway')} htmlFor="fdd-gw">
                            <NativeSelect id="fdd-gw" className="w-full" value={gw} onChange={(e) => setGw(e.target.value)}>
                                <option value="">{t('bld.fdd.pick_gateway')}</option>
                                {(gateways.data ?? []).map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                            </NativeSelect>
                        </Field>
                        <Field label={t('bld.fdd.prefix')} htmlFor="fdd-prefix" optional>
                            <Input id="fdd-prefix" className="font-mono" value={prefix} onChange={(e) => setPrefix(e.target.value)} placeholder="1001/" />
                        </Field>
                        <Button type="button" variant="outline" onClick={() => match.mutate()} disabled={!gw || match.isPending}>{t('bld.fdd.recognize')}</Button>
                    </div>
                    {rolesText !== null ? (
                        <Field label={t('bld.fdd.roles')} htmlFor="fdd-roles" hint={tpl && <>{t('bld.fdd.roles_hint')}: <span className="font-mono">{tpl.roles.map((r) => r.id).join(', ')}</span></>}>
                            <Textarea id="fdd-roles" rows={7} value={rolesText} onChange={(e) => setRolesText(e.target.value)} className="font-mono text-xs" />
                        </Field>
                    ) : (
                        <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                            {(tpl?.roles ?? []).map((r) => (
                                <Field key={r.id} htmlFor={`role-${r.id}`} label={<>{en ? r.en : r.it}{r.required && <span className="text-status-critical"> *</span>}</>}>
                                    <TagSelect id={`role-${r.id}`} value={roles[r.id] ?? ''} onChange={(v) => {
                                        const next = { ...roles };
                                        if (v === '') delete next[r.id]; else next[r.id] = v;
                                        setRoles(next);
                                    }} />
                                </Field>
                            ))}
                        </div>
                    )}
                </section>
                <label className="flex items-center gap-3 border-t pt-4 text-sm"><Switch checked={learning} onCheckedChange={setLearning} />{t('bld.fdd.learning')}</label>
                <DialogFooter>
                    <MissingNote fields={[!name && t('bld.name')]} />
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={() => save.mutate()} disabled={!name || save.isPending}>{t('bld.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** What the rules multiply the wasted power by, where the Energy pack has no tariff. */
function PriceDialog({ settings, canEdit, onClose }: { settings: FddSettings; canEdit: boolean; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [price, setPrice] = useState(String(settings.price_eur_kwh));
    const save = useMutation({
        mutationFn: () => fddApi.saveSettings({ ...settings, price_eur_kwh: Number(price) }),
        onSuccess: () => {
            toast.success(t('bld.saved'));
            qc.invalidateQueries({ queryKey: ['fdd-settings'] });
            onClose();
        },
        onError: (e) => toast.error(apiError(e)),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('bld.fdd.price')}</DialogTitle>
                    <DialogDescription>{t('bld.fdd.price_hint')}</DialogDescription>
                </DialogHeader>
                <Field label={t('bld.fdd.price_label')} htmlFor="fdd-price" className="max-w-44">
                    <WithUnit unit="€/kWh"><Input id="fdd-price" type="number" step="0.01" className="pr-16" disabled={!canEdit} value={price} onChange={(e) => setPrice(e.target.value)} /></WithUnit>
                </Field>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{canEdit ? t('common.cancel') : t('common.close')}</Button>
                    {canEdit && <Button onClick={() => save.mutate()} disabled={save.isPending}>{t('bld.save')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

const STATE_TONE: Record<string, StatusTone> = { active: 'critical', pending: 'info', inactive: 'neutral', cleared: 'neutral' };

function UnitDetail({ id, isAdmin }: { id: number; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { templateName, roleName } = useFddNames();
    const unit = useQuery({ queryKey: ['fdd-unit', id], queryFn: () => fddApi.unit(id) });
    const library = useQuery({ queryKey: ['fdd-rules'], queryFn: fddApi.rules, staleTime: 300_000 });
    const [edit, setEdit] = useState(false);
    const [ruleOpen, setRuleOpen] = useState<FddRuleInstance | null>(null);
    const update = useMutation({
        mutationFn: (a: { key: string; s: { enabled?: boolean; for_s?: number; severity?: string; params?: Record<string, number> } }) => fddApi.updateRule(id, a.key, a.s),
        onSuccess: (u) => { qc.setQueryData(['fdd-unit', id], u); setRuleOpen(null); toast.success(t('bld.saved')); },
        onError: (e) => toast.error(apiError(e)),
    });
    const replay = useMutation({
        mutationFn: () => fddApi.replay(id, 24),
        onSuccess: (r) => toast.info(t('bld.fdd.replayed', { n: r.rules.reduce((s, x) => s + x.episodes.length, 0) })),
        onError: (e) => toast.error(apiError(e)),
    });
    const learn = useMutation({
        mutationFn: () => fddApi.learn(id),
        onSuccess: (r) => {
            toast.info(r.model ? t('bld.fdd.learned_model', { r2: num(r.model.r2, i18n.language, 2), n: r.model.n }) : t('bld.fdd.not_enough'));
            qc.invalidateQueries({ queryKey: ['fdd-unit', id] });
        },
        onError: (e) => toast.error(apiError(e)),
    });
    const remove = useMutation({
        mutationFn: () => fddApi.deleteUnit(id),
        onSuccess: () => qc.invalidateQueries({ queryKey: ['fdd-equipment'] }),
        onError: (e) => toast.error(apiError(e)),
    });
    const u = unit.data;
    if (unit.isLoading) return <PageSkeleton variant="table" rows={6} />;
    if (unit.error || !u) return <ErrorState error={unit.error} onRetry={() => void unit.refetch()} />;
    const lang = i18n.language;
    const en = lang.startsWith('en');
    const status = (r: FddRuleInstance) => {
        if (r.status === 'disabled') return <StatusBadge tone="neutral">{t('bld.fdd.rule_off')}</StatusBadge>;
        if (r.status.startsWith('missing')) {
            const roles = r.status.replace(/^missing:\s*/, '').split(/,\s*/)
                .map((x) => x.split(/\s*[|/]\s*/).map((y) => roleName(u.template, y)).join(` ${t('vx.fdd.or')} `)).join(', ');
            return <StatusBadge tone="warning" className="whitespace-normal">{t('vx.fdd.missing', { roles })}</StatusBadge>;
        }
        if (r.status !== 'ok') return <StatusBadge tone="warning" className="whitespace-normal">{r.status}</StatusBadge>;
        const state = r.state ?? 'inactive';
        return <StatusBadge tone={STATE_TONE[state] ?? 'neutral'}>{t(`bld.fdd.rule_state.${state}`, { defaultValue: state })}</StatusBadge>;
    };
    return (
        <Card>
            <div className="flex flex-wrap items-start justify-between gap-3 border-b p-4">
                <div className="min-w-0">
                    <h2 className="text-lg font-semibold leading-snug">{u.name}</h2>
                    <p className="text-sm text-muted-foreground">{templateName(u.template)}</p>
                </div>
                <div className="flex items-center gap-2">
                    {isAdmin && <Button size="sm" variant="outline" onClick={() => setEdit(true)}>{t('bld.edit')}</Button>}
                    <MoreActions size="sm" actions={[
                        { id: 'replay', label: t('bld.fdd.replay'), onSelect: () => replay.mutate(), disabled: replay.isPending },
                        isAdmin && { id: 'learn', label: t('bld.fdd.learn'), onSelect: () => learn.mutate(), disabled: learn.isPending },
                        isAdmin && { id: 'delete', label: t('bld.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
                            if (await confirmAction({ title: t('vx.fdd.delete_unit', { name: u.name }), description: t('vx.fdd.delete_unit_hint'), destructive: true })) remove.mutate();
                        })() },
                    ]} />
                </div>
            </div>
            <DetailList columns={2} className="border-b px-4 py-2 md:[&>div:nth-last-child(2)]:border-b-0">
                <DetailItem label={t('bld.fdd.nominal_kw')}>{num(u.nominal_kw, lang)} <span className="font-normal text-muted-foreground">kW</span></DetailItem>
                <DetailItem label={t('bld.fdd.fan_kw')}>{num(u.fan_kw, lang)} <span className="font-normal text-muted-foreground">kW</span></DetailItem>
                <DetailItem label={t('bld.fdd.linked_points')}>{num(Object.keys(u.roles ?? {}).length, lang, 0)}</DetailItem>
                <DetailItem label={t('bld.fdd.learning_label')}>
                    {u.model ? <span className="inline-flex items-center gap-1"><InfoTip className="-my-1">{t('bld.fdd.model_help')}</InfoTip>{t('bld.fdd.model', { r2: num(u.model.r2, lang, 2) })}</span>
                        : u.learning ? t('bld.fdd.learning_on') : t('bld.fdd.learning_off')}
                </DetailItem>
            </DetailList>
            {/* No second frame: the rules are cards on a phone and rows of this panel elsewhere. */}
            <div className="max-sm:p-3">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('bld.fdd.rule')}</TableHead>
                            <TableHead>{t('bld.fdd.status')}</TableHead>
                            <TableHead className="text-right">{t('vx.fdd.persistence')}</TableHead>
                            <TableHead>{t('bld.fdd.on')}</TableHead>
                            <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {(u.rules ?? []).map((r) => {
                            const name = en ? r.name_en : r.name_it;
                            const p = persistenceParts(r.for_s);
                            return (
                                <TableRow key={r.id}>
                                    <TableCell title={r.condition} className={cn('font-medium', !r.enabled && 'text-muted-foreground')}>{name}</TableCell>
                                    <TableCell>{status(r)}</TableCell>
                                    <TableCell className="whitespace-nowrap text-right"><span>{num(p.value, lang)} <span className="text-muted-foreground">{t(p.unit === 'min' ? 'vx.fdd.minutes' : 'vx.fdd.seconds')}</span></span></TableCell>
                                    <TableCell><Switch checked={r.enabled} disabled={!isAdmin} aria-label={t('vx.fdd.toggle_rule', { name })} onCheckedChange={(v) => update.mutate({ key: r.rule_key, s: { enabled: v } })} /></TableCell>
                                    <TableCell className="text-right">
                                        <Button size="sm" variant="ghost" onClick={() => setRuleOpen(r)}>{isAdmin ? t('vx.fdd.params') : t('vx.fdd.view')}</Button>
                                    </TableCell>
                                </TableRow>
                            );
                        })}
                    </TableBody>
                </Table>
            </div>
            {edit && <UnitForm unit={u} onClose={() => { setEdit(false); qc.invalidateQueries({ queryKey: ['fdd-unit', id] }); }} />}
            {ruleOpen && (
                <FddRuleDialog rule={ruleOpen} def={library.data?.find((x) => x.key === ruleOpen.rule_key)} canEdit={isAdmin} saving={update.isPending}
                    onClose={() => setRuleOpen(null)} onSave={(s) => update.mutate({ key: ruleOpen.rule_key, s })} />
            )}
        </Card>
    );
}

export default function FddEquipmentPage() {
    const { t, i18n } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore().isAdmin();
    const { templateName } = useFddNames();
    const [creating, setCreating] = useState(false);
    const [pricing, setPricing] = useState(false);
    const [picked, setPicked] = useState<number | null>(null);
    const units = useQuery({ queryKey: ['fdd-equipment', selectedOrgId], queryFn: fddApi.equipment, enabled: !!selectedOrgId });
    const settings = useQuery({ queryKey: ['fdd-settings', selectedOrgId], queryFn: fddApi.settings, enabled: !!selectedOrgId });
    if (!selectedOrgId) return <PickOrg title={t('bld.fdd.units_title')} />;
    // What wastes most first: it is the one somebody comes here for.
    const list = [...(units.data ?? [])].sort((a, b) => b.cost_per_hour - a.cost_per_hour);
    // Nothing picked, or what was picked is gone: beside the list stands the first.
    const found = list.find((u) => u.id === picked);
    const shown = found ?? list[0];
    const add = isAdmin && <Button onClick={() => setCreating(true)}><Plus size={16} aria-hidden />{t('bld.fdd.new_unit')}</Button>;
    return (
        <div className="space-y-6">
            <PageHeader
                title={t('bld.fdd.units_title')}
                description={t('vx.fdd.units_help')}
                breadcrumbs={[{ label: t('bld.fdd.title'), to: '/fdd' }, { label: t('bld.fdd.units_title') }]}
                secondaryActions={settings.data && <Button variant="outline" onClick={() => setPricing(true)}>{t('bld.fdd.price')}</Button>}
                actions={list.length > 0 ? add : undefined}
            />
            {units.isLoading ? <PageSkeleton rows={4} /> : units.error ? <ErrorState error={units.error} onRetry={() => void units.refetch()} /> : !shown ? (
                <Card><EmptyState icon={AirVent} title={t('vx.fdd.no_units')} description={t('vx.fdd.no_units_hint')} action={add || undefined} /></Card>
            ) : (
                <ListDetail className="xl:grid-cols-[23rem_minmax(0,1fr)]" picked={found ? found.id : null} onBack={() => setPicked(null)} backLabel={t('bld.fdd.all_units')} list={(
                    <div className="overflow-hidden rounded-lg border bg-card">
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('bld.fdd.unit')}</TableHead>
                                    <TableHead className="text-right">{t('bld.fdd.faults')}</TableHead>
                                    <TableHead className="text-right">{t('bld.fdd.cost_hour')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>
                                {list.map((u) => (
                                    <TableRow key={u.id} className={cn('cursor-pointer', u.id === shown.id && 'xl:bg-primary/8 xl:hover:bg-primary/8')} onClick={() => setPicked(u.id)}>
                                        <TableCell>
                                            <div className="min-w-0">
                                                <button type="button" className="text-left font-medium hover:underline">{u.name}</button>
                                                <span className="block text-xs text-muted-foreground">{templateName(u.template)}{!u.enabled && `, ${t('bld.fdd.disabled')}`}</span>
                                            </div>
                                        </TableCell>
                                        <TableCell className="text-right">{u.active_faults ? <StatusBadge tone="critical" dot={false}>{u.active_faults}</StatusBadge> : <span className="text-muted-foreground">0</span>}</TableCell>
                                        <TableCell className={cn('text-right', !u.cost_per_hour && 'text-muted-foreground')}>{money(u.cost_per_hour, i18n.language)}</TableCell>
                                    </TableRow>
                                ))}
                            </TableBody>
                        </Table>
                    </div>
                )}>
                    <UnitDetail key={shown.id} id={shown.id} isAdmin={isAdmin} />
                </ListDetail>
            )}
            {creating && <UnitForm onClose={() => setCreating(false)} />}
            {pricing && settings.data && <PriceDialog settings={settings.data} canEdit={isAdmin} onClose={() => setPricing(false)} />}
        </div>
    );
}
