// Impostazioni › Moduli › Pianificazione: how the organization schedules —
// the defaults, the holidays, what a setup family is, the planners.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarRange, Plus, Save, X } from '@/components/icons';

import { schedulingApi, type Direction, type Rule, type SchedSettings } from '@/api/scheduling';
import { usersApi } from '@/api/users';
import { useCustomFields } from '@/hooks/useCustomFields';
import { useAuthStore } from '@/stores/useAuthStore';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Switch } from '@/components/ui/switch';
import { QueryState } from '@/components/ui/page-state';
import { Field } from '@/components/mes/common';
import { NativeSelect } from '@/components/ui/native-select';
import { Section } from '@/components/verticals/kit';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';

export default function SchedulingSettingsPage() {
    const { t } = useTranslation();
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
    const num = (k: keyof SchedSettings, label: string, help: string, min: number, max: number) => s && (
        <Field label={label}>
            <Input type="number" min={min} max={max} value={s[k] as number} disabled={!admin} onChange={(e) => setS({ ...s, [k]: Number(e.target.value) })} />
            <span className="text-xs text-muted-foreground">{help}</span>
        </Field>
    );
    const chip = (label: string, onRemove: () => void) => (
        <span key={label} className="inline-flex items-center gap-1 rounded-full border bg-muted px-2 py-0.5 text-xs">
            {label}
            {admin && <button type="button" onClick={onRemove} aria-label={t('common.delete')}><X className="size-3" /></button>}
        </span>
    );
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('sched.settings.title')} icon={CalendarRange} description={t('sched.settings.description')}
                actions={admin ? <Button className="gap-2" disabled={!s || save.isPending} onClick={() => s && save.mutate(s)}><Save className="size-4" />{t('common.save')}</Button> : undefined} />
            <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="form">
                {s && (
                    <>
                        <Section title={t('sched.settings.defaults')}>
                            <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                                <Field label={t('sched.rule_label')}>
                                    <NativeSelect className="w-full" value={s.default_rule} disabled={!admin} onChange={(e) => setS({ ...s, default_rule: e.target.value as Rule })}>
                                        {(['edd', 'priority', 'setup'] as Rule[]).map((r) => <option key={r} value={r}>{t(`sched.rule.${r}`)}</option>)}
                                    </NativeSelect>
                                    <span className="text-xs text-muted-foreground">{t(`sched.rule_help.${s.default_rule}`)}</span>
                                </Field>
                                <Field label={t('sched.direction_label')}>
                                    <NativeSelect className="w-full" value={s.default_direction} disabled={!admin} onChange={(e) => setS({ ...s, default_direction: e.target.value as Direction })}>
                                        {(['forward', 'backward'] as Direction[]).map((d) => <option key={d} value={d}>{t(`sched.direction.${d}`)}</option>)}
                                    </NativeSelect>
                                    <span className="text-xs text-muted-foreground">{t(`sched.direction_help.${s.default_direction}`)}</span>
                                </Field>
                                {num('horizon_days', t('sched.settings.horizon'), t('sched.settings.horizon_help'), 1, 365)}
                                {num('freeze_hours', t('sched.settings.freeze'), t('sched.settings.freeze_help'), 0, 720)}
                                {num('late_tolerance_min', t('sched.settings.tolerance'), t('sched.settings.tolerance_help'), 0, 1440)}
                                {num('default_op_minutes', t('sched.settings.default_op'), t('sched.settings.default_op_help'), 0, 10080)}
                            </div>
                        </Section>
                        <Section title={t('sched.settings.setups')}>
                            <div className="grid gap-4 sm:grid-cols-2">
                                <Field label={t('sched.settings.family')}>
                                    <NativeSelect className="w-full" value={s.family_source} disabled={!admin} onChange={(e) => setS({ ...s, family_source: e.target.value })}>
                                        <option value="item">{t('sched.settings.family_item')}</option>
                                        <option value="none">{t('sched.settings.family_none')}</option>
                                        {fields.defs.map((d) => <option key={d.key} value={`custom:${d.key}`}>{t('sched.settings.family_field', { field: d.label })}</option>)}
                                    </NativeSelect>
                                    <span className="text-xs text-muted-foreground">{t('sched.settings.family_help')}</span>
                                </Field>
                                <label className="flex items-center gap-3 pt-6 text-sm">
                                    <Switch checked={s.same_family_no_setup} disabled={!admin} onCheckedChange={(v) => setS({ ...s, same_family_no_setup: v })} />
                                    {t('sched.settings.same_family')}
                                </label>
                            </div>
                        </Section>
                        <Section title={t('sched.settings.calendar')} description={t('sched.settings.calendar_help')}>
                            <div className="grid gap-4 lg:grid-cols-2">
                                <Field label={t('sched.settings.fixed')}>
                                    <div className="flex flex-wrap gap-1.5">{(s.holidays.fixed ?? []).map((f) => chip(f, () => setS({ ...s, holidays: { ...s.holidays, fixed: (s.holidays.fixed ?? []).filter((x) => x !== f) } })))}</div>
                                    {admin && (
                                        <div className="flex gap-2">
                                            <Input value={fixed} placeholder="12-25" pattern="\d{2}-\d{2}" onChange={(e) => setFixed(e.target.value)} aria-label={t('sched.settings.fixed')} />
                                            <Button type="button" variant="outline" size="icon" aria-label={t('common.add')} onClick={() => {
                                                if (/^\d{2}-\d{2}$/.test(fixed)) { setS({ ...s, holidays: { ...s.holidays, fixed: [...new Set([...(s.holidays.fixed ?? []), fixed])].sort() } }); setFixed(''); }
                                            }}><Plus className="size-4" /></Button>
                                            <Button type="button" variant="ghost" onClick={() => setS({ ...s, holidays: { ...s.holidays, fixed: ['01-01', '01-06', '04-25', '05-01', '06-02', '08-15', '11-01', '12-08', '12-25', '12-26'], easter_monday: true } })}>
                                                {t('sched.settings.italy')}
                                            </Button>
                                        </div>
                                    )}
                                </Field>
                                <Field label={t('sched.settings.dates')}>
                                    <div className="flex flex-wrap gap-1.5">{(s.holidays.dates ?? []).map((d) => chip(d, () => setS({ ...s, holidays: { ...s.holidays, dates: (s.holidays.dates ?? []).filter((x) => x !== d) } })))}</div>
                                    {admin && (
                                        <div className="flex gap-2">
                                            <Input type="date" value={date} onChange={(e) => setDate(e.target.value)} aria-label={t('sched.settings.dates')} />
                                            <Button type="button" variant="outline" size="icon" aria-label={t('common.add')} onClick={() => {
                                                if (date) { setS({ ...s, holidays: { ...s.holidays, dates: [...new Set([...(s.holidays.dates ?? []), date])].sort() } }); setDate(''); }
                                            }}><Plus className="size-4" /></Button>
                                        </div>
                                    )}
                                </Field>
                                <label className="flex items-center gap-3 text-sm"><Switch checked={!!s.holidays.easter} disabled={!admin} onCheckedChange={(v) => setS({ ...s, holidays: { ...s.holidays, easter: v } })} />{t('sched.settings.easter')}</label>
                                <label className="flex items-center gap-3 text-sm"><Switch checked={!!s.holidays.easter_monday} disabled={!admin} onCheckedChange={(v) => setS({ ...s, holidays: { ...s.holidays, easter_monday: v } })} />{t('sched.settings.easter_monday')}</label>
                            </div>
                            <div className="mt-4 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
                                {num('maintenance_minutes', t('sched.settings.maintenance'), t('sched.settings.maintenance_help'), 0, 10080)}
                                {num('stop_minutes', t('sched.settings.stop'), t('sched.settings.stop_help'), 0, 10080)}
                                <label className="flex items-center gap-3 pt-6 text-sm">
                                    <Switch checked={s.material_check} disabled={!admin} onCheckedChange={(v) => setS({ ...s, material_check: v })} />{t('sched.settings.material')}
                                </label>
                            </div>
                        </Section>
                        <Section title={t('sched.settings.planners')} description={t('sched.settings.planners_help')}>
                            {admin ? (
                                <div className="flex flex-wrap gap-2">
                                    {(users.data ?? []).filter((u) => u.role !== 'admin').map((u) => {
                                        const on = s.planners.includes(u.id);
                                        return (
                                            <button key={u.id} type="button" aria-pressed={on} onClick={() => setS({ ...s, planners: on ? s.planners.filter((x) => x !== u.id) : [...s.planners, u.id] })}
                                                className={`rounded-full border px-3 py-1 text-sm ${on ? 'border-primary bg-primary/10 text-primary' : 'text-muted-foreground'}`}>
                                                {u.full_name || u.username}
                                            </button>
                                        );
                                    })}
                                    {(users.data ?? []).filter((u) => u.role !== 'admin').length === 0 && <span className="text-sm text-muted-foreground">{t('sched.settings.no_users')}</span>}
                                </div>
                            ) : <span className="text-sm text-muted-foreground">{t('sched.settings.planners_n', { n: s.planners.length })}</span>}
                        </Section>
                    </>
                )}
            </QueryState>
        </div>
    );
}
