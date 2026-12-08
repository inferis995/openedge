import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus, Timer, Trash2 } from 'lucide-react';
import { toast } from 'sonner';
import { laborApi, type Activity, type ActivityKind, type ActivityTarget, type LaborSettings, type Operator, type SplitRule } from '@/api/labor';
import { areasApi } from '@/api/areas';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Section } from '@/components/verticals/kit';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { PersonSelect } from '@/components/quality/common';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

const sel = 'h-10 rounded-md border border-input bg-background px-2 text-sm';

function Rules({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['lab-settings', selectedOrgId], queryFn: laborApi.settings, enabled: !!selectedOrgId });
    return (
        <Section title={t('lab.settings.rules')} description={t('lab.settings.rules_help')}>
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
                {q.data && <RulesFields key={q.dataUpdatedAt} initial={q.data} admin={admin} />}
            </QueryState>
        </Section>
    );
}

function RulesFields({ initial, admin }: { initial: LaborSettings; admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<LaborSettings>(initial);
    const save = useMutation({ mutationFn: () => laborApi.saveSettings(s),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['lab-settings'] }); toast.success(t('lab.saved')); }, onError: (e) => showApiError(e) });
    return (
        <>
                {s && (
                    <div className="space-y-3">
                        <fieldset className="space-y-2">
                            <legend className="text-sm font-medium">{t('lab.settings.split_rule')}</legend>
                            <div className="grid gap-2 md:grid-cols-3">
                                {(['split', 'full', 'exclusive'] as SplitRule[]).map((r) => (
                                    <label key={r} className={`cursor-pointer rounded-md border p-3 text-sm ${s.split_rule === r ? 'border-primary bg-primary/5' : ''}`}>
                                        <input type="radio" name="split" className="mr-2" disabled={!admin} checked={s.split_rule === r} onChange={() => setS({ ...s, split_rule: r })} />
                                        <b>{t(`lab.settings.rule.${r}`)}</b><span className="block text-xs text-muted-foreground">{t(`lab.settings.rule_help.${r}`)}</span>
                                    </label>
                                ))}
                            </div>
                        </fieldset>
                        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                            <label className="flex items-center justify-between gap-2 rounded-md border p-3 text-sm">{t('lab.settings.shift_end_stop')}
                                <Switch checked={s.shift_end_stop} disabled={!admin} onCheckedChange={(v) => setS({ ...s, shift_end_stop: v })} /></label>
                            <label className="flex items-center justify-between gap-2 rounded-md border p-3 text-sm">{t('lab.settings.allow_kiosk')}
                                <Switch checked={s.allow_kiosk} disabled={!admin} onCheckedChange={(v) => setS({ ...s, allow_kiosk: v })} /></label>
                            <label className="flex items-center justify-between gap-2 rounded-md border p-3 text-sm">{t('lab.settings.post_to_wo')}
                                <Switch checked={s.post_to_work_orders} disabled={!admin} onCheckedChange={(v) => setS({ ...s, post_to_work_orders: v })} /></label>
                            <div className="grid gap-1"><Label htmlFor="l-warn">{t('lab.settings.warn_before')}</Label>
                                <Input id="l-warn" type="number" min={0} max={120} disabled={!admin} value={s.warn_before_min} onChange={(e) => setS({ ...s, warn_before_min: Number(e.target.value) || 0 })} /></div>
                            <div className="grid gap-1"><Label htmlFor="l-max">{t('lab.settings.max_open')}</Label>
                                <Input id="l-max" type="number" min={1} max={24} disabled={!admin} value={s.max_open_hours} onChange={(e) => setS({ ...s, max_open_hours: Number(e.target.value) || 1 })} /></div>
                            <div className="grid gap-1"><Label htmlFor="l-crew">{t('lab.settings.crew')}</Label>
                                <Input id="l-crew" type="number" min={0.1} step={0.5} disabled={!admin} value={s.default_crew} onChange={(e) => setS({ ...s, default_crew: Number(e.target.value) || 1 })} /></div>
                            {admin && <>
                                <div className="grid gap-1"><Label htmlFor="l-rate">{t('lab.settings.default_rate')}</Label>
                                    <Input id="l-rate" type="number" min={0} step={0.5} value={s.default_rate} onChange={(e) => setS({ ...s, default_rate: Number(e.target.value) || 0 })} /></div>
                                <div className="grid gap-1"><Label htmlFor="l-cur">{t('lab.settings.currency')}</Label>
                                    <Input id="l-cur" maxLength={3} value={s.currency} onChange={(e) => setS({ ...s, currency: e.target.value.toUpperCase() })} /></div>
                            </>}
                        </div>
                        {admin && <div className="flex justify-end"><Button disabled={save.isPending} onClick={() => save.mutate()}>{t('lab.save')}</Button></div>}
                    </div>
                )}
        </>
    );
}

function Activities({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['lab-acts-all', selectedOrgId], queryFn: () => laborApi.activities(true), enabled: !!selectedOrgId });
    const [d, setD] = useState<Partial<Activity>>({ kind: 'indirect', target: 'none' });
    const refresh = () => { qc.invalidateQueries({ queryKey: ['lab-acts-all'] }); qc.invalidateQueries({ queryKey: ['lab-acts'] }); };
    const save = useMutation({ mutationFn: laborApi.saveActivity, onSuccess: () => { setD({ kind: 'indirect', target: 'none' }); refresh(); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: laborApi.deleteActivity, onSuccess: refresh, onError: (e) => showApiError(e) });
    return (
        <Section title={t('lab.settings.activities')} description={t('lab.settings.activities_help')}>
            <div className="overflow-x-auto rounded-md border">
                <Table>
                    <TableHeader><TableRow><TableHead>{t('lab.settings.code')}</TableHead><TableHead>{t('lab.settings.name')}</TableHead>
                        <TableHead>{t('lab.settings.kind')}</TableHead><TableHead>{t('lab.settings.target')}</TableHead><TableHead /></TableRow></TableHeader>
                    <TableBody>
                        {(q.data ?? []).map((a) => (
                            <TableRow key={a.id} className={a.active ? '' : 'opacity-60'}>
                                <TableCell className="font-mono text-xs">{a.code}</TableCell><TableCell>{a.name}</TableCell>
                                <TableCell>{t(`lab.kind_name.${a.kind}`)}</TableCell><TableCell>{t(`lab.target.${a.target}`)}</TableCell>
                                <TableCell className="text-right">{admin && <Button size="icon" variant="ghost" aria-label={t('lab.settings.delete', { name: a.name })} onClick={() => del.mutate(a.id)}><Trash2 className="h-4 w-4" aria-hidden /></Button>}</TableCell>
                            </TableRow>
                        ))}
                        {admin && (
                            <TableRow>
                                <TableCell><Input aria-label={t('lab.settings.code')} className="w-32" value={d.code ?? ''} onChange={(e) => setD({ ...d, code: e.target.value.toLowerCase() })} /></TableCell>
                                <TableCell><Input aria-label={t('lab.settings.name')} value={d.name ?? ''} onChange={(e) => setD({ ...d, name: e.target.value })} /></TableCell>
                                <TableCell><select aria-label={t('lab.settings.kind')} className={sel} value={d.kind} onChange={(e) => setD({ ...d, kind: e.target.value as ActivityKind })}>
                                    {(['direct', 'setup', 'indirect'] as ActivityKind[]).map((k) => <option key={k} value={k}>{t(`lab.kind_name.${k}`)}</option>)}</select></TableCell>
                                <TableCell><select aria-label={t('lab.settings.target')} className={sel} value={d.target} onChange={(e) => setD({ ...d, target: e.target.value as ActivityTarget })}>
                                    {(['operation', 'order', 'work_order', 'none'] as ActivityTarget[]).map((k) => <option key={k} value={k}>{t(`lab.target.${k}`)}</option>)}</select></TableCell>
                                <TableCell className="text-right"><Button size="sm" className="gap-1" disabled={!d.code || !d.name || save.isPending} onClick={() => save.mutate(d)}><Plus className="h-4 w-4" aria-hidden />{t('lab.add')}</Button></TableCell>
                            </TableRow>
                        )}
                    </TableBody>
                </Table>
            </div>
        </Section>
    );
}

function Operators({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const ops = useQuery({ queryKey: ['lab-operators', selectedOrgId], queryFn: laborApi.operators, enabled: !!selectedOrgId });
    const roles = useQuery({ queryKey: ['lab-roles', selectedOrgId], queryFn: laborApi.roles, enabled: !!selectedOrgId });
    const areas = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll(), enabled: !!selectedOrgId });
    const [d, setD] = useState<Partial<Operator>>({});
    const [role, setRole] = useState<{ key: string; name: string; rate: string }>({ key: '', name: '', rate: '' });
    const refresh = () => qc.invalidateQueries({ queryKey: ['lab-operators'] });
    const save = useMutation({ mutationFn: laborApi.saveOperator, onSuccess: () => { setD({}); refresh(); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: laborApi.deleteOperator, onSuccess: refresh, onError: (e) => showApiError(e) });
    const saveRole = useMutation({ mutationFn: () => laborApi.saveRole({ key: role.key, name: role.name, hourly_rate: Number(role.rate) || 0 }),
        onSuccess: () => { setRole({ key: '', name: '', rate: '' }); qc.invalidateQueries({ queryKey: ['lab-roles'] }); }, onError: (e) => showApiError(e) });
    return (
        <>
            <Section title={t('lab.settings.roles')} description={t('lab.settings.roles_help')}>
                <ul className="flex flex-wrap gap-2">{(roles.data ?? []).map((r) => (
                    <li key={r.id} className="rounded-md border px-3 py-1 text-sm">{r.name}{admin && r.hourly_rate !== undefined && <span className="text-muted-foreground"> · {r.hourly_rate} /h</span>}</li>
                ))}</ul>
                {admin && (
                    <div className="flex flex-wrap gap-2">
                        <Input className="w-32" aria-label={t('lab.settings.key')} placeholder={t('lab.settings.key')} value={role.key} onChange={(e) => setRole({ ...role, key: e.target.value.toLowerCase() })} />
                        <Input className="w-48" aria-label={t('lab.settings.name')} placeholder={t('lab.settings.name')} value={role.name} onChange={(e) => setRole({ ...role, name: e.target.value })} />
                        <Input className="w-28" type="number" aria-label={t('lab.settings.rate')} placeholder={t('lab.settings.rate')} value={role.rate} onChange={(e) => setRole({ ...role, rate: e.target.value })} />
                        <Button disabled={!role.key || !role.name || saveRole.isPending} onClick={() => saveRole.mutate()}>{t('lab.add')}</Button>
                    </div>
                )}
            </Section>
            <Section title={t('lab.settings.operators')} description={t('lab.settings.operators_help')}>
                <div className="overflow-x-auto rounded-md border">
                    <Table>
                        <TableHeader><TableRow><TableHead>{t('lab.settings.name')}</TableHead><TableHead>{t('lab.settings.user')}</TableHead><TableHead>{t('lab.settings.badge')}</TableHead>
                            <TableHead>{t('lab.settings.role')}</TableHead><TableHead>{t('lab.settings.area')}</TableHead>{admin && <TableHead className="text-right">{t('lab.settings.rate')}</TableHead>}<TableHead /></TableRow></TableHeader>
                        <TableBody>
                            {(ops.data ?? []).map((o) => (
                                <TableRow key={o.id} className={o.active ? '' : 'opacity-60'}>
                                    <TableCell className="font-medium">{o.name}</TableCell><TableCell>{o.username || '—'}</TableCell><TableCell className="font-mono text-xs">{o.badge || '—'}</TableCell>
                                    <TableCell>{o.role || '—'}</TableCell><TableCell>{o.area || '—'}</TableCell>
                                    {admin && <TableCell className="text-right tabular-nums">{o.rate ?? '—'}</TableCell>}
                                    <TableCell className="text-right">{admin && <Button size="icon" variant="ghost" aria-label={t('lab.settings.delete', { name: o.name })} onClick={() => del.mutate(o.id)}><Trash2 className="h-4 w-4" aria-hidden /></Button>}</TableCell>
                                </TableRow>
                            ))}
                            {admin && (
                                <TableRow>
                                    <TableCell><Input aria-label={t('lab.settings.name')} value={d.name ?? ''} onChange={(e) => setD({ ...d, name: e.target.value })} /></TableCell>
                                    <TableCell><PersonSelect value={d.user_id ?? ''} onChange={(v) => setD({ ...d, user_id: v || undefined })} /></TableCell>
                                    <TableCell><Input aria-label={t('lab.settings.badge')} className="w-32" value={d.badge ?? ''} onChange={(e) => setD({ ...d, badge: e.target.value })} /></TableCell>
                                    <TableCell><select aria-label={t('lab.settings.role')} className={sel} value={d.role_id ?? ''} onChange={(e) => setD({ ...d, role_id: e.target.value ? Number(e.target.value) : undefined })}>
                                        <option value="">—</option>{(roles.data ?? []).map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}</select></TableCell>
                                    <TableCell><select aria-label={t('lab.settings.area')} className={sel} value={d.area_id ?? ''} onChange={(e) => setD({ ...d, area_id: e.target.value ? Number(e.target.value) : undefined })}>
                                        <option value="">—</option>{(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</select></TableCell>
                                    <TableCell><Input aria-label={t('lab.settings.rate')} className="w-24" type="number" value={d.hourly_rate ?? ''} onChange={(e) => setD({ ...d, hourly_rate: e.target.value ? Number(e.target.value) : null })} /></TableCell>
                                    <TableCell className="text-right"><Button size="sm" className="gap-1" disabled={(!d.name && !d.user_id) || (!d.user_id && !d.badge) || save.isPending} onClick={() => save.mutate(d)}><Plus className="h-4 w-4" aria-hidden />{t('lab.add')}</Button></TableCell>
                                </TableRow>
                            )}
                        </TableBody>
                    </Table>
                </div>
            </Section>
        </>
    );
}

function Supervisors({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { selectedOrgId } = useNavigationStore();
    const q = useQuery({ queryKey: ['lab-supervisors', selectedOrgId], queryFn: laborApi.supervisors, enabled: !!selectedOrgId });
    const areas = useQuery({ queryKey: ['areas'], queryFn: () => areasApi.getAll(), enabled: !!selectedOrgId });
    const [user, setUser] = useState<number | ''>('');
    const [area, setArea] = useState<number | ''>('');
    const add = useMutation({ mutationFn: () => laborApi.addSupervisor(user as number, area || null),
        onSuccess: () => { setUser(''); setArea(''); qc.invalidateQueries({ queryKey: ['lab-supervisors'] }); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: laborApi.removeSupervisor, onSuccess: () => qc.invalidateQueries({ queryKey: ['lab-supervisors'] }) });
    return (
        <Section title={t('lab.settings.supervisors')} description={t('lab.settings.supervisors_help')}>
            <ul className="space-y-1">{(q.data ?? []).map((s) => (
                <li key={s.id} className="flex items-center justify-between rounded-md border px-3 py-2 text-sm">{s.name} · {s.area || t('lab.settings.whole_org')}
                    {admin && <Button size="icon" variant="ghost" aria-label={t('lab.settings.delete', { name: s.name })} onClick={() => del.mutate(s.id)}><Trash2 className="h-4 w-4" aria-hidden /></Button>}</li>
            ))}{(q.data ?? []).length === 0 && <li className="text-sm text-muted-foreground">{t('lab.settings.no_supervisors')}</li>}</ul>
            {admin && (
                <div className="flex flex-wrap gap-2">
                    <div className="w-56"><PersonSelect value={user} onChange={setUser} allowNone={false} /></div>
                    <select aria-label={t('lab.settings.area')} className={sel} value={area} onChange={(e) => setArea(e.target.value ? Number(e.target.value) : '')}>
                        <option value="">{t('lab.settings.whole_org')}</option>{(areas.data ?? []).map((a) => <option key={a.id} value={a.id}>{a.name}</option>)}</select>
                    <Button disabled={!user || add.isPending} onClick={() => add.mutate()}>{t('lab.add')}</Button>
                </div>
            )}
        </Section>
    );
}

/** Impostazioni › Moduli › Ore operatore. */
export default function LaborSettingsPage() {
    const { t } = useTranslation();
    const admin = useAuthStore().isAdmin();
    return (
        <div className="space-y-6">
            <PageHeader title={t('lab.settings.title')} icon={Timer} description={t('lab.settings.help')} />
            <Rules admin={admin} />
            <Activities admin={admin} />
            <Operators admin={admin} />
            <Supervisors admin={admin} />
            <p className="rounded-md bg-muted/40 p-3 text-sm text-muted-foreground">{t('lab.settings.gdpr')}</p>
        </div>
    );
}
