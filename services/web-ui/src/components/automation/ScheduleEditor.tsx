// The editor of a time program: what it drives, its week (events per day,
// with copy to other days), its exceptions (calendars or dates, each with
// its own events), its default value, effective dates and time zone.
import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, Plus, X } from '@/components/icons';

import { automationApi, type Program, type ProgramEvent, type ProgramException, type Schedule, type ScheduleInput, type ValueType } from '@/api/automation';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { showApiError, showApiSuccess } from '@/lib/api-error-handler';
import { copyDay, dayProblem, emptyProgram, sortEvents, valueFits, WEEKDAYS } from '@/lib/automation';
import { TagsField, ValueInput } from './common';

type Draft = ScheduleInput & { id?: number };

function draftOf(s?: Schedule | null): Draft {
    if (!s) {
        return { name: '', description: '', enabled: true, tag_ids: [], resync_on_start: true, timezone: '', ...emptyProgram('number') };
    }
    return {
        id: s.id, name: s.name, description: s.description, enabled: s.enabled, site_id: s.site_id, timezone: s.timezone ?? '',
        tag_ids: [...s.tag_ids], scene_id: s.scene_id, resync_on_start: s.resync_on_start, value_type: s.value_type,
        options: s.options?.map((o) => ({ ...o })), weekly: s.weekly.map((d) => d.map((e) => ({ ...e }))),
        exceptions: s.exceptions.map((x) => ({ ...x, events: x.events.map((e) => ({ ...e })) })),
        default_value: s.default_value, effective_from: s.effective_from ?? '', effective_to: s.effective_to ?? '',
    };
}

/** A day's events, editable. */
function EventsEditor({ events, program, onChange }: { events: ProgramEvent[]; program: Program; onChange: (e: ProgramEvent[]) => void }) {
    const { t } = useTranslation();
    const set = (i: number, patch: Partial<ProgramEvent>) => onChange(events.map((e, j) => (j === i ? { ...e, ...patch } : e)));
    const problem = dayProblem(events, program.value_type);
    return (
        <div className="grid gap-1">
            {events.map((e, i) => (
                <div key={i} className="flex items-center gap-2">
                    <Input type="time" step={60} className="w-32" value={e.time} aria-label={t('auto.time')}
                        onChange={(ev) => set(i, { time: ev.target.value.slice(0, 5) })} />
                    <ValueInput type={program.value_type} options={program.options} value={e.value} className="w-40" onChange={(v) => set(i, { value: v })} />
                    <Button type="button" variant="ghost" size="icon" className="h-8 w-8" aria-label={t('common.delete')}
                        onClick={() => onChange(events.filter((_, j) => j !== i))}><X size={16} /></Button>
                </div>
            ))}
            <div className="flex items-center gap-2">
                <Button type="button" variant="outline" size="sm" className="gap-1"
                    onClick={() => onChange([...events, { time: '08:00', value: program.value_type === 'bool' ? true : program.value_type === 'text' ? '' : (program.options?.[0]?.value ?? 0) }])}>
                    <Plus size={16} />{t('auto.add_event')}
                </Button>
                {problem && <span className="text-xs text-status-critical">{t(`auto.problem_${problem.split(':')[0]}`, { at: problem.split(':').slice(1).join(':') })}</span>}
            </div>
        </div>
    );
}

export function ScheduleEditor({ open, onOpenChange, schedule }: { open: boolean; onOpenChange: (o: boolean) => void; schedule?: Schedule | null }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [d, setD] = useState<Draft>(() => draftOf(schedule));
    const [day, setDay] = useState(0);
    const [copyTo, setCopyTo] = useState<number[]>([]);
    const calendars = useQuery({ queryKey: ['automation-calendars'], queryFn: automationApi.calendars, enabled: open });
    const scenes = useQuery({ queryKey: ['automation-scenes'], queryFn: automationApi.scenes, enabled: open });
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setD((x) => ({ ...x, [k]: v }));
    const setException = (i: number, patch: Partial<ProgramException>) =>
        set('exceptions', d.exceptions.map((x, j) => (j === i ? { ...x, ...patch } : x)));

    const changeType = (type: ValueType) => setD((x) => ({ ...x, ...emptyProgram(type), name: x.name, scene_id: type === 'bool' ? x.scene_id : null }));

    const problems = [
        ...d.weekly.map((evs) => dayProblem(evs, d.value_type)),
        ...d.exceptions.map((x) => dayProblem(x.events, d.value_type)),
    ].filter(Boolean);
    const defaultOk = d.default_value === undefined || d.default_value === null || valueFits(d.default_value, d.value_type);
    const valid = d.name.trim() !== '' && (d.tag_ids.length > 0 || !!d.scene_id) && problems.length === 0 && defaultOk
        && d.exceptions.every((x) => x.calendar_id || x.date);

    const save = useMutation({
        mutationFn: () => automationApi.saveSchedule({
            ...d,
            weekly: d.weekly.map(sortEvents),
            exceptions: d.exceptions.map((x) => ({ ...x, events: sortEvents(x.events) })),
            default_value: d.default_value ?? undefined,
            effective_from: d.effective_from || undefined,
            effective_to: d.effective_to || undefined,
        }),
        onSuccess: () => {
            qc.invalidateQueries({ queryKey: ['automation-schedules'] });
            qc.invalidateQueries({ queryKey: ['automation-schedule'] });
            showApiSuccess(t('auto.saved'));
            onOpenChange(false);
        },
        onError: (e) => showApiError(e),
    });

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-4xl max-h-[90vh] overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>{d.id ? t('auto.edit_schedule') : t('auto.new_schedule')}</DialogTitle>
                    <DialogDescription>{t('auto.schedule_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid gap-4">
                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="grid gap-1">
                            <Label htmlFor="sch-name">{t('auto.name')}</Label>
                            <Input id="sch-name" value={d.name} onChange={(e) => set('name', e.target.value)} />
                        </div>
                        <div className="grid gap-1">
                            <Label>{t('auto.value_type')}</Label>
                            <Select value={d.value_type} onValueChange={(v) => changeType(v as ValueType)}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    {(['number', 'bool', 'enum', 'text'] as ValueType[]).map((x) => <SelectItem key={x} value={x}>{t(`auto.type_${x}`)}</SelectItem>)}
                                </SelectContent>
                            </Select>
                        </div>
                        <div className="grid gap-1 sm:col-span-2">
                            <Label htmlFor="sch-desc">{t('auto.description')}</Label>
                            <Textarea id="sch-desc" rows={2} value={d.description} onChange={(e) => set('description', e.target.value)} />
                        </div>
                    </div>

                    {d.value_type === 'enum' && (
                        <div className="grid gap-1">
                            <Label>{t('auto.enum_options')}</Label>
                            {(d.options ?? []).map((o, i) => (
                                <div key={i} className="flex gap-2">
                                    <Input type="number" className="w-24" value={o.value}
                                        onChange={(e) => set('options', (d.options ?? []).map((x, j) => (j === i ? { ...x, value: Number(e.target.value) } : x)))} />
                                    <Input value={o.label} onChange={(e) => set('options', (d.options ?? []).map((x, j) => (j === i ? { ...x, label: e.target.value } : x)))} />
                                    <Button type="button" variant="ghost" size="icon" aria-label={t('common.delete')}
                                        onClick={() => set('options', (d.options ?? []).filter((_, j) => j !== i))}><X size={16} /></Button>
                                </div>
                            ))}
                            <Button type="button" variant="outline" size="sm" className="w-fit gap-1"
                                onClick={() => set('options', [...(d.options ?? []), { value: (d.options?.length ?? 0), label: '' }])}><Plus size={16} />{t('auto.add_option')}</Button>
                        </div>
                    )}

                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                        <div className="grid gap-1">
                            <Label>{t('auto.targets')}</Label>
                            <TagsField value={d.tag_ids} onChange={(ids) => set('tag_ids', ids)} />
                        </div>
                        <div className="grid gap-1">
                            <Label>{t('auto.target_scene')}</Label>
                            <Select value={d.scene_id ? String(d.scene_id) : 'none'} disabled={d.value_type !== 'bool'}
                                onValueChange={(v) => set('scene_id', v === 'none' ? null : Number(v))}>
                                <SelectTrigger><SelectValue /></SelectTrigger>
                                <SelectContent>
                                    <SelectItem value="none">{t('auto.no_scene')}</SelectItem>
                                    {(scenes.data ?? []).map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                </SelectContent>
                            </Select>
                            <p className="text-xs text-muted-foreground">{t('auto.target_scene_hint')}</p>
                        </div>
                    </div>

                    <div>
                        <div className="flex flex-wrap items-center gap-1 mb-2" role="tablist">
                            {WEEKDAYS.map((w, i) => (
                                <Button key={w} type="button" size="sm" variant={day === i ? 'default' : 'outline'} onClick={() => setDay(i)}>
                                    {t(`auto.day_${w}`)} <span className="ml-1 text-xs opacity-70">{d.weekly[i].length}</span>
                                </Button>
                            ))}
                        </div>
                        <EventsEditor events={d.weekly[day]} program={d} onChange={(evs) => set('weekly', d.weekly.map((x, j) => (j === day ? evs : x)))} />
                        <div className="mt-2 flex flex-wrap items-center gap-2 text-xs">
                            <span className="text-muted-foreground">{t('auto.copy_to')}</span>
                            {WEEKDAYS.map((w, i) => i !== day && (
                                <label key={w} className="flex items-center gap-1">
                                    <input type="checkbox" checked={copyTo.includes(i)}
                                        onChange={(e) => setCopyTo(e.target.checked ? [...copyTo, i] : copyTo.filter((x) => x !== i))} />
                                    {t(`auto.day_${w}`)}
                                </label>
                            ))}
                            <Button type="button" size="sm" variant="outline" className="gap-1" disabled={copyTo.length === 0}
                                onClick={() => { set('weekly', copyDay(d.weekly, day, copyTo)); setCopyTo([]); }}><Copy size={16} />{t('auto.copy')}</Button>
                        </div>
                    </div>

                    <div className="grid gap-2">
                        <div className="flex items-center justify-between">
                            <Label>{t('auto.exceptions')}</Label>
                            <Button type="button" variant="outline" size="sm" className="gap-1"
                                onClick={() => set('exceptions', [...d.exceptions, { name: '', priority: 10, events: [], calendar_id: calendars.data?.[0]?.id }])}>
                                <Plus size={16} />{t('auto.add_exception')}
                            </Button>
                        </div>
                        <p className="text-xs text-muted-foreground">{t('auto.exceptions_hint')}</p>
                        {d.exceptions.map((x, i) => (
                            <div key={i} className="grid gap-2 rounded-md border p-3">
                                <div className="grid grid-cols-1 sm:grid-cols-4 gap-2">
                                    <Input placeholder={t('auto.name')} value={x.name} onChange={(e) => setException(i, { name: e.target.value })} />
                                    <Select value={x.calendar_id ? `c${x.calendar_id}` : 'dates'}
                                        onValueChange={(v) => setException(i, v === 'dates' ? { calendar_id: undefined, date: x.date || new Date().toISOString().slice(0, 10) } : { calendar_id: Number(v.slice(1)), date: undefined, to: undefined })}>
                                        <SelectTrigger><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="dates">{t('auto.exception_dates')}</SelectItem>
                                            {(calendars.data ?? []).map((c) => <SelectItem key={c.id} value={`c${c.id}`}>{t('auto.exception_calendar', { name: c.name })}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                    <div className="flex items-center gap-1">
                                        <Label className="text-xs whitespace-nowrap">{t('auto.priority')}</Label>
                                        <Input type="number" min={1} max={16} value={x.priority} onChange={(e) => setException(i, { priority: Number(e.target.value) })} />
                                    </div>
                                    <Button type="button" variant="ghost" size="sm" className="justify-self-end gap-1"
                                        onClick={() => set('exceptions', d.exceptions.filter((_, j) => j !== i))}><X size={16} />{t('common.delete')}</Button>
                                </div>
                                {!x.calendar_id && (
                                    <div className="flex flex-wrap items-center gap-2 text-sm">
                                        <Input type="date" className="w-44" value={x.date ?? ''} onChange={(e) => setException(i, { date: e.target.value })} />
                                        <span>→</span>
                                        <Input type="date" className="w-44" value={x.to ?? ''} onChange={(e) => setException(i, { to: e.target.value || undefined })} />
                                        <span className="text-xs text-muted-foreground">{t('auto.range_hint')}</span>
                                    </div>
                                )}
                                <EventsEditor events={x.events} program={d} onChange={(evs) => setException(i, { events: evs })} />
                                {x.events.length === 0 && <p className="text-xs text-muted-foreground">{t('auto.exception_no_events')}</p>}
                            </div>
                        ))}
                    </div>

                    <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                        <div className="grid gap-1">
                            <Label>{t('auto.default_value')}</Label>
                            <div className="flex gap-1">
                                <ValueInput type={d.value_type} options={d.options} value={d.default_value} onChange={(v) => set('default_value', v)} />
                                {d.default_value !== undefined && d.default_value !== null && (
                                    <Button type="button" variant="ghost" size="icon" aria-label={t('common.delete')} onClick={() => set('default_value', null)}><X size={16} /></Button>
                                )}
                            </div>
                            <p className="text-xs text-muted-foreground">{t('auto.default_hint')}</p>
                        </div>
                        <div className="grid gap-1">
                            <Label>{t('auto.effective')}</Label>
                            <div className="flex gap-1">
                                <Input type="date" value={d.effective_from ?? ''} onChange={(e) => set('effective_from', e.target.value)} />
                                <Input type="date" value={d.effective_to ?? ''} onChange={(e) => set('effective_to', e.target.value)} />
                            </div>
                        </div>
                        <div className="grid gap-1">
                            <Label htmlFor="sch-tz">{t('auto.timezone')}</Label>
                            <Input id="sch-tz" placeholder="Europe/Rome" value={d.timezone ?? ''} onChange={(e) => set('timezone', e.target.value)} />
                            <p className="text-xs text-muted-foreground">{t('auto.timezone_hint')}</p>
                        </div>
                    </div>
                    <div className="flex flex-wrap gap-6 text-sm">
                        <label className="flex items-center gap-2"><Switch checked={d.enabled} onCheckedChange={(v) => set('enabled', v)} />{t('auto.enabled')}</label>
                        <label className="flex items-center gap-2"><Switch checked={d.resync_on_start} onCheckedChange={(v) => set('resync_on_start', v)} />{t('auto.resync')}</label>
                    </div>
                    <p className="text-xs text-muted-foreground -mt-2">{t('auto.resync_hint')}</p>
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
