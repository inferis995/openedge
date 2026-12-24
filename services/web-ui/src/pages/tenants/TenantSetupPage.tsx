import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Pencil, Plus, Settings2, Trash2 } from '@/components/icons';

import { automationApi } from '@/api/automation';
import {
    tenantBillingApi, type BillingMeter, type ManualReading, type Method, type Rule, type Tariff, type Tenant, type Unit, type Utility,
} from '@/api/tenantBilling';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { SiteSelect } from '@/components/buildings/SiteSelect';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { sharesTotal } from '@/lib/tenantBilling';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// The set-up of tenant billing (docs/modules/TENANT_BILLING.md): tenants and
// their units, the Energia meters' billing options and manual readings,
// allocation rules, tariffs.

const UTILITIES: Utility[] = ['electricity', 'thermal', 'cooling', 'water', 'gas'];
const METHODS: Method[] = ['shares', 'area', 'consumption'];

function Field({ label, children }: { label: string; children: ReactNode }) {
    return <div className="grid gap-1"><Label>{label}</Label>{children}</div>;
}

function UtilitySelect({ value, onChange }: { value: Utility; onChange: (u: Utility) => void }) {
    const { t } = useTranslation();
    return (
        <Select value={value} onValueChange={(v) => onChange(v as Utility)}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>{UTILITIES.map((u) => <SelectItem key={u} value={u}>{t(`tb.utility.${u}`)}</SelectItem>)}</SelectContent>
        </Select>
    );
}

function EditDialog({ title, open, onClose, onSave, saving, valid = true, children }: {
    title: string; open: boolean; onClose: () => void; onSave: () => void; saving: boolean; valid?: boolean; children: ReactNode;
}) {
    const { t } = useTranslation();
    return (
        <Dialog open={open} onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-2xl max-h-[90vh] overflow-y-auto">
                <DialogHeader><DialogTitle>{title}</DialogTitle><DialogDescription>{t('tb.setup_hint')}</DialogDescription></DialogHeader>
                <div className="grid gap-3 sm:grid-cols-2">{children}</div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || saving} onClick={onSave}>{t('common.save')}</Button>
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

function DeleteButton({ what, onDelete }: { what: string; onDelete: () => void }) {
    const { t } = useTranslation();
    return (
        <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.delete')} onClick={async () => {
            if (await confirmAction({ title: t('tb.confirm_delete', { what }), destructive: true })) onDelete();
        }}><Trash2 size={16} /></Button>
    );
}

function TenantsTab({ site, isAdmin }: { site: number; isAdmin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Tenant | null>(null);
    const save = useSaver('tb-tenants', (x: Tenant) => tenantBillingApi.saveTenant(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteTenant(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-tenants'] }), onError: (er) => showApiError(er) });
    const set = (p: Partial<Tenant>) => e && setE({ ...e, ...p });
    return (
        <Card><CardContent className="pt-4 space-y-2">
            {isAdmin && <Button size="sm" className="gap-1" disabled={!site} onClick={() => setE({ site_id: site, name: '', vat_number: '', fiscal_code: '', contact_name: '', email: '', phone: '', address: '', contract_from: '', contract_to: '', billing_cycle: 'monthly', notes: '', active: true })}><Plus size={16} />{t('tb.new_tenant')}</Button>}
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.vat_number')}</TableHead><TableHead>{t('tb.contract')}</TableHead><TableHead className="text-right">m²</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((x) => (
                        <TableRow key={x.id}>
                            <TableCell className="text-sm">{x.name}{!x.active && <span className="text-xs text-muted-foreground"> ({t('tb.inactive')})</span>}</TableCell>
                            <TableCell className="text-xs">{x.vat_number || x.fiscal_code}</TableCell>
                            <TableCell className="text-xs">{x.contract_from || '…'} – {x.contract_to || '…'} · {t(`tb.cycle_${x.billing_cycle}`)}</TableCell>
                            <TableCell className="text-right tabular-nums">{x.area_m2}</TableCell>
                            <TableCell className="text-right">{isAdmin && <>
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setE(x)}><Pencil size={16} /></Button>
                                <DeleteButton what={x.name} onDelete={() => x.id && del.mutate(x.id)} /></>}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {e && <EditDialog title={e.id ? t('tb.edit_tenant') : t('tb.new_tenant')} open onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} valid={!!e.name.trim()}>
                <Field label={t('tb.name')}><Input value={e.name} onChange={(ev) => set({ name: ev.target.value })} /></Field>
                <Field label={t('tb.site')}><SiteSelect value={e.site_id} onChange={(v) => set({ site_id: v })} className="w-full" /></Field>
                <Field label={t('tb.vat_number')}><Input value={e.vat_number} onChange={(ev) => set({ vat_number: ev.target.value })} /></Field>
                <Field label={t('tb.fiscal_code')}><Input value={e.fiscal_code} onChange={(ev) => set({ fiscal_code: ev.target.value })} /></Field>
                <Field label={t('tb.contact')}><Input value={e.contact_name} onChange={(ev) => set({ contact_name: ev.target.value })} /></Field>
                <Field label={t('tb.email')}><Input value={e.email} onChange={(ev) => set({ email: ev.target.value })} /></Field>
                <Field label={t('tb.address')}><Input value={e.address} onChange={(ev) => set({ address: ev.target.value })} /></Field>
                <Field label={t('tb.cycle')}>
                    <Select value={e.billing_cycle} onValueChange={(v) => set({ billing_cycle: v as Tenant['billing_cycle'] })}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>{(['monthly', 'bimonthly', 'quarterly', 'custom'] as const).map((c) => <SelectItem key={c} value={c}>{t(`tb.cycle_${c}`)}</SelectItem>)}</SelectContent>
                    </Select>
                </Field>
                <Field label={t('tb.contract_from')}><Input type="date" value={e.contract_from} onChange={(ev) => set({ contract_from: ev.target.value })} /></Field>
                <Field label={t('tb.contract_to')}><Input type="date" value={e.contract_to} onChange={(ev) => set({ contract_to: ev.target.value })} /></Field>
                <label className="flex items-center gap-2 text-sm"><Switch checked={e.active} onCheckedChange={(v) => set({ active: v })} />{t('tb.active')}</label>
            </EditDialog>}
        </CardContent></Card>
    );
}

function UnitsTab({ site, isAdmin }: { site: number; isAdmin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-units', site], queryFn: () => tenantBillingApi.units(site || undefined) });
    const tenants = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Unit | null>(null);
    const save = useSaver('tb-units', (x: Unit) => tenantBillingApi.saveUnit(x), () => { setE(null); qc.invalidateQueries({ queryKey: ['tb-tenants'] }); });
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteUnit(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-units'] }), onError: (er) => showApiError(er) });
    const name = (id: number | null) => tenants.data?.find((x) => x.id === id)?.name ?? t('tb.vacant');
    return (
        <Card><CardContent className="pt-4 space-y-2">
            {isAdmin && <Button size="sm" className="gap-1" disabled={!site} onClick={() => setE({ site_id: site, tenant_id: null, name: '', floor: '', area_m2: 0, notes: '' })}><Plus size={16} />{t('tb.new_unit')}</Button>}
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.floor')}</TableHead><TableHead>{t('tb.tenant')}</TableHead><TableHead className="text-right">m²</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((x) => (
                        <TableRow key={x.id}>
                            <TableCell className="text-sm">{x.name}</TableCell><TableCell className="text-xs">{x.floor}</TableCell>
                            <TableCell className="text-xs">{name(x.tenant_id)}</TableCell><TableCell className="text-right tabular-nums">{x.area_m2}</TableCell>
                            <TableCell className="text-right">{isAdmin && <>
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setE(x)}><Pencil size={16} /></Button>
                                <DeleteButton what={x.name} onDelete={() => x.id && del.mutate(x.id)} /></>}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {e && <EditDialog title={e.id ? t('tb.edit_unit') : t('tb.new_unit')} open onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} valid={!!e.name.trim()}>
                <Field label={t('tb.name')}><Input value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                <Field label={t('tb.floor')}><Input value={e.floor} onChange={(ev) => setE({ ...e, floor: ev.target.value })} /></Field>
                <Field label="m²"><Input type="number" min={0} value={e.area_m2} onChange={(ev) => setE({ ...e, area_m2: Number(ev.target.value) })} /></Field>
                <Field label={t('tb.tenant')}>
                    <Select value={String(e.tenant_id ?? 0)} onValueChange={(v) => setE({ ...e, tenant_id: Number(v) || null })}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="0">{t('tb.vacant')}</SelectItem>
                            {(tenants.data ?? []).map((x) => <SelectItem key={x.id} value={String(x.id)}>{x.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>
            </EditDialog>}
        </CardContent></Card>
    );
}

function MetersTab({ site, isAdmin }: { site: number; isAdmin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-meters', site], queryFn: () => tenantBillingApi.meters(site || undefined) });
    const [e, setE] = useState<BillingMeter | null>(null);
    const [reading, setReading] = useState<ManualReading | null>(null);
    const [open, setOpen] = useState<number | null>(null);
    const readings = useQuery({ queryKey: ['tb-readings', open], queryFn: () => tenantBillingApi.readings(open as number), enabled: !!open });
    const save = useSaver('tb-meters', (x: BillingMeter) => tenantBillingApi.saveMeter(x.meter_id, { utility: (x.utility || 'electricity') as Utility, rollover_at: x.rollover_at }), () => setE(null));
    const add = useSaver('tb-readings', (x: ManualReading) => tenantBillingApi.addReading(x), () => setReading(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteReading(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-readings'] }), onError: (er) => showApiError(er) });
    return (
        <Card><CardContent className="pt-4 space-y-2">
            <p className="text-xs text-muted-foreground">{t('tb.meters_hint')}</p>
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.meter')}</TableHead><TableHead>{t('tb.utility_label')}</TableHead><TableHead>{t('tb.mode')}</TableHead><TableHead>{t('tb.rollover_at')}</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((m) => (
                        <TableRow key={m.meter_id}>
                            <TableCell className="text-sm">{m.name}<span className="block text-xs text-muted-foreground">{m.tag_id ? `tag ${m.tag_id}` : t('tb.manual_only')} ×{m.multiplier}</span></TableCell>
                            <TableCell className="text-xs">{m.utility ? t(`tb.utility.${m.utility}`) : '—'}{!m.configured && ` (${t('tb.default')})`}</TableCell>
                            <TableCell className="text-xs">{m.mode}</TableCell>
                            <TableCell className="text-xs tabular-nums">{m.rollover_at ?? '—'}</TableCell>
                            <TableCell className="text-right whitespace-nowrap">
                                <Button size="sm" variant="ghost" onClick={() => setOpen(open === m.meter_id ? null : m.meter_id)}>{t('tb.readings')}</Button>
                                {isAdmin && <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setE(m)}><Pencil size={16} /></Button>}
                            </TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {open && (
                <div className="rounded-md border p-2 space-y-2">
                    {isAdmin && <Button size="sm" variant="outline" className="gap-1" onClick={() => setReading({ meter_id: open, at: new Date().toISOString().slice(0, 16), value: 0, kind: 'reading', note: '' })}><Plus size={16} />{t('tb.add_reading')}</Button>}
                    <Table><TableBody>
                        {(readings.data ?? []).map((r) => (
                            <TableRow key={r.id}>
                                <TableCell className="text-xs">{new Date(r.at).toLocaleString(i18n.language)}</TableCell>
                                <TableCell className="text-xs">{t(`tb.reading_${r.kind}`)}</TableCell>
                                <TableCell className="text-xs tabular-nums">{r.value}</TableCell>
                                <TableCell className="text-xs">{r.note} {r.by && `(${r.by})`}</TableCell>
                                <TableCell className="text-right">{isAdmin && <DeleteButton what={t('tb.reading')} onDelete={() => r.id && del.mutate(r.id)} />}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody></Table>
                </div>
            )}
            {e && <EditDialog title={e.name} open onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending}>
                <Field label={t('tb.utility_label')}><UtilitySelect value={(e.utility || 'electricity') as Utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                <Field label={t('tb.rollover_at')}><Input type="number" min={0} placeholder="1000000" value={e.rollover_at ?? ''} onChange={(ev) => setE({ ...e, rollover_at: ev.target.value === '' ? null : Number(ev.target.value) })} /></Field>
            </EditDialog>}
            {reading && <EditDialog title={t('tb.add_reading')} open onClose={() => setReading(null)} onSave={() => add.mutate({ ...reading, at: new Date(reading.at).toISOString() })} saving={add.isPending}>
                <Field label={t('tb.when')}><Input type="datetime-local" value={reading.at} onChange={(ev) => setReading({ ...reading, at: ev.target.value })} /></Field>
                <Field label={t('tb.value')}><Input type="number" min={0} value={reading.value} onChange={(ev) => setReading({ ...reading, value: Number(ev.target.value) })} /></Field>
                <Field label={t('tb.reading_kind')}>
                    <Select value={reading.kind} onValueChange={(v) => setReading({ ...reading, kind: v as ManualReading['kind'] })}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>{(['reading', 'replace_old', 'replace_new'] as const).map((k) => <SelectItem key={k} value={k}>{t(`tb.reading_${k}`)}</SelectItem>)}</SelectContent>
                    </Select>
                </Field>
                <Field label={t('tb.note')}><Input value={reading.note} onChange={(ev) => setReading({ ...reading, note: ev.target.value })} /></Field>
            </EditDialog>}
        </CardContent></Card>
    );
}

function RulesTab({ site, isAdmin }: { site: number; isAdmin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-rules', site], queryFn: () => tenantBillingApi.rules(site || undefined) });
    const meters = useQuery({ queryKey: ['tb-meters', site], queryFn: () => tenantBillingApi.meters(site || undefined) });
    const tenants = useQuery({ queryKey: ['tb-tenants', site], queryFn: () => tenantBillingApi.tenants(site || undefined) });
    const [e, setE] = useState<Rule | null>(null);
    const save = useSaver('tb-rules', (x: Rule) => tenantBillingApi.saveRule(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteRule(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-rules'] }), onError: (er) => showApiError(er) });
    const mName = (id: number) => meters.data?.find((m) => m.meter_id === id)?.name ?? `#${id}`;
    const toggle = (ids: number[], id: number) => (ids.includes(id) ? ids.filter((x) => x !== id) : [...ids, id]);
    const shares = e ? sharesTotal(e.shares) : { total: 0, ok: true };
    const valid = !!e && !!e.name.trim() && e.plus.length > 0 && (e.method !== 'shares' || shares.ok);
    return (
        <Card><CardContent className="pt-4 space-y-2">
            <p className="text-xs text-muted-foreground">{t('tb.rules_hint')}</p>
            {isAdmin && <Button size="sm" className="gap-1" disabled={!site} onClick={() => setE({ site_id: site, name: '', utility: 'electricity', plus: [], minus: [], method: 'shares', shares: [], tenant_ids: [], include_vacant: false, enabled: true, notes: '' })}><Plus size={16} />{t('tb.new_rule')}</Button>}
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.formula')}</TableHead><TableHead>{t('tb.method')}</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((r) => (
                        <TableRow key={r.id}>
                            <TableCell className="text-sm">{r.name}<span className="block text-xs text-muted-foreground">{t(`tb.utility.${r.utility}`)}{!r.enabled && ` · ${t('tb.inactive')}`}</span></TableCell>
                            <TableCell className="text-xs">{r.plus.map(mName).join(' + ')}{r.minus.length > 0 && ` − (${r.minus.map(mName).join(' + ')})`}</TableCell>
                            <TableCell className="text-xs">{t(`tb.method_${r.method}`)}{r.method === 'shares' && `: ${r.shares.map((s) => `${tenants.data?.find((x) => x.id === s.tenant_id)?.name ?? s.tenant_id} ${s.pct}%`).join(', ')}`}</TableCell>
                            <TableCell className="text-right">{isAdmin && <>
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setE(r)}><Pencil size={16} /></Button>
                                <DeleteButton what={r.name} onDelete={() => r.id && del.mutate(r.id)} /></>}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {e && <EditDialog title={e.id ? t('tb.edit_rule') : t('tb.new_rule')} open onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} valid={valid}>
                <Field label={t('tb.name')}><Input value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                <Field label={t('tb.utility_label')}><UtilitySelect value={e.utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                <Field label={t('tb.plus')}>
                    <div className="grid gap-1 max-h-32 overflow-y-auto rounded border p-2">{(meters.data ?? []).map((m) => (
                        <label key={m.meter_id} className="flex items-center gap-2 text-xs"><Checkbox checked={e.plus.includes(m.meter_id)} onCheckedChange={() => setE({ ...e, plus: toggle(e.plus, m.meter_id), minus: e.minus.filter((x) => x !== m.meter_id) })} />{m.name}</label>
                    ))}</div>
                </Field>
                <Field label={t('tb.minus')}>
                    <div className="grid gap-1 max-h-32 overflow-y-auto rounded border p-2">{(meters.data ?? []).map((m) => (
                        <label key={m.meter_id} className="flex items-center gap-2 text-xs"><Checkbox checked={e.minus.includes(m.meter_id)} disabled={e.plus.includes(m.meter_id)} onCheckedChange={() => setE({ ...e, minus: toggle(e.minus, m.meter_id) })} />{m.name}</label>
                    ))}</div>
                </Field>
                <Field label={t('tb.method')}>
                    <Select value={e.method} onValueChange={(v) => setE({ ...e, method: v as Method })}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>{METHODS.map((m) => <SelectItem key={m} value={m}>{t(`tb.method_${m}`)}</SelectItem>)}</SelectContent>
                    </Select>
                </Field>
                <div className="grid gap-1 sm:col-span-2">
                    <Label>{e.method === 'shares' ? t('tb.shares', { total: shares.total }) : t('tb.participants')}</Label>
                    {(tenants.data ?? []).map((x) => {
                        const sh = e.shares.find((s) => s.tenant_id === x.id);
                        return (
                            <div key={x.id} className="flex items-center gap-2 text-sm">
                                {e.method === 'shares' ? <>
                                    <Input type="number" min={0} max={100} className="w-24" value={sh?.pct ?? ''} aria-label={x.name} onChange={(ev) => {
                                        const pct = Number(ev.target.value);
                                        const rest = e.shares.filter((s) => s.tenant_id !== x.id);
                                        setE({ ...e, shares: ev.target.value === '' || pct <= 0 ? rest : [...rest, { tenant_id: x.id as number, pct }] });
                                    }} /><span>% {x.name}</span></> : <label className="flex items-center gap-2"><Checkbox checked={e.tenant_ids.includes(x.id as number)} onCheckedChange={() => setE({ ...e, tenant_ids: toggle(e.tenant_ids, x.id as number) })} />{x.name}</label>}
                            </div>
                        );
                    })}
                    {e.method !== 'shares' && <p className="text-xs text-muted-foreground">{t('tb.participants_hint')}</p>}
                </div>
                {e.method === 'area' && <label className="flex items-center gap-2 text-sm"><Switch checked={e.include_vacant} onCheckedChange={(v) => setE({ ...e, include_vacant: v })} />{t('tb.include_vacant')}</label>}
                <label className="flex items-center gap-2 text-sm"><Switch checked={e.enabled} onCheckedChange={(v) => setE({ ...e, enabled: v })} />{t('tb.active')}</label>
            </EditDialog>}
        </CardContent></Card>
    );
}

function TariffsTab({ isAdmin, site }: { isAdmin: boolean; site: number }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const list = useQuery({ queryKey: ['tb-tariffs'], queryFn: tenantBillingApi.tariffs });
    const cals = useQuery({ queryKey: ['automation-calendars', 'pick'], queryFn: automationApi.calendars, retry: false });
    const [e, setE] = useState<Tariff | null>(null);
    const save = useSaver('tb-tariffs', (x: Tariff) => tenantBillingApi.saveTariff(x), () => setE(null));
    const del = useMutation({ mutationFn: (id: number) => tenantBillingApi.deleteTariff(id), onSuccess: () => qc.invalidateQueries({ queryKey: ['tb-tariffs'] }), onError: (er) => showApiError(er) });
    const bands = (cal: string) => (cal === '' ? ['flat'] : cal === 'it-arera-f123' ? ['F1', 'F2', 'F3'] : ['peak', 'offpeak']);
    return (
        <Card><CardContent className="pt-4 space-y-2">
            {isAdmin && <Button size="sm" className="gap-1" onClick={() => setE({ site_id: site || null, name: '', utility: 'electricity', calendar: 'it-arera-f123', holiday_calendar_id: null, prices: { F1: 0, F2: 0, F3: 0 }, fixed_monthly: 0, vat_pct: 22, valid_from: '', valid_to: '', currency: 'EUR' })}><Plus size={16} />{t('tb.new_tariff')}</Button>}
            <Table>
                <TableHeader><TableRow><TableHead>{t('tb.name')}</TableHead><TableHead>{t('tb.prices')}</TableHead><TableHead>{t('tb.fixed_monthly')}</TableHead><TableHead>{t('tb.validity')}</TableHead><TableHead /></TableRow></TableHeader>
                <TableBody>
                    {(list.data ?? []).map((x) => (
                        <TableRow key={x.id}>
                            <TableCell className="text-sm">{x.name}<span className="block text-xs text-muted-foreground">{t(`tb.utility.${x.utility}`)} · IVA {x.vat_pct}%</span></TableCell>
                            <TableCell className="text-xs">{Object.entries(x.prices).map(([b, p]) => `${b === 'flat' ? t('tb.flat') : b} ${p}`).join(' · ')}</TableCell>
                            <TableCell className="text-xs">{x.fixed_monthly} {x.currency}</TableCell>
                            <TableCell className="text-xs">{x.valid_from || '…'} – {x.valid_to || '…'}</TableCell>
                            <TableCell className="text-right">{isAdmin && <>
                                <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={t('common.edit')} onClick={() => setE(x)}><Pencil size={16} /></Button>
                                <DeleteButton what={x.name} onDelete={() => x.id && del.mutate(x.id)} /></>}</TableCell>
                        </TableRow>
                    ))}
                </TableBody>
            </Table>
            {e && <EditDialog title={e.id ? t('tb.edit_tariff') : t('tb.new_tariff')} open onClose={() => setE(null)} onSave={() => save.mutate(e)} saving={save.isPending} valid={!!e.name.trim()}>
                <Field label={t('tb.name')}><Input value={e.name} onChange={(ev) => setE({ ...e, name: ev.target.value })} /></Field>
                <Field label={t('tb.utility_label')}><UtilitySelect value={e.utility} onChange={(u) => setE({ ...e, utility: u })} /></Field>
                <Field label={t('tb.bands')}>
                    <Select value={e.calendar || 'flat'} onValueChange={(v) => {
                        const cal = v === 'flat' ? '' : v;
                        setE({ ...e, calendar: cal, prices: Object.fromEntries(bands(cal).map((b) => [b, e.prices[b] ?? 0])) });
                    }}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="flat">{t('tb.flat')}</SelectItem>
                            <SelectItem value="it-arera-f123">F1/F2/F3 (ARERA)</SelectItem>
                            <SelectItem value="peak-offpeak">{t('tb.peak_offpeak')}</SelectItem>
                        </SelectContent>
                    </Select>
                </Field>
                <Field label={t('tb.holiday_calendar')}>
                    <Select value={String(e.holiday_calendar_id ?? 0)} disabled={!e.calendar} onValueChange={(v) => setE({ ...e, holiday_calendar_id: Number(v) || null })}>
                        <SelectTrigger><SelectValue /></SelectTrigger>
                        <SelectContent>
                            <SelectItem value="0">{t('tb.none')}</SelectItem>
                            {(cals.data ?? []).map((c) => <SelectItem key={c.id} value={String(c.id)}>{c.name}</SelectItem>)}
                        </SelectContent>
                    </Select>
                </Field>
                {Object.keys(e.prices).map((b) => (
                    <Field key={b} label={`${t('tb.price')} ${b === 'flat' ? t('tb.flat') : b}`}>
                        <Input type="number" min={0} step={0.0001} value={e.prices[b]} onChange={(ev) => setE({ ...e, prices: { ...e.prices, [b]: Number(ev.target.value) } })} />
                    </Field>
                ))}
                <Field label={t('tb.fixed_monthly')}><Input type="number" min={0} step={0.01} value={e.fixed_monthly} onChange={(ev) => setE({ ...e, fixed_monthly: Number(ev.target.value) })} /></Field>
                <Field label={t('tb.vat_pct')}><Input type="number" min={0} max={100} value={e.vat_pct} onChange={(ev) => setE({ ...e, vat_pct: Number(ev.target.value) })} /></Field>
                <Field label={t('tb.site')}><SiteSelect value={e.site_id ?? 0} onChange={(v) => setE({ ...e, site_id: v || null })} allowAll className="w-full" /></Field>
                <Field label={t('tb.valid_from')}><Input type="date" value={e.valid_from} onChange={(ev) => setE({ ...e, valid_from: ev.target.value })} /></Field>
                <Field label={t('tb.valid_to')}><Input type="date" value={e.valid_to} onChange={(ev) => setE({ ...e, valid_to: ev.target.value })} /></Field>
            </EditDialog>}
        </CardContent></Card>
    );
}

export default function TenantSetupPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [site, setSite] = useState(0);
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('tb.pick_org')}</p>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('tb.setup_title')} icon={Settings2} description={t('tb.setup_page_hint')}
                breadcrumbs={[{ label: t('tb.title'), to: '/tenant-billing' }, { label: t('tb.setup_title') }]}
                actions={<SiteSelect value={site} onChange={setSite} allowAll />} />
            <Tabs defaultValue="tenants">
                <TabsList>
                    <TabsTrigger value="tenants">{t('tb.tab_tenants')}</TabsTrigger>
                    <TabsTrigger value="units">{t('tb.tab_units')}</TabsTrigger>
                    <TabsTrigger value="meters">{t('tb.tab_meters')}</TabsTrigger>
                    <TabsTrigger value="rules">{t('tb.tab_rules')}</TabsTrigger>
                    <TabsTrigger value="tariffs">{t('tb.tab_tariffs')}</TabsTrigger>
                </TabsList>
                <TabsContent value="tenants"><TenantsTab site={site} isAdmin={isAdmin} /></TabsContent>
                <TabsContent value="units"><UnitsTab site={site} isAdmin={isAdmin} /></TabsContent>
                <TabsContent value="meters"><MetersTab site={site} isAdmin={isAdmin} /></TabsContent>
                <TabsContent value="rules"><RulesTab site={site} isAdmin={isAdmin} /></TabsContent>
                <TabsContent value="tariffs"><TariffsTab site={site} isAdmin={isAdmin} /></TabsContent>
            </Tabs>
        </div>
    );
}
