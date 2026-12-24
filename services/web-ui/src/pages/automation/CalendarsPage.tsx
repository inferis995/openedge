import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { CalendarDays, Pencil, Plus, Trash2, X } from '@/components/icons';

import { automationApi, type AutomationCalendar, type CalendarEntry, type EntryKind } from '@/api/automation';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { EmptyState } from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { PageHeader } from '@/components/ui/page-header';
import { QueryState } from '@/components/ui/page-state';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { confirmAction } from '@/lib/confirm';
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
            <DialogContent className="max-w-3xl max-h-[90vh] overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{cal ? t('auto.edit_calendar') : t('auto.new_calendar')}</DialogTitle>
                    <DialogDescription>{t('auto.calendar_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-3">
                    {!cal && (presets.data ?? []).length > 0 && (
                        <div className="flex flex-wrap items-center gap-2 text-sm">
                            <span className="text-muted-foreground">{t('auto.start_from_preset')}</span>
                            {(presets.data ?? []).map((p) => (
                                <Button key={p.key} type="button" size="sm" variant="outline"
                                    onClick={() => { setEntries(p.entries.map((e) => ({ ...e }))); if (!name) setName(p.name); }}>{p.name}</Button>
                            ))}
                        </div>
                    )}
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="grid gap-1"><Label htmlFor="cal-name">{t('auto.name')}</Label><Input id="cal-name" value={name} onChange={(e) => setName(e.target.value)} /></div>
                        <div className="grid gap-1"><Label htmlFor="cal-desc">{t('auto.description')}</Label><Input id="cal-desc" value={description} onChange={(e) => setDescription(e.target.value)} /></div>
                    </div>
                    <Label>{t('auto.entries')}</Label>
                    {entries.map((e, i) => (
                        <div key={i} className={`grid gap-2 rounded-md border p-2 sm:grid-cols-[9rem_1fr_9rem_9rem_auto] sm:items-center ${entryOk(e) ? '' : 'border-status-critical'}`}>
                            <Select value={e.kind} onValueChange={(v) => set(i, { kind: v as EntryKind, date: '', to: '', offset: 0 })}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>{KINDS.map((k) => <SelectItem key={k} value={k}>{t(`auto.entry_${k}`)}</SelectItem>)}</SelectContent>
                            </Select>
                            <Input placeholder={t('auto.name')} value={e.name ?? ''} onChange={(ev) => set(i, { name: ev.target.value })} />
                            {e.kind === 'easter' ? (
                                <div className="flex items-center gap-1 sm:col-span-2">
                                    <Input type="number" className="w-24" value={e.offset ?? 0} onChange={(ev) => set(i, { offset: Number(ev.target.value) })} />
                                    <span className="text-xs text-muted-foreground">{t('auto.easter_offset_hint')}</span>
                                </div>
                            ) : (
                                <>
                                    <Input type={e.kind === 'yearly' ? 'text' : 'date'} placeholder={e.kind === 'yearly' ? 'MM-DD' : ''} value={e.date ?? ''}
                                        onChange={(ev) => set(i, { date: ev.target.value })} />
                                    {e.kind === 'date' ? <span /> : (
                                        <Input type={e.kind === 'yearly' ? 'text' : 'date'} placeholder={e.kind === 'yearly' ? t('auto.optional_mmdd') : ''} value={e.to ?? ''}
                                            onChange={(ev) => set(i, { to: ev.target.value })} />
                                    )}
                                </>
                            )}
                            <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')} onClick={() => setEntries(entries.filter((_, j) => j !== i))}><X size={16} /></Button>
                        </div>
                    ))}
                    <Button type="button" variant="outline" size="sm" className="w-fit gap-1" onClick={() => setEntries([...entries, { kind: 'yearly', date: '' }])}><Plus size={16} />{t('auto.add_entry')}</Button>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}

function CalendarCard({ c, isAdmin, onEdit }: { c: AutomationCalendar; isAdmin: boolean; onEdit: () => void }) {
    const { t, i18n } = useTranslation();
    const qc = useQueryClient();
    const [year, setYear] = useState(new Date().getFullYear());
    const days = useQuery({ queryKey: ['automation-calendar', c.id, year], queryFn: () => automationApi.calendar(c.id, year) });
    const del = useMutation({
        mutationFn: () => automationApi.deleteCalendar(c.id),
        onSuccess: () => { qc.invalidateQueries({ queryKey: ['automation-calendars'] }); showApiSuccess(t('auto.deleted')); },
        onError: (e) => showApiError(e),
    });
    return (
        <Card>
            <CardHeader className="pb-2">
                <CardTitle className="text-base flex flex-wrap items-center gap-2">
                    {c.name}
                    <span className="text-xs font-normal text-muted-foreground">{t('auto.used_by', { n: c.used_by })}</span>
                    <span className="ml-auto flex items-center gap-1">
                        <Input type="number" className="h-8 w-24" value={year} aria-label={t('auto.year')} onChange={(e) => setYear(Number(e.target.value))} />
                        {isAdmin && <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.edit')} onClick={onEdit}><Pencil size={16} /></Button>}
                        {isAdmin && <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t('common.delete')} disabled={c.used_by > 0} onClick={async () => {
                            if (await confirmAction({ title: t('auto.delete_calendar', { name: c.name }), destructive: true })) del.mutate();
                        }}><Trash2 size={16} /></Button>}
                    </span>
                </CardTitle>
            </CardHeader>
            <CardContent>
                {c.description && <p className="text-sm text-muted-foreground mb-2">{c.description}</p>}
                <ul className="grid gap-0.5 text-xs sm:grid-cols-2">
                    {(days.data?.days ?? []).map((d) => (
                        <li key={d.date}><span className="tabular-nums">{new Date(`${d.date}T12:00:00`).toLocaleDateString(i18n.language, { weekday: 'short', day: '2-digit', month: 'short' })}</span>
                            {d.name && <span className="text-muted-foreground"> · {d.name}</span>}</li>
                    ))}
                </ul>
                {(days.data?.days ?? []).length === 0 && <p className="text-xs text-muted-foreground">{t('auto.no_days')}</p>}
            </CardContent>
        </Card>
    );
}

export default function CalendarsPage() {
    const { t } = useTranslation();
    const { selectedOrgId } = useNavigationStore();
    const isAdmin = useAuthStore((st) => st.isAdmin());
    const [editing, setEditing] = useState<AutomationCalendar | null | undefined>(undefined);
    const list = useQuery({ queryKey: ['automation-calendars', selectedOrgId], queryFn: automationApi.calendars, enabled: !!selectedOrgId });
    if (!selectedOrgId) return <p className="p-6 text-muted-foreground">{t('auto.pick_org')}</p>;
    const rows = list.data ?? [];
    return (
        <div className="space-y-4">
            <PageHeader title={t('auto.calendars_title')} icon={CalendarDays} description={t('auto.calendars_hint')}
                breadcrumbs={[{ label: t('auto.schedules_title'), to: '/automation' }, { label: t('auto.calendars_title') }]}
                actions={isAdmin && <Button className="gap-1" onClick={() => setEditing(null)}><Plus size={16} />{t('auto.new_calendar')}</Button>} />
            <QueryState isLoading={list.isLoading} error={list.error} onRetry={() => void list.refetch()} skeleton="cards">
                {rows.length === 0 ? <EmptyState icon={CalendarDays} title={t('auto.no_calendars')} description={t('auto.no_calendars_hint')} /> : (
                    <div className="grid gap-3 lg:grid-cols-2">
                        {rows.map((c) => <CalendarCard key={c.id} c={c} isAdmin={isAdmin} onEdit={() => setEditing(c)} />)}
                    </div>
                )}
            </QueryState>
            {editing !== undefined && <CalendarEditor cal={editing} open onOpenChange={(o) => !o && setEditing(undefined)} />}
        </div>
    );
}
