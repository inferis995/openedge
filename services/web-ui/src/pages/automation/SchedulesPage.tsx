import { useId, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { AlertTriangle, CalendarClock, Plus } from '@/components/icons';

import { automationApi, type ProgramException, type ProgramValue, type Schedule } from '@/api/automation';
import { PickOrg } from '@/components/buildings/common';
import { DayPlan, WeekInWords, type PlanRow } from '@/components/automation/DayPlan';
import { RunsTable, ValueInput } from '@/components/automation/common';
import { ScheduleEditor } from '@/components/automation/ScheduleEditor';
import { useRefusal } from '@/components/automation/useNote';
import { useOrgTags } from '@/components/automation/useOrgTags';
import { useValueText } from '@/components/automation/useValueText';
import { MissingNote } from '@/components/sequences/common';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { Segmented } from '@/components/ui/filters';
import { Input } from '@/components/ui/input';
import { MoreActions } from '@/components/ui/more-actions';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { StatusBadge } from '@/components/ui/status-badge';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { KpiGrid, KpiTile, Section } from '@/components/verticals/kit';
import { livePoll } from '@/lib/livePoll';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { previewDays, programValues, RUN_TONE, weekBlocks, WEEKDAYS, zonedNow } from '@/lib/automation';
import { confirmAction } from '@/lib/confirm';
import { fmtWhen } from '@/lib/mesFormat';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Time programs run by the server on points of any protocol
// (docs/modules/AUTOMATION.md): the list with the value in force now and the
// next event; one program's week, next days, override and log.

function sourceLabel(t: TFunction, source?: string): string {
    if (!source) return '';
    if (source.startsWith('exception:')) return t('auto.source_exception', { name: source.slice(10) });
    return t(`auto.source_${source}`, { defaultValue: source });
}

/** Today: the time alone; another day: the weekday (and the date past a week) with it. */
function useWhen() {
    const { t, i18n } = useTranslation();
    return (iso?: string | null) => {
        if (!iso) return '–';
        const d = new Date(iso);
        const time = d.toLocaleTimeString(i18n.language, { hour: '2-digit', minute: '2-digit' });
        if (d.toDateString() === new Date().toDateString()) return t('auto.today_at', { time });
        const near = Math.abs(d.getTime() - Date.now()) < 6 * 86_400_000;
        return near ? `${d.toLocaleDateString(i18n.language, { weekday: 'long' })} ${time}` : fmtWhen(iso);
    };
}

/** The week as it is programmed, or the next days on their dates with the exceptions in them. */
function WeekSection({ s, fmt }: { s: Schedule; fmt: (v: ProgramValue | null | undefined) => string }) {
    const { t, i18n } = useTranslation();
    const [view, setView] = useState<'week' | 'next'>('week');
    const preview = useQuery({ queryKey: ['automation-preview', s.id], queryFn: () => automationApi.preview(s.id), refetchInterval: livePoll(60_000) });
    const now = zonedNow(s.zone);
    const values = programValues(s);
    // 1 January 2024 is a Monday.
    const longDay = (d: number) => new Date(2024, 0, 1 + d).toLocaleDateString(i18n.language, { weekday: 'long' });
    const week: PlanRow[] = weekBlocks(s).map((blocks, d) => ({
        key: WEEKDAYS[d], label: longDay(d), blocks, now: d === now.day ? now.minutes : undefined,
    }));
    const next: PlanRow[] = preview.data ? previewDays(preview.data).map((d, i) => ({
        key: d.date, blocks: d.blocks, note: d.exception, now: i === 0 ? now.minutes : undefined,
        label: new Date(`${d.date}T12:00:00`).toLocaleDateString(i18n.language, { weekday: 'short', day: 'numeric', month: 'short' }),
    })) : [];
    return (
        <Section title={t('auto.week')} description={view === 'next' ? t('auto.next_hint') : undefined}
            actions={<Segmented label={t('auto.week')} value={view} onValueChange={setView}
                options={[{ value: 'week', label: t('auto.typical_week') }, { value: 'next', label: t('auto.next_days') }]} />}>
            <div className="rounded-lg border bg-card p-4">
                {view === 'week' ? (
                    <>
                        <DayPlan rows={week} values={values} format={fmt} />
                        <WeekInWords weekly={s.weekly} format={fmt} className="mt-4 border-t sm:sr-only" />
                    </>
                ) : preview.error && !preview.data ? (
                    <ErrorState title={t('auto.preview_failed')} error={preview.error} onRetry={() => void preview.refetch()} />
                ) : !preview.data ? <PageSkeleton rows={4} /> : (
                    <>
                        <DayPlan rows={next} values={values} format={fmt} />
                        <ul className="mt-4 divide-y border-t text-sm sm:sr-only">
                            {preview.data.transitions.slice(0, 60).map((tr) => (
                                <li key={tr.at} className="flex gap-3 py-2">
                                    <span className="w-32 shrink-0 text-muted-foreground">{new Date(`${tr.at.slice(0, 10)}T12:00:00`).toLocaleDateString(i18n.language, { weekday: 'short', day: 'numeric', month: 'short' })}, {tr.at.slice(11, 16)}</span>
                                    <span className="font-medium">{fmt(tr.value)}</span>
                                </li>
                            ))}
                            {preview.data.transitions.length === 0 && <li className="py-2 text-muted-foreground">{t('auto.no_transitions')}</li>}
                        </ul>
                    </>
                )}
            </div>
        </Section>
    );
}

/** The days that do not follow the week, highest priority first. */
function ExceptionsSection({ s, fmt }: { s: Schedule; fmt: (v: ProgramValue | null | undefined) => string }) {
    const { t, i18n } = useTranslation();
    const calendars = useQuery({ queryKey: ['automation-calendars'], queryFn: automationApi.calendars, enabled: s.exceptions.some((x) => x.calendar_id) });
    const day = (iso?: string) => (iso ? new Date(`${iso}T12:00:00`).toLocaleDateString(i18n.language, { day: 'numeric', month: 'short', year: 'numeric' }) : '');
    const when = (x: ProgramException) => {
        if (x.calendar_id) return calendars.data?.find((c) => c.id === x.calendar_id)?.name ?? t('auto.calendar_n', { id: x.calendar_id });
        return x.to && x.to !== x.date ? t('auto.from_to', { from: day(x.date), to: day(x.to) }) : day(x.date);
    };
    return (
        <Section title={t('auto.exceptions')}>
            <div className="overflow-hidden rounded-lg border bg-card">
                <Table>
                    <TableHeader>
                        <TableRow>
                            <TableHead>{t('auto.name')}</TableHead><TableHead>{t('auto.exception_when')}</TableHead>
                            <TableHead>{t('auto.exception_events')}</TableHead><TableHead className="text-right">{t('auto.priority')}</TableHead>
                        </TableRow>
                    </TableHeader>
                    <TableBody>
                        {[...s.exceptions].sort((a, b) => a.priority - b.priority).map((x, i) => (
                            <TableRow key={i}>
                                <TableCell className="font-medium">{x.name || t('auto.exception_n', { n: i + 1 })}</TableCell>
                                <TableCell>{when(x)}</TableCell>
                                <TableCell>
                                    {x.events.length === 0 ? <span className="text-muted-foreground">{t('auto.exception_no_events')}</span> : (
                                        <span className="flex flex-wrap gap-x-4">
                                            {x.events.map((e) => <span key={e.time} className="whitespace-nowrap">{e.time} <span className="font-medium">{fmt(e.value)}</span></span>)}
                                        </span>
                                    )}
                                </TableCell>
                                <TableCell className="text-right">{x.priority}</TableCell>
                            </TableRow>
                        ))}
                    </TableBody>
                </Table>
            </div>
        </Section>
    );
}

function OverrideDialog({ s, open, onOpenChange }: { s: Schedule; open: boolean; onOpenChange: (o: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const id = useId();
    const whenText = useWhen();
    const [value, setValue] = useState<ProgramValue | null>(s.now.value ?? null);
    const [mode, setMode] = useState<'minutes' | 'next' | 'until'>(s.next ? 'next' : 'minutes');
    const [minutes, setMinutes] = useState(60);
    const [until, setUntil] = useState('');
    const [reason, setReason] = useState('');
    const refused = useRefusal();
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
        onError: refused,
    });
    const valueOk = value !== null && value !== undefined && !(typeof value === 'number' && Number.isNaN(value));
    const endOk = (mode !== 'until' || until !== '') && (mode !== 'minutes' || minutes > 0);
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>{t('auto.override_title', { name: s.name })}</DialogTitle>
                    <DialogDescription>{t('auto.override_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4">
                    <Field label={t('auto.value')} htmlFor={`${id}-value`}>
                        <ValueInput id={`${id}-value`} type={s.value_type} options={s.options} value={value} onChange={setValue} />
                    </Field>
                    <Field label={t('auto.override_length')}>
                        <RadioGroup value={mode} onValueChange={(v) => setMode(v as typeof mode)} className="grid gap-1" aria-label={t('auto.override_length')}>
                            <label className="flex min-h-10 items-center gap-2 text-sm"><RadioGroupItem value="next" disabled={!s.next} />
                                {s.next ? t('auto.until_next_at', { at: whenText(s.next.at) }) : t('auto.no_next')}</label>
                            <div className="flex min-h-10 items-center gap-2 text-sm">
                                <label className="flex items-center gap-2"><RadioGroupItem value="minutes" />{t('auto.for_minutes')}</label>
                                <Input type="number" min={1} className="w-24 text-right" aria-label={t('auto.minutes')} value={minutes}
                                    onChange={(e) => setMinutes(Number(e.target.value))} disabled={mode !== 'minutes'} />
                                <span>{t('auto.minutes')}</span>
                            </div>
                            <div className="flex min-h-10 items-center gap-2 text-sm">
                                <label className="flex shrink-0 items-center gap-2"><RadioGroupItem value="until" />{t('auto.until_time')}</label>
                                <Input type="datetime-local" className="min-w-0 max-w-56" aria-label={t('auto.override_end')} value={until}
                                    onChange={(e) => setUntil(e.target.value)} disabled={mode !== 'until'} />
                            </div>
                        </RadioGroup>
                    </Field>
                    <Field label={t('auto.reason')} htmlFor="ov-reason" optional>
                        <Input id="ov-reason" value={reason} maxLength={500} onChange={(e) => setReason(e.target.value)} />
                    </Field>
                </div>
                <DialogFooter>
                    <MissingNote fields={[!valueOk && t('auto.value'), !endOk && t('auto.override_length')]} />
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valueOk || !endOk || go.isPending} onClick={() => go.mutate()}>{t('auto.override_apply')}</Button>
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
    const q = useQuery({ queryKey: ['automation-schedule', id], queryFn: () => automationApi.schedule(id), refetchInterval: livePoll(15_000) });
    const runs = useQuery({ queryKey: ['automation-runs', 'schedule', id], queryFn: () => automationApi.runs({ kind: 'schedule', ref_id: id, limit: 50 }), refetchInterval: livePoll(15_000) });
    const { data: tags = [] } = useOrgTags();
    const refresh = () => {
        qc.invalidateQueries({ queryKey: ['automation-schedule', id] });
        qc.invalidateQueries({ queryKey: ['automation-schedules'] });
        qc.invalidateQueries({ queryKey: ['automation-runs'] });
    };
    const apply = useMutation({ mutationFn: () => automationApi.apply(id), onSuccess: () => { refresh(); showApiSuccess(t('auto.applied')); }, onError: (e) => showApiError(e) });
    const cancel = useMutation({ mutationFn: () => automationApi.cancelOverride(id), onSuccess: () => { refresh(); showApiSuccess(t('auto.override_cancelled')); }, onError: (e) => showApiError(e) });
    const del = useMutation({ mutationFn: () => automationApi.deleteSchedule(id), onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-schedules'] }); navigate('/automation'); }, onError: (e) => showApiError(e) });
    const s = q.data;
    const fmt = useValueText(s, s?.tag_ids);
    const when = useWhen();
    const day = (iso?: string) => (iso ? new Date(`${iso.slice(0, 10)}T12:00:00`).toLocaleDateString(i18n.language, { day: 'numeric', month: 'long', year: 'numeric' }) : '');
    const tagName = (tagId: number) => { const tg = tags.find((x) => x.id === tagId); return tg ? tg.alias || tg.code : t('auto.tag_n', { id: tagId }); };
    const askDelete = async () => {
        if (s && await confirmAction({ title: t('auto.delete_schedule', { name: s.name }), destructive: true })) del.mutate();
    };
    return (
        <QueryState isLoading={q.isLoading} error={q.data ? null : q.error} onRetry={() => void q.refetch()}>
            {s && (
                <div className="space-y-6">
                    <PageHeader title={s.name} description={s.description || undefined}
                        breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: s.name }]}
                        secondaryActions={<>
                            <Button variant="outline" onClick={() => apply.mutate()} disabled={apply.isPending || !s.now.in_force}>{t('auto.apply_now')}</Button>
                            {isAdmin && <MoreActions actions={[
                                { id: 'edit', label: t('common.edit'), onSelect: () => setEditing(true) },
                                { id: 'delete', label: t('common.delete'), destructive: true, separatorBefore: true, onSelect: () => void askDelete() },
                            ]} />}
                        </>}
                        actions={s.override
                            ? <Button onClick={() => cancel.mutate()} disabled={cancel.isPending}>{t('auto.override_cancel')}</Button>
                            : <Button onClick={() => setOverriding(true)}>{t('auto.override')}</Button>} />

                    {s.override && (
                        <Alert variant="warning">
                            <AlertTriangle aria-hidden />
                            <AlertDescription>
                                {t('auto.overridden', { value: fmt(s.override.value), until: when(s.override.until), by: s.override.by })}
                                {s.override.reason && <> {t('auto.override_why', { reason: s.override.reason })}</>}
                            </AlertDescription>
                        </Alert>
                    )}
                    {!s.enabled && <Alert><AlertTriangle aria-hidden /><AlertDescription>{t('auto.disabled_note')}</AlertDescription></Alert>}

                    <KpiGrid className="grid-cols-1 sm:grid-cols-3 md:grid-cols-3 xl:grid-cols-3">
                        <KpiTile label={t('auto.value_now')} value={s.now.in_force ? fmt(s.now.value) : t('auto.not_in_force')}
                            period={s.now.in_force ? [s.now.since && t('auto.since', { at: when(s.now.since) }), s.now.source !== 'weekly' && sourceLabel(t, s.now.source)].filter(Boolean).join(', ') : undefined} />
                        <KpiTile label={t('auto.next_event')} value={s.next ? fmt(s.next.value) : '–'}
                            period={s.next ? [when(s.next.at), s.next.source !== 'weekly' && sourceLabel(t, s.next.source)].filter(Boolean).join(', ') : t('auto.no_next')} />
                        <KpiTile label={t('auto.last_write')} value={fmt(s.last_value)}
                            period={s.last_run_at ? (
                                <span className="flex flex-wrap items-center gap-x-2">{when(s.last_run_at)}
                                    {s.last_status && s.last_status !== 'ok' && <StatusBadge tone={RUN_TONE[s.last_status as keyof typeof RUN_TONE] ?? 'neutral'}>{t(`auto.status_${s.last_status}`, { defaultValue: s.last_status })}</StatusBadge>}
                                </span>
                            ) : t('auto.never_written')} />
                    </KpiGrid>

                    <WeekSection s={s} fmt={fmt} />
                    {s.exceptions.length > 0 && <ExceptionsSection s={s} fmt={fmt} />}

                    <Section title={t('auto.settings')}>
                        <div className="rounded-lg border bg-card px-4 py-1">
                            <DetailList columns={2}>
                                <DetailItem label={t('auto.targets')}>{s.tag_ids.map(tagName).join(', ')}</DetailItem>
                                {s.value_type === 'bool' && <DetailItem label={t('auto.target_scene')}>{s.scene_id ? <SceneName id={s.scene_id} /> : undefined}</DetailItem>}
                                <DetailItem label={t('auto.default_value')}>{s.default_value === undefined || s.default_value === null ? undefined : fmt(s.default_value)}</DetailItem>
                                <DetailItem label={t('auto.valid')}>
                                    {s.effective_from && s.effective_to ? t('auto.from_to', { from: day(s.effective_from), to: day(s.effective_to) })
                                        : s.effective_from ? t('auto.valid_from', { day: day(s.effective_from) })
                                        : s.effective_to ? t('auto.valid_to', { day: day(s.effective_to) }) : t('auto.valid_always')}
                                </DetailItem>
                                <DetailItem label={t('auto.timezone')}>{s.zone.replace(/_/g, ' ')}</DetailItem>
                                <DetailItem label={t('auto.resync')}>{t(s.resync_on_start ? 'common.yes' : 'common.no')}</DetailItem>
                            </DetailList>
                        </div>
                    </Section>

                    <Section title={t('auto.log')}>
                        <div className="overflow-hidden rounded-lg border bg-card">
                            {runs.error && !runs.data ? <ErrorState title={t('auto.log_failed')} error={runs.error} onRetry={() => void runs.refetch()} />
                                : runs.isLoading ? <div className="p-4"><PageSkeleton rows={3} /></div>
                                : <RunsTable runs={runs.data ?? []} format={fmt} />}
                        </div>
                    </Section>
                    {editing && <ScheduleEditor open={editing} onOpenChange={setEditing} schedule={s} />}
                    {overriding && <OverrideDialog s={s} open={overriding} onOpenChange={setOverriding} />}
                </div>
            )}
        </QueryState>
    );
}

function SceneName({ id }: { id: number }) {
    const { t } = useTranslation();
    const scenes = useQuery({ queryKey: ['automation-scenes'], queryFn: automationApi.scenes });
    return <Link to="/automation/scenes" className="text-primary hover:underline">{scenes.data?.find((x) => x.id === id)?.name ?? t('auto.kind_scene')}</Link>;
}

function ScheduleRow({ s }: { s: Schedule }) {
    const { t } = useTranslation();
    const fmt = useValueText(s, s.tag_ids);
    const when = useWhen();
    const { data: tags = [] } = useOrgTags();
    const names = s.tag_ids.map((id) => { const tg = tags.find((x) => x.id === id); return tg ? tg.alias || tg.code : t('auto.tag_n', { id }); });
    const special = s.now.source && s.now.source !== 'weekly' && s.now.source !== 'default' ? sourceLabel(t, s.now.source) : '';
    return (
        <TableRow>
            <TableCell>
                <span className="block">
                    <Link to={`/automation/schedules/${s.id}`} className="font-medium text-primary hover:underline">{s.name}</Link>
                    {s.description && <span className="block text-xs text-muted-foreground">{s.description}</span>}
                </span>
            </TableCell>
            <TableCell>
                <span className="block"><span className={cn('text-base font-semibold', !s.enabled && 'text-muted-foreground')}>{s.now.in_force ? fmt(s.now.value) : t('auto.not_in_force')}</span>
                    {special && <span className="block text-xs text-muted-foreground">{special}</span>}</span>
            </TableCell>
            <TableCell>
                {s.next ? <span className="block"><span className="font-medium">{fmt(s.next.value)}</span>
                    <span className="block text-xs text-muted-foreground">{when(s.next.at)}</span></span> : <span className="text-muted-foreground">{t('auto.no_next')}</span>}
            </TableCell>
            <TableCell>
                <span className="block">
                    {names.slice(0, 2).join(', ')}{names.length > 2 && ` ${t('auto.and_more', { count: names.length - 2 })}`}
                    {s.scene_id ? <span className="block">{t('auto.a_scene')}</span> : names.length === 0 && '–'}
                </span>
            </TableCell>
            <TableCell>
                <span className="flex flex-wrap gap-x-3 gap-y-1 max-sm:justify-end">
                    {s.override ? <StatusBadge tone="warning">{t('auto.forced')}</StatusBadge>
                        : <StatusBadge tone={s.enabled ? 'good' : 'neutral'}>{t(s.enabled ? 'auto.active' : 'auto.disabled')}</StatusBadge>}
                    {s.last_status && s.last_status !== 'ok' && s.last_status !== 'skipped' && (
                        <StatusBadge tone={RUN_TONE[s.last_status as keyof typeof RUN_TONE] ?? 'critical'}>{t('auto.last_write_status', { status: t(`auto.status_${s.last_status}`, { defaultValue: s.last_status }).toLowerCase() })}</StatusBadge>
                    )}
                </span>
            </TableCell>
        </TableRow>
    );
}

export default function SchedulesPage() {
    const { t } = useTranslation();
    const { id } = useParams();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [creating, setCreating] = useState(false);
    const list = useQuery({ queryKey: ['automation-schedules', selectedOrgId], queryFn: automationApi.schedules, enabled: !!selectedOrgId && !id, refetchInterval: livePoll(15_000) });
    if (!selectedOrgId) return <PickOrg title={t('auto.schedules_title')} />;
    if (id) return <ScheduleDetail id={Number(id)} />;
    const rows = list.data ?? [];
    const create = isAdmin && <Button onClick={() => setCreating(true)}><Plus size={16} />{t('auto.new_schedule')}</Button>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.schedules_title')} description={t('auto.schedules_hint')} actions={rows.length > 0 && create} />
            <QueryState isLoading={list.isLoading} error={list.data ? null : list.error} onRetry={() => void list.refetch()}>
                <div className="overflow-hidden rounded-lg border bg-card">
                    {rows.length === 0 ? <EmptyState icon={CalendarClock} title={t('auto.no_schedules')} description={t('auto.no_schedules_hint')} action={create || undefined} /> : (
                        <Table>
                            <TableHeader>
                                <TableRow>
                                    <TableHead>{t('auto.name')}</TableHead><TableHead>{t('auto.now')}</TableHead><TableHead>{t('auto.next_event')}</TableHead>
                                    <TableHead>{t('auto.drives')}</TableHead><TableHead>{t('auto.log_status')}</TableHead>
                                </TableRow>
                            </TableHeader>
                            <TableBody>{rows.map((s) => <ScheduleRow key={s.id} s={s} />)}</TableBody>
                        </Table>
                    )}
                </div>
            </QueryState>
            {creating && <ScheduleEditor open={creating} onOpenChange={setCreating} />}
        </div>
    );
}
