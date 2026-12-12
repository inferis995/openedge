import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { CalendarClock, Hand, Pencil, Play, Plus, RotateCcw, Trash2 } from 'lucide-react';

import { automationApi, type ProgramValue, type Schedule } from '@/api/automation';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { StatusBadge } from '@/components/ui/status-badge';
import { RunsTable, ValueInput } from '@/components/automation/common';
import { ScheduleEditor } from '@/components/automation/ScheduleEditor';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { formatValue, valueClass, WEEKDAYS, weekBlocks } from '@/lib/automation';
import { confirmAction } from '@/lib/confirm';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Time programs run by the server on points of any protocol
// (docs/modules/AUTOMATION.md): the list with the value in force now and the
// next event; one program's week, next days, override and log.

function useFmt(s: Pick<Schedule, 'value_type' | 'options'>) {
    const { t } = useTranslation();
    return (v: ProgramValue | null | undefined) => formatValue(v, s, t('auto.on'), t('auto.off'));
}

function sourceLabel(t: TFunction, source?: string): string {
    if (!source) return '';
    if (source.startsWith('exception:')) return t('auto.source_exception', { name: source.slice(10) });
    return t(`auto.source_${source}`, { defaultValue: source });
}

/** The week as seven bars of 24 hours. */
function WeekGrid({ s }: { s: Schedule }) {
    const { t } = useTranslation();
    const fmt = useFmt(s);
    const weeks = weekBlocks(s);
    return (
        <div className="grid gap-1" role="img" aria-label={t('auto.week')}>
            <div className="ml-12 flex text-[10px] text-muted-foreground">
                {[0, 3, 6, 9, 12, 15, 18, 21].map((h) => <span key={h} style={{ width: `${100 / 8}%` }}>{String(h).padStart(2, '0')}</span>)}
            </div>
            {weeks.map((blocks, d) => (
                <div key={d} className="flex items-center gap-2">
                    <span className="w-10 text-xs text-muted-foreground">{t(`auto.day_${WEEKDAYS[d]}`)}</span>
                    <div className="relative h-6 flex-1 overflow-hidden rounded border bg-muted/30">
                        {blocks.map((b, i) => (
                            <div key={i} className={`absolute top-0 bottom-0 border-r border-background/60 text-[10px] leading-6 px-1 truncate ${valueClass(b.value, s)}`}
                                style={{ left: `${(100 * b.from) / 1440}%`, width: `${(100 * (b.to - b.from)) / 1440}%` }}
                                title={`${Math.floor(b.from / 60)}:${String(Math.round(b.from % 60)).padStart(2, '0')} → ${fmt(b.value)}`}>
                                {fmt(b.value)}
                            </div>
                        ))}
                    </div>
                </div>
            ))}
        </div>
    );
}

function OverrideDialog({ s, open, onOpenChange }: { s: Schedule; open: boolean; onOpenChange: (o: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [value, setValue] = useState<ProgramValue | null>(s.now.value ?? null);
    const [mode, setMode] = useState<'minutes' | 'next' | 'until'>(s.next ? 'next' : 'minutes');
    const [minutes, setMinutes] = useState(60);
    const [until, setUntil] = useState('');
    const [reason, setReason] = useState('');
    const go = useMutation({
        mutationFn: () => automationApi.override(s.id, {
            value: value as ProgramValue, reason,
            ...(mode === 'minutes' ? { minutes } : mode === 'next' ? { until_next_event: true } : { until: new Date(until).toISOString() }),
        }),
        onSuccess: (r) => {
            qc.invalidateQueries({ queryKey: ['automation-schedules'] });
            qc.invalidateQueries({ queryKey: ['automation-schedule', s.id] });
            qc.invalidateQueries({ queryKey: ['automation-runs'] });
            if (r.run.status === 'ok') showApiSuccess(t('auto.override_done'));
            else showApiError(new Error(t('auto.override_partial')));
            onOpenChange(false);
        },
        onError: (e) => showApiError(e),
    });
    const ok = value !== null && value !== undefined && !(typeof value === 'number' && Number.isNaN(value))
        && (mode !== 'until' || until !== '') && (mode !== 'minutes' || minutes > 0);
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('auto.override_title', { name: s.name })}</DialogTitle>
                    <DialogDescription>{t('auto.override_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3">
                    <div className="grid gap-1">
                        <Label>{t('auto.value')}</Label>
                        <ValueInput type={s.value_type} options={s.options} value={value} onChange={setValue} />
                    </div>
                    <RadioGroup value={mode} onValueChange={(v) => setMode(v as typeof mode)} className="grid gap-2">
                        <label className="flex items-center gap-2 text-sm"><RadioGroupItem value="minutes" />{t('auto.for_minutes')}
                            <Input type="number" min={1} className="w-24" value={minutes} onChange={(e) => setMinutes(Number(e.target.value))} disabled={mode !== 'minutes'} />
                        </label>
                        <label className="flex items-center gap-2 text-sm"><RadioGroupItem value="next" disabled={!s.next} />{t('auto.until_next')}</label>
                        <label className="flex items-center gap-2 text-sm"><RadioGroupItem value="until" />{t('auto.until_time')}
                            <Input type="datetime-local" className="w-56" value={until} onChange={(e) => setUntil(e.target.value)} disabled={mode !== 'until'} />
                        </label>
                    </RadioGroup>
                    <div className="grid gap-1">
                        <Label htmlFor="ov-reason">{t('auto.reason')}</Label>
                        <Input id="ov-reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} />
                    </div>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!ok || go.isPending} onClick={() => go.mutate()}>{t('auto.override_apply')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function ScheduleDetail({ id }: { id: number }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const navigate = useNavigate();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [editing, setEditing] = useState(false);
    const [overriding, setOverriding] = useState(false);
    const q = useQuery({ queryKey: ['automation-schedule', id], queryFn: () => automationApi.schedule(id), refetchInterval: 15_000 });
    const preview = useQuery({ queryKey: ['automation-preview', id], queryFn: () => automationApi.preview(id), refetchInterval: 60_000 });
    const runs = useQuery({ queryKey: ['automation-runs', 'schedule', id], queryFn: () => automationApi.runs({ kind: 'schedule', ref_id: id, limit: 50 }), refetchInterval: 15_000 });
    const refresh = () => {
        qc.invalidateQueries({ queryKey: ['automation-schedule', id] });
        qc.invalidateQueries({ queryKey: ['automation-schedules'] });
        qc.invalidateQueries({ queryKey: ['automation-runs'] });
    };
    const apply = useMutation({ mutationFn: () => automationApi.apply(id), onSuccess: () => { refresh(); showApiSuccess(t('auto.applied')); }, onError: (e) => showApiError(e) });
    const cancel = useMutation({ mutationFn: () => automationApi.cancelOverride(id), onSuccess: () => { refresh(); showApiSuccess(t('auto.override_cancelled')); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: () => automationApi.deleteSchedule(id), onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-schedules'] }); navigate('/automation'); }, onError: (e) => showApiError(e) });
    const s = q.data;
    const fmt = useFmt(s ?? { value_type: 'number' });
    const when = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language, { weekday: 'short', day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' }) : '—');
    return (
        <QueryState isLoading={q.isLoading} error={q.error} onRetry={() => void q.refetch()} skeleton="cards">
            {s && (
                <div className="space-y-4">
                    <PageHeader title={s.name} icon={CalendarClock} description={s.description || t('auto.schedules_hint')}
                        breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: s.name }]}
                        secondaryActions={isAdmin && (
                            <>
                                <Button variant="outline" size="sm" className="gap-1" onClick={() => setEditing(true)}><Pencil size={14} />{t('common.edit')}</Button>
                                <Button variant="outline" size="sm" className="gap-1" onClick={async () => {
                                    if (await confirmAction({ title: t('auto.delete_schedule', { name: s.name }), destructive: true })) del.mutate();
                                }}><Trash2 size={14} />{t('common.delete')}</Button>
                            </>
                        )}
                        actions={
                            <div className="flex gap-2">
                                <Button variant="outline" className="gap-1" onClick={() => apply.mutate()} disabled={apply.isPending || !s.now.in_force}><Play size={14} />{t('auto.apply_now')}</Button>
                                {s.override
                                    ? <Button className="gap-1" onClick={() => cancel.mutate()} disabled={cancel.isPending}><RotateCcw size={14} />{t('auto.override_cancel')}</Button>
                                    : <Button className="gap-1" onClick={() => setOverriding(true)}><Hand size={14} />{t('auto.override')}</Button>}
                            </div>
                        }>
                        <div className="flex flex-wrap gap-2 text-sm">
                            {!s.enabled && <StatusBadge tone="neutral">{t('auto.disabled')}</StatusBadge>}
                            {s.override && <StatusBadge tone="warning" pulse>{t('auto.overridden', { value: fmt(s.override.value), until: when(s.override.until), by: s.override.by })}</StatusBadge>}
                            <span className="text-muted-foreground">{t('auto.zone', { zone: s.zone })}</span>
                        </div>
                    </PageHeader>
                    <div className="grid gap-4 md:grid-cols-3">
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-sm">{t('auto.value_now')}</CardTitle></CardHeader>
                            <CardContent>
                                <div className="text-2xl font-semibold">{s.now.in_force ? fmt(s.now.value) : t('auto.not_in_force')}</div>
                                <div className="text-xs text-muted-foreground">{s.now.since && t('auto.since', { at: when(s.now.since) })} {sourceLabel(t, s.now.source)}</div>
                            </CardContent>
                        </Card>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-sm">{t('auto.next_event')}</CardTitle></CardHeader>
                            <CardContent>
                                <div className="text-2xl font-semibold">{s.next ? fmt(s.next.value) : '—'}</div>
                                <div className="text-xs text-muted-foreground">{s.next && `${when(s.next.at)} · ${sourceLabel(t, s.next.source)}`}</div>
                            </CardContent>
                        </Card>
                        <Card>
                            <CardHeader className="pb-2"><CardTitle className="text-sm">{t('auto.last_write')}</CardTitle></CardHeader>
                            <CardContent>
                                <div className="text-2xl font-semibold">{fmt(s.last_value)}</div>
                                <div className="text-xs text-muted-foreground">{when(s.last_run_at)} {s.last_status && t(`auto.status_${s.last_status}`, { defaultValue: s.last_status })}</div>
                            </CardContent>
                        </Card>
                    </div>
                    <Card>
                        <CardHeader className="pb-2"><CardTitle className="text-base">{t('auto.week')}</CardTitle></CardHeader>
                        <CardContent className="space-y-3">
                            <WeekGrid s={s} />
                            {s.exceptions.length > 0 && (
                                <div className="text-sm">
                                    <div className="font-medium">{t('auto.exceptions')}</div>
                                    <ul className="text-xs text-muted-foreground list-disc pl-5">
                                        {s.exceptions.map((x, i) => (
                                            <li key={i}>{x.name || `#${i + 1}`} · {t('auto.priority')} {x.priority} · {x.calendar_id ? t('auto.calendar_n', { id: x.calendar_id }) : `${x.date}${x.to ? ` → ${x.to}` : ''}`} · {x.events.length ? x.events.map((e) => `${e.time} ${fmt(e.value)}`).join(', ') : t('auto.exception_no_events')}</li>
                                        ))}
                                    </ul>
                                </div>
                            )}
                        </CardContent>
                    </Card>
                    <Card>
                        <CardHeader className="pb-2"><CardTitle className="text-base">{t('auto.next_days')}</CardTitle></CardHeader>
                        <CardContent>
                            {(preview.data?.transitions ?? []).length === 0 ? <p className="text-sm text-muted-foreground">{t('auto.no_transitions')}</p> : (
                                <ul className="grid gap-1 text-sm sm:grid-cols-2 lg:grid-cols-3">
                                    {(preview.data?.transitions ?? []).slice(0, 60).map((tr, i) => (
                                        <li key={i} className="flex items-center gap-2">
                                            <span className={`inline-block h-3 w-3 rounded ${valueClass(tr.value, s)}`} />
                                            <span className="tabular-nums">{when(tr.at)}</span>
                                            <span className="font-medium">{fmt(tr.value)}</span>
                                            <span className="text-xs text-muted-foreground">{sourceLabel(t, tr.source)}</span>
                                        </li>
                                    ))}
                                </ul>
                            )}
                        </CardContent>
                    </Card>
                    <Card>
                        <CardHeader className="pb-2"><CardTitle className="text-base">{t('auto.log')}</CardTitle></CardHeader>
                        <CardContent><RunsTable runs={runs.data ?? []} /></CardContent>
                    </Card>
                    {editing && <ScheduleEditor open={editing} onOpenChange={setEditing} schedule={s} />}
                    {overriding && <OverrideDialog s={s} open={overriding} onOpenChange={setOverriding} />}
                </div>
            )}
        </QueryState>
    );
}

export default function SchedulesPage() {
    const { t, i18n } = useTranslation();
    const { id } = useParams();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [creating, setCreating] = useState(false);
    const list = useQuery({ queryKey: ['automation-schedules', selectedOrgId], queryFn: automationApi.schedules, enabled: !!selectedOrgId && !id, refetchInterval: 15_000 });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('auto.pick_org')}</p>;
    if (id) return <ScheduleDetail id={Number(id)} />;
    const rows = list.data ?? [];
    const when = (iso?: string) => (iso ? new Date(iso).toLocaleString(i18n.language, { weekday: 'short', hour: '2-digit', minute: '2-digit' }) : '—');
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.schedules_title')} icon={CalendarClock} description={t('auto.schedules_hint')}
                actions={isAdmin && <Button className="gap-1" onClick={() => setCreating(true)}><Plus size={14} />{t('auto.new_schedule')}</Button>} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} skeleton="cards">
                {rows.length === 0 ? <EmptyState icon={CalendarClock} title={t('auto.no_schedules')} description={t('auto.no_schedules_hint')} /> : (
                    <div className="grid gap-3 md:grid-cols-2 xl:grid-cols-3">
                        {rows.map((s) => {
                            const fmt = (v: ProgramValue | null | undefined) => formatValue(v, s, t('auto.on'), t('auto.off'));
                            return (
                                <Link key={s.id} to={`/automation/schedules/${s.id}`} className="block">
                                    <Card className="h-full hover:border-primary/60 transition-colors">
                                        <CardHeader className="pb-2">
                                            <CardTitle className="text-base flex flex-wrap items-center gap-2">
                                                {s.name}
                                                {!s.enabled && <StatusBadge tone="neutral">{t('auto.disabled')}</StatusBadge>}
                                                {s.override && <StatusBadge tone="warning" pulse>{t('auto.override')}</StatusBadge>}
                                                {s.last_status && s.last_status !== 'ok' && <StatusBadge tone="critical">{t(`auto.status_${s.last_status}`, { defaultValue: s.last_status })}</StatusBadge>}
                                            </CardTitle>
                                        </CardHeader>
                                        <CardContent className="text-sm space-y-1">
                                            <div className="flex items-baseline gap-2">
                                                <span className="text-2xl font-semibold">{s.now.in_force ? fmt(s.now.value) : '—'}</span>
                                                <span className="text-xs text-muted-foreground">{sourceLabel(t, s.now.source)}</span>
                                            </div>
                                            <div className="text-xs text-muted-foreground">
                                                {s.next ? t('auto.next_at', { value: fmt(s.next.value), at: when(s.next.at) }) : t('auto.no_next')}
                                            </div>
                                            <div className="text-xs text-muted-foreground">{t('auto.drives', { tags: s.tag_ids.length })}{s.scene_id ? ` · ${t('auto.drives_scene')}` : ''}</div>
                                        </CardContent>
                                    </Card>
                                </Link>
                            );
                        })}
                    </div>
                )}
            </QueryState>
            {creating && <ScheduleEditor open={creating} onOpenChange={setCreating} />}
        </div>
    );
}
