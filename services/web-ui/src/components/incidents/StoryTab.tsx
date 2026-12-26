import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { Plus } from '@/components/icons';
import { incidentsApi, type Incident, type Meta, type TimelineEvent } from '@/api/incidents';
import { IncidentSeverity, Significance } from '@/components/incidents/common';
import { isOpen, useLang, useTimes } from '@/components/incidents/shared';
import { Button } from '@/components/ui/button';
import { DetailItem, DetailList } from '@/components/ui/detail-list';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect } from '@/components/ui/native-select';
import { QueryState } from '@/components/ui/page-state';
import { showApiError } from '@/lib/api-error-handler';
import { fromLocalInput } from '@/lib/incidents';

/** What happened, in order, with the note to add; beside it the facts of the incident. */
export function StoryTab({ org, x, meta }: { org: number; x: Incident; meta: Meta }) {
    const { t } = useTranslation();
    const { day } = useTimes(x.timezone);
    const tl = useQuery({ queryKey: ['nis2', 'timeline', org, x.id, x.updated_at], queryFn: () => incidentsApi.timeline(org, x.id) });
    const days: { day: string; events: TimelineEvent[] }[] = [];
    for (const e of tl.data ?? []) {
        const name = day(e.at);
        const last = days[days.length - 1];
        if (last?.day === name) last.events.push(e);
        else days.push({ day: name, events: [e] });
    }
    return (
        <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_22rem]">
            <div className="min-w-0 rounded-lg border bg-card">
                {x.description && <p className="max-w-[80ch] whitespace-pre-wrap border-b p-4 text-sm sm:px-5">{x.description}</p>}
                <AddEvent org={org} x={x} meta={meta} />
                <QueryState isLoading={tl.isLoading} error={tl.error} onRetry={() => void tl.refetch()}>
                    {days.map((g) => (
                        <section key={g.day} className="border-t">
                            <h3 className="bg-muted/70 px-4 py-1.5 text-sm font-semibold sm:px-5">{g.day}</h3>
                            <ol className="divide-y">{g.events.map((e) => <EventRow key={e.id} e={e} tz={x.timezone} />)}</ol>
                        </section>
                    ))}
                </QueryState>
            </div>
            <Facts x={x} meta={meta} />
        </div>
    );
}

function EventRow({ e, tz }: { e: TimelineEvent; tz?: string }) {
    const { t } = useTranslation();
    const { hour } = useTimes(tz);
    const name = (s: unknown) => t(`nis2.status.${String(s)}`, { defaultValue: String(s) });
    return (
        <li className="grid grid-cols-[3rem_minmax(0,1fr)] gap-x-3 px-4 py-2.5 text-sm sm:px-5">
            <time dateTime={e.at} className="text-muted-foreground">{hour(e.at)}</time>
            <div className="min-w-0 space-y-0.5">
                {e.kind === 'status' && <p className="font-medium">{t('nis2.status_change', { from: name(e.details.from), to: name(e.details.to) })}</p>}
                {e.text && <p className="whitespace-pre-wrap break-words">{e.text}</p>}
                <p className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
                    <span>{t(`nis2.kinds.${e.kind}`, { defaultValue: e.kind })}</span>
                    {e.by && <span>{e.by}</span>}
                </p>
            </div>
        </li>
    );
}

function AddEvent({ org, x, meta }: { org: number; x: Incident; meta: Meta }) {
    const { t } = useTranslation();
    const qc = useQueryClient();
    const [kind, setKind] = useState('note');
    const [text, setText] = useState('');
    const [at, setAt] = useState('');
    const add = useMutation({
        mutationFn: () => incidentsApi.addEvent(org, x.id, { kind, text, at: fromLocalInput(at) }),
        onSuccess: () => { setText(''); setAt(''); void qc.invalidateQueries({ queryKey: ['nis2'] }); },
        onError: (e) => showApiError(e, t('nis2.update_failed')),
    });
    return (
        <form className="grid items-end gap-3 p-4 sm:grid-cols-[10rem_minmax(0,1fr)] sm:px-5 xl:grid-cols-[minmax(0,1fr)_10rem_13rem_auto]"
            onSubmit={(e) => { e.preventDefault(); if (text.trim()) add.mutate(); }}>
            <Field label={t('nis2.what_happened')} htmlFor="ev-text" className="sm:col-span-2 xl:col-span-1">
                <Input id="ev-text" value={text} onChange={(e) => setText(e.target.value)} placeholder={t('nis2.what_placeholder')} />
            </Field>
            <Field label={t('nis2.kind')} htmlFor="ev-kind">
                <NativeSelect id="ev-kind" className="w-full" value={kind} onChange={(e) => setKind(e.target.value)}>
                    {meta.event_kinds.map((k) => <option key={k} value={k}>{t(`nis2.kinds.${k}`)}</option>)}
                </NativeSelect>
            </Field>
            <Field label={t('nis2.when')} htmlFor="ev-at">
                <Input id="ev-at" type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} />
            </Field>
            <Button type="submit" variant="outline" className="sm:justify-self-start" disabled={!text.trim() || add.isPending}><Plus className="size-4" aria-hidden />{t('nis2.add_event')}</Button>
        </form>
    );
}

function Facts({ x, meta }: { x: Incident; meta: Meta }) {
    const { t } = useTranslation();
    const lang = useLang();
    const { short } = useTimes(x.timezone);
    const cat = meta.taxonomy.categories.find((c) => c.key === x.category);
    const type = cat?.types.find((ty) => ty.key === x.subcategory);
    const cause = meta.taxonomy.root_causes.find((r) => r.key === x.root_cause);
    const none = <span className="font-normal text-muted-foreground">–</span>;
    return (
        <aside className="rounded-lg border bg-card px-4 pb-2 pt-3">
            <h3 className="border-b pb-2 text-base font-semibold">{t('nis2.facts')}</h3>
            <DetailList>
                <DetailItem label={t('nis2.severity_label')}><IncidentSeverity severity={x.severity} active={isOpen(x)} /></DetailItem>
                <DetailItem label={t('nis2.significance')}><Significance significant={x.significant} /></DetailItem>
                <DetailItem label={t('nis2.f.category')}>{cat ? cat.name[lang] : <span className="font-normal text-muted-foreground">{t('nis2.f.category_unknown')}</span>}</DetailItem>
                {type && <DetailItem label={t('nis2.f.subcategory')}>{type.name[lang]}</DetailItem>}
                <DetailItem label={t('nis2.f.root_cause')}>{cause ? cause.name[lang] : <span className="font-normal text-muted-foreground">{t('nis2.f.root_unknown')}</span>}</DetailItem>
                <DetailItem label={t('nis2.f.handler')}>{x.handler || none}</DetailItem>
                {x.occurred_at && <DetailItem label={t('nis2.occurred_at')}>{short(x.occurred_at)}</DetailItem>}
                <DetailItem label={t('nis2.detected_at')}>{short(x.detected_at)}</DetailItem>
                <DetailItem label={t('nis2.aware_at')}>{short(x.aware_at)}</DetailItem>
                {x.resolved_at && <DetailItem label={t('nis2.resolved_at')}>{short(x.resolved_at)}</DetailItem>}
                {x.affected.services && <DetailItem label={t('nis2.a.services')}>{x.affected.services}</DetailItem>}
                {x.assets.length > 0 && <DetailItem label={t('nis2.a.assets')}>{x.assets.map((a) => a.label).join(', ')}</DetailItem>}
                <DetailItem label={t('nis2.reported_by')}>{x.reporter || x.created_by}</DetailItem>
                <DetailItem label={t('nis2.reported_at')}>{short(x.created_at)}</DetailItem>
                {x.source === 'alarm' && x.alarm_event_id && (
                    <DetailItem label={t('nis2.from_alarm')}><Link className="text-primary hover:underline" to={`/alarms/${x.alarm_event_id}`}>{t('nis2.open_alarm')}</Link></DetailItem>
                )}
            </DetailList>
        </aside>
    );
}
