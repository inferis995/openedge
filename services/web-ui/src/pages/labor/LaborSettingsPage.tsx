import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Timer, Trash2 } from '@/components/icons';
import { toast } from 'sonner';
import { laborApi, type Activity, type ActivityKind, type ActivityTarget, type LaborRole, type LaborSettings, type Operator, type SplitRule } from '@/api/labor';
import { areasApi } from '@/api/areas';
import { PersonSelect } from '@/components/quality/common';
import { Group, NumberField, Panel, PeopleList, SwitchRow } from '@/components/quality/settingsParts';
import { SaveBar } from '@/components/settings/SettingsForm';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Section } from '@/components/verticals/kit';
import { isLaborCode } from '@/lib/labor';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { money } from '@/lib/qualityNc';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

const RULES: SplitRule[] = ['split', 'full', 'exclusive'];
const KINDS: ActivityKind[] = ['direct', 'setup', 'indirect'];
const TARGETS: ActivityTarget[] = ['operation', 'order', 'work_order', 'none'];

function useLaborSettings() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['lab-settings', selectedOrgId], queryFn: laborApi.settings, enabled: !!selectedOrgId });
}

function useAreas() {
    const { selectedOrgId } = useNavigationStore();
    return useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll(), enabled: !!selectedOrgId });
}

/** What the server accepts (internal/labor/store.go). */
const inRange = (s: LaborSettings) => s.warn_before_min >= 0 && s.warn_before_min <= 120 && s.max_open_hours >= 1 && s.max_open_hours <= 24
    && s.default_crew > 0 && s.default_crew <= 50 && s.default_rate >= 0 && s.default_rate <= 10000;

function Rules({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const q = useLaborSettings();
    // What was changed here; the server's settings until then, so a refetch never undoes the typing.
    const [draft, setDraft] = useState<LaborSettings | null>(null);
    const s = draft ?? q.data;
    const save = useMutation({
        mutationFn: (v: LaborSettings) => laborApi.saveSettings(v),
        onSuccess: async () => { await qc.invalidateQueries({ queryKey: ['lab-settings'] }); setDraft(null); toast.success(t('lab.saved')); },
        onError: (e) => showApiError(e),
    });
    return (
        <Section title={t('lab.settings.rules')} description={admin ? t('lab.settings.rules_help') : t('qnc.settings.read_only')}>
            <Panel footer={admin && s ? <SaveBar dirty={!!draft} saving={save.isPending} valid={s.currency.length === 3 && inRange(s)} onSave={() => save.mutate(s)} onReset={() => setDraft(null)} /> : undefined}>
                <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
                    {s && (
                        <>
                            <Group title={t('lab.settings.split_rule')}>
                                <RadioGroup className="gap-0 divide-y" aria-label={t('lab.settings.split_rule')} disabled={!admin} value={s.split_rule} onValueChange={(v) => setDraft({ ...s, split_rule: v as SplitRule })}>
                                    {RULES.map((r) => (
                                        <label key={r} htmlFor={`l-rule-${r}`} className="flex cursor-pointer items-start gap-3 py-2.5 text-sm">
                                            <RadioGroupItem id={`l-rule-${r}`} value={r} className="mt-0.5" />
                                            <span><span className="font-medium">{t(`lab.settings.rule.${r}`)}</span><span className="block max-w-[72ch] text-muted-foreground">{t(`lab.settings.rule_help.${r}`)}</span></span>
                                        </label>
                                    ))}
                                </RadioGroup>
                            </Group>
                            <Group title={t('lab.settings.clocking')}>
                                <div className="divide-y">
                                    <SwitchRow id="l-shift" label={t('lab.settings.shift_end_stop')} checked={s.shift_end_stop} disabled={!admin} onChange={(v) => setDraft({ ...s, shift_end_stop: v })} />
                                    <SwitchRow id="l-kiosk" label={t('lab.settings.allow_kiosk')} hint={t('lab.settings.allow_kiosk_help')} checked={s.allow_kiosk} disabled={!admin} onChange={(v) => setDraft({ ...s, allow_kiosk: v })} />
                                    <SwitchRow id="l-wo" label={t('lab.settings.post_to_wo')} hint={t('lab.settings.post_to_wo_help')} checked={s.post_to_work_orders} disabled={!admin} onChange={(v) => setDraft({ ...s, post_to_work_orders: v })} />
                                </div>
                                <div className="grid gap-4 pt-1 sm:grid-cols-2">
                                    <NumberField id="l-warn" label={t('lab.settings.warn_before')} unit={t('lab.settings.minutes_before')} min={0} max={120} disabled={!admin} value={s.warn_before_min} onChange={(n) => setDraft({ ...s, warn_before_min: n || 0 })} />
                                    <NumberField id="l-max" label={t('lab.settings.max_open')} unit={t('lab.settings.hours')} min={1} max={24} disabled={!admin} value={s.max_open_hours} onChange={(n) => setDraft({ ...s, max_open_hours: n || 1 })} />
                                </div>
                            </Group>
                            <Group title={t('lab.settings.costs')}>
                                <div className="grid gap-4 sm:grid-cols-3">
                                    <NumberField id="l-crew" label={t('lab.settings.crew')} unit={t('lab.settings.people')} min={0.1} max={50} step={0.5} disabled={!admin} value={s.default_crew} onChange={(n) => setDraft({ ...s, default_crew: n || 1 })} />
                                    {admin && <>
                                        <NumberField id="l-rate" label={t('lab.settings.default_rate')} unit={t('lab.settings.per_hour', { currency: s.currency })} min={0} max={10000} step={0.5} value={s.default_rate} onChange={(n) => setDraft({ ...s, default_rate: n || 0 })} />
                                        <Field label={t('lab.settings.currency')} htmlFor="l-cur" hint={t('qnc.settings.currency_hint')}>
                                            <Input id="l-cur" className="w-28" maxLength={3} value={s.currency} onChange={(e) => setDraft({ ...s, currency: e.target.value.toUpperCase() })} />
                                        </Field>
                                    </>}
                                </div>
                            </Group>
                        </>
                    )}
                </QueryState>
            </Panel>
        </Section>
    );
}

function NewActivity({ onClose, onSaved }: { onClose: () => void; onSaved: () => void }) {
    const { t } = useTranslation();
    const [d, setD] = useState<Partial<Activity>>({ kind: 'indirect', target: 'none' });
    const badCode = !!d.code && !isLaborCode(d.code);
    const save = useMutation({ mutationFn: laborApi.saveActivity, onSuccess: () => { onSaved(); onClose(); }, onError: (e) => showApiError(e) });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('lab.settings.new_activity')}</DialogTitle>
                    <DialogDescription>{t('lab.settings.new_activity_help')}</DialogDescription>
                </DialogHeader>
                <form id="act-form" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (d.code && d.name && !badCode) save.mutate(d); }}>
                    <Field label={t('lab.settings.name')} htmlFor="a-name"><Input id="a-name" value={d.name ?? ''} onChange={(e) => setD({ ...d, name: e.target.value })} /></Field>
                    <Field label={t('lab.settings.code')} htmlFor="a-code" hint={t('lab.settings.code_hint')} error={badCode && t('lab.settings.code_wrong')}><Input id="a-code" value={d.code ?? ''} onChange={(e) => setD({ ...d, code: e.target.value.toLowerCase() })} /></Field>
                    <Field label={t('lab.settings.kind')} htmlFor="a-kind">
                        <NativeSelect id="a-kind" className="w-full" value={d.kind} onChange={(e) => setD({ ...d, kind: e.target.value as ActivityKind })}>
                            {KINDS.map((k) => <option key={k} value={k}>{t(`lab.kind_name.${k}`)}</option>)}</NativeSelect>
                    </Field>
                    <Field label={t('lab.settings.target')} htmlFor="a-target">
                        <NativeSelect id="a-target" className="w-full" value={d.target} onChange={(e) => setD({ ...d, target: e.target.value as ActivityTarget })}>
                            {TARGETS.map((k) => <option key={k} value={k}>{t(`lab.target.${k}`)}</option>)}</NativeSelect>
                    </Field>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="act-form" disabled={!d.code || !d.name || badCode || save.isPending}>{t('lab.settings.add_activity')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function Activities({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const [adding, setAdding] = useState(false);
    const q = useQuery({ queryKey: ['lab-acts-all', selectedOrgId], queryFn: () => laborApi.activities(true), enabled: !!selectedOrgId });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['lab-acts-all'] }); qc.invalidateQueries({ queryKey: ['lab-acts'] }); };
    const del = useMutation({ mutationFn: laborApi.deleteActivity, onSuccess: refresh, onError: (e) => showApiError(e) });
    const remove = async (a: Activity) => { if (await confirmAction({ title: t('lab.settings.delete_q', { name: a.name }), destructive: true })) del.mutate(a.id); };
    return (
        <Section title={t('lab.settings.activities')} description={t('lab.settings.activities_help')}
            actions={admin && <Button variant="outline" onClick={() => setAdding(true)}><Plus className="size-4" aria-hidden />{t('lab.settings.add_activity')}</Button>}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('lab.settings.name')}</TableHead><TableHead>{t('lab.settings.code')}</TableHead>
                            <TableHead>{t('lab.settings.kind')}</TableHead><TableHead>{t('lab.settings.target')}</TableHead>{admin && <TableHead className="w-12"><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                        <TableBody>
                            {(q.data ?? []).map((a) => (
                                <TableRow key={a.id}>
                                    <TableCell className={a.active ? 'font-medium' : 'text-muted-foreground'}><span>{a.name}{!a.active && <Badge variant="outline" className="ml-2">{t('qnc.settings.inactive')}</Badge>}</span></TableCell>
                                    <TableCell><span className="font-mono text-xs">{a.code}</span></TableCell>
                                    <TableCell>{t(`lab.kind_name.${a.kind}`)}</TableCell><TableCell>{t(`lab.target.${a.target}`)}</TableCell>
                                    {admin && <TableCell className="text-right"><IconButton icon={Trash2} label={t('lab.settings.delete', { name: a.name })} onClick={() => void remove(a)} /></TableCell>}
                                </TableRow>
                            ))}
                        </TableBody>
                    </Table>
                </div>
            </QueryState>
            {adding && <NewActivity onClose={() => setAdding(false)} onSaved={refresh} />}
        </Section>
    );
}

function NewRole({ currency, onClose }: { currency: string; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [role, setRole] = useState({ key: '', name: '', rate: '' });
    const badKey = !!role.key && !isLaborCode(role.key);
    const save = useMutation({
        mutationFn: () => laborApi.saveRole({ key: role.key, name: role.name, hourly_rate: Number(role.rate) || 0 }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['lab-roles'] }); onClose(); }, onError: (e) => showApiError(e),
    });
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('lab.settings.new_role')}</DialogTitle>
                    <DialogDescription>{t('lab.settings.new_role_help')}</DialogDescription>
                </DialogHeader>
                <form id="role-form" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (role.key && role.name && !badKey) save.mutate(); }}>
                    <Field label={t('lab.settings.name')} htmlFor="ro-name"><Input id="ro-name" value={role.name} onChange={(e) => setRole({ ...role, name: e.target.value })} /></Field>
                    <Field label={t('lab.settings.key')} htmlFor="ro-key" hint={t('lab.settings.code_hint')} error={badKey && t('lab.settings.code_wrong')}><Input id="ro-key" value={role.key} onChange={(e) => setRole({ ...role, key: e.target.value.toLowerCase() })} /></Field>
                    <Field label={t('lab.settings.rate')} htmlFor="ro-rate" optional>
                        <div className="flex items-center gap-2"><Input id="ro-rate" type="number" min={0} step={0.5} className="w-28" value={role.rate} onChange={(e) => setRole({ ...role, rate: e.target.value })} />
                            <span className="text-sm text-muted-foreground">{t('lab.settings.per_hour', { currency })}</span></div>
                    </Field>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="role-form" disabled={!role.key || !role.name || badKey || save.isPending}>{t('lab.settings.add_role')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function NewOperator({ roles, currency, onClose, onSaved }: { roles: LaborRole[]; currency: string; onClose: () => void; onSaved: () => void }) {
    const { t } = useTranslation();
    const areas = useAreas();
    const [d, setD] = useState<Partial<Operator>>({});
    const save = useMutation({ mutationFn: laborApi.saveOperator, onSuccess: () => { onSaved(); onClose(); }, onError: (e) => showApiError(e) });
    const enough = (!!d.name || !!d.user_id) && (!!d.user_id || !!d.badge);
    return (
        <Dialog open onOpenChange={(o) => !o && onClose()}>
            <DialogContent className="max-w-lg">
                <DialogHeader>
                    <DialogTitle>{t('lab.settings.new_operator')}</DialogTitle>
                    <DialogDescription>{t('lab.settings.new_operator_help')}</DialogDescription>
                </DialogHeader>
                <form id="op-form" className="grid gap-4 sm:grid-cols-2" onSubmit={(e) => { e.preventDefault(); if (enough) save.mutate(d); }}>
                    <Field label={t('lab.settings.user')} htmlFor="o-user"><PersonSelect id="o-user" value={d.user_id ?? ''} onChange={(v) => setD({ ...d, user_id: v || undefined })} /></Field>
                    <Field label={t('lab.settings.name')} htmlFor="o-name" optional={!!d.user_id}><Input id="o-name" value={d.name ?? ''} onChange={(e) => setD({ ...d, name: e.target.value })} /></Field>
                    <Field label={t('lab.settings.badge')} htmlFor="o-badge" optional={!!d.user_id}><Input id="o-badge" value={d.badge ?? ''} onChange={(e) => setD({ ...d, badge: e.target.value })} /></Field>
                    <Field label={t('lab.settings.role')} htmlFor="o-role" optional>
                        <NativeSelect id="o-role" className="w-full" value={d.role_id ?? ''} onChange={(e) => setD({ ...d, role_id: e.target.value ? Number(e.target.value) : undefined })}>
                            <option value="">{t('lab.settings.none')}</option>{roles.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}</NativeSelect>
                    </Field>
                    <Field label={t('lab.settings.area')} htmlFor="o-area" optional>
                        <NativeSelect id="o-area" className="w-full" value={d.area_id ?? ''} onChange={(e) => setD({ ...d, area_id: e.target.value ? Number(e.target.value) : undefined })}>
                            <option value="">{t('lab.settings.none')}</option>{(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</NativeSelect>
                    </Field>
                    <Field label={t('lab.settings.own_rate')} htmlFor="o-rate" optional hint={t('lab.settings.own_rate_hint')}>
                        <div className="flex items-center gap-2"><Input id="o-rate" className="w-28" type="number" min={0} step={0.5} value={d.hourly_rate ?? ''} onChange={(e) => setD({ ...d, hourly_rate: e.target.value ? Number(e.target.value) : null })} />
                            <span className="text-sm text-muted-foreground">{t('lab.settings.per_hour', { currency })}</span></div>
                    </Field>
                </form>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button type="submit" form="op-form" disabled={!enough || save.isPending}>{t('lab.settings.add_operator')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function Operators({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const [adding, setAdding] = useState<'role' | 'operator' | null>(null);
    const currency = useLaborSettings().data?.currency || 'EUR';
    const ops = useQuery({ queryKey: ['lab-operators', selectedOrgId], queryFn: laborApi.operators, enabled: !!selectedOrgId });
    const roles = useQuery({ queryKey: ['lab-roles', selectedOrgId], queryFn: laborApi.roles, enabled: !!selectedOrgId });
    const refresh = () => qc.invalidateQueries({ queryKey: ['lab-operators'] });
    const del = useMutation({ mutationFn: laborApi.deleteOperator, onSuccess: refresh, onError: (e) => showApiError(e) });
    const remove = async (o: Operator) => { if (await confirmAction({ title: t('lab.settings.delete_q', { name: o.name }), destructive: true })) del.mutate(o.id); };
    const rate = (n: number) => t('lab.settings.per_hour', { currency: money(n, currency, i18n.language) });
    return (
        <>
            <Section title={t('lab.settings.operators')} description={t('lab.settings.operators_help')}
                actions={admin && <Button variant="outline" onClick={() => setAdding('operator')}><Plus className="size-4" aria-hidden />{t('lab.settings.add_operator')}</Button>}>
                <QueryState isLoading={ops.isLoading} error={ops.error} onRetry={() => void ops.refetch()}>
                    {(ops.data ?? []).length === 0 ? (
                        <div className="rounded-lg border bg-card"><EmptyState icon={Timer} title={t('lab.settings.no_operators')} description={t('lab.settings.no_operators_hint')} /></div>
                    ) : (
                        <div className="overflow-hidden rounded-lg border bg-card">
                            <Table>
                                <TableHeader><TableRow><TableHead>{t('lab.settings.name')}</TableHead><TableHead>{t('lab.settings.user')}</TableHead><TableHead>{t('lab.settings.badge')}</TableHead>
                                    <TableHead>{t('lab.settings.role')}</TableHead><TableHead>{t('lab.settings.area')}</TableHead>{admin && <TableHead className="text-right">{t('lab.settings.rate')}</TableHead>}{admin && <TableHead className="w-12"><span className="sr-only">{t('common.actions')}</span></TableHead>}</TableRow></TableHeader>
                                <TableBody>
                                    {(ops.data ?? []).map((o) => (
                                        <TableRow key={o.id}>
                                            <TableCell className={o.active ? 'font-medium' : 'text-muted-foreground'}><span>{o.name}{!o.active && <Badge variant="outline" className="ml-2">{t('qnc.settings.inactive')}</Badge>}</span></TableCell>
                                            <TableCell>{o.username || '–'}</TableCell><TableCell>{o.badge || '–'}</TableCell>
                                            <TableCell>{o.role || '–'}</TableCell><TableCell>{o.area || '–'}</TableCell>
                                            {admin && <TableCell className="whitespace-nowrap text-right">{o.rate != null ? rate(o.rate) : '–'}</TableCell>}
                                            {admin && <TableCell className="text-right"><IconButton icon={Trash2} label={t('lab.settings.delete', { name: o.name })} onClick={() => void remove(o)} /></TableCell>}
                                        </TableRow>
                                    ))}
                                </TableBody>
                            </Table>
                        </div>
                    )}
                </QueryState>
            </Section>
            <Section title={t('lab.settings.roles')} description={t('lab.settings.roles_help')}
                actions={admin && <Button variant="outline" onClick={() => setAdding('role')}><Plus className="size-4" aria-hidden />{t('lab.settings.add_role')}</Button>}>
                <QueryState isLoading={roles.isLoading} error={roles.error} onRetry={() => void roles.refetch()}>
                    <div className="rounded-lg border bg-card">
                        {(roles.data ?? []).length === 0 ? <p className="px-4 py-3 text-sm text-muted-foreground">{t('lab.settings.no_roles')}</p> : (
                            <ul className="divide-y text-sm">{(roles.data ?? []).map((r) => (
                                <li key={r.id} className="flex min-h-11 items-center justify-between gap-4 px-4 py-2"><span className="font-medium">{r.name}</span>{admin && r.hourly_rate !== undefined && <span>{rate(r.hourly_rate)}</span>}</li>
                            ))}</ul>
                        )}
                    </div>
                </QueryState>
            </Section>
            {adding === 'role' && <NewRole currency={currency} onClose={() => setAdding(null)} />}
            {adding === 'operator' && <NewOperator roles={roles.data ?? []} currency={currency} onClose={() => setAdding(null)} onSaved={refresh} />}
        </>
    );
}

function Supervisors({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['lab-supervisors', selectedOrgId], queryFn: laborApi.supervisors, enabled: !!selectedOrgId });
    const areas = useAreas();
    const [user, setUser] = useState<number | ''>('');
    const [area, setArea] = useState<number | ''>('');
    const add = useMutation({ mutationFn: () => laborApi.addSupervisor(user as number, area || null),
        onSuccess: () => { setUser(''); setArea(''); qc.invalidateQueries({ queryKey: ['lab-supervisors'] }); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: laborApi.removeSupervisor, onSuccess: () => qc.invalidateQueries({ queryKey: ['lab-supervisors'] }), onError: (e) => showApiError(e) });
    const remove = async (id: number, name: string) => { if (await confirmAction({ title: t('lab.settings.remove_supervisor_q', { name }), confirmLabel: t('qnc.settings.remove'), destructive: true })) del.mutate(id); };
    return (
        <Section title={t('lab.settings.supervisors')} description={t('lab.settings.supervisors_help')}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()}>
                <PeopleList people={(q.data ?? []).map((s) => ({ id: s.id, name: s.name, note: s.area || t('lab.settings.whole_org') }))} empty={t('lab.settings.no_supervisors')}
                    removeLabel={(name) => t('qnc.settings.remove_manager', { name })} onRemove={admin ? (id, name) => void remove(id, name) : undefined}>
                    {admin && <>
                        <div className="w-full sm:w-64"><PersonSelect label={t('lab.settings.new_supervisor')} value={user} onChange={setUser} allowNone={false} /></div>
                        <NativeSelect className="max-sm:w-full" aria-label={t('lab.settings.area')} value={area} onChange={(e) => setArea(e.target.value ? Number(e.target.value) : '')}>
                            <option value="">{t('lab.settings.whole_org')}</option>{(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</NativeSelect>
                        <Button variant="outline" disabled={!user || add.isPending} onClick={() => add.mutate()}>{t('lab.add')}</Button>
                    </>}
                </PeopleList>
            </QueryState>
        </Section>
    );
}

/** Impostazioni › Moduli › Ore operatore. */
export default function LaborSettingsPage() {
    const { t } = useTranslation();
    const admin = useAuthStore().isAdmin();
    return (
        <div className="space-y-8">
            <SettingsPageHeader title={t('lab.settings.title')} description={t('lab.settings.help')} />
            <Rules admin={admin} />
            <Activities admin={admin} />
            <Operators admin={admin} />
            <Supervisors admin={admin} />
            <Section title={t('lab.settings.privacy')}><p className="max-w-[80ch] text-sm">{t('lab.settings.gdpr')}</p></Section>
        </div>
    );
}
