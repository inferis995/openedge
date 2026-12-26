import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient, type UseQueryResult } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { DoorOpen, Gauge, Percent, Plus, Receipt, Trash2, Users, type IconType } from '@/components/icons';

import { automationApi } from '@/api/automation';
import {
    tenantBillingApi, type BillingMeter, type ManualReading, type Method, type Rule, type Tariff, type Tenant, type Unit, type Utility,
} from '@/api/tenantBilling';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Toolbar } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { PickOrg } from '@/components/buildings/common';
import { Choice, Group } from '@/components/buildings/form';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { MissingNote } from '@/components/sequences/common';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { toLocalInput } from '@/lib/buildings';
import { confirmAction } from '@/lib/confirm';
import { fmtDay, fmtWhen } from '@/lib/mesFormat';
import { money, sharesTotal } from '@/lib/tenantBilling';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';
import { bandName } from './bandName';

// The set-up of tenant billing (docs/modules/TENANT_BILLING.md): tenants and
// their units, the Energia meters' billing options and manual readings,
// allocation rules, tariffs.

const UTILITIES: Utility[] = ['electricity', 'thermal', 'cooling', 'water', 'gas'];
const METHODS: Method[] = ['shares', 'area', 'consumption'];
const CYCLES = ['monthly', 'bimonthly', 'quarterly', 'custom'] as const;

interface TabProps { site: number; setSite: (id: number) => void; isAdmin: boolean }

function UtilitySelect({ value, onChange }: { value: Utility; onChange: (u: Utility) => void }) {
    const { t } = useTranslation();
    return <Choice label={t('tb.utility_label')} value={value} onChange={(v) => onChange(v as Utility)} items={UTILITIES.map((u) => ({ value: u, label: t(`tb.utility.${u}`) }))} />;
}

function EditDialog({ title, description, onClose, onSave, saving, missing = [], valid = true, children }: {
    title: string; description?: string; onClose: () => void; onSave: () => void; saving: boolean;
    /** What is still to be filled in, by name. */
    missing?: (string | false)[];
    valid?: boolean; children: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl" {...(description ? {} : { 'aria-describedby': undefined })}>
                <DialogHeader><DialogTitle>{title}</DialogTitle>{description && <DialogDescription>{description}</DialogDescription>}</DialogHeader>
                <div className="grid gap-5">{children}</div>
                <DialogFooter>
                    <MissingNote fields={missing} />
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || missing.some(Boolean) || saving} onClick={onSave}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function useSaver<T>(key: string, fn: (x: T) => Promise<unknown>, done: () => void) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    return useMutation({
        mutationFn: fn,
        onSuccess: () => { qc.invalidateQueries({ queryKey: [key] }); showApiSuccess(t('tb.saved')); done(); },
        onError: (e) => showApiError(e),
    });
}

/** The two things done to a row of these lists. */
function EditDelete({ name, onEdit, onDelete }: { name: string; onEdit: () => void; onDelete: () => void }) {
    const { t } = useTranslation();
    const actions: RowAction[] = [
        { id: 'edit', label: t('common.edit'), onSelect: onEdit },
        { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void (async () => {
            if (await confirmAction({ title: t('tb.confirm_delete', { what: name }), destructive: true })) onDelete();
        })() },
    ];
    return <RowActions label={name} actions={actions} />;
}

/** The site filter, the button that adds, and under them the table or what stands in its place. */
function ListShell<T>({ site, setSite, add, addLabel, query, icon, empty, emptyHint, hint, dialog, children }: Pick<TabProps, 'site' | 'setSite'> & {
    /** Missing for who cannot write, or where nothing is added by hand. */
    add?: () => void;
    addLabel?: string;
    query: UseQueryResult<T[]>;
    icon: IconType;
    empty: string;
    emptyHint: string;
    hint?: string;
    /** The form open over the list: it stands also where the list is still empty. */
    dialog?: ReactNode;
    children: ReactNode;
}) {
    const button = add && <Button onClick={add}><Plus size={16} aria-hidden />{addLabel}</Button>;
    const none = (query.data ?? []).length === 0;
    return (
        <div className="space-y-4">
            <Toolbar>
                <SiteSelect value={site} onChange={setSite} allowAll className="w-full sm:w-52" />
                {hint && <p className="basis-full text-sm text-muted-foreground">{hint}</p>}
                {button && !none && <div className="sm:ml-auto">{button}</div>}
            </Toolbar>
            <QueryState isLoading={query.isLoading} error={query.error} onRetry={() => void query.refetch()}>
                {none ? <Card><EmptyState icon={icon} title={empty} description={emptyHint} action={button} /></Card>
                    : <div className="overflow-hidden rounded-lg border bg-card">{children}</div>}
            </QueryState>
            {dialog}
        </div>
    );
}

const Missing = () => <span className="text-muted-foreground">–</span>;

/** A length or an area, a price: the figure as the language writes it and its unit, lighter. */
function Figure({ v, unit, digits = 2 }: { v: number; unit: string; digits?: number }) {
    const { i18n } = useTranslation();
    return <span className="whitespace-nowrap">{v.toLocaleString(i18n.language, { maximumFractionDigits: digits })} <span className="text-muted-foreground">{unit}</span></span>;
}

/** From a day, until a day, or both. */
function Validity({ from, to }: { from: string; to: string }) {
    const { t } = useTranslation();
    if (from && to) return <>{fmtDay(from)} – {fmtDay(to)}</>;
    if (from) return <>{t('tb.since_day', { day: fmtDay(from) })}</>;
    return to ? <>{t('tb.until_day', { day: fmtDay(to) })}</> : <Missing />;
}

function TenantsTab({ site, setSite, isAdmin }: TabProps) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Tenant | null>(null);
    const save = useSaver('tb-tenants', (x: Tenant) => tenantBillingApi.saveTenant(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteTenant(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-tenants'] }), onError: (er) => showApiError(er) });
    const set = (p: Partial<Tenant>) => e && setE({ ...e, ...p });
    return (
        <ListShell site={site} setSite={setSite} query={list} icon={Users} empty={t('tb.no_tenants')} emptyHint={t('tb.no_tenants_hint')} addLabel={t('tb.new_tenant')}
            add={isAdmin ? () => setE({ site_id: site, name: '', vat_number: '', fiscal_code: '', contact_name: '', email: '', phone: '', address: '', contract_from: '', contract_to: '', billing_cycle: 'monthly', notes: '', active: true }) : undefined}
            dialog={e && (
                <EditDialog title={e.id ? t('tb.edit_tenant') : t('tb.new_tenant')} onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} missing={[!e.name.trim() && t('tb.name'), !e.site_id && t('tb.site')]}>
                    <Group title={t('tb.group_company')}>
                        <Field label={t('tb.name')} htmlFor="tn-name"><Input id="tn-name" value={e.name} onChange={(ev) => set({ name: ev.target.value })} /></Field>
                        <Field label={t('tb.site')}><SiteSelect value={e.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></Field>
                        <Field label={t('tb.vat_number')} htmlFor="tn-vat"><Input id="tn-vat" value={e.vat_number} onChange={(ev) => set({ vat_number: ev.target.value })} /></Field>
                        <Field label={t('tb.fiscal_code')} htmlFor="tn-cf"><Input id="tn-cf" value={e.fiscal_code} onChange={(ev) => set({ fiscal_code: ev.target.value })} /></Field>
                        <Field label={t('tb.address')} htmlFor="tn-addr" className="sm:col-span-2"><Input id="tn-addr" value={e.address} onChange={(ev) => set({ address: ev.target.value })} /></Field>
                        <Field label={t('tb.contact')} htmlFor="tn-contact" optional><Input id="tn-contact" value={e.contact_name} onChange={(ev) => set({ contact_name: ev.target.value })} /></Field>
                        <Field label={t('tb.email')} htmlFor="tn-email" optional><Input id="tn-email" value={e.email} onChange={(ev) => set({ email: ev.target.value })} /></Field>
                    </Group>
                    <Group title={t('tb.contract')}>
                        <Field label={t('tb.contract_from')} htmlFor="tn-from"><Input id="tn-from" type="date" value={e.contract_from} onChange={(ev) => set({ contract_from: ev.target.value })} /></Field>
                        <Field label={t('tb.contract_to')} htmlFor="tn-to" optional><Input id="tn-to" type="date" value={e.contract_to} onChange={(ev) => set({ contract_to: ev.target.value })} /></Field>
                        <Field label={t('tb.cycle')}>
                            <Choice label={t('tb.cycle')} value={e.billing_cycle} onChange={(v) => set({ billing_cycle: v as Tenant['billing_cycle'] })} items={CYCLES.map((c) => ({ value: c, label: t(`tb.cycle_${c}`) }))} />
                        </Field>
                        <label className="flex items-center gap-3 self-end text-sm sm:h-9"><Switch checked={e.active} onCheckedChange={(v) => set({ active: v })} />{t('tb.active')}</label>
                    </Group>
                </EditDialog>
            )}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.vat_number')}</TableHead><TableHead>{t('tb.contract')}</TableHead><TableHead>{t('tb.cycle')}</TableHead>
                    <TableHead className="text-right">{t('tb.area')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((x) => (
                        <TableRow key={x.id}>
                            <TableCell><div><span className="font-medium">{x.name}</span>{!x.active && <span className="block text-xs text-muted-foreground">{t('tb.inactive')}</span>}</div></TableCell>
                            <TableCell>{x.vat_number || x.fiscal_code || <Missing />}</TableCell>
                            <TableCell><span><Validity from={x.contract_from} to={x.contract_to} /></span></TableCell>
                            <TableCell>{t(`tb.cycle_${x.billing_cycle}`)}</TableCell>
                            <TableCell className="text-right">{x.area_m2 ? <Figure v={x.area_m2} unit="m²" /> : <Missing />}</TableCell>
                            <TableCell className="text-right">{isAdmin && <EditDelete name={x.name} onEdit={() => setE(x)} onDelete={() => x.id && del.mutate(x.id)} />}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </ListShell>
    );
}

function UnitsTab({ site, setSite, isAdmin }: TabProps) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-units', site], queryFn: () => tenantBillingApi.units(site || undefined) });
    const tenants = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Unit | null>(null);
    const save = useSaver('tb-units', (x: Unit) => tenantBillingApi.saveUnit(x), () => { setE(null); qc.invalidateQueries({ queryKey: ['tb-tenants'] }); });
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteUnit(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-units'] }), onError: (er) => showApiError(er) });
    const name = (id: number | null) => tenants.data?.find((x) => x.id === id)?.name;
    return (
        <ListShell site={site} setSite={setSite} query={list} icon={DoorOpen} empty={t('tb.no_units')} emptyHint={t('tb.no_units_hint')} addLabel={t('tb.new_unit')}
            add={isAdmin ? () => setE({ site_id: site, tenant_id: null, name: '', floor: '', area_m2: 0, notes: '' }) : undefined}
            dialog={e && (
                <EditDialog title={e.id ? t('tb.edit_unit') : t('tb.new_unit')} onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} missing={[!e.name.trim() && t('tb.name'), !e.site_id && t('tb.site')]}>
                    <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                        <Field label={t('tb.name')} htmlFor="un-name"><Input id="un-name" value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                        <Field label={t('tb.site')}><SiteSelect value={e.site_id} onChange={(v) => setE({ ...e, site_id: v, tenant_id: v === e.site_id ? e.tenant_id : null })} className="w-full" /></Field>
                        <div className="grid grid-cols-2 gap-4">
                            <Field label={t('tb.floor')} htmlFor="un-floor"><Input id="un-floor" value={e.floor} onChange={(ev) => setE({ ...e, floor: ev.target.value })} /></Field>
                            <Field label={t('tb.area_m2')} htmlFor="un-area"><Input id="un-area" type="number" min={0} value={e.area_m2} onChange={(ev) => setE({ ...e, area_m2: Number(ev.target.value) })} /></Field>
                        </div>
                        <Field label={t('tb.tenant')}>
                            <Choice label={t('tb.tenant')} value={String(e.tenant_id ?? 0)} onChange={(v) => setE({ ...e, tenant_id: Number(v) || null })}
                                items={[{ value: '0', label: t('tb.vacant') }, ...(tenants.data ?? []).filter((x) => !e.site_id || x.site_id === e.site_id).map((x) => ({ value: String(x.id), label: x.name }))]} />
                        </Field>
                    </div>
                </EditDialog>
            )}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.floor')}</TableHead><TableHead>{t('tb.tenant')}</TableHead><TableHead className="text-right">{t('tb.area')}</TableHead>
                    <TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((x) => (
                        <TableRow key={x.id}>
                            <TableCell className="font-medium">{x.name}</TableCell>
                            <TableCell>{x.floor || <Missing />}</TableCell>
                            <TableCell>{name(x.tenant_id) ?? <span className="text-muted-foreground">{t('tb.vacant')}</span>}</TableCell>
                            <TableCell className="text-right">{x.area_m2 > 0 ? <Figure v={x.area_m2} unit="m²" /> : <Missing />}</TableCell>
                            <TableCell className="text-right">{isAdmin && <EditDelete name={x.name} onEdit={() => setE(x)} onDelete={() => x.id && del.mutate(x.id)} />}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </ListShell>
    );
}

/** A meter's readings written by hand, and the form that adds one. */
function ReadingsDialog({ meter, isAdmin, onClose }: { meter: BillingMeter; isAdmin: boolean; onClose: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const blank = (): ManualReading => ({ meter_id: meter.meter_id, at: toLocalInput(new Date()), value: 0, kind: 'reading', note: '' });
    const [r, setR] = useState<ManualReading>(blank);
    const readings = useQuery({ queryKey: ['tb-readings', meter.meter_id], queryFn: () => tenantBillingApi.readings(meter.meter_id) });
    const add = useSaver('tb-readings', (x: ManualReading) => tenantBillingApi.addReading(x), () => setR(blank()));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteReading(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-readings'] }), onError: (er) => showApiError(er) });
    const rows = readings.data ?? [];
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl">
                <DialogHeader><DialogTitle>{t('tb.readings_of', { name: meter.name })}</DialogTitle><DialogDescription>{t('tb.readings_hint')}</DialogDescription></DialogHeader>
                {isAdmin && (
                    <div className="grid gap-x-4 gap-y-3 border-b pb-5 sm:grid-cols-2">
                        <Field label={t('tb.when')} htmlFor="rd-at"><Input id="rd-at" type="datetime-local" value={r.at} onChange={(ev) => setR({ ...r, at: ev.target.value })} /></Field>
                        <Field label={t('tb.value')} htmlFor="rd-value"><Input id="rd-value" type="number" min={0} value={r.value} onChange={(ev) => setR({ ...r, value: Number(ev.target.value) })} /></Field>
                        <Field label={t('tb.reading_kind')}>
                            <Choice label={t('tb.reading_kind')} value={r.kind} onChange={(v) => setR({ ...r, kind: v as ManualReading['kind'] })}
                                items={(['reading', 'replace_old', 'replace_new'] as const).map((k) => ({ value: k, label: t(`tb.reading_${k}`) }))} />
                        </Field>
                        <Field label={t('tb.note')} htmlFor="rd-note" optional><Input id="rd-note" value={r.note} onChange={(ev) => setR({ ...r, note: ev.target.value })} /></Field>
                        <div className="sm:col-span-2 sm:text-right">
                            <Button disabled={!r.at || add.isPending} onClick={() => add.mutate({ ...r, at: new Date(r.at).toISOString() })}>{t('tb.add_reading')}</Button>
                        </div>
                    </div>
                )}
                <QueryState isLoading={readings.isLoading} error={readings.error} onRetry={() => void readings.refetch()}>
                    {rows.length === 0 ? <p className="py-2 text-sm text-muted-foreground">{t('tb.no_readings')}</p> : (
                        <ul className="divide-y text-sm">
                            {rows.map((x) => (
                                <li key={x.id} className="flex items-center gap-4 py-2 first:pt-0">
                                    <div className="min-w-0 flex-1">
                                        <span className="block">{fmtWhen(x.at)}{x.kind !== 'reading' && `, ${t(`tb.reading_${x.kind}`)}`}</span>
                                        <span className="block break-words text-xs text-muted-foreground">{[x.note, x.by].filter(Boolean).join(', ')}</span>
                                    </div>
                                    <span className="font-medium">{x.value.toLocaleString(i18n.language, { maximumFractionDigits: 3 })}</span>
                                    {isAdmin && <IconButton size="sm" icon={Trash2} label={t('common.delete')} onClick={() => void (async () => {
                                        if (await confirmAction({ title: t('tb.confirm_delete_reading'), destructive: true }) && x.id) del.mutate(x.id);
                                    })()} />}
                                </li>
                            ))}
                        </ul>
                    )}
                </QueryState>
                <DialogFooter><Button variant="outline" onClick={onClose}>{t('common.close')}</Button></DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function MetersTab({ site, setSite, isAdmin }: TabProps) {
    const { t, i18n } = useTranslation();
    const list = useQuery({ queryKey: ['tb-meters', site], queryFn: () => tenantBillingApi.meters(site || undefined) });
    const { data: tags = [] } = useOrgTags();
    const [e, setE] = useState<BillingMeter | null>(null);
    const [open, setOpen] = useState<BillingMeter | null>(null);
    const save = useSaver('tb-meters', (x: BillingMeter) => tenantBillingApi.saveMeter(x.meter_id, { utility: (x.utility || 'electricity') as Utility, rollover_at: x.rollover_at }), () => setE(null));
    const tagName = (id: number) => { const tg = tags.find((x) => x.id === id); return tg ? tg.alias || tg.code : t('auto.tag_n', { id }); };
    return (
        <ListShell site={site} setSite={setSite} query={list} icon={Gauge} empty={t('tb.no_meters')} emptyHint={t('tb.meters_hint')} hint={list.data?.length ? t('tb.meters_hint') : undefined}
            dialog={<>
                {e && (
                    <EditDialog title={e.name} onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending}>
                        <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                            <Field label={t('tb.utility_label')}><UtilitySelect value={(e.utility || 'electricity') as Utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                            <Field label={t('tb.rollover_at')} htmlFor="mt-roll" optional hint={t('tb.rollover_hint')}>
                                <Input id="mt-roll" type="number" min={0} placeholder="1000000" value={e.rollover_at ?? ''} onChange={(ev) => setE({ ...e, rollover_at: ev.target.value === '' ? null : Number(ev.target.value) })} />
                            </Field>
                        </div>
                    </EditDialog>
                )}
                {open && <ReadingsDialog meter={open} isAdmin={isAdmin} onClose={() => setOpen(null)} />}
            </>}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('tb.meter')}</TableHead><TableHead>{t('tb.utility_label')}</TableHead><TableHead>{t('tb.reads_from')}</TableHead><TableHead className="text-right">{t('tb.multiplier')}</TableHead>
                    <TableHead className="text-right">{t('tb.rollover_at')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((m) => {
                        const actions: RowAction[] = [{ id: 'readings', label: t('tb.readings'), primary: true, onSelect: () => setOpen(m) }];
                        if (isAdmin) actions.push({ id: 'edit', label: t('common.edit'), onSelect: () => setE(m) });
                        return (
                            <TableRow key={m.meter_id}>
                                <TableCell className="font-medium">{m.name}</TableCell>
                                <TableCell><div>{m.utility ? t(`tb.utility.${m.utility}`) : <Missing />}{!!m.utility && !m.configured && <span className="block text-xs text-muted-foreground">{t('tb.default')}</span>}</div></TableCell>
                                <TableCell><div>{m.tag_id ? tagName(m.tag_id) : t('tb.manual_only')}{!!m.tag_id && <span className="block text-xs text-muted-foreground">{t(`energy.meters.modes.${m.mode}`, { defaultValue: m.mode })}</span>}</div></TableCell>
                                <TableCell className="text-right">{m.multiplier.toLocaleString(i18n.language)}</TableCell>
                                <TableCell className="text-right">{m.rollover_at ? m.rollover_at.toLocaleString(i18n.language) : <Missing />}</TableCell>
                                <TableCell className="text-right"><RowActions label={m.name} actions={actions} /></TableCell>
                            </TableRow>
                        );
                    })}
                </TableBody>
            </Table>
        </ListShell>
    );
}

function MeterChecks({ meters, checked, disabled, onToggle }: { meters: BillingMeter[]; checked: number[]; disabled?: number[]; onToggle: (id: number) => void }) {
    const { t } = useTranslation();
    if (meters.length === 0) return <p className="text-sm text-muted-foreground">{t('tb.no_meters_site')}</p>;
    return (
        <div className="grid max-h-44 gap-2 overflow-y-auto rounded-md border p-3">
            {meters.map((m) => (
                <label key={m.meter_id} className="flex items-center gap-2 text-sm has-disabled:text-muted-foreground">
                    <Checkbox checked={checked.includes(m.meter_id)} disabled={disabled?.includes(m.meter_id)} onCheckedChange={() => onToggle(m.meter_id)} />{m.name}
                </label>
            ))}
        </div>
    );
}

function RulesTab({ site, setSite, isAdmin }: TabProps) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-rules', site], queryFn: () => tenantBillingApi.rules(site || undefined) });
    const meters = useQuery({ queryKey: ['tb-meters', site], queryFn: () => tenantBillingApi.meters(site || undefined) });
    const tenants = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Rule | null>(null);
    const save = useSaver('tb-rules', (x: Rule) => tenantBillingApi.saveRule(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteRule(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-rules'] }), onError: (er) => showApiError(er) });
    const mName = (id: number) => meters.data?.find((m) => m.meter_id === id)?.name ?? `#${id}`;
    const tName = (id: number) => tenants.data?.find((x) => x.id === id)?.name ?? `#${id}`;
    const pctText = (v: number) => `${v.toLocaleString(i18n.language, { maximumFractionDigits: 2 })} %`;
    const toggle = (ids: number[], id: number) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);
    const shares = e ? sharesTotal(e.shares) : { total: 0, ok: true };
    // The filter above the list may show every site: a rule takes only what is on its own.
    const siteMeters = (meters.data ?? []).filter((m) => !e?.site_id || m.site_id === e.site_id);
    const siteTenants = (tenants.data ?? []).filter((x) => !e?.site_id || x.site_id === e.site_id);
    return (
        <ListShell site={site} setSite={setSite} query={list} icon={Percent} empty={t('tb.no_rules')} emptyHint={t('tb.rules_hint')} addLabel={t('tb.new_rule')}
            add={isAdmin ? () => setE({ site_id: site, name: '', utility: 'electricity', plus: [], minus: [], method: 'shares', shares: [], tenant_ids: [], include_vacant: false, enabled: true, notes: '' }) : undefined}
            dialog={e && (
                <EditDialog title={e.id ? t('tb.edit_rule') : t('tb.new_rule')} description={t('tb.rules_hint')} onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} valid={e.method !== 'shares' || shares.ok}
                    missing={[!e.name.trim() && t('tb.name'), !e.site_id && t('tb.site'), e.plus.length === 0 && t('tb.plus')]}>
                    <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                        <Field label={t('tb.name')} htmlFor="rl-name" className="sm:col-span-2"><Input id="rl-name" value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                        <Field label={t('tb.site')}><SiteSelect value={e.site_id} onChange={(v) => setE(v === e.site_id ? e : { ...e, site_id: v, plus: [], minus: [], shares: [], tenant_ids: [] })} className="w-full" /></Field>
                        <Field label={t('tb.utility_label')}><UtilitySelect value={e.utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                    </div>
                    <Group title={t('tb.group_what')}>
                        <Field label={t('tb.plus')}><MeterChecks meters={siteMeters} checked={e.plus} onToggle={(id) => setE({ ...e, plus: toggle(e.plus, id), minus: e.minus.filter((x) => x !== id) })} /></Field>
                        <Field label={t('tb.minus')}><MeterChecks meters={siteMeters} checked={e.minus} disabled={e.plus} onToggle={(id) => setE({ ...e, minus: toggle(e.minus, id) })} /></Field>
                    </Group>
                    <Group title={t('tb.group_how')}>
                        <Field label={t('tb.method')}><Choice label={t('tb.method')} value={e.method} onChange={(v) => setE({ ...e, method: v as Method })} items={METHODS.map((m) => ({ value: m, label: t(`tb.method_${m}`) }))} /></Field>
                        {e.method === 'area' && <label className="flex items-center gap-3 self-end text-sm sm:min-h-9"><Switch checked={e.include_vacant} onCheckedChange={(v) => setE({ ...e, include_vacant: v })} />{t('tb.include_vacant')}</label>}
                        <div className="grid gap-2 sm:col-span-2">
                            <div className="flex items-baseline justify-between gap-4 text-sm">
                                <span className="font-medium">{e.method === 'shares' ? t('tb.shares') : t('tb.participants')}</span>
                                {e.method === 'shares' && <span className={shares.total > 100 ? 'font-medium text-status-critical' : 'text-muted-foreground'}>{t('tb.shares_total', { total: shares.total.toLocaleString(i18n.language) })}</span>}
                            </div>
                            {siteTenants.length === 0 ? <p className="text-sm text-muted-foreground">{t('tb.no_tenants_site')}</p> : (
                                <ul className="divide-y rounded-md border">
                                    {siteTenants.map((x) => {
                                        const sh = e.shares.find((s) => s.tenant_id === x.id);
                                        return e.method === 'shares' ? (
                                            <li key={x.id} className="flex items-center justify-between gap-4 px-3 py-1.5 text-sm">
                                                <span className="min-w-0">{x.name}</span>
                                                <span className="flex items-center gap-2">
                                                    <Input type="number" min={0} max={100} className="w-20 text-right" value={sh?.pct ?? ''} aria-label={x.name} onChange={(ev) => {
                                                        const pct = Number(ev.target.value);
                                                        const rest = e.shares.filter((s) => s.tenant_id !== x.id);
                                                        setE({ ...e, shares: ev.target.value === '' || pct <= 0 ? rest : [...rest, { tenant_id: x.id as number, pct }] });
                                                    }} /><span className="text-muted-foreground">%</span>
                                                </span>
                                            </li>
                                        ) : (
                                            <li key={x.id}><label className="flex items-center gap-2 px-3 py-2 text-sm"><Checkbox checked={e.tenant_ids.includes(x.id as number)} onCheckedChange={() => setE({ ...e, tenant_ids: toggle(e.tenant_ids, x.id as number) })} />{x.name}</label></li>
                                        );
                                    })}
                                </ul>
                            )}
                            {e.method !== 'shares' && <p className="text-xs text-muted-foreground">{t('tb.participants_hint')}</p>}
                        </div>
                    </Group>
                    <label className="flex items-center gap-3 border-t pt-4 text-sm"><Switch checked={e.enabled} onCheckedChange={(v) => setE({ ...e, enabled: v })} />{t('tb.rule_on')}</label>
                </EditDialog>
            )}>
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.formula')}</TableHead><TableHead>{t('tb.method')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((r) => (
                        <TableRow key={r.id}>
                            <TableCell><div><span className="font-medium">{r.name}</span><span className="block text-xs text-muted-foreground">{t(`tb.utility.${r.utility}`)}{!r.enabled && `, ${t('tb.inactive')}`}</span></div></TableCell>
                            <TableCell><div>{r.plus.map(mName).join(' + ')}{r.minus.length > 0 && <span className="block text-muted-foreground">{t('tb.minus_of', { names: r.minus.map(mName).join(', ') })}</span>}</div></TableCell>
                            <TableCell>
                                <div>
                                    {t(`tb.method_${r.method}`)}
                                    <span className="block text-xs text-muted-foreground">
                                        {r.method === 'shares' ? r.shares.map((s) => `${tName(s.tenant_id)} ${pctText(s.pct)}`).join(', ')
                                            : r.tenant_ids.length ? r.tenant_ids.map(tName).join(', ') : t('tb.every_tenant')}
                                    </span>
                                </div>
                            </TableCell>
                            <TableCell className="text-right">{isAdmin && <EditDelete name={r.name} onEdit={() => setE(r)} onDelete={() => r.id && del.mutate(r.id)} />}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </ListShell>
    );
}

const FLAT = 'flat';

function TariffsTab({ isAdmin, site, setSite }: TabProps) {
    const { t, i18n } = useTranslation();
    const lang = i18n.language.startsWith('en') ? 'en' : 'it';
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-tariffs'], queryFn: tenantBillingApi.tariffs });
    const cals = useQuery({ queryKey: ['automation-calendars', 'pick'], queryFn: automationApi.calendars, retry: false });
    const [e, setE] = useState<Tariff | null>(null);
    const save = useSaver('tb-tariffs', (x: Tariff) => tenantBillingApi.saveTariff(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteTariff(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-tariffs'] }), onError: (er) => showApiError(er) });
    const bands = (cal: string) => (cal === '' ? [FLAT] : cal === 'it-arera-f123' ? ['F1', 'F2', 'F3'] : ['peak', 'offpeak']);
    // The API lists them all: the ones of the site picked are its own and those of every site.
    const rows = (list.data ?? []).filter((x) => !site || !x.site_id || x.site_id === site);
    const query = { ...list, data: list.data && rows } as UseQueryResult<Tariff[]>;
    return (
        <ListShell site={site} setSite={setSite} query={query} icon={Receipt} empty={t('tb.no_tariffs')} emptyHint={t('tb.no_tariffs_hint')} addLabel={t('tb.new_tariff')}
            add={isAdmin ? () => setE({ site_id: site || null, name: '', utility: 'electricity', calendar: 'it-arera-f123', holiday_calendar_id: null, prices: { F1: 0, F2: 0, F3: 0 }, fixed_monthly: 0, vat_pct: 22, valid_from: '', valid_to: '', currency: 'EUR' }) : undefined}
            dialog={e && (
                <EditDialog title={e.id ? t('tb.edit_tariff') : t('tb.new_tariff')} onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} missing={[!e.name.trim() && t('tb.name')]}>
                    <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2">
                        <Field label={t('tb.name')} htmlFor="tf-name" className="sm:col-span-2"><Input id="tf-name" value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                        <Field label={t('tb.utility_label')}><UtilitySelect value={e.utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                        <Field label={t('tb.site')}><SiteSelect value={e.site_id ?? 0} onChange={(v) => setE({ ...e, site_id: v || null })} allowAll className="w-full" /></Field>
                    </div>
                    <Group title={t('tb.prices')} hint={t('tb.prices_hint')}>
                        <Field label={t('tb.bands')}>
                            <Choice label={t('tb.bands')} value={e.calendar || FLAT} onChange={(v) => {
                                const cal = v === FLAT ? '' : v;
                                setE({ ...e, calendar: cal, prices: Object.fromEntries(bands(cal).map((b) => [b, e.prices[b] ?? 0])) });
                            }} items={[{ value: FLAT, label: t('tb.flat') }, { value: 'it-arera-f123', label: t('tb.bands_f123') }, { value: 'peak-offpeak', label: t('tb.peak_offpeak') }]} />
                        </Field>
                        <Field label={t('tb.holiday_calendar')}>
                            <Choice label={t('tb.holiday_calendar')} value={String(e.holiday_calendar_id ?? 0)} disabled={!e.calendar} onChange={(v) => setE({ ...e, holiday_calendar_id: Number(v) || null })}
                                items={[{ value: '0', label: t('tb.none') }, ...(cals.data ?? []).map((c) => ({ value: String(c.id), label: c.name }))]} />
                        </Field>
                        <div className="grid grid-cols-3 gap-4 sm:col-span-2">
                            {Object.keys(e.prices).map((b) => (
                                <Field key={b} label={bandName(t, b)} htmlFor={`tf-${b}`}>
                                    <Input id={`tf-${b}`} type="number" min={0} step={0.0001} value={e.prices[b]} onChange={(ev) => setE({ ...e, prices: { ...e.prices, [b]: Number(ev.target.value) } })} />
                                </Field>
                            ))}
                        </div>
                        <Field label={t('tb.fixed_monthly')} htmlFor="tf-fixed" className="max-w-44"><Input id="tf-fixed" type="number" min={0} step={0.01} value={e.fixed_monthly} onChange={(ev) => setE({ ...e, fixed_monthly: Number(ev.target.value) })} /></Field>
                        <Field label={t('tb.vat_pct')} htmlFor="tf-vat" className="max-w-44"><Input id="tf-vat" type="number" min={0} max={100} value={e.vat_pct} onChange={(ev) => setE({ ...e, vat_pct: Number(ev.target.value) })} /></Field>
                    </Group>
                    <Group title={t('tb.validity')}>
                        <Field label={t('tb.valid_from')} htmlFor="tf-from"><Input id="tf-from" type="date" value={e.valid_from} onChange={(ev) => setE({ ...e, valid_from: ev.target.value })} /></Field>
                        <Field label={t('tb.valid_to')} htmlFor="tf-to" optional><Input id="tf-to" type="date" value={e.valid_to} onChange={(ev) => setE({ ...e, valid_to: ev.target.value })} /></Field>
                    </Group>
                </EditDialog>
            )}>
            <Table>
                <TableHeader><TableRow>
                    <TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.prices')}</TableHead><TableHead className="text-right">{t('tb.fixed_monthly')}</TableHead>
                    <TableHead className="text-right">{t('tb.vat')}</TableHead><TableHead>{t('tb.validity')}</TableHead><TableHead><span className="sr-only">{t('common.actions')}</span></TableHead>
                </TableRow></TableHeader>
                <TableBody>
                    {rows.map((x) => (
                        <TableRow key={x.id}>
                            <TableCell><div><span className="font-medium">{x.name}</span><span className="block text-xs text-muted-foreground">{t(`tb.utility.${x.utility}`)}</span></div></TableCell>
                            <TableCell>
                                <span className="flex flex-wrap gap-x-4 max-sm:justify-end">
                                    {Object.entries(x.prices).map(([b, p]) => (
                                        <span key={b} className="whitespace-nowrap"><span className="text-muted-foreground">{bandName(t, b)}</span> {p.toLocaleString(i18n.language, { maximumFractionDigits: 5 })}</span>
                                    ))}
                                </span>
                            </TableCell>
                            <TableCell className="text-right">{money(x.fixed_monthly, x.currency, lang)}</TableCell>
                            <TableCell className="text-right"><Figure v={x.vat_pct} unit="%" /></TableCell>
                            <TableCell><span><Validity from={x.valid_from} to={x.valid_to} /></span></TableCell>
                            <TableCell className="text-right">{isAdmin && <EditDelete name={x.name} onEdit={() => setE(x)} onDelete={() => x.id && del.mutate(x.id)} />}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
        </ListShell>
    );
}

export default function TenantSetupPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    if (!selectedOrgId) return <PickOrg title={t('tb.setup_title')} />;
    const tab = { site, setSite, isAdmin };
    return (
        <div className="space-y-6">
            <PageHeader title={t('tb.setup_title')} description={t('tb.setup_page_hint')}
                breadcrumbs={[{ label: t('tb.title'), to: '/tenant-billing' }, { label: t('tb.setup_title') }]} />
            <Tabs defaultValue="tenants" className="space-y-4">
                <TabsList>
                    <TabsTrigger value="tenants">{t('tb.tab_tenants')}</TabsTrigger>
                    <TabsTrigger value="units">{t('tb.tab_units')}</TabsTrigger>
                    <TabsTrigger value="meters">{t('tb.tab_meters')}</TabsTrigger>
                    <TabsTrigger value="rules">{t('tb.tab_rules')}</TabsTrigger>
                    <TabsTrigger value="tariffs">{t('tb.tab_tariffs')}</TabsTrigger>
                </TabsList>
                <TabsContent value="tenants"><TenantsTab {...tab} /></TabsContent>
                <TabsContent value="units"><UnitsTab {...tab} /></TabsContent>
                <TabsContent value="meters"><MetersTab {...tab} /></TabsContent>
                <TabsContent value="rules"><RulesTab {...tab} /></TabsContent>
                <TabsContent value="tariffs"><TariffsTab {...tab} /></TabsContent>
            </Tabs>
        </div>
    );
}
