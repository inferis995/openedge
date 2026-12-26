// Impostazioni › Moduli › Pianificazione: how the organization schedules:
// the defaults, the holidays, what a setup family is, the planners.
import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { X } from '@/components/icons';

import { schedulingApi, type Direction, type Rule, type SchedSettings } from '@/api/scheduling';
import { usersApi } from '@/api/users';
import { NumberField, SwitchRow } from '@/components/quality/settingsParts';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { SaveBar } from '@/components/settings/SettingsForm';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { useCustomFields } from '@/hooks/useCustomFields';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

const ITALIAN = ['01-01', '01-06', '04-25', '05-01', '06-02', '08-15', '11-01', '12-08', '12-25', '12-26'];
const isFixed = (s: string) => /^(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])$/.test(s);

type NumberKey = 'horizon_days' | 'freeze_hours' | 'late_tolerance_min' | 'default_op_minutes' | 'maintenance_minutes' | 'stop_minutes';
/** What the server accepts (internal/scheduling/store.go). */
const LIMITS: Record<NumberKey, [number, number]> = {
    horizon_days: [1, 365], freeze_hours: [0, 720], late_tolerance_min: [0, 1440],
    default_op_minutes: [0, 10080], maintenance_minutes: [0, 10080], stop_minutes: [0, 10080],
};
const inRange = (s: SchedSettings, k: NumberKey) => s[k] >= LIMITS[k][0] && s[k] <= LIMITS[k][1];

/** The days already in a list, each with the cross that takes it away. */
function Days({ items, name, onRemove }: { items: string[]; name: (v: string) => string; onRemove?: (v: string) => void }) {
    const { t } = useTranslation();
    if (items.length === 0) return <p className="text-sm text-muted-foreground">{t('sched.settings.no_days')}</p>;
    return (
        <ul className="flex flex-wrap gap-2">
            {items.map((v) => (
                <li key={v} className={cn('inline-flex h-8 items-center gap-1 rounded-md border bg-card pl-2.5 text-sm max-sm:h-10', !onRemove && 'pr-2.5')}>
                    {name(v)}
                    {onRemove && (
                        <button type="button" onClick={() => onRemove(v)} aria-label={t('sched.settings.remove_day', { day: name(v) })}
                            className="grid h-full w-8 place-items-center text-muted-foreground hover:text-foreground max-sm:w-10"><X className="size-4" aria-hidden /></button>
                    )}
                </li>
            ))}
        </ul>
    );
}

export default function SchedulingSettingsPage() {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { isAdmin } = useAuthStore();
    const admin = isAdmin();
    const q = useQuery({ queryKey: ['sched-settings'], queryFn: schedulingApi.settings });
    const users = useQuery({ queryKey: ['users'], queryFn: usersApi.list, enabled: admin, staleTime: 60_000 });
    const fields = useCustomFields('production_order');
    // The draft while edited; the server's settings otherwise.
    const [draft, setS] = useState<SchedSettings | null>(null);
    const s = draft ?? q.data ?? null;
    const [fixed, setFixed] = useState('');
    const [date, setDate] = useState('');
    const save = useMutation({
        mutationFn: (v: SchedSettings) => schedulingApi.saveSettings(v),
        onSuccess: (v) => { qc.setQueryData(['sched-settings'], v); setS(null); showApiSuccess(t('sched.saved')); void qc.invalidateQueries({ queryKey: ['sched-settings'] }); },
        onError: (e) => showApiError(e),
    });
    const lang = i18n.language;
    const num = (k: NumberKey, name: string, unit: string): ReactNode => s && (
        <NumberField id={`sch-${k}`} label={t(`sched.settings.${name}`)} unit={unit} min={LIMITS[k][0]} max={LIMITS[k][1]} disabled={!admin}
            hint={inRange(s, k) ? t(`sched.settings.${name}_help`)
                : <span role="alert" className="font-medium text-status-critical">{t('sched.settings.out_of_range', { min: LIMITS[k][0], max: LIMITS[k][1] })}</span>}
            value={s[k]} onChange={(v) => setS({ ...s, [k]: v })} />
    );
    const holidays = (patch: Partial<SchedSettings['holidays']>) => s && setS({ ...s, holidays: { ...s.holidays, ...patch } });
    const addFixed = () => { if (s && isFixed(fixed)) { holidays({ fixed: [...new Set([...(s.holidays.fixed ?? []), fixed])].sort() }); setFixed(''); } };
    const addDate = () => { if (s && date) { holidays({ dates: [...new Set([...(s.holidays.dates ?? []), date])].sort() }); setDate(''); } };
    const everyYear = (v: string) => (isFixed(v) ? new Date(`2000-${v}T12:00:00`).toLocaleDateString(lang, { day: 'numeric', month: 'long' }) : v);
    const oneDay = (v: string) => new Date(`${v}T12:00:00`).toLocaleDateString(lang, { day: 'numeric', month: 'long', year: 'numeric' });
    const others = (users.data ?? []).filter((u) => u.role !== 'admin');
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('sched.settings.title')} description={t('sched.settings.description')} />
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
                {s && (
                    <>
                        <SettingsCard title={t('sched.settings.defaults')} description={admin ? undefined : t('qnc.settings.read_only')}>
                            <div className="grid gap-x-8 gap-y-5 sm:grid-cols-2">
                                <Field label={t('sched.rule_label')} htmlFor="sch-rule" hint={t(`sched.rule_help.${s.default_rule}`)}>
                                    <NativeSelect id="sch-rule" className="w-full" value={s.default_rule} disabled={!admin} onChange={(e) => setS({ ...s, default_rule: e.target.value as Rule })}>
                                        {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                <Field label={t('sched.direction_label')} htmlFor="sch-dir" hint={t(`sched.direction_help.${s.default_direction}`)}>
                                    <NativeSelect id="sch-dir" className="w-full" value={s.default_direction} disabled={!admin} onChange={(e) => setS({ ...s, default_direction: e.target.value as Direction })}>
                                        {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                                    </NativeSelect>
                                </Field>
                                {num('horizon_days', 'horizon', t('sched.settings.days'))}
                                {num('freeze_hours', 'freeze', t('sched.settings.hours'))}
                                {num('late_tolerance_min', 'tolerance', t('sched.settings.minutes'))}
                                {num('default_op_minutes', 'default_op', t('sched.settings.minutes'))}
                            </div>
                        </SettingsCard>
                        <SettingsCard title={t('sched.settings.setups')}>
                            <Field label={t('sched.settings.family')} htmlFor="sch-fam" hint={t('sched.settings.family_help')} className="mb-3">
                                <NativeSelect id="sch-fam" className="w-full sm:max-w-sm" value={s.family_source} disabled={!admin} onChange={(e) => setS({ ...s, family_source: e.target.value })}>
                                    <option value="item">{t('sched.settings.family_item')}</option>
                                    <option value="none">{t('sched.settings.family_none')}</option>
                                    {fields.defs.map((d) => <option key={d.key} value={`custom:${d.key}`}>{t('sched.settings.family_field', { field: d.label })}</option>)}
                                </NativeSelect>
                            </Field>
                            <div className="border-t">
                                <SwitchRow id="sch-same" label={t('sched.settings.same_family')} checked={s.same_family_no_setup} disabled={!admin} onChange={(v) => setS({ ...s, same_family_no_setup: v })} />
                            </div>
                        </SettingsCard>
                        <SettingsCard title={t('sched.settings.fixed')} description={t('sched.settings.calendar_help')}>
                            <div className="space-y-3">
                                <Days items={s.holidays.fixed ?? []} name={everyYear} onRemove={admin ? (f) => holidays({ fixed: (s.holidays.fixed ?? []).filter((x) => x !== f) }) : undefined} />
                                {admin && (
                                    <div className="flex flex-wrap items-center gap-2">
                                        <Input className="w-32" value={fixed} placeholder="12-25" maxLength={5} onChange={(e) => setFixed(e.target.value)}
                                            onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addFixed(); } }} aria-label={t('sched.settings.fixed_input')} title={t('sched.settings.fixed_input')} />
                                        <Button type="button" variant="outline" disabled={!isFixed(fixed)} onClick={addFixed}>{t('common.add')}</Button>
                                        <Button type="button" variant="ghost" onClick={() => holidays({ fixed: ITALIAN, easter_monday: true })}>{t('sched.settings.italy')}</Button>
                                        <span className="text-xs text-muted-foreground max-sm:basis-full">{t('sched.settings.fixed_hint')}</span>
                                    </div>
                                )}
                                <div className="divide-y">
                                    <SwitchRow id="sch-easter" label={t('sched.settings.easter')} checked={!!s.holidays.easter} disabled={!admin} onChange={(v) => holidays({ easter: v })} />
                                    <SwitchRow id="sch-easter-mon" label={t('sched.settings.easter_monday')} checked={!!s.holidays.easter_monday} disabled={!admin} onChange={(v) => holidays({ easter_monday: v })} />
                                </div>
                            </div>
                        </SettingsCard>
                        <SettingsCard title={t('sched.settings.dates')}>
                            <div className="space-y-3">
                                <Days items={s.holidays.dates ?? []} name={oneDay} onRemove={admin ? (d) => holidays({ dates: (s.holidays.dates ?? []).filter((x) => x !== d) }) : undefined} />
                                {admin && (
                                    <div className="flex flex-wrap items-center gap-2">
                                        <Input type="date" className="w-44" value={date} onChange={(e) => setDate(e.target.value)} aria-label={t('sched.settings.dates')} />
                                        <Button type="button" variant="outline" disabled={!date} onClick={addDate}>{t('common.add')}</Button>
                                    </div>
                                )}
                            </div>
                        </SettingsCard>
                        <SettingsCard title={t('sched.settings.stops')}>
                            <div className="grid gap-x-8 gap-y-5 sm:grid-cols-2">
                                {num('maintenance_minutes', 'maintenance', t('sched.settings.minutes'))}
                                {num('stop_minutes', 'stop', t('sched.settings.minutes'))}
                            </div>
                            <div className="mt-4 border-t pt-1">
                                <SwitchRow id="sch-mat" label={t('sched.settings.material')} hint={t('sched.settings.material_help')} checked={s.material_check} disabled={!admin} onChange={(v) => setS({ ...s, material_check: v })} />
                            </div>
                        </SettingsCard>
                        <SettingsCard title={t('sched.settings.planners')} description={t('sched.settings.planners_help')}>
                            {!admin ? <p className="text-sm">{t('sched.settings.planners_n', { n: s.planners.length })}</p> : (
                                <QueryState isLoading={users.isLoading} error={users.error} onRetry={() => void users.refetch()}>
                                    {others.length === 0 ? <p className="text-sm text-muted-foreground">{t('sched.settings.no_users')}</p> : (
                                        <div className="grid gap-x-8 sm:grid-cols-2">
                                            {others.map((u) => (
                                                <label key={u.id} className="flex min-h-10 cursor-pointer items-center gap-3 border-b py-2 text-sm max-sm:min-h-12">
                                                    <Checkbox checked={s.planners.includes(u.id)} onCheckedChange={(on) => setS({ ...s, planners: on ? [...s.planners, u.id] : s.planners.filter((x) => x !== u.id) })} />
                                                    {u.full_name || u.username}
                                                </label>
                                            ))}
                                        </div>
                                    )}
                                </QueryState>
                            )}
                        </SettingsCard>
                        {admin && (
                            <div className={cn('rounded-lg border bg-card px-4 py-3', draft && 'sticky bottom-0 z-10')}>
                                <SaveBar dirty={!!draft} saving={save.isPending} valid={(Object.keys(LIMITS) as NumberKey[]).every((k) => inRange(s, k))} onSave={() => save.mutate(s)} onReset={() => setS(null)} />
                            </div>
                        )}
                    </>
                )}
            </QueryState>
        </div>
    );
}
