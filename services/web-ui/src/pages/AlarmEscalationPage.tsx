import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { confirmAction } from '@/lib/confirm';
import { toast } from 'sonner';
import { CalendarClock, Pencil, Phone, Plus, Siren, Trash2, X } from 'lucide-react';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { ConfirmDialog } from '@/components/ui/confirm-dialog';
import { showApiError } from '@/lib/api-error-handler';
import { useAuthStore } from '@/stores/useAuthStore';
import { usersApi, type User } from '@/api/users';
import {
    alarmWorkflowApi, formatSeconds,
    type AlarmSettings, type EscalationLevel, type EscalationPolicy, type OnCallSchedule,
} from '@/api/alarmWorkflow';
import { SettingsPageHeader } from '@/components/settings/SettingsPageHeader';

const CHANNELS = ['email', 'telegram', 'slack', 'teams', 'pagerduty'];
const WEEKDAYS = [0, 1, 2, 3, 4, 5, 6];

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

// ── Escalation policies ────────────────────────────────────────────────

const emptyPolicy = (): Omit<EscalationPolicy, 'id'> & { id?: number } => ({
    name: '', description: '', priorities: [1, 2], enabled: true, stop_on_clear: true, repeat_count: 0, repeat_interval_s: 600,
    levels: [{ delay_s: 0, user_ids: [], schedule_ids: [], channels: [], emails: [] }],
});

function PolicyDialog({ policy, onClose, schedules }: {
    policy: Omit<EscalationPolicy, 'id'> & { id?: number }; onClose: () => void; schedules: OnCallSchedule[];
}) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: users = [] } = useUsers();
    const [p, setP] = useState(policy);
    const setLevel = (i: number, l: Partial<EscalationLevel>) => setP({ ...p, levels: p.levels.map((x, j) => (j === i ? { ...x, ...l } : x)) });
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
            <DialogContent className="max-w-3xl max-h-[85vh] overflow-y-auto">
                <DialogHeader><DialogTitle>{p.id ? t('alarmwf.esc.edit') : t('alarmwf.esc.new')}</DialogTitle></DialogHeader>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div className="space-y-1"><Label>{t('alarmwf.name')}</Label><Input value={p.name} onChange={e => setP({ ...p, name: e.target.value })} /></div>
                    <div className="space-y-1"><Label>{t('alarmwf.description')}</Label><Input value={p.description} onChange={e => setP({ ...p, description: e.target.value })} /></div>
                    <div className="space-y-1">
                        <Label>{t('alarmwf.esc.priorities')}</Label>
                        <div className="flex gap-3 pt-1">
                            {[1, 2, 3, 4].map(pr => (
                                <label key={pr} className="flex items-center gap-1.5 text-sm">
                                    <Checkbox checked={p.priorities.includes(pr)} onCheckedChange={() => setP({ ...p, priorities: toggleIn(p.priorities, pr) })} />P{pr}
                                </label>
                            ))}
                        </div>
                        <p className="text-[11px] text-muted-foreground">{t('alarmwf.esc.priorities_help')}</p>
                    </div>
                    <div className="flex flex-col gap-2 pt-5">
                        <label className="flex items-center gap-2 text-sm"><Switch checked={p.enabled} onCheckedChange={v => setP({ ...p, enabled: v })} />{t('alarmwf.enabled')}</label>
                        <label className="flex items-center gap-2 text-sm"><Switch checked={p.stop_on_clear} onCheckedChange={v => setP({ ...p, stop_on_clear: v })} />{t('alarmwf.esc.stop_on_clear')}</label>
                    </div>
                    <div className="space-y-1"><Label>{t('alarmwf.esc.repeat_count')}</Label>
                        <Input type="number" min={0} max={20} value={p.repeat_count} onChange={e => setP({ ...p, repeat_count: Number(e.target.value) })} /></div>
                    <div className="space-y-1"><Label>{t('alarmwf.esc.repeat_interval')}</Label>
                        <Input type="number" min={1} value={Math.round(p.repeat_interval_s / 60)} onChange={e => setP({ ...p, repeat_interval_s: Number(e.target.value) * 60 })} /></div>
                </div>
                <div className="space-y-3">
                    {p.levels.map((l, i) => (
                        <div key={i} className="rounded-md border p-3 space-y-2 relative">
                            <div className="flex items-center gap-3">
                                <Badge variant="info">{t('alarmwf.esc.level', { n: i + 1 })}</Badge>
                                <Label className="text-sm">{t('alarmwf.esc.after_minutes')}</Label>
                                <Input type="number" min={0} className="w-24 h-8" value={l.delay_s / 60}
                                    onChange={e => setLevel(i, { delay_s: Math.round(Number(e.target.value) * 60) })} />
                                {p.levels.length > 1 && <Button size="icon" variant="ghost" className="ml-auto size-8" onClick={() => setP({ ...p, levels: p.levels.filter((_, j) => j !== i) })}><X size={14} /></Button>}
                            </div>
                            <div className="grid grid-cols-1 sm:grid-cols-3 gap-3 text-sm">
                                <div>
                                    <div className="text-xs text-muted-foreground mb-1">{t('alarmwf.esc.users')}</div>
                                    {users.filter(u => u.org_id !== null).map(u => (
                                        <label key={u.id} className="flex items-center gap-1.5"><Checkbox checked={l.user_ids?.includes(u.id) ?? false}
                                            onCheckedChange={() => setLevel(i, { user_ids: toggleIn(l.user_ids, u.id) })} />{u.full_name || u.username}</label>
                                    ))}
                                </div>
                                <div>
                                    <div className="text-xs text-muted-foreground mb-1">{t('alarmwf.esc.oncall')}</div>
                                    {schedules.map(s => (
                                        <label key={s.id} className="flex items-center gap-1.5"><Checkbox checked={l.schedule_ids?.includes(s.id) ?? false}
                                            onCheckedChange={() => setLevel(i, { schedule_ids: toggleIn(l.schedule_ids, s.id) })} />{s.name}</label>
                                    ))}
                                    {schedules.length === 0 && <span className="text-xs text-muted-foreground">—</span>}
                                </div>
                                <div>
                                    <div className="text-xs text-muted-foreground mb-1">{t('alarmwf.esc.channels')}</div>
                                    {CHANNELS.map(c => (
                                        <label key={c} className="flex items-center gap-1.5"><Checkbox checked={l.channels?.includes(c) ?? false}
                                            onCheckedChange={() => setLevel(i, { channels: l.channels?.includes(c) ? l.channels.filter(x => x !== c) : [...(l.channels ?? []), c] })} />{c}</label>
                                    ))}
                                </div>
                            </div>
                            <Input placeholder={t('alarmwf.esc.emails')} value={(l.emails ?? []).join(', ')}
                                onChange={e => setLevel(i, { emails: e.target.value.split(',').map(x => x.trim()).filter(Boolean) })} />
                        </div>
                    ))}
                    <Button size="sm" variant="outline" className="gap-1" onClick={() => {
                        const last = p.levels[p.levels.length - 1]?.delay_s ?? 0;
                        setP({ ...p, levels: [...p.levels, { delay_s: last + 900, user_ids: [], schedule_ids: [], channels: [], emails: [] }] });
                    }}><Plus size={14} /> {t('alarmwf.esc.add_level')}</Button>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save} disabled={!p.name.trim()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function PoliciesTab({ admin }: { admin: boolean }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: policies = [] } = useQuery({ queryKey: ['alarm-policies'], queryFn: alarmWorkflowApi.policies });
    const { data: schedules = [] } = useQuery({ queryKey: ['alarm-schedules'], queryFn: alarmWorkflowApi.schedules });
    const { data: users = [] } = useUsers();
    const [edit, setEdit] = useState<(Omit<EscalationPolicy, 'id'> & { id?: number }) | null>(null);
    const [del, setDel] = useState<EscalationPolicy | null>(null);
    const describe = (l: EscalationLevel) => [
        ...(l.user_ids ?? []).map(id => userName(users, id)),
        ...(l.schedule_ids ?? []).map(id => `📟 ${schedules.find(s => s.id === id)?.name ?? `#${id}`}`),
        ...(l.channels ?? []), ...(l.emails ?? []),
    ].join(', ');
    return (
        <div className="space-y-3">
            {admin && <Button size="sm" className="gap-1" onClick={() => setEdit(emptyPolicy())}><Plus size={14} /> {t('alarmwf.esc.new')}</Button>}
            {policies.length === 0 && <EmptyState icon={Siren} title={t('alarmwf.esc.empty')} description={t('alarmwf.esc.empty_desc')} />}
            {policies.map(p => (
                <Card key={p.id} className={p.enabled ? '' : 'opacity-60'}>
                    <CardHeader className="pb-2 flex flex-row items-center gap-2 space-y-0">
                        <CardTitle className="text-base">{p.name}</CardTitle>
                        {(p.priorities.length ? p.priorities : [1, 2, 3, 4]).map(pr => <Badge key={pr} variant="outline">P{pr}</Badge>)}
                        {!p.enabled && <Badge variant="muted">{t('alarmwf.disabled')}</Badge>}
                        {admin && <div className="ml-auto flex gap-1">
                            <Button size="icon" variant="ghost" className="size-8" onClick={() => setEdit(p)}><Pencil size={14} /></Button>
                            <Button size="icon" variant="ghost" className="size-8 text-status-critical" onClick={() => setDel(p)}><Trash2 size={14} /></Button>
                        </div>}
                    </CardHeader>
                    <CardContent className="text-sm space-y-1">
                        {p.description && <p className="text-muted-foreground">{p.description}</p>}
                        <ol className="space-y-0.5">
                            {p.levels.map((l, i) => (
                                <li key={i}><span className="font-medium">{t('alarmwf.esc.level', { n: i + 1 })}</span> · {l.delay_s === 0 ? t('alarmwf.esc.at_once') : t('alarmwf.esc.after', { time: formatSeconds(l.delay_s) })} → {describe(l)}</li>
                            ))}
                        </ol>
                        <p className="text-xs text-muted-foreground">
                            {p.repeat_count > 0 ? t('alarmwf.esc.repeats', { n: p.repeat_count, time: formatSeconds(p.repeat_interval_s) }) : t('alarmwf.esc.no_repeat')}
                            {' · '}{p.stop_on_clear ? t('alarmwf.esc.stops_on_ack_or_clear') : t('alarmwf.esc.stops_on_ack')}
                        </p>
                    </CardContent>
                </Card>
            ))}
            {edit && <PolicyDialog key={edit.id ?? 'new'} policy={edit} onClose={() => setEdit(null)} schedules={schedules} />}
            <ConfirmDialog open={!!del} title={t('alarmwf.esc.delete_title')} description={del?.name ?? ''} confirmLabel={t('common.delete')} destructive
                onCancel={() => setDel(null)}
                onConfirm={async () => {
                    if (!del) return;
                    try { await alarmWorkflowApi.deletePolicy(del.id); void qc.invalidateQueries({ queryKey: ['alarm-policies'] }); } catch (e) { showApiError(e); }
                    setDel(null);
                }} />
        </div>
    );
}

// ── On-call schedules ──────────────────────────────────────────────────

const emptySchedule = (): Omit<OnCallSchedule, 'id' | 'overrides'> & { id?: number } => ({
    name: '', description: '', enabled: true, timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Europe/Rome',
    rotation: 'weekly', handoff_time: '08:00', handoff_weekday: 1, start_date: new Date().toISOString().slice(0, 10), participants: [],
});

function ScheduleDialog({ schedule, onClose }: { schedule: Omit<OnCallSchedule, 'id' | 'overrides'> & { id?: number }; onClose: () => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const { data: users = [] } = useUsers();
    const [s, setS] = useState(schedule);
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
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                    <div className="space-y-1"><Label>{t('alarmwf.name')}</Label><Input value={s.name} onChange={e => setS({ ...s, name: e.target.value })} /></div>
                    <div className="space-y-1"><Label>{t('alarmwf.oncall.timezone')}</Label><Input value={s.timezone} onChange={e => setS({ ...s, timezone: e.target.value })} /></div>
                    <div className="space-y-1"><Label>{t('alarmwf.oncall.rotation')}</Label>
                        <Select value={s.rotation} onValueChange={v => setS({ ...s, rotation: v as 'daily' | 'weekly' })}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent><SelectItem value="daily">{t('alarmwf.oncall.daily')}</SelectItem><SelectItem value="weekly">{t('alarmwf.oncall.weekly')}</SelectItem></SelectContent>
                        </Select></div>
                    <div className="space-y-1"><Label>{t('alarmwf.oncall.handoff')}</Label><Input type="time" value={s.handoff_time} onChange={e => setS({ ...s, handoff_time: e.target.value })} /></div>
                    {s.rotation === 'weekly' && <div className="space-y-1"><Label>{t('alarmwf.oncall.weekday')}</Label>
                        <Select value={String(s.handoff_weekday)} onValueChange={v => setS({ ...s, handoff_weekday: Number(v) })}>
                            <SelectTrigger><SelectValue /></SelectTrigger>
                            <SelectContent>{WEEKDAYS.map(d => <SelectItem key={d} value={String(d)}>{t(`alarmwf.oncall.day_${d}`)}</SelectItem>)}</SelectContent>
                        </Select></div>}
                    <div className="space-y-1"><Label>{t('alarmwf.oncall.start')}</Label><Input type="date" value={s.start_date} onChange={e => setS({ ...s, start_date: e.target.value })} /></div>
                    <div className="sm:col-span-2 space-y-1">
                        <Label>{t('alarmwf.oncall.participants')}</Label>
                        <div className="grid grid-cols-2 gap-1 text-sm">
                            {users.filter(u => u.org_id !== null).map(u => {
                                const pos = s.participants.indexOf(u.id);
                                return (
                                    <label key={u.id} className="flex items-center gap-1.5">
                                        <Checkbox checked={pos >= 0} onCheckedChange={() => setS({ ...s, participants: toggleIn(s.participants, u.id) })} />
                                        {pos >= 0 && <Badge variant="outline" className="px-1 py-0">{pos + 1}</Badge>}{u.full_name || u.username}
                                    </label>
                                );
                            })}
                        </div>
                        <p className="text-[11px] text-muted-foreground">{t('alarmwf.oncall.participants_help')}</p>
                    </div>
                    <label className="flex items-center gap-2 text-sm"><Switch checked={s.enabled} onCheckedChange={v => setS({ ...s, enabled: v })} />{t('alarmwf.enabled')}</label>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('common.cancel')}</Button>
                    <Button onClick={save} disabled={!s.name.trim() || s.participants.length === 0}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function OverrideForm({ schedule }: { schedule: OnCallSchedule }) {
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
            setUser(''); setFrom(''); setTo(''); setReason('');
            void qc.invalidateQueries({ queryKey: ['alarm-schedules'] });
            void qc.invalidateQueries({ queryKey: ['alarm-oncall-now'] });
        } catch (e) { showApiError(e); }
    };
    return (
        <div className="flex flex-wrap items-end gap-2 pt-2 border-t">
            <Select value={user} onValueChange={setUser}>
                <SelectTrigger className="w-40 h-8"><SelectValue placeholder={t('alarmwf.oncall.who')} /></SelectTrigger>
                <SelectContent>{users.filter(u => u.org_id !== null).map(u => <SelectItem key={u.id} value={String(u.id)}>{u.full_name || u.username}</SelectItem>)}</SelectContent>
            </Select>
            <Input type="datetime-local" className="w-52 h-8" value={from} onChange={e => setFrom(e.target.value)} />
            <Input type="datetime-local" className="w-52 h-8" value={to} onChange={e => setTo(e.target.value)} />
            <Input className="w-40 h-8" placeholder={t('alarmwf.reason')} value={reason} onChange={e => setReason(e.target.value)} />
            <Button size="sm" variant="outline" className="h-8" disabled={!user || !from || !to} onClick={add}>{t('alarmwf.oncall.add_override')}</Button>
        </div>
    );
}

function OnCallTab({ admin }: { admin: boolean }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const { data: schedules = [] } = useQuery({ queryKey: ['alarm-schedules'], queryFn: alarmWorkflowApi.schedules });
    const { data: now = [] } = useQuery({ queryKey: ['alarm-oncall-now'], queryFn: alarmWorkflowApi.onCallNow, refetchInterval: 60_000 });
    const { data: users = [] } = useUsers();
    const [edit, setEdit] = useState<(Omit<OnCallSchedule, 'id' | 'overrides'> & { id?: number }) | null>(null);
    const fmt = (s?: string) => (s ? new Date(s).toLocaleString(i18n.language, { weekday: 'short', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : '');
    return (
        <div className="space-y-3">
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base flex items-center gap-2"><Phone size={16} /> {t('alarmwf.oncall.now')}</CardTitle></CardHeader>
                <CardContent className="text-sm space-y-1">
                    {now.length === 0 && <span className="text-muted-foreground">—</span>}
                    {now.map(n => (
                        <div key={n.schedule_id} className="flex flex-wrap gap-x-2">
                            <span className="font-medium">{n.schedule}:</span>
                            {n.on_call ? <span>{n.full_name || n.username}{n.email ? ` <${n.email}>` : ''} · {t('alarmwf.oncall.until', { time: fmt(n.until) })}{n.override ? ` · ${t('alarmwf.oncall.override')}` : ''}</span>
                                : <span className="text-muted-foreground">{t('alarmwf.oncall.nobody')}</span>}
                        </div>
                    ))}
                </CardContent>
            </Card>
            {admin && <Button size="sm" className="gap-1" onClick={() => setEdit(emptySchedule())}><Plus size={14} /> {t('alarmwf.oncall.new')}</Button>}
            {schedules.length === 0 && <EmptyState icon={CalendarClock} title={t('alarmwf.oncall.empty')} description={t('alarmwf.oncall.empty_desc')} />}
            {schedules.map(s => (
                <Card key={s.id} className={s.enabled ? '' : 'opacity-60'}>
                    <CardHeader className="pb-2 flex flex-row items-center gap-2 space-y-0">
                        <CardTitle className="text-base">{s.name}</CardTitle>
                        <Badge variant="outline">{t(`alarmwf.oncall.${s.rotation}`)}</Badge>
                        <span className="text-xs text-muted-foreground">{s.rotation === 'weekly' ? `${t(`alarmwf.oncall.day_${s.handoff_weekday}`)} ` : ''}{s.handoff_time} · {s.timezone}</span>
                        {admin && <div className="ml-auto flex gap-1">
                            <Button size="icon" variant="ghost" className="size-8" aria-label={t('common.edit')} onClick={() => setEdit(s)}><Pencil size={14} /></Button>
                            <Button size="icon" variant="ghost" className="size-8 text-status-critical" aria-label={t('common.delete')} onClick={async () => {
                                if (!(await confirmAction({ title: `${t('common.delete')} ${s.name}?`, destructive: true }))) return;
                                try { await alarmWorkflowApi.deleteSchedule(s.id); void qc.invalidateQueries({ queryKey: ['alarm-schedules'] }); } catch (e) { showApiError(e); }
                            }}><Trash2 size={14} /></Button>
                        </div>}
                    </CardHeader>
                    <CardContent className="text-sm space-y-2">
                        <p>{s.participants.map((id, i) => `${i + 1}. ${userName(users, id)}`).join('  ·  ')}</p>
                        {s.overrides.length > 0 && (
                            <ul className="text-xs space-y-0.5">
                                {s.overrides.map(o => (
                                    <li key={o.id} className="flex items-center gap-2">
                                        <span>{t('alarmwf.oncall.override')}: {o.username} · {fmt(o.starts_at)} → {fmt(o.ends_at)}{o.reason ? ` · ${o.reason}` : ''}</span>
                                        {admin && <Button size="icon" variant="ghost" className="size-6" aria-label={t('common.delete')} onClick={async () => {
                                            if (!(await confirmAction({ title: `${t('common.delete')}: ${t('alarmwf.oncall.override')} ${o.username}?`, destructive: true }))) return;
                                            try { await alarmWorkflowApi.deleteOverride(s.id, o.id); void qc.invalidateQueries({ queryKey: ['alarm-schedules'] }); } catch (e) { showApiError(e); }
                                        }}><X size={12} /></Button>}
                                    </li>
                                ))}
                            </ul>
                        )}
                        {admin && <OverrideForm schedule={s} />}
                    </CardContent>
                </Card>
            ))}
            {edit && <ScheduleDialog key={edit.id ?? 'new'} schedule={edit} onClose={() => setEdit(null)} />}
        </div>
    );
}

// ── Settings ───────────────────────────────────────────────────────────

function SettingsTab({ admin }: { admin: boolean }) {
    const { data, dataUpdatedAt } = useQuery({ queryKey: ['alarm-settings'], queryFn: alarmWorkflowApi.settings });
    return data ? <SettingsForm key={dataUpdatedAt} admin={admin} initial={data} /> : null;
}

function SettingsForm({ admin, initial }: { admin: boolean; initial: AlarmSettings }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [s, setS] = useState<AlarmSettings>(initial);
    const numField = (key: keyof AlarmSettings, label: string, help?: string) => (
        <div className="space-y-1">
            <Label>{label}</Label>
            <Input type="number" min={0} disabled={!admin} value={s[key] as number} onChange={e => setS({ ...s, [key]: Number(e.target.value) })} />
            {help && <p className="text-[11px] text-muted-foreground">{help}</p>}
        </div>
    );
    const save = async () => {
        try {
            await alarmWorkflowApi.saveSettings(s);
            toast.success(t('alarmwf.settings.saved'));
            void qc.invalidateQueries({ queryKey: ['alarm-settings'] });
        } catch (e) { showApiError(e); }
    };
    return (
        <div className="space-y-4">
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('alarmwf.settings.ack')}</CardTitle></CardHeader>
                <CardContent className="space-y-3 text-sm">
                    <div>
                        <div className="mb-1">{t('alarmwf.settings.comment_priorities')}</div>
                        <div className="flex gap-3">
                            {[1, 2, 3, 4].map(p => (
                                <label key={p} className="flex items-center gap-1.5"><Checkbox disabled={!admin} checked={s.ack_comment_priorities.includes(p)}
                                    onCheckedChange={() => setS({ ...s, ack_comment_priorities: toggleIn(s.ack_comment_priorities, p) })} />P{p}</label>
                            ))}
                        </div>
                    </div>
                    <label className="flex items-center gap-2"><Switch disabled={!admin} checked={s.rtn_ack_required} onCheckedChange={v => setS({ ...s, rtn_ack_required: v })} />{t('alarmwf.settings.rtn_ack')}</label>
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('alarmwf.settings.by_priority')}</CardTitle></CardHeader>
                <CardContent>
                    <div className="grid grid-cols-[auto_1fr_1fr] gap-2 items-center text-sm max-w-xl">
                        <span /><span className="text-muted-foreground">{t('alarmwf.settings.response_target')}</span><span className="text-muted-foreground">{t('alarmwf.settings.max_shelve')}</span>
                        {['1', '2', '3', '4'].map(p => (
                            <div key={p} className="contents">
                                <span className="font-medium">{t(`alarmwf.priority.${p}`)}</span>
                                <Input type="number" min={0} disabled={!admin} value={(s.response_targets_s[p] ?? 0) / 60}
                                    onChange={e => setS({ ...s, response_targets_s: { ...s.response_targets_s, [p]: Math.round(Number(e.target.value) * 60) } })} />
                                <Input type="number" min={0} disabled={!admin} value={s.max_shelve_minutes[p] ?? 0}
                                    onChange={e => setS({ ...s, max_shelve_minutes: { ...s.max_shelve_minutes, [p]: Number(e.target.value) } })} />
                            </div>
                        ))}
                    </div>
                </CardContent>
            </Card>
            <Card>
                <CardHeader className="pb-2"><CardTitle className="text-base">{t('alarmwf.settings.kpi')}</CardTitle></CardHeader>
                <CardContent className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                    {numField('flood_threshold', t('alarmwf.settings.flood_threshold'))}
                    {numField('stale_hours', t('alarmwf.settings.stale_hours'))}
                    {numField('chatter_count', t('alarmwf.settings.chatter_count'))}
                    {numField('chatter_window_s', t('alarmwf.settings.chatter_window'))}
                    {numField('fleeting_seconds', t('alarmwf.settings.fleeting'))}
                    {numField('operator_positions', t('alarmwf.settings.operators'), t('alarmwf.settings.operators_help'))}
                </CardContent>
            </Card>
            {admin && <Button onClick={save}>{t('common.save')}</Button>}
        </div>
    );
}

export default function AlarmEscalationPage() {
    const { t } = useTranslation();
    const { isAdmin } = useAuthStore();
    const admin = isAdmin();
    return (
        <div className="space-y-4">
            <SettingsPageHeader
                title={t('alarmwf.esc.title')}
                description={t('alarmwf.esc.subtitle')}
            />
            <Tabs defaultValue="policies">
                <TabsList>
                    <TabsTrigger value="policies">{t('alarmwf.esc.tab_policies')}</TabsTrigger>
                    <TabsTrigger value="oncall">{t('alarmwf.esc.tab_oncall')}</TabsTrigger>
                    <TabsTrigger value="settings">{t('alarmwf.esc.tab_settings')}</TabsTrigger>
                </TabsList>
                <TabsContent value="policies"><PoliciesTab admin={admin} /></TabsContent>
                <TabsContent value="oncall"><OnCallTab admin={admin} /></TabsContent>
                <TabsContent value="settings"><SettingsTab admin={admin} /></TabsContent>
            </Tabs>
        </div>
    );
}
