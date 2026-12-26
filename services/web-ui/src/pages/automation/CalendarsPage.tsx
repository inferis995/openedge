import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarDays, ChevronLeft, ChevronRight, Pencil, Plus, Trash2 } from '@/components/icons';

import { automationApi, type AutomationCalendar, type CalendarEntry, type EntryKind } from '@/api/automation';
import { PickOrg } from '@/components/buildings/common';
import { AddRow, FormSection, MissingNote } from '@/components/sequences/common';
import { RowActions, type RowAction } from '@/components/table/RowActions';
import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Field } from '@/components/ui/field';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { PageHeader } from '@/components/ui/page-header';
import { ErrorState, PageSkeleton, QueryState } from '@/components/ui/page-state';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { dayRuns, localDay } from '@/lib/automation';
import { confirmAction } from '@/lib/confirm';
import { cn } from '@/lib/utils';
import { useAuthStore } from '@/stores/useAuthStore';
import { useNavigationStore } from '@/stores/useNavigationStore';

// Holiday and exception calendars (docs/modules/AUTOMATION.md): days, ranges,
// days every year, days counted from Easter; several schedules refer to one.

const KINDS: EntryKind[] = ['yearly', 'date', 'range', 'easter'];

function entryOk(e: CalendarEntry): boolean {
    switch (e.kind) {
        case 'date': return /^\d{4}-\d{2}-\d{2}$/.test(e.date ?? '');
        case 'range': return /^\d{4}-\d{2}-\d{2}$/.test(e.date ?? '') && /^\d{4}-\d{2}-\d{2}$/.test(e.to ?? '') && (e.to ?? '') >= (e.date ?? '');
        case 'yearly': return /^\d{2}-\d{2}$/.test(e.date ?? '') && (!e.to || /^\d{2}-\d{2}$/.test(e.to));
        case 'easter': return Math.abs(e.offset ?? 0) <= 100;
    }
    return false;
}

/** A day of every year, as MM-DD, chosen by its day and its month. */
function MonthDay({ value, onChange, label }: { value?: string; onChange: (v: string) => void; label: string }) {
    const { t, i18n } = useTranslation();
    const [mm = '', dd = ''] = (value ?? '').split('-');
    const set = (m: string, d: string) => onChange(m || d ? `${m}-${d}` : '');
    // 2024 has the 29th of February.
    const days = mm ? new Date(2024, Number(mm), 0).getDate() : 31;
    return (
        <div className="flex gap-1" role="group" aria-label={label}>
            <NativeSelect className="w-18" aria-label={t('auto.entry_date')} value={dd} onChange={(e) => set(mm, e.target.value)}>
                <option value="">–</option>
                {Array.from({ length: days }, (_, i) => String(i + 1).padStart(2, '0')).map((d) => <option key={d} value={d}>{Number(d)}</option>)}
            </NativeSelect>
            <NativeSelect className="w-24" aria-label={t('auto.month')} value={mm}
                onChange={(e) => set(e.target.value, Number(dd) > new Date(2024, Number(e.target.value), 0).getDate() ? '' : dd)}>
                <option value="">–</option>
                {Array.from({ length: 12 }, (_, i) => <option key={i} value={String(i + 1).padStart(2, '0')}>{new Date(2024, i, 1).toLocaleDateString(i18n.language, { month: 'short' })}</option>)}
            </NativeSelect>
        </div>
    );
}

/** The day of every year; most entries are one day, so the last one is asked for only when wanted. */
function YearlyDates({ e, onChange }: { e: CalendarEntry; onChange: (patch: Partial<CalendarEntry>) => void }) {
    const { t } = useTranslation();
    const [more, setMore] = useState(false);
    return (
        <div className="flex flex-wrap items-center gap-2">
            <MonthDay label={t('auto.from_day')} value={e.date} onChange={(v) => onChange({ date: v })} />
            {more || e.to ? (<>
                <span className="text-sm text-muted-foreground">{t('auto.until_optional')}</span>
                <MonthDay label={t('auto.to_day')} value={e.to} onChange={(v) => onChange({ to: v })} />
            </>) : <Button type="button" variant="ghost" size="sm" onClick={() => setMore(true)}>{t('auto.more_days')}</Button>}
        </div>
    );
}

function CalendarEditor({ cal, open, onOpenChange }: { cal?: AutomationCalendar | null; open: boolean; onOpenChange: (o: boolean) => void }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const presets = useQuery({ queryKey: ['automation-presets'], queryFn: automationApi.presets, enabled: open && !cal });
    const [name, setName] = useState(cal?.name ?? '');
    const [description, setDescription] = useState(cal?.description ?? '');
    const [entries, setEntries] = useState<CalendarEntry[]>(cal?.entries.map((e) => ({ ...e })) ?? []);
    const set = (i: number, patch: Partial<CalendarEntry>) => setEntries(entries.map((e, j) => (j === i ? { ...e, ...patch } : e)));
    const save = useMutation({
        mutationFn: () => automationApi.saveCalendar({ id: cal?.id, name, description, entries }),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-calendars'] }); showApiSuccess(t('auto.saved')); onOpenChange(false); },
        onError: (e) => showApiError(e),
    });
    const valid = name.trim() !== '' && entries.every(entryOk);
    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-4xl">
                <DialogHeader>
                    <DialogTitle>{cal ? t('auto.edit_calendar') : t('auto.new_calendar')}</DialogTitle>
                    <DialogDescription>{t('auto.calendar_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <Field label={t('auto.name')} htmlFor="cal-name"><Input id="cal-name" value={name} onChange={(e) => setName(e.target.value)} /></Field>
                        <Field label={t('auto.description')} htmlFor="cal-desc" optional><Input id="cal-desc" value={description} onChange={(e) => setDescription(e.target.value)} /></Field>
                    </div>
                    <FormSection title={t('auto.entries')} hint={entries.some((e) => e.kind === 'easter') ? t('auto.easter_offset_hint') : undefined}>
                        {!cal && (presets.data ?? []).length > 0 && (
                            <div className="flex flex-wrap items-center gap-2 text-sm">
                                <span className="text-muted-foreground">{t('auto.start_from_preset')}</span>
                                {(presets.data ?? []).map((p) => (
                                    <Button key={p.key} type="button" size="sm" variant="outline"
                                        onClick={() => { setEntries(p.entries.map((e) => ({ ...e }))); if (!name) setName(p.name); }}>{p.name}</Button>
                                ))}
                            </div>
                        )}
                        {entries.length > 0 && (
                            <ul className="divide-y rounded-md border">
                                {entries.map((e, i) => (
                                    <li key={i} className="flex items-start gap-1 py-3 pl-3 pr-1">
                                        <div className="grid min-w-0 flex-1 gap-2 md:grid-cols-[10.5rem_minmax(0,2fr)_minmax(0,3fr)]">
                                            <NativeSelect className="w-full" aria-label={t('auto.entry_kind')} value={e.kind} onChange={(ev) => set(i, { kind: ev.target.value as EntryKind, date: '', to: '', offset: 0 })}>
                                                {KINDS.map((k) => <option key={k} value={k}>{t(`auto.entry_${k}`)}</option>)}
                                            </NativeSelect>
                                            <Input placeholder={t('auto.name')} aria-label={t('auto.name')} value={e.name ?? ''} onChange={(ev) => set(i, { name: ev.target.value })} />
                                            {e.kind === 'easter' ? (
                                                <div className="flex items-center gap-2">
                                                    <Input type="number" className="w-20 shrink-0 text-right" aria-label={t('auto.easter_offset')} value={e.offset ?? 0} onChange={(ev) => set(i, { offset: Number(ev.target.value) })} />
                                                    <span className="text-sm text-muted-foreground">{t('auto.easter_offset_unit')}</span>
                                                </div>
                                            ) : e.kind === 'date' ? (
                                                <Input type="date" className="sm:w-44" aria-label={t('auto.entry_date')} value={e.date ?? ''} onChange={(ev) => set(i, { date: ev.target.value })} />
                                            ) : e.kind === 'range' ? (
                                                <div className="grid grid-cols-2 gap-2">
                                                    <Input type="date" aria-label={t('auto.from_day')} value={e.date ?? ''} onChange={(ev) => set(i, { date: ev.target.value })} />
                                                    <Input type="date" aria-label={t('auto.to_day')} min={e.date || undefined} value={e.to ?? ''} onChange={(ev) => set(i, { to: ev.target.value })} />
                                                </div>
                                            ) : (
                                                <YearlyDates e={e} onChange={(patch) => set(i, patch)} />
                                            )}
                                            {!entryOk(e) && <p className="text-xs text-status-critical md:col-start-3">{t(`auto.entry_fix_${e.kind}`)}</p>}
                                        </div>
                                        <IconButton icon={Trash2} className="text-muted-foreground" label={t('auto.remove_entry', { name: e.name || i + 1 })} onClick={() => setEntries(entries.filter((_, j) => j !== i))} />
                                    </li>
                                ))}
                            </ul>
                        )}
                        <AddRow onClick={() => setEntries([...entries, { kind: 'yearly', date: '' }])}>{t('auto.add_entry')}</AddRow>
                    </FormSection>
                </div>
                <DialogFooter>
                    <MissingNote fields={[name.trim() === '' && t('auto.name'), !entries.every(entryOk) && t('auto.missing_entry_dates')]} />
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

/** One calendar with the days it gives in the year on screen; consecutive days with one name are one line. */
function CalendarBlock({ c, year, isAdmin, onEdit }: { c: AutomationCalendar; year: number; isAdmin: boolean; onEdit: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const days = useQuery({ queryKey: ['automation-calendar', c.id, year], queryFn: () => automationApi.calendar(c.id, year) });
    const del = useMutation({
        mutationFn: () => automationApi.deleteCalendar(c.id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-calendars'] }); showApiSuccess(t('auto.deleted')); },
        onError: (e) => showApiError(e),
    });
    const show = (iso: string, opts: Intl.DateTimeFormatOptions) => new Date(`${iso}T12:00:00`).toLocaleDateString(i18n.language, opts);
    const span = (from: string, to: string) => {
        if (from === to) return show(from, { weekday: 'short', day: 'numeric', month: 'short' });
        const end = show(to, { day: 'numeric', month: 'short' });
        return `${from.slice(0, 7) === to.slice(0, 7) ? show(from, { day: 'numeric' }) : show(from, { day: 'numeric', month: 'short' })} – ${end}`;
    };
    const actions: RowAction[] = [
        { id: 'edit', label: t('common.edit'), icon: Pencil, onSelect: onEdit },
        { id: 'delete', label: c.used_by > 0 ? t('auto.delete_in_use') : t('common.delete'), icon: Trash2, destructive: true, separatorBefore: true, disabled: c.used_by > 0, onSelect: () => void (async () => {
            if (await confirmAction({ title: t('auto.delete_calendar', { name: c.name }), destructive: true })) del.mutate();
        })() },
    ];
    const runs = dayRuns(days.data?.days ?? []);
    const today = localDay();
    return (
        <section className="p-4" aria-label={c.name}>
            <div className="flex items-start gap-3">
                <div className="min-w-0 flex-1">
                    <h2 className="text-base font-semibold">{c.name}</h2>
                    <p className="text-sm text-muted-foreground">{[c.description, c.used_by > 0 ? t('auto.used_by', { count: c.used_by }) : t('auto.not_used')].filter(Boolean).join('. ')}</p>
                </div>
                {isAdmin && <RowActions label={c.name} actions={actions} />}
            </div>
            {days.isLoading ? <PageSkeleton rows={2} /> : days.error && !days.data ? (
                <ErrorState title={t('auto.days_failed')} error={days.error} onRetry={() => void days.refetch()} />
            ) : runs.length === 0 ? <p className="mt-3 text-sm text-muted-foreground">{t('auto.no_days')}</p> : (
                <ul className="mt-3 gap-x-8 text-sm sm:columns-2 xl:columns-3">
                    {runs.map((r) => (
                        <li key={r.from} className={cn('flex break-inside-avoid gap-3 border-b py-1.5', r.to < today && 'text-muted-foreground')}>
                            <span className="w-32 shrink-0">{span(r.from, r.to)}</span>
                            <span className={cn('min-w-0', r.to >= today && 'font-medium')}>{r.name || '–'}</span>
                        </li>
                    ))}
                </ul>
            )}
        </section>
    );
}

export default function CalendarsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [editing, setEditing] = useState<AutomationCalendar | null | undefined>(undefined);
    const [year, setYear] = useState(new Date().getFullYear());
    const list = useQuery({ queryKey: ['automation-calendars', selectedOrgId], queryFn: automationApi.calendars, enabled: !!selectedOrgId });
    if (!selectedOrgId) return <PickOrg title={t('auto.calendars_title')} />;
    const rows = list.data ?? [];
    const create = isAdmin && <Button onClick={() => setEditing(null)}><Plus size={16} />{t('auto.new_calendar')}</Button>;
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.calendars_title')} description={t('auto.calendars_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.calendars_title') }]}
                actions={rows.length > 0 && create} />
            <QueryState isLoading={list.isLoading} error={list.data ? null : list.error} onRetry={() => void list.refetch()}>
                {rows.length === 0 ? (
                    <div className="rounded-lg border bg-card">
                        <EmptyState icon={CalendarDays} title={t('auto.no_calendars')} description={t('auto.no_calendars_hint')} action={create || undefined} />
                    </div>
                ) : (<>
                    <div className="flex items-center gap-1" role="group" aria-label={t('auto.year')}>
                        <IconButton icon={ChevronLeft} variant="outline" label={t('auto.year_before')} onClick={() => setYear(year - 1)} />
                        <span className="w-16 text-center text-base font-semibold" aria-live="polite">{year}</span>
                        <IconButton icon={ChevronRight} variant="outline" label={t('auto.year_after')} onClick={() => setYear(year + 1)} />
                    </div>
                    <div className="divide-y rounded-lg border bg-card">
                        {rows.map((c) => <CalendarBlock key={c.id} c={c} year={year} isAdmin={isAdmin} onEdit={() => setEditing(c)} />)}
                    </div>
                </>)}
            </QueryState>
            {editing !== undefined && <CalendarEditor cal={editing} open onOpenChange={(o) => !o && setEditing(undefined)} />}
        </div>
    );
}
