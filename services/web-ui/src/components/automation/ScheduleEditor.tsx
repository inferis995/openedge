// The editor of a time program: what it drives, its week (events per day,
// with copy to other days), its exceptions (calendars or dates, each with
// its own events), its default value, effective dates and time zone.
import { useId, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Copy, Trash2, X } from '@/components/icons';

import { automationApi, type Program, type ProgramEvent, type ProgramException, type Schedule, type ScheduleInput, type ValueType } from '@/api/automation';
import { AddRow, FormSection, MissingNote, SwitchLine } from '@/components/sequences/common';
import { Button } from '@/components/ui/button';
import { Field } from '@/components/ui/field';
import { FilterChip } from '@/components/ui/filters';
import { IconButton } from '@/components/ui/icon-button';
import { Input } from '@/components/ui/input';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Textarea } from '@/components/ui/textarea';
import { showApiSuccess } from '@/lib/api-error-handler';
import { copyDay, dayProblem, emptyProgram, localDay, programValues, sortEvents, valueFits, weekBlocks, WEEKDAYS } from '@/lib/automation';
import { TagsField, ValueInput } from './common';
import { DayPlan } from './DayPlan';
import { useRefusal } from './useNote';
import { useValueText } from './useValueText';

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
        <div className="grid gap-2">
            {events.map((e, i) => (
                <div key={i} className="flex items-center gap-2">
                    <Input type="time" step={60} className="w-32 shrink-0" value={e.time} aria-label={t('auto.time')}
                        onChange={(ev) => set(i, { time: ev.target.value.slice(0, 5) })} />
                    <ValueInput type={program.value_type} options={program.options} value={e.value} className="min-w-0 max-w-44 flex-1" onChange={(v) => set(i, { value: v })} />
                    <IconButton icon={Trash2} className="text-muted-foreground" label={t('auto.remove_event', { at: e.time })} onClick={() => onChange(events.filter((_, j) => j !== i))} />
                </div>
            ))}
            {problem && <p role="alert" className="text-xs font-medium text-status-critical">{t(`auto.problem_${problem.split(':')[0]}`, { at: problem.split(':').slice(1).join(':') || '–' })}</p>}
            <AddRow onClick={() => onChange([...events, { time: '08:00', value: program.value_type === 'bool' ? true : program.value_type === 'text' ? '' : (program.options?.[0]?.value ?? 0) }])}>
                {t('auto.add_event')}
            </AddRow>
        </div>
    );
}

export function ScheduleEditor({ open, onOpenChange, schedule }: { open: boolean; onOpenChange: (o: boolean) => void; schedule?: Schedule | null }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const uid = useId();
    const [d, setD] = useState<Draft>(() => draftOf(schedule));
    const [day, setDay] = useState(0);
    const [copyTo, setCopyTo] = useState<number[]>([]);
    const calendars = useQuery({ queryKey: ['automation-calendars'], queryFn: automationApi.calendars, enabled: open });
    const scenes = useQuery({ queryKey: ['automation-scenes'], queryFn: automationApi.scenes, enabled: open });
    const fmt = useValueText(d, d.tag_ids);
    const set = <K extends keyof Draft>(k: K, v: Draft[K]) => setD((x) => ({ ...x, [k]: v }));
    const setException = (i: number, patch: Partial<ProgramException>) =>
        set('exceptions', d.exceptions.map((x, j) => (j === i ? { ...x, ...patch } : x)));

    const changeType = (type: ValueType) => setD((x) => ({ ...x, ...emptyProgram(type), name: x.name, scene_id: type === 'bool' ? x.scene_id : null }));

    const badDays = d.weekly.map((evs) => dayProblem(evs, d.value_type) !== null);
    const badExceptions = d.exceptions.some((x) => dayProblem(x.events, d.value_type) !== null);
    const defaultOk = d.default_value === undefined || d.default_value === null || valueFits(d.default_value, d.value_type);
    const datesOk = d.exceptions.every((x) => x.calendar_id || x.date);
    const valid = d.name.trim() !== '' && (d.tag_ids.length > 0 || !!d.scene_id) && !badDays.includes(true) && !badExceptions && defaultOk && datesOk;
    const hasEvents = d.weekly.some((evs) => evs.length > 0) || d.exceptions.some((x) => x.events.length > 0);

    const refused = useRefusal();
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
        onError: refused,
    });

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-4xl">
                <DialogHeader>
                    <DialogTitle>{d.id ? t('auto.edit_schedule') : t('auto.new_schedule')}</DialogTitle>
                    <DialogDescription>{t('auto.schedule_editor_hint')}</DialogDescription>
                </DialogHeader>
                <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
                    <div className="grid gap-4">
                        <Field label={t('auto.name')} htmlFor="sch-name">
                            <Input id="sch-name" value={d.name} onChange={(e) => set('name', e.target.value)} />
                        </Field>
                        <Field label={t('auto.description')} htmlFor="sch-desc" optional>
                            <Textarea id="sch-desc" rows={2} value={d.description} onChange={(e) => set('description', e.target.value)} />
                        </Field>
                    </div>

                    <FormSection title={t('auto.section_targets')}>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('auto.value_type')} htmlFor={`${uid}-type`} hint={hasEvents ? t('auto.type_change_hint') : undefined}>
                                <Select value={d.value_type} onValueChange={(v) => changeType(v as ValueType)}>
                                    <SelectTrigger id={`${uid}-type`}><SelectValue /></SelectTrigger>
                                    <SelectContent>
                                        {(['number', 'bool', 'enum', 'text'] as ValueType[]).map((x) => <SelectItem key={x} value={x}>{t(`auto.type_${x}`)}</SelectItem>)}
                                    </SelectContent>
                                </Select>
                            </Field>
                            {d.value_type === 'bool' && (
                                <Field label={t('auto.target_scene')} htmlFor={`${uid}-scene`} hint={t('auto.target_scene_hint')}>
                                    <Select value={d.scene_id ? String(d.scene_id) : 'none'} onValueChange={(v) => set('scene_id', v === 'none' ? null : Number(v))}>
                                        <SelectTrigger id={`${uid}-scene`}><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="none">{t('auto.no_scene')}</SelectItem>
                                            {(scenes.data ?? []).map((s) => <SelectItem key={s.id} value={String(s.id)}>{s.name}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </Field>
                            )}
                            {d.value_type === 'enum' && (
                                <Field label={t('auto.enum_options')} hint={t('auto.enum_hint')} className="sm:row-span-2">
                                    <div className="grid gap-2">
                                        {(d.options ?? []).map((o, i) => (
                                            <div key={i} className="flex gap-2">
                                                <Input type="number" className="w-20 shrink-0 text-right" value={o.value} aria-label={t('auto.option_number')}
                                                    onChange={(e) => set('options', (d.options ?? []).map((x, j) => (j === i ? { ...x, value: Number(e.target.value) } : x)))} />
                                                <Input value={o.label} aria-label={t('auto.option_name')} placeholder={t('auto.option_name')}
                                                    onChange={(e) => set('options', (d.options ?? []).map((x, j) => (j === i ? { ...x, label: e.target.value } : x)))} />
                                                <IconButton icon={Trash2} className="text-muted-foreground" label={t('auto.remove_option', { name: o.label || o.value })}
                                                    onClick={() => set('options', (d.options ?? []).filter((_, j) => j !== i))} />
                                            </div>
                                        ))}
                                        <AddRow onClick={() => set('options', [...(d.options ?? []), { value: (d.options?.length ?? 0), label: '' }])}>{t('auto.add_option')}</AddRow>
                                    </div>
                                </Field>
                            )}
                            <Field label={t('auto.targets')} className={d.value_type === 'enum' ? undefined : 'sm:col-span-2'}>
                                <TagsField value={d.tag_ids} onChange={(ids) => set('tag_ids', ids)} />
                            </Field>
                        </div>
                    </FormSection>

                    <FormSection title={t('auto.week')} hint={t('auto.week_hint')}>
                        <DayPlan values={programValues(d)} format={fmt} selected={String(day)} onSelect={(k) => { setDay(Number(k)); setCopyTo([]); }}
                            rows={weekBlocks(d).map((blocks, i) => ({
                                key: String(i), label: t(`auto.day_${WEEKDAYS[i]}`), blocks, bad: badDays[i],
                                note: badDays[i] ? t('auto.to_fix') : d.weekly[i].length === 0 ? t('auto.day_no_events') : undefined,
                            }))} />
                        <div className="grid gap-4 rounded-md bg-muted/40 p-4 md:grid-cols-2">
                            <div className="grid content-start gap-2">
                                <h4 className="text-sm font-semibold">{t('auto.events_of', { day: t(`auto.day_${WEEKDAYS[day]}`) })}</h4>
                                <EventsEditor events={d.weekly[day]} program={d} onChange={(evs) => set('weekly', d.weekly.map((x, j) => (j === day ? evs : x)))} />
                            </div>
                            <div className="grid content-start gap-2" role="group" aria-label={t('auto.copy_to')}>
                                <h4 className="text-sm font-semibold">{t('auto.copy_to')}</h4>
                                <div className="flex flex-wrap gap-2">
                                    {WEEKDAYS.map((w, i) => i !== day && (
                                        <FilterChip key={w} pressed={copyTo.includes(i)} onPressedChange={(on) => setCopyTo(on ? [...copyTo, i] : copyTo.filter((x) => x !== i))}>
                                            {t(`auto.day_${w}`)}
                                        </FilterChip>
                                    ))}
                                </div>
                                <div>
                                    <Button type="button" size="sm" variant="outline" disabled={copyTo.length === 0}
                                        onClick={() => { set('weekly', copyDay(d.weekly, day, copyTo)); setCopyTo([]); }}><Copy size={16} />{t('auto.copy')}</Button>
                                </div>
                            </div>
                        </div>
                    </FormSection>

                    <FormSection title={t('auto.exceptions')} hint={t('auto.exceptions_hint')}>
                        {d.exceptions.length > 0 && (
                            <ul className="divide-y rounded-md border">
                                {d.exceptions.map((x, i) => (
                                    <li key={i} className="grid gap-4 p-4 md:grid-cols-2">
                                        <div className="grid content-start gap-3">
                                            <div className="flex items-end gap-2">
                                                <Field label={t('auto.name')} htmlFor={`${uid}-x${i}-name`} className="flex-1">
                                                    <Input id={`${uid}-x${i}-name`} value={x.name} onChange={(e) => setException(i, { name: e.target.value })} />
                                                </Field>
                                                <Field label={t('auto.priority')} htmlFor={`${uid}-x${i}-prio`} className="w-20">
                                                    <Input id={`${uid}-x${i}-prio`} className="text-right" type="number" min={1} max={16} value={x.priority} onChange={(e) => setException(i, { priority: Number(e.target.value) })} />
                                                </Field>
                                                <IconButton icon={Trash2} className="text-muted-foreground" label={t('auto.remove_exception', { name: x.name || i + 1 })}
                                                    onClick={() => set('exceptions', d.exceptions.filter((_, j) => j !== i))} />
                                            </div>
                                            <Field label={t('auto.exception_when')} htmlFor={`${uid}-x${i}-when`}>
                                                <Select value={x.calendar_id ? `c${x.calendar_id}` : 'dates'}
                                                    onValueChange={(v) => setException(i, v === 'dates' ? { calendar_id: undefined, date: x.date || localDay() } : { calendar_id: Number(v.slice(1)), date: undefined, to: undefined })}>
                                                    <SelectTrigger id={`${uid}-x${i}-when`}><SelectValue /></SelectTrigger>
                                                    <SelectContent>
                                                        <SelectItem value="dates">{t('auto.exception_dates')}</SelectItem>
                                                        {(calendars.data ?? []).map((c) => <SelectItem key={c.id} value={`c${c.id}`}>{t('auto.exception_calendar', { name: c.name })}</SelectItem>)}
                                                    </SelectContent>
                                                </Select>
                                            </Field>
                                            {!x.calendar_id && (
                                                <div className="grid grid-cols-2 gap-2">
                                                    <Field label={t('auto.from_day')} htmlFor={`${uid}-x${i}-from`}>
                                                        <Input id={`${uid}-x${i}-from`} type="date" value={x.date ?? ''} onChange={(e) => setException(i, { date: e.target.value })} />
                                                    </Field>
                                                    <Field label={t('auto.to_day')} htmlFor={`${uid}-x${i}-to`} hint={t('auto.range_hint')}>
                                                        <Input id={`${uid}-x${i}-to`} type="date" value={x.to ?? ''} onChange={(e) => setException(i, { to: e.target.value || undefined })} />
                                                    </Field>
                                                </div>
                                            )}
                                        </div>
                                        <div className="grid content-start gap-2">
                                            <h4 className="text-sm font-medium">{t('auto.exception_events')}</h4>
                                            {x.events.length === 0 && <p className="text-xs text-muted-foreground">{t('auto.exception_no_events')}</p>}
                                            <EventsEditor events={x.events} program={d} onChange={(evs) => setException(i, { events: evs })} />
                                        </div>
                                    </li>
                                ))}
                            </ul>
                        )}
                        <AddRow onClick={() => set('exceptions', [...d.exceptions, { name: '', priority: 10, events: [], calendar_id: calendars.data?.[0]?.id }])}>{t('auto.add_exception')}</AddRow>
                    </FormSection>

                    <FormSection title={t('auto.section_running')}>
                        <div className="grid gap-4 sm:grid-cols-2">
                            <Field label={t('auto.default_value')} htmlFor={`${uid}-default`} hint={t('auto.default_hint')} optional>
                                <div className="flex gap-1">
                                    <ValueInput id={`${uid}-default`} type={d.value_type} options={d.options} value={d.default_value} onChange={(v) => set('default_value', v)} />
                                    {d.default_value !== undefined && d.default_value !== null && (
                                        <IconButton icon={X} className="text-muted-foreground" label={t('auto.clear_default')} onClick={() => set('default_value', null)} />
                                    )}
                                </div>
                            </Field>
                            <Field label={t('auto.timezone')} htmlFor="sch-tz" hint={t('auto.timezone_hint')} optional>
                                <Input id="sch-tz" placeholder="Europe/Rome" value={d.timezone ?? ''} onChange={(e) => set('timezone', e.target.value)} />
                            </Field>
                            <Field label={t('auto.effective_from')} htmlFor={`${uid}-from`} optional>
                                <Input id={`${uid}-from`} type="date" value={d.effective_from ?? ''} onChange={(e) => set('effective_from', e.target.value)} />
                            </Field>
                            <Field label={t('auto.effective_to')} htmlFor={`${uid}-to`} optional>
                                <Input id={`${uid}-to`} type="date" value={d.effective_to ?? ''} onChange={(e) => set('effective_to', e.target.value)} />
                            </Field>
                        </div>
                        <SwitchLine checked={d.enabled} onChange={(v) => set('enabled', v)}>{t('auto.enabled')}</SwitchLine>
                        <div>
                            <SwitchLine checked={d.resync_on_start} onChange={(v) => set('resync_on_start', v)}>{t('auto.resync')}</SwitchLine>
                            <p className="mt-1 text-xs text-muted-foreground">{t('auto.resync_hint')}</p>
                        </div>
                    </FormSection>
                </div>
                <DialogFooter>
                    <MissingNote fields={[
                        d.name.trim() === '' && t('auto.name'),
                        d.tag_ids.length === 0 && !d.scene_id && t('auto.missing_target'),
                        badDays.includes(true) && t('auto.missing_events', { days: WEEKDAYS.filter((_, i) => badDays[i]).map((w) => t(`auto.day_${w}`)).join(', ') }),
                        badExceptions && t('auto.missing_exception_events'),
                        !datesOk && t('auto.missing_exception_date'),
                        !defaultOk && t('auto.default_value'),
                    ]} />
                    <Button variant="outline" onClick={() => onOpenChange(false)}>{t('common.cancel')}</Button>
                    <Button disabled={!valid || save.isPending} onClick={() => save.mutate()}>{t('common.save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
}
