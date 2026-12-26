import { Fragment, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { CalendarClock, Plus, Siren, Trash2, X } from '@/components/icons';
import {
    alarmWorkflowApi, formatSeconds,
    type AlarmSettings, type EscalationLevel, type EscalationPolicy, type OnCallSchedule,
} from '@/api/alarmWorkflow';
import { usersApi, type User } from '@/api/users';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';
import { RowActions } from '@/components/table/RowActions';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { QueryState } from '@/components/ui/page-state';
import { PriorityLabel, type PriorityLevel } from '@/components/ui/priority-mark';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Section } from '@/components/verticals/kit';
import { showApiError } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';

const CHANNELS = ['email', 'telegram', 'slack', 'teams', 'pagerduty'];
const CHANNEL_NAME: Record<string, string> = { email: 'Email', telegram: 'Telegram', slack: 'Slack', teams: 'Microsoft Teams', pagerduty: 'PagerDuty' };
const WEEKDAYS = [1, 2, 3, 4, 5, 6, 0];
const PRIORITIES: PriorityLevel[] = [1, 2, 3, 4];

type PolicyDraft = Omit<EscalationPolicy, 'id'> & { id?: number };
type ScheduleDraft = Omit<OnCallSchedule, 'id' | 'overrides'> & { id?: number };

function useUsers() {
    return useQuery({ queryKey: ['users-for-alarms'], queryFn: () => usersApi.list().catch(() => [] as User[]) });
}

function userName(users: User[], id: number): string {
    const u = users.find(x => x.id === id);
    return u ? (u.full_name || u.username) : `#${id}`;
}

function toggleIn(list: number[] | undefined, id: number): number[] {
    const l = list ?? [];
    return l.includes(id) ? l.filter(x => x !== id) : [...l, id];
}

const Unit = ({ unit, children }: { unit: string; children: ReactNode }) => (
    <div className="flex items-center gap-2">{children}<span className="whitespace-nowrap text-sm text-muted-foreground">{unit}</span></div>
);

function PriorityChecks({ value, onChange, disabled }: { value: number[]; onChange: (v: number[]) => void; disabled?: boolean }) {
    const { t } = useTranslation();
    return (
        <div className="flex flex-wrap gap-x-5 gap-y-2 pt-1">
            {PRIORITIES.map(p => (
                <label key={p} className="flex items-center gap-2 text-sm">
                    <Checkbox checked={value.includes(p)} disabled={disabled} onCheckedChange={() => onChange(toggleIn(value, p))} />{t(`alarmwf.priority.${p}`)}
                </label>
            ))}
        </div>
    );
}

// ── Escalation policies ────────────────────────────────────────────────

const emptyPolicy = (): PolicyDraft => ({
    name: '', description: '', priorities: [1, 2], enabled: true, stop_on_clear: true, repeat_count: 0, repeat_interval_s: 600,
    levels: [{ delay_s: 0, user_ids: [], schedule_ids: [], channels: [], emails: [] }],
});

/** Keeps what is being typed: splitting at every key would eat the comma. */
function EmailsInput({ id, value, onChange }: { id: string; value: string[]; onChange: (v: string[]) => void }) {
    const [text, setText] = useState(value.join(', '));
    return (
        <Input id={id} value={text} onChange={e => {
            setText(e.target.value);
            onChange(e.target.value.split(',').map(x => x.trim()).filter(Boolean));
        }} />
    );
}

function CheckColumn({ title, none, children }: { title: string; none?: string; children?: ReactNode }) {
    return (
        <div className="min-w-0">
            <p className="pb-1.5 text-sm font-medium">{title}</p>
            {none ? <p className="text-sm text-muted-foreground">{none}</p> : <div className="grid gap-2 text-sm">{children}</div>}
        </div>
    );
}

const CheckRow = ({ checked, onChange, children }: { checked: boolean; onChange: () => void; children: ReactNode }) => (
    <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={checked} onCheckedChange={onChange} /><span className="min-w-0 break-words">{children}</span></label>
);

function PolicyDialog({ policy, onClose, schedules }: { policy: PolicyDraft; onClose: () => void; schedules: OnCallSchedule[] }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: users = [] } = useUsers();
    const [p, setP] = useState(policy);
    // Levels have no id: a key per row keeps each address field with its own level.
    const [keys, setKeys] = useState(() => policy.levels.map((_, i) => i));
    const setLevel = (i: number, l: Partial<EscalationLevel>) => setP({ ...p, levels: p.levels.map((x, j) => (j === i ? { ...x, ...l } : x)) });
    const people = users.filter(u => u.org_id !== null);
    const save = async () => {
        try {
            await alarmWorkflowApi.savePolicy(p);
            toast.success(t('alarmwf.esc.saved'));
            void qc.invalidateQueries({ queryKey: ['alarm-policies'] });
            onClose();
        } catch (e) { showApiError(e); }
    };
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-3xl">
                <DialogHeader><DialogTitle>{p.id ? t('alarmwf.esc.edit') : t('alarmwf.esc.new')}</DialogTitle></DialogHeader>
                <div className="space-y-6">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('alarmwf.name')} htmlFor="esc-name"><Input id="esc-name" value={p.name} onChange={e => setP({ ...p, name: e.target.value })} /></Field>
                        <Field label={t('alarmwf.description')} htmlFor="esc-desc" optional><Input id="esc-desc" value={p.description} onChange={e => setP({ ...p, description: e.target.value })} /></Field>
                        <Field label={t('alarmwf.esc.priorities')} hint={t('alarmwf.esc.priorities_help')} className="sm:col-span-2">
                            <PriorityChecks value={p.priorities} onChange={v => setP({ ...p, priorities: v })} />
                        </Field>
                    </div>

                    <section className="space-y-3">
                        <h3 className="text-sm font-semibold">{t('alarmwf.esc.levels')}</h3>
                        <ol className="divide-y rounded-lg border">
                            {p.levels.map((l, i) => (
                                <li key={keys[i]} className="space-y-4 p-4">
                                    <div className="flex items-center gap-3">
                                        <span className="text-sm font-semibold">{t('alarmwf.esc.level', { n: i + 1 })}</span>
                                        <label htmlFor={`esc-after-${i}`} className="text-sm text-muted-foreground">{t('alarmwf.esc.starts_after')}</label>
                                        <Unit unit={t('alarmwf.esc.minutes')}>
                                            <Input id={`esc-after-${i}`} type="number" min={0} className="w-20" value={l.delay_s / 60}
                                                onChange={e => setLevel(i, { delay_s: Math.round(Number(e.target.value) * 60) })} />
                                        </Unit>
                                        {p.levels.length > 1 && (
                                            <IconButton icon={Trash2} label={t('alarmwf.esc.remove_level', { n: i + 1 })} className="ml-auto"
                                                onClick={() => { setP({ ...p, levels: p.levels.filter((_, j) => j !== i) }); setKeys(keys.filter((_, j) => j !== i)); }} />
                                        )}
                                    </div>
                                    <div className="grid gap-4 sm:grid-cols-3">
                                        <CheckColumn title={t('alarmwf.esc.users')} none={people.length ? undefined : t('alarmwf.esc.no_users')}>
                                            {people.map(u => <CheckRow key={u.id} checked={l.user_ids?.includes(u.id) ?? false} onChange={() => setLevel(i, { user_ids: toggleIn(l.user_ids, u.id) })}>{u.full_name || u.username}</CheckRow>)}
                                        </CheckColumn>
                                        <CheckColumn title={t('alarmwf.esc.oncall')} none={schedules.length ? undefined : t('alarmwf.esc.no_schedules')}>
                                            {schedules.map(s => <CheckRow key={s.id} checked={l.schedule_ids?.includes(s.id) ?? false} onChange={() => setLevel(i, { schedule_ids: toggleIn(l.schedule_ids, s.id) })}>{s.name}</CheckRow>)}
                                        </CheckColumn>
                                        <CheckColumn title={t('alarmwf.esc.channels')}>
                                            {CHANNELS.map(c => (
                                                <CheckRow key={c} checked={l.channels?.includes(c) ?? false}
                                                    onChange={() => setLevel(i, { channels: l.channels?.includes(c) ? l.channels.filter(x => x !== c) : [...(l.channels ?? []), c] })}>{CHANNEL_NAME[c]}</CheckRow>
                                            ))}
                                        </CheckColumn>
                                    </div>
                                    <Field label={t('alarmwf.esc.emails')} htmlFor={`esc-mail-${i}`} optional hint={t('alarmwf.esc.emails_hint')}>
                                        <EmailsInput id={`esc-mail-${i}`} value={l.emails ?? []} onChange={emails => setLevel(i, { emails })} />
                                    </Field>
                                </li>
                            ))}
                        </ol>
                        <Button size="sm" variant="outline" onClick={() => {
                            const last = p.levels[p.levels.length - 1]?.delay_s ?? 0;
                            setP({ ...p, levels: [...p.levels, { delay_s: last + 900, user_ids: [], schedule_ids: [], channels: [], emails: [] }] });
                            setKeys([...keys, Math.max(-1, ...keys) + 1]);
                        }}><Plus size={16} /> {t('alarmwf.esc.add_level')}</Button>
                    </section>

                    <section className="space-y-3">
                        <h3 className="text-sm font-semibold">{t('alarmwf.esc.if_nobody')}</h3>
                        <div className="flex flex-wrap gap-x-8 gap-y-4">
                            <Field label={t('alarmwf.esc.repeat_count')} htmlFor="esc-repeat">
                                <Unit unit={t('alarmwf.esc.times')}><Input id="esc-repeat" type="number" min={0} max={20} className="w-20" value={p.repeat_count} onChange={e => setP({ ...p, repeat_count: Number(e.target.value) })} /></Unit>
                            </Field>
                            <Field label={t('alarmwf.esc.repeat_interval')} htmlFor="esc-every">
                                <Unit unit={t('alarmwf.esc.minutes')}><Input id="esc-every" type="number" min={1} className="w-20" value={Math.round(p.repeat_interval_s / 60)} onChange={e => setP({ ...p, repeat_interval_s: Number(e.target.value) * 60 })} /></Unit>
                            </Field>
                        </div>
                        <div className="grid gap-3 pt-1">
                            <label className="flex items-center gap-2 text-sm"><Switch checked={p.stop_on_clear} onCheckedChange={v => setP({ ...p, stop_on_clear: v })} />{t('alarmwf.esc.stop_on_clear')}</label>
                            <label className="flex items-center gap-2 text-sm"><Switch checked={p.enabled} onCheckedChange={v => setP({ ...p, enabled: v })} />{t('alarmwf.esc.active')}</label>
                        </div>
                    </section>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save} disabled={!p.name.trim()}>{t('alarmwf.esc.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function PoliciesTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: policies = [], isLoading, error, refetch } = useQuery({ queryKey: ['alarm-policies'], queryFn: alarmWorkflowApi.policies });
    const { data: schedules = [] } = useQuery({ queryKey: ['alarm-schedules'], queryFn: alarmWorkflowApi.schedules });
    const { data: users = [] } = useUsers();
    const [edit, setEdit] = useState<PolicyDraft | null>(null);
    const [del, setDel] = useState<EscalationPolicy | null>(null);
    const who = (l: EscalationLevel) => [
        ...(l.user_ids ?? []).map(id => userName(users, id)),
        ...(l.schedule_ids ?? []).map(id => t('alarmwf.esc.whoever_on_call', { name: schedules.find(s => s.id === id)?.name ?? `#${id}` })),
        ...(l.emails ?? []),
    ].join(', ');
    const via = (l: EscalationLevel) => (l.channels ?? []).map(c => CHANNEL_NAME[c] ?? c).join(', ');
    const create = admin && <Button onClick={() => setEdit(emptyPolicy())}><Plus size={16} /> {t('alarmwf.esc.new')}</Button>;
    return (
        <QueryState isLoading={isLoading} error={policies.length ? undefined : error} onRetry={() => void refetch()}>
            {policies.length === 0
                ? <EmptyState className="rounded-lg border bg-card" icon={Siren} title={t('alarmwf.esc.empty')} description={t('alarmwf.esc.empty_desc')} action={create || undefined} />
                : (
                    <Section title={t('alarmwf.esc.tab_policies')} description={t('alarmwf.esc.policies_desc')} actions={create}>
                        <ul className="divide-y rounded-lg border bg-card">
                            {policies.map(p => (
                                <li key={p.id} className="grid gap-x-8 gap-y-3 p-4 lg:grid-cols-[18rem_minmax(0,1fr)_auto]">
                                    <div className="min-w-0 space-y-1.5 text-sm">
                                        <div className="flex flex-wrap items-center gap-2 font-medium">{p.name}{!p.enabled && <Badge variant="muted">{t('alarmwf.disabled')}</Badge>}</div>
                                        {p.description && <p className="text-muted-foreground">{p.description}</p>}
                                        <div className="flex flex-wrap gap-x-4 gap-y-1">
                                            {(p.priorities.length ? p.priorities : PRIORITIES).map(pr => <PriorityLabel key={pr} level={pr as PriorityLevel} active={p.enabled}>{t(`alarmwf.priority.${pr}`)}</PriorityLabel>)}
                                        </div>
                                    </div>
                                    <div className={cn('min-w-0 text-sm', !p.enabled && 'text-muted-foreground')}>
                                        <ol className="space-y-2">
                                            {p.levels.map((l, i) => (
                                                <li key={i} className="grid gap-x-4 sm:grid-cols-[8rem_minmax(0,1fr)]">
                                                    <span className="font-medium">{l.delay_s === 0 ? t('alarmwf.esc.at_once') : t('alarmwf.esc.after', { time: formatSeconds(l.delay_s) })}</span>
                                                    <span className="min-w-0 break-words">
                                                        {who(l) || (!via(l) && <span className="text-muted-foreground">{t('alarmwf.esc.nobody')}</span>)}
                                                        {via(l) && <span className={cn(who(l) && 'block text-muted-foreground')}>{t('alarmwf.esc.on_channels', { list: via(l) })}</span>}
                                                    </span>
                                                </li>
                                            ))}
                                        </ol>
                                        <p className="pt-3 text-muted-foreground">
                                            {p.repeat_count > 0 ? t('alarmwf.esc.repeats', { n: p.repeat_count, time: formatSeconds(p.repeat_interval_s) }) : t('alarmwf.esc.no_repeat')}{' '}
                                            {p.stop_on_clear ? t('alarmwf.esc.stops_on_ack_or_clear') : t('alarmwf.esc.stops_on_ack')}
                                        </p>
                                    </div>
                                    {admin && (
                                        <RowActions label={p.name} className="self-start max-lg:justify-start" actions={[
                                            { id: 'edit', label: t('common.edit'), onSelect: () => setEdit(p), primary: true },
                                            { id: 'delete', label: t('common.delete'), onSelect: () => setDel(p), destructive: true, separatorBefore: true },
                                        ]} />
                                    )}
                                </li>
                            ))}
                        </ul>
                    </Section>
                )}
            {edit && <PolicyDialog key={edit.id ?? 'new'} policy={edit} onClose={() => setEdit(null)} schedules={schedules} />}
            <ConfirmDialog open={!!del} title={t('alarmwf.esc.delete_title')} description={del?.name ?? ''} confirmLabel={t('common.delete')} destructive
                onCancel={() => setDel(null)}
                onConfirm={async () => {
                    if (!del) return;
                    try { await alarmWorkflowApi.deletePolicy(del.id); void qc.invalidateQueries({ queryKey: ['alarm-policies'] }); } catch (e) { showApiError(e); }
                    setDel(null);
                }} />
        </QueryState>
    );
}

// ── On-call schedules ──────────────────────────────────────────────────

const localDay = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

const emptySchedule = (): ScheduleDraft => ({
    name: '', description: '', enabled: true, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Europe/Rome',
    rotation: 'weekly', handoff_time: '08:00', handoff_weekday: 1, start_date: localDay(new Date()), participants: [],
});

function ScheduleDialog({ schedule, onClose }: { schedule: ScheduleDraft; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: users = [] } = useUsers();
    const [s, setS] = useState(schedule);
    const people = users.filter(u => u.org_id !== null);
    const save = async () => {
        try {
            await alarmWorkflowApi.saveSchedule(s);
            toast.success(t('alarmwf.oncall.saved'));
            void qc.invalidateQueries({ queryKey: ['alarm-schedules'] });
            void qc.invalidateQueries({ queryKey: ['alarm-oncall-now'] });
            onClose();
        } catch (e) { showApiError(e); }
    };
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader><DialogTitle>{s.id ? t('alarmwf.oncall.edit') : t('alarmwf.oncall.new')}</DialogTitle></DialogHeader>
                <div className="space-y-6">
                    <Field label={t('alarmwf.name')} htmlFor="oc-name"><Input id="oc-name" value={s.name} onChange={e => setS({ ...s, name: e.target.value })} /></Field>
                    <div className="space-y-2">
                        <p className="text-sm font-medium">{t('alarmwf.oncall.participants')}</p>
                        {people.length === 0 ? <p className="text-sm text-muted-foreground">{t('alarmwf.esc.no_users')}</p> : (
                            <div className="divide-y rounded-md border">
                                {people.map(u => {
                                    const pos = s.participants.indexOf(u.id);
                                    return (
                                        <label key={u.id} className="flex items-center gap-3 px-3 py-2 text-sm">
                                            <Checkbox checked={pos >= 0} onCheckedChange={() => setS({ ...s, participants: toggleIn(s.participants, u.id) })} />
                                            <span className="min-w-0 flex-1 truncate">{u.full_name || u.username}</span>
                                            {pos >= 0 && <span className="text-muted-foreground">{t('alarmwf.oncall.turn_n', { n: pos + 1 })}</span>}
                                        </label>
                                    );
                                })}
                            </div>
                        )}
                        <p className="text-xs text-muted-foreground">{t('alarmwf.oncall.participants_help')}</p>
                    </div>
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('alarmwf.oncall.rotation')} htmlFor="oc-rot">
                            <Select value={s.rotation} onValueChange={v => setS({ ...s, rotation: v as 'daily' | 'weekly' })}>
                                <SelectTrigger id="oc-rot"><SelectValue /></SelectTrigger>
                                <SelectContent><SelectItem value="daily">{t('alarmwf.oncall.daily')}</SelectItem><SelectItem value="weekly">{t('alarmwf.oncall.weekly')}</SelectItem></SelectContent>
                            </Select>
                        </Field>
                        {s.rotation === 'weekly' && (
                            <Field label={t('alarmwf.oncall.weekday')} htmlFor="oc-day">
                                <Select value={String(s.handoff_weekday)} onValueChange={v => setS({ ...s, handoff_weekday: Number(v) })}>
                                    <SelectTrigger id="oc-day"><SelectValue /></SelectTrigger>
                                    <SelectContent>{WEEKDAYS.map(d => <SelectItem key={d} value={String(d)}>{t(`alarmwf.oncall.day_${d}`)}</SelectItem>)}</SelectContent>
                                </Select>
                            </Field>
                        )}
                        <Field label={t('alarmwf.oncall.handoff')} htmlFor="oc-at"><Input id="oc-at" type="time" value={s.handoff_time} onChange={e => setS({ ...s, handoff_time: e.target.value })} /></Field>
                        <Field label={t('alarmwf.oncall.start')} htmlFor="oc-from"><Input id="oc-from" type="date" value={s.start_date} onChange={e => setS({ ...s, start_date: e.target.value })} /></Field>
                        <Field label={t('alarmwf.oncall.timezone')} htmlFor="oc-zone"><Input id="oc-zone" value={s.timezone} onChange={e => setS({ ...s, timezone: e.target.value })} /></Field>
                    </div>
                    <label className="flex items-center gap-2 text-sm"><Switch checked={s.enabled} onCheckedChange={v => setS({ ...s, enabled: v })} />{t('alarmwf.oncall.active')}</label>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save} disabled={!s.name.trim() || s.participants.length === 0}>{t('alarmwf.oncall.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function OverrideDialog({ schedule, onClose }: { schedule: OnCallSchedule; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: users = [] } = useUsers();
    const [user, setUser] = useState('');
    const [from, setFrom] = useState('');
    const [to, setTo] = useState('');
    const [reason, setReason] = useState('');
    const add = async () => {
        try {
            await alarmWorkflowApi.addOverride(schedule.id, { user_id: Number(user), starts_at: new Date(from).toISOString(), ends_at: new Date(to).toISOString(), reason });
            void qc.invalidateQueries({ queryKey: ['alarm-schedules'] });
            void qc.invalidateQueries({ queryKey: ['alarm-oncall-now'] });
            onClose();
        } catch (e) { showApiError(e); }
    };
    return (
        <Dialog open onOpenChange={o => !o && onClose()}>
            <DialogContent className="max-w-xl">
                <DialogHeader>
                    <DialogTitle>{t('alarmwf.oncall.add_override')}</DialogTitle>
                    <DialogDescription>{t('alarmwf.oncall.override_desc', { name: schedule.name })}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4 sm:grid-cols-2">
                    <Field label={t('alarmwf.oncall.who')} htmlFor="ov-who" className="sm:col-span-2">
                        <Select value={user} onValueChange={setUser}>
                            <SelectTrigger id="ov-who"><SelectValue placeholder={t('alarmwf.oncall.choose_person')} /></SelectTrigger>
                            <SelectContent>{users.filter(u => u.org_id !== null).map(u => <SelectItem key={u.id} value={String(u.id)}>{u.full_name || u.username}</SelectItem>)}</SelectContent>
                        </Select>
                    </Field>
                    <Field label={t('alarmwf.oncall.from')} htmlFor="ov-from"><Input id="ov-from" type="datetime-local" value={from} onChange={e => setFrom(e.target.value)} /></Field>
                    <Field label={t('alarmwf.oncall.to')} htmlFor="ov-to"><Input id="ov-to" type="datetime-local" value={to} onChange={e => setTo(e.target.value)} /></Field>
                    <Field label={t('alarmwf.reason')} htmlFor="ov-why" optional className="sm:col-span-2"><Input id="ov-why" value={reason} onChange={e => setReason(e.target.value)} /></Field>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button disabled={!user || !from || !to} onClick={add}>{t('alarmwf.oncall.save_override')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function OnCallTab({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: schedules = [], isLoading, error, refetch } = useQuery({ queryKey: ['alarm-schedules'], queryFn: alarmWorkflowApi.schedules });
    const { data: now = [] } = useQuery({ queryKey: ['alarm-oncall-now'], queryFn: alarmWorkflowApi.onCallNow, refetchInterval: 60_000 });
    const { data: users = [] } = useUsers();
    const [edit, setEdit] = useState<ScheduleDraft | null>(null);
    const [replace, setReplace] = useState<OnCallSchedule | null>(null);
    const fmt = (s?: string) => (s ? new Date(s).toLocaleString(i18n.language, { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' }) : '–');
    const reload = () => {
        void qc.invalidateQueries({ queryKey: ['alarm-schedules'] });
        void qc.invalidateQueries({ queryKey: ['alarm-oncall-now'] });
    };
    const removeSchedule = async (s: OnCallSchedule) => {
        if (!(await confirmAction({ title: t('alarmwf.oncall.delete_title'), description: s.name, confirmLabel: t('common.delete'), destructive: true }))) return;
        try { await alarmWorkflowApi.deleteSchedule(s.id); reload(); } catch (e) { showApiError(e); }
    };
    const removeOverride = async (s: OnCallSchedule, id: number, name: string) => {
        if (!(await confirmAction({ title: t('alarmwf.oncall.delete_override'), description: name, confirmLabel: t('common.delete'), destructive: true }))) return;
        try { await alarmWorkflowApi.deleteOverride(s.id, id); reload(); } catch (e) { showApiError(e); }
    };
    const create = admin && <Button onClick={() => setEdit(emptySchedule())}><Plus size={16} /> {t('alarmwf.oncall.new')}</Button>;
    return (
        <QueryState isLoading={isLoading} error={schedules.length ? undefined : error} onRetry={() => void refetch()}>
            {schedules.length === 0
                ? <EmptyState className="rounded-lg border bg-card" icon={CalendarClock} title={t('alarmwf.oncall.empty')} description={t('alarmwf.oncall.empty_desc')} action={create || undefined} />
                : (
                    <div className="space-y-8">
                        <Section title={t('alarmwf.oncall.now')}>
                            <ul className="divide-y rounded-lg border bg-card">
                                {now.length === 0 && <li className="px-4 py-3 text-sm text-muted-foreground">{t('alarmwf.oncall.nobody')}</li>}
                                {now.map(n => (
                                    <li key={n.schedule_id} className="grid gap-x-8 gap-y-1 px-4 py-3 text-sm sm:grid-cols-[18rem_minmax(0,1fr)_auto] sm:items-baseline">
                                        <span className="text-muted-foreground">{n.schedule}</span>
                                        {n.on_call ? (
                                            <>
                                                <span className="min-w-0 break-words">
                                                    <span className="text-base font-semibold">{n.full_name || n.username}</span>
                                                    {n.override && <span className="text-muted-foreground"> ({t('alarmwf.oncall.override')})</span>}
                                                    {n.email && <a href={`mailto:${n.email}`} className="ml-3 text-primary hover:underline">{n.email}</a>}
                                                </span>
                                                <span className="text-muted-foreground">{t('alarmwf.oncall.until', { time: fmt(n.until) })}</span>
                                            </>
                                        ) : <span className="text-muted-foreground">{t('alarmwf.oncall.nobody')}</span>}
                                    </li>
                                ))}
                            </ul>
                        </Section>
                        <Section title={t('alarmwf.oncall.schedules')} actions={create}>
                            <ul className="divide-y rounded-lg border bg-card">
                                {schedules.map(s => (
                                    <li key={s.id} className="grid gap-x-8 gap-y-3 p-4 text-sm lg:grid-cols-[18rem_minmax(0,1fr)_auto]">
                                        <div className="min-w-0 space-y-1">
                                            <div className="flex flex-wrap items-center gap-2 font-medium">{s.name}{!s.enabled && <Badge variant="muted">{t('alarmwf.disabled')}</Badge>}</div>
                                            <p className="text-muted-foreground">
                                                {s.rotation === 'weekly'
                                                    ? t('alarmwf.oncall.weekly_at', { day: t(`alarmwf.oncall.day_${s.handoff_weekday}`).toLocaleLowerCase(i18n.language), time: s.handoff_time })
                                                    : t('alarmwf.oncall.daily_at', { time: s.handoff_time })}
                                            </p>
                                            <p className="text-xs text-muted-foreground">{s.timezone}</p>
                                        </div>
                                        <div className="min-w-0 space-y-3">
                                            <ol className="flex flex-wrap gap-x-6 gap-y-1">
                                                {s.participants.map((id, i) => <li key={id}><span className="text-muted-foreground">{i + 1}.</span> {userName(users, id)}</li>)}
                                            </ol>
                                            {s.overrides.length > 0 && (
                                                <div>
                                                    <p className="text-xs font-medium text-muted-foreground">{t('alarmwf.oncall.overrides')}</p>
                                                    <ul>
                                                        {s.overrides.map(o => (
                                                            <li key={o.id} className="flex items-center gap-2">
                                                                <span className="min-w-0 break-words">
                                                                    {t('alarmwf.oncall.override_row', { name: userName(users, o.user_id).startsWith('#') ? o.username : userName(users, o.user_id), from: fmt(o.starts_at), to: fmt(o.ends_at) })}
                                                                    {o.reason && <span className="text-muted-foreground"> ({o.reason})</span>}
                                                                </span>
                                                                {admin && <IconButton icon={X} size="sm" label={t('common.delete')} onClick={() => void removeOverride(s, o.id, o.username)} />}
                                                            </li>
                                                        ))}
                                                    </ul>
                                                </div>
                                            )}
                                        </div>
                                        {admin && (
                                            <RowActions label={s.name} className="self-start max-lg:justify-start" actions={[
                                                { id: 'override', label: t('alarmwf.oncall.add_override'), onSelect: () => setReplace(s), primary: true },
                                                { id: 'edit', label: t('common.edit'), onSelect: () => setEdit(s) },
                                                { id: 'delete', label: t('common.delete'), onSelect: () => void removeSchedule(s), destructive: true, separatorBefore: true },
                                            ]} />
                                        )}
                                    </li>
                                ))}
                            </ul>
                        </Section>
                    </div>
                )}
            {edit && <ScheduleDialog key={edit.id ?? 'new'} schedule={edit} onClose={() => setEdit(null)} />}
            {replace && <OverrideDialog key={replace.id} schedule={replace} onClose={() => setReplace(null)} />}
        </QueryState>
    );
}

// ── Settings ───────────────────────────────────────────────────────────

function SettingsTab({ admin }: { admin: boolean }) {
    const { data, isLoading, error, refetch } = useQuery({ queryKey: ['alarm-settings'], queryFn: alarmWorkflowApi.settings });
    return (
        <QueryState isLoading={isLoading} error={data ? undefined : error} onRetry={() => void refetch()} skeleton="form">
            {/* The key is the content: a refetch that brings the same values keeps what is being typed. */}
            {data && <SettingsForm key={JSON.stringify(data)} admin={admin} initial={data} />}
        </QueryState>
    );
}

function Group({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
    return (
        <section className="grid gap-x-8 gap-y-4 p-4 lg:grid-cols-[18rem_minmax(0,1fr)]">
            <div>
                <h2 className="text-sm font-semibold">{title}</h2>
                {description && <p className="pt-0.5 text-sm text-muted-foreground">{description}</p>}
            </div>
            <div className="min-w-0 space-y-4">{children}</div>
        </section>
    );
}

function SettingsForm({ admin, initial }: { admin: boolean; initial: AlarmSettings }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<AlarmSettings>(initial);
    const numField = (key: keyof AlarmSettings, label: string, unit: string, hint?: string) => (
        <Field label={label} htmlFor={`as-${key}`} hint={hint}>
            <Unit unit={unit}>
                <Input id={`as-${key}`} type="number" min={0} className="w-24" disabled={!admin} value={s[key] as number} onChange={e => setS({ ...s, [key]: Number(e.target.value) })} />
            </Unit>
        </Field>
    );
    const save = async () => {
        try {
            await alarmWorkflowApi.saveSettings(s);
            toast.success(t('alarmwf.settings.saved'));
            void qc.invalidateQueries({ queryKey: ['alarm-settings'] });
        } catch (e) { showApiError(e); }
    };
    return (
        <div className="divide-y rounded-lg border bg-card">
            <Group title={t('alarmwf.settings.ack')}>
                <Field label={t('alarmwf.settings.comment_priorities')}>
                    <PriorityChecks value={s.ack_comment_priorities} disabled={!admin} onChange={v => setS({ ...s, ack_comment_priorities: v })} />
                </Field>
                <label className="flex items-center gap-2 text-sm"><Switch disabled={!admin} checked={s.rtn_ack_required} onCheckedChange={v => setS({ ...s, rtn_ack_required: v })} />{t('alarmwf.settings.rtn_ack')}</label>
            </Group>
            <Group title={t('alarmwf.settings.by_priority')} description={t('alarmwf.settings.by_priority_desc')}>
                <div className="grid w-fit grid-cols-[auto_auto_auto] items-center gap-x-8 gap-y-2 text-sm max-sm:gap-x-2">
                    <span className="self-end text-muted-foreground">{t('alarmwf.esc.priorities')}</span>
                    <span className="self-end font-medium">{t('alarmwf.settings.response_target')}</span>
                    <span className="self-end font-medium max-sm:max-w-28">{t('alarmwf.settings.max_shelve')}</span>
                    {PRIORITIES.map(level => {
                        const p = String(level);
                        return (
                            <Fragment key={p}>
                                <PriorityLabel level={level}>{t(`alarmwf.priority.${p}`)}</PriorityLabel>
                                <Unit unit="min">
                                    <Input type="number" min={0} className="w-24 max-sm:w-[4.5rem]" disabled={!admin} value={(s.response_targets_s[p] ?? 0) / 60}
                                        aria-label={`${t('alarmwf.settings.response_target')}, ${t(`alarmwf.priority.${p}`)}`}
                                        onChange={e => setS({ ...s, response_targets_s: { ...s.response_targets_s, [p]: Math.round(Number(e.target.value) * 60) } })} />
                                </Unit>
                                <Unit unit="min">
                                    <Input type="number" min={0} className="w-24 max-sm:w-[4.5rem]" disabled={!admin} value={s.max_shelve_minutes[p] ?? 0}
                                        aria-label={`${t('alarmwf.settings.max_shelve')}, ${t(`alarmwf.priority.${p}`)}`}
                                        onChange={e => setS({ ...s, max_shelve_minutes: { ...s.max_shelve_minutes, [p]: Number(e.target.value) } })} />
                                </Unit>
                            </Fragment>
                        );
                    })}
                </div>
            </Group>
            <Group title={t('alarmwf.settings.kpi')} description={t('alarmwf.settings.kpi_desc')}>
                <div className="grid max-w-2xl gap-x-8 gap-y-5 sm:grid-cols-2">
                    {numField('flood_threshold', t('alarmwf.settings.flood_threshold'), t('alarmwf.settings.unit_per_10min'))}
                    {numField('chatter_count', t('alarmwf.settings.chatter_count'), t('alarmwf.settings.unit_times'))}
                    {numField('chatter_window_s', t('alarmwf.settings.chatter_window'), t('alarmwf.settings.unit_seconds'))}
                    {numField('fleeting_seconds', t('alarmwf.settings.fleeting'), t('alarmwf.settings.unit_seconds'))}
                    {numField('stale_hours', t('alarmwf.settings.stale_hours'), t('alarmwf.settings.unit_hours'))}
                    {numField('operator_positions', t('alarmwf.settings.operators'), t('alarmwf.settings.unit_positions'), t('alarmwf.settings.operators_help'))}
                </div>
            </Group>
            {admin && <div className="flex justify-end px-4 py-3"><Button onClick={save}>{t('alarmwf.settings.save')}</Button></div>}
        </div>
    );
}

export default function AlarmEscalationPage() {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const admin = isAdmin();
    return (
        <div className="space-y-6">
            <SettingsPageHeader title={t('alarmwf.esc.title')} description={t('alarmwf.esc.subtitle')} />
            <Tabs defaultValue="policies">
                <TabsList>
                    <TabsTrigger value="policies">{t('alarmwf.esc.tab_policies')}</TabsTrigger>
                    <TabsTrigger value="oncall">{t('alarmwf.esc.tab_oncall')}</TabsTrigger>
                    <TabsTrigger value="settings">{t('alarmwf.esc.tab_settings')}</TabsTrigger>
                </TabsList>
                <TabsContent value="policies" className="mt-6"><PoliciesTab admin={admin} /></TabsContent>
                <TabsContent value="oncall" className="mt-6"><OnCallTab admin={admin} /></TabsContent>
                <TabsContent value="settings" className="mt-6"><SettingsTab admin={admin} /></TabsContent>
            </Tabs>
        </div>
    );
}
